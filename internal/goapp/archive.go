package goapp

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// An upload is one of three things, told apart by content, not by name.
type uploadKind int

const (
	kindUnknown uploadKind = iota
	kindELF                // a bare Linux binary
	kindZip
	kindGzip // .tar.gz
)

func sniff(file string) (uploadKind, error) {
	f, err := os.Open(file)
	if err != nil {
		return kindUnknown, err
	}
	defer f.Close()
	var magic [4]byte
	n, _ := io.ReadFull(f, magic[:])
	switch {
	case n >= 4 && string(magic[:]) == "\x7fELF":
		return kindELF, nil
	case n >= 4 && string(magic[:]) == "PK\x03\x04":
		return kindZip, nil
	case n >= 2 && magic[0] == 0x1f && magic[1] == 0x8b:
		return kindGzip, nil
	}
	return kindUnknown, nil
}

// Limits on what an archive may unpack to. An archive is small on the wire
// and can be enormous on disk; these keep one upload from filling the VPS.
const (
	maxExtractBytes = 2 << 30
	maxExtractFiles = 20000
	maxEntryPath    = 512
	maxEntryDepth   = 24
)

// reservedPrefix marks names the panel uses inside a release.
const reservedPrefix = ".vpanel"

// cleanEntry validates the name of an archive member and returns it as a
// clean, relative, slash-separated path. An empty result means "skip" (the
// archive's own root entry). Anything that could land outside the release
// directory is an error, not something to be silently fixed.
func cleanEntry(name string) (string, error) {
	// Some Windows tools write backslashes as separators.
	name = strings.ReplaceAll(name, `\`, "/")
	for strings.HasPrefix(name, "./") {
		name = name[2:]
	}
	name = strings.TrimSuffix(name, "/")
	if name == "" || name == "." {
		return "", nil
	}
	if len(name) > maxEntryPath || hasControl(name) {
		return "", fmt.Errorf("tên tệp trong gói không hợp lệ: %q", clip(name))
	}
	if strings.HasPrefix(name, "/") || (len(name) >= 2 && name[1] == ':') {
		return "", fmt.Errorf("gói chứa đường dẫn tuyệt đối: %q", clip(name))
	}
	segs := strings.Split(name, "/")
	if len(segs) > maxEntryDepth {
		return "", fmt.Errorf("thư mục trong gói lồng quá sâu: %q", clip(name))
	}
	for _, s := range segs {
		if s == "" || s == "." || s == ".." {
			return "", fmt.Errorf("gói chứa đường dẫn không an toàn: %q", clip(name))
		}
	}
	if strings.HasPrefix(segs[0], reservedPrefix) {
		return "", fmt.Errorf("tên %q dành riêng cho panel", clip(segs[0]))
	}
	return path.Clean(name), nil
}

func clip(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

// extractor writes archive members into a release directory through an
// os.Root, which refuses any path that would leave that directory.
type extractor struct {
	root  *os.Root
	files int
	bytes int64
	// execs records members that carried an executable bit.
	execs map[string]bool
}

func (x *extractor) mkdir(name string) error {
	return x.root.MkdirAll(filepath.FromSlash(name), 0o755)
}

func (x *extractor) write(name string, r io.Reader, executable bool) error {
	x.files++
	if x.files > maxExtractFiles {
		return fmt.Errorf("gói chứa quá nhiều tệp (giới hạn %d)", maxExtractFiles)
	}
	if dir := path.Dir(name); dir != "." {
		if err := x.mkdir(dir); err != nil {
			return err
		}
	}
	f, err := x.root.OpenFile(filepath.FromSlash(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("gói chứa hai mục trùng tên: %q", clip(name))
		}
		return err
	}
	// Read one byte past the remaining budget so that going over is noticed.
	n, err := io.Copy(f, io.LimitReader(r, maxExtractBytes-x.bytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("giải nén %q: %w", clip(name), err)
	}
	x.bytes += n
	if x.bytes > maxExtractBytes {
		return fmt.Errorf("gói giải nén ra lớn hơn giới hạn %d MB", maxExtractBytes>>20)
	}
	if executable {
		x.execs[name] = true
	}
	return nil
}

func extractZip(file string, x *extractor) error {
	zr, err := zip.OpenReader(file)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return errors.New("không đọc được file .zip (file hỏng?)")
	}
	if zr == nil {
		return errors.New("không đọc được file .zip (file hỏng?)")
	}
	defer zr.Close()
	for _, zf := range zr.File {
		name, err := cleanEntry(zf.Name)
		if err != nil {
			return err
		}
		if name == "" {
			continue
		}
		mode := zf.Mode()
		switch {
		case mode.IsDir():
			if err := x.mkdir(name); err != nil {
				return err
			}
		case mode.IsRegular():
			rc, err := zf.Open()
			if err != nil {
				return fmt.Errorf("giải nén %q: %w", clip(name), err)
			}
			err = x.write(name, rc, mode&0o111 != 0)
			rc.Close()
			if err != nil {
				return err
			}
		default:
			// Symlinks, devices and the like have no business in a deployment
			// and are how archives reach outside their directory.
			return fmt.Errorf("gói chứa mục không phải tệp hay thư mục thường (liên kết, thiết bị…): %q", clip(name))
		}
	}
	return nil
}

func extractTarGz(file string, x *extractor) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return errors.New("không đọc được file .tar.gz (file hỏng?)")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("không đọc được file .tar.gz (file hỏng, hoặc không phải tar nén gzip)")
		}
		switch hdr.Typeflag {
		case tar.TypeXGlobalHeader, tar.TypeXHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			continue
		}
		name, err := cleanEntry(hdr.Name)
		if err != nil {
			return err
		}
		if name == "" {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := x.mkdir(name); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := x.write(name, tr, hdr.Mode&0o111 != 0); err != nil {
				return err
			}
		default:
			return fmt.Errorf("gói chứa mục không phải tệp hay thư mục thường (liên kết, thiết bị…): %q", clip(name))
		}
	}
}

// unpack extracts an archive into dir (which must exist and be empty) and
// returns how many files it holds. Afterwards every directory is 0755 and
// every file 0644, or 0755 if it was executable in the archive: modes are
// set explicitly because the process runs with a restrictive umask.
func unpack(kind uploadKind, file, dir string) (files int, err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	x := &extractor{root: root, execs: map[string]bool{}}
	switch kind {
	case kindZip:
		err = extractZip(file, x)
	case kindGzip:
		err = extractTarGz(file, x)
	default:
		err = errors.New("goapp: not an archive")
	}
	if err != nil {
		return 0, err
	}
	if x.files == 0 {
		return 0, errors.New("gói không chứa tệp nào")
	}
	prefix, err := flatten(dir)
	if err != nil {
		return 0, err
	}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.IsDir() {
			return os.Chmod(p, 0o755)
		}
		rel, _ := filepath.Rel(dir, p)
		mode := os.FileMode(0o644)
		if x.execs[prefix+filepath.ToSlash(rel)] {
			mode = 0o755
		}
		return os.Chmod(p, mode)
	})
	return x.files, err
}

// flatten handles the usual case of zipping a folder: if the archive holds
// exactly one directory at the top, its contents become the release root.
// It returns that directory's name with a trailing slash, or "".
func flatten(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	if len(entries) != 1 || !entries[0].IsDir() {
		return "", nil
	}
	top := entries[0].Name()
	// Move the directory aside first: one of its children may share its name.
	aside := filepath.Join(dir, reservedPrefix+"-flatten")
	if err := os.Rename(filepath.Join(dir, top), aside); err != nil {
		return "", err
	}
	children, err := os.ReadDir(aside)
	if err != nil {
		return "", err
	}
	for _, c := range children {
		if err := os.Rename(filepath.Join(aside, c.Name()), filepath.Join(dir, c.Name())); err != nil {
			return "", err
		}
	}
	return top + "/", os.Remove(aside)
}

// findExec decides which file in an unpacked release is the program to run.
// want is the administrator's choice (may be empty); name is the project
// name, used as a hint.
func findExec(dir, want, name, arch string) (string, error) {
	if want != "" {
		p := filepath.Join(dir, filepath.FromSlash(want))
		st, err := os.Lstat(p)
		if err != nil || !st.Mode().IsRegular() {
			return "", fmt.Errorf("không thấy file thực thi %q trong gói", want)
		}
		if err := checkELF(p, arch); err != nil {
			return "", fmt.Errorf("%s: %w", want, err)
		}
		return want, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var found []string
	sawExe := false
	for _, e := range entries {
		if e.IsDir() || !e.Type().IsRegular() {
			continue
		}
		if strings.HasSuffix(strings.ToLower(e.Name()), ".exe") {
			sawExe = true
		}
		if checkELF(filepath.Join(dir, e.Name()), arch) == nil {
			found = append(found, e.Name())
		}
	}
	sort.Strings(found)
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		if sawExe {
			return "", errors.New("gói chỉ có file .exe (bản Windows). Hãy build cho Linux: GOOS=linux go build")
		}
		return "", errors.New("không tìm thấy file thực thi Linux ở thư mục gốc của gói. Hãy build bằng GOOS=linux go build, hoặc điền \"File thực thi trong gói\" trong cấu hình")
	}
	for _, hint := range []string{"app", name, "main", "server"} {
		for _, f := range found {
			if f == hint {
				return f, nil
			}
		}
	}
	return "", fmt.Errorf("gói có nhiều file thực thi (%s): hãy điền \"File thực thi trong gói\" trong cấu hình", strings.Join(found, ", "))
}
