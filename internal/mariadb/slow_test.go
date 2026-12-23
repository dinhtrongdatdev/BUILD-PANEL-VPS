package mariadb

import (
	"slices"
	"strings"
	"testing"
)

const slowSample = `/usr/sbin/mariadbd, Version: 11.8.2-MariaDB-ubu2404-log (mariadb.org binary distribution). started with:
Tcp port: 3306  Unix socket: /run/mysqld/mysqld.sock
Time		    Id Command	Argument
# Time: 261223 10:11:12
# User@Host: shop[shop] @ localhost [127.0.0.1]
# Thread_id: 12  Schema: shop  QC_hit: No
# Query_time: 2.500000  Lock_time: 0.000100  Rows_sent: 1  Rows_examined: 90000
# Rows_affected: 0  Bytes_sent: 60
# Full_scan: Yes  Full_join: No  Tmp_table: No  Tmp_table_on_disk: No
use shop;
SET timestamp=1000;
SELECT * FROM orders WHERE email = 'a@b.vn'
  AND status IN (1,2,3) /* page 1 */ LIMIT 1;
# User@Host: shop[shop] @ localhost [127.0.0.1]
# Thread_id: 13  Schema: shop  QC_hit: No
# Query_time: 1.500000  Lock_time: 0.000100  Rows_sent: 3  Rows_examined: 70000
SET timestamp=1010;
select * from orders where email = 'it''s \'me\'' and status in (4) limit 9;
# Time: 261223 10:12:12
# User@Host: root[root] @ localhost []
# Thread_id: 14  Schema: shop  QC_hit: No
# Query_time: 30.0  Lock_time: 0.0  Rows_sent: 500000  Rows_examined: 500000
SET timestamp=1020;
SELECT /*!40001 SQL_NO_CACHE */ * FROM ` + "`orders`" + `;
# User@Host: shop[shop] @ localhost [127.0.0.1]
# Thread_id: 15  Schema: shop  QC_hit: No
# Query_time: 9.0  Lock_time: 0.0  Rows_sent: 0  Rows_examined: 0
SET timestamp=1021;
INSERT INTO log (a,b) VALUES (1,'x'),(2,'y'),(3,'z');
# User@Host: shop[shop] @ localhost [127.0.0.1]
# Thread_id: 15  Schema: shop  QC_hit: No
# Query_time: 4.0  Lock_time: 0.0  Rows_sent: 0  Rows_examined: 0
SET timestamp=1022;
# administrator command: Quit;
# User@Host: old[old] @ localhost [127.0.0.1]
# Thread_id: 1  Schema: shop  QC_hit: No
# Query_time: 99.0  Lock_time: 0.0  Rows_sent: 0  Rows_examined: 0
SET timestamp=10;
SELECT 1;
`

func TestSlowLog(t *testing.T) {
	g := newSlowGroups(500)
	if err := g.read(strings.NewReader(slowSample)); err != nil {
		t.Fatal(err)
	}
	got := g.list()
	if len(got) != 3 {
		for _, q := range got {
			t.Logf("%d %q", q.Count, q.Text)
		}
		t.Fatalf("%d kinds of query", len(got))
	}
	if got[0].Text != "INSERT INTO log(a, b) VALUES (?…)" && !strings.HasPrefix(got[0].Text, "INSERT INTO log") {
		t.Errorf("%q", got[0].Text)
	}
	if strings.Count(got[0].Text, "?") != 1 {
		t.Errorf("rows of an INSERT are one: %q", got[0].Text)
	}
	for _, q := range got {
		for _, private := range []string{"a@b.vn", "it's", "me", "page"} {
			if strings.Contains(q.Text, private) {
				t.Errorf("a value is shown: %q", q.Text)
			}
		}
	}
	// A query longer than any limit does not stop the reading.
	long := strings.Replace(slowSample, "'a@b.vn'", "'"+strings.Repeat("x", 3<<20)+"'", 1)
	g = newSlowGroups(500)
	if err := g.read(strings.NewReader(long)); err != nil || len(g.by) < 3 {
		t.Errorf("%d %v", len(g.by), err)
	}
}

func TestFingerprint(t *testing.T) {
	same := [][]string{
		{"SELECT * FROM t WHERE id IN (1,2,3)", "SELECT * FROM t WHERE id IN (4,5)", "SELECT *  FROM t -- hi\n WHERE id IN ( 7 , 8,9,10 );"},
		{"INSERT INTO t VALUES (1,2),(3,4)", "INSERT INTO t VALUES (1,2),(3,4),(5,6),(7,8)"},
		{`SELECT a FROM t WHERE b = "x"`, `SELECT a FROM t WHERE b = 'y'`, `SELECT a FROM t WHERE b = 5`},
	}
	for _, l := range same {
		for _, s := range l[1:] {
			if a, b := fingerprint(lex(l[0])), fingerprint(lex(s)); a != b {
				t.Errorf("%q\n%q", a, b)
			}
		}
	}
	if got := fingerprint(lex("SELECT COUNT(*), a.b FROM t a WHERE x=1 AND y > 'é'")); got != "SELECT COUNT(*), a.b FROM t a WHERE x = ? AND y > ?" {
		t.Error(got)
	}
	for _, broken := range []string{"SELECT 'never closed", "SELECT `x", "/* open", "'\\", "SELECT \\", ""} {
		fingerprint(lex(broken))
		takeApart(lex(broken))
	}
}

func TestAdvice(t *testing.T) {
	tables := parseTables([][]string{
		{"T", "orders", "500000", "BASE TABLE"}, {"T", "users", "20000", "BASE TABLE"}, {"T", "tiny", "10", "BASE TABLE"}, {"T", "v", "0", "VIEW"},
		{"C", "orders", "id", "bigint", "0"}, {"C", "orders", "Email", "varchar", "1020"}, {"C", "orders", "user_id", "int", "0"}, {"C", "orders", "status", "tinyint", "0"},
		{"C", "orders", "created_at", "datetime", "0"}, {"C", "orders", "note", "text", "65535"}, {"C", "orders", "big", "varchar", "4000"},
		{"C", "users", "id", "int", "0"}, {"C", "users", "city", "varchar", "400"}, {"C", "tiny", "a", "int", "0"}, {"C", "v", "a", "int", "0"},
		{"I", "orders", "PRIMARY", "id"}, {"I", "users", "PRIMARY", "id"}, {"I", "orders", "by_status", "status"},
	})
	for _, x := range []struct {
		sql, table, cols, note string
	}{
		{"SELECT * FROM orders WHERE email = 'x'", "orders", "Email", ""},
		{"SELECT * FROM `shop`.`orders` AS o WHERE o.`user_id` = 5 AND o.created_at > '2026-01-01'", "orders", "user_id,created_at", ""},
		{"SELECT * FROM orders WHERE user_id = 5 ORDER BY created_at DESC LIMIT 10", "orders", "user_id,created_at", ""},
		{"SELECT * FROM orders WHERE user_id = 5 ORDER BY created_at DESC, id ASC LIMIT 10", "orders", "user_id", ""},
		{"SELECT * FROM orders ORDER BY created_at LIMIT 10", "orders", "created_at", ""},
		{"SELECT * FROM orders o JOIN users u ON u.id = o.user_id WHERE u.id = 7", "orders", "user_id", ""},
		{"SELECT o.* FROM users u, orders o WHERE o.user_id = u.id AND u.city = 'HN'", "orders", "user_id", ""},
		{"UPDATE orders SET status = 2 WHERE email = 'x'", "orders", "Email", ""},
		{"DELETE FROM orders WHERE created_at < '2020-01-01'", "orders", "created_at", ""},
		{"SELECT * FROM orders WHERE status = 1 AND user_id IN (1,2)", "orders", "status,user_id", ""},
		{"SELECT * FROM orders WHERE email LIKE 'abc%'", "orders", "Email", ""},
		{"SELECT * FROM orders USE INDEX (a, b) WHERE user_id = 1", "orders", "user_id", ""},
		// No index, and why.
		{"SELECT * FROM orders WHERE status = 1", "", "", "Đã có index"},
		{"SELECT * FROM orders WHERE email LIKE '%abc%'", "", "", "LIKE '%…'"},
		{"SELECT * FROM orders WHERE DATE(created_at) = '2026-01-01'", "", "", "trong một hàm"},
		{"SELECT * FROM orders WHERE email = 'x' OR user_id = 5", "", "", "OR"},
		{"SELECT * FROM orders WHERE user_id IN (SELECT id FROM users)", "", "", "phức tạp"},
		{"SELECT * FROM orders WHERE note = 'x'", "", "", "Không tìm được"},
		{"SELECT * FROM orders WHERE big = 'x'", "", "", "Không tìm được"},
		{"SELECT * FROM orders WHERE nope = 1", "", "", "Không tìm được"},
		{"SELECT * FROM tiny WHERE a = 1", "", "", "Không tìm được"},
		{"SELECT * FROM v WHERE a = 1", "", "", "Không tìm được"},
		{"SELECT COUNT(*) FROM orders", "", "", "không có WHERE"},
		{"SELECT * FROM orders WHERE user_id + 1 = 5", "", "", "Không tìm được"},
		{"SELECT * FROM orders WHERE user_id != 5", "", "", "Không tìm được"},
	} {
		q := SlowQuery{DB: "shop", Examined: 90000, Sent: 3, toks: lex(x.sql)}
		a := advise(q, func(db, table string) *tableInfo {
			if db != "shop" {
				return nil
			}
			return tables[strings.ToLower(table)]
		})
		if a.Table != x.table || strings.Join(a.Columns, ",") != x.cols || !strings.Contains(a.Note, x.note) || (a.Note == "") != (a.Table != "") {
			t.Errorf("%s\n  got %q %v: %s", x.sql, a.Table, a.Columns, a.Note)
		}
	}
	none := func(string, string) *tableInfo { return nil }
	if a := advise(SlowQuery{Examined: 5}, none); !strings.Contains(a.Note, "chờ khóa") {
		t.Error(a.Note)
	}
	if a := advise(SlowQuery{Examined: 50000, Sent: 40000}, none); !strings.Contains(a.Note, "LIMIT") {
		t.Error(a.Note)
	}
	if !tables["orders"].starts([]string{"STATUS"}) || tables["orders"].starts([]string{"user_id"}) {
		t.Error("starts")
	}
}

func TestSlowLimitInMilliseconds(t *testing.T) {
	o, err := ApplyOverrides(Options{LongQueryMS: 1000}, map[string]string{"long_query_time": "3"}, 1024)
	if err != nil || o.LongQueryMS != 3000 {
		t.Fatalf("a limit saved in seconds: %+v %v", o, err)
	}
	o, err = ApplyOverrides(o, map[string]string{"long_query_ms": "250"}, 1024)
	if err != nil || !strings.Contains(RenderConfig(o), "long_query_time = 0.25\n") {
		t.Errorf("%v\n%s", err, RenderConfig(o))
	}
	if !slices.ContainsFunc(strings.Split(RenderConfig(o), "\n"), func(l string) bool { return l == "log_slow_verbosity = query_plan" }) {
		t.Error("no query plan in the log")
	}
}
