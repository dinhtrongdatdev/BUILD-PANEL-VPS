package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"strings"

	"vpanel/internal/auth"
	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// API tokens: keys for the remote API (/papi/v1), made by the
// administrator for another program (a SaaS that attaches its customers'
// domains). Only the key's SHA-256 is stored; the key is shown once.

const (
	apiKeyPrefix   = "vpk_"
	maxAPITokens   = 50
	maxTokenLimits = 50
)

var errNoToken = rpc.NewError(http.StatusNotFound, "not_found", "Không tìm thấy API token")

// AuthenticateToken resolves the bearer key of a remote API call. Wrong
// keys count as failed sign-ins: guessing them gets the address banned.
func (c *Core) AuthenticateToken(ctx context.Context, m rpc.Meta) (*rpc.TokenCaller, error) {
	if c.isBanned(ctx, m.ClientIP) {
		return nil, errBanned
	}
	key := m.APIKey
	if !strings.HasPrefix(key, apiKeyPrefix) || len(key) > 128 {
		return nil, c.failedAttempt(ctx, m, "api", "API token sai định dạng", rpc.ErrUnauthorized)
	}
	var (
		t               rpc.TokenCaller
		sites, allowIPs string
		lastUsed        int64
		lastIP          string
	)
	err := c.db.QueryRowContext(ctx, "SELECT id, name, sites, allow_ips, last_used, last_ip FROM api_tokens WHERE hash = ?",
		auth.HashToken(key)).Scan(&t.ID, &t.Name, &sites, &allowIPs, &lastUsed, &lastIP)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, c.failedAttempt(ctx, m, "api", "API token sai hoặc đã thu hồi", rpc.ErrUnauthorized)
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(sites), &t.Sites)
	var allow []string
	_ = json.Unmarshal([]byte(allowIPs), &allow)
	if len(allow) > 0 && !ipAllowed(m.ClientIP, allow) {
		return nil, c.failedAttempt(ctx, m, "api:"+t.Name, "API token dùng từ IP không được phép",
			rpc.NewError(http.StatusForbidden, "ip_not_allowed", "API token này không được dùng từ địa chỉ IP "+m.ClientIP))
	}
	now := c.now().Unix()
	if now-lastUsed >= 30 || lastIP != m.ClientIP {
		_, _ = c.db.ExecContext(ctx, "UPDATE api_tokens SET last_used = ?, last_ip = ? WHERE id = ?",
			now, validate.Clip(m.ClientIP, 64), t.ID)
	}
	return &t, nil
}

func ipAllowed(ip string, allow []string) bool {
	a, err := validate.IP(ip)
	if err != nil {
		return false
	}
	for _, s := range allow {
		if p, err := netip.ParsePrefix(s); err == nil && p.Contains(a) {
			return true
		}
	}
	return false
}

// tokenSite checks that the token may change site.
func tokenSite(t *rpc.TokenCaller, site string) error {
	if t == nil {
		return rpc.ErrUnauthorized
	}
	if len(t.Sites) == 0 {
		return nil
	}
	for _, s := range t.Sites {
		if s == site {
			return nil
		}
	}
	return rpc.NewError(http.StatusForbidden, "site_not_allowed", "API token này không được dùng cho website "+site)
}

func (c *Core) apiTokens(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.APITokensResp, error) {
	rows, err := c.db.QueryContext(ctx,
		"SELECT id, name, prefix, sites, allow_ips, created_at, last_used, last_ip FROM api_tokens ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &rpc.APITokensResp{Tokens: []rpc.APIToken{}}
	for rows.Next() {
		var (
			t     rpc.APIToken
			s, ip string
		)
		if err := rows.Scan(&t.ID, &t.Name, &t.Prefix, &s, &ip, &t.CreatedAt, &t.LastUsed, &t.LastIP); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(s), &t.Sites)
		_ = json.Unmarshal([]byte(ip), &t.AllowIPs)
		if t.Sites == nil {
			t.Sites = []string{}
		}
		if t.AllowIPs == nil {
			t.AllowIPs = []string{}
		}
		out.Tokens = append(out.Tokens, t)
	}
	return out, rows.Err()
}

func (c *Core) apiTokenCreate(ctx context.Context, call *rpc.Call, req *rpc.APITokenCreateReq) (*rpc.APITokenCreateResp, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" || !validate.Printable(name, 64) {
		return nil, rpc.Invalid("Tên token cần từ 1 đến 64 ký tự")
	}
	if len(req.Sites) > maxTokenLimits || len(req.AllowIPs) > maxTokenLimits {
		return nil, rpc.Invalid("Danh sách giới hạn quá dài")
	}
	sites := []string{}
	seen := map[string]bool{}
	for _, s := range req.Sites {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		if nginx.ValidName(s) != nil {
			return nil, rpc.Invalid("Không có website tên " + s)
		}
		if _, err := c.loadSite(ctx, s); err != nil {
			return nil, rpc.Invalid("Không có website tên " + s)
		}
		seen[s] = true
		sites = append(sites, s)
	}
	allow := []string{}
	for _, s := range req.AllowIPs {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		p, err := validate.Prefix(s)
		if err != nil {
			return nil, rpc.Invalid("IP hoặc dải IP không hợp lệ: " + validate.Clip(s, 64))
		}
		if !seen["ip:"+p.String()] {
			seen["ip:"+p.String()] = true
			allow = append(allow, p.String())
		}
	}
	var n int
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM api_tokens").Scan(&n); err != nil {
		return nil, err
	}
	if n >= maxAPITokens {
		return nil, rpc.Invalid("Đã có quá nhiều API token, hãy thu hồi bớt token không dùng")
	}
	raw, _, err := auth.NewToken()
	if err != nil {
		return nil, err
	}
	key := apiKeyPrefix + raw
	t := rpc.APIToken{Name: name, Prefix: key[:len(apiKeyPrefix)+6], Sites: sites, AllowIPs: allow, CreatedAt: c.now().Unix()}
	bs, _ := json.Marshal(sites)
	ba, _ := json.Marshal(allow)
	res, err := c.db.ExecContext(ctx,
		"INSERT INTO api_tokens(name, hash, prefix, sites, allow_ips, created_at) VALUES(?, ?, ?, ?, ?, ?)",
		name, auth.HashToken(key), t.Prefix, string(bs), string(ba), t.CreatedAt)
	if err != nil {
		return nil, err
	}
	t.ID, _ = res.LastInsertId()
	scope := "mọi website"
	if len(sites) > 0 {
		scope = strings.Join(sites, ", ")
	}
	c.record(ctx, call, "api_token.create", name, scope, true)
	return &rpc.APITokenCreateResp{Key: key, Token: t}, nil
}

func (c *Core) apiTokenRevoke(ctx context.Context, call *rpc.Call, req *rpc.APITokenRevokeReq) (*rpc.Empty, error) {
	var name string
	err := c.db.QueryRowContext(ctx, "SELECT name FROM api_tokens WHERE id = ?", req.ID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoToken
	}
	if err != nil {
		return nil, err
	}
	if _, err := c.db.ExecContext(ctx, "DELETE FROM api_tokens WHERE id = ?", req.ID); err != nil {
		return nil, err
	}
	c.record(ctx, call, "api_token.revoke", name, "", true)
	return &rpc.Empty{}, nil
}
