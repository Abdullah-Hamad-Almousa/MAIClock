//go:build linux || freebsd

package tray

import (
	"errors"
	"testing"
)

func TestPreflightSystrayMissingDBus(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")

	err := preflightSystray()
	if !errors.Is(err, ErrTrayUnavailable) {
		t.Fatalf("preflightSystray() error = %v, want ErrTrayUnavailable", err)
	}
}
