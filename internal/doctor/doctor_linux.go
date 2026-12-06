//go:build linux

// Package doctor checks a live installation from the inside: are the
// services up, is the web tier really unprivileged, are the secrets
// root-only, is the firewall loaded, does the panel answer, and does the
// core still refuse callers without a session. It is `vpanel doctor`, and
// the installer runs it as its last step.
package doctor

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vpanel/internal/audit"
	"vpanel/internal/config"
	"vpanel/internal/execx"
	"vpanel/internal/firewall"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
)

type level int

const (
	pass level = iota
	warn
	fail
)

type report struct {
	out    io.Writer
	fails  int
	warns  int
	header string
}

func (r *report) section(name string) { r.header = name }

func (r *report) add(l level, what, detail string) {
	if r.header != "" {
		fmt.Fprintf(r.out, "\n%s\n", r.header)
		r.header = ""
	}
	mark := "  ✓ "
	switch l {
	case warn:
		mark = "  ! "
		r.warns++
	case fail:
		mark = "  ✗ "
		r.fails++
	}
	if detail != "" {
		what += " — " + detail
	}
	fmt.Fprintln(r.out, mark+what)
}

// check records pass when ok, otherwise a failure with detail.
func (r *report) check(ok bool, what, detail string) {
	if ok {
		r.add(pass, what, "")
	} else {
		r.add(fail, what, detail)
	}
}

// Run performs every check and returns the number of failures.
func Run(ctx context.Context, db *store.DB, out io.Writer) int {
	r := &report{out: out}
	run := execx.New("systemctl", "nft", "timedatectl", "ss")
	paths := config.Load()

	// ---- services ----
	r.section("Dịch vụ")
	for _, u := range []string{"vpanel-core.service", "vpanel-web.service", "vpanel-firewall.service"} {
		_, err := run.Run(ctx, "systemctl", "is-active", "--quiet", u)
		r.check(err == nil, u+" đang chạy", "không active: xem `journalctl -u "+u+"`")
		_, err = run.Run(ctx, "systemctl", "is-enabled", "--quiet", u)
		r.check(err == nil, u+" tự chạy khi boot", "chưa enable")
	}

	// ---- privilege separation ----
	r.section("Tách quyền")
	if pid := mainPID(ctx, run, "vpanel-web.service"); pid > 0 {
		st := procStatus(pid)
		uid := firstField(st["Uid"])
		name := uid
		if u, err := user.LookupId(uid); err == nil {
			name = u.Username
		}
		r.check(name == config.WebUser, "tầng web chạy bằng user "+config.WebUser, "đang chạy bằng "+name)
		r.check(isZeroHex(st["CapEff"]), "tầng web không có capability nào", "CapEff="+st["CapEff"])
		r.check(isZeroHex(st["CapBnd"]), "tầng web không thể lấy thêm capability", "CapBnd="+st["CapBnd"])
		r.check(st["NoNewPrivs"] == "1", "tầng web bật no_new_privs", "NoNewPrivs="+st["NoNewPrivs"])
		r.check(st["Seccomp"] == "2", "tầng web chạy trong bộ lọc seccomp", "Seccomp="+st["Seccomp"])
	} else {
		r.add(fail, "không tìm thấy tiến trình vpanel-web", "")
	}
	if pid := mainPID(ctx, run, "vpanel-core.service"); pid > 0 {
		r.check(firstField(procStatus(pid)["Uid"]) == "0", "tầng core chạy bằng root", "")
	}

	// ---- files ----
	r.section("Quyền truy cập file")
	webUID := -1
	if u, err := user.Lookup(config.WebUser); err == nil {
		webUID, _ = strconv.Atoi(u.Uid)
	}
	r.perm(paths.Socket(), webUID, 0o600, "socket của core chỉ user web dùng được")
	r.perm(paths.DB(), 0, 0o600, "cơ sở dữ liệu chỉ root đọc được")
	r.perm(paths.ConfDir, 0, 0o700, "thư mục cấu hình chỉ root vào được")
	r.perm(paths.DataDir, 0, 0o700, "thư mục dữ liệu chỉ root vào được")

	// ---- core still enforces sessions ----
	r.section("Kiểm tra quyền ở tầng core")
	client := rpc.NewClient(paths.Socket())
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_, err := rpc.Invoke[rpc.Empty, rpc.OverviewResp](cctx, client, rpc.MSystemOverview, rpc.Meta{ClientIP: "127.0.0.1"}, &rpc.Empty{})
	cancel()
	var re *rpc.Error
	switch {
	case errors.As(err, &re) && re.Status == http.StatusUnauthorized:
		r.add(pass, "core từ chối lệnh không kèm phiên đăng nhập (kể cả từ root)", "")
	case err == nil:
		r.add(fail, "core trả dữ liệu cho lệnh KHÔNG có phiên đăng nhập", "")
	default:
		r.add(fail, "không gọi được core qua socket", err.Error())
	}

	// ---- firewall ----
	r.section("Tường lửa")
	fw := firewall.NewManager(execx.New("nft", "systemctl", "systemd-run"), paths)
	if !fw.Available() {
		r.add(fail, "chưa cài nftables", "")
	} else if res, err := run.Run(ctx, "nft", "list", "table", "inet", firewall.Table); err != nil {
		r.add(fail, "chưa nạp ruleset của VPanel", "chạy: vpanel firewall apply")
	} else {
		r.check(strings.Contains(res.Stdout, "policy drop"), "mặc định chặn mọi kết nối vào", "chính sách không phải drop")
		var cfg firewall.Config
		if found, _ := db.SettingJSON(ctx, store.KeyFirewall, &cfg); found {
			r.add(pass, fmt.Sprintf("port mở: web %v, SSH %v, panel %d", cfg.WebPorts, cfg.SSHPorts, cfg.PanelPort), "")
			if !cfg.SSHRateLimit {
				r.add(warn, "chưa giới hạn tốc độ kết nối SSH", "")
			}
		}
		if _, err := run.Run(ctx, "nft", "list", "set", "inet", firewall.BanTable, "ban4"); err != nil {
			r.add(fail, "thiếu bảng chặn IP", "")
		} else {
			r.add(pass, "bảng chặn IP sẵn sàng", "")
		}
		if fw.Pending() {
			r.add(warn, "có thay đổi tường lửa đang chờ xác nhận", "chạy: vpanel firewall confirm")
		}
	}

	// ---- panel over HTTPS, pinned to the certificate we issued ----
	r.section("Panel")
	port, _, _ := db.Setting(ctx, store.KeyPanelPort)
	entrance, _, _ := db.Setting(ctx, store.KeyEntrance)
	certPEM, _, _ := db.Setting(ctx, store.KeyTLSCert)
	if hc, err := pinnedClient(certPEM); err != nil {
		r.add(fail, "chứng chỉ của panel không đọc được", err.Error())
	} else {
		base := "https://127.0.0.1:" + port
		code, tlsVer, err := head(ctx, hc, base+"/")
		switch {
		case err != nil:
			r.add(fail, "panel không trả lời trên port "+port, err.Error())
		default:
			r.check(code == http.StatusNotFound, "chưa qua đường dẫn bí mật thì chỉ thấy 404", fmt.Sprintf("trả về %d", code))
			r.check(tlsVer >= tls.VersionTLS12, "TLS từ 1.2 trở lên ("+tls.VersionName(tlsVer)+")", "")
			code, _, _ = head(ctx, hc, base+"/"+entrance)
			r.check(code == http.StatusSeeOther, "đường dẫn bí mật mở được panel", fmt.Sprintf("trả về %d", code))
		}
	}

	// The port is above 1024, so any local account could bind it during a
	// moment when the web tier is down and impersonate the panel. Make sure
	// the process listening there is ours.
	if res, err := run.Run(ctx, "ss", "-ltnpH"); err == nil {
		owner := listenerPID(res.Stdout, port)
		webPID := mainPID(ctx, run, "vpanel-web.service")
		switch {
		case owner == 0:
			r.add(warn, "không xác định được tiến trình đang giữ port "+port, "")
		case owner == webPID:
			r.add(pass, "port "+port+" do chính tầng web của panel giữ", "")
		default:
			r.add(fail, fmt.Sprintf("port %s đang do tiến trình LẠ giữ (pid %d), không phải vpanel-web", port, owner), "")
		}
	}

	// ---- host ----
	r.section("Hệ thống")
	if v := strings.TrimSpace(readFile("/proc/sys/net/ipv4/tcp_syncookies")); v == "1" {
		r.add(pass, "SYN cookies bật", "")
	} else {
		r.add(warn, "SYN cookies chưa bật", "")
	}
	if v := strings.TrimSpace(readFile("/proc/sys/net/ipv4/tcp_congestion_control")); v == "bbr" {
		r.add(pass, "TCP BBR đang dùng", "")
	} else {
		r.add(warn, "TCP BBR chưa bật", "đang dùng "+v)
	}
	if _, err := os.Stat("/etc/apt/apt.conf.d/20auto-upgrades"); err == nil {
		r.add(pass, "tự động cài bản vá bảo mật", "")
	} else {
		r.add(warn, "chưa bật tự động cài bản vá bảo mật", "")
	}
	// TOTP codes depend on the clock.
	if res, err := run.Run(ctx, "timedatectl", "show", "-p", "NTPSynchronized", "--value"); err == nil {
		if strings.TrimSpace(res.Stdout) == "yes" {
			r.add(pass, "đồng hồ được đồng bộ (cần cho mã 2FA)", "")
		} else {
			r.add(warn, "đồng hồ CHƯA đồng bộ NTP", "mã 2FA có thể bị từ chối nếu giờ lệch")
		}
	}

	// ---- footprint ----
	r.section("Tài nguyên panel")
	totalKB := 0
	for _, u := range []string{"vpanel-core.service", "vpanel-web.service"} {
		if pid := mainPID(ctx, run, u); pid > 0 {
			kb, _ := strconv.Atoi(firstField(procStatus(pid)["VmRSS"]))
			totalKB += kb
			r.add(pass, fmt.Sprintf("%s dùng %.1f MB RAM", u, float64(kb)/1024), "")
		}
	}
	if totalKB > 96*1024 {
		r.add(warn, fmt.Sprintf("hai tiến trình panel dùng %.0f MB RAM, cao hơn dự kiến", float64(totalKB)/1024), "")
	}

	// ---- audit chain ----
	r.section("Nhật ký")
	ok, n, broken, err := audit.New(db.DB).Verify(ctx)
	switch {
	case err != nil:
		r.add(fail, "không đọc được nhật ký thao tác", err.Error())
	case ok:
		r.add(pass, fmt.Sprintf("chuỗi nhật ký nguyên vẹn (%d dòng)", n), "")
	default:
		r.add(fail, fmt.Sprintf("chuỗi nhật ký bị sửa tại dòng %d", broken), "")
	}

	fmt.Fprintf(out, "\nKết quả: %d lỗi, %d cảnh báo\n", r.fails, r.warns)
	return r.fails
}

func (r *report) perm(path string, wantUID int, wantMode os.FileMode, what string) {
	fi, err := os.Lstat(path)
	if err != nil {
		r.add(fail, what, "không thấy "+path)
		return
	}
	st, _ := fi.Sys().(*syscall.Stat_t)
	mode := fi.Mode().Perm()
	uid := -1
	if st != nil {
		uid = int(st.Uid)
	}
	r.check(uid == wantUID && mode == wantMode, what,
		fmt.Sprintf("%s đang là uid %d, quyền %04o (cần uid %d, %04o)", path, uid, mode, wantUID, wantMode))
}

// listenerPID finds the process listening on the TCP port in `ss -ltnpH`
// output. It returns 0 when there is none or it cannot be read.
func listenerPID(ssOut, port string) int {
	for _, line := range strings.Split(ssOut, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || !strings.HasSuffix(f[3], ":"+port) {
			continue
		}
		i := strings.Index(line, "pid=")
		if i < 0 {
			continue
		}
		rest := line[i+len("pid="):]
		end := strings.IndexAny(rest, ",)")
		if end < 0 {
			continue
		}
		if pid, err := strconv.Atoi(rest[:end]); err == nil {
			return pid
		}
	}
	return 0
}

func readFile(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}

func mainPID(ctx context.Context, run *execx.Runner, unit string) int {
	res, err := run.Run(ctx, "systemctl", "show", "-p", "MainPID", "--value", unit)
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(res.Stdout))
	return pid
}

// procStatus returns /proc/<pid>/status as a map.
func procStatus(pid int) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(readFile(fmt.Sprintf("/proc/%d/status", pid)), "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			m[k] = strings.TrimSpace(v)
		}
	}
	return m
}

func firstField(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

func isZeroHex(s string) bool { return s != "" && strings.Trim(s, "0") == "" }

// pinnedClient trusts exactly the certificate stored for the panel, so the
// self-check verifies it is talking to this panel and nothing else.
func pinnedClient(certPEM string) (*http.Client, error) {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return nil, errors.New("không có chứng chỉ")
	}
	want := sha256.Sum256(block.Bytes)
	return &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			// Verification is done below by pinning the exact leaf.
			InsecureSkipVerify: true,
			VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
				if len(raw) == 0 || sha256.Sum256(raw[0]) != want {
					return errors.New("chứng chỉ panel trả về không khớp chứng chỉ đã lưu")
				}
				return nil
			},
		}},
	}, nil
}

func head(ctx context.Context, hc *http.Client, url string) (code int, tlsVersion uint16, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, 0, err
	}
	res, err := hc.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer res.Body.Close()
	if res.TLS != nil {
		tlsVersion = res.TLS.Version
	}
	return res.StatusCode, tlsVersion, nil
}
