//go:build darwin

package autostart

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DarwinManager manages ~/Library/LaunchAgents/io.maiclock.app.plist.
type DarwinManager struct {
	agentsDir string
	configDir string
}

// DefaultManager returns a LaunchAgent autostart manager targeting
// ~/Library/LaunchAgents, or an UnsupportedManager if the home directory
// cannot be determined.
func DefaultManager() Manager {
	home, err := os.UserHomeDir()
	if err != nil {
		return UnsupportedManager{
			Method: "darwin_launch_agent",
			Note:   fmt.Sprintf("Cannot locate user home directory for LaunchAgents (%v).", err),
		}
	}
	return NewDarwinManager(filepath.Join(home, "Library", "LaunchAgents"), "")
}

// NewDarwinManager targets a specific LaunchAgents directory (for production or tests).
// When configDir is non-empty, "--config-dir <configDir>" is included in ProgramArguments.
func NewDarwinManager(agentsDir, configDir string) Manager {
	dir := strings.TrimSpace(agentsDir)
	if dir == "" {
		return UnsupportedManager{
			Method: "darwin_launch_agent",
			Note:   "LaunchAgents directory is empty.",
		}
	}
	return &DarwinManager{
		agentsDir: filepath.Clean(dir),
		configDir: strings.TrimSpace(configDir),
	}
}

// Path returns the managed LaunchAgent plist file path.
func (m *DarwinManager) Path() string {
	return filepath.Join(m.agentsDir, LaunchAgentFileName)
}

// Capability reports macOS LaunchAgent autostart support details.
func (m *DarwinManager) Capability() Capability {
	return Capability{
		Supported: true,
		Method:    "darwin_launch_agent",
		Note:      fmt.Sprintf("Manages LaunchAgent %s (--daemon).", m.Path()),
	}
}

// Apply creates/updates or removes io.maiclock.app.plist in the LaunchAgents directory.
func (m *DarwinManager) Apply(enabled bool, exePath string) error {
	target := m.Path()
	if !enabled {
		err := os.Remove(target)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}

	exe, err := ResolveExecutable(exePath)
	if err != nil {
		return err
	}
	args := []string{exe, "--daemon"}
	if m.configDir != "" {
		if err := validatePathString("config dir", m.configDir); err != nil {
			return err
		}
		args = append(args, "--config-dir", filepath.Clean(m.configDir))
	}

	body := FormatLaunchAgentPlist(LaunchAgentLabel, args)
	if err := os.MkdirAll(m.agentsDir, 0o755); err != nil {
		return fmt.Errorf("create LaunchAgents dir: %w", err)
	}
	return writeFileAtomic(target, []byte(body), 0o644)
}
