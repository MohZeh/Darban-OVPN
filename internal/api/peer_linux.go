//go:build linux

package api

import (
	"os"
	"syscall"
)

// peerUID is the uid of the process at the other end of f, a connected Unix socket (SO_PEERCRED): the kernel's
// answer, which the peer cannot choose.
func peerUID(f *os.File) (int, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return -1, err
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return -1, err
	}
	if credErr != nil {
		return -1, credErr
	}
	return int(cred.Uid), nil
}
