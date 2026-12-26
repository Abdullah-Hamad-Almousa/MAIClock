package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"maiclock/assets"
	"maiclock/internal/audio"
	"maiclock/internal/autostart"
	"maiclock/internal/ipc"
	"maiclock/internal/model"
	"maiclock/internal/notify"
	"maiclock/internal/scheduler"
	"maiclock/internal/storage"
	"maiclock/internal/tray"
)

// DefaultPersistDebounce coalesces rapid state mutations before writing JSON to disk.
const DefaultPersistDebounce = 250 * time.Millisecond

// DaemonConfig configures a MAIClock background daemon.
type DaemonConfig struct {
	ConfigDir       string
	Store           *storage.Store
	Notifier        notify.Notifier
	Player          *audio.Player
	Clock           scheduler.Clock
	Loc             *time.Location
	TrayBackend     tray.Backend
	NoTray          bool
	ShowOnStart     bool
	Autostart       autostart.Manager
	AutostartExe    string
	PersistDebounce time.Duration
	Stderr          io.Writer
	Ready           chan<- struct{}

	// Optional overrides for launching the child GUI process (used in tests).
	GUIExe    string
	GUIArgs   []string
	GUIEnv    []string
	GUIStdout io.Writer
	GUIStderr io.Writer
}

// Daemon owns the background scheduler, state persistence, tray menu, local IPC
// server, alert notifications/audio, and on-demand GUI child process.
type Daemon struct {
	configDir       string
	store           *storage.Store
	notifier        notify.Notifier
	player          *audio.Player
	clock           scheduler.Clock
	loc             *time.Location
	trayBackend     tray.Backend
	noTray          bool
	showOnStart     bool
	autostart       autostart.Manager
	autostartExe    string
	persistDebounce time.Duration
	stderr          io.Writer
	ready           chan<- struct{}

	guiExe    string
	guiArgs   []string
	guiEnv    []string
	guiStdout io.Writer
	guiStderr io.Writer

	lock     *ipc.Lock
	sched    *scheduler.Scheduler
	ipcSrv   *ipc.Server
	trayCtrl *tray.Controller

	runCtx    context.Context
	cancelRun context.CancelFunc

	eventLoopDone chan struct{}
	shutdownOnce  sync.Once
	wg            sync.WaitGroup
	persistMu     sync.Mutex

	mu           sync.Mutex
	state        model.State
	revision     uint64
	dirty        bool
	persistTimer *time.Timer
	stopping     bool

	guiCmd        *exec.Cmd
	guiDone       chan struct{}
	windowOpen    bool
	windowClosing bool

	audioWatchGen uint64
	notifySem     chan struct{}
}

const maxPendingNotifications = 8

// NewDaemon constructs a Daemon from cfg without performing I/O. Call Run to start it.
func NewDaemon(cfg DaemonConfig) *Daemon {
	debounce := cfg.PersistDebounce
	if debounce <= 0 {
		debounce = DefaultPersistDebounce
	}
	return &Daemon{
		configDir:       cfg.ConfigDir,
		notifySem:       make(chan struct{}, maxPendingNotifications),
		store:           cfg.Store,
		notifier:        cfg.Notifier,
		player:          cfg.Player,
		clock:           cfg.Clock,
		loc:             cfg.Loc,
		trayBackend:     cfg.TrayBackend,
		noTray:          cfg.NoTray,
		showOnStart:     cfg.ShowOnStart,
		autostart:       cfg.Autostart,
		autostartExe:    cfg.AutostartExe,
		persistDebounce: debounce,
		stderr:          cfg.Stderr,
		ready:           cfg.Ready,
		guiExe:          cfg.GUIExe,
		guiArgs:         append([]string(nil), cfg.GUIArgs...),
		guiEnv:          append([]string(nil), cfg.GUIEnv...),
		guiStdout:       cfg.GUIStdout,
		guiStderr:       cfg.GUIStderr,
		state:           model.DefaultState(),
	}
}

// Run acquires the single-instance lock, restores persisted state, starts the
// scheduler and IPC server, and runs the tray loop on the calling goroutine.
// On macOS Cocoa builds, Run must be called on the main OS thread.
func (d *Daemon) Run(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	if d.configDir == "" {
		dir, err := ipc.DefaultConfigDir()
		if err != nil {
			return err
		}
		d.configDir = dir
	}

	lock, err := ipc.AcquireLock(d.configDir)
	if err != nil {
		return err
	}
	d.lock = lock
	releasedByShutdown := false
	defer func() {
		if !releasedByShutdown {
			_ = d.lock.Release()
		}
	}()

	if d.store == nil {
		d.store = storage.New(filepath.Join(d.configDir, storage.FileName))
	}
	st, _, err := d.store.Load()
	if err != nil {
		return err
	}

	pngIcon, _ := assets.TrayIconPNG()
	icoIcon, _ := assets.TrayIconICO()

	if d.notifier == nil {
		var iconArg any
		if len(pngIcon) > 0 {
			iconArg = pngIcon
		}
		n, nerr := notify.New(notify.Config{AppName: Name, Icon: iconArg})
		if nerr != nil {
			d.notifier = notify.Nop{}
		} else {
			d.notifier = n
		}
	}
	if d.player == nil {
		d.player = audio.New(audio.Config{})
	}
	if d.autostart == nil {
		d.autostart = autostart.DefaultManager()
	}

	d.sched = scheduler.New(scheduler.Config{
		Clock: d.clock,
		Loc:   d.loc,
	})
	if err := d.sched.Update(func(e *scheduler.Engine, now time.Time) error {
		for _, t := range st.Timers {
			if err := e.AddTimer(t); err != nil {
				return err
			}
		}
		for _, a := range st.Alarms {
			if err := e.SetAlarm(a, now); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		_ = d.player.Close()
		return err
	}
	// Run a follow-up update so Scheduler.Update advances any persisted running
	// timers whose EndAt elapsed while the daemon was down, syncing d.state
	// before ready closes while preserving their TimerFinished events for Start().
	if err := d.sched.Update(func(e *scheduler.Engine, _ time.Time) error {
		st.Timers = e.Timers()
		st.Alarms = e.Alarms()
		return nil
	}); err != nil {
		_ = d.player.Close()
		return err
	}

	d.mu.Lock()
	d.state = cloneState(st)
	d.revision = 1
	initMenu := d.menuStateLocked()
	d.mu.Unlock()

	d.runCtx, d.cancelRun = context.WithCancel(ctx)

	backend := d.trayBackend
	if d.noTray {
		backend = tray.NewHeadlessBackend()
	} else if backend == nil {
		backend = tray.DefaultBackend()
	}

	d.trayCtrl = tray.New(tray.Config{
		Backend:      backend,
		IconPNG:      pngIcon,
		IconICO:      icoIcon,
		InitialState: initMenu,
		Callbacks: tray.Callbacks{
			OnOpenWindow:      func() { go func() { _, _ = d.Dispatch(ipc.CmdShow, nil) }() },
			OnStartPreset:     func(idx int) { go d.startPresetTimer(idx) },
			OnToggleTimers:    func() { go d.toggleTimersFromTray() },
			OnResetFinished:   func() { go d.resetFinishedTimers() },
			OnStopSound:       func() { go func() { _, _ = d.Dispatch(ipc.CmdStopSound, nil) }() },
			OnToggleAutostart: func() { go d.toggleAutostartFromTray() },
			OnQuit:            func() { d.RequestShutdown() },
		},
	})

	srv, err := ipc.NewServer(ipc.ServerConfig{
		Dir:     d.configDir,
		Handler: d.Dispatch,
	})
	if err != nil {
		d.cancelRun()
		_ = d.player.Close()
		return err
	}
	d.ipcSrv = srv

	if err := d.sched.Start(); err != nil {
		d.cancelRun()
		_ = srv.Close()
		_ = d.player.Close()
		return err
	}

	d.eventLoopDone = make(chan struct{})
	go d.eventLoop()

	if d.showOnStart && d.runCtx.Err() == nil {
		if err := d.openGUI(); err != nil && d.stderr != nil {
			fmt.Fprintf(d.stderr, "%s: failed to open window on startup: %v\n", ExeName, err)
		}
	}

	if d.ready != nil {
		close(d.ready)
	}

	trayErr := d.trayCtrl.Run(d.runCtx)
	if trayErr != nil {
		if errors.Is(trayErr, tray.ErrTrayUnavailable) {
			if d.stderr != nil {
				fmt.Fprintf(d.stderr, "%s: system tray unavailable (%v); running headless\n", ExeName, trayErr)
			}
			trayErr = nil
			<-d.runCtx.Done()
		} else {
			d.RequestShutdown()
		}
	}

	d.Shutdown()
	releasedByShutdown = true
	return trayErr
}

// RequestShutdown triggers asynchronous daemon shutdown. Safe to call repeatedly.
func (d *Daemon) RequestShutdown() {
	if d.cancelRun != nil {
		d.cancelRun()
	}
	if d.trayCtrl != nil {
		d.trayCtrl.Quit()
	}
}

// Shutdown stops the GUI child, scheduler, audio player, IPC server, flushes
// dirty state atomically to disk, and releases the single-instance lock.
func (d *Daemon) Shutdown() {
	d.shutdownOnce.Do(func() {
		d.RequestShutdown()

		d.mu.Lock()
		d.stopping = true
		if d.persistTimer != nil {
			d.persistTimer.Stop()
			d.persistTimer = nil
		}
		rev := d.revision
		d.mu.Unlock()

		if d.ipcSrv != nil {
			d.ipcSrv.Broadcast(ipc.NotificationEvent{
				Kind:      ipc.EventDaemonStopping,
				Revision:  rev,
				Timestamp: d.now(),
			})
		}

		d.closeGUI(2 * time.Second)

		if d.sched != nil {
			left := d.sched.Stop()
			if d.eventLoopDone != nil {
				<-d.eventLoopDone
			}
			for _, ev := range left {
				d.processSchedulerEvent(ev, true)
			}
		}

		if d.player != nil {
			_ = d.player.Close()
		}

		d.wg.Wait()
		d.flushPersist()

		if d.ipcSrv != nil {
			_ = d.ipcSrv.Close()
		}
		if d.lock != nil {
			_ = d.lock.Release()
		}
	})
}

func (d *Daemon) now() time.Time {
	if d.clock != nil {
		return d.clock.Now()
	}
	return time.Now()
}

func (d *Daemon) eventLoop() {
	defer close(d.eventLoopDone)
	for ev := range d.sched.Events() {
		d.processSchedulerEvent(ev, false)
	}
}

func (d *Daemon) processSchedulerEvent(ev scheduler.Event, shuttingDown bool) {
	var (
		label   string
		total   time.Duration
		soundID string
		hour    int
		minute  int
		use24h  bool
		vol     int
		rev     uint64
		ms      tray.MenuState
	)

	d.mu.Lock()
	if !shuttingDown && d.sched != nil {
		_ = d.sched.Update(func(e *scheduler.Engine, _ time.Time) error {
			d.state.Timers = e.Timers()
			d.state.Alarms = e.Alarms()
			return nil
		})
	} else {
		// Scheduler has already stopped; mirror the final Engine state change directly.
		d.applyStoppedEventLocked(ev)
	}

	use24h = d.state.Settings.TimeFormat24h
	vol = d.state.Settings.Volume
	switch ev.Kind {
	case scheduler.TimerFinished:
		for _, t := range d.state.Timers {
			if t.ID == ev.ID {
				label, total, soundID = t.Label, t.Total, t.SoundID
				break
			}
		}
	case scheduler.AlarmFired, scheduler.AlarmMissed:
		for _, a := range d.state.Alarms {
			if a.ID == ev.ID {
				label, hour, minute, soundID = a.Label, a.Hour, a.Minute, a.SoundID
				break
			}
		}
	}

	d.revision++
	rev = d.revision
	d.dirty = true
	if !shuttingDown {
		d.armPersistLocked()
	}
	ms = d.menuStateLocked()
	d.mu.Unlock()

	var notice notify.Notice
	switch ev.Kind {
	case scheduler.TimerFinished:
		notice = notify.ForTimerFinished(label, total)
	case scheduler.AlarmFired:
		notice = notify.ForAlarmFired(label, hour, minute, use24h)
	case scheduler.AlarmMissed:
		notice = notify.ForAlarmMissed(label, ev.Scheduled, use24h)
	}
	if !shuttingDown && (ev.Kind == scheduler.TimerFinished || ev.Kind == scheduler.AlarmFired) {
		_ = d.playAlertSound(soundID, vol, true)
		ms.SoundPlaying = d.player != nil && d.player.IsPlaying()
	}

	if d.notifier != nil && notice.Validate() == nil {
		if shuttingDown {
			_ = d.notifier.Notify(notice)
		} else {
			d.dispatchNotify(notice)
		}
	}

	if d.trayCtrl != nil && !shuttingDown {
		d.trayCtrl.UpdateState(ms)
	}
	if d.ipcSrv != nil && !shuttingDown {
		d.ipcSrv.Broadcast(ipc.NotificationEvent{
			Kind:         ipc.EventDeadline,
			Revision:     rev,
			DeadlineKind: ev.Kind,
			ItemID:       ev.ID,
			Timestamp:    ev.Fired,
		})
	}
}

// dispatchNotify sends a desktop notification on a bounded background goroutine
// so slow platform notification backends (e.g. macOS osascript fallback) never
// delay alert audio playback or stall eventLoop.
func (d *Daemon) dispatchNotify(notice notify.Notice) {
	if d.notifySem != nil {
		select {
		case d.notifySem <- struct{}{}:
		default:
			return
		}
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		if d.notifySem != nil {
			defer func() { <-d.notifySem }()
		}
		_ = d.notifier.Notify(notice)
	}()
}

func (d *Daemon) applyStoppedEventLocked(ev scheduler.Event) {
	switch ev.Kind {
	case scheduler.TimerFinished:
		for i := range d.state.Timers {
			if d.state.Timers[i].ID == ev.ID {
				d.state.Timers[i].State = model.StateFinished
				d.state.Timers[i].Remaining = 0
				break
			}
		}
	case scheduler.AlarmFired, scheduler.AlarmMissed:
		for i := range d.state.Alarms {
			if d.state.Alarms[i].ID == ev.ID && d.state.Alarms[i].Days == 0 {
				d.state.Alarms[i].Enabled = false
				break
			}
		}
	}
}

func (d *Daemon) playAlertSound(soundID string, volume int, loop bool) error {
	if d.player == nil {
		return nil
	}
	if volume < 0 || volume > 100 {
		return fmt.Errorf("%w: volume %d outside 0-100", model.ErrInvalid, volume)
	}
	if _, err := audio.ResolveSoundID(soundID); err != nil {
		return fmt.Errorf("%w: %v", model.ErrInvalid, err)
	}
	var err error
	if loop {
		err = d.player.PlayLoop(soundID, volume, audio.DefaultLoopGap)
	} else {
		err = d.player.Play(soundID, volume)
	}
	if err != nil {
		return err
	}
	if d.player.IsPlaying() {
		d.mu.Lock()
		d.audioWatchGen++
		gen := d.audioWatchGen
		if !d.stopping {
			d.wg.Add(1)
			go d.watchAudioStop(gen)
		}
		d.mu.Unlock()
	}
	return nil
}

func (d *Daemon) watchAudioStop(gen uint64) {
	defer d.wg.Done()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-d.runCtx.Done():
			return
		case <-ticker.C:
			d.mu.Lock()
			same := d.audioWatchGen == gen && !d.stopping
			d.mu.Unlock()
			if !same {
				return
			}
			if !d.player.IsPlaying() {
				d.refreshTray()
				d.broadcastStateChanged()
				return
			}
		}
	}
}

func (d *Daemon) broadcastStateChanged() {
	if d.ipcSrv == nil {
		return
	}
	d.mu.Lock()
	rev := d.revision
	stopping := d.stopping
	d.mu.Unlock()
	if stopping {
		return
	}
	d.ipcSrv.Broadcast(ipc.NotificationEvent{
		Kind:      ipc.EventStateChanged,
		Revision:  rev,
		Timestamp: d.now(),
	})
}

func (d *Daemon) refreshTray() {
	if d.trayCtrl == nil {
		return
	}
	d.mu.Lock()
	ms := d.menuStateLocked()
	d.mu.Unlock()
	d.trayCtrl.UpdateState(ms)
}

func (d *Daemon) menuStateLocked() tray.MenuState {
	ms := tray.MenuState{
		WindowOpen:         d.windowOpen,
		SoundPlaying:       d.player != nil && d.player.IsPlaying(),
		Autostart:          d.state.Settings.Autostart,
		AutostartSupported: d.capabilitiesLocked().AutostartSupported,
		Presets:            d.state.Settings.Presets,
	}
	for _, t := range d.state.Timers {
		switch t.State {
		case model.StateRunning:
			ms.RunningTimers++
		case model.StatePaused:
			ms.PausedTimers++
		case model.StateFinished:
			ms.FinishedTimers++
		}
	}
	for _, s := range d.state.Stopwatches {
		if s.State == model.StateRunning {
			ms.RunningStopwatches++
		}
	}
	for _, a := range d.state.Alarms {
		if a.Enabled {
			ms.EnabledAlarms++
		}
	}
	return ms
}

func (d *Daemon) armPersistLocked() {
	if d.stopping || d.store == nil {
		return
	}
	if d.persistTimer != nil {
		d.persistTimer.Stop()
	}
	delay := d.persistDebounce
	if delay <= 0 {
		delay = DefaultPersistDebounce
	}
	d.persistTimer = time.AfterFunc(delay, d.flushPersist)
}

func (d *Daemon) flushPersist() {
	if d.store == nil {
		return
	}
	d.persistMu.Lock()
	defer d.persistMu.Unlock()

	d.mu.Lock()
	if !d.dirty {
		d.mu.Unlock()
		return
	}
	rev := d.revision
	snap := cloneState(d.state)
	d.mu.Unlock()

	if err := d.store.Save(snap); err != nil {
		if d.stderr != nil {
			fmt.Fprintf(d.stderr, "%s: failed to save state: %v\n", ExeName, err)
		}
		return
	}

	d.mu.Lock()
	if d.revision == rev {
		d.dirty = false
	}
	d.mu.Unlock()
}

// Dispatch executes an IPC or internal tray command against daemon state.
func (d *Daemon) Dispatch(cmd string, rawParams json.RawMessage) (any, error) {
	switch cmd {
	case ipc.CmdPing:
		return map[string]any{
			"pong":    true,
			"pid":     os.Getpid(),
			"version": Version(),
		}, nil
	case ipc.CmdStatus:
		return d.buildStatus()
	case ipc.CmdGetState:
		return d.buildSnapshot()
	case ipc.CmdShow:
		if err := d.openGUI(); err != nil {
			return nil, err
		}
		return d.buildSnapshot()
	case ipc.CmdHide:
		d.closeGUI(2 * time.Second)
		return map[string]bool{"hidden": true}, nil
	case ipc.CmdQuit:
		d.RequestShutdown()
		return map[string]bool{"quitting": true}, nil
	case ipc.CmdStopSound:
		if d.player != nil {
			d.player.Stop()
		}
		d.refreshTray()
		d.broadcastStateChanged()
		return map[string]bool{"stopped": true}, nil
	case ipc.CmdTestSound:
		var p ipc.TestSoundParams
		if len(rawParams) > 0 {
			if err := ipc.DecodeParams(rawParams, &p); err != nil {
				return nil, err
			}
		}
		d.mu.Lock()
		vol := d.state.Settings.Volume
		d.mu.Unlock()
		if p.Volume != nil {
			vol = *p.Volume
		}
		if err := d.playAlertSound(p.SoundID, vol, false); err != nil {
			return nil, err
		}
		d.refreshTray()
		d.broadcastStateChanged()
		return map[string]bool{"playing": d.player != nil && d.player.IsPlaying()}, nil

	case ipc.CmdTimerAdd:
		var p ipc.TimerAddParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateSchedState(func(st *model.State, e *scheduler.Engine, now time.Time) error {
			if len(st.Timers) >= st.Settings.MaxTimers {
				return fmt.Errorf("%w: timer limit is %d (change in Settings)", model.ErrLimit, st.Settings.MaxTimers)
			}
			tm, err := model.NewTimer(p.Label, p.Total)
			if err != nil {
				return err
			}
			tm.SoundID = p.SoundID
			if err := tm.Validate(); err != nil {
				return err
			}
			if err := e.AddTimer(tm); err != nil {
				return err
			}
			if p.StartImmediately {
				if err := e.StartTimer(tm.ID, now); err != nil {
					return err
				}
			}
			st.Timers = e.Timers()
			return nil
		})
	case ipc.CmdTimerStart:
		return d.mutateTimerID(rawParams, func(e *scheduler.Engine, id string, now time.Time) error {
			return e.StartTimer(id, now)
		})
	case ipc.CmdTimerPause:
		return d.mutateTimerID(rawParams, func(e *scheduler.Engine, id string, now time.Time) error {
			return e.PauseTimer(id, now)
		})
	case ipc.CmdTimerResume:
		return d.mutateTimerID(rawParams, func(e *scheduler.Engine, id string, now time.Time) error {
			return e.ResumeTimer(id, now)
		})
	case ipc.CmdTimerToggle:
		return d.mutateTimerID(rawParams, func(e *scheduler.Engine, id string, now time.Time) error {
			t, ok := e.Timer(id)
			if !ok {
				return fmt.Errorf("%w: timer %q", scheduler.ErrNotFound, id)
			}
			switch t.State {
			case model.StateRunning:
				return e.PauseTimer(id, now)
			case model.StatePaused:
				return e.ResumeTimer(id, now)
			default:
				return e.StartTimer(id, now)
			}
		})
	case ipc.CmdTimerRestart:
		return d.mutateTimerID(rawParams, func(e *scheduler.Engine, id string, now time.Time) error {
			return e.RestartTimer(id, now)
		})
	case ipc.CmdTimerReset:
		return d.mutateTimerID(rawParams, func(e *scheduler.Engine, id string, _ time.Time) error {
			return e.ResetTimer(id)
		})
	case ipc.CmdTimerDelete:
		return d.mutateTimerID(rawParams, func(e *scheduler.Engine, id string, _ time.Time) error {
			if !e.RemoveTimer(id) {
				return fmt.Errorf("%w: timer %q", scheduler.ErrNotFound, id)
			}
			return nil
		})
	case ipc.CmdTimerEdit:
		var p ipc.TimerEditParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateSchedState(func(st *model.State, e *scheduler.Engine, _ time.Time) error {
			t, ok := e.Timer(p.ID)
			if !ok {
				return fmt.Errorf("%w: timer %q", scheduler.ErrNotFound, p.ID)
			}
			if p.Label != nil {
				t.Label = *p.Label
			}
			if p.SoundID != nil {
				t.SoundID = *p.SoundID
			}
			if p.Total != nil {
				if t.State == model.StateRunning || t.State == model.StatePaused {
					return fmt.Errorf("%w: cannot change duration while timer is %s", scheduler.ErrState, t.State)
				}
				t.Total = *p.Total
				t.Remaining = *p.Total
				t.State = model.StateIdle
				t.EndAt = time.Time{}
			}
			if err := e.UpdateTimer(t); err != nil {
				return err
			}
			st.Timers = e.Timers()
			return nil
		})

	case ipc.CmdStopwatchAdd:
		var p ipc.StopwatchAddParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateState(func(st *model.State, now time.Time) error {
			sw, err := model.NewStopwatch(p.Label)
			if err != nil {
				return err
			}
			if p.StartImmediately {
				sw.State = model.StateRunning
				sw.StartedAt = now.Round(0)
			}
			return st.AddStopwatch(sw)
		})
	case ipc.CmdStopwatchStart:
		return d.mutateStopwatchID(rawParams, func(sw *model.Stopwatch, now time.Time) error {
			if sw.State == model.StateRunning {
				return fmt.Errorf("%w: stopwatch is already running", scheduler.ErrState)
			}
			sw.State = model.StateRunning
			sw.StartedAt = now.Round(0)
			return nil
		})
	case ipc.CmdStopwatchPause:
		return d.mutateStopwatchID(rawParams, func(sw *model.Stopwatch, now time.Time) error {
			if sw.State != model.StateRunning {
				return fmt.Errorf("%w: stopwatch is %s", scheduler.ErrState, sw.State)
			}
			if d := now.Sub(sw.StartedAt); d > 0 {
				sw.Accum += d
			}
			sw.StartedAt = time.Time{}
			sw.State = model.StatePaused
			return nil
		})
	case ipc.CmdStopwatchToggle:
		return d.mutateStopwatchID(rawParams, func(sw *model.Stopwatch, now time.Time) error {
			if sw.State == model.StateRunning {
				if d := now.Sub(sw.StartedAt); d > 0 {
					sw.Accum += d
				}
				sw.StartedAt = time.Time{}
				sw.State = model.StatePaused
				return nil
			}
			sw.State = model.StateRunning
			sw.StartedAt = now.Round(0)
			return nil
		})
	case ipc.CmdStopwatchLap:
		return d.mutateStopwatchID(rawParams, func(sw *model.Stopwatch, now time.Time) error {
			if sw.State == model.StateIdle {
				return fmt.Errorf("%w: stopwatch is idle", scheduler.ErrState)
			}
			if len(sw.Laps) >= model.MaxLaps {
				return fmt.Errorf("%w: stopwatch laps limit (%d) reached", model.ErrInvalid, model.MaxLaps)
			}
			elapsed := sw.Accum
			if sw.State == model.StateRunning {
				if d := now.Sub(sw.StartedAt); d > 0 {
					elapsed += d
				}
			}
			if len(sw.Laps) > 0 && elapsed < sw.Laps[len(sw.Laps)-1] {
				elapsed = sw.Laps[len(sw.Laps)-1]
			}
			sw.Laps = append(sw.Laps, elapsed)
			return nil
		})
	case ipc.CmdStopwatchReset:
		return d.mutateStopwatchID(rawParams, func(sw *model.Stopwatch, _ time.Time) error {
			sw.State = model.StateIdle
			sw.StartedAt = time.Time{}
			sw.Accum = 0
			sw.Laps = nil
			return nil
		})
	case ipc.CmdStopwatchEdit:
		var p ipc.StopwatchEditParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateState(func(st *model.State, _ time.Time) error {
			for i := range st.Stopwatches {
				if st.Stopwatches[i].ID == p.ID {
					cand := st.Stopwatches[i]
					cand.Label = p.Label
					if err := cand.Validate(); err != nil {
						return err
					}
					st.Stopwatches[i] = cand
					return nil
				}
			}
			return fmt.Errorf("%w: stopwatch %q", scheduler.ErrNotFound, p.ID)
		})
	case ipc.CmdStopwatchDelete:
		var p ipc.IDParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateState(func(st *model.State, _ time.Time) error {
			for i := range st.Stopwatches {
				if st.Stopwatches[i].ID == p.ID {
					st.Stopwatches = append(st.Stopwatches[:i], st.Stopwatches[i+1:]...)
					return nil
				}
			}
			return fmt.Errorf("%w: stopwatch %q", scheduler.ErrNotFound, p.ID)
		})

	case ipc.CmdAlarmAdd:
		var p ipc.AlarmAddParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateSchedState(func(st *model.State, e *scheduler.Engine, now time.Time) error {
			if len(st.Alarms) >= st.Settings.MaxAlarms {
				return fmt.Errorf("%w: alarm limit is %d (change in Settings)", model.ErrLimit, st.Settings.MaxAlarms)
			}
			a, err := model.NewAlarm(p.Label, p.Hour, p.Minute, p.Days)
			if err != nil {
				return err
			}
			if p.Enabled != nil {
				a.Enabled = *p.Enabled
			}
			a.SoundID = p.SoundID
			if err := e.SetAlarm(a, now); err != nil {
				return err
			}
			st.Alarms = e.Alarms()
			return nil
		})
	case ipc.CmdAlarmToggle:
		var p ipc.AlarmToggleParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateSchedState(func(st *model.State, e *scheduler.Engine, now time.Time) error {
			alarms := e.Alarms()
			for _, a := range alarms {
				if a.ID == p.ID {
					if p.Enabled != nil {
						a.Enabled = *p.Enabled
					} else {
						a.Enabled = !a.Enabled
					}
					if err := e.SetAlarm(a, now); err != nil {
						return err
					}
					st.Alarms = e.Alarms()
					return nil
				}
			}
			return fmt.Errorf("%w: alarm %q", scheduler.ErrNotFound, p.ID)
		})
	case ipc.CmdAlarmEdit:
		var p ipc.AlarmEditParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateSchedState(func(st *model.State, e *scheduler.Engine, now time.Time) error {
			alarms := e.Alarms()
			for _, a := range alarms {
				if a.ID == p.ID {
					if p.Label != nil {
						a.Label = *p.Label
					}
					if p.Hour != nil {
						a.Hour = *p.Hour
					}
					if p.Minute != nil {
						a.Minute = *p.Minute
					}
					if p.Days != nil {
						a.Days = *p.Days
					}
					if p.Enabled != nil {
						a.Enabled = *p.Enabled
					}
					if p.SoundID != nil {
						a.SoundID = *p.SoundID
					}
					if err := e.SetAlarm(a, now); err != nil {
						return err
					}
					st.Alarms = e.Alarms()
					return nil
				}
			}
			return fmt.Errorf("%w: alarm %q", scheduler.ErrNotFound, p.ID)
		})
	case ipc.CmdAlarmDelete:
		var p ipc.IDParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateSchedState(func(st *model.State, e *scheduler.Engine, _ time.Time) error {
			if !e.RemoveAlarm(p.ID) {
				return fmt.Errorf("%w: alarm %q", scheduler.ErrNotFound, p.ID)
			}
			st.Alarms = e.Alarms()
			return nil
		})

	case ipc.CmdWorldAdd:
		var p ipc.WorldAddParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateState(func(st *model.State, _ time.Time) error {
			w, err := model.NewWorldClock(p.City, p.Country, p.TZ)
			if err != nil {
				return err
			}
			return st.AddWorldClock(w)
		})
	case ipc.CmdWorldEdit:
		var p ipc.WorldEditParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateState(func(st *model.State, _ time.Time) error {
			for i := range st.World {
				if st.World[i].ID == p.ID {
					cand := st.World[i]
					if p.City != nil {
						cand.City = *p.City
					}
					if p.Country != nil {
						cand.Country = *p.Country
					}
					if p.TZ != nil {
						cand.TZ = *p.TZ
					}
					if err := cand.Validate(); err != nil {
						return err
					}
					st.World[i] = cand
					return nil
				}
			}
			return fmt.Errorf("%w: world clock %q", scheduler.ErrNotFound, p.ID)
		})
	case ipc.CmdWorldDelete:
		var p ipc.IDParams
		if err := ipc.DecodeParams(rawParams, &p); err != nil {
			return nil, err
		}
		return d.mutateState(func(st *model.State, _ time.Time) error {
			for i := range st.World {
				if st.World[i].ID == p.ID {
					st.World = append(st.World[:i], st.World[i+1:]...)
					return nil
				}
			}
			return fmt.Errorf("%w: world clock %q", scheduler.ErrNotFound, p.ID)
		})

	case ipc.CmdSettingsUpdate:
		var s model.Settings
		if err := ipc.DecodeParams(rawParams, &s); err != nil {
			return nil, err
		}
		if err := s.Validate(); err != nil {
			return nil, err
		}
		d.mu.Lock()
		prevAutostart := d.state.Settings.Autostart
		asMgr := d.autostart
		asExe := d.autostartExe
		d.mu.Unlock()
		if s.Autostart || prevAutostart != s.Autostart {
			if asMgr == nil {
				asMgr = autostart.DefaultManager()
			}
			if err := asMgr.Apply(s.Autostart, asExe); err != nil {
				return nil, err
			}
		}
		return d.mutateState(func(st *model.State, _ time.Time) error {
			st.Settings = s
			return nil
		})

	default:
		return nil, fmt.Errorf("%w: unknown command %q", model.ErrInvalid, cmd)
	}
}

func (d *Daemon) mutateTimerID(raw json.RawMessage, fn func(e *scheduler.Engine, id string, now time.Time) error) (any, error) {
	var p ipc.IDParams
	if err := ipc.DecodeParams(raw, &p); err != nil {
		return nil, err
	}
	return d.mutateSchedState(func(st *model.State, e *scheduler.Engine, now time.Time) error {
		if err := fn(e, p.ID, now); err != nil {
			return err
		}
		st.Timers = e.Timers()
		return nil
	})
}

func (d *Daemon) mutateStopwatchID(raw json.RawMessage, fn func(sw *model.Stopwatch, now time.Time) error) (any, error) {
	var p ipc.IDParams
	if err := ipc.DecodeParams(raw, &p); err != nil {
		return nil, err
	}
	return d.mutateState(func(st *model.State, now time.Time) error {
		for i := range st.Stopwatches {
			if st.Stopwatches[i].ID == p.ID {
				cand := cloneStopwatch(st.Stopwatches[i])
				if err := fn(&cand, now); err != nil {
					return err
				}
				if err := cand.Validate(); err != nil {
					return err
				}
				st.Stopwatches[i] = cand
				return nil
			}
		}
		return fmt.Errorf("%w: stopwatch %q", scheduler.ErrNotFound, p.ID)
	})
}

func (d *Daemon) mutateSchedState(fn func(st *model.State, e *scheduler.Engine, now time.Time) error) (ipc.StateSnapshot, error) {
	var (
		snap    ipc.StateSnapshot
		ms      tray.MenuState
		next    time.Time
		hasNext bool
		now     time.Time
	)

	d.mu.Lock()
	if d.stopping {
		d.mu.Unlock()
		return ipc.StateSnapshot{}, scheduler.ErrStopped
	}
	err := d.sched.Update(func(e *scheduler.Engine, tnow time.Time) error {
		now = tnow
		if err := fn(&d.state, e, tnow); err != nil {
			return err
		}
		next, hasNext = e.Next()
		return nil
	})
	if err != nil {
		d.mu.Unlock()
		return ipc.StateSnapshot{}, err
	}
	d.revision++
	d.dirty = true
	d.armPersistLocked()
	ms = d.menuStateLocked()
	snap = ipc.StateSnapshot{
		State:        cloneState(d.state),
		Revision:     d.revision,
		ServerNow:    now,
		WindowOpen:   d.windowOpen,
		SoundPlaying: ms.SoundPlaying,
		Capabilities: d.capabilitiesLocked(),
	}
	if hasNext {
		snap.NextDeadline = next
	}
	d.mu.Unlock()

	if d.trayCtrl != nil {
		d.trayCtrl.UpdateState(ms)
	}
	if d.ipcSrv != nil {
		d.ipcSrv.Broadcast(ipc.NotificationEvent{
			Kind:      ipc.EventStateChanged,
			Revision:  snap.Revision,
			Timestamp: now,
		})
	}
	return snap, nil
}

func (d *Daemon) mutateState(fn func(st *model.State, now time.Time) error) (ipc.StateSnapshot, error) {
	return d.mutateSchedState(func(st *model.State, _ *scheduler.Engine, now time.Time) error {
		return fn(st, now)
	})
}

func (d *Daemon) buildSnapshot() (ipc.StateSnapshot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	var (
		next    time.Time
		hasNext bool
		now     = d.now()
	)
	if d.sched != nil {
		_ = d.sched.Update(func(e *scheduler.Engine, tnow time.Time) error {
			now = tnow
			d.state.Timers = e.Timers()
			d.state.Alarms = e.Alarms()
			next, hasNext = e.Next()
			return nil
		})
	}
	snap := ipc.StateSnapshot{
		State:        cloneState(d.state),
		Revision:     d.revision,
		ServerNow:    now,
		WindowOpen:   d.windowOpen && !d.windowClosing && !d.stopping,
		SoundPlaying: d.player != nil && d.player.IsPlaying(),
		Capabilities: d.capabilitiesLocked(),
	}
	if hasNext {
		snap.NextDeadline = next
	}
	return snap, nil
}

func (d *Daemon) capabilitiesLocked() ipc.Capabilities {
	if d.autostart == nil {
		return ipc.Capabilities{}
	}
	c := d.autostart.Capability()
	return ipc.Capabilities{
		AutostartSupported: c.Supported,
		AutostartMethod:    c.Method,
		AutostartNote:      c.Note,
	}
}

func (d *Daemon) buildStatus() (ipc.StatusPayload, error) {
	snap, err := d.buildSnapshot()
	if err != nil {
		return ipc.StatusPayload{}, err
	}
	st := ipc.StatusPayload{
		Version:      Version(),
		PID:          os.Getpid(),
		WindowOpen:   snap.WindowOpen,
		TotalTimers:  len(snap.State.Timers),
		TotalAlarms:  len(snap.State.Alarms),
		SoundPlaying: snap.SoundPlaying,
		NextDeadline: snap.NextDeadline,
		Revision:     snap.Revision,
	}
	for _, t := range snap.State.Timers {
		switch t.State {
		case model.StateRunning:
			st.RunningTimers++
		case model.StatePaused:
			st.PausedTimers++
		case model.StateFinished:
			st.FinishedTimers++
		}
	}
	for _, a := range snap.State.Alarms {
		if a.Enabled {
			st.EnabledAlarms++
		}
	}
	for _, s := range snap.State.Stopwatches {
		if s.State == model.StateRunning {
			st.RunningStopwatches++
		}
	}
	return st, nil
}

func (d *Daemon) openGUI() error {
	for {
		d.mu.Lock()
		if d.stopping {
			d.mu.Unlock()
			return scheduler.ErrStopped
		}
		if d.windowOpen && d.guiCmd != nil && !d.windowClosing {
			rev := d.revision
			d.mu.Unlock()
			if d.ipcSrv != nil {
				d.ipcSrv.Broadcast(ipc.NotificationEvent{
					Kind:      ipc.EventWindowFocus,
					Revision:  rev,
					Timestamp: d.now(),
				})
			}
			return nil
		}
		if d.guiCmd != nil && d.windowClosing && d.guiDone != nil {
			prevDone := d.guiDone
			d.mu.Unlock()
			<-prevDone
			continue
		}
		break
	}

	exe := d.guiExe
	if exe == "" {
		var err error
		exe, err = os.Executable()
		if err != nil {
			d.mu.Unlock()
			return fmt.Errorf("locate executable: %w", err)
		}
	}
	args := d.guiArgs
	if len(args) == 0 {
		args = []string{"--gui", "--config-dir", d.configDir}
	}

	cmd := exec.Command(exe, args...)
	if len(d.guiEnv) > 0 {
		cmd.Env = append(os.Environ(), d.guiEnv...)
	}
	cmd.Stdout = d.guiStdout
	cmd.Stderr = d.guiStderr

	if err := cmd.Start(); err != nil {
		d.mu.Unlock()
		return fmt.Errorf("launch GUI process: %w", err)
	}

	done := make(chan struct{})
	d.guiCmd = cmd
	d.guiDone = done
	d.windowOpen = true
	d.windowClosing = false
	ms := d.menuStateLocked()
	d.mu.Unlock()

	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		_ = cmd.Wait()
		close(done)

		d.mu.Lock()
		if d.guiCmd == cmd {
			d.guiCmd = nil
			d.guiDone = nil
			d.windowOpen = false
			d.windowClosing = false
		}
		updated := d.menuStateLocked()
		d.mu.Unlock()

		if d.trayCtrl != nil {
			d.trayCtrl.UpdateState(updated)
		}
	}()

	if d.trayCtrl != nil {
		d.trayCtrl.UpdateState(ms)
	}
	return nil
}

func (d *Daemon) closeGUI(timeout time.Duration) {
	d.mu.Lock()
	d.windowClosing = true
	cmd := d.guiCmd
	done := d.guiDone
	rev := d.revision
	d.mu.Unlock()

	if d.ipcSrv != nil {
		d.ipcSrv.Broadcast(ipc.NotificationEvent{
			Kind:      ipc.EventWindowClose,
			Revision:  rev,
			Timestamp: d.now(),
		})
	}
	if cmd == nil || done == nil {
		return
	}

	select {
	case <-done:
		return
	case <-time.After(timeout):
	}

	if cmd.Process != nil {
		if runtime.GOOS != "windows" {
			_ = cmd.Process.Signal(os.Interrupt)
			select {
			case <-done:
				return
			case <-time.After(500 * time.Millisecond):
			}
		}
		_ = cmd.Process.Kill()
	}
	<-done
}

func (d *Daemon) startPresetTimer(idx int) {
	d.mu.Lock()
	if idx < 0 || idx >= len(d.state.Settings.Presets) {
		d.mu.Unlock()
		return
	}
	dur := d.state.Settings.Presets[idx]
	d.mu.Unlock()

	params := ipc.TimerAddParams{
		Label:            formatPresetLabel(dur),
		Total:            dur,
		StartImmediately: true,
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return
	}
	_, _ = d.Dispatch(ipc.CmdTimerAdd, raw)
}

func (d *Daemon) toggleTimersFromTray() {
	_, _ = d.mutateSchedState(func(st *model.State, e *scheduler.Engine, now time.Time) error {
		timers := e.Timers()
		anyRunning := false
		for _, t := range timers {
			if t.State == model.StateRunning {
				anyRunning = true
				break
			}
		}
		if anyRunning {
			for _, t := range timers {
				if t.State == model.StateRunning {
					_ = e.PauseTimer(t.ID, now)
				}
			}
		} else {
			for _, t := range timers {
				if t.State == model.StatePaused {
					_ = e.ResumeTimer(t.ID, now)
				}
			}
		}
		st.Timers = e.Timers()
		return nil
	})
}

func (d *Daemon) resetFinishedTimers() {
	_, _ = d.mutateSchedState(func(st *model.State, e *scheduler.Engine, _ time.Time) error {
		for _, t := range e.Timers() {
			if t.State == model.StateFinished {
				_ = e.ResetTimer(t.ID)
			}
		}
		st.Timers = e.Timers()
		return nil
	})
}

func (d *Daemon) toggleAutostartFromTray() {
	d.mu.Lock()
	s := d.state.Settings
	d.mu.Unlock()
	s.Autostart = !s.Autostart
	raw, err := json.Marshal(s)
	if err != nil {
		if d.stderr != nil {
			fmt.Fprintf(d.stderr, "%s: failed to encode autostart settings: %v\n", ExeName, err)
		}
		return
	}
	if _, err := d.Dispatch(ipc.CmdSettingsUpdate, raw); err != nil && d.stderr != nil {
		fmt.Fprintf(d.stderr, "%s: failed to toggle autostart: %v\n", ExeName, err)
	}
}

func formatPresetLabel(d time.Duration) string {
	d = d.Round(time.Second)
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh Timer", int(d/time.Hour))
	}
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm Timer", int(d/time.Minute))
	}
	return fmt.Sprintf("%s Timer", d)
}

func cloneState(st model.State) model.State {
	out := st
	out.Timers = append([]model.Timer(nil), st.Timers...)
	if st.Timers == nil {
		out.Timers = []model.Timer{}
	}
	out.Stopwatches = make([]model.Stopwatch, len(st.Stopwatches))
	for i, sw := range st.Stopwatches {
		out.Stopwatches[i] = cloneStopwatch(sw)
	}
	out.Alarms = append([]model.Alarm(nil), st.Alarms...)
	if st.Alarms == nil {
		out.Alarms = []model.Alarm{}
	}
	out.World = append([]model.WorldClock(nil), st.World...)
	if st.World == nil {
		out.World = []model.WorldClock{}
	}
	return out
}

func cloneStopwatch(sw model.Stopwatch) model.Stopwatch {
	out := sw
	if sw.Laps != nil {
		out.Laps = append([]time.Duration(nil), sw.Laps...)
	}
	return out
}
