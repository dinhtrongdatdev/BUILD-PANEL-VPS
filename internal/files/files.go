// Package files is the panel's file manager. It works inside one directory
// tree, /www/wwwroot, through an os.Root: no request can reach a path
// outside it, whatever ".." or symlink it contains. Inside it, a link is
// never followed out of its top-level folder, and nothing that goes through
// a whole tree enters one (walk.go says why and how). New files and
// directories take the owner of the directory they are created in, so what
// is put into a project's directory belongs to that project's user.
package files

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

const (
	// Display is the logical path every request and reply uses.
	Display = "/www/wwwroot"
	// area is the directory under the physical base that Display maps to.
	area = "wwwroot"
	// trashDir lives beside the area, so it can never be reached by path.
	trashDir = ".recycle"

	maxList      = 5000
	maxEditBytes = 2 << 20
	maxUpload    = 2 << 30
	maxName      = 255
)

// errCount: one action takes at most what one listing shows.
var errCount = rpc.Invalid("Chọn từ 1 đến 5.000 mục")

// Manager performs file operations under one base directory.
type Manager struct {
	base string   // physical directory holding wwwroot/ and .recycle/
	root *os.Root // opened at base
	// Own sets ownership of new entries. Off on development machines.
	Own bool
	now func() time.Time

	idMu   sync.Mutex
	names  map[uint32]string
	groups map[uint32]string
}

// New opens (creating if needed) the file manager's tree under base:
// base/wwwroot (0755, the area) and base/.recycle (0700, the bin).
func New(base string, own bool) (*Manager, error) {
	for _, d := range []struct {
		p    string
		mode os.FileMode
	}{
		{base, 0o755},
		{filepath.Join(base, area), 0o755},
		{filepath.Join(base, trashDir), 0o700},
	} {
		if err := os.MkdirAll(d.p, d.mode); err != nil {
			return nil, err
		}
		if err := os.Chmod(d.p, d.mode); err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	return &Manager{base: base, root: root, Own: own, now: time.Now,
		names: map[uint32]string{}, groups: map[uint32]string{}}, nil
}

// Close releases the root.
func (m *Manager) Close() error { return m.root.Close() }

// Physical returns the on-disk path for a logical path that has already
// been validated with Rel.
func (m *Manager) Physical(rel string) string {
	return filepath.Join(m.base, filepath.FromSlash(rel))
}

// ---- errors ----

func errCode(status int, code, msg string) *rpc.Error { return rpc.NewError(status, code, msg) }

var (
	errOutside  = errCode(http.StatusBadRequest, "invalid", "Đường dẫn phải nằm trong "+Display)
	errNotFound = errCode(http.StatusNotFound, "not_found", "Không tìm thấy file hoặc thư mục")
	errRootOp   = errCode(http.StatusBadRequest, "invalid", "Không thể thao tác trên chính thư mục "+Display)
)

func existsErr(names ...string) *rpc.Error {
	msg := "Đã tồn tại: " + strings.Join(names, ", ")
	if len(msg) > 400 {
		msg = msg[:400] + "…"
	}
	return errCode(http.StatusConflict, "exists", msg)
}

// wrap turns a filesystem error into one an administrator can read.
func wrap(err error) error {
	var e *rpc.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &e):
		return e
	case errors.Is(err, fs.ErrNotExist):
		return errNotFound
	case errors.Is(err, fs.ErrExist):
		return errCode(http.StatusConflict, "exists", "Đã tồn tại")
	case errors.Is(err, fs.ErrPermission):
		return errCode(http.StatusForbidden, "forbidden", "Không có quyền với đường dẫn này")
	}
	// os.Root errors name the path relative to the root, never the
	// physical base, so the message is safe to show.
	return errCode(http.StatusBadRequest, "fs_error", validate.Clip(err.Error(), 300))
}

// ---- paths ----

// Rel validates a logical path and returns it relative to the base, in
// slash form ("wwwroot/myapp/server"). A trailing slash is accepted.
func Rel(abs string) (string, error) {
	if abs == "" {
		return area, nil
	}
	if len(abs) > 1 && strings.HasSuffix(abs, "/") {
		abs = strings.TrimSuffix(abs, "/")
	}
	clean, err := validate.AbsPath(abs)
	if err != nil {
		return "", rpc.Invalid("Đường dẫn không hợp lệ")
	}
	if clean == Display {
		return area, nil
	}
	rest, ok := strings.CutPrefix(clean, Display+"/")
	if !ok {
		return "", errOutside
	}
	return area + "/" + rest, nil
}

// Abs turns a relative path back into its logical form.
func Abs(rel string) string { return "/www/" + rel }

func osPath(rel string) string { return filepath.FromSlash(rel) }

// ValidName checks one path component typed by the administrator.
func ValidName(n string) error {
	if n == "" || n == "." || n == ".." || len(n) > maxName || strings.ContainsAny(n, `/\`) {
		return rpc.Invalid("Tên không hợp lệ")
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return rpc.Invalid("Tên chứa ký tự không hợp lệ")
		}
	}
	return nil
}

// ---- entries ----

func permString(mode fs.FileMode) string {
	const rwx = "rwxrwxrwx"
	b := []byte("---------")
	for i := 0; i < 9; i++ {
		if mode&(1<<uint(8-i)) != 0 {
			b[i] = rwx[i]
		}
	}
	return string(b)
}

func (m *Manager) userName(uid uint32) string {
	m.idMu.Lock()
	defer m.idMu.Unlock()
	if n, ok := m.names[uid]; ok {
		return n
	}
	n := strconv.FormatUint(uint64(uid), 10)
	if u, err := user.LookupId(n); err == nil {
		n = u.Username
	}
	m.names[uid] = n
	return n
}

func (m *Manager) groupName(gid uint32) string {
	m.idMu.Lock()
	defer m.idMu.Unlock()
	if n, ok := m.groups[gid]; ok {
		return n
	}
	n := strconv.FormatUint(uint64(gid), 10)
	if g, err := user.LookupGroupId(n); err == nil {
		n = g.Name
	}
	m.groups[gid] = n
	return n
}

func (m *Manager) entry(rel string, fi fs.FileInfo) rpc.FileEntry {
	e := rpc.FileEntry{
		Name:  fi.Name(),
		Path:  Abs(rel),
		Size:  fi.Size(),
		Mode:  "0" + strconv.FormatUint(uint64(fi.Mode().Perm()), 8),
		Perm:  permString(fi.Mode().Perm()),
		MTime: fi.ModTime().Unix(),
	}
	if rel == area {
		e.Name = area
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		e.Type = "link"
		if t, err := m.root.Readlink(osPath(rel)); err == nil {
			e.LinkTarget = validate.Clip(t, 1024)
		}
	case fi.IsDir():
		e.Type = "dir"
		e.Size = 0
	default:
		e.Type = "file"
		e.Executable = fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
	}
	if uid, gid, ok := ids(fi); ok {
		e.Owner, e.Group = m.userName(uid), m.groupName(gid)
	}
	return e
}

// Entry describes one path.
func (m *Manager) Entry(abs string) (rpc.FileEntry, error) {
	rel, err := m.rel(abs)
	if err != nil {
		return rpc.FileEntry{}, err
	}
	fi, err := m.root.Lstat(osPath(rel))
	if err != nil {
		return rpc.FileEntry{}, wrap(err)
	}
	return m.entry(rel, fi), nil
}

// ---- ownership ----

// ownerOf returns the uid and gid owning rel.
func (m *Manager) ownerOf(rel string) (int, int, bool) {
	fi, err := m.root.Lstat(osPath(rel))
	if err != nil {
		return 0, 0, false
	}
	uid, gid, ok := ids(fi)
	return int(uid), int(gid), ok
}

// ---- listing and reading ----

// List returns a directory's entries, directories first, then by name.
func (m *Manager) List(abs string) (*rpc.FileListResp, error) {
	rel, err := m.rel(abs)
	if err != nil {
		return nil, err
	}
	d, err := m.openDir(rel)
	if err != nil {
		return nil, wrap(err)
	}
	defer d.Close()
	f, err := d.Open(".")
	if err != nil {
		return nil, wrap(err)
	}
	defer f.Close()
	des, err := f.ReadDir(maxList + 1)
	if err != nil && err != io.EOF {
		return nil, wrap(err)
	}
	out := &rpc.FileListResp{Path: Abs(rel), Entries: make([]rpc.FileEntry, 0, len(des))}
	if len(des) > maxList {
		des, out.Truncated = des[:maxList], true
	}
	if rel != area {
		out.Parent = Abs(path.Dir(rel))
	}
	for _, d := range des {
		info, err := d.Info()
		if err != nil {
			continue
		}
		out.Entries = append(out.Entries, m.entry(rel+"/"+d.Name(), info))
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if (a.Type == "dir") != (b.Type == "dir") {
			return a.Type == "dir"
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return out, nil
}

func isText(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, c := range b {
		if c == 0 {
			return false
		}
	}
	return true
}

// Read returns a text file for the editor.
func (m *Manager) Read(abs string) (*rpc.FileReadResp, error) {
	rel, err := m.relChild(abs)
	if err != nil {
		return nil, err
	}
	tooLarge := errCode(http.StatusRequestEntityTooLarge, "too_large", "File lớn hơn 2 MB, hãy tải xuống để xem")
	f, fi, err := m.openRegular(rel)
	if err == errNotRegular {
		return nil, rpc.Invalid("Chỉ mở được file thường")
	}
	if err != nil {
		return nil, wrap(err)
	}
	defer f.Close()
	if fi.Size() > maxEditBytes {
		return nil, tooLarge
	}
	// The size was checked on the open file, and no more than that is read
	// whatever the file grows to meanwhile.
	b, err := io.ReadAll(io.LimitReader(f, maxEditBytes+1))
	if err != nil {
		return nil, wrap(err)
	}
	if len(b) > maxEditBytes {
		return nil, tooLarge
	}
	if !isText(b) {
		return nil, errCode(http.StatusUnsupportedMediaType, "binary", "Đây là file nhị phân, không mở được bằng trình soạn thảo")
	}
	return &rpc.FileReadResp{Path: Abs(rel), Content: string(b), Size: fi.Size(), MTimeMs: fi.ModTime().UnixMilli()}, nil
}

// tempName returns a name for a scratch file next to rel.
func (m *Manager) tempName(dir string) string {
	return dir + "/.vpanel-tmp-" + strconv.FormatInt(m.now().UnixNano(), 36)
}

// Write saves a text file atomically, keeping the mode and owner of the
// file it replaces.
func (m *Manager) Write(req *rpc.FileWriteReq) (rpc.FileEntry, error) {
	rel, err := m.relChild(req.Path)
	if err != nil {
		return rpc.FileEntry{}, err
	}
	if len(req.Content) > maxEditBytes {
		return rpc.FileEntry{}, errCode(http.StatusRequestEntityTooLarge, "too_large", "Nội dung lớn hơn 2 MB")
	}
	if err := ValidName(path.Base(rel)); err != nil {
		return rpc.FileEntry{}, err
	}
	mode := fs.FileMode(0o644)
	uid, gid, haveOwner := -1, -1, false
	fi, statErr := m.root.Lstat(osPath(rel))
	switch {
	case statErr == nil && req.Create:
		return rpc.FileEntry{}, existsErr(path.Base(rel))
	case statErr == nil:
		if !fi.Mode().IsRegular() {
			return rpc.FileEntry{}, rpc.Invalid("Chỉ ghi được vào file thường")
		}
		if req.ExpectMTimeMs != 0 && fi.ModTime().UnixMilli() != req.ExpectMTimeMs {
			return rpc.FileEntry{}, errCode(http.StatusConflict, "conflict", "File đã bị thay đổi trên máy chủ kể từ lúc bạn mở")
		}
		mode = fi.Mode().Perm()
		if u, g, ok := ids(fi); ok {
			uid, gid, haveOwner = int(u), int(g), true
		}
	case !errors.Is(statErr, fs.ErrNotExist):
		return rpc.FileEntry{}, wrap(statErr)
	case !req.Create:
		return rpc.FileEntry{}, errNotFound
	}
	if pfi, err := m.root.Stat(osPath(path.Dir(rel))); err != nil || !pfi.IsDir() {
		return rpc.FileEntry{}, rpc.Invalid("Thư mục chứa không tồn tại")
	}
	tmp := m.tempName(path.Dir(rel))
	// O_EXCL: a name that is already there (a link, say) is never written
	// through.
	f, err := m.root.OpenFile(osPath(tmp), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return rpc.FileEntry{}, wrap(err)
	}
	_, err = f.WriteString(req.Content)
	if cerr := m.seal(f, path.Dir(rel), path.Base(rel), mode, uid, gid, haveOwner); err == nil {
		err = cerr
	}
	if err != nil {
		_ = m.root.Remove(osPath(tmp))
		return rpc.FileEntry{}, wrap(err)
	}
	if err := m.root.Rename(osPath(tmp), osPath(rel)); err != nil {
		_ = m.root.Remove(osPath(tmp))
		return rpc.FileEntry{}, wrap(err)
	}
	return m.Entry(Abs(rel))
}

// Mkdir creates one directory.
func (m *Manager) Mkdir(abs string) (rpc.FileEntry, error) {
	rel, err := m.relChild(abs)
	if err != nil {
		return rpc.FileEntry{}, err
	}
	if err := ValidName(path.Base(rel)); err != nil {
		return rpc.FileEntry{}, err
	}
	if err := m.mkdir(rel); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return rpc.FileEntry{}, existsErr(path.Base(rel))
		}
		return rpc.FileEntry{}, wrap(err)
	}
	return m.Entry(Abs(rel))
}

// mkdir creates the directory rel (0755, owned like the directory holding
// it), through that directory's handle.
func (m *Manager) mkdir(rel string) error {
	dir, err := m.parent(rel)
	if err != nil {
		return err
	}
	defer dir.Close()
	name := path.Base(rel)
	if err := dir.Mkdir(name, 0o755); err != nil {
		return err
	}
	_ = dir.Chmod(name, 0o755)
	if m.Own {
		if fi, err := dir.Stat("."); err == nil {
			if uid, gid, ok := ids(fi); ok {
				_ = dir.Lchown(name, int(uid), int(gid))
			}
		}
	}
	return nil
}

// MkdirAll creates a directory and its parents (used for project folders).
func (m *Manager) MkdirAll(abs string) error {
	rel, err := m.relChild(abs)
	if err != nil {
		return err
	}
	segs := strings.Split(rel, "/")
	for i := 2; i <= len(segs); i++ {
		p := strings.Join(segs[:i], "/")
		err := m.mkdir(p)
		if err == nil {
			continue
		}
		if !errors.Is(err, fs.ErrExist) {
			return wrap(err)
		}
		if fi, serr := m.root.Lstat(osPath(p)); serr != nil || !fi.IsDir() {
			return rpc.Invalid(Abs(p) + " đã tồn tại và không phải thư mục")
		}
	}
	return nil
}

// Rename gives an entry a new name in the same directory.
func (m *Manager) Rename(abs, name string) (rpc.FileEntry, error) {
	rel, err := m.relChild(abs)
	if err != nil {
		return rpc.FileEntry{}, err
	}
	if err := ValidName(name); err != nil {
		return rpc.FileEntry{}, err
	}
	if _, err := m.root.Lstat(osPath(rel)); err != nil {
		return rpc.FileEntry{}, wrap(err)
	}
	target := path.Dir(rel) + "/" + name
	if target == rel {
		return m.Entry(Abs(rel))
	}
	if _, err := m.root.Lstat(osPath(target)); err == nil {
		return rpc.FileEntry{}, existsErr(name)
	}
	if err := m.root.Rename(osPath(rel), osPath(target)); err != nil {
		return rpc.FileEntry{}, wrap(err)
	}
	return m.Entry(Abs(target))
}

// ---- copy, move, delete ----

type transfer struct{ src, dst string }

// plan resolves a copy/move request and checks it before anything happens.
func (m *Manager) plan(req *rpc.FileTransferReq) ([]transfer, error) {
	if len(req.Sources) == 0 || len(req.Sources) > maxList {
		return nil, errCount
	}
	dest, err := m.rel(req.Dest)
	if err != nil {
		return nil, err
	}
	if fi, err := m.root.Stat(osPath(dest)); err != nil || !fi.IsDir() {
		return nil, rpc.Invalid("Thư mục đích không tồn tại")
	}
	var out []transfer
	var clash []string
	seen := map[string]bool{}
	for _, s := range req.Sources {
		src, err := m.relChild(s)
		if err != nil {
			return nil, err
		}
		if _, err := m.root.Lstat(osPath(src)); err != nil {
			return nil, wrap(err)
		}
		dst := dest + "/" + path.Base(src)
		if dst == src {
			return nil, rpc.Invalid("Đích trùng với nguồn: " + path.Base(src))
		}
		if dest == src || strings.HasPrefix(dest+"/", src+"/") {
			return nil, rpc.Invalid("Không thể đặt một thư mục vào bên trong chính nó: " + path.Base(src))
		}
		if seen[dst] {
			return nil, rpc.Invalid("Hai mục trùng tên: " + path.Base(src))
		}
		seen[dst] = true
		if _, err := m.root.Lstat(osPath(dst)); err == nil {
			if !req.Overwrite {
				clash = append(clash, path.Base(src))
			}
		}
		out = append(out, transfer{src, dst})
	}
	if len(clash) > 0 {
		return nil, existsErr(clash...)
	}
	return out, nil
}

// Copy copies entries into a directory. Copies take the owner of the
// destination directory.
func (m *Manager) Copy(req *rpc.FileTransferReq) error {
	plan, err := m.plan(req)
	if err != nil {
		return err
	}
	for _, t := range plan {
		if req.Overwrite {
			if err := m.root.RemoveAll(osPath(t.dst)); err != nil {
				return wrap(err)
			}
		}
		if err := m.copyTree(t.src, t.dst); err != nil {
			return wrap(err)
		}
	}
	return nil
}

// copyTree copies src to dst (which must not exist), walking both trees by
// handle: the source as described in walk.go, the copy through the handles
// of the directories it has just made. So if a directory of the copy is
// replaced by a link while it is being filled, what is written still lands
// below the destination.
func (m *Manager) copyTree(src, dst string) error {
	uid, gid, own := m.ownerOf(path.Dir(dst))
	own = own && m.Own
	from, err := m.parent(src)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := m.parent(dst)
	if err != nil {
		return err
	}
	defer to.Close()
	fi, err := from.Lstat(path.Base(src))
	if err != nil {
		return err
	}
	return copyNode(from, path.Base(src), fi, to, path.Base(dst), own, uid, gid)
}

func copyNode(from *os.Root, name string, fi fs.FileInfo, to *os.Root, as string, own bool, uid, gid int) error {
	perm := fi.Mode().Perm()
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		// A link is copied as a link, never as what it points to.
		link, err := from.Readlink(name)
		if err != nil {
			return err
		}
		if err := to.Symlink(link, as); err != nil {
			return err
		}
	case fi.IsDir():
		sub, ok, err := enter(from, name, fi)
		if err != nil {
			return err
		}
		if !ok {
			return nil // no longer the directory that was seen
		}
		defer sub.Close()
		if err := to.Mkdir(as, perm); err != nil {
			return err
		}
		_ = to.Chmod(as, perm)
		out, err := to.OpenRoot(as)
		if err != nil {
			return err
		}
		defer out.Close()
		names, err := readNames(sub)
		if err != nil {
			return err
		}
		for _, c := range names {
			cfi, err := sub.Lstat(c)
			if err != nil {
				continue // gone since the directory was read
			}
			if err := copyNode(sub, c, cfi, out, c, own, uid, gid); err != nil {
				return err
			}
		}
	case fi.Mode().IsRegular():
		return copyFile(from, name, to, as, perm, own, uid, gid)
	default:
		return nil // devices, sockets: not copied
	}
	if own {
		_ = to.Lchown(as, uid, gid)
	}
	return nil
}

// copyFile copies one regular file. Mode and owner are set on the open file
// (see seal for why not by name).
func copyFile(from *os.Root, name string, to *os.Root, as string, mode fs.FileMode, own bool, uid, gid int) error {
	in, err := from.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := to.OpenFile(as, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Chmod(mode)
	}
	if err == nil && own {
		_ = out.Chown(uid, gid)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// Move moves entries into a directory. Moved entries keep their owner.
func (m *Manager) Move(req *rpc.FileTransferReq) error {
	plan, err := m.plan(req)
	if err != nil {
		return err
	}
	for _, t := range plan {
		if req.Overwrite {
			if err := m.root.RemoveAll(osPath(t.dst)); err != nil {
				return wrap(err)
			}
		}
		if err := m.root.Rename(osPath(t.src), osPath(t.dst)); err != nil {
			return wrap(err)
		}
	}
	return nil
}

// Delete moves entries to the recycle bin, or removes them for good.
func (m *Manager) Delete(req *rpc.FileDeleteReq) error {
	if len(req.Paths) == 0 || len(req.Paths) > maxList {
		return errCount
	}
	rels := make([]string, 0, len(req.Paths))
	for _, p := range req.Paths {
		rel, err := m.relChild(p)
		if err != nil {
			return err
		}
		if _, err := m.root.Lstat(osPath(rel)); err != nil {
			return wrap(err)
		}
		rels = append(rels, rel)
	}
	for _, rel := range rels {
		var err error
		if req.Permanent {
			err = m.root.RemoveAll(osPath(rel))
		} else {
			err = m.toTrash(rel)
		}
		if err != nil {
			return wrap(err)
		}
	}
	return nil
}

// ---- permissions ----

// parseMode accepts "755" or "0644". Setuid, setgid and sticky bits are
// refused: a setuid file in a web directory is a way for anyone who can
// run it to become its owner.
func parseMode(s string) (fs.FileMode, error) {
	s = strings.TrimSpace(s)
	if len(s) < 3 || len(s) > 4 {
		return 0, rpc.Invalid("Quyền phải là 3 hoặc 4 chữ số bát phân, ví dụ 755")
	}
	n, err := strconv.ParseUint(s, 8, 32)
	if err != nil {
		return 0, rpc.Invalid("Quyền phải là số bát phân, ví dụ 755")
	}
	if n > 0o777 {
		return 0, rpc.Invalid("Không cho phép bit setuid / setgid / sticky")
	}
	return fs.FileMode(n), nil
}

// Chmod changes permissions. Symlinks are never followed or changed.
func (m *Manager) Chmod(req *rpc.FileChmodReq) error {
	mode, err := parseMode(req.Mode)
	if err != nil {
		return err
	}
	for _, p := range req.Paths {
		rel, err := m.relChild(p)
		if err != nil {
			return err
		}
		err = m.each(rel, req.Recursive, func(n node) error {
			if n.info.Mode()&fs.ModeSymlink != 0 {
				return nil
			}
			return n.dir.Chmod(n.name, mode)
		})
		if err != nil {
			return wrap(err)
		}
	}
	return nil
}

// Chown gives entries to uid:gid. A symlink is given away itself, never what
// it points to.
func (m *Manager) Chown(paths []string, uid, gid int, recursive bool) error {
	for _, p := range paths {
		rel, err := m.relChild(p)
		if err != nil {
			return err
		}
		if !m.Own {
			continue
		}
		err = m.each(rel, recursive, func(n node) error {
			return n.dir.Lchown(n.name, uid, gid)
		})
		if err != nil {
			return wrap(err)
		}
	}
	return nil
}

// ChownTree gives a directory and everything in it to uid:gid. The area
// itself is refused.
func (m *Manager) ChownTree(abs string, uid, gid int) error {
	return m.Chown([]string{abs}, uid, gid, true)
}

// MakeExecutable adds the execute bits a program needs (owner, group, other
// read+execute: 0755 or the existing mode plus x).
func (m *Manager) MakeExecutable(abs string) error {
	rel, err := m.relChild(abs)
	if err != nil {
		return err
	}
	return wrap(m.each(rel, false, func(n node) error {
		if !n.info.Mode().IsRegular() {
			return errNotRegular
		}
		return n.dir.Chmod(n.name, n.info.Mode().Perm()|0o500)
	}))
}

// Open opens a regular file for reading (used to inspect a program).
func (m *Manager) Open(abs string) (*os.File, fs.FileInfo, error) {
	rel, err := m.relChild(abs)
	if err != nil {
		return nil, nil, err
	}
	f, fi, err := m.openRegular(rel)
	if err != nil {
		return nil, nil, wrap(err)
	}
	return f, fi, nil
}

// ---- search and size ----

// Search finds entries whose name contains q, below abs.
func (m *Manager) Search(abs, q string) (*rpc.FileSearchResp, error) {
	rel, err := m.rel(abs)
	if err != nil {
		return nil, err
	}
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" || len(q) > 100 {
		return nil, rpc.Invalid("Nhập từ 1 đến 100 ký tự để tìm")
	}
	out := &rpc.FileSearchResp{Entries: []rpc.FileEntry{}}
	visited := 0
	stop := errors.New("stop")
	err = m.walk(rel, func(n node, err error) error {
		if err != nil {
			return nil // unreadable subtree: skip it
		}
		visited++
		if visited > 200000 {
			out.Truncated = true
			return stop
		}
		if n.rel != rel && strings.Contains(strings.ToLower(n.name), q) {
			out.Entries = append(out.Entries, m.entry(n.rel, n.info))
			if len(out.Entries) >= 500 {
				out.Truncated = true
				return stop
			}
		}
		return nil
	})
	if err != nil && err != stop {
		return nil, wrap(err)
	}
	return out, nil
}

// Size adds up a directory.
func (m *Manager) Size(abs string) (*rpc.FileSizeResp, error) {
	rel, err := m.rel(abs)
	if err != nil {
		return nil, err
	}
	out := &rpc.FileSizeResp{}
	deadline := m.now().Add(10 * time.Second)
	stop := errors.New("stop")
	err = m.walk(rel, func(n node, err error) error {
		if err != nil {
			out.Partial = true
			return nil
		}
		if (out.Files+out.Dirs)%4096 == 0 && m.now().After(deadline) {
			out.Partial = true
			return stop
		}
		if n.info.IsDir() {
			if n.rel != rel {
				out.Dirs++
			}
			return nil
		}
		out.Files++
		if n.info.Mode().IsRegular() {
			out.Bytes += n.info.Size()
		}
		return nil
	})
	if err != nil && err != stop {
		return nil, wrap(err)
	}
	return out, nil
}

// ---- upload and download ----

// Upload stores r as dir/name. A Linux program becomes executable.
func (m *Manager) Upload(dirAbs, name string, overwrite bool, r io.Reader) (rpc.FileEntry, error) {
	dir, err := m.rel(dirAbs)
	if err != nil {
		return rpc.FileEntry{}, err
	}
	if err := ValidName(name); err != nil {
		return rpc.FileEntry{}, err
	}
	if fi, err := m.root.Stat(osPath(dir)); err != nil || !fi.IsDir() {
		return rpc.FileEntry{}, rpc.Invalid("Thư mục đích không tồn tại")
	}
	target := dir + "/" + name
	mode := fs.FileMode(0o644)
	uid, gid, haveOwner := -1, -1, false
	if fi, err := m.root.Lstat(osPath(target)); err == nil {
		if !overwrite {
			return rpc.FileEntry{}, existsErr(name)
		}
		if !fi.Mode().IsRegular() {
			return rpc.FileEntry{}, rpc.Invalid(name + " đã tồn tại và không phải file thường")
		}
		mode = fi.Mode().Perm()
		if u, g, ok := ids(fi); ok {
			uid, gid, haveOwner = int(u), int(g), true
		}
	}
	tmp := m.tempName(dir)
	f, err := m.root.OpenFile(osPath(tmp), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return rpc.FileEntry{}, wrap(err)
	}
	// The first bytes say whether this is a Linux program. They are taken
	// from the upload as it passes: the temporary file is never opened again
	// by name, which by then may be something else (see seal).
	var head [4]byte
	lr := io.LimitReader(r, maxUpload+1)
	k, err := io.ReadFull(lr, head[:])
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		err = nil // shorter than four bytes
	}
	n := int64(k)
	if err == nil {
		_, err = f.Write(head[:k])
	}
	if err == nil {
		var rest int64
		rest, err = io.Copy(f, lr)
		n += rest
	}
	if k == 4 && string(head[:]) == "\x7fELF" {
		mode |= 0o755
	}
	if cerr := m.seal(f, dir, name, mode, uid, gid, haveOwner); err == nil {
		err = cerr
	}
	fail := func(e error) (rpc.FileEntry, error) {
		_ = m.root.Remove(osPath(tmp))
		return rpc.FileEntry{}, e
	}
	if err != nil {
		return fail(wrap(err))
	}
	if n > maxUpload {
		return fail(errCode(http.StatusRequestEntityTooLarge, "too_large", "File lớn hơn giới hạn 2 GB"))
	}
	if err := m.root.Rename(osPath(tmp), osPath(target)); err != nil {
		return fail(wrap(err))
	}
	return m.Entry(Abs(target))
}

// Download opens a file for reading, or streams a directory as a zip.
// size is -1 when not known in advance.
func (m *Manager) Download(abs string) (body io.ReadCloser, name string, size int64, err error) {
	rel, err := m.rel(abs)
	if err != nil {
		return nil, "", 0, err
	}
	fi, err := m.root.Lstat(osPath(rel))
	if err != nil {
		return nil, "", 0, wrap(err)
	}
	switch {
	case fi.Mode().IsRegular():
		f, st, err := m.openRegular(rel)
		if err != nil {
			return nil, "", 0, wrap(err)
		}
		return f, fi.Name(), st.Size(), nil
	case fi.IsDir():
		pr, pw := io.Pipe()
		go func() {
			pw.CloseWithError(m.writeZip(pw, []string{rel}))
		}()
		return pr, path.Base(Abs(rel)) + ".zip", -1, nil
	}
	return nil, "", 0, rpc.Invalid("Không tải xuống được loại mục này")
}

// Import copies the regular files and directories under src (a directory
// outside the area, opened as a root so nothing in it can redirect the
// reads) into the directory dstAbs. Symlinks, special files and names
// starting with ".vpanel" are skipped, and so is anything that already
// exists at the destination. New entries take dst's owner.
func (m *Manager) Import(src *os.Root, dstAbs string) (int, error) {
	dst, err := Rel(dstAbs)
	if err != nil {
		return 0, err
	}
	uid, gid, own := m.ownerOf(dst)
	own = own && m.Own
	n := 0
	err = fs.WalkDir(src.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if strings.HasPrefix(path.Base(p), ".vpanel") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		target := dst + "/" + p
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			if err := m.root.Mkdir(osPath(target), info.Mode().Perm()|0o700); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
		case d.Type().IsRegular():
			if _, err := m.root.Lstat(osPath(target)); err == nil {
				return nil
			}
			in, err := src.Open(osPath(p))
			if err != nil {
				return err
			}
			out, err := m.root.OpenFile(osPath(target), os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
			if err != nil {
				in.Close()
				return err
			}
			_, err = io.Copy(out, in)
			in.Close()
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			_ = m.root.Chmod(osPath(target), info.Mode().Perm())
			n++
		default:
			return nil
		}
		if own {
			_ = m.root.Lchown(osPath(target), uid, gid)
		}
		return nil
	})
	return n, wrap(err)
}

// Exists reports whether a path exists (without following a final symlink).
func (m *Manager) Exists(abs string) bool {
	rel, err := Rel(abs)
	if err != nil {
		return false
	}
	_, err = m.root.Lstat(osPath(rel))
	return err == nil
}
