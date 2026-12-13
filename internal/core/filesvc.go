package core

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os/user"
	"path"
	"sort"
	"strconv"
	"strings"

	"vpanel/internal/goapp"
	"vpanel/internal/rpc"
)

// File manager. Everything happens inside /www/wwwroot through the files
// package. Each change is written to the audit log with the paths it
// touched.

func short(paths []string) string {
	s := strings.Join(paths, ", ")
	if len(s) > 500 {
		s = s[:500] + "…"
	}
	return s
}

func (c *Core) filesList(ctx context.Context, _ *rpc.Call, req *rpc.FilePathReq) (*rpc.FileListResp, error) {
	l, err := c.fs.List(req.Path)
	if err != nil {
		return nil, err
	}
	c.labelEntries(ctx, l.Path, l.Entries)
	return l, nil
}

func (c *Core) filesRead(_ context.Context, _ *rpc.Call, req *rpc.FilePathReq) (*rpc.FileReadResp, error) {
	return c.fs.Read(req.Path)
}

func (c *Core) filesWrite(ctx context.Context, call *rpc.Call, req *rpc.FileWriteReq) (*rpc.FileEntryResp, error) {
	e, err := c.fs.Write(req)
	action := "file.save"
	if req.Create {
		action = "file.create"
	}
	c.record(ctx, call, action, req.Path, strconv.Itoa(len(req.Content))+" byte", err == nil)
	if err != nil {
		return nil, err
	}
	return &rpc.FileEntryResp{Entry: e}, nil
}

func (c *Core) filesMkdir(ctx context.Context, call *rpc.Call, req *rpc.FilePathReq) (*rpc.FileEntryResp, error) {
	e, err := c.fs.Mkdir(req.Path)
	c.record(ctx, call, "file.mkdir", req.Path, "", err == nil)
	if err != nil {
		return nil, err
	}
	return &rpc.FileEntryResp{Entry: e}, nil
}

func (c *Core) filesRename(ctx context.Context, call *rpc.Call, req *rpc.FileRenameReq) (*rpc.FileEntryResp, error) {
	e, err := c.fs.Rename(req.Path, req.Name)
	c.record(ctx, call, "file.rename", req.Path, "→ "+req.Name, err == nil)
	if err != nil {
		return nil, err
	}
	c.moveLabels(ctx, req.Path, e.Path)
	return &rpc.FileEntryResp{Entry: e}, nil
}

func (c *Core) filesCopy(ctx context.Context, call *rpc.Call, req *rpc.FileTransferReq) (*rpc.Empty, error) {
	err := c.fs.Copy(req)
	c.record(ctx, call, "file.copy", req.Dest, short(req.Sources), err == nil)
	if err != nil {
		return nil, err
	}
	return &rpc.Empty{}, nil
}

func (c *Core) filesMove(ctx context.Context, call *rpc.Call, req *rpc.FileTransferReq) (*rpc.Empty, error) {
	err := c.fs.Move(req)
	c.record(ctx, call, "file.move", req.Dest, short(req.Sources), err == nil)
	if err != nil {
		return nil, err
	}
	for _, src := range req.Sources {
		c.moveLabels(ctx, src, strings.TrimSuffix(req.Dest, "/")+"/"+path.Base(src))
	}
	return &rpc.Empty{}, nil
}

func (c *Core) filesDelete(ctx context.Context, call *rpc.Call, req *rpc.FileDeleteReq) (*rpc.Empty, error) {
	err := c.fs.Delete(req)
	action := "file.delete"
	if req.Permanent {
		action = "file.delete_permanent"
	}
	c.record(ctx, call, action, short(req.Paths), "", err == nil)
	if err != nil {
		return nil, err
	}
	for _, p := range req.Paths {
		c.dropLabels(ctx, p)
	}
	return &rpc.Empty{}, nil
}

func (c *Core) filesChmod(ctx context.Context, call *rpc.Call, req *rpc.FileChmodReq) (*rpc.Empty, error) {
	err := c.fs.Chmod(req)
	detail := req.Mode
	if req.Recursive {
		detail += " (đệ quy)"
	}
	c.record(ctx, call, "file.chmod", short(req.Paths), detail, err == nil)
	if err != nil {
		return nil, err
	}
	return &rpc.Empty{}, nil
}

// owners lists who files may be given to: root, the web server account if
// there is one, and every project's account.
func (c *Core) owners(ctx context.Context) []string {
	out := []string{"root"}
	if _, err := user.Lookup("www-data"); err == nil {
		out = append(out, "www-data")
	}
	if all, err := c.allProjects(ctx); err == nil {
		var names []string
		for _, r := range all {
			names = append(names, goapp.UserName(r.s.Name))
		}
		sort.Strings(names)
		out = append(out, names...)
	}
	return out
}

func (c *Core) filesOwners(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.FileOwnersResp, error) {
	return &rpc.FileOwnersResp{Owners: c.owners(ctx)}, nil
}

func (c *Core) filesChown(ctx context.Context, call *rpc.Call, req *rpc.FileChownReq) (*rpc.Empty, error) {
	allowed := false
	for _, o := range c.owners(ctx) {
		if o == req.Owner {
			allowed = true
		}
	}
	if !allowed {
		return nil, rpc.Invalid("Chủ sở hữu không hợp lệ")
	}
	uid, gid := 0, 0
	if !c.dev {
		u, err := user.Lookup(req.Owner)
		if err != nil {
			return nil, rpc.Invalid("Không tìm thấy user " + req.Owner)
		}
		uid, _ = strconv.Atoi(u.Uid)
		gid, _ = strconv.Atoi(u.Gid)
	}
	err := c.fs.Chown(req.Paths, uid, gid, req.Recursive)
	c.record(ctx, call, "file.chown", short(req.Paths), req.Owner, err == nil)
	if err != nil {
		return nil, err
	}
	return &rpc.Empty{}, nil
}

func (c *Core) filesExtract(ctx context.Context, call *rpc.Call, req *rpc.FileExtractReq) (*rpc.FileExtractResp, error) {
	out, err := c.fs.Extract(req)
	detail := "→ " + req.Dest
	if out != nil {
		detail += ", " + strconv.Itoa(out.Files) + " tệp"
	}
	c.record(ctx, call, "file.extract", req.Path, detail, err == nil)
	return out, err
}

func (c *Core) filesCompress(ctx context.Context, call *rpc.Call, req *rpc.FileCompressReq) (*rpc.FileEntryResp, error) {
	e, err := c.fs.Compress(req)
	c.record(ctx, call, "file.compress", req.Dest, short(req.Paths), err == nil)
	if err != nil {
		return nil, err
	}
	return &rpc.FileEntryResp{Entry: e}, nil
}

func (c *Core) filesSearch(_ context.Context, _ *rpc.Call, req *rpc.FileSearchReq) (*rpc.FileSearchResp, error) {
	return c.fs.Search(req.Path, req.Query)
}

func (c *Core) filesSize(_ context.Context, _ *rpc.Call, req *rpc.FilePathReq) (*rpc.FileSizeResp, error) {
	return c.fs.Size(req.Path)
}

func (c *Core) filesTrash(_ context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.TrashResp, error) {
	return c.fs.Trash()
}

func (c *Core) filesRestore(ctx context.Context, call *rpc.Call, req *rpc.TrashIDReq) (*rpc.Empty, error) {
	err := c.fs.Restore(req.ID)
	c.record(ctx, call, "file.restore", req.ID, "", err == nil)
	if err != nil {
		return nil, err
	}
	return &rpc.Empty{}, nil
}

func (c *Core) filesPurge(ctx context.Context, call *rpc.Call, req *rpc.TrashIDReq) (*rpc.Empty, error) {
	err := c.fs.Purge(req.ID)
	target := req.ID
	if target == "" {
		target = "toàn bộ thùng rác"
	}
	c.record(ctx, call, "file.purge", target, "", err == nil)
	if err != nil {
		return nil, err
	}
	return &rpc.Empty{}, nil
}

// filesUpload receives a file as the raw request body.
func (c *Core) filesUpload(ctx context.Context, call *rpc.Call, params url.Values, body io.Reader) (any, error) {
	dir, name := params.Get("dir"), params.Get("name")
	e, err := c.fs.Upload(dir, name, params.Get("overwrite") == "1", body)
	target := strings.TrimSuffix(dir, "/") + "/" + name
	detail := ""
	if err == nil {
		detail = strconv.FormatInt(e.Size, 10) + " byte"
	}
	c.record(ctx, call, "file.upload", target, detail, err == nil)
	if err != nil {
		return nil, err
	}
	return &rpc.FileUploadResp{Entry: e}, nil
}

// filesDownload streams a file (or a directory as a zip) back.
func (c *Core) filesDownload(_ context.Context, _ *rpc.Call, params url.Values) (*rpc.Download, error) {
	body, name, size, err := c.fs.Download(params.Get("path"))
	if err != nil {
		return nil, err
	}
	return &rpc.Download{Body: body, Name: name, Size: size}, nil
}

var _ = http.StatusOK
