package core

import (
	"context"

	"vpanel/internal/goapp"
	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
)

// Keeping projects out of each other's folders. A project's folder is
// closed to other accounts when it is made, moved, or given back with "Sửa
// quyền". Projects from earlier versions are not closed by themselves:
// something on the server may have come to rely on reading them. Their .env
// files are: those are nobody else's business.

// folderShared reports whether another account the panel runs something as
// has to get into the project's folder: a PHP website that lives in it, or
// another project whose program does.
func (c *Core) folderShared(ctx context.Context, s rpc.ProjectSettings) (bool, error) {
	sites, err := c.allSites(ctx)
	if err != nil {
		return false, err
	}
	for _, r := range sites {
		if r.s.Kind == nginx.KindPHP && goapp.Contains(s.Dir, r.s.Root) {
			return true, nil
		}
	}
	all, err := c.allProjects(ctx)
	if err != nil {
		return false, err
	}
	for _, o := range all {
		if o.s.Name != s.Name && o.s.Exec != "" && goapp.Contains(s.Dir, o.s.Exec) {
			return true, nil
		}
	}
	return false, nil
}

// closeFolder closes a project's folder to other accounts unless it is
// shared. Failing is not a reason to fail the project: it runs either way.
func (c *Core) closeFolder(ctx context.Context, s rpc.ProjectSettings) {
	shared, err := c.folderShared(ctx, s)
	if err == nil && !shared {
		err = c.apps.Close(ctx, s)
	}
	if err != nil {
		c.log.Warn("project folder not closed to other accounts", "project", s.Name, "err", err)
	}
}

// openFolderOf opens the folder of the project (other than except) that
// path is in, because something else is about to run from there.
func (c *Core) openFolderOf(ctx context.Context, path, except string) {
	if path == "" {
		return
	}
	all, _ := c.allProjects(ctx)
	for _, r := range all {
		if r.s.Name == except || r.s.Dir == "" || !goapp.Contains(r.s.Dir, path) {
			continue
		}
		if err := c.apps.Open(r.s); err != nil {
			c.log.Warn("project folder not opened", "project", r.s.Name, "err", err)
		}
	}
}

// hideProjectSecrets closes the .env files of every project.
func (c *Core) hideProjectSecrets(ctx context.Context) {
	all, err := c.allProjects(ctx)
	if err != nil {
		return
	}
	for _, r := range all {
		if err := c.apps.HideSecrets(r.s); err != nil {
			c.log.Warn("project secrets not closed to other accounts", "project", r.s.Name, "err", err)
		}
	}
}
