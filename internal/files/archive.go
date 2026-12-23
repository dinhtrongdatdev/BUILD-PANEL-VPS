package files

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	"vpanel/internal/rpc"
)

// Limits on what one extraction may produce. An archive is small on the
// wire and can be enormous on disk; these keep one click from filling the
// VPS.
const (
	maxExtractBytes = 8 << 30
	maxExtractFiles = 200000
	maxEntryPath    = 1024
	maxEntryDepth   = 48
	maxSkipped      = 200
	// A restored backup is the administrator's own data: far higher limits.
	maxRestoreBytes = 1 << 40
	maxRestoreFiles = 20_000_000
)

// cleanEntry validates the name of an archive member and returns it as a
// clean, relative, slash-separated path; "" means skip (the archive's own
// root entry). Anything that could land outside the destination is an
// error rather than something to fix up silently.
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
	if len(name) > maxEntryPath {
		return "", fmt.Errorf("tên tệp trong gói quá dài: %q", clip(name))
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("tên tệp trong gói chứa ký tự điều khiển: %q", clip(name))
		}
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
	return path.Clean(name), nil
}

func clip(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

type archiveKind int

const (
	notArchive archiveKind = iota
	kindZip
	kindTarGz
)

func sniffArchive(f io.ReaderAt) archiveKind {
	var magic [4]byte
	n, _ := f.ReadAt(magic[:], 0)
	switch {
	case n >= 4 && string(magic[:]) == "PK\x03\x04":
		return kindZip
	case n >= 2 && magic[0] == 0x1f && magic[1] == 0x8b:
		return kindTarGz
	}
	return notArchive
}

// extractor writes archive members below dest (relative to the manager's
// root). Every write goes through a root opened at dest, so nothing can
// land outside it.
type extractor struct {
	dest      *os.Root
	overwrite bool
	// maxBytes and maxFiles bound what one extraction may produce.
	maxBytes int64
	maxFiles int
	uid, gid int
	own      bool
	files    int
	bytes    int64
	written  int
	skipped  []string
	// tops: what happened to each entry right in dest, in archive order.
	tops map[string]string
	made []string
}

// Kinds of rpc.FileMade.
const (
	madeNew      = "new"
	madeReplaced = "replaced"
	madeChanged  = "changed"
)

// top notes that the archive wrote name as kind. Something written deeper
// only makes a directory that was there already a changed one; the first
// thing noted about an entry stays.
func (x *extractor) top(name, kind string) {
	first, _, deep := strings.Cut(name, "/")
	if _, seen := x.tops[first]; seen || len(x.made) >= maxList {
		return
	}
	if deep {
		kind = madeChanged
	}
	if x.tops == nil {
		x.tops = map[string]string{}
	}
	x.tops[first] = kind
	x.made = append(x.made, first)
}

func (x *extractor) skip(name, why string) {
	if len(x.skipped) < maxSkipped {
		x.skipped = append(x.skipped, name+why)
	}
}

func (x *extractor) chown(name string) {
	if x.own {
		_ = x.dest.Lchown(osPath(name), x.uid, x.gid)
	}
}

// mkdirs creates name and its parents, as the destination's owner.
func (x *extractor) mkdirs(name string) error {
	segs := strings.Split(name, "/")
	for i := 1; i <= len(segs); i++ {
		p := strings.Join(segs[:i], "/")
		err := x.dest.Mkdir(osPath(p), 0o755)
		switch {
		case err == nil:
			_ = x.dest.Chmod(osPath(p), 0o755)
			x.chown(p)
			x.top(p, madeNew)
		case errors.Is(err, fs.ErrExist):
			if fi, serr := x.dest.Lstat(osPath(p)); serr != nil || !fi.IsDir() {
				return fmt.Errorf("%q đã tồn tại và không phải thư mục", clip(p))
			}
		default:
			return err
		}
	}
	return nil
}

func (x *extractor) file(name string, r io.Reader, executable bool) error {
	x.files++
	if x.files > x.maxFiles {
		return fmt.Errorf("gói chứa quá nhiều tệp (giới hạn %d)", x.maxFiles)
	}
	if dir := path.Dir(name); dir != "." {
		if err := x.mkdirs(dir); err != nil {
			return err
		}
	}
	flags, kind := os.O_WRONLY|os.O_CREATE|os.O_EXCL, madeNew
	if fi, err := x.dest.Lstat(osPath(name)); err == nil {
		if !x.overwrite {
			x.skip(name, "")
			return nil
		}
		if !fi.Mode().IsRegular() {
			x.skip(name, " (đã có thư mục hoặc liên kết cùng tên)")
			return nil
		}
		flags, kind = os.O_WRONLY|os.O_TRUNC, madeReplaced
	}
	mode := fs.FileMode(0o644)
	if executable {
		mode = 0o755
	}
	if x.own && flags&os.O_EXCL != 0 {
		mode = secretMode(path.Base(name), mode, x.uid)
	}
	f, err := x.dest.OpenFile(osPath(name), flags, mode)
	if err != nil {
		return err
	}
	// One byte past the remaining budget, so going over is noticed.
	n, err := io.Copy(f, io.LimitReader(r, x.maxBytes-x.bytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("giải nén %q: %w", clip(name), err)
	}
	x.bytes += n
	if x.bytes > x.maxBytes {
		return fmt.Errorf("gói giải nén ra lớn hơn giới hạn %d GB", x.maxBytes>>30)
	}
	_ = x.dest.Chmod(osPath(name), mode)
	x.chown(name)
	x.written++
	x.top(name, kind)
	return nil
}

func (x *extractor) zip(f *os.File, size int64) error {
	zr, err := zip.NewReader(f, size)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return errors.New("không đọc được file .zip (file hỏng?)")
	}
	if zr == nil {
		return errors.New("không đọc được file .zip (file hỏng?)")
	}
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
			if err := x.mkdirs(name); err != nil {
				return err
			}
		case mode.IsRegular():
			rc, err := zf.Open()
			if err != nil {
				return fmt.Errorf("giải nén %q: %w", clip(name), err)
			}
			err = x.file(name, rc, mode&0o111 != 0)
			rc.Close()
			if err != nil {
				return err
			}
		default:
			x.skip(name, " (liên kết hoặc tệp đặc biệt, bỏ qua)")
		}
	}
	return nil
}

func (x *extractor) tarGz(f *os.File) error {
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
			if err := x.mkdirs(name); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := x.file(name, tr, hdr.Mode&0o111 != 0); err != nil {
				return err
			}
		default:
			x.skip(name, " (liên kết hoặc tệp đặc biệt, bỏ qua)")
		}
	}
}

// Extract unpacks a .zip or .tar.gz into a directory (created if missing).
// New entries take the owner of the destination directory. Without
// overwrite, existing files are left alone and reported as skipped.
func (m *Manager) Extract(req *rpc.FileExtractReq) (*rpc.FileExtractResp, error) {
	f, fi, err := m.Open(req.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	destAbs := req.Dest
	if destAbs == "" {
		destAbs = path.Dir(req.Path)
	}
	return m.extractFile(f, fi.Size(), destAbs, req.Overwrite, maxExtractBytes, maxExtractFiles)
}

// RestoreArchive unpacks a backup (a .tar.gz outside the area) into
// destAbs the way Extract does, with limits fit for a whole website.
func (m *Manager) RestoreArchive(f *os.File, size int64, destAbs string, overwrite bool) (*rpc.FileExtractResp, error) {
	return m.extractFile(f, size, destAbs, overwrite, maxRestoreBytes, maxRestoreFiles)
}

func (m *Manager) extractFile(f *os.File, size int64, destAbs string, overwrite bool, maxBytes int64, maxFiles int) (*rpc.FileExtractResp, error) {
	kind := sniffArchive(f)
	if kind == notArchive {
		return nil, rpc.Invalid("Chỉ giải nén được file .zip hoặc .tar.gz")
	}
	dest, err := m.rel(destAbs)
	if err != nil {
		return nil, err
	}
	if dest != area {
		if err := m.MkdirAll(Abs(dest)); err != nil {
			return nil, err
		}
	}
	// The destination itself, never a link to somewhere else: everything is
	// then written through this handle and stays below it.
	sub, err := m.openDir(dest)
	if err != nil {
		return nil, wrap(err)
	}
	defer sub.Close()
	x := &extractor{dest: sub, overwrite: overwrite, maxBytes: maxBytes, maxFiles: maxFiles}
	if uid, gid, ok := m.ownerOf(dest); ok && m.Own {
		x.uid, x.gid, x.own = uid, gid, true
	}
	if kind == kindZip {
		err = x.zip(f, size)
	} else if _, err = f.Seek(0, io.SeekStart); err == nil {
		err = x.tarGz(f)
	}
	if err != nil {
		var e *rpc.Error
		if errors.As(err, &e) {
			return nil, e
		}
		return nil, rpc.NewError(http.StatusBadRequest, "archive", err.Error())
	}
	skipped := x.skipped
	if skipped == nil {
		skipped = []string{}
	}
	made := make([]rpc.FileMade, 0, len(x.made))
	for _, name := range x.made {
		made = append(made, rpc.FileMade{Path: Abs(dest) + "/" + name, Kind: x.tops[name]})
	}
	return &rpc.FileExtractResp{Files: x.files, Written: x.written, Skipped: skipped, Made: made}, nil
}

// writeZip writes the given entries (relative paths) to w as a zip. Names
// inside start at each entry's own name. Symlinks are not included, and
// nothing a link leads to (see walk.go).
func (m *Manager) writeZip(w io.Writer, rels []string) error {
	zw := zip.NewWriter(w)
	for _, rel := range rels {
		base := path.Dir(rel)
		err := m.walk(rel, func(n node, err error) error {
			if err != nil {
				return err
			}
			name := strings.TrimPrefix(n.rel, base+"/")
			if strings.HasPrefix(n.name, ".vpanel-tmp-") {
				return nil
			}
			switch {
			case n.info.IsDir():
				h, _ := zip.FileInfoHeader(n.info)
				h.Name = name + "/"
				_, err = zw.CreateHeader(h)
				return err
			case n.info.Mode().IsRegular():
				h, err := zip.FileInfoHeader(n.info)
				if err != nil {
					return err
				}
				h.Name, h.Method = name, zip.Deflate
				out, err := zw.CreateHeader(h)
				if err != nil {
					return err
				}
				in, err := n.dir.Open(n.name)
				if err != nil {
					return err
				}
				_, err = io.Copy(out, in)
				in.Close()
				return err
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

func (m *Manager) writeTarGz(w io.Writer, rels []string) error {
	return m.writeTarGzFiltered(w, rels, nil, nil)
}

// tarStats counts what went into an archive.
type tarStats struct {
	files, bytes int64
}

// writeTarGzFiltered is writeTarGz leaving out what skip says (a folder
// with all below it); st, if not nil, counts what was written.
func (m *Manager) writeTarGzFiltered(w io.Writer, rels []string, skip func(n node, root string) bool, st *tarStats) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	for _, rel := range rels {
		base := path.Dir(rel)
		err := m.walk(rel, func(n node, err error) error {
			if err != nil {
				return err
			}
			if strings.HasPrefix(n.name, ".vpanel-tmp-") {
				return nil
			}
			if skip != nil && n.rel != rel && skip(n, rel) {
				return errSkip
			}
			dir, regular := n.info.IsDir(), n.info.Mode().IsRegular()
			if !dir && !regular {
				return nil
			}
			h, err := tar.FileInfoHeader(n.info, "")
			if err != nil {
				return err
			}
			h.Name = strings.TrimPrefix(n.rel, base+"/")
			h.Uid, h.Gid, h.Uname, h.Gname = 0, 0, "", ""
			if dir {
				h.Name += "/"
			}
			if !regular {
				return tw.WriteHeader(h)
			}
			// The header promises a size, and the file may be written to
			// while it is read: take it from the open file and copy exactly
			// that much.
			in, err := n.dir.Open(n.name)
			if err != nil {
				return err
			}
			defer in.Close()
			fst, err := in.Stat()
			if err != nil {
				return err
			}
			if !fst.Mode().IsRegular() {
				return nil
			}
			h.Size = fst.Size()
			if err := tw.WriteHeader(h); err != nil {
				return err
			}
			if st != nil {
				st.files++
				st.bytes += h.Size
			}
			_, err = io.CopyN(tw, in, h.Size)
			return err
		})
		if err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// Compress packs entries into a new .zip or .tar.gz.
func (m *Manager) Compress(req *rpc.FileCompressReq) (rpc.FileEntry, error) {
	if len(req.Paths) == 0 || len(req.Paths) > maxList {
		return rpc.FileEntry{}, errCount
	}
	dest, err := m.relChild(req.Dest)
	if err != nil {
		return rpc.FileEntry{}, err
	}
	name := path.Base(dest)
	if err := ValidName(name); err != nil {
		return rpc.FileEntry{}, err
	}
	lower := strings.ToLower(name)
	zipped := strings.HasSuffix(lower, ".zip")
	if !zipped && !strings.HasSuffix(lower, ".tar.gz") && !strings.HasSuffix(lower, ".tgz") {
		return rpc.FileEntry{}, rpc.Invalid("Tên file nén phải kết thúc bằng .zip hoặc .tar.gz")
	}
	if _, err := m.root.Lstat(osPath(dest)); err == nil {
		return rpc.FileEntry{}, existsErr(name)
	}
	if fi, err := m.root.Stat(osPath(path.Dir(dest))); err != nil || !fi.IsDir() {
		return rpc.FileEntry{}, rpc.Invalid("Thư mục chứa không tồn tại")
	}
	var rels []string
	for _, p := range req.Paths {
		rel, err := m.relChild(p)
		if err != nil {
			return rpc.FileEntry{}, err
		}
		if _, err := m.root.Lstat(osPath(rel)); err != nil {
			return rpc.FileEntry{}, wrap(err)
		}
		rels = append(rels, rel)
	}
	tmp := m.tempName(path.Dir(dest))
	f, err := m.root.OpenFile(osPath(tmp), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return rpc.FileEntry{}, wrap(err)
	}
	if zipped {
		err = m.writeZip(f, rels)
	} else {
		err = m.writeTarGz(f, rels)
	}
	if cerr := m.seal(f, path.Dir(dest), path.Base(dest), 0o644, 0, 0, false); err == nil {
		err = cerr
	}
	if err != nil {
		_ = m.root.Remove(osPath(tmp))
		return rpc.FileEntry{}, wrap(err)
	}
	if err := m.root.Rename(osPath(tmp), osPath(dest)); err != nil {
		_ = m.root.Remove(osPath(tmp))
		return rpc.FileEntry{}, wrap(err)
	}
	return m.Entry(Abs(dest))
}
