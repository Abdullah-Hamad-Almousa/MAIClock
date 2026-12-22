//go:build linux

package autostart

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DesktopFileName is the XDG autostart desktop entry name managed by MAIClock.
const DesktopFileName = "maiclock.desktop"

var flatpakInfoPath = "/.flatpak-info"

func isFlatpak() bool {
	_, err := os.Stat(flatpakInfoPath)
	return err == nil
}

// LinuxManager manages $XDG_CONFIG_HOME/autostart/maiclock.desktop.
type LinuxManager struct {
	autostartDir string
	configDir    string
}

// DefaultManager returns an XDG autostart manager targeting <UserConfigDir>/autostart,
// or an UnsupportedManager when running inside Flatpak or when the user config
// directory cannot be determined.
func DefaultManager() Manager {
	if isFlatpak() {
		return UnsupportedManager{
			Method: "flatpak",
			Note:   "Inside Flatpak, configure autostart via your desktop's Startup Applications (flatpak run io.maiclock.app --daemon).",
		}
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return UnsupportedManager{
			Method: "xdg_desktop",
			Note:   fmt.Sprintf("Cannot locate user config directory for autostart (%v).", err),
		}
	}
	return NewLinuxManager(filepath.Join(cfgDir, "autostart"), "")
}

// NewLinuxManager targets a specific XDG autostart directory (for production or tests).
// When configDir is non-empty, "--config-dir <configDir>" is included in Exec=.
func NewLinuxManager(autostartDir, configDir string) Manager {
	dir := strings.TrimSpace(autostartDir)
	if dir == "" {
		return UnsupportedManager{
			Method: "xdg_desktop",
			Note:   "Autostart directory is empty.",
		}
	}
	return &LinuxManager{
		autostartDir: filepath.Clean(dir),
		configDir:    strings.TrimSpace(configDir),
	}
}

// Path returns the managed .desktop file path.
func (m *LinuxManager) Path() string {
	return filepath.Join(m.autostartDir, DesktopFileName)
}

// Capability reports Linux XDG autostart support details.
func (m *LinuxManager) Capability() Capability {
	return Capability{
		Supported: true,
		Method:    "xdg_desktop",
		Note:      fmt.Sprintf("Manages XDG entry %s (--daemon); requires a Freedesktop XDG-compatible desktop session.", m.Path()),
	}
}

// Apply creates/updates or removes maiclock.desktop in the autostart directory.
func (m *LinuxManager) Apply(enabled bool, exePath string) error {
	target := m.Path()
	if !enabled {
		err := os.Remove(target)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}

	if strings.TrimSpace(exePath) == "" {
		if appImage := strings.TrimSpace(os.Getenv("APPIMAGE")); appImage != "" {
			exePath = appImage
		}
	}

	exe, err := ResolveExecutable(exePath)
	if err != nil {
		return err
	}
	execCmd, err := FormatDesktopExec(exe, m.configDir)
	if err != nil {
		return err
	}

	body := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=MAIClock
Comment=Lightweight multi-timer desktop clock
Exec=%s
Terminal=false
X-GNOME-Autostart-enabled=true
Categories=Utility;Clock;
`, execCmd)

	if err := os.MkdirAll(m.autostartDir, 0o755); err != nil {
		return fmt.Errorf("create autostart dir: %w", err)
	}
	return writeFileAtomic(target, []byte(body), 0o644)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "maiclock-autostart-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
