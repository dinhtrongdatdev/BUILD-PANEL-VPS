package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// A conn method is a long-lived, two-way stream between the web tier and
// the core (the browser terminal). It is an ordinary POST that asks to
// switch protocols: it passes exactly the same peer and session checks as
// every other method, and a refusal comes back as a normal error reply.
// Once the core answers 101 the connection belongs to the method.

const streamProto = "vpanel-stream"

// ConnHandler prepares a conn method. An error it returns is sent as the
// reply. On success the connection is switched and the returned function
// owns it, until it returns; the connection is closed after that.
type ConnHandler func(ctx context.Context, c *Call, params url.Values) (func(conn net.Conn), error)

// RegisterConn binds a two-way stream method.
func RegisterConn(s *Server, name string, level Level, fn ConnHandler) {
	if _, dup := s.methods[name]; dup {
		panic("rpc: duplicate method " + name)
	}
	s.methods[name] = method{level: level, conn: fn}
}

// serveConn runs a conn method for an authorised caller.
func (s *Server) serveConn(w http.ResponseWriter, r *http.Request, name string, m method, c *Call) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), streamProto) {
		writeErr(w, Invalid("Phương thức này cần kết nối hai chiều"))
		return
	}
	run, err := m.conn(r.Context(), c, r.URL.Query())
	if err != nil {
		s.fail(w, name, err)
		return
	}
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		s.log.Error("rpc: hijack failed", "method", name, "err", err)
		writeErr(w, ErrInternal)
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Time{})
	if _, err := io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: "+streamProto+"\r\nConnection: Upgrade\r\n\r\n"); err != nil {
		// The caller is gone; the handler still runs so it can clean up.
		s.log.Warn("rpc: switching protocols failed", "method", name, "err", err)
	}
	run(&bufConn{Conn: conn, r: brw.Reader})
}

// bufConn reads through the buffer the HTTP server may already have filled.
type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// Dial opens a conn method. On success the caller owns the returned
// connection and must close it; a refusal comes back as *Error.
func (c *Client) Dial(ctx context.Context, method string, m Meta, params url.Values) (net.Conn, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	// The exchange below must not hang forever on a stuck core.
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	hr, err := http.NewRequest(http.MethodPost, "http://core/rpc/"+method+"?"+params.Encode(), http.NoBody)
	if err != nil {
		conn.Close()
		return nil, err
	}
	hr.Header.Set("Connection", "Upgrade")
	hr.Header.Set("Upgrade", streamProto)
	if m.Ticket != "" {
		hr.Header.Set(hdrTicket, m.Ticket)
	}
	hr.Header.Set(hdrClientIP, m.ClientIP)
	hr.Header.Set(hdrUA, m.UserAgent)
	if err := hr.Write(conn); err != nil {
		conn.Close()
		return nil, ErrUnavailable
	}
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, hr)
	if err != nil {
		conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		defer conn.Close()
		data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		var eb ErrorBody
		if json.Unmarshal(data, &eb) != nil || eb.Error == nil {
			return nil, ErrInternal
		}
		eb.Error.Status = res.StatusCode
		return nil, eb.Error
	}
	// From here on the caller's context no longer applies to the stream.
	if !stop() || ctx.Err() != nil {
		conn.Close()
		return nil, context.Cause(ctx)
	}
	_ = conn.SetDeadline(time.Time{})
	return &bufConn{Conn: conn, r: br}, nil
}
