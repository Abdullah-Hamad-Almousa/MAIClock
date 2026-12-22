//go:build linux || freebsd

package tray

import (
	"fmt"
	"os"

	"github.com/godbus/dbus/v5"
)

// preflightSystray checks session D-Bus availability before fyne.io/systray runs.
// In fyne.io/systray v1.12.2, a failed dbus.SessionBus() leaves instance.conn nil
// and causes nativeEnd() to panic on Quit.
func preflightSystray() error {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return fmt.Errorf("%w: DBUS_SESSION_BUS_ADDRESS is not set", ErrTrayUnavailable)
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("%w: session dbus unavailable: %v", ErrTrayUnavailable, err)
	}
	_ = conn.Close()
	return nil
}
