// Package term holds what the browser terminal needs on both sides of the
// panel: the small framing used between the web tier and the core, and (on
// Linux) the pseudo-terminal the core starts the shell on.
//
// The web tier relays frames between the browser's websocket and the core's
// socket; it never sees a shell or a terminal device itself.
package term

import (
	"encoding/binary"
	"errors"
	"io"
)

// Frame types. The browser sends Input and Resize; the core sends Output,
// Hello (once, first) and Exit (once, last). The web tier adds Error when
// the core refused to open a session.
const (
	Input  byte = 'i' // keystrokes and pasted text, raw bytes
	Resize byte = 'r' // 4 bytes: columns, rows (big-endian uint16 each)
	Output byte = 'o' // what the shell printed, raw bytes
	Hello  byte = 'h' // JSON: the session's id
	Exit   byte = 'x' // UTF-8: why the session ended
	Error  byte = 'e' // JSON {"code","message"}: the session could not open
)

// MaxPayload bounds one frame. Output is cut into pieces smaller than this;
// a paste larger than it is split by the browser.
const MaxPayload = 64 << 10

// ErrFrame is a frame that breaks the rules above.
var ErrFrame = errors.New("term: malformed frame")

// WriteFrame writes one frame: type, 4-byte length, payload.
func WriteFrame(w io.Writer, typ byte, payload []byte) error {
	if len(payload) > MaxPayload {
		return ErrFrame
	}
	buf := make([]byte, 5+len(payload))
	buf[0] = typ
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(payload)))
	copy(buf[5:], payload)
	_, err := w.Write(buf)
	return err
}

// ReadFrame reads one frame. buf is reused when it is large enough.
func ReadFrame(r io.Reader, buf []byte) (typ byte, payload []byte, err error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[1:5])
	if n > MaxPayload {
		return 0, nil, ErrFrame
	}
	if cap(buf) < int(n) {
		buf = make([]byte, n)
	}
	buf = buf[:n]
	if _, err := io.ReadFull(r, buf); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}
	return hdr[0], buf, nil
}

// Size limits for a terminal window.
const (
	MinCols, MaxCols = 10, 1000
	MinRows, MaxRows = 4, 500
)

// ParseResize decodes a Resize payload and clamps it to sane bounds.
func ParseResize(p []byte) (cols, rows int, err error) {
	if len(p) != 4 {
		return 0, 0, ErrFrame
	}
	return ClampSize(int(binary.BigEndian.Uint16(p[0:2])), int(binary.BigEndian.Uint16(p[2:4])))
}

// ResizePayload encodes a window size for a Resize frame.
func ResizePayload(cols, rows int) []byte {
	var b [4]byte
	binary.BigEndian.PutUint16(b[0:2], uint16(cols))
	binary.BigEndian.PutUint16(b[2:4], uint16(rows))
	return b[:]
}

// ClampSize keeps a window size inside the limits; zero means "not given".
func ClampSize(cols, rows int) (int, int, error) {
	if cols == 0 && rows == 0 {
		return 80, 24, nil
	}
	if cols < 0 || rows < 0 {
		return 0, 0, ErrFrame
	}
	return min(max(cols, MinCols), MaxCols), min(max(rows, MinRows), MaxRows), nil
}
