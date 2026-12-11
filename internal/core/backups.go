package core

// Backup tasks. A run makes the backup on this VPS (a .tar.gz of folders
// of /www/wwwroot, or one .sql.gz per MariaDB database), records it in the
// backups table, copies it to the task's storages (S3, SFTP), and then
// keeps the last Keep backups of the task (per database), wherever they are.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"

	"vpanel/internal/files"
	"vpanel/internal/jobs"
	"vpanel/internal/mariadb"
	"vpanel/internal/remote"
	"vpanel/internal/rpc"
	"vpanel/internal/schedule"
	"vpanel/internal/sysinfo"
	"vpanel/internal/validate"
)

const (
	backupTimeoutDef = 6 * 3600
	backupTimeoutMax = 86400
	keepDef          = 7
	keepMax          = 365
	maxSources       = 20
	maxExclude       = 50
	maxTaskTargets   = 10
	maxBackupTargets = 20
	remoteTimeout    = 2 * time.Minute

	keyDefaultBackupTask = "tasks.default_mariadb"
)

var (
	reFilesBackup = regexp.MustCompile(`^files_t[0-9]{1,12}_[0-9]{8}-[0-9]{6}\.tar\.gz$`)
	reBucket      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	rePrefix      = regexp.MustCompile(`^[A-Za-z0-9._/-]{0,200}$`)
	reSSHUser     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@-]{0,63}$`)
	errNoBackup   = rpc.NewError(404, "not_found", "Không tìm thấy bản sao lưu")
	errNoTarget   = rpc.NewError(404, "not_found", "Không tìm thấy nơi lưu trữ")
)

func isBackupKind(k string) bool { return k == rpc.TaskBackupFiles || k == rpc.TaskBackupMariaDB }

func (c *Core) filesBackupDir() string { return filepath.Join(c.paths.DataDir, "backups", "files") }
func (c *Core) backupTmpDir() string   { return filepath.Join(c.paths.DataDir, "backups", "tmp") }

// localBackupPath is where a backup's copy on this VPS is (or would be).
func (c *Core) localBackupPath(b rpc.Backup) (string, error) {
	switch {
	case b.Kind == "files" && reFilesBackup.MatchString(b.Name):
		return filepath.Join(c.filesBackupDir(), b.Name), nil
	case b.Kind == "mariadb" && mariadb.ValidBackupID(b.Name):
		return filepath.Join(c.maria.BackupDir, b.Name), nil
	}
	return "", errors.New("tên bản sao lưu không hợp lệ")
}

// ---- run log ----

// runLog is the output of a backup run, readable while it runs.
type runLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *runLog) add(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.b.Len() > 2*maxTaskLog {
		tail := l.b.String()[l.b.Len()-maxTaskLog:]
		l.b.Reset()
		l.b.WriteString("… (bớt phần đầu)\n" + tail)
	}
	l.b.WriteString(s)
}

func (l *runLog) Printf(format string, a ...any) { l.add(fmt.Sprintf(format, a...) + "\n") }
func (l *runLog) Write(p []byte) (int, error)    { l.add(string(p)); return len(p), nil }
func (l *runLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (r *taskRunner) liveLog(run int64) *runLog {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live == nil {
		r.live = map[int64]*runLog{}
	}
	l := &runLog{}
	r.live[run] = l
	return l
}

func (r *taskRunner) liveText(run int64) (string, bool) {
	r.mu.Lock()
	l, ok := r.live[run]
	r.mu.Unlock()
	if !ok {
		return "", false
	}
	return l.String(), true
}

func (r *taskRunner) dropLive(run int64) {
	r.mu.Lock()
	delete(r.live, run)
	r.mu.Unlock()
}

// ctxWriter stops a long write (packing a big folder) when ctx ends.
type ctxWriter struct {
	ctx context.Context
	w   io.Writer
}

func (w ctxWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.w.Write(p)
}

// ---- checking a backup task ----

func clearBackupFields(s *rpc.TaskSettings) {
	s.Sources, s.Exclude, s.Databases, s.Targets = nil, nil, nil, nil
	s.Keep, s.KeepLocal = 0, false
}

func (c *Core) checkBackupTask(ctx context.Context, s *rpc.TaskSettings) error {
	s.Command, s.URL, s.Method, s.Action, s.Target, s.Days, s.Pattern = "", "", "", "", "", 0, ""
	s.AllowLocal = false
	if s.Keep == 0 {
		s.Keep = keepDef
	}
	if s.Keep < 1 || s.Keep > keepMax {
		return rpc.Invalid(fmt.Sprintf("Số bản giữ lại phải từ 1 đến %d", keepMax))
	}
	if s.TimeoutSec == 0 {
		s.TimeoutSec = backupTimeoutDef
	}
	if s.TimeoutSec < 60 || s.TimeoutSec > backupTimeoutMax {
		return rpc.Invalid(fmt.Sprintf("Thời gian chạy tối đa phải từ 60 đến %d giây", backupTimeoutMax))
	}
	seen := map[int64]bool{}
	targets := []int64{}
	for _, id := range s.Targets {
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, err := c.loadTarget(ctx, id); err != nil {
			return rpc.Invalid("Nơi lưu trữ đã chọn không còn tồn tại")
		}
		targets = append(targets, id)
	}
	if len(targets) > maxTaskTargets {
		return rpc.Invalid(fmt.Sprintf("Chọn tối đa %d nơi lưu trữ", maxTaskTargets))
	}
	s.Targets = targets
	if len(targets) == 0 {
		s.KeepLocal = true // nowhere else to keep it
	}
	switch s.Kind {
	case rpc.TaskBackupFiles:
		s.Databases = nil
		if len(s.Sources) == 0 {
			return rpc.Invalid("Hãy chọn ít nhất một thư mục cần sao lưu")
		}
		if len(s.Sources) > maxSources {
			return rpc.Invalid(fmt.Sprintf("Tối đa %d thư mục", maxSources))
		}
		src := []string{}
		dup := map[string]bool{}
		for _, p := range s.Sources {
			rel, err := files.Rel(strings.TrimSpace(p))
			if err != nil || !strings.Contains(rel, "/") {
				return rpc.Invalid("Thư mục cần sao lưu phải nằm bên trong " + files.Display + ": " + validate.Clip(p, 100))
			}
			abs := files.Display + strings.TrimPrefix(rel, "wwwroot")
			if !dup[abs] {
				dup[abs] = true
				src = append(src, abs)
			}
		}
		s.Sources = src
		ex := []string{}
		for _, p := range s.Exclude {
			if p = strings.TrimSpace(p); p != "" {
				ex = append(ex, p)
			}
		}
		if len(ex) > maxExclude {
			return rpc.Invalid(fmt.Sprintf("Tối đa %d mẫu loại trừ", maxExclude))
		}
		if err := files.CheckExclude(ex); err != nil {
			return rpc.Invalid(err.Error())
		}
		s.Exclude = ex
	case rpc.TaskBackupMariaDB:
		s.Sources, s.Exclude = nil, nil
		dbs := []string{}
		dup := map[string]bool{}
		for _, d := range s.Databases {
			if err := mariadb.ValidDB(d); err != nil {
				return rpc.Invalid(err.Error())
			}
			if !dup[d] {
				dup[d] = true
				dbs = append(dbs, d)
			}
		}
		s.Databases = dbs
	}
	return nil
}

// ---- running ----

func (c *Core) execBackup(ctx context.Context, t rpc.Task, run int64) (string, error) {
	log := c.tasks.liveLog(run)
	defer c.tasks.dropLive(run)
	var made []rpc.Backup
	var err error
	if t.Kind == rpc.TaskBackupFiles {
		var b rpc.Backup
		if b, err = c.backupFiles(ctx, t, log); err == nil {
			made = append(made, b)
		}
	} else {
		made, err = c.backupMariaDB(ctx, t, log)
	}
	var copyErrs []string
	for i := range made {
		b := &made[i]
		if b.ID, err = c.recordBackup(ctx, *b); err != nil {
			return log.String(), err
		}
		if cerr := c.copyBackup(ctx, t, b, log); cerr != nil {
			copyErrs = append(copyErrs, cerr.Error())
		}
	}
	if err != nil {
		return log.String(), err
	}
	if len(copyErrs) > 0 {
		// Older copies stay until a run succeeds: while a storage is
		// failing they may be the only copies off this VPS.
		log.Printf("Giữ nguyên các bản cũ cho tới khi chép thành công")
		return log.String(), errors.New("Đã sao lưu trên VPS nhưng chưa chép được lên nơi lưu trữ: " + strings.Join(copyErrs, "; "))
	}
	if len(made) > 0 {
		c.pruneBackups(ctx, t, log)
	}
	return log.String(), nil
}

func fileSHA256(name string) (string, int64, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

func (c *Core) backupFiles(ctx context.Context, t rpc.Task, log *runLog) (rpc.Backup, error) {
	dir := c.filesBackupDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return rpc.Backup{}, err
	}
	var est int64
	for _, src := range t.Sources {
		sz, err := c.fs.Size(src)
		if err != nil {
			return rpc.Backup{}, fmt.Errorf("Không đọc được %s: %s", src, errText(err))
		}
		est += sz.Bytes
	}
	log.Printf("Nguồn: %s (%s)", strings.Join(t.Sources, ", "), sizeText(est))
	if len(t.Exclude) > 0 {
		log.Printf("Loại trừ: %s", strings.Join(t.Exclude, ", "))
	}
	if free := sysinfo.FreeBytes(dir); free >= 0 && free < est+est/10 {
		return rpc.Backup{}, fmt.Errorf("Ổ đĩa chỉ còn trống %s, chưa chắc đủ cho bản sao lưu (dữ liệu gốc %s). "+
			"Hãy giải phóng ổ đĩa, loại trừ thư mục lớn, hoặc chép lên nơi lưu ngoài và bớt số bản giữ lại", sizeText(free), sizeText(est))
	}
	now := c.now()
	name, path := "", ""
	// Two runs in the same second (a manual run right after a scheduled
	// one) must not share a name.
	for i := 0; i < 60; i++ {
		name = fmt.Sprintf("files_t%d_%s.tar.gz", t.ID, now.Add(time.Duration(i)*time.Second).Format("20060102-150405"))
		path = filepath.Join(dir, name)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			break
		}
	}
	f, err := os.OpenFile(path+".tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return rpc.Backup{}, err
	}
	h := sha256.New()
	var size countingWriter
	st, err := c.fs.WriteBackup(ctxWriter{ctx, io.MultiWriter(f, h, &size)}, t.Sources, t.Exclude)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(path+".tmp", path)
	}
	if err != nil {
		os.Remove(path + ".tmp")
		if ctx.Err() != nil {
			return rpc.Backup{}, errors.New("Quá thời gian chạy cho phép, đã dừng sao lưu")
		}
		return rpc.Backup{}, fmt.Errorf("Không tạo được bản sao lưu: %s", errText(err))
	}
	log.Printf("Đã nén %d file (%s) thành %s (%s)", st.Files, sizeText(st.Bytes), name, sizeText(int64(size)))
	return rpc.Backup{TaskID: t.ID, TaskName: t.Name, Kind: "files", Name: name, Size: int64(size),
		SHA256: hex.EncodeToString(h.Sum(nil)), Created: now.Unix(), Local: true}, nil
}

type countingWriter int64

func (w *countingWriter) Write(p []byte) (int, error) {
	*w += countingWriter(len(p))
	return len(p), nil
}

func (c *Core) backupMariaDB(ctx context.Context, t rpc.Task, log *runLog) ([]rpc.Backup, error) {
	if _, ok := c.maria.Installed(ctx); !ok {
		if len(t.Databases) == 0 {
			log.Printf("MariaDB chưa được cài: không có gì để sao lưu")
			return nil, nil
		}
		return nil, errors.New("MariaDB chưa được cài")
	}
	dbs := t.Databases
	if len(dbs) == 0 {
		var err error
		if dbs, err = c.maria.AppDatabases(ctx); err != nil {
			return nil, err
		}
		if len(dbs) == 0 {
			log.Printf("Chưa có database nào để sao lưu")
			return nil, nil
		}
	}
	var made []rpc.Backup
	var failed []string
	for _, db := range dbs {
		if ok, err := c.maria.Exists(ctx, db); err == nil && !ok {
			log.Printf("Không còn database %s: bỏ qua", db)
			failed = append(failed, db+" (không còn)")
			continue
		}
		name, err := c.maria.BackupForTask(ctx, log, db, t.ID)
		if err != nil {
			log.Printf("Sao lưu %s thất bại: %s", db, firstLineOf(err))
			failed = append(failed, db)
			if ctx.Err() != nil {
				break
			}
			continue
		}
		sum, size, err := fileSHA256(filepath.Join(c.maria.BackupDir, name))
		if err != nil {
			return made, err
		}
		made = append(made, rpc.Backup{TaskID: t.ID, TaskName: t.Name, Kind: "mariadb", Database: db, Name: name,
			Size: size, SHA256: sum, Created: c.now().Unix(), Local: true})
	}
	if n := c.maria.PruneAuto(); n > 0 {
		log.Printf("Đã xóa %d bản sao lưu tự động cũ (của bản panel trước)", n)
	}
	if len(failed) > 0 {
		return made, errors.New("Không sao lưu được: " + strings.Join(failed, ", "))
	}
	return made, nil
}

// ---- the backups table ----

const backupCols = "id, task_id, task_name, kind, database, name, size, sha256, created, local, targets"

func scanBackup(sc scanner) (rpc.Backup, error) {
	var b rpc.Backup
	var local int
	var targets string
	err := sc.Scan(&b.ID, &b.TaskID, &b.TaskName, &b.Kind, &b.Database, &b.Name, &b.Size, &b.SHA256, &b.Created, &local, &targets)
	b.Local = local == 1
	b.Targets = []int64{}
	_ = json.Unmarshal([]byte(targets), &b.Targets)
	return b, err
}

func (c *Core) queryBackups(ctx context.Context, where string, args ...any) ([]rpc.Backup, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT "+backupCols+" FROM backups "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rpc.Backup{}
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (c *Core) loadBackup(ctx context.Context, id int64) (rpc.Backup, error) {
	b, err := scanBackup(c.db.QueryRowContext(ctx, "SELECT "+backupCols+" FROM backups WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return b, errNoBackup
	}
	return b, err
}

func (c *Core) recordBackup(ctx context.Context, b rpc.Backup) (int64, error) {
	res, err := c.db.ExecContext(context.WithoutCancel(ctx),
		"INSERT INTO backups(task_id, task_name, kind, database, name, size, sha256, created, local, targets) VALUES(?, ?, ?, ?, ?, ?, ?, ?, 1, '[]')",
		b.TaskID, b.TaskName, b.Kind, b.Database, b.Name, b.Size, b.SHA256, b.Created)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// saveBackupPlaces stores where a backup's copies are; one with none left
// is forgotten.
func (c *Core) saveBackupPlaces(ctx context.Context, b rpc.Backup) error {
	ctx = context.WithoutCancel(ctx)
	if !b.Local && len(b.Targets) == 0 {
		_, err := c.db.ExecContext(ctx, "DELETE FROM backups WHERE id = ?", b.ID)
		return err
	}
	raw, _ := json.Marshal(b.Targets)
	_, err := c.db.ExecContext(ctx, "UPDATE backups SET local = ?, targets = ? WHERE id = ?", boolInt(b.Local), string(raw), b.ID)
	return err
}

// copyBackup copies a new backup to the task's storages, then drops the
// local copy when the task keeps none and every copy succeeded.
func (c *Core) copyBackup(ctx context.Context, t rpc.Task, b *rpc.Backup, log *runLog) error {
	if len(t.Targets) == 0 {
		return nil
	}
	path, err := c.localBackupPath(*b)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var errs []string
	for _, id := range t.Targets {
		tc, err := c.loadTarget(ctx, id)
		if err != nil {
			errs = append(errs, fmt.Sprintf("nơi lưu #%d không còn", id))
			continue
		}
		log.Printf("Chép %s lên %s…", b.Name, tc.Name)
		start := time.Now()
		err = c.withStore(ctx, tc, func(s remote.Store) error { return s.Put(ctx, b.Name, f, b.Size) })
		if err != nil {
			log.Printf("  lỗi: %s", firstLineOf(err))
			errs = append(errs, tc.Name+": "+firstLineOf(err))
			continue
		}
		log.Printf("  xong trong %s", time.Since(start).Round(time.Second))
		b.Targets = append(b.Targets, id)
		_ = c.saveBackupPlaces(ctx, *b)
	}
	f.Close() // before removing it (Windows refuses an open file)
	if !t.KeepLocal && len(errs) == 0 {
		if err := os.Remove(path); err == nil {
			b.Local = false
			_ = c.saveBackupPlaces(ctx, *b)
			log.Printf("Đã xóa bản trên VPS: chỉ giữ ở nơi lưu ngoài")
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// pruneBackups keeps the newest Keep backups of the task, per database.
func (c *Core) pruneBackups(ctx context.Context, t rpc.Task, log *runLog) {
	ctx = context.WithoutCancel(ctx)
	all, err := c.queryBackups(ctx, "WHERE task_id = ? ORDER BY database, created DESC, id DESC", t.ID)
	if err != nil {
		return
	}
	count := map[string]int{}
	for _, b := range all {
		count[b.Database]++
		if count[b.Database] <= t.Keep {
			continue
		}
		if err := c.removeBackup(ctx, b); err != nil {
			log.Printf("Chưa xóa hết bản cũ %s: %s", b.Name, firstLineOf(err))
		} else {
			log.Printf("Đã xóa bản cũ %s (giữ %d bản)", b.Name, t.Keep)
		}
	}
}

// removeBackup deletes every copy of b. Copies that could not be deleted
// stay recorded.
func (c *Core) removeBackup(ctx context.Context, b rpc.Backup) error {
	var errs []string
	if b.Local {
		if p, err := c.localBackupPath(b); err == nil {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, "VPS: "+err.Error())
			} else {
				b.Local = false
			}
		}
	}
	left := []int64{}
	for _, id := range b.Targets {
		tc, err := c.loadTarget(ctx, id)
		if err != nil {
			continue // the storage is gone: nothing more to do here
		}
		if err := c.withStore(ctx, tc, func(s remote.Store) error { return s.Delete(ctx, b.Name) }); err != nil {
			errs = append(errs, tc.Name+": "+firstLineOf(err))
			left = append(left, id)
		}
	}
	b.Targets = left
	if err := c.saveBackupPlaces(ctx, b); err != nil {
		return err
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// forgetLocalBackup is told that a dump was deleted from the database page.
func (c *Core) forgetLocalBackup(ctx context.Context, name string) {
	bs, err := c.queryBackups(ctx, "WHERE name = ?", name)
	if err != nil || len(bs) == 0 {
		return
	}
	bs[0].Local = false
	_ = c.saveBackupPlaces(ctx, bs[0])
}

// ---- RPC: backups ----

func (c *Core) backupsList(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.BackupsResp, error) {
	all, err := c.queryBackups(ctx, "ORDER BY created DESC, id DESC LIMIT 2000")
	if err != nil {
		return nil, err
	}
	out := &rpc.BackupsResp{Backups: make([]rpc.Backup, 0, len(all)), FreeBytes: sysinfo.FreeBytes(c.paths.DataDir)}
	for _, b := range all {
		// A local copy removed by hand is no longer offered.
		if b.Local {
			if p, err := c.localBackupPath(b); err == nil {
				if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
					b.Local = false
					_ = c.saveBackupPlaces(ctx, b)
					if len(b.Targets) == 0 {
						continue
					}
				}
			}
		}
		out.Backups = append(out.Backups, b)
	}
	if out.Targets, err = c.targetViews(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Core) backupsDelete(ctx context.Context, call *rpc.Call, req *rpc.BackupIDReq) (*rpc.Empty, error) {
	b, err := c.loadBackup(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()
	err = c.removeBackup(cctx, b)
	c.record(ctx, call, "backup.delete", b.Name, "", err == nil)
	if err != nil {
		return nil, rpc.Invalid("Chưa xóa được hết các bản: " + firstLineOf(err))
	}
	return &rpc.Empty{}, nil
}

// backupFile gives a readable copy of b: the local one, or one fetched from
// a storage into a temporary file (cleanup removes it).
func (c *Core) backupFile(ctx context.Context, b rpc.Backup, from int64, log jobs.Log) (path string, cleanup func(), err error) {
	if b.Local && from == 0 {
		p, err := c.localBackupPath(b)
		if err != nil {
			return "", nil, err
		}
		if _, err := os.Stat(p); err == nil {
			return p, func() {}, nil
		}
	}
	id := from
	if id == 0 {
		if len(b.Targets) == 0 {
			return "", nil, errors.New("bản sao lưu không còn trên VPS lẫn nơi lưu ngoài")
		}
		id = b.Targets[0]
	}
	tc, err := c.loadTarget(ctx, id)
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(c.backupTmpDir(), 0o700); err != nil {
		return "", nil, err
	}
	tmp := filepath.Join(c.backupTmpDir(), b.Name)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", nil, err
	}
	log.Printf("Tải %s về từ %s…", b.Name, tc.Name)
	err = c.withStore(ctx, tc, func(s remote.Store) error { return s.Get(ctx, b.Name, f) })
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return "", nil, fmt.Errorf("không tải được từ %s: %s", tc.Name, firstLineOf(err))
	}
	return tmp, func() { os.Remove(tmp) }, nil
}

func (c *Core) backupsRestore(ctx context.Context, call *rpc.Call, req *rpc.BackupRestoreReq) (*rpc.JobStartResp, error) {
	b, err := c.loadBackup(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if req.From != 0 && !containsID(b.Targets, req.From) {
		return nil, rpc.Invalid("Bản sao lưu không có ở nơi lưu trữ đã chọn")
	}
	var title, target string
	switch b.Kind {
	case "files":
		if req.Dest == "" {
			req.Dest = files.Display
		}
		if _, err := files.Rel(req.Dest); err != nil {
			return nil, rpc.Invalid("Thư mục khôi phục phải nằm trong " + files.Display)
		}
		target, title = req.Dest, "Khôi phục "+b.Name+" vào "+req.Dest
	case "mariadb":
		if req.Database == "" {
			req.Database = b.Database
		}
		if err := mariadb.ValidDB(req.Database); err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		if ok, err := c.maria.Exists(ctx, req.Database); err != nil {
			return nil, dbFail(err)
		} else if !ok {
			return nil, rpc.Invalid("Không có database " + req.Database + ": hãy tạo nó trước")
		}
		target, title = req.Database, "Khôi phục "+b.Name+" vào database "+req.Database
	default:
		return nil, errNoBackup
	}
	j, err := c.jobs.Start("restore", "backup-restore", title, func(ctx context.Context, log jobs.Log) error {
		path, cleanup, err := c.backupFile(ctx, b, req.From, log)
		if err != nil {
			return err
		}
		defer cleanup()
		if b.SHA256 != "" {
			log.Printf("Kiểm tra SHA-256…")
			if sum, _, err := fileSHA256(path); err != nil {
				return err
			} else if sum != b.SHA256 {
				return errors.New("bản sao lưu đã bị thay đổi hoặc hỏng (SHA-256 không khớp): không khôi phục")
			}
		}
		if b.Kind == "mariadb" {
			return c.maria.Load(ctx, log, target, path)
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		log.Printf("Giải nén vào %s…", target)
		res, err := c.fs.RestoreArchive(f, fi.Size(), target, req.Overwrite)
		if err != nil {
			return errors.New(errText(err))
		}
		log.Printf("Đã khôi phục %d file", res.Files)
		if len(res.Skipped) > 0 {
			log.Printf("Giữ nguyên %d file đã có (không chọn ghi đè), ví dụ: %s", len(res.Skipped), strings.Join(res.Skipped[:min(5, len(res.Skipped))], ", "))
		}
		return nil
	}, func(err error) {
		detail := target
		if err != nil {
			detail += ": " + firstLineOf(err)
		}
		c.record(context.Background(), call, "backup.restore", b.Name, detail, err == nil)
	})
	if err != nil {
		return nil, rpc.Invalid(errText(err))
	}
	return &rpc.JobStartResp{Job: j}, nil
}

func containsID(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func (c *Core) backupsDownload(ctx context.Context, call *rpc.Call, params url.Values) (*rpc.Download, error) {
	id, _ := strconv.ParseInt(params.Get("id"), 10, 64)
	b, err := c.loadBackup(ctx, id)
	if err != nil {
		return nil, err
	}
	c.record(ctx, call, "backup.download", b.Name, "", true)
	if b.Local {
		if p, err := c.localBackupPath(b); err == nil {
			if f, err := os.Open(p); err == nil {
				fi, err := f.Stat()
				if err == nil {
					return &rpc.Download{Body: f, Name: b.Name, Size: fi.Size()}, nil
				}
				f.Close()
			}
		}
	}
	if len(b.Targets) == 0 {
		return nil, errNoBackup
	}
	// Streamed from the storage as it arrives.
	tc, err := c.loadTarget(ctx, b.Targets[0])
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	go func() {
		err := c.withStore(c.tasks.ctx, tc, func(s remote.Store) error { return s.Get(c.tasks.ctx, b.Name, pw) })
		pw.CloseWithError(err)
	}()
	return &rpc.Download{Body: pr, Name: b.Name, Size: b.Size}, nil
}

// ---- storages ----

// targetConf is a storage as stored: its settings with the secrets.
type targetConf struct {
	rpc.BackupTarget
	PrivateKey string `json:"private_key,omitempty"`
	HostKey    string `json:"host_key,omitempty"`
}

func (c *Core) loadTarget(ctx context.Context, id int64) (targetConf, error) {
	var tc targetConf
	var raw string
	var created int64
	err := c.db.QueryRowContext(ctx, "SELECT config, created_at FROM backup_targets WHERE id = ?", id).Scan(&raw, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return tc, errNoTarget
	}
	if err != nil {
		return tc, err
	}
	if err := json.Unmarshal([]byte(raw), &tc); err != nil {
		return tc, err
	}
	tc.ID, tc.Created = id, created
	return tc, nil
}

func (c *Core) allTargets(ctx context.Context) ([]targetConf, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT id FROM backup_targets ORDER BY id")
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []targetConf{}
	for _, id := range ids {
		tc, err := c.loadTarget(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, tc)
	}
	return out, nil
}

// view is a storage as the page sees it: no secrets.
func (tc targetConf) view() rpc.BackupTarget {
	v := tc.BackupTarget
	v.HasSecret = v.SecretKey != "" || v.Password != "" || tc.PrivateKey != ""
	v.SecretKey, v.Password, v.ResetHostKey = "", "", false
	if tc.PrivateKey != "" {
		if signer, err := ssh.ParsePrivateKey([]byte(tc.PrivateKey)); err == nil {
			v.PublicKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " vpanel-backup"
		}
	}
	if tc.HostKey != "" {
		v.HostFingerprint = remote.Fingerprint(tc.HostKey)
	}
	return v
}

func (c *Core) targetViews(ctx context.Context) ([]rpc.BackupTarget, error) {
	all, err := c.allTargets(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]rpc.BackupTarget, 0, len(all))
	for _, tc := range all {
		out = append(out, tc.view())
	}
	return out, nil
}

// openStore connects to a storage. pin accepts an SFTP server's key when
// none is pinned yet and returns it.
func (c *Core) openStore(ctx context.Context, tc targetConf, pin bool) (remote.Store, string, error) {
	switch tc.Kind {
	case rpc.TargetS3:
		s, err := remote.NewS3(remote.S3Config{Endpoint: tc.Endpoint, Region: tc.Region, Bucket: tc.Bucket, Prefix: tc.Prefix,
			AccessKey: tc.AccessKey, SecretKey: tc.SecretKey, PathStyle: tc.PathStyle})
		return s, "", err
	case rpc.TargetSFTP:
		return remote.DialSFTP(ctx, remote.SFTPConfig{Host: tc.Host, Port: tc.Port, User: tc.User, Password: tc.Password,
			PrivateKey: tc.PrivateKey, HostKey: tc.HostKey, Dir: tc.Dir}, pin)
	}
	return nil, "", errors.New("loại nơi lưu trữ không hợp lệ")
}

func (c *Core) withStore(ctx context.Context, tc targetConf, fn func(remote.Store) error) error {
	s, _, err := c.openStore(ctx, tc, false)
	if err != nil {
		return err
	}
	defer s.Close()
	return fn(s)
}

func (c *Core) backupTargets(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.BackupTargetsResp, error) {
	ts, err := c.targetViews(ctx)
	if err != nil {
		return nil, err
	}
	return &rpc.BackupTargetsResp{Targets: ts}, nil
}

// checkTarget validates what the page sent, keeping the stored secrets
// where a field was left empty.
func (c *Core) checkTarget(req *rpc.BackupTarget, old *targetConf) (targetConf, error) {
	tc := targetConf{BackupTarget: *req}
	tc.Name = strings.TrimSpace(tc.Name)
	if tc.Name == "" || utf8.RuneCountInString(tc.Name) > 64 || !validate.Printable(tc.Name, 256) {
		return tc, rpc.Invalid("Hãy đặt tên (tối đa 64 ký tự)")
	}
	tc.PublicKey, tc.HostFingerprint, tc.HasSecret, tc.ResetHostKey = "", "", false, false
	if old != nil && old.Kind != tc.Kind {
		return tc, rpc.Invalid("Không đổi được loại nơi lưu trữ: hãy tạo nơi mới")
	}
	switch tc.Kind {
	case rpc.TargetS3:
		tc.Host, tc.Port, tc.User, tc.Dir, tc.Auth, tc.Password = "", 0, "", "", "", ""
		tc.Region = strings.TrimSpace(tc.Region)
		tc.Endpoint = strings.TrimRight(strings.TrimSpace(tc.Endpoint), "/")
		if tc.Endpoint == "" && tc.Region != "" {
			tc.Endpoint = "https://s3." + tc.Region + ".amazonaws.com"
		}
		tc.Bucket = strings.TrimSpace(tc.Bucket)
		if !reBucket.MatchString(tc.Bucket) {
			return tc, rpc.Invalid("Tên bucket không hợp lệ")
		}
		tc.Prefix = strings.Trim(strings.TrimSpace(tc.Prefix), "/")
		if !rePrefix.MatchString(tc.Prefix) || strings.Contains(tc.Prefix, "..") || strings.Contains(tc.Prefix, "//") {
			return tc, rpc.Invalid("Thư mục trong bucket chỉ gồm chữ, số và . _ - /")
		}
		tc.AccessKey = strings.TrimSpace(tc.AccessKey)
		if tc.AccessKey == "" || !validate.Printable(tc.AccessKey, 256) {
			return tc, rpc.Invalid("Access key không hợp lệ")
		}
		if tc.SecretKey == "" && old != nil {
			tc.SecretKey = old.SecretKey
		}
		if tc.SecretKey == "" || !validate.Printable(tc.SecretKey, 512) {
			return tc, rpc.Invalid("Hãy nhập secret key")
		}
		if _, err := remote.NewS3(remote.S3Config{Endpoint: tc.Endpoint, Region: tc.Region, Bucket: tc.Bucket,
			AccessKey: tc.AccessKey, SecretKey: tc.SecretKey}); err != nil {
			return tc, rpc.Invalid(err.Error())
		}
	case rpc.TargetSFTP:
		tc.Endpoint, tc.Region, tc.Bucket, tc.Prefix, tc.AccessKey, tc.SecretKey, tc.PathStyle = "", "", "", "", "", "", false
		tc.Host = strings.TrimSpace(strings.ToLower(tc.Host))
		if _, err := validate.IP(tc.Host); err != nil && validate.Domain(tc.Host) != nil {
			return tc, rpc.Invalid("Máy chủ phải là tên miền hoặc địa chỉ IP")
		}
		if tc.Port == 0 {
			tc.Port = 22
		}
		if tc.Port < 1 || tc.Port > 65535 {
			return tc, rpc.Invalid("Port không hợp lệ")
		}
		if !reSSHUser.MatchString(tc.User) {
			return tc, rpc.Invalid("User SSH không hợp lệ")
		}
		tc.Dir = strings.TrimSpace(tc.Dir)
		if tc.Dir == "" || len(tc.Dir) > 200 || !validate.Printable(tc.Dir, 200) {
			return tc, rpc.Invalid("Hãy nhập thư mục trên máy chủ, ví dụ backups/vps1")
		}
		if old != nil {
			tc.HostKey = old.HostKey
			if old.Host != tc.Host || old.Port != tc.Port || req.ResetHostKey {
				tc.HostKey = "" // another server: confirm its key again
			}
		}
		switch tc.Auth {
		case "password":
			if tc.Password == "" && old != nil {
				tc.Password = old.Password
			}
			if tc.Password == "" || !validate.Printable(tc.Password, 256) {
				return tc, rpc.Invalid("Hãy nhập mật khẩu SSH")
			}
		case "key":
			tc.Password = ""
			if old != nil {
				tc.PrivateKey = old.PrivateKey
			}
			if tc.PrivateKey == "" {
				priv, _, err := remote.GenerateKey("vpanel-backup")
				if err != nil {
					return tc, err
				}
				tc.PrivateKey = priv
			}
		default:
			return tc, rpc.Invalid("Cách đăng nhập phải là mật khẩu hoặc khóa SSH")
		}
		if tc.Auth == "password" {
			tc.PrivateKey = ""
		}
	default:
		return tc, rpc.Invalid("Loại nơi lưu trữ phải là S3 hoặc SFTP")
	}
	return tc, nil
}

func saveTargetJSON(tc targetConf) (string, error) {
	tc.ID, tc.Created = 0, 0
	b, err := json.Marshal(tc)
	return string(b), err
}

func targetDetail(tc targetConf) string {
	if tc.Kind == rpc.TargetS3 {
		return "S3 " + tc.Endpoint + " bucket " + tc.Bucket + "/" + tc.Prefix
	}
	return "SFTP " + tc.User + "@" + tc.Host + ":" + strconv.Itoa(tc.Port) + " " + tc.Dir
}

func (c *Core) backupTargetSet(ctx context.Context, call *rpc.Call, req *rpc.BackupTarget) (*rpc.BackupTarget, error) {
	var old *targetConf
	if req.ID != 0 {
		o, err := c.loadTarget(ctx, req.ID)
		if err != nil {
			return nil, err
		}
		old = &o
	}
	tc, err := c.checkTarget(req, old)
	if err != nil {
		return nil, err
	}
	raw, err := saveTargetJSON(tc)
	if err != nil {
		return nil, err
	}
	id := req.ID
	if old == nil {
		var n int
		if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM backup_targets").Scan(&n); err != nil {
			return nil, err
		}
		if n >= maxBackupTargets {
			return nil, rpc.Invalid(fmt.Sprintf("Tối đa %d nơi lưu trữ", maxBackupTargets))
		}
		res, err := c.db.ExecContext(ctx, "INSERT INTO backup_targets(name, kind, config, created_at) VALUES(?, ?, ?, ?)",
			tc.Name, tc.Kind, raw, c.now().Unix())
		if err != nil {
			return nil, err
		}
		id, _ = res.LastInsertId()
		c.record(ctx, call, "backup_target.create", tc.Name, targetDetail(tc), true)
	} else {
		if _, err := c.db.ExecContext(ctx, "UPDATE backup_targets SET name = ?, config = ? WHERE id = ?", tc.Name, raw, id); err != nil {
			return nil, err
		}
		c.record(ctx, call, "backup_target.update", tc.Name, targetDetail(tc), true)
	}
	saved, err := c.loadTarget(ctx, id)
	if err != nil {
		return nil, err
	}
	v := saved.view()
	return &v, nil
}

func (c *Core) backupTargetDelete(ctx context.Context, call *rpc.Call, req *rpc.BackupIDReq) (*rpc.Empty, error) {
	tc, err := c.loadTarget(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	tasks, err := c.queryTasks(ctx, "ORDER BY id")
	if err != nil {
		return nil, err
	}
	var users []string
	for _, t := range tasks {
		if containsID(t.Targets, tc.ID) {
			users = append(users, t.Name)
		}
	}
	if len(users) > 0 {
		return nil, rpc.Invalid("Các tác vụ sau còn chép lên nơi này, hãy bỏ chọn trước: " + strings.Join(users, ", "))
	}
	// The copies already there stay there; the panel just stops knowing them.
	bs, err := c.queryBackups(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, b := range bs {
		if !containsID(b.Targets, tc.ID) {
			continue
		}
		left := []int64{}
		for _, id := range b.Targets {
			if id != tc.ID {
				left = append(left, id)
			}
		}
		b.Targets = left
		_ = c.saveBackupPlaces(ctx, b)
	}
	if _, err := c.db.ExecContext(ctx, "DELETE FROM backup_targets WHERE id = ?", tc.ID); err != nil {
		return nil, err
	}
	c.record(ctx, call, "backup_target.delete", tc.Name, targetDetail(tc), true)
	return &rpc.Empty{}, nil
}

func (c *Core) backupTargetTest(ctx context.Context, call *rpc.Call, req *rpc.BackupIDReq) (*rpc.BackupTargetTestResp, error) {
	tc, err := c.loadTarget(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	out := &rpc.BackupTargetTestResp{}
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	s, seen, err := c.openStore(cctx, tc, true)
	if err == nil {
		if tc.Kind == rpc.TargetSFTP && tc.HostKey == "" && seen != "" {
			// Trust on first use: the page shows the fingerprint to check.
			tc.HostKey = seen
			raw, jerr := saveTargetJSON(tc)
			if jerr == nil {
				_, jerr = c.db.ExecContext(ctx, "UPDATE backup_targets SET config = ? WHERE id = ?", raw, tc.ID)
			}
			if jerr != nil {
				s.Close()
				return nil, jerr
			}
			out.Pinned = true
			c.record(ctx, call, "backup_target.pin", tc.Name, remote.Fingerprint(seen), true)
		}
		err = remote.Test(cctx, s)
		s.Close()
	}
	if tc.HostKey != "" {
		out.HostFingerprint = remote.Fingerprint(tc.HostKey)
	}
	if err != nil {
		out.Error = firstLineOf(err)
		return out, nil
	}
	out.OK = true
	return out, nil
}

// ---- the daily MariaDB backup of earlier versions, as a task ----

// ensureDefaultBackupTask creates, once, the task that replaces the
// built-in daily dump of every database (03:00, seven kept).
func (c *Core) ensureDefaultBackupTask(ctx context.Context) {
	if _, ok, err := c.db.Setting(ctx, keyDefaultBackupTask); err != nil || ok {
		return
	}
	s := rpc.TaskSettings{Name: "Sao lưu MariaDB hằng ngày", Kind: rpc.TaskBackupMariaDB, Enabled: true,
		Schedule: schedule.Spec{Type: schedule.Daily, Hour: 3}, Keep: keepDef, KeepLocal: true, TimeoutSec: backupTimeoutDef}
	sched, err := schedule.Compile(s.Schedule)
	if err != nil {
		return
	}
	raw, err := settingsJSON(s)
	if err != nil {
		return
	}
	if _, err := c.db.ExecContext(ctx, "INSERT INTO tasks(settings, enabled, next_run, created_at) VALUES(?, 1, ?, ?)",
		raw, c.nextRun(sched, true), c.now().Unix()); err != nil {
		c.log.Warn("tasks: default backup task", "err", err)
		return
	}
	_ = c.db.SetSetting(ctx, keyDefaultBackupTask, "1")
}
