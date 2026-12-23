// Package cloudflare speaks the few parts of Cloudflare's API the panel
// needs: which domains a token manages, the IP Access Rules of a domain, and
// its security level.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// API is where Cloudflare answers.
const API = "https://api.cloudflare.com/client/v4"

// maxZones bounds what is read of a token's domains.
const maxZones = 2000

// Client speaks for one token.
type Client struct {
	Base  string // API; another one in tests
	Token string
	HTTP  *http.Client
}

// Zone is a domain at Cloudflare.
type Zone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"` // active, pending, …
	Paused  bool   `json:"paused"`
	Account struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"account"`
}

// Rule is an IP Access Rule.
type Rule struct {
	ID     string `json:"id"`
	Mode   string `json:"mode"`
	Notes  string `json:"notes"`
	Config struct {
		Target string `json:"target"`
		Value  string `json:"value"`
	} `json:"configuration"`
}

// Error is an answer that is not a success.
type Error struct {
	Status int
	Code   int
	Msg    string
	Retry  time.Duration // with 429
}

func (e *Error) Error() string {
	switch {
	case e.Status == http.StatusTooManyRequests:
		return "Cloudflare tạm từ chối vì gọi API quá nhiều"
	case e.Denied():
		return "Cloudflare từ chối token: token sai, hết hạn hoặc thiếu quyền" + e.said()
	}
	return fmt.Sprintf("Cloudflare báo lỗi %d%s", e.Status, e.said())
}

func (e *Error) said() string {
	if e.Msg == "" {
		return ""
	}
	return " (" + e.Msg + ")"
}

// Denied: the token is wrong or may not do this.
func (e *Error) Denied() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden ||
		e.Status == http.StatusBadRequest && (e.Code == 6003 || e.Code == 6111 || e.Code == 10000)
}

// Passing: it may work later without anything being changed.
func (e *Error) Passing() bool {
	return e.Status == http.StatusTooManyRequests || e.Status >= 500
}

// ErrDuplicate: there is a rule for this address already.
var ErrDuplicate = errors.New("đã có luật cho địa chỉ này")

type answer struct {
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Result json.RawMessage `json:"result"`
	Info   struct {
		Page  int `json:"page"`
		Total int `json:"total_count"`
	} `json:"result_info"`
}

func (c *Client) call(ctx context.Context, method, path string, q url.Values, body, out any) (total int, err error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	base := c.Base
	if base == "" {
		base = API
	}
	u := base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("User-Agent", "VPanel")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, fmt.Errorf("không kết nối được tới Cloudflare: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return 0, fmt.Errorf("không đọc được trả lời của Cloudflare: %w", err)
	}
	var a answer
	jerr := json.Unmarshal(b, &a)
	if resp.StatusCode/100 != 2 || jerr != nil || !a.Success {
		e := &Error{Status: resp.StatusCode}
		if len(a.Errors) > 0 {
			e.Code, e.Msg = a.Errors[0].Code, clean(a.Errors[0].Message)
		}
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			e.Retry = time.Duration(min(s, 3600)) * time.Second
		}
		return 0, e
	}
	if out != nil {
		if err := json.Unmarshal(a.Result, out); err != nil {
			return 0, fmt.Errorf("Cloudflare trả lời không như mong đợi: %w", err)
		}
	}
	return a.Info.Total, nil
}

// clean keeps an error message printable and short.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
}

// Zones lists the domains the token may see.
func (c *Client) Zones(ctx context.Context) ([]Zone, error) {
	var all []Zone
	for page := 1; len(all) < maxZones; page++ {
		var z []Zone
		total, err := c.call(ctx, http.MethodGet, "/zones", url.Values{"per_page": {"50"}, "page": {strconv.Itoa(page)}}, nil, &z)
		if err != nil {
			return nil, err
		}
		for _, x := range z {
			if validID(x.ID) {
				all = append(all, x)
			}
		}
		if len(z) == 0 || page*50 >= total {
			break
		}
	}
	return all, nil
}

// validID: ids become part of a path.
func validID(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func rules(zone string) string { return "/zones/" + zone + "/firewall/access_rules/rules" }

// target says what kind of rule names an address, or an IPv6 /64.
func target(ip string) (string, error) {
	if p, err := netip.ParsePrefix(ip); err == nil {
		if p.Addr().Is6() && p.Bits() == 64 {
			return "ip_range", nil
		}
		return "", fmt.Errorf("dải %s không dùng được ở Cloudflare", ip)
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return "", err
	}
	if a.Is4() {
		return "ip", nil
	}
	return "ip6", nil
}

// Block has a domain refuse an address (or an IPv6 /64). ErrDuplicate: a
// rule for it is there.
func (c *Client) Block(ctx context.Context, zone, ip, notes string) (id string, err error) {
	t, err := target(ip)
	if err != nil {
		return "", err
	}
	var r Rule
	_, err = c.call(ctx, http.MethodPost, rules(zone), nil, map[string]any{
		"mode": "block", "notes": notes, "configuration": map[string]string{"target": t, "value": ip}}, &r)
	var e *Error
	if errors.As(err, &e) && (e.Code == 10009 || strings.Contains(e.Msg, "duplicate")) {
		return "", ErrDuplicate
	}
	if err == nil && !validID(r.ID) {
		err = errors.New("Cloudflare không cho biết mã của luật vừa tạo")
	}
	return r.ID, err
}

// Unblock removes a rule; one that is gone already is no error.
func (c *Client) Unblock(ctx context.Context, zone, id string) error {
	if !validID(id) {
		return errors.New("mã luật không hợp lệ")
	}
	_, err := c.call(ctx, http.MethodDelete, rules(zone)+"/"+id, nil, nil, nil)
	var e *Error
	if errors.As(err, &e) && (e.Status == http.StatusNotFound || e.Code == 10001) {
		return nil
	}
	return err
}

// Rules lists a domain's rules whose note contains notes, up to max.
func (c *Client) Rules(ctx context.Context, zone, notes string, max int) ([]Rule, error) {
	var all []Rule
	for page := 1; len(all) < max; page++ {
		var r []Rule
		total, err := c.call(ctx, http.MethodGet, rules(zone), url.Values{"notes": {notes}, "per_page": {"100"}, "page": {strconv.Itoa(page)}}, nil, &r)
		if err != nil {
			return nil, err
		}
		for _, x := range r {
			if strings.Contains(x.Notes, notes) { // not only what the server filtered
				all = append(all, x)
			}
		}
		if len(r) == 0 || page*len(r) >= total {
			break
		}
	}
	return all, nil
}

// UnderAttack is the security level that has every visitor checked.
const UnderAttack = "under_attack"

// Level is a domain's security level.
func (c *Client) Level(ctx context.Context, zone string) (string, error) {
	var s struct {
		Value string `json:"value"`
	}
	_, err := c.call(ctx, http.MethodGet, "/zones/"+zone+"/settings/security_level", nil, nil, &s)
	return s.Value, err
}

// SetLevel changes it.
func (c *Client) SetLevel(ctx context.Context, zone, level string) error {
	_, err := c.call(ctx, http.MethodPatch, "/zones/"+zone+"/settings/security_level", nil, map[string]string{"value": level}, nil)
	return err
}
