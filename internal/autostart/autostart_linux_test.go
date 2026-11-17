//go:build linux

package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinuxAutostartLifecycle(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "autostart")
	cfgDir := filepath.Join(t.TempDir(), "config")
	mgr := NewLinuxManager(dir, cfgDir)

	capInfo := mgr.Capability()
	if !capInfo.Supported || capInfo.Method != "xdg_desktop" {
		t.Fatalf("unexpected Linux capability: %+v", capInfo)
	}

	// Disabling when no file exists is an idempotent no-op.
	if err := mgr.Apply(false, ""); err != nil {
		t.Fatalf("initial Apply(false) error = %v", err)
	}

	exe := `/tmp/MAIClock Bin/maiclock`
	if err := mgr.Apply(true, exe); err != nil {
		t.Fatalf("Apply(true) error = %v", err)
	}

	desktopPath := filepath.Join(dir, DesktopFileName)
	raw, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", desktopPath, err)
	}
	body := string(raw)
	for _, needle := range []string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=MAIClock",
		`Exec="/tmp/MAIClock Bin/maiclock" --daemon --config-dir`,
		"Terminal=false",
		"X-GNOME-Autostart-enabled=true",
	} {
		if !strings.Contains(body, needle) {
			t.Errorf("desktop file missing %q:\n%s", needle, body)
		}
	}

	// Updating with a different executable replaces atomically.
	if err := mgr.Apply(true, "/usr/local/bin/maiclock"); err != nil {
		t.Fatalf("second Apply(true) error = %v", err)
	}
	raw2, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatalf("ReadFile after overwrite error = %v", err)
	}
	if !strings.Contains(string(raw2), `Exec="/usr/local/bin/maiclock" --daemon`) {
		t.Fatalf("updated desktop file unexpected:\n%s", string(raw2))
	}

	// Disabling removes the file cleanly, and repeating Apply(false) stays idempotent.
	if err := mgr.Apply(false, ""); err != nil {
		t.Fatalf("Apply(false) error = %v", err)
	}
	if _, err := os.Stat(desktopPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected desktop file removed, stat err = %v", err)
	}
	if err := mgr.Apply(false, ""); err != nil {
		t.Fatalf("idempotent Apply(false) error = %v", err)
	}
}
