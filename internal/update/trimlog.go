package update

import (
	"bytes"
	"io"
	"os"
)

// The update log is cut back to its last keepLog bytes once it passes
// maxLog: dozens of updates' worth either way.
const (
	maxLog  = 256 << 10
	keepLog = 128 << 10
)

// trimLog cuts the file at path back to its last keep bytes (starting at a
// whole line) when it is larger than max. Errors are ignored: a log that
// cannot be trimmed is still better than an update that does not run.
func trimLog(path string, max, keep int64) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() <= max {
		return
	}
	tail := make([]byte, keep)
	n, err := f.ReadAt(tail, fi.Size()-keep)
	if err != nil && err != io.EOF {
		return
	}
	tail = tail[:n]
	if i := bytes.IndexByte(tail, '\n'); i >= 0 {
		tail = tail[i+1:]
	}
	if f.Truncate(0) != nil {
		return
	}
	_, _ = f.WriteAt(append([]byte("… (bớt phần cũ)\n"), tail...), 0)
}
