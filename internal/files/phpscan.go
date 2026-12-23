package files

import (
	"bytes"
	"context"
	"io"
	"path"
	"regexp"
	"strings"
)

// PHPScan is what ScanPHP found.
type PHPScan struct {
	Files   []string // logical paths, the first ones
	Total   int      // how many there are
	Partial bool     // stopped at the limit: the rest was not looked at
}

const (
	phpScanNodes = 300_000 // entries looked at in one scan
	phpScanKeep  = 200
	phpScanHead  = 64 << 10
)

var (
	rePHPFile = regexp.MustCompile(`(?i)\.(?:php[0-9]?|phtml|phar|pht)$`)
	// What an index.php that only hides a folder's listing never has.
	rePHPActive = regexp.MustCompile("(?i)\\$_|\\$\\{|eval|assert|base64|include|require|exec|system|passthru|popen|file_|fopen|curl|php://|`")
)

// ScanPHP looks for PHP code in folders below root that should hold uploads
// only: what a visitor managed to put there through a form. Left out are
// files without PHP in them, the short index.php plugins leave to hide a
// folder's listing, and skip (folders below root where an application
// writes PHP of its own).
func (m *Manager) ScanPHP(ctx context.Context, root string, dirs, skip []string) (PHPScan, error) {
	var out PHPScan
	base, err := m.relChild(root)
	if err != nil {
		return out, err
	}
	skipped := map[string]bool{}
	for _, s := range skip {
		skipped[base+"/"+s] = true
	}
	seen := map[string]bool{}
	left := phpScanNodes
	visit := func(n node, err error) error {
		if err != nil {
			return nil // unreadable: go on with the rest
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if left--; left < 0 {
			out.Partial = true
			return errScanFull
		}
		if n.info.IsDir() {
			if skipped[n.rel] {
				return errSkip
			}
			return nil
		}
		if !n.info.Mode().IsRegular() || !rePHPFile.MatchString(n.name) || seen[n.rel] || !activePHP(n) {
			return nil
		}
		seen[n.rel] = true
		if out.Total++; len(out.Files) < phpScanKeep {
			out.Files = append(out.Files, Abs(n.rel))
		}
		return nil
	}
	for _, d := range dirs {
		if err := m.scanDir(base+"/"+d, visit); err == errScanFull {
			break
		} else if err != nil {
			return out, err
		}
	}
	return out, nil
}

var errScanFull = errCode(500, "full", "scan limit")

// scanDir walks what is in the directory rel. Unlike walk it starts inside
// rel, so rel itself may be a link within its top-level folder: Laravel's
// public/storage is one.
func (m *Manager) scanDir(rel string, visit func(node, error) error) error {
	dir, err := m.parent(rel + "/x")
	if err != nil {
		return nil // no such folder
	}
	defer dir.Close()
	names, err := readNames(dir)
	if err != nil {
		return nil
	}
	for _, name := range names {
		fi, err := dir.Lstat(name)
		if err != nil {
			continue
		}
		if err := walkNode(node{dir, name, rel + "/" + name, fi}, visit); err != nil {
			return err
		}
	}
	return nil
}

// activePHP reads the start of a file and tells whether it is PHP that does
// something.
func activePHP(n node) bool {
	f, err := openSeen(n)
	if err != nil {
		return false
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, phpScanHead))
	if err != nil || !bytes.Contains(head, []byte("<?")) {
		return false
	}
	if strings.EqualFold(n.name, "index.php") && len(head) <= 512 && !rePHPActive.Match(head) {
		return false
	}
	return true
}

// StillThere keeps the paths that still are files.
func (m *Manager) StillThere(paths []string) []string {
	var out []string
	for _, p := range paths {
		rel, err := Rel(p)
		if err != nil {
			continue
		}
		dir, err := m.parent(rel)
		if err != nil {
			continue
		}
		if fi, err := dir.Lstat(path.Base(rel)); err == nil && fi.Mode().IsRegular() {
			out = append(out, p)
		}
		dir.Close()
	}
	return out
}
