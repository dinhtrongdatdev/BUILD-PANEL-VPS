package core

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"vpanel/internal/jobs"
	"vpanel/internal/nginx"
	"vpanel/internal/phprt"
	"vpanel/internal/rpc"
	"vpanel/internal/tuner"
)

// PHP: the versions installed for PHP websites (Ứng dụng → PHP), their
// extensions and php.ini, and each PHP website's own php-fpm.

const (
	phpJobKey      = "install:php"
	phpJobLimit    = 30 * time.Minute
	keyPHPSettings = "php.overrides" // minor -> form values
)

func (c *Core) phpPlan() tuner.PHPFPM {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.plan.PHPFPM
}

// phpOverrides are the administrator's php.ini values of every version.
func (c *Core) phpOverrides(ctx context.Context) map[string]map[string]string {
	m := map[string]map[string]string{}
	_, _ = c.db.SettingJSON(ctx, keyPHPSettings, &m)
	return m
}

func (c *Core) phpAuto() phprt.Settings { return phprt.Defaults(c.phpPlan().OpcacheMB) }

// phpSettings is what the panel writes for a version.
func (c *Core) phpSettings(ctx context.Context, minor string) phprt.Settings {
	s, err := phprt.ApplyValues(minor, c.phpAuto(), c.phpOverrides(ctx)[minor], c.memMB())
	if err != nil {
		return c.phpAuto()
	}
	return s
}

// phpSites maps each version to the websites on it.
func (c *Core) phpSites(ctx context.Context) map[string][]string {
	out := map[string][]string{}
	all, _ := c.allSites(ctx)
	for _, r := range all {
		if r.s.Kind == nginx.KindPHP {
			out[r.s.PHP] = append(out[r.s.PHP], r.s.Name)
		}
	}
	return out
}

func phpSource(repo bool) string {
	if repo {
		return phprt.RepoHost + " (kho PHP của Ondřej Surý, người bảo trì PHP cho Debian; có kiểm tra khóa ký)"
	}
	return phprt.RepoHost + " (thêm khi cài phiên bản đầu tiên, có kiểm tra khóa ký); nếu kho chưa hỗ trợ bản Ubuntu này thì dùng kho Ubuntu"
}

func (c *Core) phpInfo(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.PHPInfo, error) {
	repo := c.php.RepoAdded()
	out := &rpc.PHPInfo{Source: phpSource(repo), Repo: repo, Installed: []rpc.PHPVersion{},
		Available: c.php.Available(ctx), Job: c.jobs.Latest(phpJobKey), Brotli: nginx.BrotliLoaded()}
	sites := c.phpSites(ctx)
	for _, v := range c.php.Installed(ctx) {
		pv := rpc.PHPVersion{Minor: v.Minor, Version: v.Full, Upgrade: v.Upgrade, EOL: phprt.EOL(v.Minor), Sites: sites[v.Minor]}
		if pv.Sites == nil {
			pv.Sites = []string{}
		}
		sort.Strings(pv.Sites)
		out.Installed = append(out.Installed, pv)
	}
	return out, nil
}

// startPHPJob runs one PHP change (install, upgrade, removal, extension)
// at a time.
func (c *Core) startPHPJob(call *rpc.Call, action, target, title string, fn func(ctx context.Context, log jobs.Log) error) (*rpc.JobStartResp, error) {
	if c.installRunning() {
		return nil, errJobBusy
	}
	actor, ip := "", call.ClientIP
	if call.Session != nil {
		actor = call.Session.Username
	}
	j, err := c.jobs.Start(action, phpJobKey, title, func(ctx context.Context, log jobs.Log) error {
		ctx, cancel := context.WithTimeout(ctx, phpJobLimit)
		defer cancel()
		return fn(ctx, log)
	}, func(err error) {
		detail := title
		if err != nil {
			detail += ": " + firstLineOf(err)
		}
		c.record(context.Background(), &rpc.Call{Meta: rpc.Meta{ClientIP: ip}, Session: &rpc.Session{Username: actor}},
			"php."+action, target, detail, err == nil)
	})
	if errors.Is(err, jobs.ErrBusy) {
		return nil, errJobBusy
	}
	if err != nil {
		return nil, err
	}
	return &rpc.JobStartResp{Job: j}, nil
}

func phpMinor(v string) (string, error) {
	v = strings.TrimSpace(v)
	if !phprt.ValidMinor(v) {
		return "", rpc.Invalid("Hãy chọn một phiên bản PHP từ 7.4 trở lên")
	}
	return v, nil
}

func (c *Core) phpInstall(ctx context.Context, call *rpc.Call, req *rpc.PHPVersionReq) (*rpc.JobStartResp, error) {
	minor, err := phpMinor(req.Version)
	if err != nil {
		return nil, err
	}
	if c.php.IsInstalled(minor) {
		return nil, rpc.Invalid("PHP " + minor + " đã được cài")
	}
	return c.startPHPJob(call, "install", minor, "Cài PHP "+minor, func(ctx context.Context, log jobs.Log) error {
		if err := c.php.Install(ctx, log, minor); err != nil {
			return err
		}
		log.Printf("Tối ưu php.ini: OPcache %d MB mỗi website, realpath cache, tắt expose_php", c.phpSettings(ctx, minor).OpcacheMB)
		if err := c.php.ApplyINI(ctx, minor, c.phpSettings(ctx, minor), "", false); err != nil {
			return err
		}
		siteMu.Lock()
		defer siteMu.Unlock()
		return c.web.EnsureBrotli(ctx, log)
	})
}

// phpReloadSites reloads (or restarts) the websites of a version after its
// configuration or binary changed.
func (c *Core) phpReloadSites(ctx context.Context, log jobs.Log, minor, action string) {
	for _, name := range c.phpSites(ctx)[minor] {
		if c.sitePaused(ctx, name) > 0 {
			continue
		}
		if log != nil {
			log.Printf("Nạp lại PHP của website %s", name)
		}
		if err := c.php.Action(ctx, name, action); err != nil && log != nil {
			log.Printf("%s: %v", name, err)
		}
	}
}

func (c *Core) phpUpgrade(ctx context.Context, call *rpc.Call, req *rpc.PHPVersionReq) (*rpc.JobStartResp, error) {
	minor, err := phpMinor(req.Version)
	if err != nil {
		return nil, err
	}
	if !c.php.IsInstalled(minor) {
		return nil, rpc.Invalid("PHP " + minor + " chưa được cài")
	}
	return c.startPHPJob(call, "upgrade", minor, "Cập nhật PHP "+minor, func(ctx context.Context, log jobs.Log) error {
		if err := c.php.Upgrade(ctx, log, minor); err != nil {
			return err
		}
		c.phpReloadSites(ctx, log, minor, "try-restart")
		return nil
	})
}

func (c *Core) phpUninstall(ctx context.Context, call *rpc.Call, req *rpc.PHPVersionReq) (*rpc.JobStartResp, error) {
	minor, err := phpMinor(req.Version)
	if err != nil {
		return nil, err
	}
	if !c.php.IsInstalled(minor) {
		return nil, rpc.Invalid("PHP " + minor + " chưa được cài")
	}
	if users := c.phpSites(ctx)[minor]; len(users) > 0 {
		sort.Strings(users)
		return nil, rpc.Invalid("PHP " + minor + " đang được website " + strings.Join(users, ", ") + " dùng: đổi phiên bản hoặc xóa các website đó trước")
	}
	return c.startPHPJob(call, "uninstall", minor, "Gỡ PHP "+minor, func(ctx context.Context, log jobs.Log) error {
		if err := c.php.Uninstall(ctx, log, minor); err != nil {
			return err
		}
		o := c.phpOverrides(ctx)
		if _, ok := o[minor]; ok {
			delete(o, minor)
			return c.db.SetSettingJSON(ctx, keyPHPSettings, o)
		}
		return nil
	})
}

func (c *Core) phpExtensions(ctx context.Context, _ *rpc.Call, req *rpc.PHPVersionReq) (*rpc.PHPExtensionsResp, error) {
	minor, err := phpMinor(req.Version)
	if err != nil {
		return nil, err
	}
	if !c.php.IsInstalled(minor) && !c.dev {
		return nil, errNotInstalled
	}
	out := &rpc.PHPExtensionsResp{Version: minor, Extensions: []rpc.PHPExtension{}}
	for _, e := range c.php.ExtStates(minor) {
		out.Extensions = append(out.Extensions, rpc.PHPExtension{Module: e.Module, Label: e.Label, Package: e.Package,
			Installed: e.Installed, Enabled: e.Enabled, Builtin: e.Builtin})
	}
	return out, nil
}

func (c *Core) phpExtensionSet(ctx context.Context, call *rpc.Call, req *rpc.PHPExtensionSetReq) (*rpc.JobStartResp, error) {
	minor, err := phpMinor(req.Version)
	if err != nil {
		return nil, err
	}
	if !c.php.IsInstalled(minor) {
		return nil, errNotInstalled
	}
	if _, ok := phprt.FindExt(req.Module); !ok {
		return nil, rpc.Invalid("Extension không hợp lệ")
	}
	if phprt.Builtin(minor, req.Module) {
		return nil, rpc.Invalid(req.Module + " được dựng sẵn trong PHP " + minor + ", luôn bật")
	}
	verb := "Tắt"
	if req.Enabled {
		verb = "Bật"
	}
	title := verb + " " + req.Module + " cho PHP " + minor
	return c.startPHPJob(call, "extension", minor, title, func(ctx context.Context, log jobs.Log) error {
		if err := c.php.SetExt(ctx, log, minor, req.Module, req.Enabled); err != nil {
			return err
		}
		c.phpReloadSites(ctx, log, minor, "try-restart")
		return nil
	})
}

func (c *Core) phpConfig(ctx context.Context, _ *rpc.Call, req *rpc.PHPVersionReq) (*rpc.ServiceConfig, error) {
	minor, err := phpMinor(req.Version)
	if err != nil {
		return nil, err
	}
	if !c.php.IsInstalled(minor) && !c.dev {
		return nil, errNotInstalled
	}
	return &rpc.ServiceConfig{
		Params:        phprt.Params(minor, c.phpAuto(), c.phpOverrides(ctx)[minor], c.memMB()),
		Custom:        phprt.Custom(minor),
		CustomPath:    phprt.CustomPath(minor),
		CustomHelp:    phprt.CustomHelp,
		Effective:     phprt.Effective(minor),
		EffectivePath: phprt.IniPath(minor),
	}, nil
}

func (c *Core) phpConfigSet(ctx context.Context, call *rpc.Call, req *rpc.PHPConfigSetReq) (*rpc.ServiceConfig, error) {
	minor, err := phpMinor(req.Version)
	if err != nil {
		return nil, err
	}
	if !c.php.IsInstalled(minor) && !c.dev {
		return nil, errNotInstalled
	}
	if c.installRunning() {
		return nil, errJobBusy
	}
	vals := map[string]string{}
	for k, v := range req.Values {
		if v != "" {
			vals[k] = v
		}
	}
	if err := phprt.ValidCustom(req.Custom); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	s, err := phprt.ApplyValues(minor, c.phpAuto(), vals, c.memMB())
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	err = c.php.ApplyINI(ctx, minor, s, req.Custom, true)
	c.record(ctx, call, "php.config", minor, overridesText(vals), err == nil)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	o := c.phpOverrides(ctx)
	o[minor] = vals
	if err := c.db.SetSettingJSON(ctx, keyPHPSettings, o); err != nil {
		return nil, err
	}
	// OPcache's size is fixed when php-fpm starts, and each website's
	// memory limit depends on it: the websites are rewritten and restarted.
	c.reapplyPHPSites(ctx, minor)
	return c.phpConfig(ctx, call, &rpc.PHPVersionReq{Version: minor})
}

// reapplyPHPSites rewrites the php-fpm of a version's websites.
func (c *Core) reapplyPHPSites(ctx context.Context, minor string) {
	siteMu.Lock()
	defer siteMu.Unlock()
	all, _ := c.allSites(ctx)
	for _, r := range all {
		if r.s.Kind == nginx.KindPHP && r.s.PHP == minor && c.sitePaused(ctx, r.s.Name) == 0 {
			if err := c.php.ApplySite(ctx, c.sitePHP(ctx, r.s)); err != nil {
				c.log.Warn("php site not updated", "site", r.s.Name, "err", err)
			}
		}
	}
}

// ---- one website's php-fpm ----

// sitePHP is the php-fpm of a website: its own values, or the VPS's.
func (c *Core) sitePHP(ctx context.Context, s rpc.SiteSettings) phprt.Site {
	p := c.phpPlan()
	ps := phprt.Site{Name: s.Name, Minor: s.PHP, Root: c.apps.ExecPath(s.Root), PM: p.PM, AllowExec: s.PHPAllowExec,
		MemoryLimitMB: p.SiteMemoryLimitMB, MaxChildren: p.SiteMaxChildren, UploadMB: 64, TimeoutSec: 60}
	if s.PHPMemoryMB > 0 {
		ps.MemoryLimitMB = s.PHPMemoryMB
	}
	if s.PHPChildren > 0 {
		ps.MaxChildren = s.PHPChildren
	}
	if s.MaxBodyMB > 0 {
		ps.UploadMB = s.MaxBodyMB
	}
	if s.TimeoutSec > 0 {
		ps.TimeoutSec = s.TimeoutSec
	}
	if ps.MemoryLimitMB <= 0 || ps.MaxChildren <= 0 { // a plan from before PHP websites
		ps.MemoryLimitMB, ps.MaxChildren = max(ps.MemoryLimitMB, 128), max(ps.MaxChildren, 4)
	}
	ps.MemoryMaxMB = tuner.PHPSiteMemoryMax(c.memMB(), ps.MaxChildren, ps.MemoryLimitMB, c.phpSettings(ctx, s.PHP).OpcacheMB)
	return ps
}

// applySitePHP creates (or updates) a website's account and php-fpm.
// newRoot: the folder is new to the website (created, moved, or the website
// just became a PHP one): everything in it is given to the account.
func (c *Core) applySitePHP(ctx context.Context, s rpc.SiteSettings, newRoot bool) error {
	if c.dev {
		return nil
	}
	ps := c.sitePHP(ctx, s)
	uid, gid, err := c.php.EnsureUser(ctx, s.Name, ps.Root)
	if err != nil {
		return err
	}
	if newRoot {
		c.openFolderOf(ctx, s.Root, "")
		if err := c.fs.ChownTree(s.Root, uid, gid); err != nil {
			return err
		}
	} else if err := os.Lchown(ps.Root, uid, gid); err != nil {
		return err
	}
	// Other websites' accounts cannot even list the folder; nginx gets in
	// through the website's group.
	if err := os.Chmod(ps.Root, 0o750); err != nil {
		return err
	}
	if s.FastCGICache {
		if err := os.MkdirAll(nginx.CacheDir, 0o755); err != nil {
			return err
		}
		// nginx's workers (www-data) must get through; the core's umask is 077.
		for _, d := range []string{filepath.Dir(nginx.CacheDir), nginx.CacheDir} {
			_ = os.Chmod(d, 0o755)
		}
	}
	if c.sitePaused(ctx, s.Name) > 0 {
		return nil // written and started when the website runs again
	}
	return c.php.ApplySite(ctx, ps)
}

// dropSitePHP removes a website's php-fpm and account; its folder goes back
// to root (a future account reusing the uid must not own it).
func (c *Core) dropSitePHP(ctx context.Context, s rpc.SiteSettings) {
	if c.dev {
		return
	}
	if err := c.fs.ChownTree(s.Root, 0, 0); err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.log.Warn("php site folder not given back to root", "site", s.Name, "err", err)
	}
	_ = os.Chmod(c.apps.ExecPath(s.Root), 0o755)
	if err := c.php.DeleteSite(ctx, s.Name); err != nil {
		c.log.Warn("php site not removed", "site", s.Name, "err", err)
	}
	_ = os.RemoveAll(filepath.Join(nginx.CacheDir, s.Name))
	c.cacheMB.forget(s.Name)
}

// sitePHPState is a PHP website's php-fpm as it runs.
func (c *Core) sitePHPState(ctx context.Context, s rpc.SiteSettings, use unitUse) *rpc.SitePHP {
	ps := c.sitePHP(ctx, s)
	out := &rpc.SitePHP{Version: s.PHP, Installed: c.php.IsInstalled(s.PHP) || c.dev, User: phprt.UserName(s.Name),
		Unit: phprt.UnitName(s.Name), State: "absent", MemoryMaxMB: ps.MemoryMaxMB, MemoryLimitMB: ps.MemoryLimitMB,
		Children: ps.MaxChildren, PM: ps.PM}
	for _, v := range c.php.Installed(ctx) {
		if v.Minor == s.PHP {
			out.Version = v.Full
		}
	}
	if !c.dev {
		out.State, out.MemoryMB = use.state, use.memMB
	}
	if s.FastCGICache {
		out.CacheMB = c.cacheMB.of(s.Name)
	}
	return out
}

// cacheSizes remembers the size of each website's page cache for a while:
// adding up tens of thousands of files on every refresh of the page keeps
// the disk busy for a number nobody needs to the second.
type cacheSizes struct {
	mu sync.Mutex
	m  map[string]cacheSize
}

type cacheSize struct {
	mb int
	at time.Time
}

const cacheSizeTTL = time.Minute

func (z *cacheSizes) of(site string) int {
	z.mu.Lock()
	defer z.mu.Unlock()
	if s, ok := z.m[site]; ok && time.Since(s.at) < cacheSizeTTL {
		return s.mb
	}
	mb := int(dirSize(filepath.Join(nginx.CacheDir, site)) >> 20)
	if z.m == nil {
		z.m = map[string]cacheSize{}
	}
	z.m[site] = cacheSize{mb, time.Now()}
	return mb
}

// forget measures the site's cache again next time (it was emptied).
func (z *cacheSizes) forget(site string) {
	z.mu.Lock()
	delete(z.m, site)
	z.mu.Unlock()
}

// dirSize adds up the files under a directory (the page cache).
func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

func (c *Core) sitesPHPAction(ctx context.Context, call *rpc.Call, req *rpc.SitePHPActionReq) (*rpc.Empty, error) {
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if r.s.Kind != nginx.KindPHP {
		return nil, rpc.Invalid("Đây không phải website PHP")
	}
	switch req.Action {
	case "restart":
		if c.sitePaused(ctx, r.s.Name) > 0 {
			return nil, rpc.Invalid("Website đang tạm dừng")
		}
		err = c.php.Action(ctx, r.s.Name, "restart")
		c.uploads.again(r.s.Name)
		c.record(ctx, call, "site.php_restart", r.s.Name, "", err == nil)
		if err != nil {
			return nil, rpc.Invalid("PHP của website không khởi động lại được: " + firstLineOf(err))
		}
	case "purge":
		if !r.s.FastCGICache {
			return nil, rpc.Invalid("Website chưa bật cache trang")
		}
		err = purgeDir(filepath.Join(nginx.CacheDir, r.s.Name))
		c.cacheMB.forget(r.s.Name)
		c.record(ctx, call, "site.cache_purge", r.s.Name, "", err == nil)
		if err != nil {
			return nil, dbFail(err)
		}
	default:
		return nil, rpc.Invalid("Hành động phải là restart hoặc purge")
	}
	return &rpc.Empty{}, nil
}

// purgeDir empties a cache directory (nginx forgets entries whose file is
// gone, and recreates the levels it needs).
func purgeDir(dir string) error {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range ents {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (c *Core) sitesFixPerms(ctx context.Context, call *rpc.Call, req *rpc.SiteNameReq) (*rpc.Empty, error) {
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if r.s.Kind != nginx.KindPHP {
		return nil, rpc.Invalid("Đây không phải website PHP")
	}
	siteMu.Lock()
	err = c.applySitePHP(ctx, r.s, true)
	siteMu.Unlock()
	c.uploads.again(r.s.Name)
	c.record(ctx, call, "site.fix_perms", r.s.Name, phprt.UserName(r.s.Name), err == nil)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	return &rpc.Empty{}, nil
}

// phpService is the "PHP" row of Ứng dụng: installed once a version is.
// It is managed on its own page (Ứng dụng → PHP).
func (c *Core) phpService(ctx context.Context) rpc.Service {
	sv := rpc.Service{Name: "php", Title: "PHP", State: "absent", Versions: []string{}, Upgrades: []string{},
		Source: phpSource(c.php.RepoAdded()), LogSources: logSources("php"), Job: c.jobs.Latest(phpJobKey)}
	var minors []string
	for _, v := range c.php.Installed(ctx) {
		minors = append(minors, v.Minor)
	}
	if len(minors) == 0 {
		return sv
	}
	sv.Installed, sv.Version, sv.State, sv.Enabled = true, strings.Join(minors, ", "), "active", true
	var units []string
	for _, names := range c.phpSites(ctx) {
		for _, n := range names {
			units = append(units, phprt.UnitName(n))
		}
	}
	for _, u := range c.unitInfos(ctx, units) {
		sv.MemoryMB += u.memMB
	}
	return sv
}

// preparePHPRoot puts a first page in a new PHP website's folder.
func (c *Core) preparePHPRoot(s rpc.SiteSettings) {
	for _, n := range []string{"index.php", "index.html", "index.htm"} {
		if _, err := os.Stat(c.apps.ExecPath(s.Root + "/" + n)); err == nil {
			return
		}
	}
	page := "<?php\n// Trang tạm do VPanel tạo: thay bằng website của bạn.\n?>\n" +
		"<!doctype html><meta charset=\"utf-8\"><title>" + s.Domains[0] + "</title>\n" +
		"<p style=\"font:16px system-ui;margin:3em auto;max-width:36em\">Website <b>" + s.Domains[0] +
		"</b> đã chạy PHP <?= htmlspecialchars(PHP_VERSION) ?>. Tải mã nguồn của bạn lên thư mục " + s.Root +
		" bằng trình quản lý file.</p>\n"
	_, _ = c.fs.Write(&rpc.FileWriteReq{Path: s.Root + "/index.php", Content: page, Create: true})
}
