package web

import (
	"io"
	"net/http"
	"testing"
	"time"

	"vpanel/internal/auth"
)

// These benchmarks drive the real stack: an HTTPS client -> web tier (TLS,
// gate, limiter, routing) -> RPC -> core (session check in SQLite, handler).
// Client and server share this process's CPUs, so a dedicated server handles
// roughly twice the requests per second reported here.

func benchStack(b *testing.B) *stack {
	b.Helper()
	s := newStack(b)
	// One client address hammering the server is exactly what the limiters
	// exist to stop; lift them so the code underneath can be measured.
	// (Changed in place: the routes hold on to these limiter objects.)
	for _, l := range []*limiter{s.srv.limAll, s.srv.limAuth} {
		l.rate, l.burst = 1e12, 1e12
	}
	if tr, ok := s.http.Transport.(*http.Transport); ok {
		tr.MaxIdleConns, tr.MaxIdleConnsPerHost = 512, 512
	}
	return s
}

// signIn takes the stack through entrance, password and 2FA enrolment.
func (s *stack) signIn() {
	s.t.Helper()
	s.passGate()
	if r := s.post("/api/auth/login", map[string]string{"username": "admin", "password": s.pass}); r.status != 200 {
		s.t.Fatalf("login: %d %s", r.status, r.body)
	}
	es := s.post("/api/auth/enroll/start", map[string]any{})
	if es.status != 200 {
		s.t.Fatalf("enroll start: %d %s", es.status, es.body)
	}
	var secret string
	for i := len(`"secret":"`); i < len(es.body); i++ {
		if es.body[i-len(`"secret":"`):i] == `"secret":"` {
			j := i
			for j < len(es.body) && es.body[j] != '"' {
				j++
			}
			secret = es.body[i:j]
			break
		}
	}
	s.secret = secret
	code, _ := auth.TOTPNow(secret, time.Now())
	if r := s.post("/api/auth/enroll/confirm", map[string]string{"code": code}); r.status != 200 {
		s.t.Fatalf("enroll confirm: %d %s", r.status, r.body)
	}
}

func benchGet(b *testing.B, s *stack, path string, want int) {
	b.Helper()
	var size int64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req, _ := http.NewRequest(http.MethodGet, s.url+path, nil)
			res, err := s.http.Do(req)
			if err != nil {
				b.Error(err)
				return
			}
			n, _ := io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if res.StatusCode != want {
				b.Errorf("GET %s: %d", path, res.StatusCode)
				return
			}
			size = n
		}
	})
	b.ReportMetric(float64(size), "wire-bytes")
}

// What a scanner costs us: a request that never passes the entrance.
func BenchmarkUngated404(b *testing.B) {
	s := benchStack(b)
	benchGet(b, s, "/wp-login.php", http.StatusNotFound)
}

// The app shell, served from memory.
func BenchmarkAppShell(b *testing.B) {
	s := benchStack(b)
	s.passGate()
	benchGet(b, s, "/", http.StatusOK)
}

// The cheapest authenticated call: web -> core -> session lookup.
func BenchmarkAPIMe(b *testing.B) {
	s := benchStack(b)
	s.signIn()
	benchGet(b, s, "/api/auth/me", http.StatusOK)
}

// What the dashboard polls every few seconds.
func BenchmarkAPIOverview(b *testing.B) {
	s := benchStack(b)
	s.signIn()
	benchGet(b, s, "/api/system/overview", http.StatusOK)
}

func BenchmarkAPITuning(b *testing.B) {
	s := benchStack(b)
	s.signIn()
	benchGet(b, s, "/api/system/tuning", http.StatusOK)
}

func BenchmarkAPIAuditList(b *testing.B) {
	s := benchStack(b)
	s.signIn()
	benchGet(b, s, "/api/audit?limit=50", http.StatusOK)
}

// A password check end to end. Deliberately slow: argon2id is the cost an
// attacker pays per guess.
func BenchmarkLoginAttempt(b *testing.B) {
	s := benchStack(b)
	s.passGate()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if r := s.post("/api/auth/login", map[string]string{"username": "admin", "password": "wrong-password-guess"}); r.status != http.StatusUnauthorized {
			b.Fatalf("login: %d %s", r.status, r.body)
		}
	}
}
