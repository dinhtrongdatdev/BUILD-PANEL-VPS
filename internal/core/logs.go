package core

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"vpanel/internal/execx"
	"vpanel/internal/goapp"
	"vpanel/internal/mariadb"
	"vpanel/internal/rpc"
)

// The system journal and the panel's request log, for the Logs page.

var reUnitName = regexp.MustCompile(`^[A-Za-z0-9@._-]{1,100}\.(service|socket|timer|mount|target)$`)

// systemUnits are offered in the unit filter when they exist on this host.
var systemUnits = []rpc.LogUnit{
	{Name: "ssh.service", Label: "SSH", Group: "Hệ thống"},
	{Name: "sshd.service", Label: "SSH", Group: "Hệ thống"},
	{Name: "cron.service", Label: "Cron (tác vụ định kỳ)", Group: "Hệ thống"},
	{Name: "unattended-upgrades.service", Label: "Tự động cập nhật bảo mật", Group: "Hệ thống"},
	{Name: "apt-daily-upgrade.service", Label: "Cập nhật gói hằng ngày", Group: "Hệ thống"},
	{Name: "systemd-journald.service", Label: "Journald", Group: "Hệ thống"},
	{Name: "systemd-timesyncd.service", Label: "Đồng bộ giờ (timesyncd)", Group: "Hệ thống"},
	{Name: "chrony.service", Label: "Đồng bộ giờ (chrony)", Group: "Hệ thống"},
	{Name: "systemd-networkd.service", Label: "Mạng (networkd)", Group: "Hệ thống"},
	{Name: "docker.service", Label: "Docker", Group: "Hệ thống"},
	{Name: "nginx.service", Label: "Nginx", Group: "Ứng dụng"},
	{Name: "vpanel-core.service", Label: "Panel: tầng core", Group: "Panel"},
	{Name: "vpanel-web.service", Label: "Panel: tầng web", Group: "Panel"},
	{Name: "vpanel-firewall.service", Label: "Panel: tường lửa", Group: "Panel"},
}

func (c *Core) logUnits(ctx context.Context) []rpc.LogUnit {
	cands := append([]rpc.LogUnit{}, systemUnits...)
	if _, ok := c.maria.Installed(ctx); ok {
		cands = append(cands, rpc.LogUnit{Name: mariadb.Unit + ".service", Label: "MariaDB", Group: "Ứng dụng"})
	}
	if u := c.redis.Unit(ctx); u != "" {
		cands = append(cands, rpc.LogUnit{Name: u, Label: "Redis", Group: "Ứng dụng"})
	}
	if all, err := c.allProjects(ctx); err == nil {
		for _, p := range all {
			for _, cp := range goapp.Copies(p.s) {
				l := "Project " + p.s.Name
				if cp.N > 1 {
					l += " (bản " + strconv.Itoa(cp.N) + ")"
				}
				cands = append(cands, rpc.LogUnit{Name: cp.Unit, Label: l, Group: "Project"})
			}
		}
	}
	for i := range cands {
		if !strings.Contains(cands[i].Name, ".") {
			cands[i].Name += ".service"
		}
	}
	names := make([]string, len(cands))
	for i, u := range cands {
		names[i] = u.Name
	}
	states := c.unitStates(ctx, names)
	out := []rpc.LogUnit{}
	seen := map[string]bool{}
	for _, u := range cands {
		st := states[u.Name]
		if st == nil || st["LoadState"] == "not-found" || seen[u.Name] {
			continue
		}
		// ssh.service and sshd.service are one unit under two names.
		if u.Label == "SSH" && seen["SSH"] {
			continue
		}
		seen[u.Name], seen[u.Label] = true, true
		out = append(out, u)
	}
	return out
}

func (c *Core) logsUnits(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.LogUnitsResp, error) {
	if c.dev {
		return &rpc.LogUnitsResp{Units: []rpc.LogUnit{}}, nil
	}
	return &rpc.LogUnitsResp{Units: c.logUnits(ctx)}, nil
}

// validQuery: plain text, no control characters.
func validQuery(q string) error {
	if len(q) > 100 {
		return rpc.Invalid("Từ khóa tìm tối đa 100 ký tự")
	}
	for _, r := range q {
		if unicode.IsControl(r) {
			return rpc.Invalid("Từ khóa tìm có ký tự không hợp lệ")
		}
	}
	return nil
}

// grepLiteral turns plain text into a PCRE2 pattern that matches it as is.
func grepLiteral(q string) string {
	var b strings.Builder
	for _, r := range q {
		if strings.ContainsRune(`\^$.|?*+()[]{}`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func logLines(n int) int {
	if n <= 0 || n > 2000 {
		return 200
	}
	return n
}

func (c *Core) logsSystem(ctx context.Context, _ *rpc.Call, req *rpc.SystemLogsReq) (*rpc.SystemLogsResp, error) {
	if err := validQuery(req.Query); err != nil {
		return nil, err
	}
	args := []string{"-o", "json", "--no-pager", "-n", strconv.Itoa(logLines(req.Lines))}
	switch req.Source {
	case "", "all":
	case "kernel":
		args = append(args, "-k")
	case "auth":
		// syslog facilities auth (4) and authpriv (10): sshd, sudo, su, login.
		args = append(args, "SYSLOG_FACILITY=4", "SYSLOG_FACILITY=10")
	case "unit":
		if !reUnitName.MatchString(req.Unit) {
			return nil, rpc.Invalid("Tên dịch vụ không hợp lệ")
		}
		known := false
		for _, u := range c.logUnits(ctx) {
			known = known || u.Name == req.Unit
		}
		if !known {
			return nil, rpc.Invalid("Không có dịch vụ " + req.Unit + " trong danh sách")
		}
		args = append(args, "-u", req.Unit)
	default:
		return nil, rpc.Invalid("Nguồn nhật ký không hợp lệ")
	}
	if req.Priority != "" {
		p, err := strconv.Atoi(req.Priority)
		if err != nil || p < 0 || p > 7 {
			return nil, rpc.Invalid("Mức độ phải từ 0 đến 7")
		}
		args = append(args, "-p", strconv.Itoa(p))
	}
	if req.Query != "" {
		args = append(args, "--grep="+grepLiteral(req.Query), "--case-sensitive=false")
	}
	if req.After != "" {
		if !goapp.ValidCursor(req.After) {
			return nil, rpc.Invalid("Con trỏ nhật ký không hợp lệ")
		}
		args = append(args, "--after-cursor="+req.After)
	}
	if c.dev {
		return &rpc.SystemLogsResp{Entries: []rpc.SystemLogEntry{}, Cursor: req.After}, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := c.run.Run(cctx, "journalctl", args...)
	if err != nil {
		var ee *execx.ExitError
		// journalctl exits 1 when a grep finds nothing.
		if !errors.As(err, &ee) || strings.TrimSpace(ee.Stderr) != "" {
			return nil, dbFail(err)
		}
		res.Stdout = ""
	}
	entries, cursor := goapp.ParseJournalSystem(res.Stdout)
	if cursor == "" {
		cursor = req.After
	}
	return &rpc.SystemLogsResp{Entries: entries, Cursor: cursor}, nil
}

// parseLogfmt reads a slog text line: key=value pairs, values quoted when
// they contain spaces.
func parseLogfmt(s string) map[string]string {
	out := map[string]string{}
	for len(s) > 0 {
		s = strings.TrimLeft(s, " ")
		eq := strings.IndexByte(s, '=')
		if eq <= 0 {
			break
		}
		key := s[:eq]
		s = s[eq+1:]
		var val string
		if strings.HasPrefix(s, `"`) {
			end := 1
			for end < len(s) && (s[end] != '"' || s[end-1] == '\\') {
				end++
			}
			if uq, err := strconv.Unquote(s[:min(end+1, len(s))]); err == nil {
				val = uq
			} else {
				val = strings.Trim(s[:min(end+1, len(s))], `"`)
			}
			s = s[min(end+1, len(s)):]
		} else {
			sp := strings.IndexByte(s, ' ')
			if sp < 0 {
				sp = len(s)
			}
			val, s = s[:sp], s[sp:]
		}
		out[key] = val
	}
	return out
}

func (c *Core) logsRequests(ctx context.Context, _ *rpc.Call, req *rpc.RequestLogsReq) (*rpc.RequestLogsResp, error) {
	if err := validQuery(req.Query); err != nil {
		return nil, err
	}
	lines := logLines(req.Lines)
	fetch := lines
	if req.Query != "" {
		fetch = 5000 // filtered below
	}
	args := []string{"-u", "vpanel-web", "-o", "json", "--no-pager", "-n", strconv.Itoa(fetch), "--grep=msg=api "}
	if req.After != "" {
		if !goapp.ValidCursor(req.After) {
			return nil, rpc.Invalid("Con trỏ nhật ký không hợp lệ")
		}
		args = append(args, "--after-cursor="+req.After)
	}
	out := &rpc.RequestLogsResp{Entries: []rpc.RequestLogEntry{}, Cursor: req.After}
	if c.dev {
		return out, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := c.run.Run(cctx, "journalctl", args...)
	if err != nil {
		var ee *execx.ExitError
		if !errors.As(err, &ee) || strings.TrimSpace(ee.Stderr) != "" {
			return nil, dbFail(err)
		}
		return out, nil
	}
	entries, cursor := goapp.ParseJournal(res.Stdout)
	if cursor != "" {
		out.Cursor = cursor
	}
	q := strings.ToLower(req.Query)
	for _, e := range entries {
		f := parseLogfmt(e.Message)
		if f["msg"] != "api" {
			continue
		}
		r := rpc.RequestLogEntry{Time: e.Time, Method: f["method"], Path: f["path"], IP: f["ip"]}
		r.Status, _ = strconv.Atoi(f["status"])
		r.Ms, _ = strconv.ParseInt(f["ms"], 10, 64)
		if q != "" && !strings.Contains(strings.ToLower(r.Path), q) && !strings.Contains(r.IP, q) && f["status"] != q {
			continue
		}
		out.Entries = append(out.Entries, r)
	}
	if len(out.Entries) > lines {
		out.Entries = out.Entries[len(out.Entries)-lines:]
	}
	return out, nil
}
