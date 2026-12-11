package files

import (
	"errors"
	"io"
	"path"
	"strings"
)

// BackupStats is what went into a backup.
type BackupStats struct {
	Files int64
	Bytes int64
}

// CheckExclude validates exclusion patterns (path.Match syntax).
func CheckExclude(patterns []string) error {
	for _, p := range patterns {
		if p == "" || len(p) > 200 {
			return errors.New("mẫu loại trừ rỗng hoặc quá dài")
		}
		if _, err := path.Match(p, ""); err != nil {
			return errors.New("mẫu loại trừ không hợp lệ: " + p)
		}
	}
	return nil
}

// excluded reports whether an entry is left out of a backup. A pattern
// without "/" is matched against the entry's name at any depth
// ("node_modules", "*.log"); one with "/" against its path below the
// source ("storage/logs", "cache/*").
func excluded(patterns []string, n node, root string) bool {
	below := strings.TrimPrefix(n.rel, root+"/")
	for _, p := range patterns {
		target := n.name
		if strings.Contains(p, "/") {
			target = below
		}
		if ok, _ := path.Match(p, target); ok {
			return true
		}
	}
	return false
}

// WriteBackup packs sources (files or folders in the area, by their full
// path) into w as a .tar.gz. Each source appears in the archive under its
// own name. Links are neither stored nor followed (see walk.go), and
// anything matching exclude is left out with all below it.
func (m *Manager) WriteBackup(w io.Writer, sources, exclude []string) (BackupStats, error) {
	if err := CheckExclude(exclude); err != nil {
		return BackupStats{}, err
	}
	rels := make([]string, 0, len(sources))
	for _, s := range sources {
		rel, err := m.relChild(s)
		if err != nil {
			return BackupStats{}, err
		}
		rels = append(rels, rel)
	}
	var st tarStats
	var skip func(node, string) bool
	if len(exclude) > 0 {
		skip = func(n node, root string) bool { return excluded(exclude, n, root) }
	}
	err := m.writeTarGzFiltered(w, rels, skip, &st)
	return BackupStats{Files: st.files, Bytes: st.bytes}, wrap(err)
}
