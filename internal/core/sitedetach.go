package core

import (
	"context"
	"net/http"
	"strings"

	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
)

// A project's website whose last domain was taken off the project is not
// deleted: it is detached. It keeps its names, settings and certificate, and
// remembers the project, but its visitors get the notice of a paused website
// until it is attached again, given another target, or deleted.

func detachedKey(site string) string { return "site.detached." + site }

// siteDetached is when the website was taken off its project (0 = it was not).
func (c *Core) siteDetached(ctx context.Context, site string) int64 {
	var at int64
	_, _ = c.db.SettingJSON(ctx, detachedKey(site), &at)
	return at
}

func (c *Core) sitesDetach(ctx context.Context, call *rpc.Call, req *rpc.SiteDetachReq) (*rpc.Site, error) {
	siteMu.Lock()
	defer siteMu.Unlock()
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if r.s.Kind != nginx.KindProject {
		return nil, rpc.Invalid("Website này không gắn với project nào")
	}
	prev := c.siteDetached(ctx, r.s.Name)
	if (prev > 0) == req.On {
		v := c.siteView(ctx, r)
		return &v, nil
	}
	action, next := "site.attach", int64(0)
	if req.On {
		action, next = "site.detach", c.now().Unix()
	} else if _, _, err := c.loadProject(ctx, r.s.Project); err != nil {
		return nil, rpc.NewError(http.StatusConflict, "no_project",
			"Project "+r.s.Project+" không còn nữa: vào Cài đặt của website chọn project hoặc loại khác")
	}
	if err := c.db.SetSettingJSON(ctx, detachedKey(r.s.Name), next); err != nil {
		return nil, err
	}
	conf, err := c.renderSite(ctx, r)
	if err == nil {
		err = c.web.Apply(ctx, map[string]string{nginx.SiteFile(r.s.Name): conf})
	}
	if err != nil {
		_ = c.db.SetSettingJSON(ctx, detachedKey(r.s.Name), prev)
		c.record(ctx, call, action, r.s.Name, firstLineOf(err), false)
		return nil, rpc.Invalid(err.Error())
	}
	c.record(ctx, call, action, r.s.Name, "project "+r.s.Project+": "+strings.Join(r.s.Domains, ", "), true)
	c.mon.invalidate()
	v := c.siteView(ctx, r)
	return &v, nil
}
