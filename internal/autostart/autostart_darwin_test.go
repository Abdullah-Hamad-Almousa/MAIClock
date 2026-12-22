//go:build darwin

package autostart

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDarwinAutostartLifecycle(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "LaunchAgents")
	cfgDir := filepath.Join(t.TempDir(), "config & prefs")
	mgr := NewDarwinManager(dir, cfgDir)

	capInfo := mgr.Capability()
	if !capInfo.Supported || capInfo.Method != "darwin_launch_agent" {
		t.Fatalf("unexpected macOS capability: %+v", capInfo)
	}

	// Disabling when no plist exists is an idempotent no-op.
	if err := mgr.Apply(false, ""); err != nil {
		t.Fatalf("initial Apply(false) error = %v", err)
	}

	exe := `/Applications/MAI & Clock.app/Contents/MacOS/maiclock`
	if err := mgr.Apply(true, exe); err != nil {
		t.Fatalf("Apply(true) error = %v", err)
	}

	plistPath := filepath.Join(dir, LaunchAgentFileName)
	fi, err := os.Stat(plistPath)
	if err != nil {
		t.Fatalf("Stat(%s) error = %v", plistPath, err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("plist mode = %o, want 644", fi.Mode().Perm())
	}

	raw, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", plistPath, err)
	}
	body := string(raw)
	for _, needle := range []string{
		"<string>" + LaunchAgentLabel + "</string>",
		"MAI &amp; Clock.app/Contents/MacOS/maiclock",
		"<string>--daemon</string>",
		"<string>--config-dir</string>",
		"config &amp; prefs",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>KeepAlive</key>\n\t<false/>",
		"<key>ProcessType</key>\n\t<string>Interactive</string>",
		"<key>LimitLoadToSessionType</key>\n\t<string>Aqua</string>",
	} {
		if !strings.Contains(body, needle) {
			t.Errorf("plist missing %q:\n%s", needle, body)
		}
	}

	dec := xml.NewDecoder(strings.NewReader(body))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("plist is invalid XML: %v\n%s", err, body)
		}
	}

	// Updating with a different executable replaces atomically.
	if err := mgr.Apply(true, "/usr/local/bin/maiclock"); err != nil {
		t.Fatalf("second Apply(true) error = %v", err)
	}
	raw2, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("ReadFile after overwrite error = %v", err)
	}
	if !strings.Contains(string(raw2), "<string>/usr/local/bin/maiclock</string>") {
		t.Fatalf("updated plist unexpected:\n%s", string(raw2))
	}

	// Disabling removes the plist cleanly, and repeating stays idempotent.
	if err := mgr.Apply(false, ""); err != nil {
		t.Fatalf("Apply(false) error = %v", err)
	}
	if _, err := os.Stat(plistPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected plist removed, stat err = %v", err)
	}
	if err := mgr.Apply(false, ""); err != nil {
		t.Fatalf("idempotent Apply(false) error = %v", err)
	}
}
