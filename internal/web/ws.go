package web

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// A minimal websocket server (RFC 6455), enough for the browser terminal:
// binary messages, ping/pong and close. Text messages, extensions and
// compression are refused. It is small on purpose: this process faces the
// internet and every dependency is attack surface.

const (
	wsContinuation = 0x0
	wsText         = 0x1
	wsBinary       = 0x2
	wsClose        = 0x8
	wsPing         = 0x9
	wsPong         = 0xA

	wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
)

// Close codes.
const (
	wsCloseNormal      = 1000
	wsCloseProtocol    = 1002
	wsCloseUnsupported = 1003
	wsCloseTooBig      = 1009
)

var errWSProtocol = errors.New("websocket: protocol error")

type wsConn struct {
	conn   net.Conn
	br     *bufio.Reader
	maxMsg int
	// idle: how long the browser may stay silent; every frame from it,
	// a pong included, gives it that long again (0 = no limit).
	idle time.Duration

	wmu    sync.Mutex
	closed bool
}

// headerHas reports whether a comma-separated header lists token.
func headerHas(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// wsHandshakeOK checks the opening request without touching the response.
// The subprotocol must be the one the page asks for.
func wsHandshakeOK(r *http.Request, protocol string) bool {
	if r.Method != http.MethodGet || r.ProtoMajor != 1 {
		return false
	}
	if !headerHas(r.Header, "Connection", "upgrade") || !headerHas(r.Header, "Upgrade", "websocket") {
		return false
	}
	if r.Header.Get("Sec-WebSocket-Version") != "13" {
		return false
	}
	key, err := base64.StdEncoding.DecodeString(r.Header.Get("Sec-WebSocket-Key"))
	if err != nil || len(key) != 16 {
		return false
	}
	return headerHas(r.Header, "Sec-WebSocket-Protocol", protocol)
}

func wsAcceptKey(key string) string {
	h := sha1.New()
	h.Write([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// wsAccept completes the handshake (call wsHandshakeOK first) and takes the
// connection over. The server's own deadlines no longer apply.
func wsAccept(w http.ResponseWriter, r *http.Request, protocol string, maxMsg int) (*wsConn, error) {
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + wsAcceptKey(r.Header.Get("Sec-WebSocket-Key")) + "\r\n" +
		"Sec-WebSocket-Protocol: " + protocol + "\r\n\r\n"
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, resp); err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetWriteDeadline(time.Time{})
	return &wsConn{conn: conn, br: brw.Reader, maxMsg: maxMsg}, nil
}

// writeFrame sends one unfragmented, unmasked frame.
func (c *wsConn) writeFrame(op byte, p []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	hdr := make([]byte, 2, 10+len(p))
	hdr[0] = 0x80 | op
	switch n := len(p); {
	case n < 126:
		hdr[1] = byte(n)
	case n <= 0xFFFF:
		hdr[1] = 126
		hdr = binary.BigEndian.AppendUint16(hdr, uint16(n))
	default:
		hdr[1] = 127
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(time.Minute))
	_, err := c.conn.Write(append(hdr, p...))
	return err
}

// WriteBinary sends one binary message.
func (c *wsConn) WriteBinary(p []byte) error { return c.writeFrame(wsBinary, p) }

// Ping asks the browser to show it is still there.
func (c *wsConn) Ping() error { return c.writeFrame(wsPing, nil) }

// Close sends a close frame (best effort) and drops the connection.
func (c *wsConn) Close(code int, reason string) {
	p := binary.BigEndian.AppendUint16(nil, uint16(code))
	if len(reason) > 120 {
		reason = reason[:120]
	}
	_ = c.writeFrame(wsClose, append(p, reason...))
	c.wmu.Lock()
	c.closed = true
	c.wmu.Unlock()
	_ = c.conn.Close()
}

// SetIdle sets how long the browser may stay silent from now on. Any frame
// counts, so a browser that answers the pings stays connected while nobody
// types.
func (c *wsConn) SetIdle(d time.Duration) {
	c.idle = d
	if d > 0 {
		_ = c.conn.SetReadDeadline(time.Now().Add(d))
	}
}

// ReadBinary returns the next binary message. Pings are answered and pongs
// skipped on the way. A close from the browser, or a message that breaks
// the rules, ends with an error after the connection was closed.
func (c *wsConn) ReadBinary() ([]byte, error) {
	var msg []byte
	inMsg := false
	for {
		fin, op, p, err := c.readFrame()
		if err == nil && c.idle > 0 {
			_ = c.conn.SetReadDeadline(time.Now().Add(c.idle))
		}
		if err != nil {
			code := wsCloseProtocol
			if errors.Is(err, errWSTooBig) {
				code = wsCloseTooBig
			}
			if errors.Is(err, errWSProtocol) || errors.Is(err, errWSTooBig) {
				c.Close(code, "")
			}
			return nil, err
		}
		switch op {
		case wsPing:
			if err := c.writeFrame(wsPong, p); err != nil {
				return nil, err
			}
			continue
		case wsPong:
			continue
		case wsClose:
			c.Close(wsCloseNormal, "")
			return nil, io.EOF
		case wsText:
			c.Close(wsCloseUnsupported, "binary only")
			return nil, errWSProtocol
		case wsBinary:
			if inMsg {
				c.Close(wsCloseProtocol, "")
				return nil, errWSProtocol
			}
			inMsg = true
			msg = append(msg[:0], p...)
		case wsContinuation:
			if !inMsg {
				c.Close(wsCloseProtocol, "")
				return nil, errWSProtocol
			}
			if len(msg)+len(p) > c.maxMsg {
				c.Close(wsCloseTooBig, "")
				return nil, errWSTooBig
			}
			msg = append(msg, p...)
		default:
			c.Close(wsCloseProtocol, "")
			return nil, errWSProtocol
		}
		if fin {
			return msg, nil
		}
	}
}

var errWSTooBig = errors.New("websocket: message too big")

// readFrame reads one masked frame from the browser.
func (c *wsConn) readFrame() (fin bool, op byte, p []byte, err error) {
	var h [2]byte
	if _, err := io.ReadFull(c.br, h[:]); err != nil {
		return false, 0, nil, err
	}
	fin = h[0]&0x80 != 0
	if h[0]&0x70 != 0 { // no extensions were agreed
		return false, 0, nil, errWSProtocol
	}
	op = h[0] & 0x0F
	if h[1]&0x80 == 0 { // a browser always masks
		return false, 0, nil, errWSProtocol
	}
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return false, 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(c.br, b[:]); err != nil {
			return false, 0, nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if op >= 0x8 && (!fin || n > 125) {
		return false, 0, nil, errWSProtocol
	}
	if n > uint64(c.maxMsg) {
		return false, 0, nil, errWSTooBig
	}
	var mask [4]byte
	if _, err := io.ReadFull(c.br, mask[:]); err != nil {
		return false, 0, nil, err
	}
	p = make([]byte, n)
	if _, err := io.ReadFull(c.br, p); err != nil {
		return false, 0, nil, err
	}
	for i := range p {
		p[i] ^= mask[i&3]
	}
	return fin, op, p, nil
}
