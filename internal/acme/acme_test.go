package acme

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSelfSignedAndInfo(t *testing.T) {
	cert, key, err := SelfSigned([]string{"a.example.com", "www.a.example.com"})
	if err != nil || len(key) == 0 {
		t.Fatal(err)
	}
	info, err := ParseInfo(cert)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Domains) != 2 || info.Issuer != "a.example.com" || info.KeyType != "ECDSA P-256" ||
		info.NotAfter.Sub(info.NotBefore) < 24*time.Hour {
		t.Fatalf("%+v", info)
	}
	if _, err := ParseInfo([]byte("not a certificate")); err == nil {
		t.Fatal("garbage parsed")
	}
}

func TestWebroot(t *testing.T) {
	dir := t.TempDir()
	w := webroot{dir}
	if err := w.Present(context.Background(), "a.example.com", "tok_en-1", "tok_en-1.thumb"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, ".well-known", "acme-challenge", "tok_en-1")
	b, err := os.ReadFile(p)
	if err != nil || string(b) != "tok_en-1.thumb" {
		t.Fatalf("%q %v", b, err)
	}
	if err := w.CleanUp(context.Background(), "a.example.com", "tok_en-1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("challenge file left behind")
	}
}

func TestDirectoryOverride(t *testing.T) {
	t.Setenv("VPANEL_ACME_DIR", "http://insecure.example/dir")
	if m := New(t.TempDir(), t.TempDir(), "test"); !m.Production() {
		t.Fatal("a plain-http directory must be ignored")
	}
	t.Setenv("VPANEL_ACME_DIR", "https://127.0.0.1:14000/dir")
	if m := New(t.TempDir(), t.TempDir(), "test"); m.Production() || m.DirURL != "https://127.0.0.1:14000/dir" {
		t.Fatal("override not taken")
	}
}
