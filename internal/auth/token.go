package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"strings"
)

// NewToken returns a 256-bit random token and the hash under which it is
// stored. Only the hash is persisted, so a leaked database does not yield
// usable session cookies.
func NewToken() (token, hash string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token), nil
}

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// RandomString returns n characters drawn uniformly from alphabet.
func RandomString(n int, alphabet string) (string, error) {
	max := big.NewInt(int64(len(alphabet)))
	var sb strings.Builder
	for i := 0; i < n; i++ {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		sb.WriteByte(alphabet[v.Int64()])
	}
	return sb.String(), nil
}

const (
	// AlphaNum omits look-alike characters (0/O, 1/l/I) for values a person
	// has to read off a terminal.
	AlphaNum      = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	lowerAlphaNum = "abcdefghijkmnpqrstuvwxyz23456789"
)

// RandomPassword returns an n-character password that is easy to transcribe.
func RandomPassword(n int) (string, error) { return RandomString(n, AlphaNum) }

const recoveryLen = 12

// NewRecoveryCodes returns n one-time codes (formatted xxxx-xxxx-xxxx, 60
// bits each) and the hashes to store.
func NewRecoveryCodes(n int) (plain, hashes []string, err error) {
	for i := 0; i < n; i++ {
		raw, err := RandomString(recoveryLen, lowerAlphaNum)
		if err != nil {
			return nil, nil, err
		}
		plain = append(plain, raw[0:4]+"-"+raw[4:8]+"-"+raw[8:12])
		hashes = append(hashes, HashToken(raw))
	}
	return plain, hashes, nil
}

// MatchRecovery returns the index of the stored hash that input matches, or
// -1. Input may be typed with or without dashes, in any case.
func MatchRecovery(input string, hashes []string) int {
	norm := strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(input)))
	if len(norm) != recoveryLen {
		return -1
	}
	h := HashToken(norm)
	idx := -1
	for i, stored := range hashes {
		if subtle.ConstantTimeCompare([]byte(h), []byte(stored)) == 1 {
			idx = i
		}
	}
	return idx
}
