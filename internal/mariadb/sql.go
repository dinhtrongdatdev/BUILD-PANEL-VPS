// Package mariadb installs, hardens, tunes and manages MariaDB.
//
// Every statement goes through the mariadb client as the server's root
// account, over the unix socket (root authenticates by being root: no
// password exists anywhere). SQL is fed on standard input, never on the
// command line, so passwords do not appear in the process list. Names and
// passwords are restricted to character sets that need no escaping, and
// checked before they are put into a statement.
package mariadb

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	reDB   = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	reUser = regexp.MustCompile(`^[A-Za-z0-9_]{1,32}$`)
	// rePassword allows printable ASCII except the quote, backslash, backtick
	// and space, so a password can be placed in a quoted literal as is.
	rePassword = regexp.MustCompile("^[A-Za-z0-9!#$%&()*+,./:;<=>?@\\[\\]^_{|}~-]{12,64}$")
)

// systemDBs are never shown or touched.
var systemDBs = map[string]bool{
	"information_schema": true, "mysql": true, "performance_schema": true, "sys": true,
}

// systemUsers are never shown, changed or dropped.
var systemUsers = map[string]bool{
	"root": true, "mysql": true, "mariadb.sys": true, "PUBLIC": true, "": true, "debian-sys-maint": true,
}

// Hosts every panel-made account exists for. With skip-name-resolve a TCP
// connection from 127.0.0.1 does not match "localhost" (which means the
// unix socket), so both are needed for apps to connect either way.
var hosts = []string{"localhost", "127.0.0.1"}

// ValidDB checks a database name.
func ValidDB(name string) error {
	if !reDB.MatchString(name) {
		return errors.New("tên database chỉ gồm chữ, số và _ (tối đa 64 ký tự)")
	}
	if systemDBs[strings.ToLower(name)] {
		return errors.New("tên database này dành cho hệ thống")
	}
	return nil
}

// ValidUser checks an account name.
func ValidUser(name string) error {
	if !reUser.MatchString(name) {
		return errors.New("tên user chỉ gồm chữ, số và _ (tối đa 32 ký tự)")
	}
	if systemUsers[name] || strings.EqualFold(name, "root") {
		return errors.New("tên user này dành cho hệ thống")
	}
	return nil
}

// ValidPassword checks a password chosen by the administrator.
func ValidPassword(pw string) error {
	if !rePassword.MatchString(pw) {
		if utf8.RuneCountInString(pw) < 12 || len(pw) > 64 {
			return errors.New("mật khẩu phải dài 12-64 ký tự")
		}
		return errors.New("mật khẩu chỉ gồm chữ, số và ký hiệu (không dấu cách, không ' \" \\ `)")
	}
	kinds := 0
	for _, set := range []string{"abcdefghijklmnopqrstuvwxyz", "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "0123456789"} {
		if strings.ContainsAny(pw, set) {
			kinds++
		}
	}
	if kinds < 2 {
		return errors.New("mật khẩu quá đơn giản: hãy trộn chữ hoa, chữ thường và số")
	}
	return nil
}

// The builders below only accept values that passed the checks above; they
// panic otherwise, because reaching them with anything else is a bug.

func mustDB(n string) string {
	if !reDB.MatchString(n) {
		panic("mariadb: unchecked database name")
	}
	return "`" + n + "`"
}

func mustUser(u, host string) string {
	if !reUser.MatchString(u) || (host != "localhost" && host != "127.0.0.1") {
		panic("mariadb: unchecked user")
	}
	return "'" + u + "'@'" + host + "'"
}

func mustPassword(pw string) string {
	if !rePassword.MatchString(pw) {
		panic("mariadb: unchecked password")
	}
	return "'" + pw + "'"
}

// sqlCreate creates a database and, if user is not empty, an account with
// every right on that database only. newUser says whether the account must
// be created (else it exists and only gets the grant).
func sqlCreate(db, user, password string, newUser bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE DATABASE %s CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;\n", mustDB(db))
	if user == "" {
		return b.String()
	}
	for _, h := range hosts {
		if newUser {
			fmt.Fprintf(&b, "CREATE USER %s IDENTIFIED BY %s;\n", mustUser(user, h), mustPassword(password))
		}
		fmt.Fprintf(&b, "GRANT ALL PRIVILEGES ON %s.* TO %s;\n", mustDB(db), mustUser(user, h))
	}
	b.WriteString("FLUSH PRIVILEGES;\n")
	return b.String()
}

func sqlPassword(user, password string) string {
	var b strings.Builder
	for _, h := range hosts {
		fmt.Fprintf(&b, "ALTER USER IF EXISTS %s IDENTIFIED BY %s;\n", mustUser(user, h), mustPassword(password))
	}
	b.WriteString("FLUSH PRIVILEGES;\n")
	return b.String()
}

func sqlDrop(db string, users []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "DROP DATABASE IF EXISTS %s;\n", mustDB(db))
	for _, u := range users {
		for _, h := range hosts {
			fmt.Fprintf(&b, "DROP USER IF EXISTS %s;\n", mustUser(u, h))
		}
	}
	b.WriteString("FLUSH PRIVILEGES;\n")
	return b.String()
}

// sqlHarden is what mariadb-secure-installation does, without questions:
// no anonymous accounts, no test database, root only on this machine.
// Root keeps the packaging's default of authenticating through the unix
// socket, so no root password exists to leak.
func sqlHarden(hostname string) string {
	var b strings.Builder
	b.WriteString("DROP USER IF EXISTS ''@'localhost';\n")
	if reHost.MatchString(hostname) {
		fmt.Fprintf(&b, "DROP USER IF EXISTS ''@'%s';\n", hostname)
		fmt.Fprintf(&b, "DROP USER IF EXISTS 'root'@'%s';\n", hostname)
	}
	b.WriteString("DROP USER IF EXISTS 'root'@'%';\n")
	b.WriteString("DROP USER IF EXISTS 'root'@'127.0.0.1';\n")
	b.WriteString("DROP USER IF EXISTS 'root'@'::1';\n")
	b.WriteString("DROP DATABASE IF EXISTS test;\n")
	b.WriteString("DELETE FROM mysql.db WHERE Db='test' OR Db='test\\_%';\n")
	b.WriteString("FLUSH PRIVILEGES;\n")
	return b.String()
}

var reHost = regexp.MustCompile(`^[A-Za-z0-9.-]{1,64}$`)

// queries for the status page, as tab-separated rows.
const (
	sqlVersion   = "SELECT VERSION();\n"
	sqlSchemas   = "SELECT schema_name FROM information_schema.schemata;\n"
	sqlSizes     = "SELECT table_schema, COALESCE(SUM(data_length + index_length), 0), COUNT(*) FROM information_schema.tables GROUP BY table_schema;\n"
	sqlUsers     = "SELECT DISTINCT User FROM mysql.user;\n"
	sqlDBGrants  = "SELECT DISTINCT Db, User FROM mysql.db;\n"
	sqlUserExist = "SELECT COUNT(*) FROM mysql.user WHERE User = '%s';\n"
)

// rows splits mariadb --batch --skip-column-names output.
func rows(out string) [][]string {
	var res [][]string
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if line == "" {
			continue
		}
		res = append(res, strings.Split(line, "\t"))
	}
	return res
}

// unescapeGrantDB turns a mysql.db Db pattern back into a name ("my\_app"
// in a grant pattern is the database my_app).
func unescapeGrantDB(s string) string { return strings.ReplaceAll(s, `\_`, "_") }
