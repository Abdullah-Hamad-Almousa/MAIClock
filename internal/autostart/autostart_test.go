package autostart

import (
	"encoding/xml"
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

func TestFormatLaunchAgentPlist(t *testing.T) {
	t.Parallel()

	args := []string{
		`/Applications/MAI & <Clock>.app/Contents/MacOS/maiclock`,
		"--daemon",
		"--config-dir",
		`/Users/test's "home"/Library/Application Support/maiclock`,
	}
	plist := FormatLaunchAgentPlist(LaunchAgentLabel, args)

	for _, needle := range []string{
		"<key>Label</key>",
		"<string>" + LaunchAgentLabel + "</string>",
		"<key>ProgramArguments</key>",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>KeepAlive</key>\n\t<false/>",
		"<key>ProcessType</key>\n\t<string>Interactive</string>",
		"<key>LimitLoadToSessionType</key>\n\t<string>Aqua</string>",
		"MAI &amp; &lt;Clock&gt;.app",
		"&#39;s &#34;home&#34;",
	} {
		if !strings.Contains(plist, needle) {
			t.Errorf("plist missing %q:\n%s", needle, plist)
		}
	}

	// Ensure the generated document is well-formed XML.
	dec := xml.NewDecoder(strings.NewReader(plist))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("plist is not valid XML: %v\n%s", err, plist)
		}
	}
}
