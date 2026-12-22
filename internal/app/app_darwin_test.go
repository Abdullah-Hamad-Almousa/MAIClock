//go:build darwin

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

func TestDarwinLaunchAgentAutostartDaemonEndToEnd(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	agentsDir := filepath.Join(dir, "LaunchAgents")
	mgr := autostart.NewDarwinManager(agentsDir, dir)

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

	plistPath := filepath.Join(agentsDir, autostart.LaunchAgentFileName)
	raw, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", plistPath, err)
	}
	body := string(raw)
	if !strings.Contains(body, autostart.LaunchAgentLabel) || !strings.Contains(body, "--daemon") {
		t.Fatalf("unexpected LaunchAgent plist content:\n%s", body)
	}

	s.Autostart = false
	if err := c.Call(ctx, ipc.CmdSettingsUpdate, s, nil); err != nil {
		t.Fatalf("disable autostart error = %v", err)
	}
	if _, err := os.Stat(plistPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected LaunchAgent plist removed, got stat err = %v", err)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run error = %v", err)
	}
}
