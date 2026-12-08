package core

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"vpanel/internal/jobs"
	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/tuner"
)

// nginx as an app of the "Ứng dụng" page.

const (
	keyNginxOverrides = "nginx.overrides"
	nginxCustomPath   = "/etc/nginx/conf.d/90-vpanel-custom.conf"
	nginxCustomHeader = "# Extra settings maintained in VPanel (inside http { }).\n"
)

func tlsPair(cert, key []byte) (tls.Certificate, error) { return tls.X509KeyPair(cert, key) }

func (c *Core) nginxService(ctx context.Context) rpc.Service {
	s := rpc.Service{Name: "nginx", Title: "Nginx", Listen: "0.0.0.0:80, 0.0.0.0:443", State: "absent",
		Versions: []string{}, Upgrades: []string{}, Source: "kho Ubuntu (bản vá bảo mật cùng hệ thống)",
		LogSources: []string{"journal", "error"}, DataDir: nginx.SitesDir}
	if v, ok := c.web.Installed(ctx); ok {
		s.Installed, s.Version = true, v
		s.State, s.MemoryMB = c.unitInfo(ctx, nginx.Unit)
		s.Enabled = c.unitEnabled(ctx, nginx.Unit)
	}
	s.Job = c.jobs.Latest("install:nginx")
	return s
}

// nginxTuning is the automatic sizing with the administrator's overrides.
func (c *Core) nginxTuning(ctx context.Context) tuner.Nginx {
	c.mu.RLock()
	t := c.plan.Nginx
	c.mu.RUnlock()
	t, _ = applyNginxOverrides(t, c.nginxOverrides(ctx))
	return t
}

func (c *Core) nginxOverrides(ctx context.Context) map[string]string {
	m := map[string]string{}
	_, _ = c.db.SettingJSON(ctx, keyNginxOverrides, &m)
	return m
}

type nginxParam struct {
	key, label, help, unit string
	min, max               int
	get                    func(*tuner.Nginx) int
	set                    func(*tuner.Nginx, int)
}

var nginxParams = []nginxParam{
	{"worker_processes", "Số tiến trình worker", "Thường bằng số nhân CPU.", "", 1, 64,
		func(t *tuner.Nginx) int { return t.WorkerProcesses }, func(t *tuner.Nginx, v int) { t.WorkerProcesses = v }},
	{"worker_connections", "Kết nối mỗi worker", "Tổng kết nối đồng thời ≈ số worker × giá trị này.", "", 512, 65536,
		func(t *tuner.Nginx) int { return t.WorkerConnections }, func(t *tuner.Nginx, v int) { t.WorkerConnections = v; t.RlimitNofile = max(t.RlimitNofile, v*4) }},
	{"ssl_session_cache_mb", "Bộ nhớ đệm phiên TLS", "1 MB giữ khoảng 4000 phiên, giúp kết nối HTTPS lặp lại nhanh hơn.", "MB", 1, 256,
		func(t *tuner.Nginx) int { return t.SSLSessionCacheMB }, func(t *tuner.Nginx, v int) { t.SSLSessionCacheMB = v }},
}

func applyNginxOverrides(t tuner.Nginx, o map[string]string) (tuner.Nginx, error) {
	for k, v := range o {
		if v == "" {
			continue
		}
		var p *nginxParam
		for i := range nginxParams {
			if nginxParams[i].key == k {
				p = &nginxParams[i]
			}
		}
		if p == nil {
			return t, fmt.Errorf("tham số không hợp lệ: %q", k)
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < p.min || n > p.max {
			return t, fmt.Errorf("%s phải từ %d đến %d", p.label, p.min, p.max)
		}
		p.set(&t, n)
	}
	return t, nil
}

// validNginxCustom: http-level directives only, no includes or modules.
func validNginxCustom(s string) error {
	if len(s) > 32<<10 {
		return errors.New("cấu hình bổ sung tối đa 32 KB")
	}
	for i, line := range strings.Split(s, "\n") {
		l := strings.TrimSpace(line)
		f := strings.Fields(l)
		if len(f) == 0 || strings.HasPrefix(l, "#") {
			continue
		}
		switch strings.TrimSuffix(f[0], ";") {
		case "include", "load_module", "user", "pid", "worker_processes", "lua_code_cache", "perl_modules", "perl_require":
			return fmt.Errorf("dòng %d: không cho phép %s ở đây", i+1, f[0])
		}
		for _, r := range l {
			if r < 0x20 && r != '\t' {
				return fmt.Errorf("dòng %d có ký tự điều khiển", i+1)
			}
		}
	}
	return nil
}

func (c *Core) nginxConfig(ctx context.Context) *rpc.ServiceConfig {
	c.mu.RLock()
	auto := c.plan.Nginx
	c.mu.RUnlock()
	o := c.nginxOverrides(ctx)
	out := &rpc.ServiceConfig{CustomPath: nginxCustomPath, EffectivePath: nginx.MainConf,
		CustomHelp: "Thêm chỉ thị nginx cấp http (mỗi dòng kết thúc bằng ;), ví dụ limit_req_zone hay proxy_cache_path. Panel kiểm tra bằng nginx -t trước khi áp dụng."}
	for _, p := range nginxParams {
		out.Params = append(out.Params, rpc.ConfigParam{Key: p.key, Label: p.label, Help: p.help, Type: "int", Unit: p.unit,
			Min: p.min, Max: p.max, Auto: strconv.Itoa(p.get(&auto)), Value: o[p.key], Options: []string{}})
	}
	if b, err := os.ReadFile(nginxCustomPath); err == nil {
		out.Custom = strings.TrimPrefix(string(b), nginxCustomHeader)
	}
	if b, err := os.ReadFile(nginx.MainConf); err == nil {
		out.Effective = string(b)
	}
	return out
}

func (c *Core) nginxConfigSet(ctx context.Context, call *rpc.Call, vals map[string]string, custom string) error {
	if err := validNginxCustom(custom); err != nil {
		return rpc.Invalid(err.Error())
	}
	c.mu.RLock()
	auto := c.plan.Nginx
	c.mu.RUnlock()
	t, err := applyNginxOverrides(auto, vals)
	if err != nil {
		return rpc.Invalid(err.Error())
	}
	files := map[string]string{nginx.MainConf: nginx.RenderMain(t), nginxCustomPath: ""}
	if strings.TrimSpace(custom) != "" {
		files[nginxCustomPath] = nginxCustomHeader + strings.TrimRight(custom, "\n") + "\n"
	}
	siteMu.Lock()
	err = c.web.Apply(ctx, files)
	siteMu.Unlock()
	c.record(ctx, call, "nginx.config", "", overridesText(vals), err == nil)
	if err != nil {
		return rpc.Invalid(err.Error())
	}
	return c.db.SetSettingJSON(ctx, keyNginxOverrides, vals)
}

// installNginx is the install job: nginx itself, then every site the panel
// already has (after a reinstall).
func (c *Core) installNginx(ctx context.Context, log jobs.Log) error {
	if err := c.web.Install(ctx, log, c.nginxTuning(ctx)); err != nil {
		return err
	}
	siteMu.Lock()
	defer siteMu.Unlock()
	all, err := c.allSites(ctx)
	if err != nil || len(all) == 0 {
		return err
	}
	files := map[string]string{}
	for _, r := range all {
		if conf, err := c.renderSite(ctx, r); err == nil {
			files[nginx.SiteFile(r.s.Name)] = conf
		}
	}
	log.Printf("Khôi phục %d website", len(files))
	return c.web.Apply(ctx, files)
}

// nginxErrorLog feeds the app's "error" log source.
func nginxErrorLog() string { return nginx.LogDir + "/error.log" }
