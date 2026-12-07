//go:build linux

package tail

import (
	"os"
	"syscall"
)

// fileID is the inode: a rotated log is a new file with a new inode.
func fileID(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}
