// Package autostart manages optional user login autostart entries for the
// MAIClock background daemon across desktop platforms where supported.
//
// Platform behavior:
//   - Linux: manages a Freedesktop XDG desktop entry at
//     $XDG_CONFIG_HOME/autostart/maiclock.desktop (verified in tests; requires
//     an XDG-compliant desktop session at login).
//   - Windows: manages HKCU\Software\Microsoft\Windows\CurrentVersion\Run\MAIClock
//     via golang.org/x/sys/windows/registry (cross-compiles with CGO_ENABLED=0;
//     not verified on live Windows hardware from this Linux host).
//   - macOS and other targets: reports Supported=false with ErrUnsupported
//     until Phase 11 .app bundle / Login Items packaging is implemented.
package autostart

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrUnsupported indicates login autostart is unavailable on this platform or session.
var ErrUnsupported = errors.New("autostart: not supported on this platform")

// Capability describes whether login autostart can be configured in the active environment.
type Capability struct {
	Supported bool   `json:"supported"`
	Method    string `json:"method,omitempty"`
	Note      string `json:"note,omitempty"`
}

// Manager applies or removes login autostart configuration for MAIClock.
type Manager interface {
	Capability() Capability
	Apply(enabled bool, exePath string) error
}

// UnsupportedManager implements Manager for environments without autostart support.
type UnsupportedManager struct {
	Method string
	Note   string
}

// Capability reports Supported=false with the configured Method and Note.
func (u UnsupportedManager) Capability() Capability {
	method := strings.TrimSpace(u.Method)
	if method == "" {
		method = "unsupported"
	}
	note := strings.TrimSpace(u.Note)
	if note == "" {
		note = "Login autostart is not supported in this environment."
	}
	return Capability{
		Supported: false,
		Method:    method,
		Note:      note,
	}
}

// Apply succeeds when disabling and returns ErrUnsupported when enabling.
func (u UnsupportedManager) Apply(enabled bool, _ string) error {
	if !enabled {
		return nil
	}
	capInfo := u.Capability()
	return fmt.Errorf("%w: %s", ErrUnsupported, capInfo.Note)
}

// ResolveExecutable validates override or resolves os.Executable() to a clean path.
func ResolveExecutable(override string) (string, error) {
	p := strings.TrimSpace(override)
	if p == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("locate executable: %w", err)
		}
		p = exe
	}
	if err := validatePathString("executable path", p); err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("executable path %q must be absolute", p)
	}
	return filepath.Clean(p), nil
}

func validatePathString(field, s string) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("%s is empty", field)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%s is not valid UTF-8", field)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return fmt.Errorf("%s contains control characters", field)
		}
	}
	return nil
}

// FormatDesktopExec formats an XDG Desktop Entry Exec command line for launching
// the MAIClock background daemon.
func FormatDesktopExec(exePath, configDir string) (string, error) {
	if err := validatePathString("executable path", exePath); err != nil {
		return "", err
	}
	args := []string{quoteDesktopArg(exePath), "--daemon"}
	if strings.TrimSpace(configDir) != "" {
		if err := validatePathString("config dir", configDir); err != nil {
			return "", err
		}
		args = append(args, "--config-dir", quoteDesktopArg(filepath.Clean(configDir)))
	}
	return strings.Join(args, " "), nil
}

// quoteDesktopArg quotes and escapes a single Exec argument according to the
// Freedesktop Desktop Entry specification (escaping ", `, $, \, and %).
func quoteDesktopArg(arg string) string {
	var b strings.Builder
	b.Grow(len(arg) + 4)
	b.WriteByte('"')
	for i := 0; i < len(arg); i++ {
		c := arg[i]
		switch c {
		case '"', '`', '$', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '%':
			b.WriteString("%%")
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// FormatWindowsRunCommand formats a Windows Run registry command line string.
func FormatWindowsRunCommand(exePath, configDir string) string {
	cmd := fmt.Sprintf(`"%s" --daemon`, strings.ReplaceAll(exePath, `"`, `\"`))
	if strings.TrimSpace(configDir) != "" {
		cmd += fmt.Sprintf(` --config-dir "%s"`, strings.ReplaceAll(filepath.Clean(configDir), `"`, `\"`))
	}
	return cmd
}
