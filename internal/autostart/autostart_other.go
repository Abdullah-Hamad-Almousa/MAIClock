//go:build !linux && !windows

package autostart

import "runtime"

// DefaultManager reports autostart as unsupported on macOS and other Unix targets
// in the current build (macOS Login Items integration is not implemented yet).
func DefaultManager() Manager {
	note := "Login autostart is currently supported on Linux (XDG .desktop) and Windows (HKCU Run) only."
	if runtime.GOOS == "darwin" {
		note = "Login autostart on macOS is not implemented in this build (requires macOS Login Items / .app integration)."
	}
	return UnsupportedManager{
		Method: "unsupported",
		Note:   note,
	}
}
