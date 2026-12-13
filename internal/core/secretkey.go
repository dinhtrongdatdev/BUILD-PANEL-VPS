package core

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Secrets the panel must be able to show again (MariaDB passwords) are
// kept in SQLite sealed with AES-256-GCM. The key lives in a root-only
// file in ConfDir, apart from the database, so a copy of panel.db alone
// (a backup, a stray download) does not give the passwords away.

const secretPrefix = "v1:"

var errSecretUnreadable = errors.New("không giải mã được bí mật đã lưu")

type secretKey struct {
	mu  sync.Mutex
	aen cipher.AEAD
}

func (c *Core) secretKeyPath() string { return filepath.Join(c.paths.ConfDir, "secret.key") }

// secretAEAD loads the key, creating it on first use.
func (c *Core) secretAEAD() (cipher.AEAD, error) {
	c.secrets.mu.Lock()
	defer c.secrets.mu.Unlock()
	if c.secrets.aen != nil {
		return c.secrets.aen, nil
	}
	p := c.secretKeyPath()
	key, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		key, err = createSecretKey(p)
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("%s: khoá phải dài 32 byte", p)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aen, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	c.secrets.aen = aen
	return aen, nil
}

// createSecretKey writes a new random key, owner-only. O_EXCL: if two
// callers race, the loser reads the winner's key.
func createSecretKey(p string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return os.ReadFile(p)
	}
	if err != nil {
		return nil, err
	}
	_, err = f.Write(key)
	if cerr := f.Sync(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
		return nil, err
	}
	return key, nil
}

// sealSecret encrypts plain. label binds the ciphertext to what it is for
// (e.g. "mariadb:shop"): a sealed value moved to another row does not open.
func (c *Core) sealSecret(label, plain string) (string, error) {
	aen, err := c.secretAEAD()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aen.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	out := aen.Seal(nonce, nonce, []byte(plain), []byte(label))
	return secretPrefix + base64.RawStdEncoding.EncodeToString(out), nil
}

func (c *Core) openSecret(label, sealed string) (string, error) {
	aen, err := c.secretAEAD()
	if err != nil {
		return "", err
	}
	raw, ok := strings.CutPrefix(sealed, secretPrefix)
	if !ok {
		return "", errSecretUnreadable
	}
	b, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil || len(b) < aen.NonceSize() {
		return "", errSecretUnreadable
	}
	plain, err := aen.Open(nil, b[:aen.NonceSize()], b[aen.NonceSize():], []byte(label))
	if err != nil {
		return "", errSecretUnreadable
	}
	return string(plain), nil
}
