//go:build linux

package ipc

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

func verifyPeerCreds(conn net.Conn) error {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return nil
	}
	rc, err := uc.SyscallConn()
	if err != nil {
		return fmt.Errorf("%w: peer credentials unavailable: %v", ErrUnauthorized, err)
	}
	var credErr error
	if err := rc.Control(func(fd uintptr) {
		ucred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if err != nil {
			credErr = fmt.Errorf("%w: SO_PEERCRED failed: %v", ErrUnauthorized, err)
			return
		}
		if ucred.Uid != uint32(os.Getuid()) {
			credErr = fmt.Errorf("%w: peer uid %d != %d", ErrUnauthorized, ucred.Uid, os.Getuid())
		}
	}); err != nil {
		return fmt.Errorf("%w: inspect socket credentials: %v", ErrUnauthorized, err)
	}
	return credErr
}
