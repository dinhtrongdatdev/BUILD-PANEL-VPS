package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sftpServer runs an SSH server with the sftp subsystem on a loopback port,
// serving root. It accepts the password "pw" and the key authorized.
func sftpServer(t *testing.T, root string, authorized ssh.PublicKey) (port int, hostKey ssh.PublicKey) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if string(pw) == "pw" {
				return nil, nil
			}
			return nil, os.ErrPermission
		},
		PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if authorized != nil && string(k.Marshal()) == string(authorized.Marshal()) {
				return nil, nil
			}
			return nil, os.ErrPermission
		},
	}
	cfg.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, creqs, err := nc.Accept()
					if err != nil {
						continue
					}
					go func() {
						for r := range creqs {
							ok := r.Type == "subsystem" && string(r.Payload[4:]) == "sftp"
							r.Reply(ok, nil)
							if ok {
								srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root))
								if err == nil {
									srv.Serve()
								}
								ch.Close()
							}
						}
					}()
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, signer.PublicKey()
}

func TestSFTPStore(t *testing.T) {
	root := t.TempDir()
	priv, pub, err := GenerateKey("vpanel@test")
	if err != nil {
		t.Fatal(err)
	}
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pub))
	if err != nil || !strings.HasSuffix(pub, " vpanel@test") {
		t.Fatalf("%q %v", pub, err)
	}
	port, hostKey := sftpServer(t, root, pk)
	ctx := context.Background()
	cfg := SFTPConfig{Host: "127.0.0.1", Port: port, User: "bk", PrivateKey: priv, Dir: "backups/vps1"}

	// Not pinned and not asked to pin: refused.
	if _, _, err := DialSFTP(ctx, cfg, false); err == nil {
		t.Fatal("connected without a pinned host key")
	}
	s, seen, err := DialSFTP(ctx, cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	if Fingerprint(seen) != ssh.FingerprintSHA256(hostKey) {
		t.Fatalf("pinned %q", seen)
	}
	if err := Test(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "a.tar.gz", tempFile(t, "data"), 4); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "backups", "vps1", "a.tar.gz")); err != nil || string(b) != "data" {
		t.Fatalf("%q %v", b, err)
	}
	objs, err := s.List(ctx)
	if err != nil || len(objs) != 1 || objs[0].Name != "a.tar.gz" || objs[0].Size != 4 {
		t.Fatalf("%+v %v", objs, err)
	}
	var sb strings.Builder
	if err := s.Get(ctx, "a.tar.gz", &sb); err != nil || sb.String() != "data" {
		t.Fatalf("%q %v", sb.String(), err)
	}
	if err := s.Delete(ctx, "a.tar.gz"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "a.tar.gz"); err != nil {
		t.Fatal("deleting a missing file:", err)
	}
	s.Close()

	// Pinned: the same server is accepted, another key is refused.
	cfg.HostKey = seen
	s, _, err = DialSFTP(ctx, cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	_, other, _ := GenerateKey("")
	cfg.HostKey = other
	if _, _, err := DialSFTP(ctx, cfg, true); err != ErrHostKeyChanged {
		t.Fatalf("changed host key: %v", err)
	}

	// Password login; a wrong one fails.
	cfg = SFTPConfig{Host: "127.0.0.1", Port: port, User: "bk", Password: "pw", HostKey: seen}
	if s, _, err := DialSFTP(ctx, cfg, false); err != nil {
		t.Fatal(err)
	} else {
		s.Close()
	}
	cfg.Password = "nope"
	if _, _, err := DialSFTP(ctx, cfg, false); err == nil {
		t.Fatal("wrong password accepted")
	}
}
