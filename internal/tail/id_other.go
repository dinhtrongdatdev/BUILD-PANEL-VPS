//go:build !linux

package tail

import "os"

// Development machines: no inode; rotation is detected by size only.
func fileID(os.FileInfo) uint64 { return 0 }
