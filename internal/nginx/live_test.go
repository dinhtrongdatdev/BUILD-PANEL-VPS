package nginx

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// startNginx runs a real nginx on a website's file, when the machine has
// one (GitHub's Linux runners do), and returns its address.
func startNginx(t *testing.T, s Site) string {
	t.Helper()
	bin, err := exec.LookPath("nginx")
	if err != nil {
		if os.Getenv("GITHUB_ACTIONS") != "" {
			t.Fatal("these tests are for this machine, and it has no nginx")
		}
		t.Skip("no nginx here")
	}
	dir := t.TempDir()
	for _, d := range []string{"cache", "logs", "tmp"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	s.Name, s.Domains = "shop", []string{"shop.vn"}
	site, err := RenderSite(s, Options{})
	if err != nil {
		t.Fatal(err)
	}
	site = strings.NewReplacer("listen 80;", "listen "+addr+";", CacheDir, dir+"/cache", LogDir+"/", dir+"/logs/", " "+LogFormat+";", ";").Replace(site)
	conf := filepath.Join(dir, "nginx.conf")
	text := fmt.Sprintf(`worker_processes 2;
pid %[1]s/pid;
error_log %[1]s/error.log;
daemon off;
events { worker_connections 512; }
http {
	access_log off;
	client_body_temp_path %[1]s/tmp/a; proxy_temp_path %[1]s/tmp/b; fastcgi_temp_path %[1]s/tmp/c; uwsgi_temp_path %[1]s/tmp/d; scgi_temp_path %[1]s/tmp/e;
	server_names_hash_bucket_size 128;
	map $http_upgrade $connection_upgrade { default upgrade; '' close; }
	set_real_ip_from 127.0.0.1;
	real_ip_header CF-Connecting-IP;
%[3]s
%[2]s
}
`, dir, site, RenderBlocked())
	if err := os.WriteFile(conf, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "-t", "-e", dir+"/error.log", "-p", dir, "-c", conf).CombinedOutput(); err != nil {
		t.Fatalf("nginx -t: %s\n%s", out, site)
	}
	cmd := exec.Command(bin, "-e", dir+"/error.log", "-p", dir, "-c", conf)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
		if t.Failed() {
			b, _ := os.ReadFile(dir + "/error.log")
			t.Logf("nginx: %s", b)
		}
	})
	for range 100 {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return addr
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("nginx does not answer")
	return ""
}

func ask(t *testing.T, addr, method, path string, header ...string) (body string, h http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, "http://"+addr+path, nil)
	req.Host = "shop.vn"
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Error(err)
		return "", http.Header{}
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), resp.Header
}

func TestLiveAPICache(t *testing.T) {
	var n atomic.Int64
	var conns sync.Map
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conns.Store(r.RemoteAddr, true)
		if strings.HasPrefix(r.URL.Path, "/go") {
			http.Redirect(w, r, "http://"+r.Context().Value(http.LocalAddrContextKey).(net.Addr).String()+"/there", http.StatusFound)
			return
		}
		switch r.URL.Query().Get("say") {
		case "private":
			w.Header().Set("Cache-Control", "private, max-age=60")
		case "cookie":
			w.Header().Set("Set-Cookie", "session=1")
		case "laravel":
			w.Header().Set("Cache-Control", "no-cache, private")
		case "long":
			w.Header().Set("Cache-Control", "public, max-age=3600")
		case "slow":
			time.Sleep(300 * time.Millisecond)
		}
		fmt.Fprintf(w, "%d %s", n.Add(1), r.Header.Get("Authorization")+r.Header.Get("Cookie")+r.Header.Get("X-Api-Key"))
	}))
	defer app.Close()
	addr := startNginx(t, Site{Kind: KindProxy, Upstream: app.URL,
		APIRules: []APIRule{{Path: "/api/list", CacheSec: 2}, {Path: "/api/item/*", CacheSec: 60}}})

	same := func(path string, header ...string) bool {
		a, _ := ask(t, addr, "GET", path, header...)
		b, _ := ask(t, addr, "GET", path, header...)
		return a == b
	}
	for what, keeps := range map[string]bool{
		"/api/list?a=1": true, "/api/list/?a=2": true, "/api/item/7": true, "/api/other": false,
		"/api/list?say=private": false, "/api/list?say=cookie": false, "/api/list?say=laravel": true,
	} {
		if same(what) != keeps {
			t.Errorf("%s: kept should be %v", what, keeps)
		}
	}
	if !same("/api/list?b=1", "Cookie", "_ga=GA1.1; _fbp=fb.1") {
		t.Error("analytics cookies must not switch it off")
	}
	// Whoever may be signed in always gets their own answer, also when
	// one for everybody is there.
	open, _ := ask(t, addr, "GET", "/api/list?c=1")
	for _, h := range [][]string{{"Cookie", "session=me"}, {"Authorization", "Bearer me"}, {"X-Api-Key", "me"}} {
		if got, _ := ask(t, addr, "GET", "/api/list?c=1", h...); !strings.Contains(got, "me") {
			t.Errorf("%v got the answer of somebody else: %q", h, got)
		}
	}
	if again, h := ask(t, addr, "GET", "/api/list?c=1"); again != open || h.Get(APICacheHeader) != "HIT" {
		t.Errorf("a private answer was kept: %q then %q (%s)", open, again, h.Get(APICacheHeader))
	}
	if a, _ := ask(t, addr, "POST", "/api/list?c=1"); a == open {
		t.Error("a POST must reach the application")
	}
	// For as long as the administrator chose, not the application.
	long, _ := ask(t, addr, "GET", "/api/list?say=long")
	time.Sleep(3100 * time.Millisecond)
	if later, _ := ask(t, addr, "GET", "/api/list?say=long"); later == long {
		t.Error("kept longer than chosen")
	}

	// A crowd: one question to the application.
	before := n.Load()
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { ask(t, addr, "GET", "/api/list?say=slow") })
	}
	wg.Wait()
	if asked := n.Load() - before; asked != 1 {
		t.Errorf("50 visitors at once made %d requests to the application", asked)
	}

	// Connections are used again, and a redirect to the application's own
	// address leads to the website.
	conns.Clear()
	for i := range 40 {
		ask(t, addr, "GET", "/x"+strconv.Itoa(i))
	}
	used := 0
	conns.Range(func(any, any) bool { used++; return true })
	if used > 8 {
		t.Errorf("40 requests opened %d connections", used)
	}
	if _, h := ask(t, addr, "GET", "/go"); strings.Contains(h.Get("Location"), app.Listener.Addr().String()) {
		t.Errorf("redirected to %s", h.Get("Location"))
	}
}

func TestLiveCopies(t *testing.T) {
	var hits [3]atomic.Int64
	var ports []int
	var apps []*httptest.Server
	for i := range hits {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits[i].Add(1)
			time.Sleep(5 * time.Millisecond)
			fmt.Fprint(w, i)
		}))
		defer s.Close()
		apps = append(apps, s)
		ports = append(ports, s.Listener.Addr().(*net.TCPAddr).Port)
	}
	site := Site{Kind: KindProject, Upstream: "http://127.0.0.1:" + strconv.Itoa(ports[0]), CopyPorts: ports[1:]}
	addr := startNginx(t, site)
	crowd := func() {
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				for range 12 {
					if b, _ := ask(t, addr, "GET", "/"); len(b) != 1 {
						t.Errorf("answer %q", b)
					}
				}
			})
		}
		wg.Wait()
	}
	crowd()
	for i := range hits {
		if n := hits[i].Load(); n < 15 {
			t.Errorf("copy %d got %d of 120 requests", i, n)
		}
	}
	// One copy goes away: nobody notices.
	apps[1].Close()
	crowd()

	site.Sticky = true
	addr = startNginx(t, site)
	first, _ := ask(t, addr, "GET", "/")
	for range 20 {
		if b, _ := ask(t, addr, "GET", "/"); b != first {
			t.Errorf("a visitor moved from copy %s to %s", first, b)
			break
		}
	}
}

// A banned visitor behind Cloudflare (this machine, here) is refused, by its
// own address and not by Cloudflare's; an IPv6 one with all of its /64.
func TestLiveBlocked(t *testing.T) {
	t.Cleanup(func() { SetBlocked(nil) })
	SetBlocked([]string{"203.0.113.5", "2001:db8:1:2::/64"})
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "in") }))
	defer app.Close()
	addr := startNginx(t, Site{Kind: KindProject, Upstream: app.URL})
	for ip, in := range map[string]bool{"203.0.113.5": false, "2001:db8:1:2::77": false, "203.0.113.6": true, "2001:db8:1:3::77": true} {
		if b, _ := ask(t, addr, "GET", "/", "CF-Connecting-IP", ip); (b == "in") != in {
			t.Errorf("%s: %q", ip, b)
		}
	}
	if b, _ := ask(t, addr, "GET", "/"); b != "in" {
		t.Errorf("a visitor who is not banned: %q", b)
	}
}
