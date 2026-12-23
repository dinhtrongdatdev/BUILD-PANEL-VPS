package redisd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRedis answers the commands keys.go sends, like Redis does.
type fakeRedis struct {
	sync.Mutex
	dbs  map[int]map[string]string // a value "h:a=1,b=2" is a hash
	pass string
	seen []string
}

func startFake(t *testing.T, f *fakeRedis) *Manager {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return &Manager{addr: l.Addr().String()}
}

func bulk(s string) string { return fmt.Sprintf("$%d\r\n%s\r\n", len(s), s) }

func (f *fakeRedis) serve(c net.Conn) {
	defer c.Close()
	r, db, in := bufio.NewReader(c), 0, f.pass == ""
	line := func() (int, bool) {
		s, err := r.ReadString('\n')
		if err != nil || len(s) < 3 {
			return 0, false
		}
		n, err := strconv.Atoi(strings.TrimSpace(s[1:]))
		return n, err == nil
	}
	for {
		n, ok := line()
		if !ok {
			return
		}
		var a []string
		for range n {
			k, ok := line()
			if !ok {
				return
			}
			b := make([]byte, k+2)
			if _, err := io.ReadFull(r, b); err != nil {
				return
			}
			a = append(a, string(b[:k]))
		}
		if a[0] == "AUTH" {
			in = a[len(a)-1] == f.pass
		}
		out := "-NOAUTH Authentication required.\r\n"
		if in {
			f.Lock()
			out = f.answer(a, &db)
			f.Unlock()
		}
		if _, err := io.WriteString(c, out); err != nil {
			return
		}
	}
}

func (f *fakeRedis) answer(a []string, db *int) string {
	f.seen = append(f.seen, strings.Join(a, " "))
	keys := f.dbs[*db]
	switch a[0] {
	case "AUTH":
		return "+OK\r\n"
	case "SELECT":
		*db, _ = strconv.Atoi(a[1])
		return "+OK\r\n"
	case "INFO":
		s := "# Keyspace\r\n"
		for d, k := range f.dbs {
			if len(k) > 0 {
				s += fmt.Sprintf("db%d:keys=%d,expires=0,avg_ttl=0\r\n", d, len(k))
			}
		}
		return bulk(s)
	case "SCAN":
		// Three keys at a time, by name after the cursor's.
		var all []string
		for k := range keys {
			all = append(all, k)
		}
		sort.Strings(all)
		from, _ := strconv.Atoi(a[1])
		cur, body, n := "0", "", 0
		for i := from; i < len(all); i++ {
			if i == from+3 {
				cur = strconv.Itoa(i)
				break
			}
			// path.Match knows Redis's wildcards but for "/".
			if ok, _ := path.Match(strings.ReplaceAll(a[3], "/", "|"), strings.ReplaceAll(all[i], "/", "|")); ok {
				body += bulk(all[i])
				n++
			}
		}
		return "*2\r\n" + bulk(cur) + fmt.Sprintf("*%d\r\n", n) + body
	case "TYPE":
		if v, ok := keys[a[1]]; !ok {
			return "+none\r\n"
		} else if strings.HasPrefix(v, "h:") {
			return "+hash\r\n"
		}
		return "+string\r\n"
	case "TTL":
		return ":-1\r\n"
	case "MEMORY":
		return fmt.Sprintf(":%d\r\n", 50+len(keys[a[2]]))
	case "UNLINK":
		n := 0
		for _, k := range a[1:] {
			if _, ok := keys[k]; ok {
				delete(keys, k)
				n++
			}
		}
		return fmt.Sprintf(":%d\r\n", n)
	case "EXPIRE", "EXISTS":
		if _, ok := keys[a[1]]; ok {
			return ":1\r\n"
		}
		return ":0\r\n"
	case "PERSIST":
		return ":1\r\n"
	case "STRLEN":
		return fmt.Sprintf(":%d\r\n", len(keys[a[1]]))
	case "GETRANGE":
		end, _ := strconv.Atoi(a[3])
		return bulk(keys[a[1]][:min(end+1, len(keys[a[1]]))])
	case "HLEN":
		return fmt.Sprintf(":%d\r\n", strings.Count(keys[a[1]], "="))
	case "HSCAN":
		body, n := "", 0
		for _, p := range strings.Split(keys[a[1]][2:], ",") {
			k, v, _ := strings.Cut(p, "=")
			body += bulk(k) + bulk(v)
			n += 2
		}
		return "*2\r\n" + bulk("0") + fmt.Sprintf("*%d\r\n", n) + body
	case "FLUSHALL":
		f.dbs = map[int]map[string]string{}
		return "+OK\r\n"
	}
	return "-ERR unknown command\r\n"
}

func names(keys []Key) string {
	var s []string
	for _, k := range keys {
		s = append(s, strconv.Itoa(k.DB)+"/"+k.Name)
	}
	return strings.Join(s, " ")
}

func TestKeys(t *testing.T) {
	ctx, long := context.Background(), 5*time.Second
	f := &fakeRedis{pass: "pw", dbs: map[int]map[string]string{
		0: {"shop:cart:1": "a", "shop:cart:2": "b", "shop:user:1": "h:name=An,age=3", "shopping:x": "c", "blog:1": strings.Repeat("z", 90000), "s*:y": "d", "bin:\xff": "e"},
		1: {"shop:cache:p1": "1", "shop:cache:p2": "2", "other": "3"},
	}}
	m := startFake(t, f)
	shop := Access{User: "shop", Password: "pw", Prefix: "shop:"}
	admin := Settings{PasswordEnabled: true, Password: "pw"}.Admin("")

	if _, _, _, err := m.Keys(ctx, Access{Password: "wrong"}, "*", long); err == nil {
		t.Error("a wrong password worked")
	}
	keys, total, complete, err := m.Keys(ctx, shop, "*", long)
	if err != nil || total != 5 || !complete || names(keys) != "0/shop:cart:1 0/shop:cart:2 0/shop:user:1 1/shop:cache:p1 1/shop:cache:p2" {
		t.Fatalf("%s %d %v %v", names(keys), total, complete, err)
	}
	if keys[2].Type != "hash" || keys[0].Bytes == 0 || keys[0].TTL != -1 {
		t.Errorf("%+v", keys)
	}
	// Wildcards of a prefix are its own characters.
	if keys, _, _, err = m.Keys(ctx, Access{Password: "pw", Prefix: "s*:"}, "*", long); err != nil || names(keys) != "0/s*:y" {
		t.Errorf("%s %v", names(keys), err)
	}

	v, err := m.Value(ctx, shop, Key{Name: "shop:user:1"})
	if err != nil || v.Length != 2 || len(v.Items) != 2 || v.Items[0] != (Item{"name", "An", false}) {
		t.Errorf("%+v %v", v, err)
	}
	if v, err = m.Value(ctx, admin, Key{Name: "blog:1"}); err != nil || v.Length != 90000 || len(v.Items[0].Value) != textShown || !v.Items[0].Cut {
		t.Errorf("long string: %v", err)
	}
	if _, err := m.Value(ctx, shop, Key{Name: "shop:gone"}); err != errKeyGone {
		t.Error(err)
	}

	// Nobody reaches beyond his prefix.
	for _, k := range []string{"blog:1", "shopping:x", "shop", ""} {
		if _, err := m.Value(ctx, shop, Key{Name: k}); err == nil {
			t.Errorf("read %q", k)
		}
		if _, err := m.Delete(ctx, shop, []Key{{Name: "shop:cart:1"}, {Name: k}}); err == nil {
			t.Errorf("deleted %q", k)
		}
		if err := m.SetTTL(ctx, shop, Key{Name: k}, 5); err == nil {
			t.Errorf("set the TTL of %q", k)
		}
	}
	if len(f.dbs[0]) != 7 {
		t.Fatal("something was deleted")
	}

	if err := m.SetTTL(ctx, shop, Key{DB: 1, Name: "shop:cache:p1"}, 60); err != nil {
		t.Error(err)
	}
	if err := m.SetTTL(ctx, shop, Key{DB: 0, Name: "shop:cache:p1"}, 0); err != errKeyGone {
		t.Error("the wrong database", err)
	}
	if n, err := m.Delete(ctx, shop, []Key{{DB: 1, Name: "shop:cache:p1"}, {Name: "shop:gone"}}); n != 1 || err != nil {
		t.Error(n, err)
	}

	o, err := m.overview(ctx, admin, long)
	if err != nil || o.Keys != 9 || !o.Exact || o.Groups[0].Prefix != "blog:" {
		t.Fatalf("%+v %v", o, err)
	}
	for _, g := range o.Groups {
		if g.Prefix == "shop:" && g.Keys != 4 || g.Prefix == "" && g.Keys != 1 {
			t.Errorf("%+v", g)
		}
	}

	// All of one project, in every database; nothing of the others.
	for _, bad := range []string{"", "a\nb", strings.Repeat("x", MatchMax+1)} {
		if _, _, err := m.DeleteMatching(ctx, shop, bad, long); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, all := range []string{"*", "**", "?*"} {
		if _, _, err := m.DeleteMatching(ctx, admin, all, long); err == nil {
			t.Errorf("%q empties Redis", all)
		}
	}
	if n, _, err := m.DeleteMatching(ctx, shop, "cart:*", long); err != nil || n == 0 {
		t.Error(n, err)
	}
	for range 3 { // the fake's cursor skips keys when some go, Redis's does not
		if _, _, err := m.DeleteMatching(ctx, shop, "*", long); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.dbs[0]) != 4 || len(f.dbs[1]) != 1 {
		t.Errorf("%v", f.dbs)
	}
	if err := m.Flush(ctx, Settings{PasswordEnabled: true, Password: "pw"}); err != nil || len(f.dbs) != 0 {
		t.Error(err)
	}
	for _, s := range f.seen {
		if strings.HasPrefix(s, "KEYS") || strings.HasPrefix(s, "DEL ") {
			t.Errorf("a command that holds Redis up: %s", s)
		}
	}
}

func TestReplies(t *testing.T) {
	for _, s := range []string{"", "\r\n", "$-5x\r\n", "$99999999999\r\n", "*99999999999\r\n", ":x\r\n", "!3\r\nabc\r\n", "$5\r\nab", strings.Repeat("*1\r\n", 50)} {
		c := &conn{r: bufio.NewReader(strings.NewReader(s))}
		if v, err := c.reply(0, 0); err == nil {
			t.Errorf("%q: %v", s, v)
		}
	}
	c := &conn{r: bufio.NewReader(strings.NewReader("$6\r\nabcdef\r\n+OK\r\n"))}
	if v, err := c.reply(3, 0); err != nil || v != any(clipped{"abc", 6}) {
		t.Error(v, err)
	}
	if v, err := c.reply(3, 0); err != nil || v != any("OK") {
		t.Error("out of step", v, err)
	}
}
