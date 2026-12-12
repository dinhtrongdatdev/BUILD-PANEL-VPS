package core

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"vpanel/internal/rpc"
	"vpanel/internal/schedule"
)

// fakeBucket is just enough of S3 for single-request uploads.
type fakeBucket struct {
	mu   sync.Mutex
	objs map[string][]byte
	deny bool
}

func (f *fakeBucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := strings.TrimPrefix(r.URL.Path, "/bkt/")
	if f.deny {
		http.Error(w, "<Error><Code>AccessDenied</Code></Error>", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		f.objs[key] = b
	case http.MethodGet:
		if r.URL.Query().Get("list-type") == "2" {
			io.WriteString(w, "<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>")
			return
		}
		b, ok := f.objs[key]
		if !ok {
			http.Error(w, "<Error><Code>NoSuchKey</Code></Error>", http.StatusNotFound)
			return
		}
		w.Write(b)
	case http.MethodDelete:
		delete(f.objs, key)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (f *fakeBucket) has(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.objs["vps/"+name]
	return ok
}

// waitJob waits for a background job to end.
func (h *harness) waitJob(id string) rpc.JobResp {
	h.t.Helper()
	for i := 0; i < 500; i++ {
		j, ok := h.core.jobs.Get(id, 0)
		if ok && j.Job.State != "running" {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatal("job did not finish")
	return rpc.JobResp{}
}

func (h *harness) runTask(id int64) *rpc.TaskRunLog {
	h.t.Helper()
	r, err := h.core.tasksRun(context.Background(), nil, &rpc.TaskIDReq{ID: id})
	if err != nil {
		h.t.Fatal(err)
	}
	return h.waitRun(rpc.Meta{}, id, r.Run.ID)
}

func TestBackupMethodsAreGuarded(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{rpc.MBackupsList, rpc.MBackupsDelete, rpc.MBackupsRestore, rpc.MBackupTargets,
		rpc.MBackupTargetSet, rpc.MBackupTargetDelete, rpc.MBackupTargetTest} {
		_, err := call[rpc.Empty, rpc.Empty](h, name, rpc.Meta{ClientIP: adminIP}, &rpc.Empty{})
		wantCode(t, err, 401, "unauthorized")
	}
	m, _, _ := h.signIn()
	// Restoring and storages with credentials need the 2FA re-check.
	_, err := call[rpc.BackupRestoreReq, rpc.JobStartResp](h, rpc.MBackupsRestore, m, &rpc.BackupRestoreReq{ID: 1})
	wantCode(t, err, 403, "elevation_required")
	_, err = call[rpc.BackupTarget, rpc.BackupTarget](h, rpc.MBackupTargetSet, m, &rpc.BackupTarget{Name: "x", Kind: "s3"})
	wantCode(t, err, 403, "elevation_required")
}

func TestFilesBackupTask(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	area := filepath.Join(h.core.paths.WWWBase(), "wwwroot")
	for name, content := range map[string]string{
		"shop/index.php":         "<?php echo 1;",
		"shop/node_modules/a.js": "x",
		"shop/logs/app.log":      "log",
	} {
		p := filepath.Join(area, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}

	// Validation.
	daily := schedule.Spec{Type: schedule.Daily, Hour: 2}
	for _, s := range []rpc.TaskSettings{
		{Name: "x", Kind: rpc.TaskBackupFiles, Schedule: daily},
		{Name: "x", Kind: rpc.TaskBackupFiles, Schedule: daily, Sources: []string{"/etc"}},
		{Name: "x", Kind: rpc.TaskBackupFiles, Schedule: daily, Sources: []string{"/www/wwwroot"}},
		{Name: "x", Kind: rpc.TaskBackupFiles, Schedule: daily, Sources: []string{"/www/wwwroot/shop"}, Exclude: []string{"[x"}},
		{Name: "x", Kind: rpc.TaskBackupFiles, Schedule: daily, Sources: []string{"/www/wwwroot/shop"}, Targets: []int64{99}},
		{Name: "x", Kind: rpc.TaskBackupFiles, Schedule: daily, Sources: []string{"/www/wwwroot/shop"}, Keep: 1000},
		{Name: "x", Kind: rpc.TaskBackupMariaDB, Schedule: daily, Databases: []string{"bad name"}},
	} {
		_, err := h.core.tasksCreate(ctx, nil, &s)
		wantCode(t, err, 400, "invalid")
	}

	task, err := h.core.tasksCreate(ctx, nil, &rpc.TaskSettings{Name: "Web shop", Kind: rpc.TaskBackupFiles, Schedule: daily,
		Sources: []string{"/www/wwwroot/shop/", "/www/wwwroot/shop"}, Exclude: []string{" node_modules ", "*.log", ""}, Keep: 2,
		Command: "id", Days: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(task.Sources) != 1 || len(task.Exclude) != 2 || !task.KeepLocal || task.Command != "" || task.TimeoutSec != backupTimeoutDef {
		t.Fatalf("%+v", task)
	}

	l := h.runTask(task.ID)
	if l.Run.State != rpc.RunOK || !strings.Contains(l.Log, "Đã nén 1 file") {
		t.Fatalf("%+v", l)
	}
	bl, err := h.core.backupsList(ctx, nil, &rpc.Empty{})
	if err != nil || len(bl.Backups) != 1 {
		t.Fatalf("%+v %v", bl, err)
	}
	b := bl.Backups[0]
	if !b.Local || b.Kind != "files" || b.TaskName != "Web shop" || len(b.SHA256) != 64 {
		t.Fatalf("%+v", b)
	}

	// Keep 2: the third run removes the first.
	h.runTask(task.ID)
	h.now = h.now.Add(time.Minute)
	h.runTask(task.ID)
	bl, _ = h.core.backupsList(ctx, nil, &rpc.Empty{})
	if len(bl.Backups) != 2 || bl.Backups[1].ID == b.ID {
		t.Fatalf("kept %+v", bl.Backups)
	}
	if _, err := os.Stat(filepath.Join(h.core.filesBackupDir(), b.Name)); !os.IsNotExist(err) {
		t.Fatal("the oldest file is still there")
	}

	// Restore into another folder.
	newest := bl.Backups[0]
	j, err := h.core.backupsRestore(ctx, nil, &rpc.BackupRestoreReq{ID: newest.ID, Dest: "/www/wwwroot/restored"})
	if err != nil {
		t.Fatal(err)
	}
	if r := h.waitJob(j.Job.ID); r.Job.State != "done" {
		t.Fatalf("%+v", r)
	}
	if got, err := os.ReadFile(filepath.Join(area, "restored", "shop", "index.php")); err != nil || string(got) != "<?php echo 1;" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(area, "restored", "shop", "node_modules")); !os.IsNotExist(err) {
		t.Fatal("an excluded folder came back")
	}
	_, err = h.core.backupsRestore(ctx, nil, &rpc.BackupRestoreReq{ID: newest.ID, Dest: "/etc"})
	wantCode(t, err, 400, "invalid")

	// A changed file is refused.
	p := filepath.Join(h.core.filesBackupDir(), newest.Name)
	os.WriteFile(p, []byte("tampered"), 0o600)
	j, _ = h.core.backupsRestore(ctx, nil, &rpc.BackupRestoreReq{ID: newest.ID, Dest: "/www/wwwroot/again"})
	if r := h.waitJob(j.Job.ID); r.Job.State != "failed" || !strings.Contains(r.Job.Error, "SHA-256") {
		t.Fatalf("%+v", r.Job)
	}

	// Delete.
	if _, err := h.core.backupsDelete(ctx, nil, &rpc.BackupIDReq{ID: newest.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("file left behind")
	}
	bl, _ = h.core.backupsList(ctx, nil, &rpc.Empty{})
	if len(bl.Backups) != 1 {
		t.Fatalf("%+v", bl.Backups)
	}
}

func TestBackupCopiedToStorage(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	area := filepath.Join(h.core.paths.WWWBase(), "wwwroot")
	os.MkdirAll(filepath.Join(area, "blog"), 0o755)
	os.WriteFile(filepath.Join(area, "blog", "index.html"), []byte("hi"), 0o644)
	bucket := &fakeBucket{objs: map[string][]byte{}}
	srv := httptest.NewServer(bucket)
	defer srv.Close()

	tg, err := h.core.backupTargetSet(ctx, nil, &rpc.BackupTarget{Name: "R2", Kind: rpc.TargetS3, Endpoint: srv.URL,
		Bucket: "bkt", Prefix: "/vps/", AccessKey: "AK", SecretKey: "SECRET", PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	if tg.SecretKey != "" || !tg.HasSecret || tg.Prefix != "vps" {
		t.Fatalf("view leaks or wrong: %+v", tg)
	}
	// Saving without the secret keeps it.
	tg.SecretKey = ""
	if _, err := h.core.backupTargetSet(ctx, nil, tg); err != nil {
		t.Fatal(err)
	}
	if tc, _ := h.core.loadTarget(ctx, tg.ID); tc.SecretKey != "SECRET" {
		t.Fatal("secret lost on save")
	}
	if r, err := h.core.backupTargetTest(ctx, nil, &rpc.BackupIDReq{ID: tg.ID}); err != nil || !r.OK {
		t.Fatalf("%+v %v", r, err)
	}

	task, err := h.core.tasksCreate(ctx, nil, &rpc.TaskSettings{Name: "Blog", Kind: rpc.TaskBackupFiles,
		Schedule: schedule.Spec{Type: schedule.Daily}, Sources: []string{"/www/wwwroot/blog"}, Keep: 1, Targets: []int64{tg.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if task.KeepLocal {
		t.Fatal("keep_local should stay off when a storage is chosen")
	}
	l := h.runTask(task.ID)
	if l.Run.State != rpc.RunOK || !strings.Contains(l.Log, "Chép ") {
		t.Fatalf("%+v", l)
	}
	bl, _ := h.core.backupsList(ctx, nil, &rpc.Empty{})
	b := bl.Backups[0]
	if b.Local || len(b.Targets) != 1 || !bucket.has(b.Name) {
		t.Fatalf("%+v", b)
	}
	if _, err := os.Stat(filepath.Join(h.core.filesBackupDir(), b.Name)); !os.IsNotExist(err) {
		t.Fatal("the local copy should be gone")
	}

	// Restore fetches it from the storage.
	j, err := h.core.backupsRestore(ctx, nil, &rpc.BackupRestoreReq{ID: b.ID, Dest: "/www/wwwroot/from-r2"})
	if err != nil {
		t.Fatal(err)
	}
	if r := h.waitJob(j.Job.ID); r.Job.State != "done" {
		t.Fatalf("%+v %v", r.Job, r.Lines)
	}
	if got, _ := os.ReadFile(filepath.Join(area, "from-r2", "blog", "index.html")); string(got) != "hi" {
		t.Fatalf("%q", got)
	}

	// The storage cannot go while a task uses it.
	_, err = h.core.backupTargetDelete(ctx, nil, &rpc.BackupIDReq{ID: tg.ID})
	wantCode(t, err, 400, "invalid")

	// Keep 1: the next run removes the remote copy of the previous one.
	h.now = h.now.Add(time.Minute)
	h.runTask(task.ID)
	if bucket.has(b.Name) {
		t.Fatal("old remote copy kept")
	}

	// A storage that fails: the run fails but the backup stays on the VPS.
	bucket.mu.Lock()
	bucket.deny = true
	bucket.mu.Unlock()
	h.now = h.now.Add(time.Minute)
	l = h.runTask(task.ID)
	if l.Run.State != rpc.RunFailed || !strings.Contains(l.Run.Error, "chưa chép được") {
		t.Fatalf("%+v", l.Run)
	}
	bl, _ = h.core.backupsList(ctx, nil, &rpc.Empty{})
	if !bl.Backups[0].Local {
		t.Fatalf("%+v", bl.Backups[0])
	}
}

func TestOnlyS3Storages(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	for _, bad := range []rpc.BackupTarget{
		{Name: "x", Kind: "sftp"},
		{Name: "x", Kind: "ftp"},
		{Name: "x", Kind: rpc.TargetS3, Endpoint: "ftp://x", Bucket: "b", AccessKey: "a", SecretKey: "s"},
		{Name: "x", Kind: rpc.TargetS3, Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "a"},
	} {
		_, err := h.core.backupTargetSet(ctx, nil, &bad)
		wantCode(t, err, 400, "invalid")
	}
	// An SFTP storage saved by 0.13–0.14: listed, says why it fails, deletable.
	res, err := h.db.Exec(`INSERT INTO backup_targets(name, kind, config, created_at) VALUES('Box', 'sftp',
		'{"name":"Box","kind":"sftp","host":"h.example.com","user":"u","private_key":"x"}', 1)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	ts, err := h.core.backupTargets(ctx, nil, &rpc.Empty{})
	if err != nil || len(ts.Targets) != 1 || ts.Targets[0].Kind != "sftp" {
		t.Fatalf("%+v %v", ts, err)
	}
	if r, err := h.core.backupTargetTest(ctx, nil, &rpc.BackupIDReq{ID: id}); err != nil || r.OK || !strings.Contains(r.Error, "SFTP không còn") {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := h.core.backupTargetDelete(ctx, nil, &rpc.BackupIDReq{ID: id}); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultMariaDBBackupTask(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.core.ensureDefaultBackupTask(ctx)
	h.core.ensureDefaultBackupTask(ctx)
	ts, _ := h.core.queryTasks(ctx, "")
	if len(ts) != 1 || ts[0].Kind != rpc.TaskBackupMariaDB || ts[0].Describe != "Lúc 03:00 mỗi ngày" || ts[0].Keep != 7 {
		t.Fatalf("%+v", ts)
	}
	// Removing it is the administrator's choice: it does not come back.
	h.core.tasksDelete(ctx, nil, &rpc.TaskIDReq{ID: ts[0].ID})
	h.core.ensureDefaultBackupTask(ctx)
	if ts, _ := h.core.queryTasks(ctx, ""); len(ts) != 0 {
		t.Fatal("came back")
	}
	// Without MariaDB, a backup of "every database" has nothing to do.
	task, _ := h.core.tasksCreate(ctx, nil, &rpc.TaskSettings{Name: "db", Kind: rpc.TaskBackupMariaDB, Schedule: schedule.Spec{Type: schedule.Daily}})
	if l := h.runTask(task.ID); l.Run.State != rpc.RunOK || !strings.Contains(l.Log, "chưa được cài") {
		t.Fatalf("%+v", l)
	}
}

func TestSweepStrays(t *testing.T) {
	h := newHarness(t)
	c := h.core
	put := func(p string) {
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, []byte("x"), 0o600)
	}
	followed := c.taskLogPath(41)
	c.tasks.running[7] = 41
	stray := c.taskLogPath(40)
	tmp := filepath.Join(c.backupTmpDir(), "files_t1_20270101-000000.tar.gz")
	half := filepath.Join(c.filesBackupDir(), "files_t1_20270101-000000.tar.gz.tmp")
	kept := filepath.Join(c.filesBackupDir(), "files_t1_20270101-000001.tar.gz")
	imp := filepath.Join(c.maria.BackupDir, ".import-abc")
	dump := filepath.Join(c.maria.BackupDir, "shop_20270101-000000.sql.gz")
	for _, p := range []string{followed, stray, tmp, half, kept, imp, dump} {
		put(p)
	}
	c.sweepStrays()
	for p, want := range map[string]bool{followed: true, stray: false, tmp: false, half: false, kept: true, imp: false, dump: true} {
		_, err := os.Stat(p)
		if (err == nil) != want {
			t.Errorf("%s: exists=%v, want %v", filepath.Base(p), err == nil, want)
		}
	}
}
