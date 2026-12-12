package mariadb

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpanel/internal/execx"
	"vpanel/internal/pkgs"
	"vpanel/internal/rpc"
	"vpanel/internal/tuner"
)

const (
	Unit   = "mariadb.service"
	Socket = "/run/mysqld/mysqld.sock"
	Port   = 3306
	// Version is the default (newest LTS) series.
	Version  = "12.3"
	KeepDays = 7
	// Fingerprint of the MariaDB release signing key used for the Debian
	// and Ubuntu repositories (https://mariadb.com/kb/en/gpg/).
	Fingerprint = "177F4010FE56CA3336300305F1656F24C74CD1D8"
)

// ErrNotInstalled is returned by everything except Install while MariaDB is
// missing.
var ErrNotInstalled = errors.New("MariaDB chưa được cài")

var reCodename = regexp.MustCompile(`^[a-z]{3,20}$`)

// Series are the long-term-support release series offered, newest first.
// Each is a separate repository, so updates stay within the chosen series.
var Series = []string{"12.3", "11.8", "11.4", "10.11"}

func repoURI(series string) string { return "https://mirror.mariadb.org/repo/" + series + "/ubuntu" }

// ValidSeries reports whether s is one of the offered series.
func ValidSeries(s string) bool {
	for _, v := range Series {
		if v == s {
			return true
		}
	}
	return false
}

// seriesLess compares "10.11" < "11.4" numerically.
func seriesLess(a, b string) bool {
	pa, pb := strings.SplitN(a, ".", 2), strings.SplitN(b, ".", 2)
	if len(pa) != 2 || len(pb) != 2 {
		return a < b
	}
	ma, _ := strconv.Atoi(pa[0])
	mb, _ := strconv.Atoi(pb[0])
	if ma != mb {
		return ma < mb
	}
	na, _ := strconv.Atoi(pa[1])
	nb, _ := strconv.Atoi(pb[1])
	return na < nb
}

// SeriesOf extracts the series from a package version
// ("1:12.3.4+maria~ubu2404" -> "12.3").
func SeriesOf(pkgVersion string) string {
	v := pkgVersion
	if i := strings.IndexByte(v, ':'); i >= 0 {
		v = v[i+1:]
	}
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return ""
	}
	minor := strings.TrimRightFunc(parts[1], func(r rune) bool { return r < '0' || r > '9' })
	return parts[0] + "." + minor
}

// Available lists the offered series this Ubuntu release has packages for.
//
// The service list calls it on every refresh, so it must never be slow: the
// series are probed at once, without following the mirror's redirects (see
// pkgs.Available), a definite answer is kept an hour and a failed probe ten
// minutes, and when the mirror cannot be reached the series known to exist
// for this Ubuntu release are offered (installing then says what is wrong).
func (m *Manager) Available(ctx context.Context) []string {
	code := pkgs.Codename()
	m.availMu.Lock()
	defer m.availMu.Unlock()
	if m.avail != nil && time.Now().Before(m.availUntil) {
		return m.avail
	}
	out := []string{}
	if !reCodename.MatchString(code) {
		return out
	}
	uris := make([]string, len(Series))
	for i, s := range Series {
		uris[i] = repoURI(s)
	}
	ok, known := m.pk.AvailableMany(ctx, uris, code)
	for i, s := range Series {
		if ok[i] {
			out = append(out, s)
		}
	}
	keep := time.Hour
	if !known || len(out) == 0 {
		keep = 10 * time.Minute
		if len(out) == 0 {
			out = knownSeries(code)
		}
	}
	m.avail, m.availUntil = out, time.Now().Add(keep)
	return out
}

// knownSeries are the series published for an Ubuntu release when this
// version of the panel was made.
func knownSeries(code string) []string {
	switch code {
	case "noble":
		return []string{"12.3", "11.8", "11.4", "10.11"}
	case "resolute":
		return []string{"12.3", "11.8"}
	}
	return []string{Series[0]}
}

// Upgrades lists available series newer than the installed one.
func (m *Manager) Upgrades(ctx context.Context, installed string) []string {
	out := []string{}
	cur := SeriesOf(installed)
	if cur == "" {
		return out
	}
	for _, s := range m.Available(ctx) {
		if seriesLess(cur, s) {
			out = append(out, s)
		}
	}
	return out
}

func (m *Manager) addRepo(ctx context.Context, log pkgs.Log, series string) error {
	code := pkgs.Codename()
	if !reCodename.MatchString(code) {
		return fmt.Errorf("không xác định được phiên bản Ubuntu (VERSION_CODENAME=%q)", code)
	}
	if !m.pk.Available(ctx, repoURI(series), code) {
		return fmt.Errorf("MariaDB %s chưa có bản cho Ubuntu %s", series, code)
	}
	if err := m.pk.AddRepo(ctx, log, pkgs.Repo{
		Name: "mariadb",
		KeyURLs: []string{
			"https://mariadb.org/mariadb_release_signing_key.pgp",
			"https://supplychain.mariadb.com/mariadb-keyring-2019.gpg",
		},
		Fingerprint: Fingerprint,
		URI:         repoURI(series),
		Suite:       code,
		Components:  "main",
	}); err != nil {
		return err
	}
	if err := pkgs.AutoUpdate("mariadb", "mirror.mariadb.org"); err != nil {
		log.Printf("Không bật được tự cập nhật bản vá: %v", err)
	} else {
		log.Printf("Bản vá bảo mật của MariaDB %s sẽ được tự động cài", series)
	}
	return nil
}

// Upgrade moves to a newer series. The caller backs everything up first.
func (m *Manager) Upgrade(ctx context.Context, log pkgs.Log, series string, t Options) error {
	ver, ok := m.Installed(ctx)
	if !ok {
		return ErrNotInstalled
	}
	cur := SeriesOf(ver)
	if !ValidSeries(series) || !seriesLess(cur, series) {
		return fmt.Errorf("chỉ nâng được lên bản mới hơn %s", cur)
	}
	log.Printf("Nâng MariaDB từ %s lên %s", cur, series)
	if err := m.addRepo(ctx, log, series); err != nil {
		return err
	}
	if err := m.pk.Update(ctx, log); err != nil {
		return err
	}
	if err := m.pk.Install(ctx, log, "mariadb-server", "mariadb-client"); err != nil {
		return err
	}
	if v, ok := m.Installed(ctx); ok {
		log.Printf("Đã cài mariadb-server %s", v)
	}
	if err := m.ApplyConfig(ctx, t); err != nil {
		return err
	}
	log.Printf("$ mariadb-upgrade")
	if err := m.run.RunStream(ctx, execx.Stream{Stdout: log, Stderr: log}, "mariadb-upgrade",
		"--protocol=socket", "--socket="+Socket); err != nil {
		return err
	}
	return m.restartHealthy(ctx)
}

type Manager struct {
	run *execx.Runner
	pk  *pkgs.Manager

	availMu    sync.Mutex
	avail      []string
	availUntil time.Time
	// BackupDir holds dumps (root only).
	BackupDir string
	now       func() time.Time
}

func NewManager(run *execx.Runner, backupDir string) *Manager {
	return &Manager{run: run, pk: pkgs.New(run), BackupDir: backupDir, now: time.Now}
}

// Installed reports whether the server package is present.
func (m *Manager) Installed(ctx context.Context) (string, bool) {
	if !m.run.Has("mariadb") {
		return "", false
	}
	return m.pk.Installed(ctx, "mariadb-server")
}

// exec runs SQL as root over the socket and returns tab-separated output.
func (m *Manager) exec(ctx context.Context, sql string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	res, err := m.run.RunInput(cctx, sql, "mariadb", "--protocol=socket", "--socket="+Socket,
		"--batch", "--skip-column-names", "--default-character-set=utf8mb4")
	if err != nil {
		var ee *execx.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("MariaDB báo lỗi: %s", strings.TrimSpace(ee.Stderr))
		}
		return "", err
	}
	return res.Stdout, nil
}

func (m *Manager) active(ctx context.Context) bool {
	_, err := m.run.Run(ctx, "systemctl", "is-active", "--quiet", Unit)
	return err == nil
}

// Install adds the official repository, installs the server, hardens it and
// applies the tuned configuration.
func (m *Manager) Install(ctx context.Context, log pkgs.Log, series string, t Options, hostname string) error {
	if !ValidSeries(series) {
		return fmt.Errorf("phiên bản MariaDB không hợp lệ: %q", series)
	}
	log.Printf("Cài MariaDB %s", series)
	if err := m.addRepo(ctx, log, series); err != nil {
		return err
	}
	if err := m.pk.Update(ctx, log); err != nil {
		return err
	}
	if err := m.pk.Install(ctx, log, "mariadb-server", "mariadb-client"); err != nil {
		return err
	}
	if ver, ok := m.pk.Installed(ctx, "mariadb-server"); ok {
		log.Printf("Đã cài mariadb-server %s", ver)
	}
	if err := os.MkdirAll(FilesPriv, 0o750); err != nil {
		return err
	}
	_, _ = m.run.Run(ctx, "chown", "mysql:mysql", FilesPriv)
	if err := os.MkdirAll("/var/log/mysql", 0o750); err == nil {
		_, _ = m.run.Run(ctx, "chown", "mysql:adm", "/var/log/mysql")
	}
	log.Printf("Áp dụng cấu hình tối ưu theo VPS (buffer pool %d MB, %d kết nối)", t.BufferPoolMB, t.MaxConnections)
	if err := m.ApplyConfig(ctx, t); err != nil {
		return err
	}
	log.Printf("Gia cố: xóa user ẩn danh, database test, root từ xa")
	if _, err := m.exec(ctx, sqlHarden(hostname)); err != nil {
		return err
	}
	if _, err := m.run.Run(ctx, "systemctl", "enable", Unit); err != nil {
		return err
	}
	return nil
}

// fileState remembers a file's content (or absence) so it can be put back.
type fileState struct {
	path    string
	data    []byte
	existed bool
}

func snapshot(path string) fileState {
	b, err := os.ReadFile(path)
	return fileState{path: path, data: b, existed: err == nil}
}

func (f fileState) restore() {
	if f.existed {
		_ = os.WriteFile(f.path, f.data, 0o644)
	} else {
		_ = os.Remove(f.path)
	}
}

func writeConf(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", []byte(content), 0o644); err != nil {
		return err
	}
	if err := os.Chmod(path+".tmp", 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// ApplyConfig writes the panel's drop-in and restarts MariaDB. If it does
// not come back, the previous file is restored and MariaDB restarted.
func (m *Manager) ApplyConfig(ctx context.Context, o Options) error {
	return m.applyFiles(ctx, map[string]string{ConfPath: RenderConfig(o), DropInPath: DropIn})
}

// ApplyAll writes the panel's drop-in and the administrator's extra file
// together, with the same rollback.
func (m *Manager) ApplyAll(ctx context.Context, o Options, custom string) error {
	if err := ValidCustom(custom); err != nil {
		return err
	}
	files := map[string]string{ConfPath: RenderConfig(o), DropInPath: DropIn}
	if strings.TrimSpace(custom) == "" {
		files[CustomPath] = ""
	} else {
		files[CustomPath] = customHeader + strings.TrimRight(custom, "\n") + "\n"
	}
	return m.applyFiles(ctx, files)
}

func (m *Manager) applyFiles(ctx context.Context, files map[string]string) error {
	var saved []fileState
	for path, content := range files {
		saved = append(saved, snapshot(path))
		var err error
		if content == "" {
			if err = os.Remove(path); os.IsNotExist(err) {
				err = nil
			}
		} else {
			err = writeConf(path, content)
		}
		if err != nil {
			for _, f := range saved {
				f.restore()
			}
			return err
		}
	}
	_, unitChanged := files[DropInPath]
	if unitChanged {
		_, _ = m.run.Run(ctx, "systemctl", "daemon-reload")
	}
	err := m.restartHealthy(ctx)
	if err == nil {
		return nil
	}
	for _, f := range saved {
		f.restore()
	}
	if unitChanged {
		_, _ = m.run.Run(ctx, "systemctl", "daemon-reload")
	}
	_ = m.restartHealthy(ctx)
	return fmt.Errorf("MariaDB không khởi động được với cấu hình mới, đã khôi phục cấu hình cũ: %w", err)
}

// Custom returns the administrator's extra configuration (without the
// header line the panel adds).
func Custom() string {
	b, err := os.ReadFile(CustomPath)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(string(b), customHeader)
}

const customHeader = "# Extra settings maintained in VPanel.\n"

// Effective returns the panel's drop-in as it is on disk.
func Effective() string {
	b, _ := os.ReadFile(ConfPath)
	return string(b)
}

func (m *Manager) restartHealthy(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if _, err := m.run.Run(cctx, "systemctl", "restart", Unit); err != nil {
		return err
	}
	var err error
	for i := 0; i < 30; i++ {
		if _, err = m.exec(ctx, "SELECT 1;\n"); err == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return err
}

// Status lists databases and accounts.
func (m *Manager) Status(ctx context.Context, t tuner.MariaDB) (*rpc.MariaDBStatus, error) {
	st := &rpc.MariaDBStatus{Socket: Socket, Port: Port, Databases: []rpc.MariaDBDatabase{}, Users: []rpc.MariaDBUser{}}
	st.Tuning.BufferPoolMB, st.Tuning.LogFileMB, st.Tuning.MaxConnections, st.Tuning.TmpTableMB = TuningOf(t)
	if _, ok := m.Installed(ctx); !ok {
		return st, nil
	}
	st.Installed = true
	st.Running = m.active(ctx)
	if !st.Running {
		return st, nil
	}
	out, err := m.exec(ctx, sqlVersion+sqlSchemas+"SELECT '--';\n"+sqlSizes+"SELECT '--';\n"+sqlUsers+"SELECT '--';\n"+sqlDBGrants)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(out, "--\n")
	if len(parts) != 4 {
		return nil, errors.New("không đọc được trạng thái MariaDB")
	}
	head := rows(parts[0])
	if len(head) > 0 {
		st.Version = head[0][0]
		head = head[1:]
	}
	dbs := map[string]*rpc.MariaDBDatabase{}
	for _, r := range head {
		if !systemDBs[strings.ToLower(r[0])] {
			dbs[r[0]] = &rpc.MariaDBDatabase{Name: r[0], Users: []string{}}
		}
	}
	for _, r := range rows(parts[1]) {
		if d, ok := dbs[r[0]]; ok && len(r) >= 3 {
			d.Bytes, _ = strconv.ParseInt(r[1], 10, 64)
			d.Tables, _ = strconv.Atoi(r[2])
		}
	}
	users := map[string]*rpc.MariaDBUser{}
	for _, r := range rows(parts[2]) {
		if !systemUsers[r[0]] {
			users[r[0]] = &rpc.MariaDBUser{Name: r[0], Databases: []string{}}
		}
	}
	seen := map[string]bool{}
	for _, r := range rows(parts[3]) {
		if len(r) < 2 {
			continue
		}
		db, user := unescapeGrantDB(r[0]), r[1]
		u, okU := users[user]
		d, okD := dbs[db]
		if !okU || !okD || seen[db+"\x00"+user] {
			continue
		}
		seen[db+"\x00"+user] = true
		u.Databases = append(u.Databases, db)
		d.Users = append(d.Users, user)
	}
	for _, d := range dbs {
		sort.Strings(d.Users)
		st.Databases = append(st.Databases, *d)
	}
	for _, u := range users {
		sort.Strings(u.Databases)
		st.Users = append(st.Users, *u)
	}
	sort.Slice(st.Databases, func(i, j int) bool { return st.Databases[i].Name < st.Databases[j].Name })
	sort.Slice(st.Users, func(i, j int) bool { return st.Users[i].Name < st.Users[j].Name })
	return st, nil
}

func (m *Manager) ready(ctx context.Context) error {
	if _, ok := m.Installed(ctx); !ok {
		return ErrNotInstalled
	}
	if !m.active(ctx) {
		return errors.New("MariaDB đang dừng: hãy khởi động nó trước")
	}
	return nil
}

func (m *Manager) userExists(ctx context.Context, user string) (bool, error) {
	out, err := m.exec(ctx, fmt.Sprintf(sqlUserExist, user))
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "0", nil
}

// Create makes a database and optionally an account for it. It returns
// whether the account was new (so the password means something).
func (m *Manager) Create(ctx context.Context, db, user, password string) (newUser bool, err error) {
	if err := m.ready(ctx); err != nil {
		return false, err
	}
	if user != "" {
		exists, err := m.userExists(ctx, user)
		if err != nil {
			return false, err
		}
		newUser = !exists
	}
	_, err = m.exec(ctx, sqlCreate(db, user, password, newUser))
	return newUser, err
}

// SetPassword changes an account's password.
func (m *Manager) SetPassword(ctx context.Context, user, password string) error {
	if err := m.ready(ctx); err != nil {
		return err
	}
	exists, err := m.userExists(ctx, user)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("không có user " + user)
	}
	_, err = m.exec(ctx, sqlPassword(user, password))
	return err
}

// Drop removes a database and, with dropUsers, the accounts whose only
// database it was. It returns the accounts it removed.
func (m *Manager) Drop(ctx context.Context, db string, dropUsers bool) ([]string, error) {
	if err := m.ready(ctx); err != nil {
		return nil, err
	}
	var gone []string
	if dropUsers {
		st, err := m.Status(ctx, tuner.MariaDB{})
		if err != nil {
			return nil, err
		}
		for _, u := range st.Users {
			if len(u.Databases) == 1 && u.Databases[0] == db {
				gone = append(gone, u.Name)
			}
		}
	}
	_, err := m.exec(ctx, sqlDrop(db, gone))
	return gone, err
}

// ---- backups ----

// A dump is <database>_<time>[_auto|_t<task>].sql.gz: _auto for the daily
// backups of panels before 0.13, _t<task> for a scheduled backup task.
var reBackup = regexp.MustCompile(`^([A-Za-z0-9_]{1,64})_([0-9]{8}-[0-9]{6})(_auto|_t([0-9]{1,12}))?\.sql\.gz$`)

// ValidBackupID checks a backup file name.
func ValidBackupID(id string) bool { return reBackup.MatchString(id) }

// BackupPath returns the file of a valid backup id.
func (m *Manager) BackupPath(id string) (string, error) {
	if !ValidBackupID(id) {
		return "", errors.New("bản sao lưu không hợp lệ")
	}
	p := filepath.Join(m.BackupDir, id)
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("không tìm thấy bản sao lưu")
	}
	return p, nil
}

// Backups lists dumps, newest first.
func (m *Manager) Backups() []rpc.MariaDBBackup {
	out := []rpc.MariaDBBackup{}
	entries, err := os.ReadDir(m.BackupDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		mt := reBackup.FindStringSubmatch(e.Name())
		if mt == nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		b := rpc.MariaDBBackup{ID: e.Name(), Database: mt[1], Bytes: info.Size(), Auto: mt[3] != ""}
		if mt[4] != "" {
			b.Task, _ = strconv.ParseInt(mt[4], 10, 64)
		}
		if t, err := time.ParseInLocation("20060102-150405", mt[2], time.Local); err == nil {
			b.Time = t.Unix()
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Time > out[j].Time || (out[i].Time == out[j].Time && out[i].ID > out[j].ID)
	})
	return out
}

// AppDatabases lists the databases a backup of "everything" covers.
func (m *Manager) AppDatabases(ctx context.Context) ([]string, error) {
	st, err := m.Status(ctx, tuner.MariaDB{})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range st.Databases {
		out = append(out, d.Name)
	}
	return out, nil
}

// Backup dumps one database to a compressed file.
func (m *Manager) Backup(ctx context.Context, log pkgs.Log, db string, auto bool) (string, error) {
	tag := ""
	if auto {
		tag = "_auto"
	}
	return m.backup(ctx, log, db, tag)
}

// BackupForTask dumps db for the scheduled task with this id.
func (m *Manager) BackupForTask(ctx context.Context, log pkgs.Log, db string, task int64) (string, error) {
	return m.backup(ctx, log, db, "_t"+strconv.FormatInt(task, 10))
}

func (m *Manager) backup(ctx context.Context, log pkgs.Log, db, tag string) (string, error) {
	if err := m.ready(ctx); err != nil {
		return "", err
	}
	if err := os.MkdirAll(m.BackupDir, 0o700); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s_%s%s.sql.gz", db, m.now().Format("20060102-150405"), tag)
	path := filepath.Join(m.BackupDir, name)
	f, err := os.OpenFile(path+".tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	zw := gzip.NewWriter(f)
	log.Printf("Sao lưu database %s", db)
	err = m.run.RunStream(ctx, execx.Stream{Stdout: zw}, "mariadb-dump",
		"--protocol=socket", "--socket="+Socket, "--single-transaction", "--quick",
		"--routines", "--triggers", "--events", "--default-character-set=utf8mb4", "--", db)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path + ".tmp")
		return "", err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return "", err
	}
	if fi, err := os.Stat(path); err == nil {
		log.Printf("Đã lưu %s (%d byte)", name, fi.Size())
	}
	return name, nil
}

// PruneAuto removes automatic backups older than KeepDays.
func (m *Manager) PruneAuto() int {
	cut := m.now().Add(-KeepDays * 24 * time.Hour).Unix()
	n := 0
	for _, b := range m.Backups() {
		if b.Auto && b.Time < cut {
			if os.Remove(filepath.Join(m.BackupDir, b.ID)) == nil {
				n++
			}
		}
	}
	return n
}

// DeleteBackup removes one dump.
func (m *Manager) DeleteBackup(id string) error {
	p, err := m.BackupPath(id)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

// Load feeds a dump (plain or gzip, told apart by content) into db.
func (m *Manager) Load(ctx context.Context, log pkgs.Log, db, file string) error {
	if err := m.ready(ctx); err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 1<<16)
	var in io.Reader = br
	if head, _ := br.Peek(2); len(head) == 2 && head[0] == 0x1f && head[1] == 0x8b {
		zr, err := gzip.NewReader(br)
		if err != nil {
			return errors.New("file .gz hỏng")
		}
		defer zr.Close()
		in = zr
	}
	log.Printf("Nạp dữ liệu vào database %s", db)
	return m.run.RunStream(ctx, execx.Stream{Stdin: in, Stderr: log}, "mariadb",
		"--protocol=socket", "--socket="+Socket, "--default-character-set=utf8mb4", "--", db)
}

// Exists reports whether a database exists.
func (m *Manager) Exists(ctx context.Context, db string) (bool, error) {
	out, err := m.exec(ctx, fmt.Sprintf("SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = '%s';\n", db))
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "0", nil
}

// sqlCounters reads what the health page watches. Every value is an integer.
const sqlCounters = `SELECT VARIABLE_NAME, VARIABLE_VALUE FROM information_schema.GLOBAL_STATUS
 WHERE VARIABLE_NAME IN ('THREADS_CONNECTED','MAX_USED_CONNECTIONS','CONNECTION_ERRORS_MAX_CONNECTIONS',
 'ACCESS_DENIED_ERRORS','ABORTED_CONNECTS','ABORTED_CONNECTS_PREAUTH','SLOW_QUERIES','UPTIME');
SELECT 'MAX_CONNECTIONS', @@max_connections;
SELECT 'LOCAL_INFILE', @@local_infile;
SELECT 'PANEL_CONFIG', IFNULL(@@secure_file_priv, '') = '/var/lib/mysql-files/';
SELECT 'APP_DATABASES', COUNT(*) FROM information_schema.SCHEMATA
 WHERE SCHEMA_NAME NOT IN ('mysql','information_schema','performance_schema','sys');
`

// Counters returns MariaDB's status counters by upper-case name; nil when
// it is not installed or not running.
func (m *Manager) Counters(ctx context.Context) (map[string]int64, error) {
	if err := m.ready(ctx); err != nil {
		return nil, err
	}
	out, err := m.exec(ctx, sqlCounters)
	if err != nil {
		return nil, err
	}
	c := map[string]int64{}
	for _, l := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "\t")
		if !ok {
			continue
		}
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			c[strings.ToUpper(k)] = n
		}
	}
	return c, nil
}

// NewestBackup is the time of the most recent backup file (zero if none).
func (m *Manager) NewestBackup() time.Time {
	var t time.Time
	entries, err := os.ReadDir(m.BackupDir)
	if err != nil {
		return t
	}
	for _, e := range entries {
		if !reBackup.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().After(t) {
			t = info.ModTime()
		}
	}
	return t
}

// Running reports whether the server is up.
func (m *Manager) Running(ctx context.Context) bool { return m.active(ctx) }
