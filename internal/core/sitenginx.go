package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
)

// A website's own nginx configuration: snippets added to the file the panel
// writes, or the whole file. Saving needs the 2FA re-check: whoever writes
// a site's file decides what nginx serves and where it reads from.

const nginxHistoryKeep = 10

// cleanText: no carriage returns, no trailing blank lines.
func cleanText(s string) string {
	return strings.TrimRight(strings.ReplaceAll(s, "\r", ""), " \t\n")
}

func siteCheck(r siteRow) nginx.Check {
	return nginx.Check{Name: r.s.Name, Domains: r.s.Domains}
}

// normalizeNginx checks what the administrator wrote.
func normalizeNginx(in rpc.SiteNginx, r siteRow) (rpc.SiteNginx, error) {
	out := rpc.SiteNginx{Mode: in.Mode, Server: cleanText(in.Server), Location: cleanText(in.Location)}
	if out.Mode == "" {
		out.Mode = nginx.ModePanel
	}
	if err := nginx.CheckSnippet(out.Server, siteCheck(r)); err != nil {
		return out, rpc.Invalid("Cấu hình trong server: " + err.Error())
	}
	if err := nginx.CheckSnippet(out.Location, siteCheck(r)); err != nil {
		return out, rpc.Invalid("Cấu hình trong location /: " + err.Error())
	}
	switch out.Mode {
	case nginx.ModePanel:
	case nginx.ModeFull:
		out.Full = cleanText(in.Full) + "\n"
		if _, err := nginx.CheckFull(out.Full, siteCheck(r), r.cert.Mode != ""); err != nil {
			return out, rpc.Invalid("File cấu hình: " + err.Error())
		}
	default:
		return out, rpc.Invalid("Chế độ phải là panel hoặc full")
	}
	return out, nil
}

// nginxWarnings: what a full file breaks.
func (c *Core) nginxWarnings(ctx context.Context, r siteRow) []string {
	out := []string{}
	if r.ng.Mode != nginx.ModeFull {
		return out
	}
	w, err := nginx.CheckFull(r.ng.Full, siteCheck(r), r.cert.Mode != "")
	if err != nil {
		// Domains changed since it was saved, for instance.
		return append(out, "File cấu hình không còn hợp lệ với cài đặt hiện tại: "+err.Error())
	}
	out = append(out, w...)
	if target, err := c.siteTarget(ctx, r.s); err == nil && target != "" && !strings.Contains(r.ng.Full, target) {
		if r.s.Kind == nginx.KindStatic {
			out = append(out, "File không dùng thư mục "+target+" của website: đổi thư mục trong panel sẽ không có tác dụng.")
		} else {
			out = append(out, "File không chuyển yêu cầu tới "+target+": đổi port của project hay địa chỉ đích trong panel sẽ không có tác dụng.")
		}
	}
	return out
}

func (c *Core) nginxView(ctx context.Context, r siteRow) (*rpc.SiteNginxResp, error) {
	out := &rpc.SiteNginxResp{SiteNginx: r.ng, Path: nginx.SiteFile(r.s.Name), History: []rpc.SiteNginxVersion{}}
	if out.Mode == "" {
		out.Mode = nginx.ModePanel
	}
	if b, err := os.ReadFile(out.Path); err == nil {
		out.File = string(b)
	}
	gen, err := c.renderPanelSite(ctx, r)
	if err != nil {
		return nil, err
	}
	out.Generated = gen
	out.Warnings = c.nginxWarnings(ctx, r)
	rows, err := c.db.QueryContext(ctx,
		"SELECT id, ts, conf FROM site_nginx_history WHERE site = ? ORDER BY id DESC LIMIT ?", r.s.Name, nginxHistoryKeep)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v rpc.SiteNginxVersion
		var conf string
		if err := rows.Scan(&v.ID, &v.Time, &conf); err != nil {
			return nil, err
		}
		var ng rpc.SiteNginx
		_ = json.Unmarshal([]byte(conf), &ng)
		v.Mode = ng.Mode
		out.History = append(out.History, v)
	}
	return out, rows.Err()
}

func (c *Core) sitesNginx(ctx context.Context, _ *rpc.Call, req *rpc.SiteNameReq) (*rpc.SiteNginxResp, error) {
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	return c.nginxView(ctx, r)
}

// sitesNginxSet writes the site's file with what the administrator wrote;
// nginx -t refuses it, the previous file stays.
func (c *Core) sitesNginxSet(ctx context.Context, call *rpc.Call, req *rpc.SiteNginxSetReq) (*rpc.SiteNginxResp, error) {
	siteMu.Lock()
	defer siteMu.Unlock()
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if c.sitePaused(ctx, r.s.Name) > 0 {
		// nginx could not check it: the file in place is the notice.
		if c.sitePausedAt(ctx, r.s.Name) == 0 {
			return nil, rpc.Invalid("Website đã gỡ khỏi project: gắn lại rồi mới sửa cấu hình nginx")
		}
		return nil, rpc.Invalid("Website đang tạm dừng: cho chạy lại rồi mới sửa cấu hình nginx")
	}
	ng, err := normalizeNginx(req.SiteNginx, r)
	if err != nil {
		return nil, err
	}
	if ng.Mode == nginx.ModeFull {
		if cs, err := c.siteCustoms(ctx, r.s.Name); err != nil {
			return nil, err
		} else if len(cs) > 0 {
			return nil, rpc.Invalid(fmt.Sprintf("Website có %d tên miền khách (thêm qua API); file nginx tự viết sẽ không phục vụ chúng. Gỡ các tên miền khách trước", len(cs)))
		}
	}
	next := r
	next.ng = ng
	conf, err := c.renderSite(ctx, next)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	detail := map[string]string{nginx.ModePanel: "cấu hình bổ sung", nginx.ModeFull: "sửa toàn bộ file"}[ng.Mode]
	if err := c.web.Apply(ctx, map[string]string{nginx.SiteFile(r.s.Name): conf}); err != nil {
		c.record(ctx, call, "site.nginx", r.s.Name, detail+": "+firstLineOf(err), false)
		return nil, rpc.Invalid(err.Error())
	}
	b, _ := json.Marshal(ng)
	if _, err := c.db.ExecContext(ctx, "UPDATE sites SET nginx = ? WHERE name = ?", string(b), r.s.Name); err != nil {
		return nil, err
	}
	if _, err := c.db.ExecContext(ctx, "INSERT INTO site_nginx_history(site, ts, conf) VALUES(?, ?, ?)",
		r.s.Name, c.now().Unix(), string(b)); err == nil {
		_, _ = c.db.ExecContext(ctx, `DELETE FROM site_nginx_history WHERE site = ?1 AND id NOT IN
			(SELECT id FROM site_nginx_history WHERE site = ?1 ORDER BY id DESC LIMIT ?2)`, r.s.Name, nginxHistoryKeep)
	}
	c.record(ctx, call, "site.nginx", r.s.Name, detail, true)
	return c.nginxView(ctx, next)
}

// sitesNginxPreview: the file the panel would write with these snippets.
func (c *Core) sitesNginxPreview(ctx context.Context, _ *rpc.Call, req *rpc.SiteNginxSetReq) (*rpc.SiteNginxPreviewResp, error) {
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	in := req.SiteNginx
	in.Mode = nginx.ModePanel
	ng, err := normalizeNginx(in, r)
	if err != nil {
		return nil, err
	}
	r.ng = ng
	f, err := c.renderPanelSite(ctx, r)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	return &rpc.SiteNginxPreviewResp{File: f}, nil
}

func (c *Core) sitesNginxVersion(ctx context.Context, _ *rpc.Call, req *rpc.SiteNginxVersionReq) (*rpc.SiteNginx, error) {
	var conf string
	err := c.db.QueryRowContext(ctx, "SELECT conf FROM site_nginx_history WHERE site = ? AND id = ?", req.Name, req.ID).Scan(&conf)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, rpc.NewError(http.StatusNotFound, "not_found", "Không tìm thấy bản cấu hình này")
	}
	if err != nil {
		return nil, err
	}
	var ng rpc.SiteNginx
	if err := json.Unmarshal([]byte(conf), &ng); err != nil {
		return nil, err
	}
	return &ng, nil
}
