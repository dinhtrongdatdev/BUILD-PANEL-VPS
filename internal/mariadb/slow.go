package mariadb

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The slow query log, put together: queries that differ only in their
// values are one, and the ones that cost the server the most time come
// first. The log's text is written by the applications (and, inside values,
// by their visitors): it is read here and never run.

// SlowQuery is one kind of query.
type SlowQuery struct {
	ID       string
	DB       string
	Text     string // values replaced by "?"
	Count    int
	TotalSec float64
	MaxSec   float64
	Examined float64 // rows read, on average
	Sent     float64 // rows returned, on average
	FullScan bool    // read a whole table at least once
	Last     int64

	toks []token // of the last one seen, for advice
}

const (
	slowReadMax  = 48 << 20 // of each log file, from its end
	slowTextMax  = 32 << 10 // of one query
	slowShownMax = 1500     // of the text shown
)

var (
	reSlowTimes = regexp.MustCompile(`Query_time: ([0-9.]+)\s+Lock_time: [0-9.]+\s+Rows_sent: ([0-9]+)\s+Rows_examined: ([0-9]+)`)
	reSlowDB    = regexp.MustCompile(`Schema: (\S+)`)
	reSlowStamp = regexp.MustCompile(`^SET timestamp=([0-9]+)(?:\.[0-9]+)?;$`)
	reSlowUse   = regexp.MustCompile("^use `?([^`;]+)`?;$")
)

type slowEntry struct {
	db             string
	secs           float64
	sent, examined float64
	full           bool
	at             int64
	text           strings.Builder
	timed          bool
}

// SlowLogs reads the log and the one before it (yesterday's).
func SlowLogs(since time.Time) ([]SlowQuery, error) {
	g := newSlowGroups(since.Unix())
	for _, p := range []string{SlowLog + ".1", SlowLog} {
		f, err := os.Open(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if fi, err := f.Stat(); err == nil && fi.ModTime().Before(since) {
			f.Close()
			continue
		} else if err == nil && fi.Size() > slowReadMax {
			_, _ = f.Seek(-slowReadMax, io.SeekEnd)
		}
		err = g.read(f)
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	return g.list(), nil
}

type slowGroups struct {
	since int64
	by    map[string]*SlowQuery
}

func newSlowGroups(since int64) *slowGroups {
	return &slowGroups{since: since, by: map[string]*SlowQuery{}}
}

func (g *slowGroups) read(r io.Reader) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var e *slowEntry
	done := func() {
		if e != nil {
			g.add(e)
		}
		e = nil
	}
	head := false // still in the "# …" lines of an entry
	for {
		line, more, err := br.ReadLine()
		if err != nil {
			done()
			if err == io.EOF {
				return nil
			}
			return err
		}
		l := string(line)
		for more { // the rest of a very long line
			var rest []byte
			if rest, more, err = br.ReadLine(); err != nil {
				break
			}
			if len(l) < slowTextMax {
				l += string(rest)
			}
		}
		switch {
		case strings.HasPrefix(l, "# User@Host: "):
			done()
			e, head = &slowEntry{}, true
			continue
		case strings.HasPrefix(l, "# Time: "), strings.Contains(l, "mariadbd, Version: ") && strings.HasPrefix(l, "/"):
			done()
			continue
		case e == nil:
			continue
		case head && strings.HasPrefix(l, "# "):
			if m := reSlowDB.FindStringSubmatch(l); m != nil && e.db == "" {
				e.db = m[1]
			}
			if m := reSlowTimes.FindStringSubmatch(l); m != nil {
				e.secs, _ = strconv.ParseFloat(m[1], 64)
				e.sent, _ = strconv.ParseFloat(m[2], 64)
				e.examined, _ = strconv.ParseFloat(m[3], 64)
				e.timed = true
			}
			if strings.Contains(l, "Full_scan: Yes") || strings.Contains(l, "Full_join: Yes") {
				e.full = true
			}
			continue
		}
		head = false
		if e.text.Len() == 0 {
			if m := reSlowUse.FindStringSubmatch(l); m != nil {
				e.db = m[1]
				continue
			}
			if m := reSlowStamp.FindStringSubmatch(l); m != nil {
				e.at, _ = strconv.ParseInt(m[1], 10, 64)
				continue
			}
		}
		if e.text.Len() < slowTextMax {
			e.text.WriteString(l)
			e.text.WriteByte('\n')
		}
	}
}

func (g *slowGroups) add(e *slowEntry) {
	text := strings.TrimSpace(e.text.String())
	if !e.timed || e.at < g.since || text == "" || strings.HasPrefix(text, "# administrator command") ||
		strings.Contains(text, "/*!40001 SQL_NO_CACHE */") { // the panel's own backups
		return
	}
	toks := lex(text)
	shape := fingerprint(toks)
	if shape == "" {
		return
	}
	h := sha256.Sum256([]byte(e.db + "\x00" + shape))
	id := hex.EncodeToString(h[:8])
	q := g.by[id]
	if q == nil {
		if len(g.by) >= 5000 {
			return
		}
		q = &SlowQuery{ID: id, DB: e.db, Text: clipText(shape, slowShownMax)}
		g.by[id] = q
	}
	q.Count++
	q.TotalSec += e.secs
	q.MaxSec = max(q.MaxSec, e.secs)
	q.Examined += (e.examined - q.Examined) / float64(q.Count)
	q.Sent += (e.sent - q.Sent) / float64(q.Count)
	q.FullScan = q.FullScan || e.full
	if e.at >= q.Last {
		q.Last, q.toks = e.at, toks
	}
}

func (g *slowGroups) list() []SlowQuery {
	out := make([]SlowQuery, 0, len(g.by))
	for _, q := range g.by {
		out = append(out, *q)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalSec != out[j].TotalSec {
			return out[i].TotalSec > out[j].TotalSec
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// ---- SQL, as far as it is needed ----

type tokenKind byte

const (
	tkWord   tokenKind = iota // a name or keyword
	tkQuoted                  // `name`
	tkString                  // 'text', "text"
	tkNumber
	tkOp // everything else, one operator or sign
)

type token struct {
	kind tokenKind
	s    string
}

// is compares a keyword.
func (t token) is(words ...string) bool {
	if t.kind != tkWord {
		return false
	}
	for _, w := range words {
		if strings.EqualFold(t.s, w) {
			return true
		}
	}
	return false
}

func (t token) op(s string) bool { return t.kind == tkOp && t.s == s }

// name: may be the name of a table or column.
func (t token) name() bool {
	return t.kind == tkQuoted || t.kind == tkWord && !reserved[strings.ToUpper(t.s)]
}

func (t token) value() bool { return t.kind == tkString || t.kind == tkNumber || t.op("?") }

var reserved = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`SELECT FROM WHERE AND OR XOR NOT IN IS NULL LIKE BETWEEN ON USING JOIN LEFT RIGHT INNER OUTER CROSS
		NATURAL STRAIGHT_JOIN GROUP ORDER BY HAVING LIMIT OFFSET ASC DESC UNION ALL DISTINCT AS SET UPDATE DELETE INSERT INTO VALUES EXISTS CASE WHEN
		THEN ELSE END INTERVAL DIV MOD REGEXP RLIKE FORCE USE IGNORE INDEX KEY FOR LOCK TRUE FALSE PARTITION WITH WINDOW PROCEDURE RETURNING COLLATE BINARY`) {
		m[w] = true
	}
	return m
}()

func wordByte(c byte) bool {
	return c == '_' || c == '$' || c == '@' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func lex(s string) []token {
	var out []token
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '#', c == '-' && strings.HasPrefix(s[i:], "-- "), c == '-' && strings.HasPrefix(s[i:], "--\n"):
			if n := strings.IndexByte(s[i:], '\n'); n >= 0 {
				i += n
			} else {
				i = len(s)
			}
		case c == '/' && strings.HasPrefix(s[i:], "/*"):
			if n := strings.Index(s[i+2:], "*/"); n >= 0 {
				i += n + 4
			} else {
				i = len(s)
			}
		case c == '\'' || c == '"' || c == '`':
			j := i + 1
			for j < len(s) {
				if s[j] == '\\' && c != '`' {
					j += 2
					continue
				}
				if s[j] == c {
					if j+1 < len(s) && s[j+1] == c {
						j += 2
						continue
					}
					break
				}
				j++
			}
			j = min(j, len(s))
			k := tkString
			if c == '`' {
				k = tkQuoted
			}
			out = append(out, token{k, s[i+1 : j]})
			i = min(j+1, len(s))
		case c >= '0' && c <= '9':
			j := i
			for j < len(s) && (wordByte(s[j]) || s[j] == '.') {
				j++
			}
			out = append(out, token{tkNumber, s[i:j]})
			i = j
		case wordByte(c):
			j := i
			for j < len(s) && wordByte(s[j]) {
				j++
			}
			out = append(out, token{tkWord, s[i:j]})
			i = j
		default:
			n := 1
			for _, op := range []string{"<=>", "<=", ">=", "<>", "!=", ":=", "||", "&&"} {
				if strings.HasPrefix(s[i:], op) {
					n = len(op)
					break
				}
			}
			out = append(out, token{tkOp, s[i : i+n]})
			i += n
		}
	}
	return out
}

// fingerprint writes a query with its values left out; lists of values are
// one, however long.
func fingerprint(toks []token) string {
	var parts []string
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		s := t.s
		switch t.kind {
		case tkString, tkNumber:
			s = "?"
		case tkQuoted:
			s = "`" + s + "`"
		}
		if t.op(";") && i == len(toks)-1 {
			break
		}
		// "( ? , ? , ? )" and "(…) , (…)" become "(…)".
		if s == "?" && len(parts) >= 2 && parts[len(parts)-1] == "," && (parts[len(parts)-2] == "?" || parts[len(parts)-2] == "?…") {
			parts = parts[:len(parts)-1]
			parts[len(parts)-1] = "?…"
			continue
		}
		parts = append(parts, s)
		if n := len(parts); s == ")" && n >= 7 && parts[n-3] == "(" && parts[n-4] == "," && parts[n-5] == ")" && parts[n-7] == "(" &&
			parts[n-2] == parts[n-6] && strings.HasPrefix(parts[n-2], "?") {
			parts = parts[:n-4]
		}
	}
	var b strings.Builder
	for i, p := range parts {
		if i > 0 && p != "," && p != ")" && p != "." && parts[i-1] != "(" && parts[i-1] != "." &&
			!(p == "(" && isFunc(parts[i-1])) {
			b.WriteByte(' ')
		}
		b.WriteString(p)
	}
	return b.String()
}

func isFunc(s string) bool {
	return len(s) > 0 && wordByte(s[0]) && !reserved[strings.ToUpper(s)]
}
