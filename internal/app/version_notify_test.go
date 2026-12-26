package app

import (
	"context"
	"sync"
	"testing"
	"time"

	"maiclock/internal/audio"
	"maiclock/internal/autostart"
	"maiclock/internal/ipc"
	"maiclock/internal/notify"
	"maiclock/internal/tray"
)

func TestVersionMetadata(t *testing.T) {
	origV, origC, origD := version, commit, buildDate
	t.Cleanup(func() {
		version, commit, buildDate = origV, origC, origD
	})

	version, commit, buildDate = "0.2.0", "", ""
	if got := Version(); got != "0.2.0" {
		t.Fatalf("Version() = %q, want 0.2.0", got)
	}
	if got := Commit(); got != "" {
		t.Fatalf("Commit() = %q, want empty", got)
	}
	if got := BuildDate(); got != "" {
		t.Fatalf("BuildDate() = %q, want empty", got)
	}
	if got := FullVersion(); got != "0.2.0" {
		t.Fatalf("FullVersion() = %q, want 0.2.0", got)
	}

	commit = "abc1234"
	if got := FullVersion(); got != "0.2.0 (abc1234)" {
		t.Fatalf("FullVersion() with commit = %q, want 0.2.0 (abc1234)", got)
	}

	buildDate = "2026-12-22T05:00:00Z"
	if got := FullVersion(); got != "0.2.0 (abc1234, 2026-12-22T05:00:00Z)" {
		t.Fatalf("FullVersion() with commit+date = %q", got)
	}
}

type blockingNotifier struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingNotifier) Notify(notify.Notice) error {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return nil
}

func TestNotifyDoesNotBlockAlertAudio(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	bn := &blockingNotifier{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(bn.release) }) }
	defer release()

	ab := &fakeAudioBackend{}
	ready := make(chan struct{})
	d := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		NoTray:          true,
		Notifier:        bn,
		Player:          audio.New(audio.Config{Backend: ab, IdleSuspendDelay: -1}),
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
	if err := c.Call(ctx, ipc.CmdTimerAdd, ipc.TimerAddParams{
		Label:            "FastAlert",
		Total:            25 * time.Millisecond,
		StartImmediately: true,
	}, nil); err != nil {
		t.Fatalf("timer.add error = %v", err)
	}

	select {
	case <-bn.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for blocking notifier to start")
	}

	// Alert sound must already be triggered even while Notify() is still blocked.
	if ab.PlayCount() < 1 {
		t.Fatalf("PlayCount() = %d while notifier is blocked, want >= 1", ab.PlayCount())
	}

	// Daemon IPC must remain responsive while Notify() is still blocked.
	var st ipc.StatusPayload
	if err := c.Call(ctx, ipc.CmdStatus, nil, &st); err != nil {
		t.Fatalf("CmdStatus failed while notifier blocked: %v", err)
	}

	release()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run error = %v", err)
	}
}

func TestDaemonTrayToggleAutostart(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	hb := tray.NewHeadlessBackend()
	var (
		mu       sync.Mutex
		applyLog []bool
	)
	asMgr := &stubAutostartManager{
		cap: autostart.Capability{Supported: true, Method: "stub"},
		onApply: func(enabled bool, _ string) error {
			mu.Lock()
			applyLog = append(applyLog, enabled)
			mu.Unlock()
			return nil
		},
	}

	ready := make(chan struct{})
	d := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		TrayBackend:     hb,
		Notifier:        notify.Nop{},
		Player:          audio.New(audio.Config{Backend: &fakeAudioBackend{}, IdleSuspendDelay: -1}),
		Autostart:       asMgr,
		AutostartExe:    "/usr/local/bin/maiclock",
		PersistDebounce: 10 * time.Millisecond,
		Ready:           ready,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	<-ready

	waitCond(t, 2*time.Second, func() bool {
		return hb.TriggerClickByTitle("Start on Login")
	})

	waitCond(t, 2*time.Second, func() bool {
		snap := hb.Snapshot()
		for _, it := range snap.MenuItems {
			if !it.Separator && it.Title == "✓ Start on Login" {
				return true
			}
		}
		return false
	})

	mu.Lock()
	gotLog := append([]bool(nil), applyLog...)
	mu.Unlock()
	if len(gotLog) != 1 || !gotLog[0] {
		t.Fatalf("autostart applyLog = %v, want [true]", gotLog)
	}

	c, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("Dial error = %v", err)
	}
	var stSnap ipc.StateSnapshot
	if err := c.Call(ctx, ipc.CmdGetState, nil, &stSnap); err != nil {
		t.Fatalf("CmdGetState error = %v", err)
	}
	if !stSnap.State.Settings.Autostart {
		t.Fatal("expected Settings.Autostart = true after tray toggle")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run error = %v", err)
	}
}
