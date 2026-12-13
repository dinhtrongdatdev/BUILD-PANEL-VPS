package core

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

func listed(t *testing.T, h *harness, m rpc.Meta, dir string) map[string]rpc.FileEntry {
	t.Helper()
	l, err := call[rpc.FilePathReq, rpc.FileListResp](h, rpc.MFilesList, m, &rpc.FilePathReq{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]rpc.FileEntry{}
	for _, e := range l.Entries {
		out[e.Name] = e
	}
	return out
}

func TestFileLabels(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	ctx := context.Background()
	for _, d := range []string{"/www/wwwroot/shop", "/www/wwwroot/shop/api", "/www/wwwroot/blog"} {
		if _, err := call[rpc.FilePathReq, rpc.FileEntryResp](h, rpc.MFilesMkdir, m, &rpc.FilePathReq{Path: d}); err != nil {
			t.Fatal(err)
		}
	}
	label := func(p string, tags []string, note string) error {
		_, err := call[rpc.FileLabelReq, rpc.Empty](h, rpc.MFilesLabel, m, &rpc.FileLabelReq{Path: p, Tags: tags, Note: note})
		return err
	}

	// Tags are trimmed, empty and repeated ones dropped.
	if err := label("/www/wwwroot/shop", []string{" khách  A ", "", "Khách A", "prod"}, " cửa hàng chính "); err != nil {
		t.Fatal(err)
	}
	e := listed(t, h, m, "/www/wwwroot")["shop"]
	if !reflect.DeepEqual(e.Tags, []string{"khách A", "prod"}) || e.Note != "cửa hàng chính" {
		t.Fatalf("labels: %+v", e)
	}
	wantCode(t, label("/www/wwwroot/shop", []string{strings.Repeat("x", 25)}, ""), 400, "invalid")
	wantCode(t, label("/www/wwwroot/shop", []string{"a,b"}, ""), 400, "invalid")
	wantCode(t, label("/www/wwwroot/shop", nil, strings.Repeat("n", 501)), 400, "invalid")
	wantCode(t, label("/etc", []string{"x"}, ""), 400, "invalid")
	_, err := call[rpc.FileLabelReq, rpc.Empty](h, rpc.MFilesLabel, rpc.Meta{ClientIP: adminIP}, &rpc.FileLabelReq{Path: "/www/wwwroot/shop", Tags: []string{"x"}})
	wantCode(t, err, 401, "unauthorized")

	// A label follows a rename, its children's labels too.
	if err := label("/www/wwwroot/shop/api", []string{"api"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := call[rpc.FileRenameReq, rpc.FileEntryResp](h, rpc.MFilesRename, m, &rpc.FileRenameReq{Path: "/www/wwwroot/shop", Name: "store"}); err != nil {
		t.Fatal(err)
	}
	if e := listed(t, h, m, "/www/wwwroot")["store"]; e.Note != "cửa hàng chính" {
		t.Fatalf("after rename: %+v", e)
	}
	if e := listed(t, h, m, "/www/wwwroot/store")["api"]; !reflect.DeepEqual(e.Tags, []string{"api"}) {
		t.Fatalf("child after rename: %+v", e)
	}
	// ...and a move.
	if _, err := call[rpc.FileTransferReq, rpc.Empty](h, rpc.MFilesMove, m, &rpc.FileTransferReq{Sources: []string{"/www/wwwroot/store/api"}, Dest: "/www/wwwroot/blog"}); err != nil {
		t.Fatal(err)
	}
	if e := listed(t, h, m, "/www/wwwroot/blog")["api"]; !reflect.DeepEqual(e.Tags, []string{"api"}) {
		t.Fatalf("after move: %+v", e)
	}
	// Clearing both removes the row; deleting the folder forgets its labels.
	if err := label("/www/wwwroot/blog/api", nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := call[rpc.FileDeleteReq, rpc.Empty](h, rpc.MFilesDelete, m, &rpc.FileDeleteReq{Paths: []string{"/www/wwwroot/store"}}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := h.core.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM file_labels").Scan(&n); err != nil || n != 0 {
		t.Fatalf("labels left: %d %v", n, err)
	}

	// A folder holding a project or a website says so.
	if _, err := h.core.db.ExecContext(ctx, `INSERT INTO projects(name, settings, created_at) VALUES
 ('hello', '{"name":"hello","runtime":"python","dir":"/www/wwwroot/blog/api"}', 1),
 ('srv', '{"name":"srv","exec":"/www/wwwroot/blog/bin/server"}', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.core.db.ExecContext(ctx, `INSERT INTO sites(name, settings, created_at) VALUES ('blog', '{"name":"blog","root":"/www/wwwroot/blog"}', 1)`); err != nil {
		t.Fatal(err)
	}
	got := listed(t, h, m, "/www/wwwroot")["blog"].Uses
	want := []rpc.FileUse{
		{Kind: "python", Name: "hello", Path: "/www/wwwroot/blog/api"},
		{Kind: "go", Name: "srv", Path: "/www/wwwroot/blog/bin"},
		{Kind: "website", Name: "blog", Path: "/www/wwwroot/blog"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("uses: %+v", got)
	}
	if u := listed(t, h, m, "/www/wwwroot/blog")["api"].Uses; len(u) != 1 || u[0].Name != "hello" {
		t.Fatalf("child uses: %+v", u)
	}
}
