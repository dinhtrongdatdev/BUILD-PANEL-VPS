package files

import (
	"errors"
	"io/fs"
	"path"
	"strings"
	"time"
)

// SplitPatterns reads a comma-separated list of name patterns
// ("*.log, *.tmp"); empty items are dropped.
func SplitPatterns(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// PruneOld deletes for good the regular files below the folder abs (at any
// depth) last modified before cut, whose name matches one of patterns
// (path.Match; none matches all). Folders and links are left alone, and the walk follows
// the rules in walk.go, so nothing outside the folder is reached. It returns
// how many files went and their total size.
func (m *Manager) PruneOld(abs string, cut time.Time, patterns []string) (n int, size int64, err error) {
	for _, p := range patterns {
		if _, err := path.Match(p, ""); err != nil {
			return 0, 0, errors.New("mẫu tên file không hợp lệ: " + p)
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
		if len(patterns) > 0 && !matchAny(patterns, nd.name) {
			return nil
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

func matchAny(patterns []string, name string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}
