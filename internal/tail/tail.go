// Package tail reads the end of a log file, and what was appended since a
// previous read, without loading the whole file.
package tail

import (
	"bytes"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const maxRead = 2 << 20

var reCursor = regexp.MustCompile(`^f:([0-9]{1,15}):([0-9]{1,20})$`)

// Cursor encodes where a read stopped: the file's identity (inode or size
// marker) and the offset.
func cursor(id uint64, off int64) string {
	return "f:" + strconv.FormatInt(off, 10) + ":" + strconv.FormatUint(id, 10)
}

// ValidCursor reports whether s may have come from Read.
func ValidCursor(s string) bool { return s == "" || reCursor.MatchString(s) }

// Read returns up to lines complete lines. With after == "" they are the
// last lines of the file; with a cursor from an earlier call, only lines
// appended since (or the last lines again if the file was rotated or
// truncated). A missing file gives no lines and no error.
func Read(path string, lines int, after string) ([]string, string, error) {
	if lines <= 0 || lines > 2000 {
		lines = 200
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	if !fi.Mode().IsRegular() {
		return nil, "", errors.New("tail: not a regular file")
	}
	size, id := fi.Size(), fileID(fi)

	var from int64 = -1
	if m := reCursor.FindStringSubmatch(after); m != nil {
		off, _ := strconv.ParseInt(m[1], 10, 64)
		prev, _ := strconv.ParseUint(m[2], 10, 64)
		if prev == id && off <= size {
			from = off
		}
	}
	if from >= 0 {
		if size-from > maxRead {
			from = size - maxRead
		}
		buf := make([]byte, size-from)
		if _, err := f.ReadAt(buf, from); err != nil && err != io.EOF {
			return nil, "", err
		}
		// Only hand out complete lines; the rest is read next time.
		end := bytes.LastIndexByte(buf, '\n')
		if end < 0 {
			return []string{}, cursor(id, from), nil
		}
		return split(buf[:end+1], 0), cursor(id, from+int64(end)+1), nil
	}

	start := size - maxRead
	if start < 0 {
		start = 0
	}
	buf := make([]byte, size-start)
	if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
		return nil, "", err
	}
	if start > 0 {
		// Drop the partial first line.
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf, start = buf[i+1:], start+int64(i)+1
		}
	}
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 {
		return []string{}, cursor(id, start), nil
	}
	return split(buf[:end+1], lines), cursor(id, start+int64(end)+1), nil
}

// split returns the lines of b (which ends in a newline), keeping only the
// last keep when keep > 0. Invalid UTF-8 is replaced.
func split(b []byte, keep int) []string {
	all := strings.Split(strings.TrimSuffix(strings.ToValidUTF8(string(b), "�"), "\n"), "\n")
	if keep > 0 && len(all) > keep {
		all = all[len(all)-keep:]
	}
	for i, l := range all {
		all[i] = strings.TrimRight(l, "\r")
		if len(all[i]) > 8192 {
			all[i] = all[i][:8192] + "…"
		}
	}
	return all
}
