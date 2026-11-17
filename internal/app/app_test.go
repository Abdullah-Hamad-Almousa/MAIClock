package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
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
			os.Exit(Run(os.Args[i+1:], os.Stdout, os.Stderr))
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
	deadline := time.After(3 * time.Second)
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

	waitCond(t, 3*time.Second, func() bool {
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
	waitCond(t, 3*time.Second, func() bool {
		var st ipc.StatusPayload
		return c.Call(ctx, ipc.CmdStatus, nil, &st) == nil && !st.WindowOpen
	})

	// Re-open GUI on demand, then --quit shuts down daemon and GUI child cleanly.
	if code := RunContext(ctx, []string{"--config-dir", dir, "--show"}, &out, &errBuf); code != 0 {
		t.Fatalf("second --show exit code = %d", code)
	}
	waitCond(t, 3*time.Second, func() bool {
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
	deadline := time.After(3 * time.Second)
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
