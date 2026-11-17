package autostart

import (
	"errors"
	"strings"
	"testing"
)

func TestUnsupportedManager(t *testing.T) {
	t.Parallel()

	m := UnsupportedManager{Method: "darwin_app", Note: "needs .app bundle"}
	capInfo := m.Capability()
	if capInfo.Supported {
		t.Fatalf("Capability.Supported = true, want false")
	}
	if capInfo.Method != "darwin_app" || !strings.Contains(capInfo.Note, ".app") {
		t.Fatalf("unexpected Capability: %+v", capInfo)
	}
	if err := m.Apply(false, ""); err != nil {
		t.Fatalf("Apply(false) unexpected error = %v", err)
	}
	if err := m.Apply(true, "/Applications/MAIClock.app/Contents/MacOS/maiclock"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Apply(true) err = %v, want ErrUnsupported", err)
	}
}

func TestFormatCommandsAndValidation(t *testing.T) {
	t.Parallel()

	execLine, err := FormatDesktopExec(`/opt/My Apps/maiclock%1$s`, `/tmp/cfg dir`)
	if err != nil {
		t.Fatalf("FormatDesktopExec error = %v", err)
	}
	want := `"/opt/My Apps/maiclock%%1\$s" --daemon --config-dir "/tmp/cfg dir"`
	if execLine != want {
		t.Fatalf("FormatDesktopExec = %q, want %q", execLine, want)
	}

	if _, err := ResolveExecutable("relative/maiclock"); err == nil {
		t.Fatal("expected error for relative executable path")
	}
	if _, err := ResolveExecutable("/tmp/bad\npath"); err == nil {
		t.Fatal("expected error for control characters in executable path")
	}
	if _, err := FormatDesktopExec("/usr/bin/maiclock", "/tmp/bad\x00dir"); err == nil {
		t.Fatal("expected error for control characters in configDir")
	}

	winCmd := FormatWindowsRunCommand(`C:\Program Files\MAIClock\maiclock.exe`, "")
	if winCmd != `"C:\Program Files\MAIClock\maiclock.exe" --daemon` {
		t.Fatalf("FormatWindowsRunCommand = %q", winCmd)
	}
}
