package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrimLog(t *testing.T) {
	p := filepath.Join(t.TempDir(), "update.log")
	var b strings.Builder
	for i := 0; i < 1000; i++ {
		b.WriteString("line number ")
		b.WriteString(strings.Repeat("x", 40))
		b.WriteString("\n")
	}
	os.WriteFile(p, []byte(b.String()), 0o600)

	trimLog(p, 1<<20, 4096) // under the limit: untouched
	if fi, _ := os.Stat(p); fi.Size() != int64(b.Len()) {
		t.Fatal("trimmed below the limit")
	}
	trimLog(p, 10000, 4096)
	got, _ := os.ReadFile(p)
	if len(got) > 4096+64 || !strings.HasPrefix(string(got), "… (bớt phần cũ)\nline number") || !strings.HasSuffix(string(got), "x\n") {
		t.Fatalf("%d bytes: %q…", len(got), string(got[:80]))
	}
	trimLog(filepath.Join(t.TempDir(), "missing"), 1, 1) // no panic
}
