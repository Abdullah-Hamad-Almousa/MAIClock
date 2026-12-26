// Package app wires MAIClock's subsystems together and owns the process
// entry logic used by cmd/app.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"maiclock/internal/ipc"
	"maiclock/internal/model"
	"maiclock/internal/ui"
)

const (
	// Name is the user-facing application name.
	Name = "MAIClock"
	// ExeName is the executable name produced by the build commands.
	ExeName = "maiclock"
)

// Build metadata overridden at link time:
//
//	-ldflags "-X maiclock/internal/app.version=1.2.3 -X maiclock/internal/app.commit=abc1234 -X maiclock/internal/app.buildDate=2026-01-01T00:00:00Z"
var (
	version   = "0.2.0"
	commit    = ""
	buildDate = ""
)

// Version reports the build version.
func Version() string { return version }

// Commit reports the git commit injected at link time, if any.
func Commit() string { return commit }

// BuildDate reports the build timestamp injected at link time, if any.
func BuildDate() string { return buildDate }

// FullVersion returns version alone when no commit/build metadata is injected,
// and appends commit and/or build date when present.
func FullVersion() string {
	c := strings.TrimSpace(commit)
	d := strings.TrimSpace(buildDate)
	switch {
	case c != "" && d != "":
		return fmt.Sprintf("%s (%s, %s)", version, c, d)
	case c != "":
		return fmt.Sprintf("%s (%s)", version, c)
	case d != "":
		return fmt.Sprintf("%s (%s)", version, d)
	default:
		return version
	}
}

// Run parses args (excluding the program name) and returns a process exit code.
// It handles SIGINT/SIGTERM for graceful shutdown in daemon and GUI modes.
func Run(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return RunContext(ctx, args, stdout, stderr)
}

// RunContext is like Run but uses a caller-provided context for lifecycle control.
func RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if ctx == nil {
		ctx = context.Background()
	}

	fs := flag.NewFlagSet(ExeName, flag.ContinueOnError)
	fs.SetOutput(stderr)

	showVersion := fs.Bool("version", false, "print version and exit")
	configDir := fs.String("config-dir", os.Getenv("MAICLOCK_CONFIG_DIR"), "override configuration and IPC runtime directory")
	daemonMode := fs.Bool("daemon", false, "run background daemon in the tray without opening a window or forwarding to an existing instance")
	noTray := fs.Bool("no-tray", false, "run daemon without a system tray icon")
	guiMode := fs.Bool("gui", false, "run the on-demand GUI window process")
	showWin := fs.Bool("show", false, "open or focus the MAIClock window on the running daemon")
	hideWin := fs.Bool("hide", false, "close the MAIClock window while keeping the daemon running")
	quitDaemon := fs.Bool("quit", false, "gracefully stop the running MAIClock daemon")
	statusCmd := fs.Bool("status", false, "print daemon status and exit")
	stopSound := fs.Bool("stop-sound", false, "stop any currently playing alert sound")
	startTimer := fs.String("start-timer", "", "start a new countdown timer on the running daemon (e.g. 5m, 1h30m)")
	timerLabel := fs.String("label", "", "optional label when using --start-timer")

	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: %s [flags]\n\nFlags:\n", ExeName)
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "%s: unexpected argument %q\n", ExeName, fs.Arg(0))
		fs.Usage()
		return 2
	}

	if *showVersion {
		fmt.Fprintf(stdout, "%s %s\n", Name, FullVersion())
		return 0
	}

	modes := 0
	for _, set := range []bool{*daemonMode, *guiMode, *showWin, *hideWin, *quitDaemon, *statusCmd, *stopSound, *startTimer != ""} {
		if set {
			modes++
		}
	}
	if modes > 1 {
		fmt.Fprintf(stderr, "%s: --daemon, --gui, --show, --hide, --quit, --status, --stop-sound, and --start-timer are mutually exclusive\n", ExeName)
		return 2
	}

	dir := strings.TrimSpace(*configDir)
	if dir == "" {
		var err error
		dir, err = ipc.DefaultConfigDir()
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", ExeName, err)
			return 1
		}
	}

	if *guiMode {
		if err := ui.Run(ctx, ui.ClientConfig{
			ConfigDir:  dir,
			Version:    FullVersion(),
			OpenWindow: true,
		}); err != nil {
			fmt.Fprintf(stderr, "%s: gui: %v\n", ExeName, err)
			return 1
		}
		return 0
	}

	if *showWin || *hideWin || *quitDaemon || *statusCmd || *stopSound || *startTimer != "" {
		return runIPCCommand(ctx, dir, *showWin, *hideWin, *quitDaemon, *statusCmd, *stopSound, *startTimer, *timerLabel, stdout, stderr)
	}

	// Keep background daemon heap growth bounded (plan daemon rule) without
	// using forced GC cycles.
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(24 << 20)

	d := NewDaemon(newDaemonConfig(dir, *daemonMode, *noTray, stderr))
	err := d.Run(ctx)
	if err == nil {
		return 0
	}
	if !*daemonMode && errors.Is(err, ipc.ErrAlreadyRunning) {
		if ferr := forwardShow(ctx, dir); ferr != nil {
			fmt.Fprintf(stderr, "%s: already running, but failed to focus window: %v\n", ExeName, ferr)
			return 1
		}
		return 0
	}

	fmt.Fprintf(stderr, "%s: %v\n", ExeName, err)
	return 1
}

func newDaemonConfig(dir string, daemonMode, noTray bool, stderr io.Writer) DaemonConfig {
	return DaemonConfig{
		ConfigDir:   dir,
		NoTray:      noTray,
		ShowOnStart: !daemonMode,
		Stderr:      stderr,
	}
}

func runIPCCommand(
	ctx context.Context,
	dir string,
	showWin, hideWin, quitDaemon, statusCmd, stopSound bool,
	startTimer, timerLabel string,
	stdout, stderr io.Writer,
) int {
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var timerDur time.Duration
	if startTimer != "" {
		var err error
		timerDur, err = time.ParseDuration(startTimer)
		if err != nil || timerDur <= 0 || timerDur > model.MaxTimerDuration {
			fmt.Fprintf(stderr, "%s: invalid --start-timer duration %q\n", ExeName, startTimer)
			return 2
		}
	}

	client, err := ipc.Dial(dir)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", ExeName, err)
		return 1
	}

	switch {
	case showWin:
		if err := client.Call(callCtx, ipc.CmdShow, nil, nil); err != nil {
			fmt.Fprintf(stderr, "%s: show: %v\n", ExeName, err)
			return 1
		}
		return 0
	case hideWin:
		if err := client.Call(callCtx, ipc.CmdHide, nil, nil); err != nil {
			fmt.Fprintf(stderr, "%s: hide: %v\n", ExeName, err)
			return 1
		}
		return 0
	case quitDaemon:
		if err := client.Call(callCtx, ipc.CmdQuit, nil, nil); err != nil {
			fmt.Fprintf(stderr, "%s: quit: %v\n", ExeName, err)
			return 1
		}
		return 0
	case stopSound:
		if err := client.Call(callCtx, ipc.CmdStopSound, nil, nil); err != nil {
			fmt.Fprintf(stderr, "%s: stop-sound: %v\n", ExeName, err)
			return 1
		}
		return 0
	case statusCmd:
		var st ipc.StatusPayload
		if err := client.Call(callCtx, ipc.CmdStatus, nil, &st); err != nil {
			fmt.Fprintf(stderr, "%s: status: %v\n", ExeName, err)
			return 1
		}
		printStatus(stdout, st)
		return 0
	case startTimer != "":
		var snap ipc.StateSnapshot
		err = client.Call(callCtx, ipc.CmdTimerAdd, ipc.TimerAddParams{
			Label:            timerLabel,
			Total:            timerDur,
			StartImmediately: true,
		}, &snap)
		if err != nil {
			fmt.Fprintf(stderr, "%s: start-timer: %v\n", ExeName, err)
			return 1
		}
		id := ""
		if len(snap.State.Timers) > 0 {
			id = snap.State.Timers[len(snap.State.Timers)-1].ID
		}
		fmt.Fprintf(stdout, "started timer %s (%s)\n", id, timerDur)
		return 0
	default:
		return 2
	}
}

func forwardShow(ctx context.Context, dir string) error {
	deadline := time.Now().Add(2 * time.Second)
	var lastErr error
	for {
		callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		client, err := ipc.Dial(dir)
		if err == nil {
			err = client.Call(callCtx, ipc.CmdShow, nil, nil)
		}
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		if !errors.Is(err, ipc.ErrNotRunning) || time.Now().After(deadline) {
			return lastErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func printStatus(w io.Writer, st ipc.StatusPayload) {
	fmt.Fprintf(w, "%s %s (pid %d)\n", Name, st.Version, st.PID)
	fmt.Fprintf(w, "Window: %s\n", map[bool]string{true: "open", false: "closed"}[st.WindowOpen])
	fmt.Fprintf(w, "Timers: %d running, %d paused, %d finished (%d total)\n",
		st.RunningTimers, st.PausedTimers, st.FinishedTimers, st.TotalTimers)
	fmt.Fprintf(w, "Alarms: %d enabled (%d total)\n", st.EnabledAlarms, st.TotalAlarms)
	fmt.Fprintf(w, "Stopwatches: %d running\n", st.RunningStopwatches)
	fmt.Fprintf(w, "Audio playing: %v\n", st.SoundPlaying)
	if !st.NextDeadline.IsZero() {
		fmt.Fprintf(w, "Next deadline: %s\n", st.NextDeadline.Local().Format(time.RFC3339))
	}
}
