package files

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"vpanel/internal/rpc"
)

// Staying inside what was asked for.
//
// A folder in the area may belong to a hosted project, and the project's
// program can put anything into it: a symbolic link ("cache" -> "../shop"),
// or, while an operation is busy elsewhere in the tree, a link where a
// directory or a file was a moment ago. os.Root keeps every path inside /www
// but follows links within it. Left at that, something done to one project's
// folder, as root, could be carried into another project's files or into
// the recycle bin: compressing the folder would pack the neighbour's files,
// and a recursive change of owner would hand them over.
//
// Three rules prevent it:
//
//   - A path is resolved inside its top-level folder (/www/wwwroot/<name>).
//     A link on the way may lead elsewhere in that folder, never out of it.
//   - Whatever goes through a whole tree enters each directory by handle,
//     from its parent's handle, and only if it is still the directory Lstat
//     saw there. A link is never entered, so nothing outside the tree the
//     operation started on is reached.
//   - A single entry is acted on through the handle of the directory holding
//     it. If it is swapped for a link at the last moment, the link can only
//     lead to something below that same directory.

var (
	errLink = errCode(http.StatusBadRequest, "link",
		"Đường dẫn đi qua một liên kết (symlink) dẫn ra ngoài thư mục gốc của nó. Hãy mở thư mục thật mà liên kết trỏ tới.")
	errNotDir     = rpc.Invalid("Đây không phải thư mục")
	errNotRegular = rpc.Invalid("Không phải file thường")
)

// enter opens the directory name inside dir, provided it is a real directory
// and still the one fi (from Lstat) describes. ok is false for anything else,
// a link or a directory put there since included: the caller leaves it alone.
func enter(dir *os.Root, name string, fi fs.FileInfo) (sub *os.Root, ok bool, err error) {
	if !fi.IsDir() {
		return nil, false, nil
	}
	sub, err = dir.OpenRoot(name)
	if err != nil {
		return nil, false, err
	}
	st, err := sub.Stat(".")
	if err != nil {
		// Not being able to look is an error like any other, not a sign
		// that the directory changed: it must not pass for "nothing here".
		sub.Close()
		return nil, false, err
	}
	if !os.SameFile(fi, st) {
		sub.Close()
		return nil, false, nil
	}
	return sub, true, nil
}

// parent opens the directory holding rel, resolved inside rel's top-level
// folder. The caller closes it.
func (m *Manager) parent(rel string) (*os.Root, error) {
	segs := strings.Split(rel, "/")
	if len(segs) <= 2 {
		// The area itself or an entry right in it. /www and /www/wwwroot
		// belong to root: nobody else can put a link there.
		return m.root.OpenRoot(osPath(path.Dir(rel)))
	}
	top, err := m.openTop(segs[1])
	if err != nil {
		return nil, err
	}
	if len(segs) == 3 {
		return top, nil
	}
	defer top.Close()
	return top.OpenRoot(filepath.Join(segs[2 : len(segs)-1]...))
}

// openTop opens a top-level folder of the area, which must be a real
// directory.
func (m *Manager) openTop(name string) (*os.Root, error) {
	a, err := m.root.OpenRoot(area)
	if err != nil {
		return nil, err
	}
	defer a.Close()
	fi, err := a.Lstat(name)
	if err != nil {
		return nil, err
	}
	top, ok, err := enter(a, name, fi)
	switch {
	case err != nil:
		return nil, err
	case ok:
		return top, nil
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, errLink
	}
	return nil, fs.ErrNotExist
}

// confined refuses rel when the directory holding it is reached through a
// link that leads out of its top-level folder.
func (m *Manager) confined(rel string) error {
	d, err := m.parent(rel)
	if err == nil {
		d.Close()
		return nil
	}
	// Missing, or not a directory: the operation itself says so. What is
	// left is a path that exists when links are followed freely and does not
	// when they are held inside the top-level folder.
	if _, serr := m.root.Stat(osPath(path.Dir(rel))); serr != nil {
		return nil
	}
	return errLink
}

// rel is Rel for a path named by a request, with the check above.
func (m *Manager) rel(abs string) (string, error) {
	rel, err := Rel(abs)
	if err != nil {
		return "", err
	}
	if err := m.confined(rel); err != nil {
		return "", err
	}
	return rel, nil
}

// relChild is rel for anything that is not the area itself.
func (m *Manager) relChild(abs string) (string, error) {
	rel, err := m.rel(abs)
	if err != nil {
		return "", err
	}
	if rel == area {
		return "", errRootOp
	}
	return rel, nil
}

// openDir opens the directory at rel: a real directory, not a link to one.
// The caller closes it.
func (m *Manager) openDir(rel string) (*os.Root, error) {
	if rel == area {
		return m.root.OpenRoot(area)
	}
	p, err := m.parent(rel)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	fi, err := p.Lstat(path.Base(rel))
	if err != nil {
		return nil, err
	}
	d, ok, err := enter(p, path.Base(rel), fi)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotDir
	}
	return d, nil
}

// openRegular opens the regular file at rel for reading: the file Lstat sees
// there, never one that a link put in its place leads to.
func (m *Manager) openRegular(rel string) (*os.File, fs.FileInfo, error) {
	dir, err := m.parent(rel)
	if err != nil {
		return nil, nil, err
	}
	defer dir.Close()
	name := path.Base(rel)
	fi, err := dir.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, errNotRegular
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil || !os.SameFile(fi, st) {
		f.Close()
		return nil, nil, errNotRegular
	}
	return f, st, nil
}

// openSeen opens the regular file met on a walk for reading, provided it is
// still that file. A pipe put in its place does not make the open wait.
func openSeen(n node) (*os.File, error) {
	f, err := n.dir.OpenFile(n.name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if st, err := f.Stat(); err != nil || !os.SameFile(n.info, st) {
		f.Close()
		return nil, errNotRegular
	}
	return f, nil
}

// node is one entry met on a walk.
type node struct {
	dir  *os.Root    // the open directory holding it
	name string      // its name there
	rel  string      // its path below the base, in slash form
	info fs.FileInfo // from Lstat: a link is reported as a link
}

func readNames(dir *os.Root) ([]string, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	sort.Strings(names)
	return names, err
}

// walk calls fn for rel and then, in name order, for everything below it,
// the way fs.WalkDir does, but by the rules at the top of this file: no link
// is entered and no directory that changed since it was seen.
//
// When rel cannot be looked at, or a directory cannot be read, fn is called
// for it with the error (for a directory: a second time); returning nil
// carries on without it. Any error fn returns ends the walk and is returned.
func (m *Manager) walk(rel string, fn func(n node, err error) error) error {
	name := path.Base(rel)
	dir, err := m.parent(rel)
	if err != nil {
		return fn(node{name: name, rel: rel}, err)
	}
	defer dir.Close()
	fi, err := dir.Lstat(name)
	if err != nil {
		return fn(node{dir: dir, name: name, rel: rel}, err)
	}
	return walkNode(node{dir, name, rel, fi}, fn)
}

// errSkip, returned by a walk function for a directory, leaves out what is
// below it.
var errSkip = errors.New("skip")

func walkNode(n node, fn func(node, error) error) error {
	if err := fn(n, nil); err != nil || !n.info.IsDir() {
		if err == errSkip {
			return nil
		}
		return err
	}
	sub, ok, err := enter(n.dir, n.name, n.info)
	var names []string
	if err == nil && ok {
		defer sub.Close()
		names, err = readNames(sub)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil // removed while the walk was elsewhere
	case err != nil:
		return fn(n, err)
	case !ok:
		return nil
	}
	for _, c := range names {
		fi, err := sub.Lstat(c)
		if err != nil {
			continue // gone since the directory was read
		}
		if err := walkNode(node{sub, c, n.rel + "/" + c, fi}, fn); err != nil {
			return err
		}
	}
	return nil
}

// each calls fn for rel and, with recursive, for everything below it.
func (m *Manager) each(rel string, recursive bool, fn func(n node) error) error {
	if recursive {
		return m.walk(rel, func(n node, err error) error {
			if err != nil {
				return err
			}
			return fn(n)
		})
	}
	dir, err := m.parent(rel)
	if err != nil {
		return err
	}
	defer dir.Close()
	fi, err := dir.Lstat(path.Base(rel))
	if err != nil {
		return err
	}
	return fn(node{dir, path.Base(rel), rel, fi})
}

// seal gives a file that was just written its mode and owner, through the
// open handle, and closes it. Done by name these could land elsewhere: while
// the file was being written, a project's program can move it aside and put
// a link to someone else's file in its place. Without an owner to keep
// (have), the file takes the owner of the directory dir.
// name is what the file will be called: a new .env in a project's folder is
// not readable by other accounts.
func (m *Manager) seal(f *os.File, dir, name string, mode fs.FileMode, uid, gid int, have bool) error {
	if m.Own {
		if !have {
			uid, gid, have = m.ownerOf(dir)
			if have {
				mode = secretMode(name, mode, uid)
			}
		}
	}
	_ = f.Chmod(mode)
	if m.Own {
		if have {
			_ = f.Chown(uid, gid)
		}
	}
	return f.Close()
}
