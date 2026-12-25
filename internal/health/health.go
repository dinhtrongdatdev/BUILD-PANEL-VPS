// Package health turns facts gathered about the VPS into a list of checks:
// what is wrong, where, how bad, and what to do about it. It has no I/O;
// the core gathers a Snapshot and calls Evaluate.
package health

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"vpanel/internal/rpc"
)

const (
	OK   = "ok"
	Info = "info"
	Warn = "warn"
	Crit = "crit"
)

var rank = map[string]int{OK: 0, Info: 1, Warn: 2, Crit: 3}

// Worse reports whether level a is worse than b.
func Worse(a, b string) bool { return rank[a] > rank[b] }

// Problem reports whether a level is worth an incident.
func Problem(level string) bool { return rank[level] >= rank[Warn] }

// Signs are what a check found, by name.
func Signs(c rpc.HealthCheck) []string {
	if len(c.Signs) > 0 {
		return c.Signs
	}
	return []string{c.Title}
}

// portSigns names ports for Signs. Those Linux hands out by itself differ at
// every start, so they are one sign.
func portSigns(ports []string) []string {
	var out []string
	for _, p := range ports {
		if n, err := strconv.Atoi(p); err == nil && n >= 32768 && n <= 60999 {
			p = "any"
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// Disk is one mounted filesystem.
type Disk struct {
	Mount         string
	UsedPct       float64
	TotalGB       float64
	FreeGB        float64
	InodesUsedPct float64
	// HoursToFull is the projection from the recent growth; 0 = not filling.
	HoursToFull float64
}

// Unit is a service the panel looks after.
type Unit struct {
	Key   string // svc:mariadb, app:shop
	Where string // "MariaDB", "Project shop"
	Link  string
	// State: running, starting, failed, stopped, absent.
	State string
	// Wanted: the unit is enabled or should be running (a project the
	// user did not stop).
	Wanted bool
	// Restarts in the observation window (15 minutes).
	Restarts int
	LastExit string
	Critical bool // the panel's own services: a stop is always critical
}

// MariaDB facts; nil when not installed or not running.
type MariaDB struct {
	Running       bool
	Conns         int // Threads_connected
	MaxConns      int
	MaxUsed       int     // Max_used_connections since start
	RefusedConns  int     // Connection_errors_max_connections, in the window
	DeniedLogins  int     // failed logins (Aborted_connects after the handshake), in the window
	DeniedQueries int     // logged-in users refused a database or table, in the window
	SlowQueries   int     // in the window
	WindowMin     int     // minutes the deltas cover
	LastBackupAge float64 // hours; -1 = never
	HasDatabases  bool
	// ConfigApplied: the panel's option file is in effect (its
	// secure_file_priv is). LocalInfile: LOAD DATA LOCAL is allowed.
	ConfigApplied bool
	LocalInfile   bool
}

// Redis facts; nil when not installed.
type Redis struct {
	Running    bool
	UsedMB     float64
	MaxMB      float64
	Policy     string
	Evicted    int // in the window
	Rejected   int // rejected_connections in the window
	DeniedAuth int // acl_access_denied_auth in the window
	RDBStatus  string
	AOFStatus  string
	AOFEnabled bool
	WindowMin  int
}

// Security facts, all for the last 10 minutes unless named otherwise.
type Security struct {
	PanelFails   int
	PanelFailIPs int
	SSHFails     int
	SSHFailIPs   int
	NewBans1h    int
	SSHPassword  bool // sshd accepts passwords
	FirewallUp   bool
}

// Snapshot is everything Evaluate looks at.
type Snapshot struct {
	Cores       int
	MemTotalMB  int64
	MemAvailMB  int64
	SwapTotalMB int64
	SwapUsedMB  int64
	// SwapSuggestMB: the VPS has no swap and can be given this much.
	SwapSuggestMB int
	Load5         float64
	CPU10m        float64 // average CPU % over 10 minutes
	OOMKills      int     // in the last hour
	OOMVictims    []string
	Disks         []Disk
	Units         []Unit
	MariaDB       *MariaDB
	Redis         *Redis
	Security      Security
	// Apps are what each Go project is doing, for signs of a takeover.
	Apps []AppWatch
	// PHPSites is the same for each PHP website.
	PHPSites []PHPWatch
	// Traffic: the websites that received requests in the last minutes;
	// nil when nginx is not there.
	Traffic []TrafficWatch
	// SecurityUpdates: security updates waiting to be installed.
	SecurityUpdates int
	// Certs are the websites' certificates.
	Certs []Cert
	// Paused websites; AlertsError is why the last alert was not sent.
	Paused      []Paused
	AlertsError string
	// CloudflareError is why Cloudflare does not take the bans.
	CloudflareError string
	// Down: websites that do not answer, of the SitesChecked opened lately.
	Down         []SiteDown
	SitesChecked int
	// Cloudflare: websites that take visitors from Cloudflare only while
	// some of their domains do not go through it.
	Cloudflare []CloudflareWatch
	// Tasks are the enabled scheduled tasks.
	Tasks []TaskWatch
	// PanelUpdate is a newer release's tag; PanelUpdateFailed what went
	// wrong with an update in the last day.
	PanelUpdate       string
	PanelUpdateFailed string
	// TimeSynced is nil when unknown. TimeCause says why it is not: one
	// of the Clock* values, "" when not known.
	TimeSynced *bool
	TimeCause  string
	// TimeByHTTPS: NTP does not get through, and the panel keeps the clock
	// right against HTTPS sites (checked within the last hour, under 2 s off).
	TimeByHTTPS    bool
	RebootRequired bool
}

// Why the clock is not synchronised.
const (
	ClockNoService = "no-service" // no NTP client installed: set-ntp alone fails
	ClockOff       = "off"        // an NTP client exists but is switched off
	ClockWaiting   = "waiting"    // switched on, has not synchronised (yet)
	ClockContainer = "container"  // the host's clock: nothing to do inside
)

// Repairs the core can run (rpc.HealthFix.ID).
const (
	FixTimeSync      = "time-sync"
	FixFirewallApply = "firewall-apply"
)

func clockCheck(synced bool, cause string, byHTTPS bool) rpc.HealthCheck {
	c := rpc.HealthCheck{Key: "sys:time", Group: "system", Where: "Đồng hồ hệ thống", Title: "Đồng hồ đồng bộ", Link: "/settings"}
	if synced {
		return c
	}
	if byHTTPS && cause != ClockContainer {
		// Right to within a second or two: plenty for 2FA codes and
		// certificates, so not a problem.
		c.Level, c.Title = Info, "Giờ được chỉnh qua HTTPS"
		c.Detail = "VPS không nhận được trả lời từ máy chủ NTP (UDP port 123 thường bị nhà cung cấp chặn), nên panel lấy giờ chuẩn từ các trang HTTPS lớn và tự chỉnh đồng hồ mỗi 30 phút. Sai số dưới 2 giây."
		c.Hint = "Muốn chính xác hơn, nhờ nhà cung cấp VPS mở UDP port 123 chiều ra."
		return c
	}
	c.Level, c.Title = Warn, "Đồng hồ chưa đồng bộ"
	c.Detail = "Giờ của VPS không được đồng bộ qua NTP. Mã 2FA và chứng chỉ SSL phụ thuộc vào giờ chính xác."
	switch cause {
	case ClockContainer:
		// The kernel is the host's: only the provider can fix it, and the
		// clock is usually right anyway.
		c.Level, c.Title = Info, "Đồng hồ do máy chủ ảo hóa quản lý"
		c.Detail = "VPS chạy dạng container (OpenVZ/LXC) nên dùng chung đồng hồ với máy chủ vật lý; không đồng bộ được từ bên trong VPS."
		c.Hint = "Nếu giờ bị lệch, báo nhà cung cấp VPS."
		return c
	case ClockNoService:
		c.Detail += " VPS chưa cài dịch vụ đồng bộ giờ (systemd-timesyncd), nên lệnh timedatectl set-ntp true không có tác dụng."
		c.Hint = "Cài systemd-timesyncd rồi bật đồng bộ giờ."
		c.Fix = &rpc.HealthFix{ID: FixTimeSync, Command: "apt-get install systemd-timesyncd && timedatectl set-ntp true"}
	case ClockWaiting:
		c.Detail += " Đồng bộ giờ đã bật nhưng chưa đồng bộ được: dịch vụ vừa khởi động, hoặc VPS không tới được máy chủ NTP (UDP port 123 ra ngoài bị chặn)."
		c.Hint = "Bấm Chạy ngay: panel khởi động lại dịch vụ đồng bộ giờ, thử máy chủ NTP qua IPv4, và nếu UDP 123 bị chặn thì tự chỉnh giờ qua HTTPS."
		c.Fix = &rpc.HealthFix{ID: FixTimeSync, Command: "systemctl restart systemd-timesyncd"}
	default:
		c.Hint = "Bật đồng bộ giờ qua NTP."
		c.Fix = &rpc.HealthFix{ID: FixTimeSync, Command: "timedatectl set-ntp true"}
	}
	return c
}

// AppWatch is what a Go project was seen doing.
type AppWatch struct {
	Name          string
	BinaryChanged string   // its program file changed without going through the panel: the new file's hash
	Strangers     []string // other programs running inside the project
	ExtraPorts    []string // ports it listens on besides its own
	// WrongPort: it does not listen on the port the panel gave it, but on
	// these (it reads its port from its own .env instead of PORT).
	WrongPort   []string
	ConfigPort  int
	Outbound    int      // established connections to other machines
	OutboundIPs int      // distinct addresses among them
	Mining      []string // connections to ports mining pools use
	CPUPct      float64  // CPU used over 10 minutes, % of what it may use (0 = unknown)
}

func appCheck(a AppWatch) rpc.HealthCheck {
	c := rpc.HealthCheck{Key: "sec:app:" + a.Name, Group: "security", Where: "Project " + a.Name,
		Title: "Không có dấu hiệu bất thường", Link: "/projects/" + a.Name}
	var signs []string
	name := func(kind string, of ...string) {
		for _, x := range of {
			c.Signs = append(c.Signs, kind+":"+x)
		}
	}
	if a.BinaryChanged != "" {
		c.Level = Crit
		name("binary", a.BinaryChanged)
		signs = append(signs, "file chạy bị thay đổi ngoài panel")
	}
	if len(a.Strangers) > 0 {
		c.Level = Crit
		name("run", a.Strangers...)
		signs = append(signs, "đang chạy chương trình khác: "+strings.Join(a.Strangers, ", "))
	}
	if len(a.ExtraPorts) > 0 {
		c.Level = Crit
		name("port", portSigns(a.ExtraPorts)...)
		signs = append(signs, "mở thêm port: "+strings.Join(a.ExtraPorts, ", "))
	}
	if len(a.Mining) > 0 {
		c.Level = Crit
		name("mining", "")
		signs = append(signs, "kết nối tới port của pool đào coin: "+strings.Join(a.Mining, ", "))
	}
	wrong := len(a.WrongPort) > 0
	if wrong {
		c.Level = maxLevel(c.Level, Warn)
		name("wrongport", portSigns(a.WrongPort)...)
		signs = append(signs, fmt.Sprintf("nghe port %s thay vì port %d đã đặt cho project", strings.Join(a.WrongPort, ", "), a.ConfigPort))
	}
	if a.Outbound >= 300 || a.OutboundIPs >= 100 {
		c.Level = maxLevel(c.Level, Warn)
		name("outbound", "")
		signs = append(signs, fmt.Sprintf("%d kết nối ra ngoài tới %d địa chỉ", a.Outbound, a.OutboundIPs))
	}
	if a.CPUPct >= 90 {
		c.Level = maxLevel(c.Level, Warn)
		name("cpu", "")
		signs = append(signs, fmt.Sprintf("dùng %.0f%% CPU được phép suốt 10 phút", a.CPUPct))
	}
	if len(signs) == 0 {
		return c
	}
	c.Title = "Dấu hiệu project bị chiếm quyền"
	if c.Level == Warn {
		c.Title = "Project hoạt động bất thường"
	}
	if wrong && c.Level == Warn && len(signs) == 1 {
		c.Value = strings.Join(signs, "; ")
		c.Title = "App không dùng port đã đặt"
		c.Detail = fmt.Sprintf("Panel đặt biến PORT=%d cho project, nhưng app lại mở port khác, thường vì app đọc port từ file .env hay cấu hình riêng. Website gắn với project sẽ không tới được app, và khi đổi port trong panel app vẫn giữ port cũ (dễ bị báo port bận).", a.ConfigPort)
		c.Hint = "Sửa app để đọc biến PORT (os.Getenv(\"PORT\")), hoặc xóa dòng port trong .env của app, hoặc đổi port của project trong panel cho khớp với app."
		return c
	}
	c.Value = strings.Join(signs, "; ")
	c.Detail = "Có thể chỉ là app của bạn làm vậy có chủ đích (gọi chương trình ngoài, mở cổng phụ, tải nặng), nhưng cũng là dấu hiệu quen thuộc khi một app bị hack: mở shell, đặt cửa hậu, đào coin, quét mạng."
	c.Hint = "Xem Nhật ký của project. Nếu không phải do bạn: dừng project, đổi các mật khẩu/khóa trong Biến môi trường, đổi mật khẩu database và Redis của project, tải lại bản build sạch. Nếu bạn vừa tự thay file chạy, bấm Khởi động lại trong panel để panel ghi nhận."
	return c
}

// PHPWatch is what a PHP website was seen doing.
type PHPWatch struct {
	Site        string
	Domain      string
	Strangers   []string // programs besides php-fpm running as the website
	Ports       []string // TCP ports it listens on: php-fpm itself has none
	Mining      []string // connections to ports mining pools use
	Outbound    int      // established connections to other machines
	OutboundIPs int      // distinct addresses among them
	MailIPs     int      // mail servers it is connected to directly (port 25)
	Uploads     []string // PHP files in the upload folders, the first ones
	UploadsAll  int      // how many there are
	Partial     bool     // too many files: not all were looked at
}

func phpCheck(p PHPWatch) rpc.HealthCheck {
	c := rpc.HealthCheck{Key: "sec:php:" + p.Site, Group: "security", Where: "Website " + p.Domain,
		Title: "Không có dấu hiệu bất thường", Link: "/websites/" + p.Site}
	var signs []string
	sign := func(level, text, kind string, of ...string) {
		for _, x := range of {
			c.Signs = append(c.Signs, kind+":"+x)
		}
		c.Level = maxLevel(c.Level, level)
		signs = append(signs, text)
	}
	if len(p.Strangers) > 0 {
		sign(Crit, "đang chạy chương trình khác: "+strings.Join(p.Strangers, ", "), "run", p.Strangers...)
	}
	if len(p.Ports) > 0 {
		sign(Crit, "mở port: "+strings.Join(p.Ports, ", "), "port", portSigns(p.Ports)...)
	}
	if len(p.Mining) > 0 {
		sign(Crit, "kết nối tới port của pool đào coin: "+strings.Join(p.Mining, ", "), "mining", "")
	}
	if p.MailIPs >= 10 {
		sign(Warn, fmt.Sprintf("gửi thư thẳng tới %d máy chủ mail", p.MailIPs), "mail", "")
	}
	if p.Outbound >= 300 || p.OutboundIPs >= 100 {
		sign(Warn, fmt.Sprintf("%d kết nối ra ngoài tới %d địa chỉ", p.Outbound, p.OutboundIPs), "outbound", "")
	}
	running := len(signs) > 0
	if len(p.Uploads) > 0 {
		show := p.Uploads
		if len(show) > 3 {
			show = show[:3]
		}
		text := fmt.Sprintf("%d file PHP trong thư mục upload: %s", max(p.UploadsAll, len(p.Uploads)), strings.Join(show, ", "))
		if n := max(p.UploadsAll, len(p.Uploads)) - len(show); n > 0 {
			text += fmt.Sprintf(" và %d file khác", n)
		}
		sign(Warn, text, "upload", p.Uploads...)
		if p.UploadsAll > len(p.Uploads) { // not all are named: one more is news
			c.Signs = append(c.Signs, fmt.Sprintf("uploads:%d", p.UploadsAll))
		}
	}
	if len(signs) == 0 {
		if p.Partial {
			c.Detail = "Thư mục upload có quá nhiều file nên panel chỉ kiểm tra được một phần."
		}
		return c
	}
	c.Value = strings.Join(signs, "; ")
	if !running {
		c.Title = "Có file PHP lạ trong thư mục upload"
		c.Detail = "Thư mục upload chỉ nên có ảnh và tài liệu. File PHP ở đây thường do kẻ tấn công tải lên qua lỗ hổng của website hay plugin. nginx không cho các file này chạy, nhưng lỗ hổng vẫn còn và file độc có thể đã nằm ở chỗ khác. Một số plugin cũng để file PHP ở đây."
		c.Hint = "Mở file bằng trình quản lý file để xem. Nếu không phải của bạn hay plugin: xóa file, cập nhật WordPress, plugin và theme, rồi tìm file PHP lạ ở các thư mục khác."
		return c
	}
	c.Title = "Dấu hiệu website bị chiếm quyền"
	if c.Level == Warn {
		c.Title = "Website hoạt động bất thường"
	}
	c.Detail = "Có thể là việc website làm có chủ đích, nhưng cũng là dấu hiệu quen thuộc khi một website PHP bị hack: mở shell, đặt cửa hậu, đào coin, gửi thư rác, quét mạng."
	c.Hint = "Xem Nhật ký của website. Nếu không phải do bạn: khôi phục code từ bản sao lưu sạch (đừng chỉ xóa file lạ), đổi mật khẩu database và các khóa trong code, cập nhật WordPress, plugin và theme."
	return c
}

// SiteDown is a website that did not answer when it was opened, twice in a
// row. Off: its project was stopped by the administrator.
type SiteDown struct {
	Site    string
	Domain  string
	What    string
	Project string
	PHP     bool
	Off     bool
}

func downCheck(d SiteDown) rpc.HealthCheck {
	c := rpc.HealthCheck{Key: "web:down:" + d.Site, Group: "web", Where: "Website " + d.Domain, Level: Crit,
		Link: "/websites/" + d.Site, Title: "Website không hoạt động", Value: d.What,
		Detail: "Panel mở trang chủ của website ngay trên VPS và không nhận được trang bình thường, hai lần liên tiếp. Khách vào cũng gặp lỗi này.",
		Hint:   "Xem Nhật ký của website."}
	switch {
	case d.Off:
		c.Level, c.Title = Info, "Website không hoạt động vì project đang tắt"
		c.Hint = "Bấm Chạy trong trang của project " + d.Project + ", hoặc tạm dừng website để khách thấy trang thông báo."
	case d.Project != "":
		c.Hint = "Xem project " + d.Project + " có đang chạy không và nhật ký của nó; vừa cập nhật thì thử chạy lại bản cũ."
	case d.PHP:
		c.Hint = "Lỗi 500 là lỗi trong code: xem Nhật ký → Lỗi PHP, tắt plugin hoặc theme vừa cài. Lỗi 502, 504 là PHP đã dừng hoặc quá tải: bấm Khởi động lại PHP."
	}
	return c
}

// Paused is a website its administrator paused, or took off Project, Days ago.
type Paused struct {
	Site    string
	Domain  string
	Days    int
	Project string
}

// CloudflareWatch is a website that takes visitors from Cloudflare only;
// Direct are its domains that lead elsewhere.
type CloudflareWatch struct {
	Site   string
	Domain string
	Direct []string
}

func cloudflareCheck(w CloudflareWatch) rpc.HealthCheck {
	show := w.Direct
	more := ""
	if len(show) > 3 {
		show, more = show[:3], fmt.Sprintf(" và %d tên miền khác", len(w.Direct)-3)
	}
	return rpc.HealthCheck{Key: "web:cloudflare:" + w.Site, Group: "web", Where: "Website " + w.Domain, Level: Crit,
		Link: "/websites/" + w.Site, Title: "Khách không vào được: tên miền không đi qua Cloudflare",
		Value:  strings.Join(show, ", ") + more,
		Detail: "Website đang bật “Chỉ nhận từ Cloudflare”, nhưng tên miền này trỏ thẳng về máy chủ nên mọi khách vào bằng nó đều bị chặn.",
		Hint:   "Vào Cloudflare → DNS, bật đám mây màu cam (Proxied) cho tên miền. Nếu không dùng Cloudflare nữa, tắt “Chỉ nhận từ Cloudflare” trong trang của website."}
}

// Cert is one website's certificate.
type Cert struct {
	Site      string
	Domain    string
	Auto      bool // renewed by the panel (Let's Encrypt)
	DaysLeft  float64
	LastError string
}

func certCheck(c Cert) rpc.HealthCheck {
	ch := rpc.HealthCheck{Key: "ssl:" + c.Site, Group: "web", Where: "SSL " + c.Domain, Title: "Chứng chỉ SSL còn hạn",
		Link: "/websites/" + c.Site, Value: fmt.Sprintf("còn %.0f ngày", c.DaysLeft)}
	switch {
	case c.DaysLeft <= 0:
		ch.Level, ch.Title, ch.Value = Crit, "Chứng chỉ SSL đã hết hạn", "hết hạn"
	case c.DaysLeft < 3:
		ch.Level, ch.Title = Crit, "Chứng chỉ SSL sắp hết hạn"
	case c.DaysLeft < 14 || (c.LastError != "" && c.DaysLeft < 21):
		ch.Level, ch.Title = Warn, "Chứng chỉ SSL sắp hết hạn"
	case c.LastError != "":
		ch.Level, ch.Title = Info, "Gia hạn SSL lỗi, sẽ thử lại"
	}
	if ch.Level != OK && ch.Level != "" {
		if c.LastError != "" {
			ch.Value += "; lần gia hạn gần nhất lỗi: " + c.LastError
		}
		ch.Detail = "Khi chứng chỉ hết hạn, trình duyệt chặn truy cập website bằng cảnh báo bảo mật."
		if c.Auto {
			ch.Hint = "Panel tự gia hạn; nếu lỗi lặp lại, kiểm tra tên miền còn trỏ về VPS và port 80 còn mở, rồi bấm Xin lại chứng chỉ."
		} else {
			ch.Hint = "Chứng chỉ tải lên tay không tự gia hạn: tải chứng chỉ mới lên, hoặc chuyển sang Let's Encrypt."
		}
	}
	return ch
}

// TaskWatch is an enabled scheduled task as the checks see it.
type TaskWatch struct {
	ID        int64
	Name      string
	LastState string // ok, failed, skipped, running or "" (never ran)
	LastError string
	// LateMin is how many minutes past its time a run has not started:
	// the scheduler is stuck. 0 when on time.
	LateMin float64
}

func taskCheck(t TaskWatch) rpc.HealthCheck {
	ch := rpc.HealthCheck{Key: fmt.Sprintf("task:%d", t.ID), Group: "tasks", Where: "Tác vụ " + t.Name,
		Title: "Tác vụ chạy bình thường", Link: "/tasks"}
	switch {
	case t.LateMin > 0:
		ch.Level, ch.Title = Crit, "Tác vụ không chạy đúng lịch"
		ch.Value = fmt.Sprintf("trễ %.0f phút", t.LateMin)
		ch.Detail = "Đã quá giờ chạy mà tác vụ chưa được khởi chạy: bộ lập lịch của panel có thể đã dừng."
		ch.Hint = "Khởi động lại panel (systemctl restart vpanel-core) rồi xem nhật ký của nó nếu vẫn trễ."
	case t.LastState == "failed":
		ch.Level, ch.Title = Warn, "Tác vụ thất bại ở lần chạy gần nhất"
		ch.Value = t.LastError
		ch.Detail = "Lần chạy gần nhất kết thúc với lỗi; lần tới vẫn chạy theo lịch."
		ch.Hint = "Mở Tác vụ định kỳ → Lịch sử chạy để xem kết quả in ra, sửa rồi bấm Chạy ngay để thử lại."
	}
	return ch
}

// Evaluate returns every check, worst first.
func Evaluate(s Snapshot) []rpc.HealthCheck {
	var out []rpc.HealthCheck
	add := func(c rpc.HealthCheck) {
		if c.Level == "" {
			c.Level = OK
		}
		out = append(out, c)
	}

	// ---- system ----
	for _, d := range s.Disks {
		add(diskCheck(d))
	}
	add(memCheck(s))
	if s.SwapTotalMB > 0 {
		add(swapCheck(s))
	} else if s.SwapSuggestMB > 0 {
		add(rpc.HealthCheck{Key: "sys:swap", Group: "system", Where: "Swap", Level: Info, Link: "/system?tab=info",
			Title: "Chưa có swap", Value: fmt.Sprintf("nên bật %d MB", s.SwapSuggestMB),
			Detail: "Khi RAM đầy đột ngột, máy không có swap sẽ bị kernel giết tiến trình ngay (thường là MariaDB hoặc app).",
			Hint:   "Vào Hệ thống → Thông tin máy chủ rồi bấm Bật swap."})
	}
	add(oomCheck(s))
	add(loadCheck(s))
	if s.TimeSynced != nil {
		add(clockCheck(*s.TimeSynced, s.TimeCause, s.TimeByHTTPS))
	}
	if s.SecurityUpdates > 0 {
		add(rpc.HealthCheck{Key: "sys:updates", Group: "system", Where: "Hệ điều hành", Level: Info, Link: "/system",
			Title: "Có bản vá bảo mật chưa cài", Value: fmt.Sprintf("%d gói", s.SecurityUpdates),
			Hint: "Cài trong trang Hệ thống (Ubuntu cũng tự cài bản vá bảo mật mỗi ngày nếu bật tự động cập nhật)."})
	}
	if s.RebootRequired {
		add(rpc.HealthCheck{Key: "sys:reboot", Group: "system", Where: "Hệ điều hành", Level: Info, Link: "/system",
			Title:  "Cần khởi động lại",
			Detail: "Bản cập nhật bảo mật (thường là kernel) chỉ có hiệu lực sau khi khởi động lại VPS.",
			Hint:   "Chọn lúc ít người dùng rồi bấm Khởi động lại trong trang Hệ thống."})
	}

	if s.AlertsError != "" {
		add(rpc.HealthCheck{Key: "sys:alerts", Group: "system", Where: "Cảnh báo", Level: Warn, Link: "/alerts",
			Title: "Không gửi được cảnh báo", Value: s.AlertsError,
			Detail: "Panel không gửi được tin qua một trong các kênh đã bật, nên có thể bạn không được báo khi có sự cố.",
			Hint:   "Mở trang Cảnh báo, sửa theo lỗi trên rồi bấm Gửi thử."})
	}
	switch {
	case s.PanelUpdateFailed != "":
		add(rpc.HealthCheck{Key: "sys:panel-update", Group: "system", Where: "VPanel", Level: Warn, Link: "/settings#cap-nhat",
			Title: "Cập nhật panel thất bại", Value: s.PanelUpdateFailed,
			Detail: "Bản mới không chạy ổn định nên bản cũ đã được khôi phục; panel vẫn hoạt động.",
			Hint:   "Xem /var/lib/vpanel/update/update.log, rồi thử lại trong Cài đặt hoặc báo lỗi cho dự án."})
	case s.PanelUpdate != "":
		add(rpc.HealthCheck{Key: "sys:panel-update", Group: "system", Where: "VPanel", Level: Info, Link: "/settings#cap-nhat",
			Title: "Có bản VPanel mới", Value: s.PanelUpdate,
			Hint: "Cập nhật trong Cài đặt → Cập nhật VPanel."})
	}

	// ---- projects ----
	for _, a := range s.Apps {
		add(appCheck(a))
	}
	for _, p := range s.PHPSites {
		add(phpCheck(p))
	}

	// ---- websites ----
	for _, c := range s.Certs {
		add(certCheck(c))
	}
	for _, p := range s.Paused {
		ch := rpc.HealthCheck{Key: "web:paused:" + p.Site, Group: "web", Where: "Website " + p.Domain, Level: Info,
			Link: "/websites/" + p.Site, Title: "Đang tạm dừng", Hint: "Mở trang của website rồi bấm Cho chạy lại khi đã xử lý xong."}
		if p.Project != "" {
			ch.Title = "Đã gỡ khỏi project " + p.Project + ", website vẫn còn"
			ch.Hint = "Mở trang của website: gắn lại nếu gỡ nhầm, hoặc xoá website nếu không dùng nữa."
		}
		if p.Days > 0 {
			ch.Value = fmt.Sprintf("%d ngày", p.Days)
		}
		add(ch)
	}
	for _, d := range s.Down {
		add(downCheck(d))
	}
	if s.SitesChecked > 0 && len(s.Down) == 0 {
		add(rpc.HealthCheck{Key: "web:down", Group: "web", Where: "Mở thử website", Title: "Mọi website đều trả lời",
			Value: fmt.Sprintf("%d website", s.SitesChecked), Link: "/websites"})
	}
	for _, w := range s.Cloudflare {
		add(cloudflareCheck(w))
	}
	if s.CloudflareError != "" {
		add(rpc.HealthCheck{Key: "web:cloudflare", Group: "web", Where: "Cloudflare", Level: Warn, Link: "/health/suspects",
			Title: "Không đẩy được IP chặn lên Cloudflare", Value: s.CloudflareError,
			Detail: "IP bị chặn vẫn bị nginx trên VPS từ chối, nhưng chưa bị chặn ngay từ Cloudflare.",
			Hint:   "Mở Lưu lượng → IP nghi tấn công → Cloudflare để xem lỗi, tạo token mới nếu token đã hết hạn hoặc bị xóa."})
	}
	if s.Traffic != nil {
		for _, c := range trafficChecks(s.Traffic) {
			add(c)
		}
	}

	// ---- scheduled tasks ----
	for _, t := range s.Tasks {
		add(taskCheck(t))
	}

	// ---- services ----
	for _, u := range s.Units {
		add(unitCheck(u))
	}

	// ---- MariaDB, Redis ----
	if s.MariaDB != nil {
		for _, c := range mariaChecks(*s.MariaDB) {
			add(c)
		}
	}
	if s.Redis != nil {
		for _, c := range redisChecks(*s.Redis) {
			add(c)
		}
	}

	// ---- security ----
	for _, c := range securityChecks(s.Security) {
		add(c)
	}

	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Level] > rank[out[j].Level] })
	return out
}

// WorstLevel of a list of checks.
func WorstLevel(cs []rpc.HealthCheck) string {
	w := OK
	for _, c := range cs {
		if !c.Ignored && Worse(c.Level, w) {
			w = c.Level
		}
	}
	return w
}

func gb(v float64) string {
	if v < 1 {
		return fmt.Sprintf("%.0f MB", v*1024)
	}
	return fmt.Sprintf("%.1f GB", v)
}

func diskCheck(d Disk) rpc.HealthCheck {
	c := rpc.HealthCheck{Key: "disk:" + d.Mount, Group: "system", Where: "Ổ đĩa " + d.Mount, Title: "Dung lượng ổ đĩa", Link: "/files",
		Value: fmt.Sprintf("%.0f%% đã dùng, còn %s", d.UsedPct, gb(d.FreeGB))}
	// Free space in GB only matters on a disk big enough to hold data; a
	// 1 GB /boot is never "almost full" because 800 MB are left.
	big := d.TotalGB >= 10
	switch {
	case d.UsedPct >= 95 || (big && d.FreeGB < 0.5):
		c.Level, c.Title = Crit, "Ổ đĩa gần đầy"
	case d.UsedPct >= 85 || (big && d.FreeGB < 2):
		c.Level, c.Title = Warn, "Ổ đĩa sắp đầy"
	case d.HoursToFull > 0 && d.HoursToFull < 24:
		c.Level, c.Title = Warn, "Ổ đĩa đang đầy lên nhanh"
	}
	if d.HoursToFull > 0 && d.HoursToFull < 72 {
		c.Value += fmt.Sprintf("; theo tốc độ hiện tại sẽ đầy sau ~%s", hours(d.HoursToFull))
	}
	if c.Level != OK {
		c.Detail = "Khi ổ đĩa đầy, MariaDB và Redis ngừng ghi được, log bị mất và app có thể lỗi."
		c.Hint = "Xem thư mục lớn trong Quản lý file, dọn log cũ, bản sao lưu cũ và Thùng rác."
	}
	if d.InodesUsedPct >= 90 {
		c.Level = maxLevel(c.Level, Warn)
		if d.InodesUsedPct >= 97 {
			c.Level = Crit
		}
		c.Title = "Ổ đĩa hết chỗ cho file mới (inode)"
		c.Value += fmt.Sprintf("; inode đã dùng %.0f%%", d.InodesUsedPct)
		c.Detail = "Có quá nhiều file nhỏ (thường là cache hoặc session của app). Dù còn dung lượng, không tạo được file mới."
		c.Hint = "Tìm thư mục có rất nhiều file và dọn bớt."
	}
	return c
}

func hours(h float64) string {
	if h < 1 {
		return fmt.Sprintf("%.0f phút", h*60)
	}
	if h < 48 {
		return fmt.Sprintf("%.0f giờ", h)
	}
	return fmt.Sprintf("%.0f ngày", h/24)
}

func memCheck(s Snapshot) rpc.HealthCheck {
	c := rpc.HealthCheck{Key: "sys:mem", Group: "system", Where: "RAM", Title: "Bộ nhớ RAM", Link: "/system?tab=info"}
	if s.MemTotalMB <= 0 {
		return c
	}
	pct := 100 * float64(s.MemAvailMB) / float64(s.MemTotalMB)
	c.Value = fmt.Sprintf("còn trống %d MB (%.0f%%) trên %d MB", s.MemAvailMB, pct, s.MemTotalMB)
	switch {
	case pct < 5 || s.MemAvailMB < 64:
		c.Level, c.Title = Crit, "Gần hết RAM"
	case pct < 10:
		c.Level, c.Title = Warn, "RAM sắp hết"
	}
	if c.Level != OK {
		c.Detail = "Khi hết RAM, kernel sẽ giết tiến trình (thường là tiến trình lớn nhất: MariaDB hoặc app)."
		c.Hint = "Xem tiến trình tốn RAM ở Hệ thống → Thông tin máy chủ; giảm buffer pool của MariaDB, giới hạn RAM của project hoặc nâng cấp VPS."
		if s.SwapSuggestMB > 0 {
			c.Hint += " VPS chưa có swap: bật ngay tại trang đó để có vùng đệm."
		}
	}
	return c
}

func swapCheck(s Snapshot) rpc.HealthCheck {
	c := rpc.HealthCheck{Key: "sys:swap", Group: "system", Where: "Swap", Title: "Bộ nhớ swap", Link: "/system?tab=info"}
	pct := 100 * float64(s.SwapUsedMB) / float64(s.SwapTotalMB)
	c.Value = fmt.Sprintf("đã dùng %d / %d MB (%.0f%%)", s.SwapUsedMB, s.SwapTotalMB, pct)
	switch {
	case pct >= 90:
		c.Level, c.Title = Crit, "Swap gần đầy"
	case pct >= 60:
		c.Level, c.Title = Warn, "Dùng nhiều swap"
	}
	if c.Level != OK {
		c.Detail = "VPS thiếu RAM nên phải dùng ổ đĩa thay RAM, mọi thứ chậm đi nhiều."
		c.Hint = "Giảm bộ nhớ MariaDB/Redis/project hoặc nâng RAM."
	}
	return c
}

func oomCheck(s Snapshot) rpc.HealthCheck {
	c := rpc.HealthCheck{Key: "sys:oom", Group: "system", Where: "RAM", Title: "Không có tiến trình bị giết vì hết RAM", Link: "/logs"}
	if s.OOMKills > 0 {
		c.Level, c.Title = Crit, "Tiến trình bị giết vì hết RAM"
		c.Value = fmt.Sprintf("%d lần trong 1 giờ qua", s.OOMKills)
		if len(s.OOMVictims) > 0 {
			c.Value += ": " + strings.Join(s.OOMVictims, ", ")
		}
		c.Detail = "Kernel (OOM killer) đã giết tiến trình để giải phóng RAM. Dịch vụ đó có thể vừa bị gián đoạn."
		c.Hint = "Giảm bộ nhớ dành cho MariaDB/Redis, đặt giới hạn RAM cho project, thêm swap hoặc nâng RAM."
	}
	return c
}

func loadCheck(s Snapshot) rpc.HealthCheck {
	c := rpc.HealthCheck{Key: "sys:cpu", Group: "system", Where: "CPU", Title: "Tải CPU", Link: "/system?tab=info"}
	cores := float64(max(1, s.Cores))
	c.Value = fmt.Sprintf("CPU %.0f%% (10 phút), load %.2f / %d nhân", s.CPU10m, s.Load5, max(1, s.Cores))
	switch {
	case s.Load5 >= cores*4:
		c.Level, c.Title = Crit, "CPU quá tải"
	case s.CPU10m >= 90 || s.Load5 >= cores*2:
		c.Level, c.Title = Warn, "CPU tải cao kéo dài"
	}
	if c.Level != OK {
		c.Detail = "Máy xử lý không kịp, các request bị chậm."
		c.Hint = "Xem tiến trình tốn CPU ở Hệ thống → Thông tin máy chủ; nếu là app, kiểm tra vòng lặp/lượng truy cập bất thường (có thể đang bị tấn công)."
	}
	return c
}

func unitCheck(u Unit) rpc.HealthCheck {
	c := rpc.HealthCheck{Key: u.Key, Group: "services", Where: u.Where, Link: u.Link, Title: "Đang chạy"}
	stoppedLevel := Warn
	if u.Critical {
		stoppedLevel = Crit
	}
	switch {
	case u.Restarts >= 3:
		c.Level, c.Title = Crit, "Khởi động lại liên tục (crash loop)"
		c.Value = fmt.Sprintf("%d lần trong 15 phút", u.Restarts)
		c.Detail = "Dịch vụ chạy rồi chết lặp đi lặp lại."
		c.Hint = "Mở Nhật ký để xem lỗi ngay trước mỗi lần dừng."
	case u.State == "failed":
		c.Level, c.Title = Crit, "Đã dừng vì lỗi"
		c.Detail = "Dịch vụ không chạy và systemd không còn tự khởi động lại."
		c.Hint = "Xem Nhật ký, sửa lỗi rồi bấm Khởi động."
	case (u.State == "stopped" || u.State == "absent") && u.Wanted:
		c.Level, c.Title = stoppedLevel, "Không chạy"
		c.Detail = "Dịch vụ được đặt để chạy nhưng hiện đang dừng."
		c.Hint = "Bấm Khởi động; nếu không lên được, xem Nhật ký."
	case u.State == "stopped" || u.State == "absent":
		c.Level, c.Title = Info, "Đang tắt"
	case u.State == "starting":
		c.Level, c.Title = Info, "Đang khởi động"
	case u.Restarts > 0:
		c.Level, c.Title = Warn, "Vừa tự khởi động lại"
		c.Value = fmt.Sprintf("%d lần trong 15 phút", u.Restarts)
		c.Detail = "Tiến trình đã chết và được systemd chạy lại."
		c.Hint = "Xem Nhật ký để biết vì sao nó dừng."
	}
	if u.LastExit != "" && c.Level != OK && c.Level != Info {
		if c.Value != "" {
			c.Value += "; "
		}
		c.Value += "lần dừng gần nhất: " + u.LastExit
	}
	return c
}

func mariaChecks(m MariaDB) []rpc.HealthCheck {
	link := "/apps/mariadb"
	var out []rpc.HealthCheck
	if !m.Running {
		return nil // the unit check reports it
	}
	c := rpc.HealthCheck{Key: "mdb:config", Group: "mariadb", Where: "MariaDB", Title: "Cấu hình của panel đang có hiệu lực", Link: link}
	if !m.ConfigApplied || m.LocalInfile {
		c.Level, c.Title = Warn, "Cấu hình bảo mật của panel chưa có hiệu lực"
		c.Detail = "MariaDB đang chạy mà không dùng file cấu hình của panel: phần tối ưu theo VPS và các thiết lập bảo mật (chặn LOAD DATA LOCAL, giới hạn thư mục đọc/ghi file) không được áp dụng."
		c.Hint = "Bấm Khởi động lại MariaDB. Nếu vẫn vậy, mở Cấu hình để xem file đang có hiệu lực và kiểm tra /etc/mysql/my.cnf có đọc thư mục mariadb.conf.d."
		if m.LocalInfile {
			c.Value = "LOAD DATA LOCAL đang bật"
		}
	}
	out = append(out, c)

	c = rpc.HealthCheck{Key: "mdb:conns", Group: "mariadb", Where: "MariaDB", Title: "Số kết nối", Link: link}
	if m.MaxConns > 0 {
		pct := 100 * float64(m.Conns) / float64(m.MaxConns)
		c.Value = fmt.Sprintf("%d / %d kết nối (cao nhất từ khi chạy: %d)", m.Conns, m.MaxConns, m.MaxUsed)
		switch {
		case m.RefusedConns > 0:
			c.Level, c.Title = Crit, "Từ chối kết nối: hết chỗ (Too many connections)"
			c.Value = fmt.Sprintf("%d kết nối bị từ chối trong %d phút; %s", m.RefusedConns, m.WindowMin, c.Value)
		case pct >= 95:
			c.Level, c.Title = Crit, "Sắp hết chỗ cho kết nối mới"
		case pct >= 80:
			c.Level, c.Title = Warn, "Dùng gần hết số kết nối"
		}
		if c.Level != OK {
			c.Detail = "Khi đạt giới hạn, app nhận lỗi \"Too many connections\". Thường do app mở kết nối mà không đóng, hoặc lượng truy cập tăng đột biến."
			c.Hint = "Kiểm tra pool kết nối của app (SetMaxOpenConns); nếu cần, tăng \"Số kết nối tối đa\" trong Cấu hình MariaDB."
		}
	}
	out = append(out, c)

	c = rpc.HealthCheck{Key: "mdb:auth", Group: "mariadb", Where: "MariaDB", Title: "Đăng nhập database", Link: link}
	if m.DeniedLogins > 0 {
		c.Value = fmt.Sprintf("%d lần sai mật khẩu trong %d phút", m.DeniedLogins, m.WindowMin)
		c.Level = Info
		if m.DeniedLogins >= 20 {
			c.Level, c.Title = Warn, "Nhiều lần đăng nhập database sai"
			c.Detail = "MariaDB chỉ nghe trên 127.0.0.1, nên đây là một chương trình trên chính VPS: app cấu hình sai mật khẩu, hoặc một app bị chiếm đang dò mật khẩu."
			c.Hint = "Xem Nhật ký MariaDB và kiểm tra cấu hình kết nối của các project."
		}
	}
	if m.DeniedLogins == 0 && m.DeniedQueries > 0 {
		c.Value = fmt.Sprintf("%d lần bị từ chối vì thiếu quyền trong %d phút", m.DeniedQueries, m.WindowMin)
		c.Level, c.Title = Info, "Truy cập bị từ chối vì thiếu quyền"
		c.Detail = "User đã đăng nhập đúng nhưng đọc database hoặc bảng không được cấp quyền. Thường gặp khi dùng phpMyAdmin bằng user thường; không phải dò mật khẩu."
	}
	out = append(out, c)

	c = rpc.HealthCheck{Key: "mdb:slow", Group: "mariadb", Where: "MariaDB", Title: "Truy vấn chậm", Link: link}
	if m.SlowQueries > 0 {
		c.Level = Info
		c.Value = fmt.Sprintf("%d truy vấn chậm trong %d phút", m.SlowQueries, m.WindowMin)
		if m.SlowQueries >= 30 {
			c.Level, c.Title = Warn, "Nhiều truy vấn chậm"
			c.Detail = "Truy vấn chạy lâu làm app chậm và giữ kết nối lâu hơn."
			c.Hint = "Mở Nhật ký → Truy vấn chậm để xem câu lệnh; thường cần thêm index."
		}
	}
	out = append(out, c)

	if m.HasDatabases {
		c = rpc.HealthCheck{Key: "mdb:backup", Group: "mariadb", Where: "MariaDB", Title: "Sao lưu", Link: "/database"}
		lost := "Nếu ổ đĩa hỏng, VPS bị xóa hay dữ liệu bị ghi đè nhầm, sẽ không có gì để khôi phục."
		switch {
		case m.LastBackupAge < 0:
			c.Detail = lost
			c.Level, c.Title, c.Value = Warn, "Chưa có bản sao lưu nào", "chưa sao lưu"
			c.Hint = "Bấm Sao lưu trong trang Database; panel cũng tự sao lưu hằng ngày lúc ~3 giờ sáng."
		case m.LastBackupAge > 50:
			c.Level, c.Title, c.Detail = Warn, "Bản sao lưu đã cũ", lost
			c.Value = fmt.Sprintf("bản mới nhất cách đây %s", hours(m.LastBackupAge))
			c.Hint = "Kiểm tra sao lưu tự động trong trang Database (có thể ổ đĩa đầy hoặc MariaDB dừng lúc sao lưu)."
		default:
			c.Value = fmt.Sprintf("bản mới nhất cách đây %s", hours(math.Max(m.LastBackupAge, 0.02)))
		}
		out = append(out, c)
	}
	return out
}

func redisChecks(r Redis) []rpc.HealthCheck {
	link := "/apps/redis"
	if !r.Running {
		return nil
	}
	var out []rpc.HealthCheck
	c := rpc.HealthCheck{Key: "redis:mem", Group: "redis", Where: "Redis", Title: "Bộ nhớ Redis", Link: link}
	if r.MaxMB > 0 {
		pct := 100 * r.UsedMB / r.MaxMB
		c.Value = fmt.Sprintf("%.0f / %.0f MB (%.0f%%)", r.UsedMB, r.MaxMB, pct)
		full := r.Policy == "noeviction"
		switch {
		case full && pct >= 95:
			c.Level, c.Title = Crit, "Redis đầy: lệnh ghi bị từ chối"
			c.Detail = "Chính sách noeviction: khi đầy, Redis trả lỗi OOM cho mọi lệnh ghi."
		case full && pct >= 80:
			c.Level, c.Title = Warn, "Redis sắp đầy"
			c.Detail = "Chính sách noeviction: khi đầy, Redis sẽ từ chối lệnh ghi."
		case r.Evicted > 0:
			c.Level, c.Title = Info, "Redis đang xóa bớt khóa vì đầy"
			c.Value += fmt.Sprintf("; %d khóa bị xóa trong %d phút", r.Evicted, r.WindowMin)
			c.Detail = "Bình thường với cache; nếu app lưu dữ liệu cần giữ (session, hàng đợi) thì đang mất dữ liệu."
		}
		if c.Level == Warn || c.Level == Crit || r.Evicted > 0 {
			c.Hint = "Tăng \"Giới hạn bộ nhớ\" trong Cấu hình Redis, hoặc đặt thời hạn (TTL) cho khóa trong app."
		}
	}
	out = append(out, c)

	c = rpc.HealthCheck{Key: "redis:conns", Group: "redis", Where: "Redis", Title: "Kết nối", Link: link}
	if r.Rejected > 0 {
		c.Level, c.Title = Crit, "Redis từ chối kết nối"
		c.Value = fmt.Sprintf("%d kết nối bị từ chối trong %d phút", r.Rejected, r.WindowMin)
		c.Detail = "Đã chạm giới hạn số client (maxclients)."
		c.Hint = "Kiểm tra pool kết nối của app; app mở kết nối mà không đóng."
	}
	out = append(out, c)

	c = rpc.HealthCheck{Key: "redis:auth", Group: "redis", Where: "Redis", Title: "Xác thực", Link: link}
	if r.DeniedAuth > 0 {
		c.Level = Info
		c.Value = fmt.Sprintf("%d lần sai mật khẩu trong %d phút", r.DeniedAuth, r.WindowMin)
		if r.DeniedAuth >= 20 {
			c.Level, c.Title = Warn, "Nhiều lần sai mật khẩu Redis"
			c.Detail = "Redis chỉ nghe trên 127.0.0.1: một chương trình trên VPS dùng sai mật khẩu hoặc đang dò mật khẩu."
			c.Hint = "Kiểm tra cấu hình Redis của các project; đổi mật khẩu Redis nếu nghi bị lộ."
		}
	}
	out = append(out, c)

	c = rpc.HealthCheck{Key: "redis:persist", Group: "redis", Where: "Redis", Title: "Ghi dữ liệu xuống đĩa", Link: link}
	if (r.RDBStatus != "" && r.RDBStatus != "ok") || (r.AOFEnabled && r.AOFStatus != "" && r.AOFStatus != "ok") {
		c.Level, c.Title = Crit, "Redis không ghi được dữ liệu xuống đĩa"
		c.Value = "RDB: " + r.RDBStatus
		if r.AOFEnabled {
			c.Value += ", AOF: " + r.AOFStatus
		}
		c.Detail = "Thường do ổ đĩa đầy hoặc thiếu RAM để fork. Redis có thể từ chối lệnh ghi cho tới khi ghi được."
		c.Hint = "Kiểm tra dung lượng ổ đĩa và RAM; xem Nhật ký Redis."
	}
	out = append(out, c)
	return out
}

func securityChecks(s Security) []rpc.HealthCheck {
	var out []rpc.HealthCheck
	c := rpc.HealthCheck{Key: "sec:firewall", Group: "security", Where: "Firewall", Title: "Firewall đang bật", Link: "/security"}
	if !s.FirewallUp {
		c.Level, c.Title = Crit, "Firewall không hoạt động"
		c.Detail = "Mọi port đang nghe trên VPS có thể bị truy cập từ Internet."
		c.Hint = "Nạp lại tường lửa theo cấu hình đã lưu."
		c.Fix = &rpc.HealthFix{ID: FixFirewallApply, Command: "vpanel firewall apply",
			Confirm: "Nạp lại tường lửa theo cấu hình đã lưu trong panel: chỉ các port đã mở trong trang Bảo mật nhận kết nối từ Internet."}
	}
	out = append(out, c)

	c = rpc.HealthCheck{Key: "sec:panel", Group: "security", Where: "Đăng nhập panel", Title: "Không có dò mật khẩu", Link: "/security"}
	if s.PanelFails > 0 {
		c.Level = Info
		c.Title = "Có đăng nhập sai"
		c.Value = fmt.Sprintf("%d lần sai từ %d IP trong 10 phút", s.PanelFails, s.PanelFailIPs)
		if s.PanelFails >= 10 {
			c.Level, c.Title = Warn, "Panel đang bị dò mật khẩu"
			c.Detail = "Có người biết đường dẫn bí mật của panel và đang thử mật khẩu. IP thử sai nhiều sẽ bị chặn tự động; 2FA vẫn bảo vệ tài khoản."
			c.Hint = "Nếu không phải bạn: đổi đường dẫn bí mật (vpanel set-entrance) và cân nhắc chỉ cho phép IP của bạn."
		}
	}
	out = append(out, c)

	c = rpc.HealthCheck{Key: "sec:ssh", Group: "security", Where: "SSH", Title: "Không có dò mật khẩu", Link: "/security"}
	if s.SSHFails > 0 {
		c.Level = Info
		c.Title = "Có đăng nhập SSH sai"
		c.Value = fmt.Sprintf("%d kết nối thất bại từ %d IP trong 10 phút", s.SSHFails, s.SSHFailIPs)
		c.Detail = "Bot trên Internet quét SSH liên tục; IP thử sai nhiều sẽ bị chặn khỏi port SSH."
		if s.SSHPassword && s.SSHFails >= 20 {
			c.Level, c.Title = Warn, "SSH đang bị dò mật khẩu"
			c.Detail = "SSH đang cho phép đăng nhập bằng mật khẩu, nên dò mật khẩu có thể thành công nếu mật khẩu yếu."
			c.Hint = "Dùng SSH key rồi tắt đăng nhập bằng mật khẩu (PasswordAuthentication no)."
		}
	}
	out = append(out, c)

	if s.NewBans1h >= 5 {
		out = append(out, rpc.HealthCheck{Key: "sec:bans", Group: "security", Where: "Firewall", Level: Info,
			Title: "Nhiều IP bị chặn", Value: fmt.Sprintf("%d IP bị chặn trong 1 giờ qua", s.NewBans1h), Link: "/security",
			Detail: "Nhiều máy đang dò quét hoặc dò mật khẩu cùng lúc; firewall đã chặn chúng."})
	}
	return out
}

func maxLevel(a, b string) string {
	if Worse(a, b) {
		return a
	}
	return b
}
