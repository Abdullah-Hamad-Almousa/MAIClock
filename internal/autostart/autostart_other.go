//go:build !linux && !windows

package autostart

import "runtime"

// DefaultManager reports autostart as unsupported on macOS and other Unix targets
// in the current build (macOS Login Items require Phase 11 .app packaging).
func DefaultManager() Manager {
	note := "Login autostart is currently supported on Linux (XDG .desktop) and Windows (HKCU Run) only."
	if runtime.GOOS == "darwin" {
		note = "Autostart on macOS is not supported without a packaged .app bundle (Phase 11 Login Items)."
	}
	return UnsupportedManager{
		Method: "unsupported",
		Note:   note,
	}
}
