package goapp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"vpanel/internal/rpc"
)

// Projects made by VPanel 0.2 lived in /srv/apps/<name> as uploaded releases
// (releases/<id>, a "current" link, a data/ folder and an env file). From
// 0.3 a project is a folder under Root that the administrator manages with
// the file manager. Migrate moves an old project there: the files of the
// release in use and whatever the app had written to its data folder are
// copied to Root/<name>, the project points at the same program, and the
// old layout is removed.

// LegacyRoot is where 0.2 kept projects.
const LegacyRoot = "/srv/apps"

// IsLegacy reports whether stored settings come from 0.2.
func IsLegacy(s rpc.ProjectSettings) bool { return s.Dir == "" }

// Migrate moves a 0.2 project to Root and returns its new settings. It is
// safe to run again after a failure: nothing old is removed until the new
// layout is in place and saved by the caller (see FinishMigration).
func (m *Manager) Migrate(ctx context.Context, s rpc.ProjectSettings, legacyRoot string) (rpc.ProjectSettings, error) {
	old := filepath.Join(legacyRoot, s.Name)
	target := Root + "/" + s.Name
	for i := 2; m.Files.Exists(target) && !m.ownedFolder(target, s.Name); i++ {
		target = fmt.Sprintf("%s/%s-%d", Root, s.Name, i)
	}
	_ = m.systemctl(ctx, "stop", UnitName(s.Name))
	if err := m.Files.MkdirAll(target); err != nil {
		return s, err
	}
	// What the app wrote comes first: it wins over files of the same name
	// in the release.
	if data, err := os.OpenRoot(filepath.Join(old, "data")); err == nil {
		_, err = m.Files.Import(data, target)
		data.Close()
		if err != nil {
			return s, fmt.Errorf("chép thư mục dữ liệu: %w", err)
		}
	}
	execRel := ""
	if cur, err := os.OpenRoot(filepath.Join(old, "current")); err == nil {
		if raw, err := cur.ReadFile(".vpanel-release"); err == nil {
			var meta struct {
				Exec string `json:"exec"`
			}
			if json.Unmarshal(raw, &meta) == nil {
				execRel = meta.Exec
			}
		}
		_, err = m.Files.Import(cur, target)
		cur.Close()
		if err != nil {
			return s, fmt.Errorf("chép bản phát hành đang dùng: %w", err)
		}
	}
	if execRel == "" || strings.Contains(execRel, "..") {
		execRel = "app"
	}
	s.Dir = target
	s.Exec = target + "/" + execRel
	if err := Validate(&s, 1<<10); err != nil {
		return s, err
	}
	if err := m.prepare(s); err != nil {
		return s, err
	}
	if err := m.writeConfig(s); err != nil {
		return s, err
	}
	if err := m.systemctl(ctx, "daemon-reload"); err != nil {
		return s, err
	}
	if m.checkExec(s.Exec) == "" {
		_ = m.systemctl(ctx, "start", UnitName(s.Name))
	}
	return s, nil
}

// ownedFolder reports whether target is already this project's folder (a
// migration that was interrupted after copying).
func (m *Manager) ownedFolder(target, name string) bool {
	e, err := m.Files.Entry(target)
	return err == nil && e.Type == "dir" && e.Owner == UserName(name)
}

// FinishMigration removes the 0.2 layout once the new settings are saved.
func (m *Manager) FinishMigration(name, legacyRoot string) error {
	if err := checkName(name); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(legacyRoot, name))
}
