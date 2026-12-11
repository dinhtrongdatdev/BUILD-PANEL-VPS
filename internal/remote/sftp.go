package remote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SFTPConfig reaches a folder on another server over SSH.
type SFTPConfig struct {
	Host string
	Port int
	User string
	// Password, or PrivateKey (PEM, OpenSSH format) made by GenerateKey.
	Password   string
	PrivateKey string
	// HostKey is the server's key as authorized_keys text, pinned when the
	// connection was first tested. Empty: not pinned yet.
	HostKey string
	Dir     string
}

// ErrHostKeyChanged means the server answered with another key than the
// pinned one: someone may be in the middle.
var ErrHostKeyChanged = errors.New("khóa của máy chủ SFTP đã đổi so với lần xác nhận trước: có thể đang bị giả mạo. " +
	"Nếu chính bạn vừa cài lại máy chủ, hãy xác nhận lại khóa trong Nơi lưu trữ")

// GenerateKey makes an ed25519 key pair: the private key in OpenSSH PEM
// form and the public key as an authorized_keys line.
func GenerateKey(comment string) (private, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return "", "", err
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", "", err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
	if comment != "" {
		line += " " + comment
	}
	return string(pem.EncodeToMemory(block)), line, nil
}

// Fingerprint is the SHA256 fingerprint of an authorized_keys line.
func Fingerprint(authorizedKey string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(authorizedKey))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}

type sftpStore struct {
	conn *ssh.Client
	c    *sftp.Client
	dir  string
}

// DialSFTP connects and opens the folder. With pin set and no HostKey in
// c, the server's key is accepted and returned (trust on first use: the
// administrator sees its fingerprint and confirms it); otherwise a key
// other than HostKey is refused.
func DialSFTP(ctx context.Context, c SFTPConfig, pin bool) (Store, string, error) {
	if c.Host == "" || c.User == "" || (c.Password == "" && c.PrivateKey == "") {
		return nil, "", errors.New("thiếu máy chủ, user hoặc cách đăng nhập")
	}
	if c.Port == 0 {
		c.Port = 22
	}
	var auth []ssh.AuthMethod
	if c.PrivateKey != "" {
		signer, err := ssh.ParsePrivateKey([]byte(c.PrivateKey))
		if err != nil {
			return nil, "", errors.New("khóa riêng không đọc được")
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if c.Password != "" {
		auth = append(auth, ssh.Password(c.Password))
	}
	var seen string
	check := func(_ string, _ net.Addr, key ssh.PublicKey) error {
		got := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		if c.HostKey == "" {
			if !pin {
				return errors.New("chưa xác nhận khóa của máy chủ SFTP: hãy bấm Kiểm tra kết nối trong Nơi lưu trữ")
			}
			seen = got
			return nil
		}
		want, _, _, _, err := ssh.ParseAuthorizedKey([]byte(c.HostKey))
		if err != nil || !bytes.Equal(want.Marshal(), key.Marshal()) {
			return ErrHostKeyChanged
		}
		seen = got
		return nil
	}
	cfg := &ssh.ClientConfig{User: c.User, Auth: auth, HostKeyCallback: check, Timeout: 20 * time.Second}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	var d net.Dialer
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, "", fmt.Errorf("không kết nối được %s: %v", addr, err)
	}
	sc, chans, reqs, err := ssh.NewClientConn(raw, addr, cfg)
	if err != nil {
		raw.Close()
		if errors.Is(err, ErrHostKeyChanged) || strings.Contains(err.Error(), ErrHostKeyChanged.Error()) {
			return nil, "", ErrHostKeyChanged
		}
		return nil, "", fmt.Errorf("đăng nhập SSH thất bại: %v", err)
	}
	conn := ssh.NewClient(sc, chans, reqs)
	cl, err := sftp.NewClient(conn)
	if err != nil {
		conn.Close()
		return nil, "", fmt.Errorf("máy chủ không bật SFTP: %v", err)
	}
	dir := c.Dir
	if dir == "" {
		dir = "."
	}
	if err := cl.MkdirAll(dir); err != nil {
		cl.Close()
		conn.Close()
		return nil, "", fmt.Errorf("không tạo được thư mục %s: %v", dir, err)
	}
	return &sftpStore{conn: conn, c: cl, dir: dir}, seen, nil
}

func (s *sftpStore) Close() error {
	s.c.Close()
	return s.conn.Close()
}

// watch closes the connection when ctx ends, so a stuck transfer returns.
func (s *sftpStore) watch(ctx context.Context) func() {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			s.conn.Close()
		case <-done:
		}
	}()
	return func() { close(done) }
}

func (s *sftpStore) Put(ctx context.Context, name string, f *os.File, size int64) error {
	defer s.watch(ctx)()
	final := path.Join(s.dir, name)
	tmp := path.Join(s.dir, ".tmp-"+name)
	w, err := s.c.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fmt.Errorf("không ghi được lên máy chủ SFTP: %v", err)
	}
	n, err := w.ReadFrom(io.NewSectionReader(f, 0, size))
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != size {
		err = fmt.Errorf("chỉ ghi được %d/%d byte", n, size)
	}
	if err != nil {
		_ = s.c.Remove(tmp)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("tải lên SFTP thất bại: %v", err)
	}
	if err := s.c.PosixRename(tmp, final); err != nil {
		_ = s.c.Remove(final)
		if err := s.c.Rename(tmp, final); err != nil {
			_ = s.c.Remove(tmp)
			return fmt.Errorf("không đổi tên được file trên SFTP: %v", err)
		}
	}
	return nil
}

func (s *sftpStore) Get(ctx context.Context, name string, w io.Writer) error {
	defer s.watch(ctx)()
	r, err := s.c.Open(path.Join(s.dir, name))
	if err != nil {
		return fmt.Errorf("không mở được file trên SFTP: %v", err)
	}
	defer r.Close()
	_, err = r.WriteTo(w)
	return err
}

func (s *sftpStore) Delete(ctx context.Context, name string) error {
	defer s.watch(ctx)()
	err := s.c.Remove(path.Join(s.dir, name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("không xóa được file trên SFTP: %v", err)
	}
	return nil
}

func (s *sftpStore) List(ctx context.Context) ([]Object, error) {
	defer s.watch(ctx)()
	entries, err := s.c.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("không đọc được thư mục trên SFTP: %v", err)
	}
	out := []Object{}
	for _, e := range entries {
		if e.Mode().IsRegular() && !strings.HasPrefix(e.Name(), ".tmp-") {
			out = append(out, Object{Name: e.Name(), Size: e.Size(), Time: e.ModTime()})
		}
	}
	return out, nil
}
