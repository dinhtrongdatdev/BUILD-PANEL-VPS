package web

import (
	"net"
	"sync"

	"vpanel/internal/validate"
)

// Connection limits for the panel port. The web tier runs with a memory cap,
// and every open connection costs some of it, so without a ceiling anyone on
// the internet could push the process into its limit just by opening sockets
// and holding them. A browser needs a handful of connections (one with
// HTTP/2), so these numbers leave a real administrator plenty of room.
const (
	maxConnsTotal = 1024
	maxConnsPerIP = 64
)

// limitListener refuses connections beyond a total and a per-address count.
// A refused connection is closed straight away, before any TLS work.
type limitListener struct {
	net.Listener
	maxTotal, maxPerIP int

	mu    sync.Mutex
	total int
	perIP map[string]int
}

func newLimitListener(l net.Listener, maxTotal, maxPerIP int) *limitListener {
	return &limitListener{Listener: l, maxTotal: maxTotal, maxPerIP: maxPerIP, perIP: map[string]int{}}
}

// addrKey groups connections the same way the rate limiters group requests:
// by IPv4 address or IPv6 /64, so one customer with a whole IPv6 block still
// counts as one source.
func addrKey(a net.Addr) string {
	if t, ok := a.(*net.TCPAddr); ok {
		return validate.AddrKey(t.AddrPort().Addr())
	}
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return validate.KeyOf(host)
}

func (l *limitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ip := addrKey(c.RemoteAddr())
		l.mu.Lock()
		if l.total >= l.maxTotal || l.perIP[ip] >= l.maxPerIP {
			l.mu.Unlock()
			c.Close()
			continue
		}
		l.total++
		l.perIP[ip]++
		l.mu.Unlock()
		return &limitedConn{Conn: c, release: func() { l.release(ip) }}, nil
	}
}

func (l *limitListener) release(ip string) {
	l.mu.Lock()
	l.total--
	if n := l.perIP[ip] - 1; n <= 0 {
		delete(l.perIP, ip)
	} else {
		l.perIP[ip] = n
	}
	l.mu.Unlock()
}

// limitedConn gives its slot back exactly once, however often Close runs.
type limitedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}
