//go:build !linux && !freebsd && !darwin && !windows

package autostart

// DefaultManager reports autostart as unsupported on other targets.
func DefaultManager() Manager {
	return UnsupportedManager{
		Method: "unsupported",
		Note:   "Login autostart is supported on Linux/FreeBSD (XDG .desktop), macOS (LaunchAgent), and Windows (HKCU Run) only.",
	}
}
