//go:build !linux

package rpc

import "net"

// Peer credentials are a Linux feature. Other platforms are development-only
// and run with the peer check disabled (see NewServer's dev flag).
func peerUID(net.Conn) (uint32, bool) { return 0, false }

func umask(int) int { return 0 }
