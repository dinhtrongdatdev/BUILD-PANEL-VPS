package mariadb

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"

	"vpanel/internal/rpc"
	"vpanel/internal/tuner"
)

// ConfPath is the panel's drop-in. Files in mariadb.conf.d are read in name
// order, so 99- comes last and wins.
const ConfPath = "/etc/mysql/mariadb.conf.d/99-vpanel.cnf"

// CustomPath holds the administrator's extra settings. It is read before
// the panel's file, so the form's values and the security settings win.
const CustomPath = "/etc/mysql/mariadb.conf.d/90-vpanel-custom.cnf"

// FilesPriv is the only directory LOAD DATA / SELECT INTO OUTFILE may use.
const FilesPriv = "/var/lib/mysql-files"

// SlowLog is where slow queries are written.
const SlowLog = "/var/log/mysql/mariadb-slow.log"

// DropInPath hardens the service unit. Applied with the configuration, so a
// setting the server cannot live with is rolled back the same way.
const DropInPath = "/etc/systemd/system/mariadb.service.d/50-vpanel.conf"

// DropIn takes away what a database server never needs. The package's unit
// already runs it as mysql with ProtectSystem=full and ProtectHome.
// MemoryDenyWriteExecute is left out: REGEXP uses PCRE's JIT.
// OOMScoreAdjust: when memory runs out, the kernel kills the projects
// (+300) before the database.
const DropIn = `# Managed by VPanel.
[Service]
OOMScoreAdjust=-300
NoNewPrivileges=yes
PrivateTmp=yes
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictSUIDSGID=yes
RestrictRealtime=yes
RestrictNamespaces=yes
LockPersonality=yes
`

// Options is everything the panel writes into its drop-in.
type Options struct {
	tuner.MariaDB
	SlowLog     bool
	LongQueryMS int
	WaitTimeout int
	MaxPacketMB int
}

// DefaultOptions are the automatic values for this VPS.
func DefaultOptions(t tuner.MariaDB) Options {
	return Options{MariaDB: t, SlowLog: true, LongQueryMS: 1000, WaitTimeout: 3600, MaxPacketMB: 64}
}

// RenderConfig produces the drop-in: security settings first, then sizes.
// Every value is an integer or a fixed word.
func RenderConfig(o Options) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	onoff := func(v bool) string {
		if v {
			return "ON"
		}
		return "OFF"
	}
	w("# Managed by VPanel. Change it in the panel; this file is rewritten.")
	w("[mysqld]")
	w("# --- security ---")
	w("# Only this machine can connect: TCP on loopback, plus the unix socket.")
	w("bind-address = 127.0.0.1")
	w("skip-name-resolve")
	w("local-infile = 0")
	w("secure-file-priv = %s", FilesPriv)
	w("# Never lock out 127.0.0.1 (every client) after broken handshakes.")
	w("max_connect_errors = 1000000")
	w("")
	w("# --- character set ---")
	w("character-set-server = utf8mb4")
	w("collation-server = utf8mb4_unicode_ci")
	w("")
	w("# --- sized for this VPS ---")
	w("innodb_buffer_pool_size = %dM", o.BufferPoolMB)
	w("innodb_log_file_size = %dM", o.LogFileMB)
	w("innodb_io_capacity = %d", o.IOCapacity)
	w("innodb_io_capacity_max = %d", o.IOCapacityMax)
	w("max_connections = %d", o.MaxConnections)
	w("tmp_table_size = %dM", o.TmpTableMB)
	w("max_heap_table_size = %dM", o.TmpTableMB)
	w("table_open_cache = %d", o.TableOpenCache)
	w("thread_cache_size = %d", o.ThreadCacheSize)
	w("performance_schema = %s", onoff(o.PerformanceSchema))
	w("max_allowed_packet = %dM", o.MaxPacketMB)
	w("wait_timeout = %d", o.WaitTimeout)
	w("")
	w("# --- slow queries ---")
	w("slow_query_log = %s", onoff(o.SlowLog))
	w("slow_query_log_file = %s", SlowLog)
	w("long_query_time = %s", strconv.FormatFloat(float64(o.LongQueryMS)/1000, 'f', -1, 64))
	w("log_slow_verbosity = query_plan")
	return b.String()
}

// TuningOf extracts what the status page shows.
func TuningOf(t tuner.MariaDB) (pool, logf, conns, tmp int) {
	return t.BufferPoolMB, t.LogFileMB, t.MaxConnections, t.TmpTableMB
}

// param is one setting of the configuration form.
type param struct {
	key, label, help, unit string
	isBool                 bool
	min, max               int
	get                    func(*Options) int
	set                    func(*Options, int)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func params(memMB int) []param {
	return []param{
		{key: "buffer_pool_mb", label: "InnoDB buffer pool", unit: "MB", min: 32, max: max(64, memMB*8/10),
			help: "Bộ nhớ đệm dữ liệu và chỉ mục, quan trọng nhất cho tốc độ. Không nên vượt quá ~70% RAM khi còn app khác chạy.",
			get:  func(o *Options) int { return o.BufferPoolMB }, set: func(o *Options, v int) { o.BufferPoolMB = v }},
		{key: "log_file_mb", label: "InnoDB log file", unit: "MB", min: 16, max: 8192,
			help: "Nhật ký ghi của InnoDB; lớn hơn thì ghi nhanh hơn nhưng khôi phục sau sự cố lâu hơn.",
			get:  func(o *Options) int { return o.LogFileMB }, set: func(o *Options, v int) { o.LogFileMB = v }},
		{key: "max_connections", label: "Số kết nối tối đa", min: 10, max: 5000,
			help: "Mỗi kết nối tốn RAM. Khi app báo \"Too many connections\" mới cần tăng.",
			get:  func(o *Options) int { return o.MaxConnections }, set: func(o *Options, v int) { o.MaxConnections = v }},
		{key: "tmp_table_mb", label: "Bảng tạm trong RAM", unit: "MB", min: 1, max: 2048,
			help: "Giới hạn cho bảng tạm của truy vấn (GROUP BY, ORDER BY…) trước khi phải ghi ra đĩa.",
			get:  func(o *Options) int { return o.TmpTableMB }, set: func(o *Options, v int) { o.TmpTableMB = v }},
		{key: "table_open_cache", label: "Bộ đệm bảng đang mở", min: 100, max: 100000,
			help: "Số bảng được giữ mở sẵn.",
			get:  func(o *Options) int { return o.TableOpenCache }, set: func(o *Options, v int) { o.TableOpenCache = v }},
		{key: "thread_cache_size", label: "Bộ đệm luồng", min: 0, max: 1000,
			help: "Số luồng giữ lại để tái dùng cho kết nối mới.",
			get:  func(o *Options) int { return o.ThreadCacheSize }, set: func(o *Options, v int) { o.ThreadCacheSize = v }},
		{key: "io_capacity", label: "Tốc độ ghi nền (IOPS)", min: 100, max: 100000,
			help: "Số thao tác ghi/giây InnoDB dùng cho việc nền. SSD: 1000-4000; HDD: 100-400.",
			get:  func(o *Options) int { return o.IOCapacity }, set: func(o *Options, v int) { o.IOCapacity, o.IOCapacityMax = v, v*2 }},
		{key: "max_packet_mb", label: "Gói tin tối đa", unit: "MB", min: 1, max: 1024,
			help: "Kích thước lớn nhất của một câu lệnh hay một dòng dữ liệu (ảnh, file lưu trong DB…).",
			get:  func(o *Options) int { return o.MaxPacketMB }, set: func(o *Options, v int) { o.MaxPacketMB = v }},
		{key: "wait_timeout", label: "Đóng kết nối rảnh sau", unit: "giây", min: 10, max: 86400,
			help: "Kết nối không làm gì quá thời gian này bị đóng, để kết nối bị bỏ quên không chiếm chỗ.",
			get:  func(o *Options) int { return o.WaitTimeout }, set: func(o *Options, v int) { o.WaitTimeout = v }},
		{key: "performance_schema", label: "Performance schema", isBool: true,
			help: "Thu thập số liệu hiệu năng chi tiết; tốn khoảng 100-400 MB RAM.",
			get:  func(o *Options) int { return b2i(o.PerformanceSchema) }, set: func(o *Options, v int) { o.PerformanceSchema = v == 1 }},
		{key: "slow_query_log", label: "Ghi truy vấn chậm", isBool: true,
			help: "Ghi lại truy vấn chạy lâu hơn ngưỡng bên dưới, xem ở tab Truy vấn chậm.",
			get:  func(o *Options) int { return b2i(o.SlowLog) }, set: func(o *Options, v int) { o.SlowLog = v == 1 }},
		{key: "long_query_ms", label: "Ngưỡng truy vấn chậm", unit: "ms", min: 0, max: 3600000,
			help: "Truy vấn chạy lâu hơn mức này được coi là chậm (1000 ms = 1 giây). Hạ xuống 200 để tìm truy vấn cần tối ưu; quá thấp thì nhật ký lớn nhanh.",
			get:  func(o *Options) int { return o.LongQueryMS }, set: func(o *Options, v int) { o.LongQueryMS = v }},
	}
}

func fmtParam(p param, v int) string {
	if p.isBool {
		if v == 1 {
			return "on"
		}
		return "off"
	}
	return strconv.Itoa(v)
}

// renamed reads settings saved when the slow query limit was in seconds.
func renamed(overrides map[string]string) map[string]string {
	sec, ok := overrides["long_query_time"]
	if !ok {
		return overrides
	}
	o := maps.Clone(overrides)
	delete(o, "long_query_time")
	if n, err := strconv.Atoi(sec); err == nil && n >= 0 && n <= 3600 && o["long_query_ms"] == "" {
		o["long_query_ms"] = strconv.Itoa(n * 1000)
	}
	return o
}

// Apply overrides to the automatic options. Unknown keys and invalid values
// are errors; "" means automatic.
func ApplyOverrides(auto Options, overrides map[string]string, memMB int) (Options, error) {
	o := auto
	overrides = renamed(overrides)
	known := map[string]param{}
	for _, p := range params(memMB) {
		known[p.key] = p
	}
	for k, v := range overrides {
		p, ok := known[k]
		if !ok {
			return o, fmt.Errorf("tham số không hợp lệ: %q", k)
		}
		if v == "" {
			continue
		}
		if p.isBool {
			switch v {
			case "on":
				p.set(&o, 1)
			case "off":
				p.set(&o, 0)
			default:
				return o, fmt.Errorf("%s: chỉ nhận on hoặc off", p.label)
			}
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < p.min || n > p.max {
			return o, fmt.Errorf("%s phải từ %d đến %d %s", p.label, p.min, p.max, p.unit)
		}
		p.set(&o, n)
	}
	return o, nil
}

// Params describes the form: automatic values and current overrides.
func Params(auto Options, overrides map[string]string, memMB int) []rpc.ConfigParam {
	out := []rpc.ConfigParam{}
	overrides = renamed(overrides)
	for _, p := range params(memMB) {
		cp := rpc.ConfigParam{Key: p.key, Label: p.label, Help: p.help, Unit: p.unit, Min: p.min, Max: p.max,
			Auto: fmtParam(p, p.get(&auto)), Value: overrides[p.key], Options: []string{}}
		if p.isBool {
			cp.Type, cp.Options = "bool", []string{"on", "off"}
		} else {
			cp.Type = "int"
		}
		out = append(out, cp)
	}
	return out
}

var (
	reSection = regexp.MustCompile(`^\[[A-Za-z0-9_-]{1,40}\]$`)
	reSetting = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}(\s*=\s*[^\x00-\x1f\x7f]{0,1000})?$`)
)

// ValidCustom checks the administrator's extra configuration: sections,
// key = value lines and comments only. Include directives are refused:
// they would read files the panel does not show.
func ValidCustom(s string) error {
	if len(s) > 64<<10 {
		return errors.New("cấu hình bổ sung tối đa 64 KB")
	}
	for i, line := range strings.Split(s, "\n") {
		l := strings.TrimSpace(strings.TrimRight(line, "\r"))
		switch {
		case l == "", strings.HasPrefix(l, "#"), strings.HasPrefix(l, ";"), reSection.MatchString(l):
		case strings.HasPrefix(l, "!"):
			return fmt.Errorf("dòng %d: không cho phép !include", i+1)
		case !reSetting.MatchString(l):
			return fmt.Errorf("dòng %d không hợp lệ: %q (dạng đúng: ten_bien = gia_tri)", i+1, clipLine(l))
		}
	}
	return nil
}

func clipLine(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}

// CustomHelp explains the extra configuration box.
const CustomHelp = "Thêm thiết lập MariaDB khác (mỗi dòng ten_bien = gia_tri, trong mục [mysqld]). " +
	"Các tham số trong form ở trên và thiết lập bảo mật của panel luôn được ưu tiên hơn file này."
