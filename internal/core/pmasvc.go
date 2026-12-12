package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/firewall"
	"vpanel/internal/jobs"
	"vpanel/internal/phprt"
	"vpanel/internal/pma"
	"vpanel/internal/procwatch"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
	"vpanel/internal/tuner"
)

// phpMyAdmin (Database page): the official release on the panel's nginx and
// one of its PHP versions, on a port of its own under a secret path.

const (
	pmaJobKey    = "install:phpmyadmin"
	pmaJobLimit  = 20 * time.Minute
	keyPMA       = "pma.settings"
	pmaFWComment = "phpMyAdmin (VPanel)"
)

// pmaExtensions are the PHP extensions phpMyAdmin needs.
var pmaExtensions = []string{"mysqli", "mbstring"}

// pmaStored returns the stored settings; found is false before an install.
func (c *Core) pmaStored(ctx context.Context) (pma.Settings, bool) {
	var s pma.Settings
	found, err := c.db.SettingJSON(ctx, keyPMA, &s)
	return s, found && err == nil
}

func (c *Core) pmaInstalled(ctx context.Context) bool {
	if _, ok := c.pmaStored(ctx); !ok {
		return false
	}
	return c.dev || c.pmaFiles.Installed() != ""
}

// pmaPHPVersions are the installed PHP versions phpMyAdmin runs on.
func (c *Core) pmaPHPVersions(ctx context.Context) []string {
	var all []string
	if c.dev {
		all = append(all, phprt.Fallback...)
	} else {
		for _, v := range c.php.Installed(ctx) {
			all = append(all, v.Minor)
		}
	}
	out := []string{}
	for _, m := range all {
		if ok, _ := pma.PHPSupported(m); ok {
			out = append(out, m)
		}
	}
	return out
}

// pmaFirewallOn reports whether the panel's firewall is set up.
func (c *Core) pmaFirewallOn(ctx context.Context) bool {
	cfg, found, err := FirewallConfig(ctx, c.db)
	return err == nil && found && len(cfg.SSHPorts) > 0 && cfg.PanelPort > 0
}

func (c *Core) pmaStatus(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.PMAStatus, error) {
	out := &rpc.PMAStatus{Latest: pma.Version, Allow: []string{}, State: "absent", PHPMax: pma.PHPMax,
		DefaultPort: pma.DefaultPort, PHPVersions: c.pmaPHPVersions(ctx), Job: c.jobs.Latest(pmaJobKey)}
	if c.dev {
		out.Nginx, out.MariaDB = true, true
	} else {
		_, out.Nginx = c.web.Installed(ctx)
		_, out.MariaDB = c.maria.Installed(ctx)
	}
	s, found := c.pmaStored(ctx)
	if found && c.pmaInstalled(ctx) {
		out.Installed = true
		out.Version = c.pmaFiles.Installed()
		if c.dev {
			out.Version = pma.Version
		}
		out.PHP, out.Port, out.Path = s.PHP, s.Port, s.Path()
		if s.Allow != nil {
			out.Allow = s.Allow
		}
		if !c.dev {
			out.State, _ = c.unitInfo(ctx, phprt.UnitName(pma.SiteName))
		} else {
			out.State = "active"
		}
	}
	if c.pmaFirewallOn(ctx) {
		port := out.Port
		if port == 0 {
			port = pma.DefaultPort
		}
		out.Firewall = "Panel tự mở cổng " + strconv.Itoa(port) + " trên tường lửa (chỉ cho các IP được phép, nếu có danh sách) và đóng lại khi gỡ."
	}
	return out, nil
}

// pmaCheckPort refuses a port something else uses. current is the port
// phpMyAdmin already has (nginx holds it).
func (c *Core) pmaCheckPort(ctx context.Context, port, current int) error {
	if port < 1024 || port > 65535 {
		return rpc.Invalid("Cổng phải từ 1024 đến 65535")
	}
	if port == current {
		return nil
	}
	if v, ok, _ := c.db.Setting(ctx, store.KeyPanelPort); ok && v == strconv.Itoa(port) {
		return rpc.Invalid("Cổng " + strconv.Itoa(port) + " là cổng của panel")
	}
	if cfg, found, err := FirewallConfig(ctx, c.db); err == nil && found {
		for _, p := range append(append([]int{}, cfg.SSHPorts...), cfg.WebPorts...) {
			if p == port {
				return rpc.Invalid("Cổng " + strconv.Itoa(port) + " đang dành cho SSH hoặc website")
			}
		}
		for _, r := range cfg.Extra {
			if r.Comment != pmaFWComment && port >= r.Port && port <= max(r.Port, r.PortEnd) {
				return rpc.Invalid("Cổng " + strconv.Itoa(port) + " đã được mở trên tường lửa cho việc khác (" + r.Comment + ")")
			}
		}
	}
	if !c.dev {
		if hs := procwatch.Holders(uint16(port), procwatch.Sockets()); len(hs) > 0 {
			return errPortBusy(port, hs)
		}
	}
	return nil
}

// pmaMissingExt lists the extensions phpMyAdmin needs that are off.
func (c *Core) pmaMissingExt(minor string) []string {
	if c.dev {
		return nil
	}
	on := map[string]bool{}
	for _, e := range c.php.ExtStates(minor) {
		on[e.Module] = e.Enabled
	}
	var out []string
	for _, m := range pmaExtensions {
		if !on[m] {
			out = append(out, m)
		}
	}
	return out
}

// pmaCheck validates settings against this VPS.
func (c *Core) pmaCheck(ctx context.Context, s pma.Settings, currentPort int) (pma.Settings, error) {
	if ok, _ := pma.PHPSupported(s.PHP); !ok {
		return s, rpc.Invalid("phpMyAdmin " + pma.Version + " cần PHP " + pma.PHPMin + " trở lên")
	}
	if !c.dev && !c.php.IsInstalled(s.PHP) {
		return s, rpc.Invalid("PHP " + s.PHP + " chưa được cài: cài trong Ứng dụng → PHP trước")
	}
	if err := c.pmaCheckPort(ctx, s.Port, currentPort); err != nil {
		return s, err
	}
	n, err := s.Normalize()
	if err != nil {
		return s, rpc.Invalid(err.Error())
	}
	return n, nil
}

func (c *Core) pmaInstall(ctx context.Context, call *rpc.Call, req *rpc.PMAInstallReq) (*rpc.JobStartResp, error) {
	if c.installRunning() {
		return nil, errJobBusy
	}
	if !c.dev {
		if _, ok := c.web.Installed(ctx); !ok {
			return nil, rpc.Invalid("Cần cài Nginx trước (Ứng dụng → Nginx)")
		}
		if _, ok := c.maria.Installed(ctx); !ok {
			return nil, rpc.Invalid("Cần cài MariaDB trước")
		}
	}
	if _, err := c.loadSite(ctx, pma.SiteName); err == nil {
		return nil, rpc.Invalid("Đã có website tên " + pma.SiteName + ", trùng với tên panel dành cho phpMyAdmin: đổi tên hoặc xóa website đó trước")
	}
	s, update := c.pmaStored(ctx)
	update = update && c.pmaInstalled(ctx)
	title := "Cài phpMyAdmin " + pma.Version
	if update {
		title = "Cập nhật phpMyAdmin lên " + pma.Version
		if c.pmaFiles.Installed() == pma.Version && !c.dev {
			return nil, rpc.Invalid("phpMyAdmin đã là bản " + pma.Version)
		}
	} else {
		var err error
		if s.Token, err = pma.NewToken(); err != nil {
			return nil, err
		}
		if s.Secret, err = pma.NewSecret(); err != nil {
			return nil, err
		}
		s.PHP, s.Port, s.Allow = strings.TrimSpace(req.PHP), req.Port, req.Allow
		if s.Port == 0 {
			s.Port = pma.DefaultPort
		}
		if s, err = c.pmaCheck(ctx, s, 0); err != nil {
			return nil, err
		}
	}
	actor, ip := "", call.ClientIP
	if call.Session != nil {
		actor = call.Session.Username
	}
	j, err := c.jobs.Start("install", pmaJobKey, title, func(ctx context.Context, log jobs.Log) error {
		ctx, cancel := context.WithTimeout(ctx, pmaJobLimit)
		defer cancel()
		return c.pmaInstallRun(ctx, log, s)
	}, func(err error) {
		detail := title
		if err != nil {
			detail += ": " + firstLineOf(err)
		}
		c.record(context.Background(), &rpc.Call{Meta: rpc.Meta{ClientIP: ip}, Session: &rpc.Session{Username: actor}},
			"pma.install", pma.Version, detail, err == nil)
	})
	if err != nil {
		return nil, dbFail(err)
	}
	return &rpc.JobStartResp{Job: j}, nil
}

func (c *Core) pmaInstallRun(ctx context.Context, log jobs.Log, s pma.Settings) error {
	if !c.dev {
		if missing := c.pmaMissingExt(s.PHP); len(missing) > 0 {
			for _, m := range missing {
				log.Printf("Bật extension %s cho PHP %s (phpMyAdmin cần)", m, s.PHP)
				if err := c.php.SetExt(ctx, log, s.PHP, m, true); err != nil {
					return err
				}
			}
			c.phpReloadSites(ctx, log, s.PHP, "try-restart")
		}
		_, gid, err := c.php.EnsureUser(ctx, pma.SiteName, pma.Dir)
		if err != nil {
			return err
		}
		if err := c.pmaFiles.Fetch(ctx, log, pma.Version, gid); err != nil {
			return err
		}
		if err := c.pmaFiles.Activate(pma.Version); err != nil {
			return err
		}
	}
	siteMu.Lock()
	defer siteMu.Unlock()
	if err := c.pmaApply(ctx, log, s); err != nil {
		return err
	}
	if err := c.db.SetSettingJSON(ctx, keyPMA, s); err != nil {
		return err
	}
	log.Printf("phpMyAdmin chạy ở cổng %d, đường dẫn bí mật %s", s.Port, s.Path())
	return nil
}

// pmaApply writes phpMyAdmin's configuration, php-fpm, certificate, nginx
// server and firewall rule. The caller holds siteMu.
func (c *Core) pmaApply(ctx context.Context, log jobs.Log, s pma.Settings) error {
	conf, err := pma.RenderNginx(s, c.web.HostOptions(ctx))
	if err != nil {
		return err
	}
	if c.dev {
		return nil
	}
	_, gid, err := c.php.EnsureUser(ctx, pma.SiteName, pma.Dir)
	if err != nil {
		return err
	}
	if err := pma.OwnTree(pma.Dir, gid); err != nil {
		return err
	}
	if err := c.pmaFiles.WriteConfig(s, gid); err != nil {
		return err
	}
	site := pma.Site(s.PHP, 0)
	site.MemoryMaxMB = tuner.PHPSiteMemoryMax(c.memMB(), site.MaxChildren, site.MemoryLimitMB, c.phpSettings(ctx, s.PHP).OpcacheMB)
	if log != nil {
		log.Printf("Chạy php-fpm riêng cho phpMyAdmin bằng PHP %s (%s)", s.PHP, phprt.UnitName(pma.SiteName))
	}
	if err := c.php.ApplySite(ctx, site); err != nil {
		return err
	}
	if err := c.pmaWriteCert(ctx); err != nil {
		return err
	}
	if log != nil {
		log.Printf("Cấu hình nginx: cổng %d, HTTPS bằng chứng chỉ của panel", s.Port)
	}
	if err := c.web.Apply(ctx, map[string]string{pma.ConfPath(): conf}); err != nil {
		return err
	}
	if err := c.pmaFirewall(ctx, &s); err != nil {
		if log != nil {
			log.Printf("Chưa mở được cổng trên tường lửa: %v", err)
		}
		return err
	}
	return nil
}

// pmaWriteCert copies the panel's certificate for nginx.
func (c *Core) pmaWriteCert(ctx context.Context) error {
	cert, ok1, err := c.db.Setting(ctx, store.KeyTLSCert)
	if err != nil {
		return err
	}
	key, ok2, err := c.db.Setting(ctx, store.KeyTLSKey)
	if err != nil {
		return err
	}
	if !ok1 || !ok2 {
		return errors.New("panel chưa có chứng chỉ TLS")
	}
	dir := pma.CertDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for name, text := range map[string]string{"fullchain.pem": cert, "privkey.pem": key} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p+".tmp", []byte(text), 0o600); err != nil {
			return err
		}
		if err := os.Rename(p+".tmp", p); err != nil {
			return err
		}
	}
	return nil
}

// pmaFirewall opens phpMyAdmin's port (s) or closes it (nil). Only an
// allow rule is ever added, so this cannot lock anyone out: it is applied
// without the confirmation window. A firewall that is off is only updated
// in the stored policy.
func (c *Core) pmaFirewall(ctx context.Context, s *pma.Settings) error {
	if c.dev || !c.fw.Available() || !c.pmaFirewallOn(ctx) {
		return nil
	}
	cfg, _, err := FirewallConfig(ctx, c.db)
	if err != nil {
		return err
	}
	var extra []firewall.Rule
	for _, r := range cfg.Extra {
		if r.Comment != pmaFWComment {
			extra = append(extra, r)
		}
	}
	if s != nil {
		if len(s.Allow) == 0 {
			extra = append(extra, firewall.Rule{Proto: "tcp", Port: s.Port, Comment: pmaFWComment})
		}
		for _, a := range s.Allow {
			extra = append(extra, firewall.Rule{Proto: "tcp", Port: s.Port, Source: a, Comment: pmaFWComment})
		}
	}
	cfg.Extra = extra
	if cfg, err = cfg.Normalize(); err != nil {
		return err
	}
	if c.fw.Active(ctx) {
		if c.fw.Pending() {
			return errors.New("tường lửa đang có thay đổi chờ xác nhận ở trang Bảo mật: xác nhận hoặc hoàn tác trước")
		}
		if err := c.fw.Apply(ctx, cfg, 0); err != nil {
			return err
		}
	}
	return c.db.SetSettingJSON(ctx, store.KeyFirewall, cfg)
}

func (c *Core) pmaSettingsSet(ctx context.Context, call *rpc.Call, req *rpc.PMASettingsReq) (*rpc.PMAStatus, error) {
	old, found := c.pmaStored(ctx)
	if !found || !c.pmaInstalled(ctx) {
		return nil, rpc.Invalid("phpMyAdmin chưa được cài")
	}
	if c.installRunning() {
		return nil, errJobBusy
	}
	s := old
	s.PHP, s.Port, s.Allow = strings.TrimSpace(req.PHP), req.Port, req.Allow
	if req.NewPath {
		t, err := pma.NewToken()
		if err != nil {
			return nil, err
		}
		s.Token = t
	}
	s, err := c.pmaCheck(ctx, s, old.Port)
	if err != nil {
		return nil, err
	}
	if missing := c.pmaMissingExt(s.PHP); len(missing) > 0 {
		return nil, rpc.Invalid("PHP " + s.PHP + " chưa bật " + strings.Join(missing, ", ") + ": bật trong Ứng dụng → PHP → Extension trước")
	}
	siteMu.Lock()
	err = c.pmaApply(ctx, nil, s)
	if err != nil {
		// Put the previous settings back as they were.
		if rerr := c.pmaApply(ctx, nil, old); rerr != nil {
			c.log.Warn("phpmyadmin: previous settings not restored", "err", rerr)
		}
	}
	siteMu.Unlock()
	detail := "PHP " + s.PHP + ", cổng " + strconv.Itoa(s.Port)
	if len(s.Allow) > 0 {
		detail += ", IP: " + strings.Join(s.Allow, " ")
	}
	if req.NewPath {
		detail += ", đường dẫn mới"
	}
	c.record(ctx, call, "pma.settings", "", detail, err == nil)
	if err != nil {
		return nil, rpc.Invalid(firstLineOf(err))
	}
	if err := c.db.SetSettingJSON(ctx, keyPMA, s); err != nil {
		return nil, err
	}
	return c.pmaStatus(ctx, call, &rpc.Empty{})
}

func (c *Core) pmaUninstall(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.Empty, error) {
	if _, found := c.pmaStored(ctx); !found && (c.dev || c.pmaFiles.Installed() == "") {
		return nil, rpc.Invalid("phpMyAdmin chưa được cài")
	}
	if c.installRunning() {
		return nil, errJobBusy
	}
	var errs []string
	if !c.dev {
		siteMu.Lock()
		if err := c.pmaFirewall(ctx, nil); err != nil {
			errs = append(errs, err.Error())
		}
		if err := c.web.Apply(ctx, map[string]string{pma.ConfPath(): ""}); err != nil {
			errs = append(errs, err.Error())
		}
		siteMu.Unlock()
		if err := c.php.DeleteSite(ctx, pma.SiteName); err != nil {
			errs = append(errs, err.Error())
		}
		_ = os.RemoveAll(pma.CertDir())
		if err := c.pmaFiles.Remove(); err != nil {
			errs = append(errs, err.Error())
		}
		for _, f := range []string{pma.AccessLog(), pma.ErrorLog()} {
			_ = os.Remove(f)
		}
	}
	if len(errs) == 0 {
		_, _ = c.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", keyPMA)
	}
	sort.Strings(errs)
	c.record(ctx, call, "pma.uninstall", "", strings.Join(errs, "; "), len(errs) == 0)
	if len(errs) > 0 {
		return nil, rpc.Invalid("Gỡ phpMyAdmin chưa trọn: " + strings.Join(errs, "; "))
	}
	return &rpc.Empty{}, nil
}

// pmaReserved reports whether a website name is phpMyAdmin's.
func pmaReserved(name string) bool { return name == pma.SiteName }
