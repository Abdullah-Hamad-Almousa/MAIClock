// Package ui hosts the on-demand pure-Gio GUI process client (`maiclock --gui`).
// It must not be imported by daemon-only runtime paths so the background daemon
// stays free of Gio windowing and GPU allocations.
//
// # Main-Thread & Event-Loop Findings (gio v0.10.3 + fyne.io/systray v1.12.2)
//
//   - macOS (darwin/cgo): fyne.io/systray calls runtime.LockOSThread() in init(),
//     installs SystrayAppDelegate as [NSApp setDelegate:], and blocks in
//     [NSApp run] on the main OS thread. gioui.org/app also calls
//     runtime.LockOSThread() in init(), overwrites [NSApp setDelegate:] with
//     GioAppDelegate in gio_main(), forces NSApplicationActivationPolicyRegular
//     (permanent Dock icon), and never returns from app.Main().
//   - Linux & Windows: gioui.org/app.Main() blocks forever (`select{}`) and
//     retains windowing/GPU allocations for the process lifetime.
//     fyne.io/systray's Linux D-Bus StatusNotifierItem and Windows Win32
//     message-loop globals are also single-use per process (`quitOnce`,
//     `quitChan`).
//
// Running the daemon in the primary process and launching `maiclock --gui` as
// a short-lived child process gives Gio clean main-thread ownership when the
// window is open and guarantees the OS reclaims all GUI/GPU memory on close.
package ui

import (
	"context"
	"runtime"
	"time"

	"maiclock/internal/ipc"
)

// ClientConfig configures the on-demand GUI process client.
type ClientConfig struct {
	ConfigDir   string
	RuntimeInfo *ipc.RuntimeInfo
	Version     string
	OpenWindow  bool
	FirstFrame  chan<- struct{}
	OnSnapshot  func(ipc.StateSnapshot)
	OnEvent     func(ipc.NotificationEvent)
	OnFocus     func()
	OnFrame     func(tab TabID, nextInterval, frameDur time.Duration)
	SetTabCh    <-chan TabID
	Ready       chan<- struct{}
}

// Run pins the calling goroutine to its OS thread (matching Gio's main-thread
// requirement), connects to the running daemon over local IPC, retrieves the
// initial StateSnapshot, and either runs the native Gio window shell (when
// cfg.OpenWindow is true) or runs the headless IPC event loop.
func Run(ctx context.Context, cfg ClientConfig) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if ctx == nil {
		ctx = context.Background()
	}

	if cfg.OpenWindow {
		return runWindowPlatform(ctx, cfg)
	}
	return runHeadlessIPC(ctx, cfg)
}

func dialIPC(cfg ClientConfig) (*ipc.Client, error) {
	if cfg.RuntimeInfo != nil {
		return ipc.NewClient(*cfg.RuntimeInfo), nil
	}
	return ipc.Dial(cfg.ConfigDir)
}

func runHeadlessIPC(ctx context.Context, cfg ClientConfig) error {
	client, err := dialIPC(cfg)
	if err != nil {
		return err
	}

	// Subscribe before reading initial state so no state mutation between the
	// handshake and stream start can be missed.
	evCh, closeSub, err := client.Subscribe(ctx)
	if err != nil {
		return err
	}
	defer closeSub()

	var snap ipc.StateSnapshot
	if err := client.Call(ctx, ipc.CmdGetState, nil, &snap); err != nil {
		return err
	}
	if !snap.WindowOpen {
		return nil
	}
	if cfg.OnSnapshot != nil {
		cfg.OnSnapshot(snap)
	}
	if cfg.Ready != nil {
		close(cfg.Ready)
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-evCh:
			if !ok {
				return nil
			}
			if cfg.OnEvent != nil {
				cfg.OnEvent(ev)
			}
			switch ev.Kind {
			case ipc.EventStateChanged, ipc.EventDeadline:
				var updated ipc.StateSnapshot
				if err := client.Call(ctx, ipc.CmdGetState, nil, &updated); err == nil {
					if cfg.OnSnapshot != nil {
						cfg.OnSnapshot(updated)
					}
				}
			case ipc.EventWindowFocus:
				if cfg.OnFocus != nil {
					cfg.OnFocus()
				}
			case ipc.EventWindowClose, ipc.EventDaemonStopping:
				return nil
			}
		}
	}
}
