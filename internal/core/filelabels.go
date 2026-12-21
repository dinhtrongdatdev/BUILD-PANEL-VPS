package core

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"vpanel/internal/goapp"
	"vpanel/internal/rpc"
)

// Labels in the file manager: the tags and note the administrator writes on
// a path, and, for a directory, the projects and websites whose folder it is
// or holds, which the panel finds itself. Labels follow a path when it is
// renamed or moved in the file manager, and go when it is deleted there.

const (
	labelTagsMax = 8
	labelTagMax  = 24
	labelNoteMax = 500
)

// cleanTags trims each tag, drops empty ones and repeats (case ignored),
// and checks the limits.
func cleanTags(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range in {
		t = strings.Join(strings.Fields(t), " ")
		if t == "" {
			continue
		}
		if utf8.RuneCountInString(t) > labelTagMax || strings.ContainsAny(t, ",<>\"") {
			return nil, rpc.Invalid(fmt.Sprintf("Tag “%s” không hợp lệ: tối đa %d ký tự, không có dấu phẩy, < > hay \".", t, labelTagMax))
		}
		if k := strings.ToLower(t); !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	if len(out) > labelTagsMax {
		return nil, rpc.Invalid(fmt.Sprintf("Tối đa %d tag cho một mục.", labelTagsMax))
	}
	return out, nil
}

func (c *Core) filesLabel(ctx context.Context, call *rpc.Call, req *rpc.FileLabelReq) (*rpc.Empty, error) {
	e, err := c.fs.Entry(req.Path)
	if err != nil {
		return nil, err
	}
	tags, err := cleanTags(req.Tags)
	if err != nil {
		return nil, err
	}
	note := strings.TrimSpace(req.Note)
	if utf8.RuneCountInString(note) > labelNoteMax {
		return nil, rpc.Invalid(fmt.Sprintf("Ghi chú tối đa %d ký tự.", labelNoteMax))
	}
	if len(tags) == 0 && note == "" {
		_, err = c.db.ExecContext(ctx, "DELETE FROM file_labels WHERE path = ?", e.Path)
	} else {
		raw, _ := json.Marshal(tags)
		_, err = c.db.ExecContext(ctx, `INSERT INTO file_labels(path, tags, note, updated) VALUES(?, ?, ?, ?)
 ON CONFLICT(path) DO UPDATE SET tags = excluded.tags, note = excluded.note, updated = excluded.updated`,
			e.Path, string(raw), note, time.Now().Unix())
	}
	c.record(ctx, call, "file.label", e.Path, strings.Join(tags, ", "), err == nil)
	if err != nil {
		return nil, err
	}
	return &rpc.Empty{}, nil
}

// below is the SQL condition for p and everything under it ('0' is the
// character after '/').
const below = "(path = ? OR (path > ? AND path < ?))"

func belowArgs(p string) []any { return []any{p, p + "/", p + "0"} }

// moveLabels carries the labels of from, and of everything under it, to to.
func (c *Core) moveLabels(ctx context.Context, from, to string) {
	from, to = strings.TrimSuffix(from, "/"), strings.TrimSuffix(to, "/")
	if from == to || from == "" || to == "" {
		return
	}
	args := append([]any{to, len(from) + 1}, belowArgs(from)...)
	if _, err := c.db.ExecContext(ctx, "UPDATE OR REPLACE file_labels SET path = ? || substr(path, ?) WHERE "+below, args...); err != nil {
		c.log.Warn("file labels not moved", "from", from, "to", to, "err", err)
	}
}

// dropLabels forgets the labels of p and of everything under it.
func (c *Core) dropLabels(ctx context.Context, p string) {
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return
	}
	if _, err := c.db.ExecContext(ctx, "DELETE FROM file_labels WHERE "+below, belowArgs(p)...); err != nil {
		c.log.Warn("file labels not removed", "path", p, "err", err)
	}
}

// folderUses lists every project's and website's own folder.
func (c *Core) folderUses(ctx context.Context) []rpc.FileUse {
	var out []rpc.FileUse
	if all, err := c.allProjects(ctx); err == nil {
		for _, r := range all {
			kind, dir := "go", r.s.Dir
			if r.s.Runtime != goapp.RuntimeGo {
				kind = r.s.Runtime // "python", "node"
			}
			if dir == "" && r.s.Exec != "" {
				dir = path.Dir(r.s.Exec)
			}
			if dir != "" {
				out = append(out, rpc.FileUse{Kind: kind, Name: r.s.Name, Path: path.Clean(dir)})
			}
		}
	}
	if all, err := c.allSites(ctx); err == nil {
		for _, r := range all {
			if r.s.Root != "" {
				out = append(out, rpc.FileUse{Kind: "website", Name: r.s.Name, Path: path.Clean(r.s.Root)})
			}
		}
	}
	return out
}

// labelEntries fills in the labels of a directory's entries.
func (c *Core) labelEntries(ctx context.Context, dir string, entries []rpc.FileEntry) {
	if len(entries) == 0 {
		return
	}
	at := make(map[string]int, len(entries))
	for i, e := range entries {
		at[e.Path] = i
	}
	dir = strings.TrimSuffix(dir, "/")
	if rows, err := c.db.QueryContext(ctx, "SELECT path, tags, note FROM file_labels WHERE path > ? AND path < ?", dir+"/", dir+"0"); err == nil {
		for rows.Next() {
			var p, raw, note string
			if rows.Scan(&p, &raw, &note) != nil {
				continue
			}
			if i, ok := at[p]; ok {
				_ = json.Unmarshal([]byte(raw), &entries[i].Tags)
				entries[i].Note = note
			}
		}
		rows.Close()
	}
	uses := c.folderUses(ctx)
	for i := range entries {
		e := &entries[i]
		if e.Type != "dir" {
			continue
		}
		for _, u := range uses {
			if u.Path == e.Path || strings.HasPrefix(u.Path, e.Path+"/") {
				e.Uses = append(e.Uses, u)
			}
		}
	}
}
