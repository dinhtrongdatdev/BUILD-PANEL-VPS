package phprt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"vpanel/internal/rpc"
)

// Settings are a version's php.ini values the panel manages: OPcache,
// JIT and the realpath cache. Every website on the version shares them;
// each website has its own OPcache memory (its own php-fpm master).
type Settings struct {
	OpcacheMB     int
	InternedMB    int
	MaxFiles      int
	Validate      bool // check files for changes (off: fastest, reload after a deploy)
	RevalidateSec int
	JIT           bool
	JITBufferMB   int
	RealpathKB    int
}

// Defaults: OpcacheMB comes from the tuner (it depends on the RAM).
func Defaults(opcacheMB int) Settings {
	return Settings{OpcacheMB: opcacheMB, InternedMB: 16, MaxFiles: 20000, Validate: true, RevalidateSec: 2,
		JITBufferMB: 64, RealpathKB: 4096}
}

// IniPath is the panel's file for a version's php-fpm (read last, so its
// values win); CustomPath the administrator's extra lines, read just
// before it.
func IniPath(minor string) string {
	return path.Join(EtcDir, minor, "fpm", "conf.d", "99-vpanel.ini")
}
func CustomPath(minor string) string {
	return path.Join(EtcDir, minor, "fpm", "conf.d", "98-vpanel-custom.ini")
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// Params is the configuration form of a version. values are the stored
// overrides ("" = automatic).
func Params(minor string, auto Settings, values map[string]string, memMB int) []rpc.ConfigParam {
	p := func(key, label, help, unit string, lo, hi, a int) rpc.ConfigParam {
		return rpc.ConfigParam{Key: key, Label: label, Help: help, Type: "int", Unit: unit, Min: lo, Max: hi,
			Auto: strconv.Itoa(a), Value: values[key], Options: []string{}}
	}
	b := func(key, label, help string, a bool) rpc.ConfigParam {
		return rpc.ConfigParam{Key: key, Label: label, Help: help, Type: "bool", Options: []string{"on", "off"},
			Auto: onOff(a), Value: values[key]}
	}
	out := []rpc.ConfigParam{
		p("opcache_mb", "Bộ nhớ OPcache mỗi website", "Mã PHP đã biên dịch được giữ trong RAM. Mỗi website có vùng nhớ riêng (cách ly), chỉ phần thực dùng mới tốn RAM.", "MB", 16, max(16, min(1024, memMB/2)), auto.OpcacheMB),
		p("interned_mb", "Bộ nhớ chuỗi dùng chung (interned strings)", "Một phần của OPcache dành cho chuỗi lặp lại; 16 MB hợp với WordPress/Laravel.", "MB", 4, 256, auto.InternedMB),
		p("max_files", "Số file PHP tối đa trong OPcache", "Tăng nếu website có rất nhiều file (nhiều plugin, thư viện composer).", "", 1000, 1000000, auto.MaxFiles),
		b("validate", "Tự nhận file PHP thay đổi", "Tắt để chạy nhanh nhất: khi đó sau mỗi lần sửa code phải khởi động lại PHP của website.", auto.Validate),
		p("revalidate_sec", "Kiểm tra thay đổi mỗi", "Bao lâu OPcache xem lại file một lần (khi bật tự nhận thay đổi).", "giây", 0, 3600, auto.RevalidateSec),
		p("realpath_kb", "Bộ nhớ đệm đường dẫn (realpath cache)", "Giảm số lần hỏi hệ thống file khi include nhiều file.", "KB", 16, 65536, auto.RealpathKB),
	}
	if Newer(minor, "7.4") {
		out = append(out,
			b("jit", "JIT", "Biên dịch sang mã máy. Website thông thường lợi ít; hợp với tác vụ tính toán nặng.", auto.JIT),
			p("jit_buffer_mb", "Bộ nhớ JIT", "Dùng khi bật JIT.", "MB", 8, 512, auto.JITBufferMB))
	}
	return out
}

// ApplyValues resolves the form's values on top of the automatic settings.
func ApplyValues(minor string, auto Settings, values map[string]string, memMB int) (Settings, error) {
	s := auto
	ints := map[string]*int{"opcache_mb": &s.OpcacheMB, "interned_mb": &s.InternedMB, "max_files": &s.MaxFiles,
		"revalidate_sec": &s.RevalidateSec, "realpath_kb": &s.RealpathKB, "jit_buffer_mb": &s.JITBufferMB}
	bools := map[string]*bool{"validate": &s.Validate, "jit": &s.JIT}
	params := map[string]rpc.ConfigParam{}
	for _, p := range Params(minor, auto, nil, memMB) {
		params[p.Key] = p
	}
	for k, v := range values {
		p, ok := params[k]
		if !ok {
			return s, fmt.Errorf("tham số không hợp lệ: %q", k)
		}
		if v == "" {
			continue
		}
		if t, ok := ints[k]; ok {
			n, err := strconv.Atoi(v)
			if err != nil || n < p.Min || n > p.Max {
				return s, fmt.Errorf("%s phải từ %d đến %d", p.Label, p.Min, p.Max)
			}
			*t = n
		} else if t, ok := bools[k]; ok {
			switch v {
			case "on":
				*t = true
			case "off":
				*t = false
			default:
				return s, fmt.Errorf("%s phải là on hoặc off", p.Label)
			}
		}
	}
	if s.InternedMB >= s.OpcacheMB {
		return s, errors.New("bộ nhớ chuỗi dùng chung phải nhỏ hơn bộ nhớ OPcache")
	}
	return s, nil
}

// RenderINI is the panel's php.ini part for a version.
func RenderINI(minor string, s Settings) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("; Managed by VPanel (Ứng dụng → PHP %s). This file is rewritten.", minor)
	w("; Per-website limits (memory, upload, open_basedir, disabled functions) are in each website's php-fpm.conf.")
	w("expose_php = Off")
	w("allow_url_include = Off")
	w("cgi.fix_pathinfo = 0")
	w("realpath_cache_size = %dK", s.RealpathKB)
	w("realpath_cache_ttl = 600")
	w("session.use_strict_mode = 1")
	w("session.cookie_httponly = 1")
	w("session.cookie_samesite = Lax")
	w("opcache.enable = 1")
	w("opcache.enable_cli = 0")
	w("opcache.memory_consumption = %d", s.OpcacheMB)
	w("opcache.interned_strings_buffer = %d", s.InternedMB)
	w("opcache.max_accelerated_files = %d", s.MaxFiles)
	w("opcache.validate_timestamps = %d", map[bool]int{false: 0, true: 1}[s.Validate])
	w("opcache.revalidate_freq = %d", s.RevalidateSec)
	w("opcache.save_comments = 1")
	if Newer(minor, "7.4") {
		if s.JIT {
			w("opcache.jit = tracing")
			w("opcache.jit_buffer_size = %dM", s.JITBufferMB)
		} else {
			w("opcache.jit = off")
			w("opcache.jit_buffer_size = 0")
		}
	}
	return b.String()
}

// CustomHelp explains the extra configuration box.
const CustomHelp = "Thêm chỉ thị php.ini khác, mỗi dòng: ten = gia_tri (ví dụ: max_input_vars = 3000). " +
	"Áp dụng cho mọi website dùng phiên bản này. Extension bật/tắt ở mục Extension; open_basedir, " +
	"disable_functions và giới hạn từng website đặt trong cài đặt website."

var reIniLine = regexp.MustCompile(`^([A-Za-z0-9_.]{1,80})\s*=\s*("[^"\n]{0,500}"|[^"\n;]{0,500})$`)

var refusedIni = map[string]bool{
	"extension": true, "zend_extension": true, "open_basedir": true, "disable_functions": true,
	"disable_classes": true, "allow_url_include": true, "auto_prepend_file": true, "auto_append_file": true,
}

// ValidCustom checks the extra php.ini lines.
func ValidCustom(s string) error {
	if len(s) > 16<<10 {
		return errors.New("cấu hình bổ sung tối đa 16 KB")
	}
	for i, line := range strings.Split(s, "\n") {
		l := strings.TrimSpace(strings.TrimRight(line, "\r"))
		if l == "" || strings.HasPrefix(l, ";") || strings.HasPrefix(l, "#") {
			continue
		}
		m := reIniLine.FindStringSubmatch(l)
		if m == nil {
			return fmt.Errorf("dòng %d không hợp lệ (dạng đúng: ten = gia_tri)", i+1)
		}
		if refusedIni[strings.ToLower(m[1])] {
			return fmt.Errorf("dòng %d: %s do panel quản lý, không đặt ở đây được", i+1, m[1])
		}
	}
	return nil
}

const customHeader = "; Extra settings maintained in VPanel.\n"

// Custom returns a version's extra lines.
func Custom(minor string) string {
	b, err := os.ReadFile(CustomPath(minor))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(string(b), customHeader)
}

// Effective returns the panel's file as written.
func Effective(minor string) string {
	b, _ := os.ReadFile(IniPath(minor))
	return string(b)
}

// ApplyINI writes a version's files and checks them with php-fpm -t; on
// failure the previous files come back. The caller restarts the websites.
func (m *Manager) ApplyINI(ctx context.Context, minor string, s Settings, custom string, setCustom bool) error {
	if m.Dry {
		return nil
	}
	if !m.IsInstalled(minor) {
		return errors.New("PHP " + minor + " chưa được cài")
	}
	files := map[string]string{IniPath(minor): RenderINI(minor, s)}
	if setCustom {
		if err := ValidCustom(custom); err != nil {
			return err
		}
		files[CustomPath(minor)] = customHeader + strings.TrimSpace(custom) + "\n"
	}
	type old struct {
		data    []byte
		existed bool
	}
	prev := map[string]old{}
	for p, content := range files {
		b, err := os.ReadFile(p)
		prev[p] = old{b, err == nil}
		if err := writeAtomic(p, content, 0o644); err != nil {
			return err
		}
	}
	if _, err := m.run.Run(ctx, "php-fpm"+minor, "-t"); err != nil {
		for p, o := range prev {
			if o.existed {
				_ = writeAtomic(p, string(o.data), 0o644)
			} else {
				_ = os.Remove(p)
			}
		}
		return fmt.Errorf("PHP từ chối cấu hình: %w", err)
	}
	return nil
}

func writeAtomic(p, content string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".vpanel-tmp"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
