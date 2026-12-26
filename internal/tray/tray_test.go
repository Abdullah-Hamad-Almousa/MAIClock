package tray

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"maiclock/assets"
	"maiclock/internal/model"
)

func TestControllerMenuAndUpdates(t *testing.T) {
	t.Parallel()

	hb := NewHeadlessBackend()
	pngIcon, err := assets.TrayIconPNG()
	if err != nil {
		t.Fatalf("TrayIconPNG: %v", err)
	}
	icoIcon, err := assets.TrayIconICO()
	if err != nil {
		t.Fatalf("TrayIconICO: %v", err)
	}

	var (
		mu          sync.Mutex
		opened      int
		presetCalls []int
		toggled     int
		resetCount  int
		stoppedSnd  int
		autostarted int
		quitCount   int
	)
	readyCh := make(chan struct{})

	presets := model.DefaultPresets()
	presets[0] = 90 * time.Second

	ctrl := New(Config{
		Backend: hb,
		IconPNG: pngIcon,
		IconICO: icoIcon,
		InitialState: MenuState{
			Presets:            presets,
			AutostartSupported: true,
		},
		Callbacks: Callbacks{
			OnReady: func() { close(readyCh) },
			OnOpenWindow: func() {
				mu.Lock()
				opened++
				mu.Unlock()
			},
			OnStartPreset: func(idx int) {
				mu.Lock()
				presetCalls = append(presetCalls, idx)
				mu.Unlock()
			},
			OnToggleTimers: func() {
				mu.Lock()
				toggled++
				mu.Unlock()
			},
			OnResetFinished: func() {
				mu.Lock()
				resetCount++
				mu.Unlock()
			},
			OnStopSound: func() {
				mu.Lock()
				stoppedSnd++
				mu.Unlock()
			},
			OnToggleAutostart: func() {
				mu.Lock()
				autostarted++
				mu.Unlock()
			},
			OnQuit: func() {
				mu.Lock()
				quitCount++
				mu.Unlock()
			},
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runDone := make(chan error, 1)
	go func() {
		runDone <- ctrl.Run(ctx)
	}()

	select {
	case <-readyCh:
	case <-time.After(3 * time.Second):
		t.Fatal("tray controller did not become ready")
	}

	snap := hb.Snapshot()
	if snap.Tooltip != "MAIClock" {
		t.Errorf("tooltip = %q, want MAIClock", snap.Tooltip)
	}
	if len(snap.IconPNG) == 0 || len(snap.IconICO) == 0 {
		t.Errorf("icons not set: png=%d ico=%d", len(snap.IconPNG), len(snap.IconICO))
	}

	findItem := func(s HeadlessSnapshot, title string) (HeadlessItemState, bool) {
		for _, it := range s.MenuItems {
			if !it.Separator && it.Title == title {
				return it, true
			}
		}
		return HeadlessItemState{}, false
	}

	if status, ok := findItem(snap, "No active timers"); !ok || !status.Disabled {
		t.Errorf("status item = %+v (ok=%v), want disabled 'No active timers'", status, ok)
	}
	if _, ok := findItem(snap, "Start 1m 30s"); !ok {
		t.Errorf("expected custom preset 'Start 1m 30s' in menu: %+v", snap.MenuItems)
	}
	if toggle, ok := findItem(snap, "Pause Running Timers"); !ok || !toggle.Disabled {
		t.Errorf("toggle item = %+v (ok=%v), want disabled", toggle, ok)
	}
	if rst, ok := findItem(snap, "Reset Finished Timers"); !ok || !rst.Disabled {
		t.Errorf("reset item = %+v (ok=%v), want disabled", rst, ok)
	}
	if snd, ok := findItem(snap, "Stop Alert Sound"); !ok || !snd.Disabled {
		t.Errorf("stop sound item = %+v (ok=%v), want disabled", snd, ok)
	}
	if auto, ok := findItem(snap, "Start on Login"); !ok || auto.Disabled {
		t.Errorf("autostart item = %+v (ok=%v), want enabled 'Start on Login'", auto, ok)
	}

	// Update state dynamically.
	ctrl.UpdateState(MenuState{
		WindowOpen:         true,
		RunningTimers:      2,
		FinishedTimers:     1,
		EnabledAlarms:      3,
		RunningStopwatches: 1,
		SoundPlaying:       true,
		Autostart:          true,
		AutostartSupported: true,
		Presets:            presets,
	})

	snap = hb.Snapshot()
	if _, ok := findItem(snap, "Focus MAIClock Window"); !ok {
		t.Errorf("expected 'Focus MAIClock Window' when WindowOpen=true")
	}
	if _, ok := findItem(snap, "2 running timers · 1 finished · 1 stopwatch · 3 alarms"); !ok {
		t.Errorf("unexpected status line in %+v", snap.MenuItems)
	}
	if toggle, ok := findItem(snap, "Pause Running Timers"); !ok || toggle.Disabled {
		t.Errorf("toggle item should be enabled when running timers > 0")
	}
	if rst, ok := findItem(snap, "Reset Finished Timers"); !ok || rst.Disabled {
		t.Errorf("reset item should be enabled when finished timers > 0")
	}
	if snd, ok := findItem(snap, "Stop Alert Sound"); !ok || snd.Disabled {
		t.Errorf("stop sound item should be enabled when SoundPlaying=true")
	}
	if auto, ok := findItem(snap, "✓ Start on Login"); !ok || auto.Disabled {
		t.Errorf("autostart item = %+v (ok=%v), want enabled '✓ Start on Login'", auto, ok)
	}

	// Trigger clicks.
	if !hb.TriggerClickByTitle("Focus MAIClock Window") {
		t.Fatal("failed to click Focus MAIClock Window")
	}
	if !hb.TriggerClickByTitle("Start 1m 30s") {
		t.Fatal("failed to click preset 0")
	}
	waitStart := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		n := len(presetCalls)
		mu.Unlock()
		if n >= 1 {
			break
		}
		if time.Now().After(waitStart) {
			t.Fatal("timed out waiting for preset 0 callback")
		}
		time.Sleep(time.Millisecond)
	}
	if !hb.TriggerClickByTitle("Start 1h") {
		t.Fatal("failed to click preset 5")
	}
	if !hb.TriggerClickByTitle("Pause Running Timers") {
		t.Fatal("failed to click Pause Running Timers")
	}
	if !hb.TriggerClickByTitle("Reset Finished Timers") {
		t.Fatal("failed to click Reset Finished Timers")
	}
	if !hb.TriggerClickByTitle("Stop Alert Sound") {
		t.Fatal("failed to click Stop Alert Sound")
	}
	if !hb.TriggerClickByTitle("✓ Start on Login") {
		t.Fatal("failed to click ✓ Start on Login")
	}
	if !hb.TriggerTap() {
		t.Fatal("expected OnTapped callback to fire")
	}

	// Verify paused state label transition.
	ctrl.UpdateState(MenuState{
		PausedTimers:       1,
		AutostartSupported: false,
		Presets:            presets,
	})
	snap = hb.Snapshot()
	if toggle, ok := findItem(snap, "Resume Paused Timers"); !ok || toggle.Disabled {
		t.Errorf("expected enabled 'Resume Paused Timers', got %+v (ok=%v)", toggle, ok)
	}
	if auto, ok := findItem(snap, "Start on Login (Unsupported)"); !ok || !auto.Disabled {
		t.Errorf("expected disabled 'Start on Login (Unsupported)', got %+v (ok=%v)", auto, ok)
	}

	if !hb.TriggerClickByTitle("Quit MAIClock") {
		t.Fatal("failed to click Quit MAIClock")
	}

	// Wait briefly for callbacks to process, then cancel ctx to stop Run.
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		done := opened == 2 && len(presetCalls) == 2 && toggled == 1 && resetCount == 1 && stoppedSnd == 1 && autostarted == 1 && quitCount == 1
		mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			mu.Lock()
			t.Fatalf("callbacks not all received: opened=%d presets=%v toggled=%d reset=%d sound=%d autostart=%d quit=%d",
				opened, presetCalls, toggled, resetCount, stoppedSnd, autostarted, quitCount)
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	gotPresets := append([]int(nil), presetCalls...)
	mu.Unlock()
	if len(gotPresets) != 2 || gotPresets[0] != 0 || gotPresets[1] != 5 {
		t.Errorf("presetCalls = %v, want [0 5]", gotPresets)
	}

	cancel()
	if err := <-runDone; err != nil {
		t.Fatalf("ctrl.Run returned error: %v", err)
	}
}

type failingBackend struct {
	err error
}

func (f failingBackend) Run(_, _ func()) error           { return f.err }
func (f failingBackend) Quit()                           {}
func (f failingBackend) SetIcon(_, _ []byte)             {}
func (f failingBackend) SetTitle(string)                 {}
func (f failingBackend) SetTooltip(string)               {}
func (f failingBackend) SetOnTapped(func())              {}
func (f failingBackend) AddMenuItem(string, string) Item { return nil }
func (f failingBackend) AddSeparator()                   {}

func TestControllerUnavailableErrorPropagates(t *testing.T) {
	t.Parallel()

	ctrl := New(Config{Backend: failingBackend{err: ErrTrayUnavailable}})
	err := ctrl.Run(context.Background())
	if !errors.Is(err, ErrTrayUnavailable) {
		t.Fatalf("Run error = %v, want ErrTrayUnavailable", err)
	}
}

func TestSystrayIntegration(t *testing.T) {
	if os.Getenv("MAICLOCK_TEST_TRAY") != "1" {
		t.Skip("set MAICLOCK_TEST_TRAY=1 to run live system tray integration test")
	}

	pngIcon, err := assets.TrayIconPNG()
	if err != nil {
		t.Fatalf("TrayIconPNG: %v", err)
	}
	icoIcon, err := assets.TrayIconICO()
	if err != nil {
		t.Fatalf("TrayIconICO: %v", err)
	}

	ready := make(chan struct{})
	ctrl := New(Config{
		IconPNG: pngIcon,
		IconICO: icoIcon,
		Callbacks: Callbacks{
			OnReady: func() { close(ready) },
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		select {
		case <-ready:
			ctrl.UpdateState(MenuState{RunningTimers: 1})
			time.Sleep(300 * time.Millisecond)
			ctrl.Quit()
		case <-ctx.Done():
		}
	}()

	errCh <- ctrl.Run(ctx)
	if err := <-errCh; err != nil {
		t.Fatalf("live systray Run failed: %v", err)
	}
	select {
	case <-ready:
	default:
		t.Fatal("live systray did not fire OnReady before exit")
	}
}
