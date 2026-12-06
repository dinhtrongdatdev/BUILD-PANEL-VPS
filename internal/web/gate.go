package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"time"
)

// The gate cookie proves that this browser, from this address, has visited
// the secret entrance path. Without it every URL on the panel port answers
// 404, so a scanner cannot tell a panel is here at all. It is a convenience
// barrier on top of real authentication, not a substitute for it.

const gateTTL = 12 * time.Hour

func gateMAC(key []byte, ip string, exp int64) []byte {
	m := hmac.New(sha256.New, key)
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(exp))
	m.Write([]byte("vpanel-gate\x00"))
	m.Write([]byte(ip))
	m.Write([]byte{0})
	m.Write(b[:])
	return m.Sum(nil)
}

func newGateToken(key []byte, ip string, now time.Time) string {
	exp := now.Add(gateTTL).Unix()
	buf := make([]byte, 8, 8+sha256.Size)
	binary.BigEndian.PutUint64(buf, uint64(exp))
	buf = append(buf, gateMAC(key, ip, exp)...)
	return base64.RawURLEncoding.EncodeToString(buf)
}

func validGateToken(key []byte, ip, token string, now time.Time) bool {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 8+sha256.Size {
		return false
	}
	exp := int64(binary.BigEndian.Uint64(raw[:8]))
	if now.Unix() >= exp {
		return false
	}
	return subtle.ConstantTimeCompare(raw[8:], gateMAC(key, ip, exp)) == 1
}
