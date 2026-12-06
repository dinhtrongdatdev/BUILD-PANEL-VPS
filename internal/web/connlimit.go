package web

import (
	"net"
	"sync"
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

func addrHost(a net.Addr) string {
	if t, ok := a.(*net.TCPAddr); ok {
		if v4 := t.IP.To4(); v4 != nil {
			return v4.String()
		}
		return t.IP.String()
	}
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return host
}

func (l *limitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ip := addrHost(c.RemoteAddr())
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
