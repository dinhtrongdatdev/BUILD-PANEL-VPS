package traffic

import (
	"bufio"
	"bytes"
	"io"
	"os"
)

// Follower reads what was added to log files since the last look.
type Follower struct {
	files map[string]*position
	// First: how much of a file's end is read the first time it is seen.
	First int64
	// Max: the most read from one file in one look; past it the oldest of
	// the new lines are skipped (Skipped counts them in bytes).
	Max     int64
	Skipped int64
}

type position struct {
	fi  os.FileInfo
	off int64
}

func NewFollower() *Follower {
	return &Follower{files: map[string]*position{}, First: 8 << 20, Max: 32 << 20}
}

// Read calls fn with every whole line added to the file since the last
// call. A file that was rotated (a new file under the name) or truncated is
// read from its start.
func (f *Follower) Read(name string, fn func(line string)) error {
	fh, err := os.Open(name)
	if err != nil {
		delete(f.files, name)
		return err
	}
	defer fh.Close()
	fi, err := fh.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return err
	}
	pos, seen := f.files[name]
	start := int64(0)
	switch {
	case !seen:
		start = max(0, fi.Size()-f.First)
	case !os.SameFile(pos.fi, fi) || fi.Size() < pos.off:
		start = 0
	default:
		start = pos.off
	}
	if fi.Size()-start > f.Max {
		f.Skipped += fi.Size() - f.Max - start
		start = fi.Size() - f.Max
	}
	// Starting inside a line (first look, or skipped): drop its remainder.
	partial := start > 0 && (!seen || start != pos.off)
	if _, err := fh.Seek(start, io.SeekStart); err != nil {
		return err
	}
	r := bufio.NewReaderSize(io.LimitReader(fh, fi.Size()-start), 256<<10)
	off := start
	for {
		line, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			// A line longer than the buffer: skip it whole.
			off += int64(len(line))
			for err == bufio.ErrBufferFull {
				line, err = r.ReadSlice('\n')
				off += int64(len(line))
			}
			partial = false
			continue
		}
		if err != nil {
			break // EOF; an unfinished last line is read next time
		}
		off += int64(len(line))
		if partial {
			partial = false
			continue
		}
		fn(string(bytes.TrimRight(line, "\r\n")))
	}
	f.files[name] = &position{fi: fi, off: off}
	return nil
}

// Forget drops the files not in keep.
func (f *Follower) Forget(keep map[string]bool) {
	for name := range f.files {
		if !keep[name] {
			delete(f.files, name)
		}
	}
}
