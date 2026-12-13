package core

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/goapp"
	"vpanel/internal/jobs"
	"vpanel/internal/mariadb"
	"vpanel/internal/nginx"
	"vpanel/internal/pkgs"
	"vpanel/internal/redisd"
	"vpanel/internal/rpc"
	"vpanel/internal/tail"
)

// App management for MariaDB and Redis: logs, configuration, start at
// boot, uninstall.

// unitOf returns the installed service's systemd unit, or "".
func (c *Core) unitOf(ctx context.Context, name string) string {
	switch name {
	case "mariadb":
		if _, ok := c.maria.Installed(ctx); ok {
			return mariadb.Unit
		}
	case "redis":
		return c.redis.Unit(ctx)
	case "nginx":
		if _, ok := c.web.Installed(ctx); ok {
			return nginx.Unit
		}
	case "php":
		// Every PHP website's php-fpm (journalctl takes the pattern).
		if len(c.php.Installed(ctx)) > 0 {
			return "vpanel-php-*.service"
		}
	}
	return ""
}

func (c *Core) unitEnabled(ctx context.Context, unit string) bool {
	_, err := c.run.Run(ctx, "systemctl", "is-enabled", "--quiet", unit)
	return err == nil
}

func logSources(name string) []string {
	switch name {
	case "mariadb":
		return []string{"journal", "slow"}
	case "nginx":
		return []string{"journal", "error"}
	case "php":
		return []string{"journal"}
	}
	return []string{"journal", "file"}
}

func knownService(name string) bool {
	return name == "mariadb" || name == "redis" || name == "nginx" || name == "php"
}

// ---- logs ----

func (c *Core) serviceLogs(ctx context.Context, _ *rpc.Call, req *rpc.ServiceLogsReq) (*rpc.ServiceLogsResp, error) {
	unit := c.unitOf(ctx, req.Name)
	if unit == "" {
		if !knownService(req.Name) {
			return nil, rpc.ErrNotFound
		}
		return nil, errNotInstalled
	}
	lines := req.Lines
	if lines <= 0 || lines > 2000 {
		lines = 200
	}
	switch req.Source {
	case "", "journal":
		args := []string{"-u", unit, "-o", "json", "--no-pager", "-n", strconv.Itoa(lines)}
		if req.After != "" {
			if !goapp.ValidCursor(req.After) {
				return nil, rpc.Invalid("Con trỏ nhật ký không hợp lệ")
			}
			args = append(args, "--after-cursor="+req.After)
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		res, err := c.run.Run(cctx, "journalctl", args...)
		if err != nil {
			return nil, dbFail(err)
		}
		entries, cursor := goapp.ParseJournal(res.Stdout)
		if cursor == "" {
			cursor = req.After
		}
		return &rpc.ServiceLogsResp{Entries: entries, Cursor: cursor}, nil
	case "slow", "file", "error":
		path := ""
		if req.Source == "error" && req.Name == "nginx" {
			path = nginxErrorLog()
		}
		if req.Source == "slow" && req.Name == "mariadb" {
			path = mariadb.SlowLog
		}
		if req.Source == "file" && req.Name == "redis" {
			path = c.redis.LogFile(ctx)
		}
		if path == "" {
			return nil, rpc.Invalid("Nguồn nhật ký không hợp lệ cho ứng dụng này")
		}
		if !tail.ValidCursor(req.After) {
			return nil, rpc.Invalid("Con trỏ nhật ký không hợp lệ")
		}
		got, cursor, err := tail.Read(path, lines, req.After)
		if err != nil {
			return nil, dbFail(err)
		}
		out := &rpc.ServiceLogsResp{Entries: make([]rpc.LogEntry, 0, len(got)), Cursor: cursor}
		for _, l := range got {
			out.Entries = append(out.Entries, rpc.LogEntry{Priority: linePriority(req.Source, l), Message: l})
		}
		return out, nil
	}
	return nil, rpc.Invalid("Nguồn nhật ký không hợp lệ")
}

// linePriority grades a log file line. Redis marks warnings with " # "
// after the timestamp; the slow query log has no levels.
func linePriority(source, l string) int {
	if source == "file" {
		if _, rest, ok := strings.Cut(l, " # "); ok && rest != "" {
			return 4
		}
	}
	return 6
}

// ---- configuration ----

func (c *Core) serviceConfig(ctx context.Context, _ *rpc.Call, req *rpc.ServiceReq) (*rpc.ServiceConfig, error) {
	switch req.Name {
	case "mariadb":
		if _, ok := c.maria.Installed(ctx); !ok {
			return nil, errNotInstalled
		}
		auto := mariadb.DefaultOptions(c.mariaTuning())
		return &rpc.ServiceConfig{
			Params:        mariadb.Params(auto, c.mariaOverrides(ctx), c.memMB()),
			Custom:        mariadb.Custom(),
			CustomPath:    mariadb.CustomPath,
			CustomHelp:    mariadb.CustomHelp,
			Effective:     mariadb.Effective(),
			EffectivePath: mariadb.ConfPath,
		}, nil
	case "nginx":
		if _, ok := c.web.Installed(ctx); !ok {
			return nil, errNotInstalled
		}
		return c.nginxConfig(ctx), nil
	case "redis":
		if _, ok := c.redis.Installed(ctx); !ok {
			return nil, errNotInstalled
		}
		s, err := c.redisSettings(ctx)
		if err != nil {
			return nil, err
		}
		panel, custom := c.redis.Paths(ctx)
		eff := c.redis.Effective(ctx)
		if s.PasswordEnabled && s.Password != "" {
			eff = strings.ReplaceAll(eff, s.Password, "••••••••")
		}
		return &rpc.ServiceConfig{
			Params:        redisd.Params(s, c.memMB()),
			Custom:        c.redis.Custom(ctx),
			CustomPath:    custom,
			CustomHelp:    redisd.CustomHelp,
			Effective:     eff,
			EffectivePath: panel,
		}, nil
	}
	return nil, rpc.ErrNotFound
}

func (c *Core) serviceConfigSet(ctx context.Context, call *rpc.Call, req *rpc.ServiceConfigSetReq) (*rpc.ServiceConfig, error) {
	if c.installRunning() {
		return nil, errJobBusy
	}
	vals := map[string]string{}
	for k, v := range req.Values {
		if v != "" {
			vals[k] = v
		}
	}
	switch req.Name {
	case "nginx":
		if _, ok := c.web.Installed(ctx); !ok {
			return nil, errNotInstalled
		}
		if err := c.nginxConfigSet(ctx, call, vals, req.Custom); err != nil {
			return nil, err
		}
	case "mariadb":
		if _, ok := c.maria.Installed(ctx); !ok {
			return nil, errNotInstalled
		}
		if err := mariadb.ValidCustom(req.Custom); err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		o, err := mariadb.ApplyOverrides(mariadb.DefaultOptions(c.mariaTuning()), vals, c.memMB())
		if err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		err = c.maria.ApplyAll(ctx, o, req.Custom)
		c.record(ctx, call, "mariadb.config", "", overridesText(vals), err == nil)
		if err != nil {
			return nil, dbFail(err)
		}
		if err := c.db.SetSettingJSON(ctx, keyMariaOverrides, vals); err != nil {
			return nil, err
		}
	case "redis":
		if _, ok := c.redis.Installed(ctx); !ok {
			return nil, errNotInstalled
		}
		if err := redisd.ValidCustom(req.Custom); err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		s, err := c.redisSettings(ctx)
		if err != nil {
			return nil, err
		}
		if s, err = redisd.ApplyValues(s, vals, c.memMB()); err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		err = c.redis.ApplyAll(ctx, nil, s, req.Custom)
		c.record(ctx, call, "redis.config", "", overridesText(vals), err == nil)
		if err != nil {
			return nil, dbFail(err)
		}
		if err := c.db.SetSettingJSON(ctx, keyRedis, s); err != nil {
			return nil, err
		}
	default:
		return nil, rpc.ErrNotFound
	}
	return c.serviceConfig(ctx, call, &rpc.ServiceReq{Name: req.Name})
}

func overridesText(v map[string]string) string {
	if len(v) == 0 {
		return "tất cả tự động"
	}
	var parts []string
	for k, x := range v {
		parts = append(parts, k+"="+x)
	}
	return strings.Join(parts, ", ")
}

// ---- uninstall ----

func (c *Core) serviceUninstall(ctx context.Context, call *rpc.Call, req *rpc.ServiceUninstallReq) (*rpc.JobStartResp, error) {
	if req.Name == "php" {
		return nil, rpc.Invalid("PHP được gỡ theo từng phiên bản trong Ứng dụng → PHP")
	}
	if c.installRunning() {
		return nil, errJobBusy
	}
	unit := c.unitOf(ctx, req.Name)
	if unit == "" {
		if !knownService(req.Name) {
			return nil, rpc.ErrNotFound
		}
		return nil, errNotInstalled
	}
	keep := req.KeepData
	var fn func(context.Context, jobs.Log) error
	switch req.Name {
	case "nginx":
		// Sites and certificates stay in the panel; reinstalling brings
		// them back.
		fn = func(ctx context.Context, log jobs.Log) error { return c.web.Uninstall(ctx, log) }
	case "mariadb":
		fn = func(ctx context.Context, log jobs.Log) error {
			if !keep {
				// A last copy of every database, kept with the other
				// backups. No copy, no deletion.
				dbs, err := c.maria.AppDatabases(ctx)
				if err != nil {
					return errors.New("không đọc được danh sách database để sao lưu trước khi xóa (MariaDB có đang chạy?). Hãy khởi động MariaDB hoặc chọn giữ dữ liệu: " + err.Error())
				}
				for _, db := range dbs {
					log.Printf("Sao lưu %s", db)
					if _, err := c.maria.Backup(ctx, log, db, false); err != nil {
						return errors.New("sao lưu trước khi gỡ thất bại, chưa gỡ gì: " + err.Error())
					}
				}
			}
			err := c.uninstall(ctx, log, unit, mariaPackages, "/var/lib/mysql", keep)
			if err == nil && !keep {
				for _, f := range []string{mariadb.ConfPath, mariadb.CustomPath, mariadb.DropInPath} {
					_ = os.Remove(f)
				}
				_, _ = c.run.Run(ctx, "systemctl", "daemon-reload")
				_, _ = c.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", keyMariaOverrides)
				// The accounts went with the data.
				_, _ = c.db.ExecContext(ctx, "DELETE FROM mariadb_passwords")
			}
			return err
		}
	case "redis":
		pk := c.redis.Packages(ctx)
		dir := c.redis.DataDir(ctx)
		fn = func(ctx context.Context, log jobs.Log) error {
			if err := c.uninstall(ctx, log, unit, pk, dir, keep); err != nil {
				return err
			}
			if !keep {
				_, _ = c.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", keyRedis)
				_ = os.Remove(redisd.DropInPath(unit))
				_, _ = c.run.Run(ctx, "systemctl", "daemon-reload")
			}
			return nil
		}
	}
	detail := "giữ dữ liệu"
	if !keep {
		detail = "xóa dữ liệu"
	}
	j, err := c.jobs.Start("uninstall", "install:"+req.Name, "Gỡ "+req.Name, fn, func(err error) {
		d := detail
		if err != nil {
			d += ": " + firstLineOf(err)
		}
		c.record(context.Background(), call, "service.uninstall", req.Name, d, err == nil)
	})
	if err != nil {
		return nil, dbFail(err)
	}
	return &rpc.JobStartResp{Job: j}, nil
}

// mariaPackages are removed on uninstall (those that are installed).
var mariaPackages = []string{"mariadb-server", "mariadb-server-core", "mariadb-client", "mariadb-client-core"}

// uninstall stops a service and removes its packages; without keep, its
// data directory too (only the two known directories are ever removed).
func (c *Core) uninstall(ctx context.Context, log jobs.Log, unit string, packages []string, dataDir string, keep bool) error {
	log.Printf("Dừng %s", unit)
	_, _ = c.run.Run(ctx, "systemctl", "disable", "--now", unit)
	pk := pkgs.New(c.run)
	if err := pk.Remove(ctx, log, packages...); err != nil {
		return err
	}
	if keep {
		log.Printf("Giữ lại dữ liệu ở %s", dataDir)
		return nil
	}
	switch dataDir {
	case "/var/lib/mysql", "/var/lib/redis", "/var/lib/valkey":
		log.Printf("Xóa dữ liệu ở %s", dataDir)
		return os.RemoveAll(dataDir)
	}
	return nil
}
