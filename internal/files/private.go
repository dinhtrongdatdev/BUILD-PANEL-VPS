package files

import (
	"io/fs"
	"strings"
)

// Every account on the server can look into /www/wwwroot, so what keeps one
// project's program from reading another's passwords is the mode of the
// files and folders themselves.

// IsSecret reports whether a file of this name usually holds passwords:
// .env and its variants (.env.local, .env.production), not the examples
// that are meant to be shared.
func IsSecret(name string) bool {
	if name != ".env" && !strings.HasPrefix(name, ".env.") {
		return false
	}
	switch strings.TrimPrefix(name, ".env.") {
	case "example", "sample", "template", "dist":
		return false
	}
	return true
}

// secretMode takes other accounts' access away from a secret that belongs
// to an account of its own. One that belongs to root keeps it: the program
// that needs it may run as anyone.
func secretMode(name string, mode fs.FileMode, uid int) fs.FileMode {
	if uid != 0 && IsSecret(name) {
		return mode &^ 0o007
	}
	return mode
}

// HideSecrets takes other accounts' access away from the .env files
// directly in the directory abs that belong to uid.
func (m *Manager) HideSecrets(abs string, uid int) error {
	rel, err := m.relChild(abs)
	if err != nil {
		return err
	}
	dir, err := m.openDir(rel)
	if err != nil {
		return wrap(err)
	}
	defer dir.Close()
	names, err := readNames(dir)
	if err != nil {
		return wrap(err)
	}
	for _, n := range names {
		if !IsSecret(n) {
			continue
		}
		fi, err := dir.Lstat(n)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o007 == 0 {
			continue
		}
		if owner, _, ok := ids(fi); !ok || int(owner) != uid {
			continue
		}
		if err := dir.Chmod(n, fi.Mode().Perm()&^0o007); err != nil {
			return wrap(err)
		}
	}
	return nil
}

// SetShared lets other accounts into the directory abs (list and enter), or
// keeps them out. Nothing below it changes.
func (m *Manager) SetShared(abs string, shared bool) error {
	rel, err := m.relChild(abs)
	if err != nil {
		return err
	}
	return wrap(m.each(rel, false, func(n node) error {
		if !n.info.IsDir() {
			return errNotDir
		}
		mode := n.info.Mode().Perm() &^ 0o007
		if shared {
			mode |= 0o005
		}
		return n.dir.Chmod(n.name, mode)
	}))
}
