package phprt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Ext is a PHP extension the panel can switch on and off.
type Ext struct {
	// Module is the extension's ini name (mods-available/<Module>.ini).
	Module string
	Label  string
	// Pkg is the package suffix (php8.3-<Pkg>); "common" for the ones in
	// phpX.Y-common.
	Pkg string
	// Base: installed with the version.
	Base bool
}

// Extensions, in the order they are shown.
var Extensions = []Ext{
	{"opcache", "OPcache: lưu mã đã biên dịch trong RAM", "opcache", true},
	{"mysqli", "MySQL/MariaDB (mysqli)", "mysql", true},
	{"pdo_mysql", "MySQL/MariaDB (PDO)", "mysql", true},
	{"curl", "cURL: gọi HTTP ra ngoài", "curl", true},
	{"gd", "GD: xử lý ảnh", "gd", true},
	{"imagick", "Imagick: xử lý ảnh bằng ImageMagick", "imagick", false},
	{"intl", "Intl: ngôn ngữ, định dạng số/ngày", "intl", true},
	{"mbstring", "mbstring: chuỗi Unicode", "mbstring", true},
	{"zip", "Zip", "zip", true},
	{"xml", "XML (dom, simplexml, xmlreader/writer)", "xml", true},
	{"bcmath", "BCMath: số lớn chính xác", "bcmath", true},
	{"exif", "EXIF: đọc thông tin ảnh", "common", true},
	{"fileinfo", "Fileinfo: nhận dạng loại file", "common", true},
	{"sodium", "Sodium: mã hóa", "common", true},
	{"redis", "Redis", "redis", false},
	{"igbinary", "igbinary: tuần tự hóa nhanh", "igbinary", false},
	{"apcu", "APCu: bộ nhớ đệm dữ liệu trong RAM", "apcu", false},
	{"memcached", "Memcached", "memcached", false},
	{"soap", "SOAP", "soap", false},
	{"gmp", "GMP: số học số lớn", "gmp", false},
	{"pdo_sqlite", "SQLite (PDO)", "sqlite3", false},
	{"sqlite3", "SQLite", "sqlite3", false},
	{"pgsql", "PostgreSQL", "pgsql", false},
	{"pdo_pgsql", "PostgreSQL (PDO)", "pgsql", false},
	{"ldap", "LDAP", "ldap", false},
}

// FindExt returns the extension with that module name.
func FindExt(module string) (Ext, bool) {
	for _, e := range Extensions {
		if e.Module == module {
			return e, true
		}
	}
	return Ext{}, false
}

// Builtin: compiled into PHP itself, always on (OPcache from 8.5).
func Builtin(minor, module string) bool {
	return module == "opcache" && !Newer("8.5", minor)
}

// Package is the package that brings an extension, or "" when it is built
// in.
func Package(minor, module string) string {
	e, ok := FindExt(module)
	if !ok || Builtin(minor, module) {
		return ""
	}
	return "php" + minor + "-" + e.Pkg
}

// BasePackages are installed with a version.
func BasePackages(minor string) []string {
	p := []string{"php" + minor + "-fpm", "php" + minor + "-cli", "php" + minor + "-common", "php" + minor + "-readline"}
	if minor == "7.4" {
		p = append(p, "php7.4-json")
	}
	seen := map[string]bool{}
	for _, e := range Extensions {
		pk := Package(minor, e.Module)
		if e.Base && pk != "" && !seen[pk] && e.Pkg != "common" {
			seen[pk] = true
			p = append(p, pk)
		}
	}
	return p
}

// ExtState is an extension's state for one version.
type ExtState struct {
	Ext
	Installed bool // its ini file is there (the package is installed)
	Enabled   bool // loaded by php-fpm
	Builtin   bool
	Package   string
}

func modsAvailable(minor, module string) string {
	return filepath.Join(EtcDir, minor, "mods-available", module+".ini")
}

// enabledIn reports whether a module is loaded by a SAPI (a NN-module.ini
// link in its conf.d).
func enabledIn(minor, sapi, module string) bool {
	m, _ := filepath.Glob(filepath.Join(EtcDir, minor, sapi, "conf.d", "*-"+module+".ini"))
	return len(m) > 0
}

// ExtStates lists the extensions of a version.
func (m *Manager) ExtStates(minor string) []ExtState {
	out := make([]ExtState, 0, len(Extensions))
	for _, e := range Extensions {
		s := ExtState{Ext: e, Builtin: Builtin(minor, e.Module), Package: Package(minor, e.Module)}
		if s.Builtin {
			s.Installed, s.Enabled = true, true
		} else if !m.Dry {
			_, err := os.Stat(modsAvailable(minor, e.Module))
			s.Installed = err == nil
			s.Enabled = s.Installed && enabledIn(minor, "fpm", e.Module)
		}
		out = append(out, s)
	}
	return out
}

// SetExt switches an extension on (installing its package first if needed)
// or off, for php-fpm and the command line alike. The caller restarts the
// websites on that version.
func (m *Manager) SetExt(ctx context.Context, log Log, minor, module string, on bool) error {
	if !m.IsInstalled(minor) {
		return errors.New("PHP " + minor + " chưa được cài")
	}
	if _, ok := FindExt(module); !ok {
		return errors.New("extension không hợp lệ")
	}
	if Builtin(minor, module) {
		return errors.New(module + " được dựng sẵn trong PHP " + minor + ", không tắt được")
	}
	if on {
		if _, err := os.Stat(modsAvailable(minor, module)); err != nil {
			pk := Package(minor, module)
			if err := m.pk.Update(ctx, log); err != nil {
				return err
			}
			if !m.pk.Candidate(ctx, pk) {
				return errors.New("kho không có gói " + pk)
			}
			if err := m.pk.Install(ctx, log, pk); err != nil {
				return err
			}
			// Installing a package may bring the shared service back.
			m.stopShared(ctx, log, minor)
		}
		log.Printf("$ phpenmod -v %s %s", minor, module)
		_, err := m.run.Run(ctx, "phpenmod", "-v", minor, "-s", "ALL", module)
		return err
	}
	if dep := dependents(minor, module); len(dep) > 0 {
		return errors.New("không tắt được " + module + ": " + strings.Join(dep, ", ") + " cần nó, hãy tắt các extension đó trước")
	}
	log.Printf("$ phpdismod -v %s %s", minor, module)
	_, err := m.run.Run(ctx, "phpdismod", "-v", minor, "-s", "ALL", module)
	return err
}

// requires: extensions that load only with another one.
var requires = map[string][]string{
	"pdo_mysql":  {"mysqlnd"},
	"mysqli":     {"mysqlnd"},
	"redis":      {"igbinary"},
	"memcached":  {"igbinary"},
	"pdo_sqlite": {},
}

// dependents are the enabled extensions that need module.
func dependents(minor, module string) []string {
	var out []string
	for ext, req := range requires {
		for _, r := range req {
			if r == module && enabledIn(minor, "fpm", ext) {
				out = append(out, ext)
			}
		}
	}
	return out
}
