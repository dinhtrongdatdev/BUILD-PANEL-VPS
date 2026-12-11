// Package remote stores backup files away from the VPS: on S3-compatible
// object storage or over SFTP. Every store holds flat file names inside
// the folder (or key prefix) it was configured with.
package remote

import (
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"time"
)

// Object is one stored file.
type Object struct {
	Name string
	Size int64
	Time time.Time
}

// Store is a place backups are copied to.
type Store interface {
	// Put stores size bytes of f (read from its start) as name.
	Put(ctx context.Context, name string, f *os.File, size int64) error
	// Get writes the file name to w.
	Get(ctx context.Context, name string, w io.Writer) error
	// Delete removes name; a missing file is not an error.
	Delete(ctx context.Context, name string) error
	// List returns the files in the store's folder.
	List(ctx context.Context) ([]Object, error)
	Close() error
}

var reName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,200}$`)

// ValidName checks a file name before it is used as a key or a path.
func ValidName(name string) error {
	if !reName.MatchString(name) {
		return errors.New("tên file không hợp lệ")
	}
	return nil
}

// testName is the file Test writes and removes.
const testName = ".vpanel-test"

// Test writes a small file to the store, reads the listing and removes the
// file: the credentials work and may write.
func Test(ctx context.Context, s Store) error {
	f, err := os.CreateTemp("", "vpanel-test-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	const body = "vpanel connection test\n"
	if _, err := f.WriteString(body); err != nil {
		return err
	}
	if err := s.Put(ctx, testName, f, int64(len(body))); err != nil {
		return err
	}
	if _, err := s.List(ctx); err != nil {
		return err
	}
	return s.Delete(ctx, testName)
}
