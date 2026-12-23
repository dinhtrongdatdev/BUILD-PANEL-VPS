package redisd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Looking at the keys in Redis and deleting some of them. Nothing here
// holds Redis up: keys are walked with SCAN and freed with UNLINK, for a
// limited time.

const (
	KeysShown   = 100 // of a search
	KeysAtOnce  = 500 // deleted by name in one request
	MatchMax    = 200
	keyLenMax   = 16 << 10
	itemsShown  = 100      // of a list, hash…
	itemShown   = 2 << 10  // bytes of one of them
	textShown   = 64 << 10 // bytes of a string
	measuredMax = 20000    // keys whose memory is asked for in Overview
	scanStep    = 1000
	dbsMax      = 64
)

// Access is as whom Redis is asked, and the keys that may be touched:
// only those that start with Prefix ("" = all).
type Access struct {
	User     string // "" = the default user
	Password string // "" = none
	Prefix   string
}

// Admin sees everything.
func (s Settings) Admin(prefix string) Access {
	a := Access{Prefix: prefix}
	if s.PasswordEnabled {
		a.Password = s.Password
	}
	return a
}

// Access is a project's: Redis itself keeps it to its own keys.
func (u User) Access() Access { return Access{User: u.Name, Password: u.Password, Prefix: u.Prefix} }

// ValidPrefix checks the prefix of a website's keys.
func ValidPrefix(p string) error {
	if !rePrefix.MatchString(p) {
		return errors.New("tiền tố khóa chỉ gồm chữ, số và : _ . - (tối đa 64 ký tự)")
	}
	return nil
}

// Key is one key. Name is its bytes, which need not be text.
type Key struct {
	DB    int
	Name  string
	Type  string
	TTL   int64 // seconds; -1 = never expires
	Bytes int64 // in memory
}

// ---- the connection ----

type conn struct {
	c   net.Conn
	r   *bufio.Reader
	ctx context.Context
	db  int
}

type nilReply struct{}

func (m *Manager) dial(ctx context.Context, a Access) (*conn, error) {
	addr := m.addr
	if addr == "" {
		addr = Addr
	}
	nc, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, errors.New("Redis đang không chạy")
	}
	c := &conn{c: nc, r: bufio.NewReaderSize(nc, 64<<10), ctx: ctx}
	if a.Password != "" {
		args := []string{"AUTH", a.Password}
		if a.User != "" {
			args = []string{"AUTH", a.User, a.Password}
		}
		if _, err := c.do(args...); err != nil {
			nc.Close()
			return nil, errors.New("Redis từ chối mật khẩu của panel")
		}
	}
	return c, nil
}

func (c *conn) close() { c.c.Close() }

// pipe sends several commands at once. A command Redis refuses has its
// error in place of a reply.
func (c *conn) pipe(clip int, cmds ...[]string) ([]any, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	_ = c.c.SetDeadline(time.Now().Add(10 * time.Second))
	var b strings.Builder
	for _, a := range cmds {
		fmt.Fprintf(&b, "*%d\r\n", len(a))
		for _, x := range a {
			fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(x), x)
		}
	}
	if _, err := io.WriteString(c.c, b.String()); err != nil {
		return nil, err
	}
	out := make([]any, len(cmds))
	for i := range out {
		v, err := c.reply(clip, 0)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (c *conn) do(args ...string) (any, error) {
	out, err := c.pipe(0, args)
	if err != nil {
		return nil, err
	}
	if e, ok := out[0].(error); ok {
		return nil, e
	}
	return out[0], nil
}

// reply reads one answer (RESP2). Of a text longer than clip only its
// beginning is kept (0 = all of it, up to 64 MB).
func (c *conn) reply(clip, depth int) (any, error) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" || depth > 8 {
		return nil, errors.New("phản hồi của Redis không hợp lệ")
	}
	rest := line[1:]
	switch line[0] {
	case '+':
		return rest, nil
	case '-':
		return errors.New(rest), nil
	case ':':
		return strconv.ParseInt(rest, 10, 64)
	case '$':
		n, err := strconv.Atoi(rest)
		if err != nil || n > 512<<20 {
			return nil, errors.New("phản hồi của Redis không hợp lệ")
		}
		if n < 0 {
			return nilReply{}, nil
		}
		keep := n
		if clip > 0 {
			keep = min(n, clip)
		} else if n > 64<<20 {
			return nil, errors.New("phản hồi của Redis quá lớn")
		}
		buf := make([]byte, keep)
		if _, err := io.ReadFull(c.r, buf); err != nil {
			return nil, err
		}
		if _, err := io.CopyN(io.Discard, c.r, int64(n-keep)+2); err != nil {
			return nil, err
		}
		if keep < n {
			return clipped{string(buf), n}, nil
		}
		return string(buf), nil
	case '*':
		n, err := strconv.Atoi(rest)
		if err != nil || n > 1<<24 {
			return nil, errors.New("phản hồi của Redis không hợp lệ")
		}
		if n < 0 {
			return nilReply{}, nil
		}
		list := make([]any, 0, min(n, 4096))
		for range n {
			v, err := c.reply(clip, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		return list, nil
	}
	return nil, errors.New("phản hồi của Redis không hợp lệ")
}

// clipped is a text of which only the beginning was read.
type clipped struct {
	s    string
	full int
}

func text(v any) (s string, cut bool) {
	switch x := v.(type) {
	case string:
		return x, false
	case clipped:
		return x.s, true
	case int64:
		return strconv.FormatInt(x, 10), false
	}
	return "", false
}

func number(v any) int64 {
	n, _ := v.(int64)
	return n
}

func (c *conn) use(db int) error {
	if db == c.db {
		return nil
	}
	if _, err := c.do("SELECT", strconv.Itoa(db)); err != nil {
		return err
	}
	c.db = db
	return nil
}

// dbs are the databases that hold keys, with how many.
func (c *conn) dbs() (list []int, keys int64, err error) {
	v, err := c.do("INFO", "keyspace")
	if err != nil {
		return nil, 0, err
	}
	s, _ := text(v)
	for _, line := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		n, isDB := strings.CutPrefix(k, "db")
		db, err := strconv.Atoi(n)
		if !ok || !isDB || err != nil || len(list) >= dbsMax {
			continue
		}
		list = append(list, db)
		if x, ok := strings.CutPrefix(v, "keys="); ok {
			x, _, _ = strings.Cut(x, ",")
			n, _ := strconv.ParseInt(x, 10, 64)
			keys += n
		}
	}
	sort.Ints(list)
	return list, keys, nil
}

// quoteGlob makes a text match itself in a pattern.
func quoteGlob(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`).Replace(s)
}

// walk calls f with the keys that match, a few at a time, in every
// database; f may delete them. complete: it got to the end before stop.
func (c *conn) walk(a Access, match string, stop time.Time, f func(db int, keys []string) error) (complete bool, err error) {
	dbs, _, err := c.dbs()
	if err != nil {
		return false, err
	}
	pattern := quoteGlob(a.Prefix) + match
	for _, db := range dbs {
		if err := c.use(db); err != nil {
			return false, err
		}
		cursor := "0"
		for {
			v, err := c.do("SCAN", cursor, "MATCH", pattern, "COUNT", strconv.Itoa(scanStep))
			if err != nil {
				return false, err
			}
			pair, _ := v.([]any)
			if len(pair) != 2 {
				return false, errors.New("phản hồi SCAN không hợp lệ")
			}
			var keys []string
			found, _ := pair[1].([]any)
			for _, k := range found {
				// The pattern says so already: this is about deleting.
				if s, ok := k.(string); ok && strings.HasPrefix(s, a.Prefix) {
					keys = append(keys, s)
				}
			}
			if len(keys) > 0 {
				if err := f(db, keys); err != nil {
					return false, err
				}
			}
			if cursor, _ = text(pair[0]); cursor == "0" || cursor == "" {
				break
			}
			if time.Now().After(stop) {
				return false, nil
			}
		}
	}
	return true, nil
}

// ---- what the panel does ----

// CheckMatch checks a pattern (after the prefix).
func CheckMatch(match string) error {
	if match == "" || len(match) > MatchMax || strings.ContainsAny(match, "\x00\r\n") {
		return fmt.Errorf("mẫu khóa phải từ 1 đến %d ký tự", MatchMax)
	}
	return nil
}

// MatchesAll: the pattern is nothing but wildcards.
func MatchesAll(match string) bool { return strings.Trim(match, "*?") == "" }

// Keys finds the keys that match: how many, and the first of them.
func (m *Manager) Keys(ctx context.Context, a Access, match string, within time.Duration) (keys []Key, total int64, complete bool, err error) {
	if err := CheckMatch(match); err != nil {
		return nil, 0, false, err
	}
	c, err := m.dial(ctx, a)
	if err != nil {
		return nil, 0, false, err
	}
	defer c.close()
	seen := map[string]bool{} // SCAN may give a key twice
	complete, err = c.walk(a, match, time.Now().Add(within), func(db int, names []string) error {
		total += int64(len(names))
		for _, n := range names {
			if id := strconv.Itoa(db) + ":" + n; len(keys) < KeysShown && !seen[id] {
				seen[id] = true
				keys = append(keys, Key{DB: db, Name: n})
			}
		}
		return nil
	})
	if err != nil {
		return nil, 0, false, err
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].DB != keys[j].DB {
			return keys[i].DB < keys[j].DB
		}
		return keys[i].Name < keys[j].Name
	})
	return keys, total, complete, c.describe(keys)
}

// describe fills in each key's type, time to live and size. One that
// expired meanwhile has the type "none".
func (c *conn) describe(keys []Key) error {
	for i := range keys {
		k := &keys[i]
		if err := c.use(k.DB); err != nil {
			return err
		}
		out, err := c.pipe(0, []string{"TYPE", k.Name}, []string{"TTL", k.Name}, []string{"MEMORY", "USAGE", k.Name})
		if err != nil {
			return err
		}
		k.Type, _ = text(out[0])
		k.TTL, k.Bytes = number(out[1]), number(out[2])
	}
	return nil
}

func (a Access) check(keys []Key) error {
	if len(keys) == 0 || len(keys) > KeysAtOnce {
		return fmt.Errorf("chọn từ 1 đến %d khóa", KeysAtOnce)
	}
	for _, k := range keys {
		if k.DB < 0 || k.Name == "" || len(k.Name) > keyLenMax || !strings.HasPrefix(k.Name, a.Prefix) {
			return errors.New("khóa không thuộc phạm vi này")
		}
	}
	return nil
}

// Delete frees the named keys and returns how many there were.
func (m *Manager) Delete(ctx context.Context, a Access, keys []Key) (int64, error) {
	if err := a.check(keys); err != nil {
		return 0, err
	}
	c, err := m.dial(ctx, a)
	if err != nil {
		return 0, err
	}
	defer c.close()
	var n int64
	for _, k := range keys {
		if err := c.use(k.DB); err != nil {
			return n, err
		}
		v, err := c.do("UNLINK", k.Name)
		if err != nil {
			return n, err
		}
		n += number(v)
	}
	return n, nil
}

// DeleteMatching frees every key that matches. complete is false when time
// ran out: some may be left.
func (m *Manager) DeleteMatching(ctx context.Context, a Access, match string, within time.Duration) (n int64, complete bool, err error) {
	if err := CheckMatch(match); err != nil {
		return 0, false, err
	}
	if a.Prefix == "" && MatchesAll(match) {
		return 0, false, errors.New("mẫu này khớp mọi khóa: hãy dùng nút Xóa toàn bộ Redis")
	}
	c, err := m.dial(ctx, a)
	if err != nil {
		return 0, false, err
	}
	defer c.close()
	complete, err = c.walk(a, match, time.Now().Add(within), func(_ int, names []string) error {
		for len(names) > 0 {
			k := min(len(names), scanStep)
			v, err := c.do(append([]string{"UNLINK"}, names[:k]...)...)
			if err != nil {
				return err
			}
			n += number(v)
			names = names[k:]
		}
		return nil
	})
	return n, complete, err
}

// SetTTL lets a key expire in sec seconds; 0 keeps it for good.
func (m *Manager) SetTTL(ctx context.Context, a Access, k Key, sec int64) error {
	if err := a.check([]Key{k}); err != nil {
		return err
	}
	c, err := m.dial(ctx, a)
	if err != nil {
		return err
	}
	defer c.close()
	if err := c.use(k.DB); err != nil {
		return err
	}
	if sec == 0 {
		v, err := c.do("EXISTS", k.Name)
		if err == nil && number(v) == 0 {
			return errKeyGone
		}
		if err == nil {
			_, err = c.do("PERSIST", k.Name)
		}
		return err
	}
	v, err := c.do("EXPIRE", k.Name, strconv.FormatInt(sec, 10))
	if err == nil && number(v) == 0 {
		return errKeyGone
	}
	return err
}

var errKeyGone = errors.New("khóa không còn trong Redis (đã hết hạn hoặc bị xóa)")

// Item is one element of a value: Field is a hash's field, a sorted set's
// score or a stream entry's ID.
type Item struct {
	Field string
	Value string
	Cut   bool // only the beginning of Value
}

// Value is what a key holds: Length elements (bytes, for a string), of
// which Items are the first.
type Value struct {
	Key
	Length int64
	Items  []Item
}

// Value reads a key.
func (m *Manager) Value(ctx context.Context, a Access, k Key) (*Value, error) {
	if err := a.check([]Key{k}); err != nil {
		return nil, err
	}
	c, err := m.dial(ctx, a)
	if err != nil {
		return nil, err
	}
	defer c.close()
	ks := []Key{k}
	if err := c.describe(ks); err != nil {
		return nil, err
	}
	v := &Value{Key: ks[0], Items: []Item{}}
	last := strconv.Itoa(itemsShown - 1)
	var size, read []string
	switch v.Type {
	case "none", "":
		return nil, errKeyGone
	case "string":
		size, read = []string{"STRLEN", k.Name}, []string{"GETRANGE", k.Name, "0", strconv.Itoa(textShown - 1)}
	case "list":
		size, read = []string{"LLEN", k.Name}, []string{"LRANGE", k.Name, "0", last}
	case "hash":
		size, read = []string{"HLEN", k.Name}, []string{"HSCAN", k.Name, "0", "COUNT", strconv.Itoa(itemsShown)}
	case "set":
		size, read = []string{"SCARD", k.Name}, []string{"SSCAN", k.Name, "0", "COUNT", strconv.Itoa(itemsShown)}
	case "zset":
		size, read = []string{"ZCARD", k.Name}, []string{"ZRANGE", k.Name, "0", last, "WITHSCORES"}
	case "stream":
		size, read = []string{"XLEN", k.Name}, []string{"XREVRANGE", k.Name, "+", "-", "COUNT", strconv.Itoa(itemsShown)}
	default: // a module's
		return v, nil
	}
	clip := itemShown
	if v.Type == "string" {
		clip = textShown
	}
	out, err := c.pipe(clip, size, read)
	if err != nil {
		return nil, err
	}
	for _, x := range out {
		if e, ok := x.(error); ok {
			return nil, e
		}
	}
	v.Length = number(out[0])
	list, _ := out[1].([]any)
	if v.Type == "hash" || v.Type == "set" { // cursor, elements
		if len(list) != 2 {
			return nil, errors.New("phản hồi của Redis không hợp lệ")
		}
		list, _ = list[1].([]any)
	}
	add := func(field string, x any) {
		if len(v.Items) < itemsShown {
			s, cut := text(x)
			v.Items = append(v.Items, Item{field, s, cut})
		}
	}
	switch v.Type {
	case "string":
		s, _ := text(out[1])
		v.Items = append(v.Items, Item{"", s, int64(len(s)) < v.Length})
	case "list", "set":
		for _, x := range list {
			add("", x)
		}
	case "hash", "zset":
		for i := 0; i+1 < len(list); i += 2 {
			if v.Type == "hash" {
				f, _ := text(list[i])
				add(f, list[i+1])
			} else {
				score, _ := text(list[i+1])
				add(score, list[i])
			}
		}
	case "stream":
		for _, x := range list {
			e, _ := x.([]any)
			if len(e) != 2 {
				continue
			}
			id, _ := text(e[0])
			fields, _ := e[1].([]any)
			var b strings.Builder
			for i := 0; i+1 < len(fields) && b.Len() < itemShown; i += 2 {
				f, _ := text(fields[i])
				s, _ := text(fields[i+1])
				b.WriteString(f + "=" + s + " ")
			}
			add(id, strings.TrimSpace(b.String()))
		}
	}
	return v, nil
}

// Group is the keys that begin alike, up to their first ":" (included in
// Prefix); "" for those without one.
type Group struct {
	Prefix string
	Keys   int64
	Bytes  int64
}

// Overview tells what is in Redis.
type Overview struct {
	Groups []Group // the biggest first
	Keys   int64
	Exact  bool // every key was measured
	Info   map[string]string
}

const groupsMax = 30

func (m *Manager) Overview(ctx context.Context, s Settings, within time.Duration) (*Overview, error) {
	info, err := m.info(s)
	if err != nil {
		return nil, errors.New("Redis đang không chạy")
	}
	o, err := m.overview(ctx, s.Admin(""), within)
	if err != nil {
		return nil, err
	}
	o.Info = info
	return o, nil
}

func (m *Manager) overview(ctx context.Context, a Access, within time.Duration) (*Overview, error) {
	c, err := m.dial(ctx, a)
	if err != nil {
		return nil, err
	}
	defer c.close()
	_, total, err := c.dbs()
	if err != nil {
		return nil, err
	}
	type sum struct{ keys, measured, bytes int64 }
	by := map[string]*sum{}
	every, i := total/measuredMax+1, int64(0)
	complete, err := c.walk(a, "*", time.Now().Add(within), func(_ int, names []string) error {
		var ask [][]string
		var of []*sum
		for _, n := range names {
			p := ""
			if j := strings.IndexByte(n, ':'); j >= 0 && j < 200 {
				p = n[:j+1]
			}
			g := by[p]
			if g == nil {
				if len(by) >= 20000 { // every key its own prefix
					p = ""
				}
				if g = by[p]; g == nil {
					g = &sum{}
					by[p] = g
				}
			}
			g.keys++
			// The first of a group is always measured.
			if i++; i%every == 0 || g.measured == 0 {
				g.measured++
				ask, of = append(ask, []string{"MEMORY", "USAGE", n}), append(of, g)
			}
		}
		if len(ask) == 0 {
			return nil
		}
		out, err := c.pipe(0, ask...)
		if err != nil {
			return err
		}
		for k, v := range out {
			of[k].bytes += number(v)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	o := &Overview{Keys: total, Exact: complete && every == 1, Groups: []Group{}}
	for p, g := range by {
		o.Groups = append(o.Groups, Group{p, g.keys, int64(float64(g.bytes) / float64(max(g.measured, 1)) * float64(g.keys))})
	}
	sort.Slice(o.Groups, func(i, j int) bool {
		if o.Groups[i].Bytes != o.Groups[j].Bytes {
			return o.Groups[i].Bytes > o.Groups[j].Bytes
		}
		return o.Groups[i].Prefix < o.Groups[j].Prefix
	})
	o.Groups = o.Groups[:min(len(o.Groups), groupsMax)]
	return o, nil
}

// Flush empties Redis: every database.
func (m *Manager) Flush(ctx context.Context, s Settings) error {
	c, err := m.dial(ctx, s.Admin(""))
	if err != nil {
		return err
	}
	defer c.close()
	_, err = c.do("FLUSHALL", "ASYNC")
	return err
}
