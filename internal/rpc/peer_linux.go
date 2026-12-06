//go:build linux

package rpc

import (
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// peerUID asks the kernel which uid owns the process on the other end of a
// unix socket. The answer cannot be forged by the peer.
func peerUID(c net.Conn) (uint32, bool) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, false
	}
	var cred *unix.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil || cerr != nil || cred == nil {
		return 0, false
	}
	return cred.Uid, true
}

func umask(mask int) int { return syscall.Umask(mask) }
