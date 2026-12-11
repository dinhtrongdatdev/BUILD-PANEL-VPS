package files

import (
	"errors"
	"io/fs"
	"path"
	"time"
)

// PruneOld deletes for good the regular files below the folder abs (at any
// depth) last modified before cut, whose name matches pattern (path.Match;
// "" matches all). Folders and links are left alone, and the walk follows
// the rules in walk.go, so nothing outside the folder is reached. It returns
// how many files went and their total size.
func (m *Manager) PruneOld(abs string, cut time.Time, pattern string) (n int, size int64, err error) {
	if pattern != "" {
		if _, err := path.Match(pattern, ""); err != nil {
			return 0, 0, errors.New("mẫu tên file không hợp lệ")
		}
	}
	rel, err := m.relChild(abs)
	if err != nil {
		return 0, 0, err
	}
	first := true
	err = m.walk(rel, func(nd node, err error) error {
		if err != nil {
			return err
		}
		if first {
			first = false
			if !nd.info.IsDir() {
				return errNotDir
			}
			return nil
		}
		if !nd.info.Mode().IsRegular() || !nd.info.ModTime().Before(cut) {
			return nil
		}
		if pattern != "" {
			if ok, _ := path.Match(pattern, nd.name); !ok {
				return nil
			}
		}
		if err := nd.dir.Remove(nd.name); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		n++
		size += nd.info.Size()
		return nil
	})
	return n, size, err
}
