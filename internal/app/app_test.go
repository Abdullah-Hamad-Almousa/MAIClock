package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"maiclock/internal/audio"
	"maiclock/internal/autostart"
	"maiclock/internal/ipc"
	"maiclock/internal/model"
	"maiclock/internal/notify"
	"maiclock/internal/scheduler"
	"maiclock/internal/storage"
	"maiclock/internal/tray"
	"maiclock/internal/ui"
)

func TestGUISubprocessHelper(t *testing.T) {
	if os.Getenv("MAICLOCK_GUI_HELPER") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			args := os.Args[i+1:]
			// In headless Linux/FreeBSD environments without a display server,
			// run the real IPC client loop instead of racing Gio window init failure.
			if (runtime.GOOS == "linux" || runtime.GOOS == "freebsd") &&
				os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
				var dir string
				for j := 0; j < len(args)-1; j++ {
					if args[j] == "--config-dir" {
						dir = args[j+1]
						break
					}
				}
				if dir != "" {
					if err := ui.Run(context.Background(), ui.ClientConfig{
						ConfigDir:  dir,
						Version:    FullVersion(),
						OpenWindow: false,
					}); err != nil {
						os.Exit(1)
					}
					os.Exit(0)
				}
			}
			os.Exit(Run(args, os.Stdout, os.Stderr))
		}
	}
	os.Exit(2)
}

func TestRunFlagsAndValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"version single dash", []string{"-version"}, 0, Name + " " + version + "\n", ""},
		{"version double dash", []string{"--version"}, 0, Name + " " + version + "\n", ""},
		{"help", []string{"-h"}, 0, "", "Usage: " + ExeName},
		{"unknown flag", []string{"--bogus"}, 2, "", "flag provided but not defined"},
		{"positional arg", []string{"extra"}, 2, "", `unexpected argument "extra"`},
		{"mutually exclusive", []string{"--daemon", "--gui"}, 2, "", "mutually exclusive"},
		{"invalid start-timer", []string{"--config-dir", t.TempDir(), "--start-timer", "nope"}, 2, "", "invalid --start-timer duration"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			code := Run(tt.args, &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d (stderr: %q)", code, tt.wantCode, stderr.String())
			}
			if tt.wantStdout != "" || stdout.Len() > 0 {
				if got := stdout.String(); got != tt.wantStdout {
					t.Errorf("stdout = %q, want %q", got, tt.wantStdout)
				}
			}
			if tt.wantStderr == "" && stderr.Len() > 0 {
				t.Errorf("unexpected stderr: %q", stderr.String())
			}
			if tt.wantStderr != "" && !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func TestStartTimerInvalidDurationFlag(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ready := make(chan struct{})
	d := NewDaemon(DaemonConfig{
		ConfigDir: dir,
		NoTray:    true,
		Notifier:  notify.Nop{},
		Player:    audio.New(audio.Config{Backend: &fakeAudioBackend{}}),
		Ready:     ready,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	<-ready

	var stdout, stderr bytes.Buffer
	code := RunContext(ctx, []string{"--config-dir", dir, "--start-timer", "not-a-duration"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2 (stderr: %q)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "invalid --start-timer duration") {
		t.Errorf("stderr = %q, want invalid --start-timer duration", stderr.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run error: %v", err)
	}
}

type fakeNotifier struct {
	mu      sync.Mutex
	notices []notify.Notice
}

func (f *fakeNotifier) Notify(n notify.Notice) error {
	f.mu.Lock()
	f.notices = append(f.notices, n)
	f.mu.Unlock()
	return nil
}

func (f *fakeNotifier) Snapshot() []notify.Notice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]notify.Notice(nil), f.notices...)
}

type fakeStreamPlayer struct {
	playing atomic.Bool
	volume  atomic.Int32
}

func (s *fakeStreamPlayer) Play()               { s.playing.Store(true) }
func (s *fakeStreamPlayer) SetVolume(v float64) { s.volume.Store(int32(v * 100)) }
func (s *fakeStreamPlayer) IsPlaying() bool     { return s.playing.Load() }
func (s *fakeStreamPlayer) Reset()              { s.playing.Store(false) }
func (s *fakeStreamPlayer) Err() error          { return nil }

type fakeAudioBackend struct {
	mu        sync.Mutex
	initCalls int
	playCalls int
	lastSP    *fakeStreamPlayer
}

func (b *fakeAudioBackend) Init() error {
	b.mu.Lock()
	b.initCalls++
	b.mu.Unlock()
	return nil
}

func (b *fakeAudioBackend) NewPlayer(io.Reader) (audio.StreamPlayer, error) {
	b.mu.Lock()
	b.playCalls++
	sp := &fakeStreamPlayer{}
	b.lastSP = sp
	b.mu.Unlock()
	return sp, nil
}

func (b *fakeAudioBackend) Suspend() error { return nil }
func (b *fakeAudioBackend) Resume() error  { return nil }
func (b *fakeAudioBackend) Err() error     { return nil }

func (b *fakeAudioBackend) PlayCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.playCalls
}

func (b *fakeAudioBackend) InitCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.initCalls
}

func (b *fakeAudioBackend) LastVolume() int32 {
	b.mu.Lock()
	sp := b.lastSP
	b.mu.Unlock()
	if sp == nil {
		return -1
	}
	return sp.volume.Load()
}

func TestDaemonDispatchAndLimits(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ab := &fakeAudioBackend{}
	ready := make(chan struct{})
	d := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		NoTray:          true,
		Notifier:        &fakeNotifier{},
		Player:          audio.New(audio.Config{Backend: ab, IdleSuspendDelay: -1}),
		PersistDebounce: 20 * time.Millisecond,
		Ready:           ready,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	<-ready

	c, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("Dial error: %v", err)
	}

	callCtx, callCancel := context.WithTimeout(ctx, 5*time.Second)
	defer callCancel()

	// Audio stays uninitialized on startup.
	if ab.InitCount() != 0 {
		t.Fatalf("audio initialized eagerly on startup (%d)", ab.InitCount())
	}

	var ping map[string]any
	if err := c.Call(callCtx, ipc.CmdPing, nil, &ping); err != nil {
		t.Fatalf("ping error: %v", err)
	}
	if ping["pong"] != true {
		t.Fatalf("ping = %v, want pong=true", ping)
	}

	// Lower limits cleanly via settings.update to test ErrLimit across all tabs.
	s := model.DefaultSettings()
	s.MaxTimers = 1
	s.MaxStopwatches = 1
	s.MaxAlarms = 1
	s.MaxWorld = 1
	var snap ipc.StateSnapshot
	if err := c.Call(callCtx, ipc.CmdSettingsUpdate, s, &snap); err != nil {
		t.Fatalf("settings.update error: %v", err)
	}

	// Invalid settings rejected.
	badSettings := s
	badSettings.MaxTimers = 0
	if err := c.Call(callCtx, ipc.CmdSettingsUpdate, badSettings, nil); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("bad settings.update error = %v, want ErrInvalid", err)
	}

	// Timers CRUD + lifecycle + limit.
	if err := c.Call(callCtx, ipc.CmdTimerAdd, ipc.TimerAddParams{
		Label: "Focus", Total: 10 * time.Minute,
	}, &snap); err != nil {
		t.Fatalf("timer.add error: %v", err)
	}
	tid := snap.State.Timers[0].ID
	if err := c.Call(callCtx, ipc.CmdTimerAdd, ipc.TimerAddParams{
		Label: "Second", Total: time.Minute,
	}, nil); !errors.Is(err, model.ErrLimit) {
		t.Fatalf("second timer.add error = %v, want ErrLimit", err)
	}
	newLbl := "Deep Focus"
	newTotal := 15 * time.Minute
	if err := c.Call(callCtx, ipc.CmdTimerEdit, ipc.TimerEditParams{
		ID: tid, Label: &newLbl, Total: &newTotal,
	}, &snap); err != nil {
		t.Fatalf("timer.edit error: %v", err)
	}
	if snap.State.Timers[0].Label != newLbl || snap.State.Timers[0].Total != newTotal {
		t.Fatalf("edited timer = %+v", snap.State.Timers[0])
	}
	if err := c.Call(callCtx, ipc.CmdTimerStart, ipc.IDParams{ID: tid}, &snap); err != nil {
		t.Fatalf("timer.start error: %v", err)
	}
	if snap.State.Timers[0].State != model.StateRunning {
		t.Fatalf("timer state = %s, want running", snap.State.Timers[0].State)
	}
	if err := c.Call(callCtx, ipc.CmdTimerToggle, ipc.IDParams{ID: tid}, &snap); err != nil {
		t.Fatalf("timer.toggle (pause) error: %v", err)
	}
	if snap.State.Timers[0].State != model.StatePaused {
		t.Fatalf("timer state = %s, want paused", snap.State.Timers[0].State)
	}
	if err := c.Call(callCtx, ipc.CmdTimerResume, ipc.IDParams{ID: tid}, &snap); err != nil {
		t.Fatalf("timer.resume error: %v", err)
	}
	if err := c.Call(callCtx, ipc.CmdTimerReset, ipc.IDParams{ID: tid}, &snap); err != nil {
		t.Fatalf("timer.reset error: %v", err)
	}
	if snap.State.Timers[0].State != model.StateIdle {
		t.Fatalf("timer state = %s, want idle", snap.State.Timers[0].State)
	}

	// Stopwatches CRUD + lap + limit.
	if err := c.Call(callCtx, ipc.CmdStopwatchAdd, ipc.StopwatchAddParams{
		Label: "Run", StartImmediately: true,
	}, &snap); err != nil {
		t.Fatalf("stopwatch.add error: %v", err)
	}
	swID := snap.State.Stopwatches[0].ID
	if err := c.Call(callCtx, ipc.CmdStopwatchAdd, ipc.StopwatchAddParams{Label: "Extra"}, nil); !errors.Is(err, model.ErrLimit) {
		t.Fatalf("second stopwatch.add error = %v, want ErrLimit", err)
	}
	if err := c.Call(callCtx, ipc.CmdStopwatchLap, ipc.IDParams{ID: swID}, &snap); err != nil {
		t.Fatalf("stopwatch.lap error: %v", err)
	}
	if len(snap.State.Stopwatches[0].Laps) != 1 {
		t.Fatalf("laps len = %d, want 1", len(snap.State.Stopwatches[0].Laps))
	}
	if err := c.Call(callCtx, ipc.CmdStopwatchToggle, ipc.IDParams{ID: swID}, &snap); err != nil {
		t.Fatalf("stopwatch.toggle error: %v", err)
	}
	if snap.State.Stopwatches[0].State != model.StatePaused {
		t.Fatalf("stopwatch state = %s, want paused", snap.State.Stopwatches[0].State)
	}
	if err := c.Call(callCtx, ipc.CmdStopwatchEdit, ipc.StopwatchEditParams{ID: swID, Label: "Sprint"}, &snap); err != nil {
		t.Fatalf("stopwatch.edit error: %v", err)
	}
	if snap.State.Stopwatches[0].Label != "Sprint" {
		t.Fatalf("stopwatch label = %q, want Sprint", snap.State.Stopwatches[0].Label)
	}
	if err := c.Call(callCtx, ipc.CmdStopwatchReset, ipc.IDParams{ID: swID}, &snap); err != nil {
		t.Fatalf("stopwatch.reset error: %v", err)
	}

	// Alarms CRUD + toggle + limit.
	if err := c.Call(callCtx, ipc.CmdAlarmAdd, ipc.AlarmAddParams{
		Label: "Wake", Hour: 7, Minute: 30, Days: model.Weekdays,
	}, &snap); err != nil {
		t.Fatalf("alarm.add error: %v", err)
	}
	alarmID := snap.State.Alarms[0].ID
	if err := c.Call(callCtx, ipc.CmdAlarmAdd, ipc.AlarmAddParams{
		Label: "Extra", Hour: 8, Minute: 0,
	}, nil); !errors.Is(err, model.ErrLimit) {
		t.Fatalf("second alarm.add error = %v, want ErrLimit", err)
	}
	if err := c.Call(callCtx, ipc.CmdAlarmToggle, ipc.AlarmToggleParams{ID: alarmID}, &snap); err != nil {
		t.Fatalf("alarm.toggle error: %v", err)
	}
	if snap.State.Alarms[0].Enabled {
		t.Fatal("alarm should be disabled after toggle")
	}
	newHour := 6
	if err := c.Call(callCtx, ipc.CmdAlarmEdit, ipc.AlarmEditParams{ID: alarmID, Hour: &newHour}, &snap); err != nil {
		t.Fatalf("alarm.edit error: %v", err)
	}
	if snap.State.Alarms[0].Hour != 6 {
		t.Fatalf("alarm hour = %d, want 6", snap.State.Alarms[0].Hour)
	}

	// World clocks CRUD + limit + validation.
	if err := c.Call(callCtx, ipc.CmdWorldAdd, ipc.WorldAddParams{
		City: "Istanbul", Country: "Turkey", TZ: "Europe/Istanbul",
	}, &snap); err != nil {
		t.Fatalf("world.add error: %v", err)
	}
	wid := snap.State.World[0].ID
	if err := c.Call(callCtx, ipc.CmdWorldAdd, ipc.WorldAddParams{
		City: "London", TZ: "Europe/London",
	}, nil); !errors.Is(err, model.ErrLimit) {
		t.Fatalf("second world.add error = %v, want ErrLimit", err)
	}
	newCity := "Ankara"
	if err := c.Call(callCtx, ipc.CmdWorldEdit, ipc.WorldEditParams{ID: wid, City: &newCity}, &snap); err != nil {
		t.Fatalf("world.edit error: %v", err)
	}

	// TestSound + StopSound.
	if err := c.Call(callCtx, ipc.CmdTestSound, ipc.TestSoundParams{SoundID: audio.SoundBeep}, nil); err != nil {
		t.Fatalf("test_sound error: %v", err)
	}
	if ab.PlayCount() != 1 {
		t.Fatalf("audio PlayCount = %d, want 1", ab.PlayCount())
	}
	if err := c.Call(callCtx, ipc.CmdStopSound, nil, nil); err != nil {
		t.Fatalf("stop_sound error: %v", err)
	}

	// Deletes.
	for _, tc := range []struct {
		cmd string
		id  string
	}{
		{ipc.CmdTimerDelete, tid},
		{ipc.CmdStopwatchDelete, swID},
		{ipc.CmdAlarmDelete, alarmID},
		{ipc.CmdWorldDelete, wid},
	} {
		if err := c.Call(callCtx, tc.cmd, ipc.IDParams{ID: tc.id}, nil); err != nil {
			t.Fatalf("%s error: %v", tc.cmd, err)
		}
		if err := c.Call(callCtx, tc.cmd, ipc.IDParams{ID: tc.id}, nil); !errors.Is(err, scheduler.ErrNotFound) {
			t.Fatalf("second %s error = %v, want ErrNotFound", tc.cmd, err)
		}
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run error: %v", err)
	}
}

func TestDaemonBackgroundTimerCompletionAndPersistence(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	fn := &fakeNotifier{}
	ab := &fakeAudioBackend{}
	ready := make(chan struct{})
	d := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		NoTray:          true,
		Notifier:        fn,
		Player:          audio.New(audio.Config{Backend: ab, IdleSuspendDelay: -1}),
		PersistDebounce: 15 * time.Millisecond,
		Ready:           ready,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	<-ready

	c, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("Dial error: %v", err)
	}
	evCh, closeSub, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatalf("Subscribe error: %v", err)
	}
	defer closeSub()

	var snap ipc.StateSnapshot
	if err := c.Call(ctx, ipc.CmdTimerAdd, ipc.TimerAddParams{
		Label:            "Tea",
		Total:            25 * time.Millisecond,
		SoundID:          audio.SoundChime,
		StartImmediately: true,
	}, &snap); err != nil {
		t.Fatalf("timer.add error: %v", err)
	}
	timerID := snap.State.Timers[0].ID

	// Wait for deadline event while no GUI window is open.
	deadline := time.After(15 * time.Second)
	for {
		select {
		case ev := <-evCh:
			if ev.Kind == ipc.EventDeadline && ev.DeadlineKind == scheduler.TimerFinished && ev.ItemID == timerID {
				goto finished
			}
		case <-deadline:
			t.Fatal("timed out waiting for background timer deadline event")
		}
	}

finished:
	// Wait briefly for notification + audio + debounced save.
	waitCond(t, 3*time.Second, func() bool {
		return len(fn.Snapshot()) >= 1 && ab.PlayCount() >= 1
	})
	notices := fn.Snapshot()
	if notices[0].Title != "Timer finished: Tea" {
		t.Errorf("notice title = %q, want 'Timer finished: Tea'", notices[0].Title)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run error: %v", err)
	}

	// Verify finished state was persisted cleanly on disk.
	store := storage.New(filepath.Join(dir, storage.FileName))
	persisted, exists, err := store.Load()
	if err != nil || !exists {
		t.Fatalf("store.Load() = (exists=%v, err=%v)", exists, err)
	}
	if len(persisted.Timers) != 1 || persisted.Timers[0].State != model.StateFinished {
		t.Fatalf("persisted timers = %+v, want 1 finished timer", persisted.Timers)
	}
}

func TestDaemonTrayMenuActions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	hb := tray.NewHeadlessBackend()
	ready := make(chan struct{})
	d := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		TrayBackend:     hb,
		Notifier:        &fakeNotifier{},
		Player:          audio.New(audio.Config{Backend: &fakeAudioBackend{}}),
		PersistDebounce: 15 * time.Millisecond,
		Ready:           ready,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	<-ready

	waitCond(t, 2*time.Second, func() bool {
		return hb.TriggerClickByTitle("Start 1m")
	})

	c, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("Dial error: %v", err)
	}
	waitCond(t, 2*time.Second, func() bool {
		var st ipc.StatusPayload
		return c.Call(ctx, ipc.CmdStatus, nil, &st) == nil && st.RunningTimers == 1
	})

	waitCond(t, 2*time.Second, func() bool {
		return hb.TriggerClickByTitle("Pause Running Timers")
	})
	waitCond(t, 2*time.Second, func() bool {
		var st ipc.StatusPayload
		return c.Call(ctx, ipc.CmdStatus, nil, &st) == nil && st.PausedTimers == 1
	})

	waitCond(t, 2*time.Second, func() bool {
		return hb.TriggerClickByTitle("Resume Paused Timers")
	})
	waitCond(t, 2*time.Second, func() bool {
		var st ipc.StatusPayload
		return c.Call(ctx, ipc.CmdStatus, nil, &st) == nil && st.RunningTimers == 1
	})

	waitCond(t, 2*time.Second, func() bool {
		return hb.TriggerClickByTitle("Quit MAIClock")
	})

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("daemon Run error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("daemon did not shut down after tray Quit")
	}
}

func TestDaemonGUISubprocessLifecycleAndSingleInstance(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	ready := make(chan struct{})
	d := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		NoTray:          true,
		Notifier:        &fakeNotifier{},
		Player:          audio.New(audio.Config{Backend: &fakeAudioBackend{}}),
		PersistDebounce: 15 * time.Millisecond,
		Ready:           ready,
		GUIExe:          exe,
		GUIArgs:         []string{"-test.run=^TestGUISubprocessHelper$", "--", "--gui", "--config-dir", dir},
		GUIEnv:          []string{"MAICLOCK_GUI_HELPER=1"},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	<-ready

	c, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("Dial error: %v", err)
	}
	evCh, closeSub, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatalf("Subscribe error: %v", err)
	}
	defer closeSub()

	// Bare invocation while daemon is already running forwards show and exits 0.
	var out, errBuf bytes.Buffer
	code := RunContext(ctx, []string{"--config-dir", dir}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("second bare invocation exit code = %d (stderr: %q)", code, errBuf.String())
	}

	waitCond(t, 15*time.Second, func() bool {
		var st ipc.StatusPayload
		return c.Call(ctx, ipc.CmdStatus, nil, &st) == nil && st.WindowOpen
	})

	// Second --show focuses existing GUI without spawning a second window.
	if code := RunContext(ctx, []string{"--config-dir", dir, "--show"}, &out, &errBuf); code != 0 {
		t.Fatalf("--show exit code = %d (stderr: %q)", code, errBuf.String())
	}
	expectEvent(t, evCh, ipc.EventWindowFocus)

	// CLI --start-timer and --status work against running daemon.
	out.Reset()
	if code := RunContext(ctx, []string{"--config-dir", dir, "--start-timer", "2m", "--label", "Pasta"}, &out, &errBuf); code != 0 {
		t.Fatalf("--start-timer exit code = %d (stderr: %q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "started timer") {
		t.Errorf("--start-timer stdout = %q", out.String())
	}
	out.Reset()
	if code := RunContext(ctx, []string{"--config-dir", dir, "--status"}, &out, &errBuf); code != 0 {
		t.Fatalf("--status exit code = %d (stderr: %q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Window: open") || !strings.Contains(out.String(), "Timers: 1 running") {
		t.Errorf("--status stdout = %q", out.String())
	}

	// --hide closes the GUI child process while keeping daemon running.
	if code := RunContext(ctx, []string{"--config-dir", dir, "--hide"}, &out, &errBuf); code != 0 {
		t.Fatalf("--hide exit code = %d (stderr: %q)", code, errBuf.String())
	}
	waitCond(t, 15*time.Second, func() bool {
		var st ipc.StatusPayload
		return c.Call(ctx, ipc.CmdStatus, nil, &st) == nil && !st.WindowOpen
	})

	// Re-open GUI on demand, then --quit shuts down daemon and GUI child cleanly.
	if code := RunContext(ctx, []string{"--config-dir", dir, "--show"}, &out, &errBuf); code != 0 {
		t.Fatalf("second --show exit code = %d", code)
	}
	waitCond(t, 15*time.Second, func() bool {
		var st ipc.StatusPayload
		return c.Call(ctx, ipc.CmdStatus, nil, &st) == nil && st.WindowOpen
	})

	if code := RunContext(ctx, []string{"--config-dir", dir, "--quit"}, &out, &errBuf); code != 0 {
		t.Fatalf("--quit exit code = %d (stderr: %q)", code, errBuf.String())
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("daemon Run error = %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("daemon did not exit after --quit")
	}
}

func TestNewDaemonConfigShowOnStart(t *testing.T) {
	t.Parallel()

	bareCfg := newDaemonConfig("/tmp/cfg", false, false, io.Discard)
	if !bareCfg.ShowOnStart {
		t.Fatalf("newDaemonConfig(daemonMode=false).ShowOnStart = false, want true")
	}
	if bareCfg.NoTray {
		t.Fatalf("newDaemonConfig(noTray=false).NoTray = true, want false")
	}

	daemonCfg := newDaemonConfig("/tmp/cfg", true, true, io.Discard)
	if daemonCfg.ShowOnStart {
		t.Fatalf("newDaemonConfig(daemonMode=true).ShowOnStart = true, want false")
	}
	if !daemonCfg.NoTray {
		t.Fatalf("newDaemonConfig(noTray=true).NoTray = false, want true")
	}
}

func TestDaemonShowOnStartLifecycle(t *testing.T) {
	t.Parallel()

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	for _, showOnStart := range []bool{true, false} {
		showOnStart := showOnStart
		name := "silent_daemon"
		if showOnStart {
			name = "show_on_start"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			hb := tray.NewHeadlessBackend()
			ready := make(chan struct{})
			d := NewDaemon(DaemonConfig{
				ConfigDir:       dir,
				TrayBackend:     hb,
				ShowOnStart:     showOnStart,
				Notifier:        notify.Nop{},
				Player:          audio.New(audio.Config{Backend: &fakeAudioBackend{}}),
				PersistDebounce: 15 * time.Millisecond,
				Ready:           ready,
				GUIExe:          exe,
				GUIArgs:         []string{"-test.run=^TestGUISubprocessHelper$", "--", "--gui", "--config-dir", dir},
				GUIEnv:          []string{"MAICLOCK_GUI_HELPER=1"},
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
			var st ipc.StatusPayload
			if err := c.Call(ctx, ipc.CmdStatus, nil, &st); err != nil {
				t.Fatalf("CmdStatus error = %v", err)
			}
			if st.WindowOpen != showOnStart {
				t.Fatalf("initial WindowOpen = %v, want %v", st.WindowOpen, showOnStart)
			}

			wantMenuTitle := "Open MAIClock"
			if showOnStart {
				wantMenuTitle = "Focus MAIClock Window"
			}
			waitCond(t, 2*time.Second, func() bool {
				snap := hb.Snapshot()
				return len(snap.MenuItems) > 0 && snap.MenuItems[0].Title == wantMenuTitle
			})

			if err := c.Call(ctx, ipc.CmdQuit, nil, nil); err != nil {
				t.Fatalf("CmdQuit error = %v", err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("daemon Run error = %v", err)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("daemon did not exit after CmdQuit")
			}
		})
	}
}

func TestDaemonGracefulShutdownFlushesDirtyStateAndFailsOnCorruptStore(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	// Use a very long debounce so only Shutdown flush writes state.json.
	ready := make(chan struct{})
	d := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		NoTray:          true,
		Notifier:        &fakeNotifier{},
		Player:          audio.New(audio.Config{Backend: &fakeAudioBackend{}}),
		PersistDebounce: time.Hour,
		Ready:           ready,
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	<-ready

	c, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("Dial error: %v", err)
	}
	if err := c.Call(ctx, ipc.CmdWorldAdd, ipc.WorldAddParams{
		City: "Tokyo", Country: "Japan", TZ: "Asia/Tokyo",
	}, nil); err != nil {
		t.Fatalf("world.add error: %v", err)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run error: %v", err)
	}

	st, exists, err := storage.New(filepath.Join(dir, storage.FileName)).Load()
	if err != nil || !exists {
		t.Fatalf("Load after shutdown = (exists=%v, err=%v)", exists, err)
	}
	if len(st.World) != 1 || st.World[0].City != "Tokyo" {
		t.Fatalf("flushed world clocks = %+v, want Tokyo", st.World)
	}

	// Corrupt state file must fail fast without overwriting user data.
	corruptDir := t.TempDir()
	statePath := filepath.Join(corruptDir, storage.FileName)
	if err := os.WriteFile(statePath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
	d2 := NewDaemon(DaemonConfig{ConfigDir: corruptDir, NoTray: true})
	err = d2.Run(context.Background())
	if !errors.Is(err, storage.ErrCorrupt) {
		t.Fatalf("Run on corrupt store error = %v, want ErrCorrupt", err)
	}
	raw, _ := os.ReadFile(statePath)
	if string(raw) != "{corrupt" {
		t.Fatalf("corrupt state file was modified: %q", string(raw))
	}
}

type unavailableTray struct{}

func (unavailableTray) Run(_, _ func()) error                { return tray.ErrTrayUnavailable }
func (unavailableTray) Quit()                                {}
func (unavailableTray) SetIcon(_, _ []byte)                  {}
func (unavailableTray) SetTitle(string)                      {}
func (unavailableTray) SetTooltip(string)                    {}
func (unavailableTray) SetOnTapped(func())                   {}
func (unavailableTray) AddMenuItem(string, string) tray.Item { return nil }
func (unavailableTray) AddSeparator()                        {}

func TestDaemonContinuesHeadlessWhenTrayUnavailable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	ready := make(chan struct{})
	var stderr bytes.Buffer
	d := NewDaemon(DaemonConfig{
		ConfigDir:   dir,
		TrayBackend: unavailableTray{},
		Notifier:    notify.Nop{},
		Player:      audio.New(audio.Config{Backend: &fakeAudioBackend{}}),
		Stderr:      &stderr,
		Ready:       ready,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	<-ready

	c, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("Dial error: %v", err)
	}
	if err := c.Call(ctx, ipc.CmdPing, nil, nil); err != nil {
		t.Fatalf("ping in headless fallback error: %v", err)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run error = %v", err)
	}
	if !strings.Contains(stderr.String(), "system tray unavailable") {
		t.Errorf("stderr = %q, want tray unavailable notice", stderr.String())
	}
}

type testClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*testTimer
}

type testTimer struct {
	c  *testClock
	ch chan time.Time
	at time.Time
	on bool
}

func newTestClock(now time.Time) *testClock { return &testClock{now: now} }

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) NewTimer(d time.Duration) scheduler.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &testTimer{c: c, ch: make(chan time.Time, 1), at: c.now.Add(d), on: true}
	if !t.at.After(c.now) {
		t.on = false
		t.ch <- c.now
	}
	c.timers = append(c.timers, t)
	return t
}

func (t *testTimer) C() <-chan time.Time { return t.ch }

func (t *testTimer) Reset(d time.Duration) {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	select {
	case <-t.ch:
	default:
	}
	t.at = t.c.now.Add(d)
	if !t.at.After(t.c.now) {
		t.on = false
		select {
		case t.ch <- t.c.now:
		default:
		}
		return
	}
	t.on = true
}

func (t *testTimer) Stop() {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	select {
	case <-t.ch:
	default:
	}
	t.on = false
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	for _, t := range c.timers {
		if t.on && !t.at.After(c.now) {
			t.on = false
			select {
			case t.ch <- c.now:
			default:
			}
		}
	}
}

func (c *testClock) WaitArmed(t *testing.T) {
	t.Helper()
	waitCond(t, 3*time.Second, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, tm := range c.timers {
			if tm.on {
				return true
			}
		}
		return false
	})
}

func connectGUIShell(t *testing.T, ctx context.Context, dir string, shaper ui.LoadedShaper) (*ui.Shell, *ipc.Client, func(), func()) {
	t.Helper()

	client, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("ipc.Dial error = %v", err)
	}
	evCh, closeSub, err := client.Subscribe(ctx)
	if err != nil {
		t.Fatalf("client.Subscribe error = %v", err)
	}

	var initSnap ipc.StateSnapshot
	if err := client.Call(ctx, ipc.CmdGetState, nil, &initSnap); err != nil {
		closeSub()
		t.Fatalf("CmdGetState error = %v", err)
	}

	var sh *ui.Shell
	sh = ui.NewShell(ui.ShellConfig{
		Version:     "test",
		Shaper:      shaper,
		InitialSnap: initSnap,
		OnCommand: func(cmd string, params any) error {
			callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if cmd == ipc.CmdStopSound || cmd == ipc.CmdTestSound {
				if err := client.Call(callCtx, cmd, params, nil); err != nil {
					return err
				}
				var updated ipc.StateSnapshot
				if err := client.Call(callCtx, ipc.CmdGetState, nil, &updated); err == nil {
					sh.SetSnapshot(updated)
				}
				return nil
			}
			var updated ipc.StateSnapshot
			if err := client.Call(callCtx, cmd, params, &updated); err != nil {
				return err
			}
			if updated.Revision > 0 {
				sh.SetSnapshot(updated)
			}
			return nil
		},
	})

	subCtx, cancelSub := context.WithCancel(ctx)
	subDone := make(chan struct{})
	go func() {
		defer close(subDone)
		for {
			select {
			case <-subCtx.Done():
				return
			case ev, ok := <-evCh:
				if !ok {
					return
				}
				if ev.Kind == ipc.EventStateChanged || ev.Kind == ipc.EventDeadline {
					var updated ipc.StateSnapshot
					callCtx, cancel := context.WithTimeout(subCtx, 2*time.Second)
					err := client.Call(callCtx, ipc.CmdGetState, nil, &updated)
					cancel()
					if err == nil {
						sh.SetSnapshot(updated)
					}
				}
			}
		}
	}()

	closeAll := func() {
		cancelSub()
		closeSub()
		<-subDone
	}

	var rtr input.Router
	var frameOps op.Ops
	render := func() {
		frameOps.Reset()
		snap, _ := sh.Snapshot()
		now := snap.ServerNow
		if now.IsZero() {
			now = time.Now()
		}
		gtx := layout.Context{
			Ops:         &frameOps,
			Now:         now,
			Source:      rtr.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(420, 640)),
		}
		sh.Layout(gtx)
		rtr.Frame(&frameOps)
	}
	render()

	return sh, client, render, closeAll
}

func TestTimerEndToEndSimultaneousLimitsRestartRecoveryAndWindowReopen(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	shaper, err := ui.LoadShaper()
	if err != nil {
		t.Fatalf("ui.LoadShaper: %v", err)
	}

	t0 := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	clk := newTestClock(t0)

	// 1. Boot Daemon #1 with controllable clock, fake notifier, fake audio, and subprocess GUI helper.
	fn1 := &fakeNotifier{}
	ab1 := &fakeAudioBackend{}
	ready1 := make(chan struct{})
	d1 := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		NoTray:          true,
		Clock:           clk,
		Loc:             time.UTC,
		Notifier:        fn1,
		Player:          audio.New(audio.Config{Backend: ab1, IdleSuspendDelay: -1}),
		PersistDebounce: 10 * time.Millisecond,
		Ready:           ready1,
		GUIExe:          exe,
		GUIArgs:         []string{"-test.run=^TestGUISubprocessHelper$", "--", "--gui", "--config-dir", dir},
		GUIEnv:          []string{"MAICLOCK_GUI_HELPER=1"},
	})
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	done1 := make(chan error, 1)
	go func() { done1 <- d1.Run(ctx1) }()
	<-ready1

	// Open GUI via CmdShow and attach a pure-Gio Shell wired over real local IPC.
	sh1, client1, render1, stopSub1 := connectGUIShell(t, ctx1, dir, shaper)
	if err := client1.Call(ctx1, ipc.CmdShow, nil, nil); err != nil {
		t.Fatalf("CmdShow error = %v", err)
	}
	waitCond(t, 3*time.Second, func() bool {
		var st ipc.StatusPayload
		return client1.Call(ctx1, ipc.CmdStatus, nil, &st) == nil && st.WindowOpen
	})

	// Configure MaxTimers = 3 via Settings so limit behavior is exercised.
	sCfg := model.DefaultSettings()
	sCfg.MaxTimers = 3
	var cfgSnap ipc.StateSnapshot
	if err := client1.Call(ctx1, ipc.CmdSettingsUpdate, sCfg, &cfgSnap); err != nil {
		t.Fatalf("CmdSettingsUpdate MaxTimers=3 error = %v", err)
	}
	sh1.SetSnapshot(cfgSnap)

	// Edit all 6 presets through GUI Shell and persist through Daemon #1.
	sh1.BeginPresetEdit()
	customPresets := [model.NumPresets]string{"20s", "2m", "5m", "15m", "30m", "1h"}
	for i, txt := range customPresets {
		sh1.SetPresetInput(i, txt)
	}
	if !sh1.SavePresetEdits() {
		t.Fatalf("SavePresetEdits failed: %s", sh1.LastError())
	}
	render1()

	// Start 3 simultaneous timers: 1 via quick preset + label, 2 via manual H:M:S + label + sound.
	sh1.SetManualInput("", "", "", "Tea", audio.SoundChime)
	if !sh1.TriggerPreset(0) {
		t.Fatalf("TriggerPreset(0) failed: %s", sh1.LastError())
	}
	sh1.SetManualInput("0", "01", "00", "Pasta", audio.SoundBeep)
	if !sh1.SubmitManualTimer(true) {
		t.Fatalf("SubmitManualTimer(Pasta) failed: %s", sh1.LastError())
	}
	sh1.SetManualInput("0", "05", "00", "Focus", audio.SoundPulse)
	if !sh1.SubmitManualTimer(true) {
		t.Fatalf("SubmitManualTimer(Focus) failed: %s", sh1.LastError())
	}
	render1()

	snap1, _ := sh1.Snapshot()
	if len(snap1.State.Timers) != 3 {
		t.Fatalf("timers count = %d, want 3", len(snap1.State.Timers))
	}
	idTea := snap1.State.Timers[0].ID
	idPasta := snap1.State.Timers[1].ID
	idFocus := snap1.State.Timers[2].ID

	// Configured limit (3) blocks 4th timer in both GUI Shell and Daemon IPC.
	if !sh1.IsAtLimit(ui.TabTimer) {
		t.Fatal("expected TabTimer to report at limit 3")
	}
	sh1.SetManualInput("0", "02", "00", "Overflow", audio.SoundChime)
	if sh1.SubmitManualTimer(true) {
		t.Fatal("expected SubmitManualTimer to reject timer #4 at limit")
	}
	if sh1.LastError() != "Limit 3 (change in Settings)" {
		t.Fatalf("LastError = %q, want 'Limit 3 (change in Settings)'", sh1.LastError())
	}
	if err := client1.Call(ctx1, ipc.CmdTimerAdd, ipc.TimerAddParams{Total: time.Minute}, nil); !errors.Is(err, model.ErrLimit) {
		t.Fatalf("daemon CmdTimerAdd at limit err = %v, want ErrLimit", err)
	}

	// Advance +10s -> Pause Pasta (50s remaining) and Restart Focus (EndAt -> t0 + 5m10s).
	clk.WaitArmed(t)
	clk.Advance(10 * time.Second)
	if !sh1.TimerCardAction(idPasta, "toggle") {
		t.Fatalf("pause Pasta failed: %s", sh1.LastError())
	}
	if !sh1.TimerCardAction(idFocus, "restart") {
		t.Fatalf("restart Focus failed: %s", sh1.LastError())
	}
	render1()

	// Close GUI window while Tea (deadline t0+20s) and Focus keep running in the daemon.
	if err := client1.Call(ctx1, ipc.CmdHide, nil, nil); err != nil {
		t.Fatalf("CmdHide error = %v", err)
	}
	stopSub1()
	waitCond(t, 3*time.Second, func() bool {
		var st ipc.StatusPayload
		return client1.Call(ctx1, ipc.CmdStatus, nil, &st) == nil && !st.WindowOpen
	})

	// Advance +10s -> Tea finishes while GUI is closed -> notification + audio fire in background.
	clk.WaitArmed(t)
	clk.Advance(10 * time.Second)
	waitCond(t, 3*time.Second, func() bool {
		return len(fn1.Snapshot()) >= 1 && ab1.PlayCount() >= 1
	})
	if fn1.Snapshot()[0].Title != "Timer finished: Tea" {
		t.Fatalf("background notice = %+v", fn1.Snapshot()[0])
	}

	// Reopen GUI window, verify Tea finished + sound playing, edit Tea -> 10m "Bread" and start it.
	if err := client1.Call(ctx1, ipc.CmdShow, nil, nil); err != nil {
		t.Fatalf("second CmdShow error = %v", err)
	}
	sh2, client2, render2, stopSub2 := connectGUIShell(t, ctx1, dir, shaper)
	snap2, _ := sh2.Snapshot()
	if !snap2.SoundPlaying {
		t.Fatalf("expected SoundPlaying=true in reopened window")
	}
	if snap2.State.Timers[0].State != model.StateFinished {
		t.Fatalf("Tea state = %s, want finished", snap2.State.Timers[0].State)
	}
	if err := client2.Call(ctx1, ipc.CmdStopSound, nil, nil); err != nil {
		t.Fatalf("CmdStopSound error = %v", err)
	}

	sh2.BeginTimerEdit(idTea)
	sh2.SetTimerEditInput("Bread", "0", "10", "00", audio.SoundChime)
	if !sh2.SaveTimerEdit() {
		t.Fatalf("SaveTimerEdit failed: %s", sh2.LastError())
	}
	if !sh2.TimerCardAction(idTea, "toggle") {
		t.Fatalf("start edited Bread timer failed: %s", sh2.LastError())
	}
	render2()
	stopSub2()

	// Shut down Daemon #1 gracefully and flush persistent state.json.
	cancel1()
	if err := <-done1; err != nil {
		t.Fatalf("Daemon #1 Run error = %v", err)
	}

	// 2. Simulate daemon offline downtime until t0 + 6m:
	// - Focus (EndAt t0+5m10s) expires DURING downtime
	// - Bread (EndAt t0+10m20s) has 4m20s remaining
	// - Pasta stays Paused at 50s remaining
	clk.Advance(5*time.Minute + 40*time.Second) // now = t0 + 6m00s

	fn2 := &fakeNotifier{}
	ab2 := &fakeAudioBackend{}
	ready2 := make(chan struct{})
	d2 := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		NoTray:          true,
		Clock:           clk,
		Loc:             time.UTC,
		Notifier:        fn2,
		Player:          audio.New(audio.Config{Backend: ab2, IdleSuspendDelay: -1}),
		PersistDebounce: 10 * time.Millisecond,
		Ready:           ready2,
		GUIExe:          exe,
		GUIArgs:         []string{"-test.run=^TestGUISubprocessHelper$", "--", "--gui", "--config-dir", dir},
		GUIEnv:          []string{"MAICLOCK_GUI_HELPER=1"},
	})
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	done2 := make(chan error, 1)
	go func() { done2 <- d2.Run(ctx2) }()
	<-ready2

	// Daemon #2 must deliver notification + audio for Focus that expired during downtime.
	waitCond(t, 3*time.Second, func() bool {
		return len(fn2.Snapshot()) >= 1 && ab2.PlayCount() >= 1
	})
	if fn2.Snapshot()[0].Title != "Timer finished: Focus" {
		t.Fatalf("downtime recovery notice = %+v, want Focus", fn2.Snapshot()[0])
	}

	// Reopen GUI against Daemon #2 and verify recovered state + persisted edited presets.
	dialClient, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("Dial Daemon #2 error = %v", err)
	}
	if err := dialClient.Call(ctx2, ipc.CmdShow, nil, nil); err != nil {
		t.Fatalf("CmdShow Daemon #2 error = %v", err)
	}
	sh3, client3, render3, stopSub3 := connectGUIShell(t, ctx2, dir, shaper)
	defer stopSub3()

	snap3, _ := sh3.Snapshot()
	if snap3.State.Settings.Presets[0] != 20*time.Second || snap3.State.Settings.Presets[1] != 2*time.Minute {
		t.Fatalf("edited presets did not persist across daemon restart: %v", snap3.State.Settings.Presets)
	}
	if len(snap3.State.Timers) != 3 {
		t.Fatalf("recovered timers = %+v, want 3", snap3.State.Timers)
	}
	if snap3.State.Timers[0].Label != "Bread" || snap3.State.Timers[0].State != model.StateRunning {
		t.Fatalf("Bread after restart = %+v", snap3.State.Timers[0])
	}
	if snap3.State.Timers[1].Label != "Pasta" || snap3.State.Timers[1].State != model.StatePaused || snap3.State.Timers[1].Remaining != 50*time.Second {
		t.Fatalf("Pasta after restart = %+v", snap3.State.Timers[1])
	}
	if snap3.State.Timers[2].Label != "Focus" || snap3.State.Timers[2].State != model.StateFinished {
		t.Fatalf("Focus after downtime recovery = %+v", snap3.State.Timers[2])
	}

	// From reopened GUI: Restart finished Focus (also mutes alert sound), Resume paused Pasta, Delete Bread.
	if !sh3.TimerCardAction(idFocus, "restart") {
		t.Fatalf("restart Focus failed: %s", sh3.LastError())
	}
	if !sh3.TimerCardAction(idPasta, "toggle") {
		t.Fatalf("resume Pasta failed: %s", sh3.LastError())
	}
	if !sh3.TimerCardAction(idTea, "delete") {
		t.Fatalf("delete Bread failed: %s", sh3.LastError())
	}
	render3()

	// Advance +50s -> resumed Pasta finishes at t0+6m50s with notification + sound.
	clk.WaitArmed(t)
	clk.Advance(50 * time.Second)
	waitCond(t, 3*time.Second, func() bool {
		return len(fn2.Snapshot()) >= 2 && ab2.PlayCount() >= 2
	})
	if fn2.Snapshot()[1].Title != "Timer finished: Pasta" {
		t.Fatalf("resumed Pasta notice = %+v", fn2.Snapshot()[1])
	}
	waitCond(t, 3*time.Second, func() bool {
		cur, _ := sh3.Snapshot()
		for _, tm := range cur.State.Timers {
			if tm.ID == idPasta && tm.State == model.StateFinished {
				return true
			}
		}
		return false
	})

	// Close window and quit Daemon #2 cleanly.
	if err := client3.Call(ctx2, ipc.CmdHide, nil, nil); err != nil {
		t.Fatalf("final CmdHide error = %v", err)
	}
	if err := client3.Call(ctx2, ipc.CmdQuit, nil, nil); err != nil {
		t.Fatalf("CmdQuit error = %v", err)
	}
	select {
	case err := <-done2:
		if err != nil {
			t.Fatalf("Daemon #2 Run error = %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Daemon #2 did not exit after CmdQuit")
	}
}

func TestPhase8StopwatchAlarmsWorldEndToEndDSTAndPersistence(t *testing.T) {
	t.Parallel()

	nyLoc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation(America/New_York): %v", err)
	}
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	shaper, err := ui.LoadShaper()
	if err != nil {
		t.Fatalf("ui.LoadShaper: %v", err)
	}

	// 2026-03-08 01:55 EST (5m before DST spring-forward gap 02:00 -> 03:00 EDT).
	t0 := time.Date(2026, 3, 8, 1, 55, 0, 0, nyLoc)
	clk := newTestClock(t0)

	fn1 := &fakeNotifier{}
	ab1 := &fakeAudioBackend{}
	ready1 := make(chan struct{})
	d1 := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		NoTray:          true,
		Clock:           clk,
		Loc:             nyLoc,
		Notifier:        fn1,
		Player:          audio.New(audio.Config{Backend: ab1, IdleSuspendDelay: -1}),
		PersistDebounce: 10 * time.Millisecond,
		Ready:           ready1,
		GUIExe:          exe,
		GUIArgs:         []string{"-test.run=^TestGUISubprocessHelper$", "--", "--gui", "--config-dir", dir},
		GUIEnv:          []string{"MAICLOCK_GUI_HELPER=1"},
	})
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	done1 := make(chan error, 1)
	go func() { done1 <- d1.Run(ctx1) }()
	<-ready1

	sh1, client1, render1, stopSub1 := connectGUIShell(t, ctx1, dir, shaper)
	if err := client1.Call(ctx1, ipc.CmdShow, nil, nil); err != nil {
		t.Fatalf("CmdShow error = %v", err)
	}
	waitCond(t, 3*time.Second, func() bool {
		var st ipc.StatusPayload
		return client1.Call(ctx1, ipc.CmdStatus, nil, &st) == nil && st.WindowOpen
	})

	// Configure limits to 2 across Stopwatch, Alarms, and World.
	cfg := model.DefaultSettings()
	cfg.MaxStopwatches = 2
	cfg.MaxAlarms = 2
	cfg.MaxWorld = 2
	var cfgSnap ipc.StateSnapshot
	if err := client1.Call(ctx1, ipc.CmdSettingsUpdate, cfg, &cfgSnap); err != nil {
		t.Fatalf("CmdSettingsUpdate error = %v", err)
	}
	sh1.SetSnapshot(cfgSnap)

	// 1. Stopwatches: add running "Sprint", advance +12s -> lap, +8s -> lap, pause, add running "Endurance", verify limit=2.
	sh1.SetActiveTab(ui.TabStopwatch)
	sh1.SetStopwatchComposerInput("Sprint")
	if !sh1.SubmitNewStopwatch(true) {
		t.Fatalf("SubmitNewStopwatch(Sprint) failed: %s", sh1.LastError())
	}
	snap1, _ := sh1.Snapshot()
	swSprintID := snap1.State.Stopwatches[0].ID

	clk.Advance(12 * time.Second)
	if !sh1.StopwatchCardAction(swSprintID, "lap") {
		t.Fatalf("lap 1 failed: %s", sh1.LastError())
	}
	clk.Advance(8 * time.Second)
	if !sh1.StopwatchCardAction(swSprintID, "lap") {
		t.Fatalf("lap 2 failed: %s", sh1.LastError())
	}
	if !sh1.StopwatchCardAction(swSprintID, "toggle") {
		t.Fatalf("pause Sprint failed: %s", sh1.LastError())
	}
	sh1.SetStopwatchComposerInput("Endurance")
	if !sh1.SubmitNewStopwatch(true) {
		t.Fatalf("SubmitNewStopwatch(Endurance) failed: %s", sh1.LastError())
	}
	sh1.SetStopwatchComposerInput("Third")
	if sh1.SubmitNewStopwatch(true) || sh1.LastError() != "Limit 2 (change in Settings)" {
		t.Fatalf("stopwatch limit err = %q", sh1.LastError())
	}
	if err := client1.Call(ctx1, ipc.CmdStopwatchAdd, ipc.StopwatchAddParams{Label: "IPCExtra"}, nil); !errors.Is(err, model.ErrLimit) {
		t.Fatalf("IPC stopwatch add at limit = %v, want ErrLimit", err)
	}

	// 2. Alarms: 02:30 daily (falls inside spring-forward gap -> shifts to 03:30 EDT) + 03:40 one-shot.
	sh1.SetActiveTab(ui.TabAlarms)
	sh1.SetAlarmComposerInput("02", "30", "Gap Alarm", model.AllDays, audio.SoundPulse)
	if !sh1.SubmitNewAlarm() {
		t.Fatalf("SubmitNewAlarm(Gap Alarm) failed: %s", sh1.LastError())
	}
	sh1.SetAlarmComposerInput("03", "40", "OneShot", 0, audio.SoundBeep)
	if !sh1.SubmitNewAlarm() {
		t.Fatalf("SubmitNewAlarm(OneShot) failed: %s", sh1.LastError())
	}
	snap1, _ = sh1.Snapshot()
	if len(snap1.State.Alarms) != 2 {
		t.Fatalf("alarms len = %d, want 2", len(snap1.State.Alarms))
	}
	alarmOneShotID := snap1.State.Alarms[1].ID
	if !sh1.AlarmCardAction(alarmOneShotID, "toggle") || !sh1.AlarmCardAction(alarmOneShotID, "toggle") {
		t.Fatalf("toggle OneShot failed: %s", sh1.LastError())
	}
	sh1.SetAlarmComposerInput("09", "00", "Extra", 0, audio.SoundChime)
	if sh1.SubmitNewAlarm() || sh1.LastError() != "Limit 2 (change in Settings)" {
		t.Fatalf("alarm limit err = %q", sh1.LastError())
	}
	if err := client1.Call(ctx1, ipc.CmdAlarmAdd, ipc.AlarmAddParams{Hour: 9, Minute: 0}, nil); !errors.Is(err, model.ErrLimit) {
		t.Fatalf("IPC alarm add at limit = %v, want ErrLimit", err)
	}

	// 3. World clocks: search suggestion + custom 45m offset zone + limit=2.
	sh1.SetActiveTab(ui.TabWorld)
	sh1.SetWorldSearchQuery("New Delhi")
	if !sh1.AddWorldFromSuggestion(0) {
		t.Fatalf("AddWorldFromSuggestion(New Delhi) failed: %s", sh1.LastError())
	}
	sh1.SetWorldCustomInput("Kathmandu", "Nepal", "Asia/Kathmandu")
	if !sh1.SubmitCustomWorldClock() {
		t.Fatalf("SubmitCustomWorldClock(Kathmandu) failed: %s", sh1.LastError())
	}
	sh1.SetWorldSearchQuery("Tokyo")
	if sh1.AddWorldFromSuggestion(0) || sh1.LastError() != "Limit 2 (change in Settings)" {
		t.Fatalf("world limit err = %q", sh1.LastError())
	}
	if err := client1.Call(ctx1, ipc.CmdWorldAdd, ipc.WorldAddParams{City: "Tokyo", TZ: "Asia/Tokyo"}, nil); !errors.Is(err, model.ErrLimit) {
		t.Fatalf("IPC world add at limit = %v, want ErrLimit", err)
	}
	render1()

	// Close GUI window before alarms fire across the spring-forward gap.
	if err := client1.Call(ctx1, ipc.CmdHide, nil, nil); err != nil {
		t.Fatalf("CmdHide error = %v", err)
	}
	stopSub1()
	waitCond(t, 15*time.Second, func() bool {
		var st ipc.StatusPayload
		return client1.Call(ctx1, ipc.CmdStatus, nil, &st) == nil && !st.WindowOpen
	})

	// Advance to 03:30 EDT (t0 + 35m = 07:30Z): Gap Alarm fires once in background with sound.
	clk.WaitArmed(t)
	clk.Advance(34*time.Minute + 40*time.Second)
	waitCond(t, 15*time.Second, func() bool {
		return len(fn1.Snapshot()) >= 1 && ab1.PlayCount() >= 1
	})
	if !strings.Contains(fn1.Snapshot()[0].Title, "Gap Alarm") {
		t.Fatalf("gap alarm notice = %+v", fn1.Snapshot()[0])
	}

	// Advance +10m to 03:40 EDT (07:40Z): OneShot fires and disables itself.
	clk.WaitArmed(t)
	clk.Advance(10 * time.Minute)
	waitCond(t, 15*time.Second, func() bool {
		return len(fn1.Snapshot()) >= 2 && ab1.PlayCount() >= 2
	})
	if !strings.Contains(fn1.Snapshot()[1].Title, "OneShot") {
		t.Fatalf("oneshot alarm notice = %+v", fn1.Snapshot()[1])
	}

	// Shut down Daemon #1 cleanly, advance 1 hour while offline, and restart Daemon #2.
	cancel1()
	if err := <-done1; err != nil {
		t.Fatalf("Daemon #1 Run error = %v", err)
	}
	clk.Advance(time.Hour) // now = 04:40 EDT (08:40Z)

	fn2 := &fakeNotifier{}
	ab2 := &fakeAudioBackend{}
	ready2 := make(chan struct{})
	d2 := NewDaemon(DaemonConfig{
		ConfigDir:       dir,
		NoTray:          true,
		Clock:           clk,
		Loc:             nyLoc,
		Notifier:        fn2,
		Player:          audio.New(audio.Config{Backend: ab2, IdleSuspendDelay: -1}),
		PersistDebounce: 10 * time.Millisecond,
		Ready:           ready2,
		GUIExe:          exe,
		GUIArgs:         []string{"-test.run=^TestGUISubprocessHelper$", "--", "--gui", "--config-dir", dir},
		GUIEnv:          []string{"MAICLOCK_GUI_HELPER=1"},
	})
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	done2 := make(chan error, 1)
	go func() { done2 <- d2.Run(ctx2) }()
	<-ready2

	dial2, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("Dial Daemon #2 error = %v", err)
	}
	if err := dial2.Call(ctx2, ipc.CmdShow, nil, nil); err != nil {
		t.Fatalf("CmdShow Daemon #2 error = %v", err)
	}
	sh2, client2, render2, stopSub2 := connectGUIShell(t, ctx2, dir, shaper)
	defer stopSub2()

	snap2, _ := sh2.Snapshot()
	if len(snap2.State.Stopwatches) != 2 {
		t.Fatalf("persisted stopwatches = %+v, want 2", snap2.State.Stopwatches)
	}
	if snap2.State.Stopwatches[0].State != model.StatePaused ||
		snap2.State.Stopwatches[0].Accum != 20*time.Second ||
		len(snap2.State.Stopwatches[0].Laps) != 2 ||
		snap2.State.Stopwatches[0].Laps[0] != 12*time.Second ||
		snap2.State.Stopwatches[0].Laps[1] != 20*time.Second {
		t.Fatalf("persisted Sprint stopwatch = %+v", snap2.State.Stopwatches[0])
	}
	// Endurance started at 06:55:20Z; now is 08:40:00Z -> real elapsed across DST jump is 1h44m40s.
	wantEndurance := time.Hour + 44*time.Minute + 40*time.Second
	if got := ui.StopwatchElapsed(snap2.State.Stopwatches[1], clk.Now()); got != wantEndurance {
		t.Fatalf("persisted Endurance elapsed across DST = %v, want %v", got, wantEndurance)
	}

	if len(snap2.State.Alarms) != 2 || !snap2.State.Alarms[0].Enabled || snap2.State.Alarms[1].Enabled {
		t.Fatalf("persisted alarms = %+v", snap2.State.Alarms)
	}
	var st2 ipc.StatusPayload
	if err := client2.Call(ctx2, ipc.CmdStatus, nil, &st2); err != nil {
		t.Fatalf("CmdStatus Daemon #2 error = %v", err)
	}
	wantNextGap := time.Date(2026, 3, 9, 2, 30, 0, 0, nyLoc)
	if !st2.NextDeadline.Equal(wantNextGap) {
		t.Fatalf("Gap Alarm NextDeadline = %v, want %v", st2.NextDeadline, wantNextGap)
	}

	if len(snap2.State.World) != 2 {
		t.Fatalf("persisted world clocks = %+v, want 2", snap2.State.World)
	}
	_, sub0, _, err := ui.FormatWorldClockDisplay(snap2.State.World[0], clk.Now(), nyLoc, true)
	if err != nil || !strings.Contains(sub0, "UTC+5:30") {
		t.Fatalf("New Delhi display = (%q, %v), want UTC+5:30", sub0, err)
	}
	_, sub1, _, err := ui.FormatWorldClockDisplay(snap2.State.World[1], clk.Now(), nyLoc, true)
	if err != nil || !strings.Contains(sub1, "UTC+5:45") {
		t.Fatalf("Kathmandu display = (%q, %v), want UTC+5:45", sub1, err)
	}

	sh2.SetActiveTab(ui.TabWorld)
	sh2.BeginWorldEdit(snap2.State.World[1].ID)
	sh2.SetWorldEditInput("Patan", "Nepal", "Asia/Kathmandu")
	if !sh2.SaveWorldEdit() {
		t.Fatalf("SaveWorldEdit failed: %s", sh2.LastError())
	}
	render2()

	if err := client2.Call(ctx2, ipc.CmdHide, nil, nil); err != nil {
		t.Fatalf("CmdHide Daemon #2 error = %v", err)
	}
	if err := client2.Call(ctx2, ipc.CmdQuit, nil, nil); err != nil {
		t.Fatalf("CmdQuit Daemon #2 error = %v", err)
	}
	select {
	case err := <-done2:
		if err != nil {
			t.Fatalf("Daemon #2 Run error = %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("Daemon #2 did not exit after CmdQuit")
	}

	// 4. DST Fall-Back Fold (2026-11-01 in America/New_York): 01:30 occurs twice; daemon must fire once only.
	fallDir := t.TempDir()
	fallT0 := time.Date(2026, 11, 1, 4, 50, 0, 0, time.UTC) // 00:50 EDT (40m before first 01:30 EDT)
	fallClk := newTestClock(fallT0)
	fallFn := &fakeNotifier{}
	fallAb := &fakeAudioBackend{}
	fallReady := make(chan struct{})
	dFall := NewDaemon(DaemonConfig{
		ConfigDir:       fallDir,
		NoTray:          true,
		Clock:           fallClk,
		Loc:             nyLoc,
		Notifier:        fallFn,
		Player:          audio.New(audio.Config{Backend: fallAb, IdleSuspendDelay: -1}),
		PersistDebounce: 10 * time.Millisecond,
		Ready:           fallReady,
	})
	fallCtx, fallCancel := context.WithCancel(context.Background())
	defer fallCancel()
	fallDone := make(chan error, 1)
	go func() { fallDone <- dFall.Run(fallCtx) }()
	<-fallReady

	fallClient, err := ipc.Dial(fallDir)
	if err != nil {
		t.Fatalf("Dial fall daemon error = %v", err)
	}
	if err := fallClient.Call(fallCtx, ipc.CmdAlarmAdd, ipc.AlarmAddParams{
		Label: "Fold", Hour: 1, Minute: 30, Days: model.AllDays, SoundID: audio.SoundChime,
	}, nil); err != nil {
		t.Fatalf("CmdAlarmAdd fold error = %v", err)
	}

	// First 01:30 EDT = 05:30Z (+40m): fires once.
	fallClk.WaitArmed(t)
	fallClk.Advance(40 * time.Minute)
	waitCond(t, 3*time.Second, func() bool {
		return len(fallFn.Snapshot()) == 1 && fallAb.PlayCount() == 1
	})

	// Second 01:30 EST = 06:30Z (+1h): must NOT fire again; NextDeadline must be tomorrow 01:30 EST.
	fallClk.WaitArmed(t)
	fallClk.Advance(time.Hour)
	var fallStatus ipc.StatusPayload
	if err := fallClient.Call(fallCtx, ipc.CmdStatus, nil, &fallStatus); err != nil {
		t.Fatalf("CmdStatus fall error = %v", err)
	}
	wantTomorrow := time.Date(2026, 11, 2, 1, 30, 0, 0, nyLoc)
	if !fallStatus.NextDeadline.Equal(wantTomorrow) {
		t.Fatalf("Fold NextDeadline = %v, want %v", fallStatus.NextDeadline, wantTomorrow)
	}
	if len(fallFn.Snapshot()) != 1 || fallAb.PlayCount() != 1 {
		t.Fatalf("fold alarm fired twice: notices=%d plays=%d", len(fallFn.Snapshot()), fallAb.PlayCount())
	}

	fallCancel()
	if err := <-fallDone; err != nil {
		t.Fatalf("fall daemon Run error = %v", err)
	}
}

func TestPhase9SettingsAutostartSoundAndPersistence(t *testing.T) {
	t.Parallel()

	t.Run("settings_persistence_validation_sound_and_supported_autostart", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		var (
			mu       sync.Mutex
			applyLog []bool
			lastExe  string
		)
		asMgr := &stubAutostartManager{
			cap: autostart.Capability{
				Supported: true,
				Method:    "stub",
				Note:      "test autostart manager",
			},
			onApply: func(enabled bool, exePath string) error {
				mu.Lock()
				applyLog = append(applyLog, enabled)
				lastExe = exePath
				mu.Unlock()
				return nil
			},
		}

		ab1 := &fakeAudioBackend{}
		ready1 := make(chan struct{})
		d1 := NewDaemon(DaemonConfig{
			ConfigDir:       dir,
			NoTray:          true,
			Autostart:       asMgr,
			AutostartExe:    "/usr/local/bin/maiclock",
			Notifier:        notify.Nop{},
			Player:          audio.New(audio.Config{Backend: ab1, IdleSuspendDelay: -1}),
			PersistDebounce: 10 * time.Millisecond,
			Ready:           ready1,
		})
		ctx1, cancel1 := context.WithCancel(context.Background())
		defer cancel1()
		done1 := make(chan error, 1)
		go func() { done1 <- d1.Run(ctx1) }()
		<-ready1

		c1, err := ipc.Dial(dir)
		if err != nil {
			t.Fatalf("Dial 1 error = %v", err)
		}

		// Initial capabilities must report supported autostart.
		var snap0 ipc.StateSnapshot
		if err := c1.Call(ctx1, ipc.CmdGetState, nil, &snap0); err != nil {
			t.Fatalf("CmdGetState error = %v", err)
		}
		if !snap0.Capabilities.AutostartSupported || snap0.Capabilities.AutostartMethod != "stub" {
			t.Fatalf("Capabilities = %+v, want supported stub", snap0.Capabilities)
		}

		// Reject invalid settings over IPC and verify existing settings remain intact.
		invalid := snap0.State.Settings
		invalid.Volume = 101
		if err := c1.Call(ctx1, ipc.CmdSettingsUpdate, invalid, nil); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("expected ErrInvalid for volume=101, got %v", err)
		}
		invalidAccent := snap0.State.Settings
		invalidAccent.Accent = "emerald"
		if err := c1.Call(ctx1, ipc.CmdSettingsUpdate, invalidAccent, nil); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("expected ErrInvalid for accent=emerald, got %v", err)
		}
		invalidLimit := snap0.State.Settings
		invalidLimit.MaxAlarms = 0
		if err := c1.Call(ctx1, ipc.CmdSettingsUpdate, invalidLimit, nil); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("expected ErrInvalid for MaxAlarms=0, got %v", err)
		}

		// Apply comprehensive valid settings update.
		updated := model.Settings{
			Theme:          model.ThemeLight,
			Accent:         "#3B82F6",
			Density:        model.DensityCompact,
			TextScale:      model.TextLarge,
			TimeFormat24h:  false,
			MaxTimers:      15,
			MaxStopwatches: 6,
			MaxAlarms:      30,
			MaxWorld:       12,
			Presets:        [model.NumPresets]time.Duration{30 * time.Second, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 25 * time.Minute, 45 * time.Minute},
			Volume:         35,
			Autostart:      true,
		}
		var snapUpdated ipc.StateSnapshot
		if err := c1.Call(ctx1, ipc.CmdSettingsUpdate, updated, &snapUpdated); err != nil {
			t.Fatalf("CmdSettingsUpdate error = %v", err)
		}
		if snapUpdated.State.Settings != updated {
			t.Fatalf("updated settings = %+v, want %+v", snapUpdated.State.Settings, updated)
		}

		mu.Lock()
		if len(applyLog) != 1 || !applyLog[0] || lastExe != "/usr/local/bin/maiclock" {
			mu.Unlock()
			t.Fatalf("autostart applyLog=%v lastExe=%q", applyLog, lastExe)
		}
		mu.Unlock()

		// TestSound uses updated Volume (35%).
		if err := c1.Call(ctx1, ipc.CmdTestSound, ipc.TestSoundParams{SoundID: audio.SoundBeep}, nil); err != nil {
			t.Fatalf("CmdTestSound error = %v", err)
		}
		if gotVol := ab1.LastVolume(); gotVol != 35 {
			t.Fatalf("played sound volume = %d, want 35", gotVol)
		}

		cancel1()
		if err := <-done1; err != nil {
			t.Fatalf("daemon 1 exit error = %v", err)
		}

		// Restart daemon and verify all settings persisted across restarts.
		ready2 := make(chan struct{})
		d2 := NewDaemon(DaemonConfig{
			ConfigDir:       dir,
			NoTray:          true,
			Autostart:       asMgr,
			Notifier:        notify.Nop{},
			Player:          audio.New(audio.Config{Backend: &fakeAudioBackend{}, IdleSuspendDelay: -1}),
			PersistDebounce: 10 * time.Millisecond,
			Ready:           ready2,
		})
		ctx2, cancel2 := context.WithCancel(context.Background())
		defer cancel2()
		done2 := make(chan error, 1)
		go func() { done2 <- d2.Run(ctx2) }()
		<-ready2

		c2, err := ipc.Dial(dir)
		if err != nil {
			t.Fatalf("Dial 2 error = %v", err)
		}
		var snap2 ipc.StateSnapshot
		if err := c2.Call(ctx2, ipc.CmdGetState, nil, &snap2); err != nil {
			t.Fatalf("CmdGetState 2 error = %v", err)
		}
		if snap2.State.Settings != updated {
			t.Fatalf("reloaded settings = %+v, want %+v", snap2.State.Settings, updated)
		}

		// Turn autostart back off and verify manager receives false.
		updated.Autostart = false
		if err := c2.Call(ctx2, ipc.CmdSettingsUpdate, updated, nil); err != nil {
			t.Fatalf("disable autostart error = %v", err)
		}
		mu.Lock()
		if len(applyLog) != 2 || applyLog[1] {
			mu.Unlock()
			t.Fatalf("autostart disable log = %v, want [true false]", applyLog)
		}
		mu.Unlock()

		cancel2()
		if err := <-done2; err != nil {
			t.Fatalf("daemon 2 exit error = %v", err)
		}
	})

	t.Run("unsupported_autostart_rejected_without_corrupting_settings", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		ready := make(chan struct{})
		d := NewDaemon(DaemonConfig{
			ConfigDir: dir,
			NoTray:    true,
			Autostart: autostart.UnsupportedManager{
				Method: "unsupported",
				Note:   "macOS Login Items require Phase 11 .app bundle",
			},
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
		if snap.Capabilities.AutostartSupported || !strings.Contains(snap.Capabilities.AutostartNote, "macOS") {
			t.Fatalf("Capabilities = %+v, want unsupported macOS note", snap.Capabilities)
		}

		wantEnable := snap.State.Settings
		wantEnable.Autostart = true
		err = c.Call(ctx, ipc.CmdSettingsUpdate, wantEnable, nil)
		if !errors.Is(err, ipc.ErrUnsupported) {
			t.Fatalf("expected ipc.ErrUnsupported enabling autostart, got %v", err)
		}

		var after ipc.StateSnapshot
		if err := c.Call(ctx, ipc.CmdGetState, nil, &after); err != nil {
			t.Fatalf("CmdGetState after error = %v", err)
		}
		if after.State.Settings.Autostart {
			t.Fatal("Autostart became true despite ErrUnsupported")
		}

		// Non-autostart settings still succeed normally when Autostart stays false.
		other := after.State.Settings
		other.Theme = model.ThemeGraphite
		if err := c.Call(ctx, ipc.CmdSettingsUpdate, other, nil); err != nil {
			t.Fatalf("non-autostart SettingsUpdate failed on unsupported autostart host: %v", err)
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatalf("daemon Run error = %v", err)
		}
	})
}

func TestPhase10DaemonZeroGoroutineLeakAndDeadlineWakeup(t *testing.T) {
	dir := t.TempDir()
	ready := make(chan struct{})
	d := NewDaemon(DaemonConfig{
		ConfigDir: dir,
		NoTray:    true,
		Ready:     ready,
		GUIExe:    os.Args[0],
		GUIArgs:   []string{"-test.run=^TestGUISubprocessHelper$", "--", "--gui", "--config-dir", dir},
		GUIEnv:    []string{"MAICLOCK_GUI_HELPER=1"},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- d.Run(ctx)
	}()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("daemon not ready")
	}

	c, err := ipc.Dial(dir)
	if err != nil {
		t.Fatalf("ipc.Dial: %v", err)
	}

	// Warm up one GUI open/close + subscribe cycle, then record baseline goroutines.
	if err := c.Call(ctx, ipc.CmdShow, nil, nil); err != nil {
		t.Fatalf("warmup CmdShow: %v", err)
	}
	waitCond(t, 15*time.Second, func() bool {
		var st ipc.StatusPayload
		return c.Call(ctx, ipc.CmdStatus, nil, &st) == nil && st.WindowOpen
	})
	if err := c.Call(ctx, ipc.CmdHide, nil, nil); err != nil {
		t.Fatalf("warmup CmdHide: %v", err)
	}
	waitCond(t, 15*time.Second, func() bool {
		var st ipc.StatusPayload
		return c.Call(ctx, ipc.CmdStatus, nil, &st) == nil && !st.WindowOpen
	})
	time.Sleep(100 * time.Millisecond)
	baseGoroutines := runtime.NumGoroutine()

	for i := 0; i < 10; i++ {
		if err := c.Call(ctx, ipc.CmdShow, nil, nil); err != nil {
			t.Fatalf("cycle %d CmdShow: %v", i, err)
		}
		waitCond(t, 3*time.Second, func() bool {
			var st ipc.StatusPayload
			return c.Call(ctx, ipc.CmdStatus, nil, &st) == nil && st.WindowOpen
		})
		if err := c.Call(ctx, ipc.CmdHide, nil, nil); err != nil {
			t.Fatalf("cycle %d CmdHide: %v", i, err)
		}
		waitCond(t, 3*time.Second, func() bool {
			var st ipc.StatusPayload
			return c.Call(ctx, ipc.CmdStatus, nil, &st) == nil && !st.WindowOpen
		})
	}

	waitCond(t, 2*time.Second, func() bool {
		return runtime.NumGoroutine() <= baseGoroutines+1
	})

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon Run error = %v", err)
	}
}

type stubAutostartManager struct {
	cap     autostart.Capability
	onApply func(enabled bool, exePath string) error
}

func (m *stubAutostartManager) Capability() autostart.Capability { return m.cap }
func (m *stubAutostartManager) Apply(enabled bool, exePath string) error {
	return m.onApply(enabled, exePath)
}

func waitCond(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for condition")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func expectEvent(t *testing.T, ch <-chan ipc.NotificationEvent, want ipc.EventKind) {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("event channel closed while waiting for %s", want)
			}
			if ev.Kind == want {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for event %s", want)
		}
	}
}
