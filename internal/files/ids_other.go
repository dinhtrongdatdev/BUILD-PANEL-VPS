//go:build !linux

package files

import "io/fs"

// Ownership is a Linux matter; development machines report none.
func ids(fs.FileInfo) (uid, gid uint32, ok bool) { return 0, 0, false }
