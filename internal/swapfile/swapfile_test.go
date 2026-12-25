package swapfile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fake struct {
	creator
	cmds []string
	fail string // the program that fails
}

func newFake(t *testing.T, fstab string) *fake {
	t.Helper()
	dir := t.TempDir()
	f := &fake{}
	f.path, f.fstab = filepath.Join(dir, "swapfile"), filepath.Join(dir, "fstab")
	f.log = func(string, ...any) {}
	f.run = func(_ context.Context, name string, args ...string) error {
		f.cmds = append(f.cmds, name)
		if name == f.fail {
			return errors.New(name + " failed")
		}
		return nil
	}
	if err := os.WriteFile(f.fstab, []byte(fstab), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fake) table(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.fstab)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCreate(t *testing.T) {
	const root = "UUID=1 / ext4 defaults 0 1"
	f := newFake(t, root) // no newline at the end
	if err := f.create(context.Background(), 1024); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.cmds, " "); got != "fallocate mkswap swapon" {
		t.Errorf("commands: %s", got)
	}
	want := root + "\n" + f.path + " none swap sw 0 0\n"
	if got := f.table(t); got != want {
		t.Errorf("fstab: %q", got)
	}
}

func TestCreateLeavesFstabAloneOnFailure(t *testing.T) {
	for _, prog := range []string{"fallocate", "mkswap", "swapon"} {
		f := newFake(t, "x\n")
		f.fail = prog
		if err := f.create(context.Background(), 512); err == nil {
			t.Errorf("%s: no error", prog)
		}
		if _, err := os.Stat(f.path); err == nil {
			t.Errorf("%s: the file was left behind", prog)
		}
		if got := f.table(t); got != "x\n" {
			t.Errorf("%s: fstab %q", prog, got)
		}
	}
}

func TestFstabLine(t *testing.T) {
	// A line that already mounts it is kept; one commented out does not count.
	f := newFake(t, "")
	line := f.path + "  swap swap defaults 0 0\n"
	if err := os.WriteFile(f.fstab, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.persist(); err != nil || f.table(t) != line {
		t.Errorf("%v %q", err, f.table(t))
	}
	if err := os.WriteFile(f.fstab, []byte("#"+line), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.persist(); err != nil || !strings.HasSuffix(f.table(t), "\n"+f.path+" none swap sw 0 0\n") {
		t.Errorf("%v %q", err, f.table(t))
	}
}

func TestExistingFile(t *testing.T) {
	// Somebody's own file is never overwritten.
	f := newFake(t, "")
	if err := os.WriteFile(f.path, []byte("my data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.create(context.Background(), 512); !errors.Is(err, ErrOccupied) {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(f.path); string(b) != "my data" || len(f.cmds) != 0 {
		t.Fatalf("touched: %q %v", b, f.cmds)
	}
	// A swap file no longer in use is replaced.
	old := make([]byte, 8192)
	copy(old[4096-10:], "SWAPSPACE2")
	if err := os.WriteFile(f.path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.create(context.Background(), 512); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(f.path); err != nil || fi.Size() != 0 { // the fake fallocate writes nothing
		t.Fatalf("%v %v", fi, err)
	}
}
