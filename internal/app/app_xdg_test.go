//go:build linux || freebsd

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"maiclock/internal/audio"
	"maiclock/internal/autostart"
	"maiclock/internal/ipc"
	"maiclock/internal/notify"
)

func TestPhase9LinuxXDGAutostartDaemonEndToEnd(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	xdgAutostartDir := filepath.Join(dir, "xdg-autostart")
	mgr := autostart.NewLinuxManager(xdgAutostartDir, dir)

	ready := make(chan struct{})
	d := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		NoTray:          true,
		Autostart:       mgr,
		AutostartExe:    filepath.Join(dir, "maiclock"),
		Notifier:        notify.Nop{},
		Player:          audio.New(audio.Config{Backend: &fakeAudioBackend{}, IdleSuspendDelay: -1}),
		PersistDebounce: 10 * time.Millisecond,
		Ready:           ready,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	<-ready

	c, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("Dial error = %v", err)
	}
	var snap ipc.StateSnapshot
	if err := c.Call(ctx, ipc.CmdGetState, nil, &snap); err != nil {
		t.Fatalf("CmdGetState error = %v", err)
	}

	s := snap.State.Settings
	s.Autostart = true
	if err := c.Call(ctx, ipc.CmdSettingsUpdate, s, nil); err != nil {
		t.Fatalf("enable autostart error = %v", err)
	}

	desktopPath := filepath.Join(xdgAutostartDir, autostart.DesktopFileName)
	raw, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", desktopPath, err)
	}
	if !strings.Contains(string(raw), "Name=MAIClock") || !strings.Contains(string(raw), "--daemon") {
		t.Fatalf("unexpected desktop file content:\n%s", string(raw))
	}

	s.Autostart = false
	if err := c.Call(ctx, ipc.CmdSettingsUpdate, s, nil); err != nil {
		t.Fatalf("disable autostart error = %v", err)
	}
	if _, err := os.Stat(desktopPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected desktop entry removed, got stat err = %v", err)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run error = %v", err)
	}
}
