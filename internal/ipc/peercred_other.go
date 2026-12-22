//go:build !linux && !darwin && !freebsd

package ipc

import "net"

func verifyPeerCreds(net.Conn) error {
	// Windows and other targets rely on owner-only ACLs and the 256-bit bearer token.
	return nil
}
