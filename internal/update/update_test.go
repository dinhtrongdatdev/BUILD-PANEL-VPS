package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersions(t *testing.T) {
	for _, tc := range []struct {
		a, b  string
		newer bool
	}{
		{"v0.5.0", "0.4.0", true},
		{"0.4.1", "0.4.0", true},
		{"1.0.0", "0.99.99", true},
		{"0.4.0", "0.4.0", false},
		{"0.4.0", "0.5.0", false},
		{"0.4.0", "0.4.0-rc1", true},
		{"0.4.0-rc2", "0.4.0-rc1", true},
		{"0.4.0-rc1", "0.4.0", false},
		{"0.0.2-it", "0.0.1-it", true},
	} {
		a, ok1 := Parse(tc.a)
		b, ok2 := Parse(tc.b)
		if !ok1 || !ok2 {
			t.Fatalf("parse %q / %q", tc.a, tc.b)
		}
		if Newer(a, b) != tc.newer {
			t.Errorf("Newer(%s, %s) = %v", tc.a, tc.b, !tc.newer)
		}
	}
	for _, bad := range []string{"", "it", "0.1.0-dev+x", "v1.2", "1.2.3.4", "v1.2.3/../x", "1.2.3-" + strings.Repeat("a", 30)} {
		if _, ok := Parse(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
	if v, _ := Parse("v0.4.0"); v.Tag() != "v0.4.0" || v.String() != "0.4.0" {
		t.Errorf("tag %q string %q", v.Tag(), v.String())
	}
}

func TestVerify(t *testing.T) {
	data := []byte("binary")
	sum := sha256.Sum256(data)
	sums := []byte(hex.EncodeToString(sum[:]) + "  vpanel-linux-amd64\n" + strings.Repeat("0", 64) + " *vpanel-linux-arm64\n")
	if err := Verify(sums, "vpanel-linux-amd64", data); err != nil {
		t.Fatal(err)
	}
	if err := Verify(sums, "vpanel-linux-amd64", []byte("tampered")); err == nil {
		t.Fatal("a changed file passed")
	}
	if err := Verify(sums, "vpanel-linux-arm64", data); err == nil {
		t.Fatal("a wrong sum passed")
	}
	if err := Verify(sums, "vpanel-linux-riscv64", data); err == nil {
		t.Fatal("a file missing from SHA256SUMS passed")
	}
	if err := Verify([]byte("zz  vpanel-linux-amd64\n"), "vpanel-linux-amd64", data); err == nil {
		t.Fatal("a broken line passed")
	}
}

func TestDirSource(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "latest"), []byte("v0.0.2-it\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "v0.0.2-it"), 0o755)
	os.WriteFile(filepath.Join(dir, "v0.0.2-it", "SHA256SUMS"), []byte("x"), 0o644)
	s := DirSource{Path: dir}
	tag, err := s.Latest(context.Background())
	if err != nil || tag != "v0.0.2-it" {
		t.Fatalf("latest %q %v", tag, err)
	}
	if b, err := s.Fetch(context.Background(), tag, "SHA256SUMS", 10); err != nil || string(b) != "x" {
		t.Fatalf("fetch %q %v", b, err)
	}
	if _, err := s.Fetch(context.Background(), tag, "../latest", 10); err == nil {
		t.Fatal("a path outside the release was read")
	}
	if _, err := s.Fetch(context.Background(), "../x", "SHA256SUMS", 10); err == nil {
		t.Fatal("a bad tag was accepted")
	}
	os.WriteFile(filepath.Join(dir, "v0.0.2-it", "big"), []byte(strings.Repeat("a", 20)), 0o644)
	if _, err := s.Fetch(context.Background(), tag, "big", 10); err == nil {
		t.Fatal("the size limit was not enforced")
	}
}
