// Package autostart manages optional user login autostart entries for the
// MAIClock background daemon across desktop platforms where supported.
//
// Platform behavior:
//   - Linux & FreeBSD: manages a Freedesktop XDG desktop entry at
//     $XDG_CONFIG_HOME/autostart/maiclock.desktop (verified in tests; requires
//     an XDG-compliant desktop session at login).
//   - Windows: manages HKCU\Software\Microsoft\Windows\CurrentVersion\Run\MAIClock
//     via golang.org/x/sys/windows/registry.
//   - macOS: manages a per-user LaunchAgent plist at
//     ~/Library/LaunchAgents/io.maiclock.app.plist.
//   - Other targets: reports Supported=false with ErrUnsupported.
package autostart

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path"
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
		args = append(args, "--config-dir", quoteDesktopArg(path.Clean(configDir)))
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

// LaunchAgentLabel is the macOS LaunchAgent label matching Info.plist CFBundleIdentifier.
const LaunchAgentLabel = "io.maiclock.app"

// LaunchAgentFileName is the macOS LaunchAgent plist filename managed by MAIClock.
const LaunchAgentFileName = LaunchAgentLabel + ".plist"

// FormatLaunchAgentPlist renders a per-user macOS LaunchAgent property list
// with proper XML escaping via encoding/xml.
func FormatLaunchAgentPlist(label string, args []string) string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	b.WriteString("<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n")
	b.WriteString("<plist version=\"1.0\">\n")
	b.WriteString("<dict>\n")
	b.WriteString("\t<key>Label</key>\n")
	b.WriteString("\t<string>")
	_ = xml.EscapeText(&b, []byte(label))
	b.WriteString("</string>\n")
	b.WriteString("\t<key>ProgramArguments</key>\n")
	b.WriteString("\t<array>\n")
	for _, arg := range args {
		b.WriteString("\t\t<string>")
		_ = xml.EscapeText(&b, []byte(arg))
		b.WriteString("</string>\n")
	}
	b.WriteString("\t</array>\n")
	b.WriteString("\t<key>RunAtLoad</key>\n")
	b.WriteString("\t<true/>\n")
	b.WriteString("\t<key>KeepAlive</key>\n")
	b.WriteString("\t<false/>\n")
	b.WriteString("\t<key>ProcessType</key>\n")
	b.WriteString("\t<string>Interactive</string>\n")
	b.WriteString("\t<key>LimitLoadToSessionType</key>\n")
	b.WriteString("\t<string>Aqua</string>\n")
	b.WriteString("</dict>\n")
	b.WriteString("</plist>\n")
	return b.String()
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
