package core

import (
	"context"
	"strings"

	"vpanel/internal/nginx"
	"vpanel/internal/phprt"
	"vpanel/internal/rpc"
)

// A paused website answers every visitor with a short notice and 503, and a
// PHP website's php-fpm is stopped with everything it runs. Nothing of the
// website is lost, and its certificate goes on being renewed.

func pausedKey(site string) string { return "site.paused." + site }

// sitePaused is since when visitors only get the notice (0 = they get the
// website): it is paused, or taken off its project.
func (c *Core) sitePaused(ctx context.Context, site string) int64 {
	if at := c.sitePausedAt(ctx, site); at > 0 {
		return at
	}
	return c.siteDetached(ctx, site)
}

// sitePausedAt is when the administrator paused the website (0 = not paused).
func (c *Core) sitePausedAt(ctx context.Context, site string) int64 {
	var at int64
	_, _ = c.db.SettingJSON(ctx, pausedKey(site), &at)
	return at
}

func (c *Core) sitesPause(ctx context.Context, call *rpc.Call, req *rpc.SitePauseReq) (*rpc.Site, error) {
	siteMu.Lock()
	defer siteMu.Unlock()
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	prev := c.sitePausedAt(ctx, r.s.Name)
	if (prev > 0) == req.On {
		v := c.siteView(ctx, r)
		return &v, nil
	}
	set := func(at int64) error { return c.db.SetSettingJSON(ctx, pausedKey(r.s.Name), at) }
	action, next, isPHP := "site.resume", int64(0), r.s.Kind == nginx.KindPHP
	if req.On {
		action, next = "site.pause", c.now().Unix()
	}
	fail := func(err error) error {
		_ = set(prev)
		c.record(ctx, call, action, r.s.Name, firstLineOf(err), false)
		return rpc.Invalid(err.Error())
	}
	if err := set(next); err != nil {
		return nil, err
	}
	if !req.On && isPHP {
		// PHP first: visitors come back to a website that works.
		if err := c.applySitePHP(ctx, r.s, false); err != nil {
			return nil, fail(err)
		}
	}
	conf, err := c.renderSite(ctx, r)
	if err == nil {
		err = c.web.Apply(ctx, map[string]string{nginx.SiteFile(r.s.Name): conf})
	}
	if err != nil {
		if !req.On && isPHP {
			_ = c.stopSitePHP(ctx, r.s.Name)
		}
		return nil, fail(err)
	}
	detail := strings.Join(r.s.Domains, ", ")
	if req.On && isPHP {
		if err := c.stopSitePHP(ctx, r.s.Name); err != nil {
			// Visitors are shut out all the same; what still runs has to be known.
			c.record(ctx, call, action, r.s.Name, "PHP không dừng được: "+firstLineOf(err), false)
			c.mon.invalidate()
			return nil, rpc.Invalid("Website đã ngừng nhận khách, nhưng PHP của nó không dừng được: " + firstLineOf(err))
		}
	}
	c.record(ctx, call, action, r.s.Name, detail, true)
	c.mon.invalidate()
	v := c.siteView(ctx, r)
	return &v, nil
}

// stopSitePHP stops a website's php-fpm, also for the next start of the
// server.
func (c *Core) stopSitePHP(ctx context.Context, site string) error {
	if c.dev {
		return nil
	}
	_, err := c.run.Run(ctx, "systemctl", "disable", "--now", phprt.UnitName(site))
	return err
}

// stopPausedPHP keeps the php-fpm of paused websites stopped, whatever
// started it.
func (c *Core) stopPausedPHP(ctx context.Context) {
	all, err := c.allSites(ctx)
	if err != nil || c.dev {
		return
	}
	for _, r := range all {
		if r.s.Kind == nginx.KindPHP && c.sitePaused(ctx, r.s.Name) > 0 {
			if state, _ := c.unitInfo(ctx, phprt.UnitName(r.s.Name)); state == "active" {
				_ = c.stopSitePHP(ctx, r.s.Name)
			}
		}
	}
}
