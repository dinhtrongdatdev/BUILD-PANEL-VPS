package mariadb

import (
	"strings"
	"testing"

	"vpanel/internal/tuner"
)

func TestValidation(t *testing.T) {
	for _, ok := range []string{"shop", "shop_db", "A1", strings.Repeat("a", 64)} {
		if ValidDB(ok) != nil {
			t.Errorf("ValidDB(%q) rejected", ok)
		}
	}
	for _, bad := range []string{"", "mysql", "MySQL", "information_schema", "sys", "a-b", "a b", "a`b", "a;DROP", strings.Repeat("a", 65), "a'b"} {
		if ValidDB(bad) == nil {
			t.Errorf("ValidDB(%q) accepted", bad)
		}
	}
	for _, bad := range []string{"", "root", "ROOT", "mysql", "a.b", "a'b", "a@b", strings.Repeat("u", 33)} {
		if ValidUser(bad) == nil {
			t.Errorf("ValidUser(%q) accepted", bad)
		}
	}
	for _, ok := range []string{"Abcdef123456", "p@ss.W0rd!x/y"} {
		if err := ValidPassword(ok); err != nil {
			t.Errorf("ValidPassword(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"short1A", "aaaaaaaaaaaaaa", "has space 123A", "quote'123456A", `back\slash123A`, "back`tick123A", `dq"uote123456A`, strings.Repeat("a1", 40)} {
		if ValidPassword(bad) == nil {
			t.Errorf("ValidPassword(%q) accepted", bad)
		}
	}
}

func TestSQLBuilders(t *testing.T) {
	sql := sqlCreate("shop", "shop_app", "Abcdef123456", true)
	for _, want := range []string{
		"CREATE DATABASE `shop` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;",
		"CREATE USER 'shop_app'@'localhost' IDENTIFIED BY 'Abcdef123456';",
		"CREATE USER 'shop_app'@'127.0.0.1' IDENTIFIED BY 'Abcdef123456';",
		"GRANT ALL PRIVILEGES ON `shop`.* TO 'shop_app'@'localhost';",
		"GRANT ALL PRIVILEGES ON `shop`.* TO 'shop_app'@'127.0.0.1';",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("create is missing %q:\n%s", want, sql)
		}
	}
	if strings.Contains(sqlCreate("shop", "shop_app", "Abcdef123456", false), "CREATE USER") {
		t.Error("an existing user was re-created")
	}
	if strings.Contains(sqlCreate("shop", "", "", false), "USER") {
		t.Error("a user was made although none was asked for")
	}
	if s := sqlDrop("shop", []string{"shop_app"}); !strings.Contains(s, "DROP USER IF EXISTS 'shop_app'@'127.0.0.1';") || !strings.Contains(s, "DROP DATABASE IF EXISTS `shop`;") {
		t.Errorf("drop:\n%s", s)
	}
	if s := sqlPassword("u", "Abcdef123456"); strings.Count(s, "ALTER USER IF EXISTS") != 2 {
		t.Errorf("password:\n%s", s)
	}
	h := sqlHarden("vps-1")
	for _, want := range []string{"DROP USER IF EXISTS ''@'localhost';", "DROP USER IF EXISTS 'root'@'%';", "DROP DATABASE IF EXISTS test;", "DROP USER IF EXISTS ''@'vps-1';"} {
		if !strings.Contains(h, want) {
			t.Errorf("harden is missing %q", want)
		}
	}
	if strings.Contains(sqlHarden("x'; DROP DATABASE mysql; --"), "DROP DATABASE mysql") {
		t.Error("hostname injected into SQL")
	}
	// Unchecked values must never be turned into SQL.
	for name, f := range map[string]func(){
		"db":       func() { sqlCreate("a`b", "", "", false) },
		"user":     func() { sqlPassword("a'b", "Abcdef123456") },
		"password": func() { sqlPassword("u", "x' OR '1") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("unchecked %s reached SQL", name)
				}
			}()
			f()
		}()
	}
}

func TestRenderConfig(t *testing.T) {
	plan := tuner.Compute(tuner.Hardware{Cores: 4, MemTotalMB: 7941, DiskTotalGB: 58, DiskFreeGB: 50}, tuner.ProfileBalanced)
	c := RenderConfig(DefaultOptions(plan.MariaDB))
	for _, want := range []string{
		"bind-address = 127.0.0.1", "skip-name-resolve", "local-infile = 0", "secure-file-priv = /var/lib/mysql-files",
		"character-set-server = utf8mb4", "innodb_buffer_pool_size = ", "max_connections = ", "performance_schema = ",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("config is missing %q", want)
		}
	}
	// Variables removed or deprecated in MariaDB 12 must not appear.
	for _, gone := range []string{"innodb_buffer_pool_instances", "innodb_flush_method", "query_cache"} {
		if strings.Contains(c, gone) {
			t.Errorf("config sets %s", gone)
		}
	}
}

func TestStatusParsingHelpers(t *testing.T) {
	r := rows("shop\t1024\t3\nblog\t0\t0\n")
	if len(r) != 2 || r[0][1] != "1024" || r[1][0] != "blog" {
		t.Fatalf("rows: %v", r)
	}
	if unescapeGrantDB(`my\_app`) != "my_app" {
		t.Error("grant pattern")
	}
	for _, ok := range []string{"shop_20261207-030000.sql.gz", "shop_20261207-030000_auto.sql.gz"} {
		if !ValidBackupID(ok) {
			t.Errorf("backup id %q rejected", ok)
		}
	}
	for _, bad := range []string{"", "../x.sql.gz", "shop.sql", "a/b_20261207-030000.sql.gz", "shop_2026-12-07.sql.gz"} {
		if ValidBackupID(bad) {
			t.Errorf("backup id %q accepted", bad)
		}
	}
}

func TestSeries(t *testing.T) {
	for in, want := range map[string]string{
		"1:12.3.4+maria~ubu2404":      "12.3",
		"1:11.8.9+maria~ubu2604":      "11.8",
		"1:10.11.19-0ubuntu0.24.04.1": "10.11",
		"12.3":                        "12.3",
		"":                            "",
	} {
		if got := SeriesOf(in); got != want {
			t.Errorf("SeriesOf(%q) = %q, want %q", in, got, want)
		}
	}
	if !seriesLess("10.11", "11.4") || !seriesLess("11.4", "11.8") || !seriesLess("11.8", "12.3") || seriesLess("12.3", "11.8") || seriesLess("12.3", "12.3") {
		t.Error("seriesLess")
	}
	if !ValidSeries("12.3") || ValidSeries("13.1") || ValidSeries("12.3; rm -rf /") || ValidSeries("") {
		t.Error("ValidSeries")
	}
	if Series[0] != Version {
		t.Error("the default must be the newest series")
	}
}

func TestOverridesAndCustom(t *testing.T) {
	auto := DefaultOptions(tuner.Compute(tuner.Hardware{Cores: 4, MemTotalMB: 7941}, tuner.ProfileBalanced).MariaDB)
	o, err := ApplyOverrides(auto, map[string]string{"max_connections": "300", "performance_schema": "on", "slow_query_log": "off", "buffer_pool_mb": ""}, 7941)
	if err != nil || o.MaxConnections != 300 || !o.PerformanceSchema || o.SlowLog || o.BufferPoolMB != auto.BufferPoolMB {
		t.Fatalf("overrides: %+v %v", o, err)
	}
	c := RenderConfig(o)
	if !strings.Contains(c, "max_connections = 300") || !strings.Contains(c, "slow_query_log = OFF") || !strings.Contains(c, "bind-address = 127.0.0.1") {
		t.Fatalf("rendered:\n%s", c)
	}
	for name, bad := range map[string]map[string]string{
		"unknown key":          {"bind_address": "0.0.0.0"},
		"out of range":         {"max_connections": "999999"},
		"not a number":         {"buffer_pool_mb": "1G; DROP"},
		"bad bool":             {"slow_query_log": "yes"},
		"pool larger than RAM": {"buffer_pool_mb": "8000"},
	} {
		if _, err := ApplyOverrides(auto, bad, 7941); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	ps := Params(auto, map[string]string{"max_connections": "300"}, 7941)
	found := false
	for _, p := range ps {
		if p.Key == "max_connections" {
			found = p.Value == "300" && p.Auto != "" && p.Type == "int"
		}
	}
	if !found || len(ps) < 10 {
		t.Fatalf("params: %+v", ps)
	}
	if err := ValidCustom("[mysqld]\n# comment\nquery_cache_type = 0\nskip-log-bin\ninnodb_flush_log_at_trx_commit=2\n"); err != nil {
		t.Fatalf("valid custom refused: %v", err)
	}
	for _, bad := range []string{"!include /etc/shadow", "!includedir /tmp", "key = value\x00", "bad line with spaces", strings.Repeat("a", 70<<10)} {
		if ValidCustom(bad) == nil {
			t.Errorf("custom %q accepted", clipLine(bad))
		}
	}
}
