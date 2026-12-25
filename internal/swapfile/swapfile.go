// Package swapfile gives a VPS without swap a swap file, and keeps it across
// reboots through /etc/fstab. The installer and the System page share it.
package swapfile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"vpanel/internal/execx"
)

// Path is the swap file the panel creates.
const Path = "/swapfile"

const fstabPath = "/etc/fstab"

// ErrOccupied: something that is not a swap file already has the name.
var ErrOccupied = errors.New(Path + " đã tồn tại và không phải file swap, panel không ghi đè")

// Exists reports whether something already has the swap file's name.
func Exists() bool {
	_, err := os.Lstat(Path)
	return err == nil
}

type creator struct {
	path, fstab string
	run         func(ctx context.Context, name string, args ...string) error
	log         func(format string, a ...any)
}

// Create makes a swap file of mb megabytes, switches it on and adds it to
// /etc/fstab. The caller has checked that no swap is active, so a swap file
// left there by an earlier one is unused and is replaced; anything else with
// that name is left alone.
func Create(ctx context.Context, run *execx.Runner, mb int, log func(format string, a ...any)) error {
	c := creator{path: Path, fstab: fstabPath, log: log, run: func(ctx context.Context, name string, args ...string) error {
		_, err := run.Run(ctx, name, args...)
		return err
	}}
	return c.create(ctx, mb)
}

func (c creator) create(ctx context.Context, mb int) error {
	if fi, err := os.Lstat(c.path); err == nil {
		if !fi.Mode().IsRegular() || !isSwap(c.path) {
			return ErrOccupied
		}
		c.log("Xóa file swap cũ không còn dùng: %s", c.path)
		if err := os.Remove(c.path); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	// Created here with 0600, so that what is swapped out is never
	// readable by others, not even for a moment.
	f, err := os.OpenFile(c.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	for _, cmd := range [][]string{
		{"fallocate", "-l", fmt.Sprintf("%dM", mb), c.path},
		{"mkswap", c.path},
		{"swapon", c.path},
	} {
		c.log("$ %s", strings.Join(cmd, " "))
		if err := c.run(ctx, cmd[0], cmd[1:]...); err != nil {
			os.Remove(c.path)
			return err
		}
	}
	c.log("Ghi vào %s để swap tự bật lại sau khi khởi động lại VPS", c.fstab)
	if err := c.persist(); err != nil {
		return fmt.Errorf("swap đã bật nhưng không ghi được %s, nên sẽ mất sau khi khởi động lại VPS: %w", c.fstab, err)
	}
	return nil
}

// persist adds the swap file to fstab unless a line already mounts it.
func (c creator) persist() error {
	b, err := os.ReadFile(c.fstab)
	if err != nil {
		return err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 3 && f[0] == c.path && f[2] == "swap" {
			return nil
		}
	}
	line := c.path + " none swap sw 0 0\n"
	if len(b) > 0 && b[len(b)-1] != '\n' {
		line = "\n" + line
	}
	f, err := os.OpenFile(c.fstab, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(line); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// isSwap looks for the signature mkswap leaves at the end of the first page,
// for each page size Linux uses.
func isSwap(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	sig := make([]byte, 10)
	for _, page := range []int64{4 << 10, 16 << 10, 64 << 10} {
		if _, err := f.ReadAt(sig, page-10); err == nil && bytes.Equal(sig, []byte("SWAPSPACE2")) {
			return true
		}
	}
	return false
}
