//go:build linux || freebsd

package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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

func TestLinuxAutostartAppImageEnv(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("APPIMAGE env handling is Linux-specific")
	}
	dir := filepath.Join(t.TempDir(), "autostart")
	mgr := NewLinuxManager(dir, "")

	appImagePath := "/home/user/Applications/MAIClock-0.1.0-x86_64.AppImage"
	t.Setenv("APPIMAGE", appImagePath)

	// When exePath is empty, APPIMAGE is used instead of ephemeral /tmp/.mount_* path.
	if err := mgr.Apply(true, ""); err != nil {
		t.Fatalf("Apply(true, \"\") with APPIMAGE error = %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, DesktopFileName))
	if err != nil {
		t.Fatalf("ReadFile error = %v", err)
	}
	if !strings.Contains(string(raw), `Exec="`+appImagePath+`" --daemon`) {
		t.Fatalf("expected APPIMAGE in Exec=, got:\n%s", string(raw))
	}

	// Explicit exePath takes precedence over APPIMAGE.
	if err := mgr.Apply(true, "/usr/bin/maiclock"); err != nil {
		t.Fatalf("Apply(true, explicit) error = %v", err)
	}
	raw2, err := os.ReadFile(filepath.Join(dir, DesktopFileName))
	if err != nil {
		t.Fatalf("ReadFile error = %v", err)
	}
	if !strings.Contains(string(raw2), `Exec="/usr/bin/maiclock" --daemon`) {
		t.Fatalf("expected explicit exePath to take precedence, got:\n%s", string(raw2))
	}
}

func TestLinuxDefaultManagerFlatpakUnsupported(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Flatpak detection is Linux-specific")
	}
	tmpInfo := filepath.Join(t.TempDir(), ".flatpak-info")
	if err := os.WriteFile(tmpInfo, []byte("[Application]\nname=io.maiclock.app\n"), 0o644); err != nil {
		t.Fatalf("WriteFile error = %v", err)
	}

	orig := flatpakInfoPath
	flatpakInfoPath = tmpInfo
	t.Cleanup(func() { flatpakInfoPath = orig })

	mgr := DefaultManager()
	capInfo := mgr.Capability()
	if capInfo.Supported {
		t.Fatalf("expected Supported=false inside Flatpak, got %+v", capInfo)
	}
	if capInfo.Method != "flatpak" {
		t.Fatalf("expected Method=flatpak, got %+v", capInfo)
	}
	if err := mgr.Apply(true, "/app/bin/maiclock"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported inside Flatpak, got %v", err)
	}
}
