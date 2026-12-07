package tail

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRead(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.log")
	if l, c, err := Read(p, 10, ""); err != nil || len(l) != 0 || c != "" {
		t.Fatalf("missing file: %v %q %v", l, c, err)
	}
	var b strings.Builder
	for i := 0; i < 50; i++ {
		b.WriteString("line ")
		b.WriteString(strings.Repeat("x", i%3))
		b.WriteString("\n")
	}
	os.WriteFile(p, []byte(b.String()+"partial"), 0o644)
	lines, cur, err := Read(p, 10, "")
	if err != nil || len(lines) != 10 || cur == "" || !ValidCursor(cur) {
		t.Fatalf("tail: %d %q %v", len(lines), cur, err)
	}
	// Nothing new yet (the partial line is not handed out).
	if l, c, _ := Read(p, 10, cur); len(l) != 0 || c != cur {
		t.Fatalf("no news: %v %q", l, c)
	}
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(" now done\nnext\n")
	f.Close()
	l, c2, _ := Read(p, 10, cur)
	if len(l) != 2 || l[0] != "partial now done" || l[1] != "next" || c2 == cur {
		t.Fatalf("appended: %v %q", l, c2)
	}
	// Truncated (rotated): the last lines again.
	os.WriteFile(p, []byte("fresh\n"), 0o644)
	if l, _, _ := Read(p, 10, c2); len(l) != 1 || l[0] != "fresh" {
		t.Fatalf("after truncation: %v", l)
	}
	for _, bad := range []string{"x", "f:1", "f:-1:2", "f:1:2;rm"} {
		if ValidCursor(bad) {
			t.Errorf("cursor %q accepted", bad)
		}
	}
}
