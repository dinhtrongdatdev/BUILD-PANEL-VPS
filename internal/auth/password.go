// Package auth implements the panel's credential primitives: argon2id
// password hashing, RFC 6238 TOTP, session tokens and recovery codes.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Params are the argon2id cost settings. They are derived from the VPS's RAM
// by the tuner and stored inside each hash, so they can change over time.
type Params struct {
	MemoryKiB uint32
	Time      uint32
	Threads   uint8
}

// DefaultParams is the OWASP minimum, safe on a 512 MB VPS.
var DefaultParams = Params{MemoryKiB: 19 * 1024, Time: 2, Threads: 1}

const (
	saltLen = 16
	keyLen  = 32
)

// hashSem allows one argon2 computation at a time. Each one allocates
// MemoryKiB of RAM, so unbounded concurrency lets an attacker hammering the
// login endpoint exhaust memory on a small machine.
var hashSem = make(chan struct{}, 1)

// maxQueued bounds how many computations may wait their turn. Without it a
// burst of login requests would pile up behind the semaphore, each holding
// a goroutine and a connection, and a real administrator's login would sit
// at the back of an arbitrarily long line. Past this many, callers are told
// to retry instead.
const maxQueued = 16

var hashQueue = make(chan struct{}, maxQueued)

// ErrBusy means too many password checks are already waiting. It says
// nothing about whether the password was right.
var ErrBusy = errors.New("auth: too many password checks in progress")

func derive(password string, salt []byte, p Params) ([]byte, error) {
	select {
	case hashQueue <- struct{}{}:
	default:
		return nil, ErrBusy
	}
	defer func() { <-hashQueue }()
	hashSem <- struct{}{}
	key := argon2.IDKey([]byte(password), salt, p.Time, p.MemoryKiB, p.Threads, keyLen)
	<-hashSem
	releaseMemory()
	return key, nil
}

var releasing atomic.Bool

// releaseMemory hands the argon2 working memory (tens of megabytes) back to
// the operating system once no other computation is waiting for it. Left to
// itself the Go runtime keeps that memory for minutes, which on a small VPS
// is most of the panel's footprint, held for a login that happens a few
// times a day. While checks are queued the memory is about to be reused, so
// nothing is released and no extra garbage collections are triggered.
func releaseMemory() {
	if len(hashQueue) > 1 || !releasing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer releasing.Store(false)
		debug.FreeOSMemory()
	}()
}

// Hash returns a PHC-formatted argon2id hash of password.
func Hash(password string, p Params) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := derive(password, salt, p)
	if err != nil {
		return "", err
	}
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.MemoryKiB, p.Time, p.Threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify reports whether password matches the PHC-formatted hash.
func Verify(password, encoded string) (bool, error) {
	p, salt, want, err := parsePHC(encoded)
	if err != nil {
		return false, err
	}
	got, err := derive(password, salt, p)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

func parsePHC(s string) (Params, []byte, []byte, error) {
	var p Params
	parts := strings.Split(s, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return p, nil, nil, errors.New("auth: unsupported hash format")
	}
	var v int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return p, nil, nil, errors.New("auth: unsupported argon2 version")
	}
	var m, t uint32
	var th uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &th); err != nil {
		return p, nil, nil, errors.New("auth: malformed hash parameters")
	}
	// Bound the cost so a corrupted row cannot make verification allocate
	// gigabytes or spin for minutes.
	if m < 8*1024 || m > 1024*1024 || t < 1 || t > 16 || th < 1 || th > 16 {
		return p, nil, nil, errors.New("auth: hash parameters out of range")
	}
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return p, nil, nil, errors.New("auth: malformed salt")
	}
	key, err := b64.DecodeString(parts[5])
	if err != nil || len(key) != keyLen {
		return p, nil, nil, errors.New("auth: malformed hash")
	}
	return Params{MemoryKiB: m, Time: t, Threads: th}, salt, key, nil
}

// ParamsOf returns the cost parameters a stored hash was made with.
func ParamsOf(encoded string) (Params, error) {
	p, _, _, err := parsePHC(encoded)
	return p, err
}

var (
	dummyMu   sync.Mutex
	dummyHash string
	dummyFor  Params
)

// dummy returns a throwaway hash made with exactly the cost parameters p,
// building (and caching) it when p changes.
func dummy(p Params) (string, error) {
	dummyMu.Lock()
	if dummyHash != "" && dummyFor == p {
		h := dummyHash
		dummyMu.Unlock()
		return h, nil
	}
	dummyMu.Unlock()
	// A failure is returned, not remembered, so the next call tries again
	// instead of silently skipping the work.
	h, err := Hash("vpanel-dummy-password", p)
	if err != nil {
		return "", err
	}
	dummyMu.Lock()
	dummyHash, dummyFor = h, p
	dummyMu.Unlock()
	return h, nil
}

// VerifyDummy burns the same time as verifying a real hash made with p. Call
// it when the account does not exist, with the parameters of the real
// account's hash, so response time does not reveal valid usernames. Like
// Verify it returns ErrBusy when the queue is full.
func VerifyDummy(password string, p Params) error {
	h, err := dummy(p)
	if err != nil {
		return err
	}
	_, err = Verify(password, h)
	return err
}

// WarmDummy prepares the hash VerifyDummy checks against, so that the first
// login attempt for an unknown user costs the same as every later one.
func WarmDummy(p Params) { _, _ = dummy(p) }

// Password length limits. The upper bound keeps hashing cost predictable.
const (
	MinPasswordLen = 12
	MaxPasswordLen = 128
)

// CheckPolicy enforces the minimum bar for a new panel password.
func CheckPolicy(pw string) error {
	n := utf8.RuneCountInString(pw)
	if n < MinPasswordLen {
		return fmt.Errorf("mật khẩu phải có ít nhất %d ký tự", MinPasswordLen)
	}
	if len(pw) > MaxPasswordLen {
		return fmt.Errorf("mật khẩu dài tối đa %d ký tự", MaxPasswordLen)
	}
	distinct := map[rune]struct{}{}
	for _, r := range pw {
		distinct[r] = struct{}{}
	}
	if len(distinct) < 5 {
		return errors.New("mật khẩu quá đơn giản")
	}
	return nil
}
