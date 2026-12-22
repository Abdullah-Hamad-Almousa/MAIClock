//go:build darwin || freebsd

package ipc

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// xucredVersion matches XUCRED_VERSION (0) in macOS and FreeBSD <sys/ucred.h>.
const xucredVersion = 0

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
		cred, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if err != nil {
			credErr = fmt.Errorf("%w: LOCAL_PEERCRED failed: %v", ErrUnauthorized, err)
			return
		}
		if cred.Version != xucredVersion || cred.Uid != uint32(os.Getuid()) {
			credErr = fmt.Errorf("%w: peer uid %d (version %d) != %d", ErrUnauthorized, cred.Uid, cred.Version, os.Getuid())
		}
	}); err != nil {
		return fmt.Errorf("%w: inspect socket credentials: %v", ErrUnauthorized, err)
	}
	return credErr
}
