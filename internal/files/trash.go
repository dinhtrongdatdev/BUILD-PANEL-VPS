package files

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"sort"
	"time"

	"vpanel/internal/rpc"
)

// The recycle bin is base/.recycle: beside the area, so no request path can
// reach it, and root-only. Each deleted entry gets its own folder holding
// the entry itself ("item") and what is needed to put it back ("meta").

// TrashKeep is how long deleted entries stay in the bin.
const TrashKeep = 30 * 24 * time.Hour

var reTrashID = regexp.MustCompile(`^[0-9]{14}-[0-9a-f]{8}$`)

type trashMeta struct {
	Name    string `json:"name"`
	OrigRel string `json:"orig"`
	Type    string `json:"type"`
	Size    int64  `json:"size"`
	Deleted int64  `json:"deleted"`
}

func (m *Manager) toTrash(rel string) error {
	fi, err := m.root.Lstat(osPath(rel))
	if err != nil {
		return err
	}
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	id := m.now().UTC().Format("20060102150405") + "-" + hex.EncodeToString(rnd[:])
	dir := trashDir + "/" + id
	if err := m.root.Mkdir(osPath(dir), 0o700); err != nil {
		return err
	}
	meta := trashMeta{Name: fi.Name(), OrigRel: rel, Type: "file", Size: fi.Size(), Deleted: m.now().Unix()}
	switch {
	case fi.IsDir():
		meta.Type, meta.Size = "dir", 0
	case fi.Mode()&fs.ModeSymlink != 0:
		meta.Type = "link"
	}
	raw, _ := json.Marshal(meta)
	if err := m.root.WriteFile(osPath(dir+"/meta"), raw, 0o600); err != nil {
		_ = m.root.RemoveAll(osPath(dir))
		return err
	}
	if err := m.root.Rename(osPath(rel), osPath(dir+"/item")); err != nil {
		_ = m.root.RemoveAll(osPath(dir))
		return err
	}
	return nil
}

func (m *Manager) readMeta(id string) (trashMeta, error) {
	var meta trashMeta
	raw, err := m.root.ReadFile(osPath(trashDir + "/" + id + "/meta"))
	if err != nil {
		return meta, err
	}
	return meta, json.Unmarshal(raw, &meta)
}

// Trash lists the bin, newest first.
func (m *Manager) Trash() (*rpc.TrashResp, error) {
	out := &rpc.TrashResp{Items: []rpc.TrashItem{}}
	des, err := fs.ReadDir(m.root.FS(), trashDir)
	if err != nil {
		return nil, wrap(err)
	}
	for _, d := range des {
		if !d.IsDir() || !reTrashID.MatchString(d.Name()) {
			continue
		}
		meta, err := m.readMeta(d.Name())
		if err != nil {
			continue
		}
		out.Items = append(out.Items, rpc.TrashItem{
			ID: d.Name(), Name: meta.Name, OrigDir: Abs(path.Dir(meta.OrigRel)),
			Type: meta.Type, Size: meta.Size, Deleted: meta.Deleted,
		})
	}
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].ID > out.Items[j].ID })
	return out, nil
}

// Restore puts a bin entry back where it was.
func (m *Manager) Restore(id string) error {
	if !reTrashID.MatchString(id) {
		return rpc.Invalid("Mục không hợp lệ")
	}
	meta, err := m.readMeta(id)
	if err != nil {
		return wrap(err)
	}
	// The recorded path must still be a path inside the area.
	orig, err := m.relChild(Abs(meta.OrigRel))
	if err != nil {
		return err
	}
	if _, err := m.root.Lstat(osPath(orig)); err == nil {
		return existsErr(Abs(orig))
	}
	if err := m.MkdirAll(Abs(path.Dir(orig))); err != nil && path.Dir(orig) != area {
		return err
	}
	if err := m.root.Rename(osPath(trashDir+"/"+id+"/item"), osPath(orig)); err != nil {
		return wrap(err)
	}
	return wrap(m.root.RemoveAll(osPath(trashDir + "/" + id)))
}

// Purge removes one bin entry for good, or the whole bin when id is "".
func (m *Manager) Purge(id string) error {
	if id != "" {
		if !reTrashID.MatchString(id) {
			return rpc.Invalid("Mục không hợp lệ")
		}
		if _, err := m.root.Lstat(osPath(trashDir + "/" + id)); err != nil {
			return rpc.NewError(http.StatusNotFound, "not_found", "Không còn mục này trong thùng rác")
		}
		return wrap(m.root.RemoveAll(osPath(trashDir + "/" + id)))
	}
	des, err := fs.ReadDir(m.root.FS(), trashDir)
	if err != nil {
		return wrap(err)
	}
	for _, d := range des {
		if err := m.root.RemoveAll(osPath(trashDir + "/" + d.Name())); err != nil {
			return wrap(err)
		}
	}
	return nil
}

// PurgeOld removes bin entries older than TrashKeep.
func (m *Manager) PurgeOld() (int, error) {
	des, err := fs.ReadDir(m.root.FS(), trashDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	cut := m.now().Add(-TrashKeep).UTC().Format("20060102150405")
	n := 0
	for _, d := range des {
		if reTrashID.MatchString(d.Name()) && d.Name()[:14] < cut {
			if m.root.RemoveAll(osPath(trashDir+"/"+d.Name())) == nil {
				n++
			}
		}
	}
	return n, nil
}
