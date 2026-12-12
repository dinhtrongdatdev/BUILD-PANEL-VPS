//go:build !linux

package term

import "errors"

// Options describe the program to start on a new terminal.
type Options struct {
	Path string
	Args []string
	Env  []string
	Dir  string
	Cols int
	Rows int
}

// Proc is a program on a pseudo-terminal. Only Linux has one here; other
// platforms are for development and cannot start a terminal.
type Proc struct{}

var errUnsupported = errors.New("term: pseudo-terminals need Linux")

func Start(Options) (*Proc, error)      { return nil, errUnsupported }
func (*Proc) Read([]byte) (int, error)  { return 0, errUnsupported }
func (*Proc) Write([]byte) (int, error) { return 0, errUnsupported }
func (*Proc) Resize(int, int) error     { return errUnsupported }
func (*Proc) Pid() int                  { return 0 }
func (*Proc) Done() <-chan struct{}     { return nil }
func (*Proc) Close() error              { return nil }
func Supported() error                  { return errUnsupported }
