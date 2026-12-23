package mariadb

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/execx"
	"vpanel/internal/pkgs"
	"vpanel/internal/validate"
)

// What could make a slow query fast. The query is taken apart here and its
// columns are looked up in the database; it is never run, not even with
// EXPLAIN: its text comes from the applications' visitors.

// Advice for one slow query. Table and Columns: an index worth making.
// Note says in words why there is none.
type Advice struct {
	Table   string
	Columns []string
	Rows    int64 // of the table
	Note    string
}

// colUse is how a query uses the columns of one table.
type colUse struct {
	table  string // as written
	db     string
	eq     []string // compared with a value, "=" or IN
	join   []string // compared with another table's column
	rng    []string // <, >, BETWEEN, LIKE 'x%'
	order  []string
	hidden []string // inside a function, or LIKE '%x': no index helps
}

func addOnce(l *[]string, s string) {
	if !slices.ContainsFunc(*l, func(x string) bool { return strings.EqualFold(x, s) }) {
		*l = append(*l, s)
	}
}

type queryShape struct {
	tables []*colUse
	or     bool
	limit  bool
	where  bool
}

// takeApart reads a simple SELECT, UPDATE or DELETE; nil for anything it
// would only half understand (subqueries, UNION).
func takeApart(toks []token) *queryShape {
	if len(toks) == 0 || !toks[0].is("SELECT", "UPDATE", "DELETE") {
		return nil
	}
	n := 0
	for _, t := range toks {
		if t.is("SELECT") {
			n++
		}
		if t.is("UNION", "WITH", "INSERT") {
			return nil
		}
	}
	if n > 1 {
		return nil
	}
	q := &queryShape{}
	alias := map[string]*colUse{}
	at := func(i int) token {
		if i >= 0 && i < len(toks) {
			return toks[i]
		}
		return token{kind: tkOp}
	}
	// table reads "db.name AS alias" at i and returns what follows it.
	table := func(i int) int {
		if !at(i).name() {
			return i
		}
		u := &colUse{table: at(i).s}
		i++
		if at(i).op(".") && at(i+1).name() {
			u.db, u.table = u.table, at(i+1).s
			i += 2
		}
		alias[strings.ToLower(u.table)] = u
		if at(i).is("AS") {
			i++
		}
		if at(i).name() {
			alias[strings.ToLower(at(i).s)] = u
			i++
		}
		q.tables = append(q.tables, u)
		return i
	}
	// column reads "a.b" or "b" at i.
	column := func(i int) (u *colUse, col string, next int) {
		if !at(i).name() || at(i+1).op("(") {
			return nil, "", i + 1
		}
		col, next = at(i).s, i+1
		if at(next).op(".") && at(next+1).name() {
			u, col, next = alias[strings.ToLower(col)], at(next+1).s, next+2
			if at(next).op(".") && at(next+1).name() { // db.table.column
				u, col, next = alias[strings.ToLower(col)], at(next+1).s, next+2
			}
			return u, col, next
		}
		if len(q.tables) == 1 {
			u = q.tables[0]
		}
		return u, col, next
	}

	const (
		none = iota
		from
		cond
		order
	)
	part, start := none, 0
	if toks[0].is("UPDATE") {
		part, start = from, table(1)
	}
	var funcs []bool // for each open "(": is it a function's
	inFunc := func() bool { return slices.Contains(funcs, true) }
	for i := max(start, 1); i < len(toks); {
		t := toks[i]
		switch {
		case t.op("("):
			prev := at(i - 1)
			funcs = append(funcs, prev.kind == tkWord && !prev.is("AND", "OR", "ON", "WHERE", "IN", "NOT", "FROM", "JOIN", "BY", "HAVING", "USING", "VALUES"))
			i++
			continue
		case t.op(")"):
			if len(funcs) > 0 {
				funcs = funcs[:len(funcs)-1]
			}
			i++
			continue
		case len(funcs) == 0 || part == from:
			switch {
			case t.is("FROM") && part == none, t.is("JOIN", "STRAIGHT_JOIN"):
				part = from
				i = table(i + 1)
				continue
			case t.op(",") && part == from && len(funcs) == 0:
				i = table(i + 1)
				continue
			case t.is("SET"):
				part = none
			case t.is("ON"):
				part = cond
			case t.is("WHERE"):
				part, q.where = cond, true
			case t.is("ORDER") && at(i+1).is("BY"):
				part = order
				i += 2
				continue
			case t.is("GROUP", "HAVING", "FOR", "LOCK", "PROCEDURE", "RETURNING"):
				part = none
			case t.is("LIMIT"):
				part, q.limit = none, true
			}
		}
		if (t.is("OR", "XOR") || t.op("||")) && part == cond {
			q.or = true
		}
		if part == order && t.name() && !inFunc() {
			u, col, next := column(i)
			if u != nil && (at(next).op(",") || at(next).is("ASC", "DESC", "LIMIT", "FOR") || next >= len(toks) || at(next).op(";")) {
				if at(next).is("DESC") {
					col = "-" + col
				}
				u.order = append(u.order, col)
			} else if u != nil {
				u.order = append(u.order, "") // an expression: no index gives this order
			}
			i = next
			continue
		}
		if part == cond && t.name() {
			prev := at(i - 1)
			u, col, next := column(i)
			if u == nil {
				i = next
				continue
			}
			op := at(next)
			first := prev.is("WHERE", "AND", "ON", "OR") || prev.op("(") || prev.op("&&")
			switch {
			case inFunc():
				addOnce(&u.hidden, col)
			case !first:
				// The right side of "=", unless it goes on ("= b + 1").
				if prev.op("=") && len(q.tables) > 1 && !slices.Contains([]string{"+", "-", "*", "/", "%"}, op.s) {
					addOnce(&u.join, col)
				}
			case op.op("="), op.op("<=>"):
				v := at(next + 1)
				other, _, _ := column(next + 1)
				switch {
				case !v.name() || other == nil:
					addOnce(&u.eq, col)
				case other != u:
					addOnce(&u.join, col)
				}
			case op.is("IN"), op.is("IS") && !at(next+1).is("NOT"):
				addOnce(&u.eq, col)
			case op.op("<"), op.op(">"), op.op("<="), op.op(">="), op.is("BETWEEN"):
				addOnce(&u.rng, col)
			case op.is("LIKE"):
				if v := at(next + 1); v.kind == tkString && !strings.HasPrefix(v.s, "%") && !strings.HasPrefix(v.s, "_") {
					addOnce(&u.rng, col)
				} else {
					addOnce(&u.hidden, col)
				}
			}
			i = next
			continue
		}
		i++
	}
	return q
}

// tableInfo is what the database says about a table.
type tableInfo struct {
	name    string
	rows    int64
	view    bool
	bytes   map[string]int // of a column in an index; -1 = cannot be in one as a whole
	colName map[string]string
	indexes map[string][]string // columns of each index, lower case
}

func (t *tableInfo) usable(c string) bool {
	n, ok := t.bytes[strings.ToLower(c)]
	return ok && n >= 0
}

// starts reports whether an index begins with all of cols, in any order.
func (t *tableInfo) starts(cols []string) bool {
	for _, ix := range t.indexes {
		if len(ix) < len(cols) {
			continue
		}
		all := true
		for _, c := range cols {
			if !slices.Contains(ix[:len(cols)], strings.ToLower(c)) {
				all = false
			}
		}
		if all {
			return true
		}
	}
	return false
}

const (
	indexBytesMax = 3072 // InnoDB's limit for one index
	fewRows       = 1000 // reading less than this is fast without an index
)

func advise(q SlowQuery, info func(db, table string) *tableInfo) Advice {
	shape := takeApart(q.toks)
	wasteful := q.Examined >= fewRows && q.Examined >= 10*max(q.Sent, 1)
	switch {
	case q.Examined < fewRows:
		return Advice{Note: "Đọc ít dòng mà vẫn lâu: thường do chờ khóa, máy chủ đang quá tải, hoặc hàm chạy lâu trong truy vấn. Index không giúp được."}
	case !wasteful:
		return Advice{Note: fmt.Sprintf("Phần lớn các dòng đọc ra đều được trả về (khoảng %.0f dòng mỗi lần): nên phân trang bằng LIMIT hoặc chỉ lấy cột cần dùng.", q.Sent)}
	case shape == nil || len(shape.tables) == 0:
		return Advice{Note: "Truy vấn phức tạp (có truy vấn con hoặc UNION): panel không gợi ý index tự động, hãy xem bằng EXPLAIN trong phpMyAdmin."}
	}
	if shape.or {
		return Advice{Note: "Điều kiện có OR nên một index thường không đủ: thử tách thành nhiều truy vấn, hoặc xem bằng EXPLAIN trong phpMyAdmin."}
	}
	var best Advice
	covered, hidden := false, ""
	for _, u := range shape.tables {
		db := u.db
		if db == "" {
			db = q.DB
		}
		t := info(db, u.table)
		if t == nil || t.view {
			continue
		}
		cols := indexFor(u, t, len(shape.tables) == 1)
		if len(u.hidden) > 0 && hidden == "" {
			hidden = u.hidden[0]
		}
		if len(cols) == 0 {
			continue
		}
		if t.starts(cols) {
			covered = true
			continue
		}
		if t.rows >= fewRows && t.rows > best.Rows {
			best = Advice{Table: t.name, Columns: cols, Rows: t.rows}
		}
	}
	switch {
	case best.Table != "":
		// the index says it all
	case hidden != "":
		best.Note = "Cột " + validate.Clip(hidden, 64) + " nằm trong một hàm hoặc LIKE '%…' nên không dùng được index: so sánh thẳng với giá trị, hoặc dùng FULLTEXT để tìm chữ."
	case covered:
		best.Note = "Đã có index cho các cột của điều kiện mà vẫn đọc nhiều dòng: điều kiện chưa đủ hẹp, hãy thêm điều kiện hoặc lưu tạm kết quả."
	case !shape.where:
		best.Note = "Truy vấn không có WHERE nên phải đọc cả bảng: thêm điều kiện, hoặc lưu tạm kết quả (đệm API, Redis)."
	default:
		best.Note = "Không tìm được index phù hợp: hãy xem bằng EXPLAIN trong phpMyAdmin."
	}
	return best
}

// indexFor is the index one table of a query could use: the columns
// compared with "=" first, then the order wanted or one range.
func indexFor(u *colUse, t *tableInfo, alone bool) []string {
	var cols []string
	size := 0
	add := func(c string) bool {
		n, ok := t.bytes[strings.ToLower(c)]
		if !ok || n < 0 || size+n > indexBytesMax || len(cols) >= 4 {
			return false
		}
		if slices.ContainsFunc(cols, func(x string) bool { return strings.EqualFold(x, c) }) {
			return true
		}
		size += n
		cols = append(cols, t.colName[strings.ToLower(c)])
		return true
	}
	for i, c := range append(slices.Clone(u.eq), u.join...) {
		if i < 3 {
			add(c)
		}
	}
	if len(u.rng) > 0 {
		add(u.rng[0])
		return cols
	}
	if alone && len(u.order) > 0 && len(u.order) <= 2 && !slices.Contains(u.order, "") {
		down := strings.HasPrefix(u.order[0], "-")
		same := !slices.ContainsFunc(u.order, func(c string) bool { return strings.HasPrefix(c, "-") != down })
		for _, c := range u.order {
			if !same || !add(strings.TrimPrefix(c, "-")) {
				break
			}
		}
	}
	return cols
}

// ---- the database's side ----

var reIdent = regexp.MustCompile(`^[A-Za-z0-9_$-]{1,64}$`)

func hexText(s string) string { return "x'" + hex.EncodeToString([]byte(s)) + "'" }

var noIndexTypes = []string{"tinytext", "text", "mediumtext", "longtext", "tinyblob", "blob", "mediumblob", "longblob", "json",
	"geometry", "point", "linestring", "polygon", "multipoint", "multilinestring", "multipolygon", "geometrycollection", "vector"}

// tables looks up several tables of one database.
func (m *Manager) tables(ctx context.Context, db string, names []string) (map[string]*tableInfo, error) {
	var in []string
	for _, n := range names {
		if reIdent.MatchString(n) {
			in = append(in, hexText(n))
		}
	}
	if len(in) == 0 || !reIdent.MatchString(db) {
		return nil, nil
	}
	where := " WHERE TABLE_SCHEMA = " + hexText(db) + " AND TABLE_NAME IN (" + strings.Join(in, ",") + ")"
	out, err := m.exec(ctx, "SELECT 'T', TABLE_NAME, IFNULL(TABLE_ROWS, 0), TABLE_TYPE FROM information_schema.TABLES"+where+";\n"+
		"SELECT 'C', TABLE_NAME, COLUMN_NAME, DATA_TYPE, IFNULL(CHARACTER_OCTET_LENGTH, 0) FROM information_schema.COLUMNS"+where+";\n"+
		"SELECT 'I', TABLE_NAME, INDEX_NAME, COLUMN_NAME FROM information_schema.STATISTICS"+where+" ORDER BY TABLE_NAME, INDEX_NAME, SEQ_IN_INDEX;\n")
	if err != nil {
		return nil, err
	}
	return parseTables(rows(out)), nil
}

func parseTables(rs [][]string) map[string]*tableInfo {
	all := map[string]*tableInfo{}
	for _, r := range rs {
		if len(r) < 4 {
			continue
		}
		key := strings.ToLower(r[1])
		if r[0] == "T" {
			n, _ := strconv.ParseInt(r[2], 10, 64)
			all[key] = &tableInfo{name: r[1], rows: n, view: r[3] != "BASE TABLE", bytes: map[string]int{}, colName: map[string]string{}, indexes: map[string][]string{}}
			continue
		}
		t := all[key]
		if t == nil {
			continue
		}
		switch {
		case r[0] == "C" && len(r) >= 5:
			n, _ := strconv.Atoi(r[4])
			c := strings.ToLower(r[2])
			switch {
			case slices.Contains(noIndexTypes, strings.ToLower(r[3])) || !reIdent.MatchString(r[2]):
				n = -1
			case n == 0:
				n = 8
			}
			t.bytes[c], t.colName[c] = n, r[2]
		case r[0] == "I":
			t.indexes[r[2]] = append(t.indexes[r[2]], strings.ToLower(r[3]))
		}
	}
	return all
}

// SlowReport is the slow queries since a time, with advice for each.
type SlowReport struct {
	Queries  []SlowQuery
	Advice   []Advice // one for each query
	On       bool     // slow queries are being logged
	LimitSec float64  // from how long on
	Total    int      // kinds of query, also those not listed
}

// Slow reads the slow query log and looks up what would help the costliest
// queries.
func (m *Manager) Slow(ctx context.Context, since time.Time, limit int) (*SlowReport, error) {
	if err := m.ready(ctx); err != nil {
		return nil, err
	}
	out, err := m.exec(ctx, "SELECT @@global.slow_query_log, @@global.long_query_time;\n")
	if err != nil {
		return nil, err
	}
	r := &SlowReport{}
	if rs := rows(out); len(rs) > 0 && len(rs[0]) == 2 {
		r.On = rs[0][0] == "1"
		r.LimitSec, _ = strconv.ParseFloat(rs[0][1], 64)
	}
	all, err := SlowLogs(since)
	if err != nil {
		return nil, err
	}
	r.Total = len(all)
	r.Queries = all[:min(len(all), limit)]
	want := map[string][]string{}
	for _, q := range r.Queries {
		if s := takeApart(q.toks); s != nil {
			for _, u := range s.tables {
				db := u.db
				if db == "" {
					db = q.DB
				}
				want[db] = append(want[db], u.table)
			}
		}
	}
	found := map[string]map[string]*tableInfo{}
	for db, names := range want {
		slices.Sort(names)
		if t, err := m.tables(ctx, db, slices.Compact(names)); err == nil {
			found[db] = t
		}
	}
	for _, q := range r.Queries {
		r.Advice = append(r.Advice, advise(q, func(db, table string) *tableInfo { return found[db][strings.ToLower(table)] }))
	}
	return r, nil
}

// AddIndex makes an index on a table while the application goes on reading
// and writing it. It returns the index's name.
func (m *Manager) AddIndex(ctx context.Context, log pkgs.Log, db, table string, cols []string) (string, error) {
	if err := m.ready(ctx); err != nil {
		return "", err
	}
	if ValidDB(db) != nil || !reIdent.MatchString(table) || len(cols) == 0 || len(cols) > 4 {
		return "", errors.New("bảng hoặc cột không hợp lệ")
	}
	found, err := m.tables(ctx, db, []string{table})
	if err != nil {
		return "", err
	}
	t := found[strings.ToLower(table)]
	if t == nil || t.view {
		return "", fmt.Errorf("không có bảng %s trong database %s", table, db)
	}
	var quoted []string
	for _, c := range cols {
		if !reIdent.MatchString(c) || !t.usable(c) {
			return "", fmt.Errorf("cột %s không có trong bảng %s hoặc không đặt index được", validate.Clip(c, 64), table)
		}
		quoted = append(quoted, "`"+t.colName[strings.ToLower(c)]+"`")
	}
	if t.starts(cols) {
		return "", errors.New("bảng đã có index bắt đầu bằng các cột này")
	}
	name := "vp_" + strings.ToLower(strings.Join(cols, "_"))
	name = strings.TrimRight(name[:min(len(name), 60)], "_-")
	for i := 2; ; i++ {
		if _, taken := t.indexes[name]; !taken {
			break
		}
		name = fmt.Sprintf("%s_%d", strings.TrimSuffix(name, "_"+strconv.Itoa(i-1)), i)
	}
	log.Printf("Tạo index %s trên %s.%s (%s), bảng có khoảng %d dòng", name, db, t.name, strings.Join(cols, ", "), t.rows)
	log.Printf("Website vẫn đọc và ghi bảng này được trong lúc tạo")
	// Waits at most half a minute for a transaction that holds the table:
	// everybody else would wait behind it.
	sql := fmt.Sprintf("SET SESSION lock_wait_timeout = 30;\nALTER TABLE `%s`.`%s` ADD INDEX `%s` (%s), ALGORITHM=INPLACE, LOCK=NONE;\n",
		db, t.name, name, strings.Join(quoted, ", "))
	_, err = m.run.RunInput(ctx, sql, "mariadb", "--protocol=socket", "--socket="+Socket, "--batch", "--default-character-set=utf8mb4")
	var ee *execx.ExitError
	if errors.As(err, &ee) {
		return "", fmt.Errorf("MariaDB báo lỗi: %s", strings.TrimSpace(ee.Stderr))
	}
	if err != nil {
		return "", err
	}
	log.Printf("Xong. Muốn bỏ index này: ALTER TABLE `%s`.`%s` DROP INDEX `%s`;", db, t.name, name)
	return name, nil
}
