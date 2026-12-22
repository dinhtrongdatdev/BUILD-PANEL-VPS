package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/auth"
	"vpanel/internal/jobs"
	"vpanel/internal/mariadb"
	"vpanel/internal/nginx"
	"vpanel/internal/redisd"
	"vpanel/internal/rpc"
	"vpanel/internal/tuner"
)

// MariaDB and Redis: installed on demand from the panel, as background jobs.

const (
	keyRedis  = "redis.settings"
	maxImport = 2 << 30
)

var (
	errNotInstalled = rpc.NewError(http.StatusConflict, "not_installed", "Dịch vụ này chưa được cài")
	errJobBusy      = rpc.NewError(http.StatusConflict, "busy", "Đang có một tác vụ cài đặt chạy, hãy đợi nó xong")
)

// dbFail maps errors from the database managers to the wire.
func dbFail(err error) error {
	var e *rpc.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &e):
		return e
	case errors.Is(err, mariadb.ErrNotInstalled):
		return errNotInstalled
	case errors.Is(err, jobs.ErrBusy):
		return errJobBusy
	}
	return rpc.NewError(http.StatusBadRequest, "db_error", firstLineOf(err))
}

const keyMariaOverrides = "mariadb.overrides"

// mariaOverrides are the administrator's configuration overrides.
func (c *Core) mariaOverrides(ctx context.Context) map[string]string {
	m := map[string]string{}
	_, _ = c.db.SettingJSON(ctx, keyMariaOverrides, &m)
	return m
}

// mariaOptions is the configuration the panel writes: automatic values for
// this VPS with the administrator's overrides on top.
func (c *Core) mariaOptions(ctx context.Context) mariadb.Options {
	auto := mariadb.DefaultOptions(c.mariaTuning())
	o, err := mariadb.ApplyOverrides(auto, c.mariaOverrides(ctx), c.memMB())
	if err != nil {
		c.log.Warn("stored MariaDB overrides are invalid, using automatic values", "err", err)
		return auto
	}
	return o
}

func (c *Core) mariaTuning() tuner.MariaDB {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.plan.MariaDB
}

func (c *Core) memMB() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.hw.MemTotalMB
}

// redisSettings returns the stored settings, or fresh defaults.
func (c *Core) redisSettings(ctx context.Context) (redisd.Settings, error) {
	var s redisd.Settings
	found, err := c.db.SettingJSON(ctx, keyRedis, &s)
	if err != nil {
		return s, err
	}
	if !found {
		pw, err := auth.RandomString(32, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
		if err != nil {
			return s, err
		}
		s = redisd.Settings{PasswordEnabled: true, Password: pw, MaxMemoryMB: redisd.DefaultMaxMemory(c.memMB()), Policy: "allkeys-lru"}
	}
	return s, nil
}

// ---- services ----

func (c *Core) unitInfo(ctx context.Context, unit string) (state string, memMB int) {
	u := c.unitInfos(ctx, []string{unit})[unit]
	return u.state, u.memMB
}

type unitUse struct {
	state string // active, inactive, failed, absent
	memMB int
}

// unitInfos is unitInfo for several services, with one systemctl call.
func (c *Core) unitInfos(ctx context.Context, units []string) map[string]unitUse {
	shown := c.unitStates(ctx, units)
	out := make(map[string]unitUse, len(units))
	for _, unit := range units {
		id := unit
		if !strings.Contains(id, ".") {
			id += ".service"
		}
		out[unit] = unitUseOf(shown[id])
	}
	return out
}

func unitUseOf(m map[string]string) unitUse {
	var u unitUse
	switch {
	case m == nil || m["LoadState"] == "not-found":
		u.state = "absent"
	case m["ActiveState"] == "active" || m["ActiveState"] == "activating":
		u.state = "active"
	case m["ActiveState"] == "failed":
		u.state = "failed"
	default:
		u.state = "inactive"
	}
	if n, err := strconv.ParseUint(m["MemoryCurrent"], 10, 64); err == nil && n < 1<<50 {
		u.memMB = int(n >> 20)
	}
	return u
}

func (c *Core) servicesList(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.ServicesResp, error) {
	out := &rpc.ServicesResp{}
	md := rpc.Service{Name: "mariadb", Title: "MariaDB", Listen: "127.0.0.1:3306", State: "absent",
		Versions: []string{}, Upgrades: []string{}, Source: "mirror.mariadb.org (kho chính thức của MariaDB)"}
	if v, ok := c.maria.Installed(ctx); ok {
		md.Installed, md.Version, md.Series = true, v, mariadb.SeriesOf(v)
		md.State, md.MemoryMB = c.unitInfo(ctx, mariadb.Unit)
		md.Upgrades = c.maria.Upgrades(ctx, v)
		md.Enabled = c.unitEnabled(ctx, mariadb.Unit)
	} else if !c.dev {
		md.Versions = c.maria.Available(ctx)
	}
	md.Job = c.jobs.Latest("install:mariadb")
	md.LogSources, md.DataDir = logSources("mariadb"), "/var/lib/mysql"
	rd := rpc.Service{Name: "redis", Title: "Redis", Listen: redisd.Addr, State: "absent",
		Versions: []string{}, Upgrades: []string{}, Source: "packages.redis.io (kho chính thức của Redis)"}
	if v, ok := c.redis.Installed(ctx); ok {
		rd.Installed, rd.Version = true, v
		rd.State, rd.MemoryMB = c.unitInfo(ctx, c.redis.Unit(ctx))
		rd.Enabled = c.unitEnabled(ctx, c.redis.Unit(ctx))
		rd.DataDir = c.redis.DataDir(ctx)
	}
	rd.Job = c.jobs.Latest("install:redis")
	rd.LogSources = logSources("redis")
	out.Services = []rpc.Service{md, rd, c.nginxService(ctx), c.phpService(ctx)}
	return out, nil
}

func (c *Core) installRunning() bool {
	for _, k := range []string{"install:mariadb", "install:redis", "install:nginx", phpJobKey, pmaJobKey} {
		if j := c.jobs.Latest(k); j != nil && j.State == "running" {
			return true
		}
	}
	return false
}

func (c *Core) serviceInstall(ctx context.Context, call *rpc.Call, req *rpc.ServiceReq) (*rpc.JobStartResp, error) {
	if c.installRunning() {
		return nil, errJobBusy
	}
	actor := ""
	if call.Session != nil {
		actor = call.Session.Username
	}
	var fn func(context.Context, jobs.Log) error
	var title string
	switch req.Name {
	case "mariadb":
		if _, ok := c.maria.Installed(ctx); ok {
			return nil, rpc.Invalid("MariaDB đã được cài")
		}
		series := req.Version
		if series == "" {
			series = mariadb.Version
		}
		if !mariadb.ValidSeries(series) {
			return nil, rpc.Invalid("Phiên bản MariaDB không hợp lệ")
		}
		title = "Cài MariaDB " + series
		t := c.mariaOptions(ctx)
		fn = func(ctx context.Context, log jobs.Log) error { return c.maria.Install(ctx, log, series, t, c.hostname) }
	case "redis":
		if _, ok := c.redis.Installed(ctx); ok {
			return nil, rpc.Invalid("Redis đã được cài")
		}
		s, err := c.redisSettings(ctx)
		if err != nil {
			return nil, err
		}
		title = "Cài Redis"
		fn = func(ctx context.Context, log jobs.Log) error {
			if err := c.redis.Install(ctx, log, s); err != nil {
				return err
			}
			return c.db.SetSettingJSON(ctx, keyRedis, s)
		}
	case "nginx":
		if _, ok := c.web.Installed(ctx); ok {
			return nil, rpc.Invalid("Nginx đã được cài")
		}
		title = "Cài Nginx"
		fn = c.installNginx
	default:
		return nil, rpc.ErrNotFound
	}
	ip := call.ClientIP
	j, err := c.jobs.Start("install", "install:"+req.Name, title, fn, func(err error) {
		ok := err == nil
		detail := ""
		if err != nil {
			detail = firstLineOf(err)
		}
		c.record(context.Background(), &rpc.Call{Meta: rpc.Meta{ClientIP: ip}, Session: &rpc.Session{Username: actor}}, "service.install", req.Name, detail, ok)
	})
	if err != nil {
		return nil, dbFail(err)
	}
	return &rpc.JobStartResp{Job: j}, nil
}

// serviceUpgrade moves MariaDB to a newer series, after backing up every
// database.
func (c *Core) serviceUpgrade(ctx context.Context, call *rpc.Call, req *rpc.ServiceReq) (*rpc.JobStartResp, error) {
	if req.Name != "mariadb" {
		return nil, rpc.Invalid("Chỉ MariaDB có nâng cấp phiên bản; Redis tự nhận bản mới")
	}
	if c.installRunning() {
		return nil, errJobBusy
	}
	if !mariadb.ValidSeries(req.Version) {
		return nil, rpc.Invalid("Phiên bản MariaDB không hợp lệ")
	}
	v, ok := c.maria.Installed(ctx)
	if !ok {
		return nil, errNotInstalled
	}
	allowed := false
	for _, u := range c.maria.Upgrades(ctx, v) {
		allowed = allowed || u == req.Version
	}
	if !allowed {
		return nil, rpc.Invalid("Không nâng được từ " + mariadb.SeriesOf(v) + " lên " + req.Version)
	}
	t := c.mariaOptions(ctx)
	from := mariadb.SeriesOf(v)
	j, err := c.jobs.Start("upgrade", "install:mariadb", "Nâng MariaDB "+from+" lên "+req.Version,
		func(ctx context.Context, log jobs.Log) error {
			dbs, err := c.maria.AppDatabases(ctx)
			if err != nil {
				return err
			}
			log.Printf("Sao lưu %d database trước khi nâng cấp", len(dbs))
			for _, db := range dbs {
				if _, err := c.maria.Backup(ctx, log, db, false); err != nil {
					return fmt.Errorf("sao lưu trước khi nâng cấp thất bại, không nâng cấp: %w", err)
				}
			}
			return c.maria.Upgrade(ctx, log, req.Version, t)
		}, func(err error) {
			detail := from + " → " + req.Version
			if err != nil {
				detail += ": " + firstLineOf(err)
			}
			c.record(context.Background(), call, "service.upgrade", "mariadb", detail, err == nil)
		})
	if err != nil {
		return nil, dbFail(err)
	}
	return &rpc.JobStartResp{Job: j}, nil
}

func (c *Core) serviceAction(ctx context.Context, call *rpc.Call, req *rpc.ServiceActionReq) (*rpc.Empty, error) {
	var unit string
	switch req.Name {
	case "mariadb":
		if _, ok := c.maria.Installed(ctx); ok {
			unit = mariadb.Unit
		}
	case "redis":
		unit = c.redis.Unit(ctx)
	case "nginx":
		if _, ok := c.web.Installed(ctx); ok {
			unit = nginx.Unit
		}
	default:
		return nil, rpc.ErrNotFound
	}
	if unit == "" {
		return nil, errNotInstalled
	}
	switch req.Action {
	case "start", "stop", "restart", "enable", "disable":
	default:
		return nil, rpc.Invalid("Hành động phải là start, stop, restart, enable hoặc disable")
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	_, err := c.run.Run(cctx, "systemctl", req.Action, unit)
	c.record(ctx, call, "service."+req.Action, req.Name, "", err == nil)
	if err != nil {
		return nil, dbFail(err)
	}
	return &rpc.Empty{}, nil
}

func (c *Core) jobGet(_ context.Context, _ *rpc.Call, req *rpc.JobReq) (*rpc.JobResp, error) {
	r, ok := c.jobs.Get(req.ID, req.After)
	if !ok {
		return nil, rpc.NewError(http.StatusNotFound, "not_found", "Không tìm thấy tác vụ (có thể panel vừa khởi động lại)")
	}
	if r.Lines == nil {
		r.Lines = []string{}
	}
	return &r, nil
}

// ---- MariaDB ----

func (c *Core) mariaStatus(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.MariaDBStatus, error) {
	st, err := c.maria.Status(ctx, c.mariaOptions(ctx).MariaDB)
	if err != nil {
		return nil, dbFail(err)
	}
	c.markSavedPasswords(ctx, st)
	return st, nil
}

func (c *Core) mariaCreate(ctx context.Context, call *rpc.Call, req *rpc.MariaDBCreateReq) (*rpc.MariaDBCreateResp, error) {
	if err := mariadb.ValidDB(req.Database); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	pw := req.Password
	if req.User != "" {
		if err := mariadb.ValidUser(req.User); err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		if pw == "" {
			var err error
			if pw, err = auth.RandomString(24, "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"); err != nil {
				return nil, err
			}
		} else if err := mariadb.ValidPassword(pw); err != nil {
			return nil, rpc.Invalid(err.Error())
		}
	}
	if exists, err := c.maria.Exists(ctx, req.Database); err == nil && exists {
		return nil, rpc.NewError(http.StatusConflict, "exists", "Đã có database "+req.Database)
	}
	newUser, err := c.maria.Create(ctx, req.Database, req.User, pw)
	detail := "user " + req.User
	if req.User == "" {
		detail = "không tạo user"
	}
	c.record(ctx, call, "mariadb.create", req.Database, detail, err == nil)
	if err != nil {
		return nil, dbFail(err)
	}
	out := &rpc.MariaDBCreateResp{Database: req.Database, User: req.User}
	if newUser {
		out.Password = pw
		c.saveMariaPassword(ctx, req.User, pw)
	}
	return out, nil
}

func (c *Core) mariaDrop(ctx context.Context, call *rpc.Call, req *rpc.MariaDBDropReq) (*rpc.Empty, error) {
	if err := mariadb.ValidDB(req.Database); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	gone, err := c.maria.Drop(ctx, req.Database, req.DropUsers)
	c.record(ctx, call, "mariadb.drop", req.Database, "xóa user: "+strings.Join(gone, ", "), err == nil)
	if err != nil {
		return nil, dbFail(err)
	}
	c.forgetMariaPasswords(ctx, gone...)
	return &rpc.Empty{}, nil
}

func (c *Core) mariaPassword(ctx context.Context, call *rpc.Call, req *rpc.MariaDBPasswordReq) (*rpc.MariaDBPasswordResp, error) {
	if err := mariadb.ValidUser(req.User); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	pw := req.Password
	if pw == "" {
		var err error
		if pw, err = auth.RandomString(24, "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"); err != nil {
			return nil, err
		}
	} else if err := mariadb.ValidPassword(pw); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	err := c.maria.SetPassword(ctx, req.User, pw)
	c.record(ctx, call, "mariadb.password", req.User, "", err == nil)
	if err != nil {
		return nil, dbFail(err)
	}
	c.saveMariaPassword(ctx, req.User, pw)
	return &rpc.MariaDBPasswordResp{User: req.User, Password: pw}, nil
}

func (c *Core) mariaTune(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.Empty, error) {
	if _, ok := c.maria.Installed(ctx); !ok {
		return nil, errNotInstalled
	}
	t := c.mariaOptions(ctx)
	err := c.maria.ApplyConfig(ctx, t)
	c.record(ctx, call, "mariadb.tune", "", "buffer pool "+strconv.Itoa(t.BufferPoolMB)+" MB", err == nil)
	if err != nil {
		return nil, dbFail(err)
	}
	return &rpc.Empty{}, nil
}

// backupJob dumps the given databases (all application databases when
// none is named).
func (c *Core) backupJob(dbs []string, auto bool, actorCall *rpc.Call) (rpc.Job, error) {
	title := "Sao lưu tất cả database"
	if len(dbs) == 1 {
		title = "Sao lưu database " + dbs[0]
	}
	key := "backup"
	return c.jobs.Start("backup", key, title, func(ctx context.Context, log jobs.Log) error {
		list := dbs
		if len(list) == 0 {
			var err error
			if list, err = c.maria.AppDatabases(ctx); err != nil {
				return err
			}
			if len(list) == 0 {
				log.Printf("Chưa có database nào để sao lưu")
				return nil
			}
		}
		for _, db := range list {
			if _, err := c.maria.Backup(ctx, log, db, auto); err != nil {
				return err
			}
		}
		if n := c.maria.PruneAuto(); n > 0 {
			log.Printf("Đã xóa %d bản sao lưu tự động cũ hơn %d ngày", n, mariadb.KeepDays)
		}
		return nil
	}, func(err error) {
		action := "mariadb.backup"
		if auto {
			action = "mariadb.auto_backup"
		}
		detail := ""
		if err != nil {
			detail = firstLineOf(err)
		}
		c.record(context.Background(), actorCall, action, strings.Join(dbs, ", "), detail, err == nil)
	})
}

func (c *Core) mariaBackup(ctx context.Context, call *rpc.Call, req *rpc.MariaDBDatabaseReq) (*rpc.JobStartResp, error) {
	var dbs []string
	if req.Database != "" {
		if err := mariadb.ValidDB(req.Database); err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		dbs = []string{req.Database}
	}
	if _, ok := c.maria.Installed(ctx); !ok {
		return nil, errNotInstalled
	}
	j, err := c.backupJob(dbs, false, call)
	if err != nil {
		return nil, dbFail(err)
	}
	return &rpc.JobStartResp{Job: j}, nil
}

func (c *Core) mariaBackups(_ context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.MariaDBBackupsResp, error) {
	return &rpc.MariaDBBackupsResp{Backups: c.maria.Backups(), KeepDays: mariadb.KeepDays}, nil
}

func (c *Core) mariaBackupDelete(ctx context.Context, call *rpc.Call, req *rpc.MariaDBBackupIDReq) (*rpc.Empty, error) {
	err := c.maria.DeleteBackup(req.ID)
	c.record(ctx, call, "mariadb.backup_delete", req.ID, "", err == nil)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	// A backup task's dump: the copy on this VPS is gone.
	c.forgetLocalBackup(ctx, req.ID)
	return &rpc.Empty{}, nil
}

func (c *Core) loadJob(kind, title, db, file string, cleanup bool, call *rpc.Call, action string) (rpc.Job, error) {
	return c.jobs.Start(kind, "load:"+db, title, func(ctx context.Context, log jobs.Log) error {
		if cleanup {
			defer os.Remove(file)
		}
		return c.maria.Load(ctx, log, db, file)
	}, func(err error) {
		detail := ""
		if err != nil {
			detail = firstLineOf(err)
		}
		c.record(context.Background(), call, action, db, detail, err == nil)
	})
}

func (c *Core) mariaRestore(ctx context.Context, call *rpc.Call, req *rpc.MariaDBRestoreReq) (*rpc.JobStartResp, error) {
	path, err := c.maria.BackupPath(req.ID)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	if err := mariadb.ValidDB(req.Database); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	if ok, err := c.maria.Exists(ctx, req.Database); err != nil {
		return nil, dbFail(err)
	} else if !ok {
		return nil, rpc.Invalid("Không có database " + req.Database + ": hãy tạo nó trước")
	}
	j, err := c.loadJob("restore", "Khôi phục "+req.ID+" vào "+req.Database, req.Database, path, false, call, "mariadb.restore")
	if err != nil {
		return nil, dbFail(err)
	}
	return &rpc.JobStartResp{Job: j}, nil
}

// mariaImport receives a .sql or .sql.gz as the raw body, then loads it.
func (c *Core) mariaImport(ctx context.Context, call *rpc.Call, params url.Values, body io.Reader) (any, error) {
	db := params.Get("database")
	if err := mariadb.ValidDB(db); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	if ok, err := c.maria.Exists(ctx, db); err != nil {
		return nil, dbFail(err)
	} else if !ok {
		return nil, rpc.Invalid("Không có database " + db)
	}
	if err := os.MkdirAll(c.maria.BackupDir, 0o700); err != nil {
		return nil, err
	}
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	tmp := filepath.Join(c.maria.BackupDir, ".import-"+hex.EncodeToString(rnd[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(f, io.LimitReader(body, maxImport+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil || n > maxImport || n == 0 {
		os.Remove(tmp)
		if n > maxImport {
			return nil, rpc.NewError(http.StatusRequestEntityTooLarge, "too_large", "File lớn hơn 2 GB")
		}
		if n == 0 {
			return nil, rpc.Invalid("File rỗng")
		}
		return nil, err
	}
	j, err := c.loadJob("import", "Nhập dữ liệu vào "+db, db, tmp, true, call, "mariadb.import")
	if err != nil {
		os.Remove(tmp)
		return nil, dbFail(err)
	}
	return &rpc.JobStartResp{Job: j}, nil
}

func (c *Core) mariaDownload(_ context.Context, _ *rpc.Call, params url.Values) (*rpc.Download, error) {
	id := params.Get("id")
	p, err := c.maria.BackupPath(id)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &rpc.Download{Body: f, Name: id, Size: fi.Size()}, nil
}

// ---- Redis ----

func (c *Core) redisStatus(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.RedisStatus, error) {
	s, err := c.redisSettings(ctx)
	if err != nil {
		return nil, err
	}
	return c.redis.Status(ctx, s), nil
}

func (c *Core) redisSettingsSet(ctx context.Context, call *rpc.Call, req *rpc.RedisSettingsReq) (*rpc.RedisStatus, error) {
	if _, ok := c.redis.Installed(ctx); !ok {
		return nil, errNotInstalled
	}
	s, err := c.redisSettings(ctx)
	if err != nil {
		return nil, err
	}
	s.PasswordEnabled, s.MaxMemoryMB, s.Policy = req.PasswordEnabled, req.MaxMemoryMB, req.Policy
	if req.NewPassword || s.Password == "" {
		if s.Password, err = auth.RandomString(32, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"); err != nil {
			return nil, err
		}
	}
	if err := s.Validate(c.memMB()); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	err = c.redis.Apply(ctx, nil, s)
	detail := strconv.Itoa(s.MaxMemoryMB) + " MB, " + s.Policy + ", mật khẩu " + strconv.FormatBool(s.PasswordEnabled)
	if req.NewPassword {
		detail += ", đổi mật khẩu"
	}
	c.record(ctx, call, "redis.settings", "", detail, err == nil)
	if err != nil {
		return nil, dbFail(err)
	}
	if err := c.db.SetSettingJSON(ctx, keyRedis, s); err != nil {
		return nil, err
	}
	return c.redis.Status(ctx, s), nil
}

// slogLines passes the progress of work nobody watches on to the panel's log.
type slogLines struct{ c *Core }

func (l slogLines) Printf(format string, a ...any) { l.c.log.Info(fmt.Sprintf(format, a...)) }
func (l slogLines) Write(p []byte) (int, error)    { return len(p), nil }

// renewRedisKey replaces the key of Redis's package repository on servers
// where an earlier version of the panel installed the one Redis has since
// revoked. Until that works it is tried again every hour.
func (c *Core) renewRedisKey(ctx context.Context) {
	if c.dev {
		return
	}
	for {
		done, err := c.redis.RenewKey(ctx, slogLines{c})
		if err == nil {
			if done {
				c.record(ctx, nil, "redis.repo_key", "packages.redis.io", "thay khóa ký đã bị Redis thu hồi", true)
			}
			return
		}
		c.log.Warn("renew the Redis repository key", "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}
