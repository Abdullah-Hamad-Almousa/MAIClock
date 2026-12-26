//go:build windows || ((linux || freebsd || darwin) && cgo && !nogioapp)

package ui

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/unit"

	"maiclock/internal/ipc"
)

const (
	defaultWindowWidth  unit.Dp = 420
	defaultWindowHeight unit.Dp = 640
	minWindowWidth      unit.Dp = 340
	minWindowHeight     unit.Dp = 480
)

func runWindowPlatform(ctx context.Context, cfg ClientConfig) error {
	return runWindowSession(ctx, cfg, true)
}

// RunInProcessWindow opens and runs a native Gio window connected to the local
// daemon without invoking app.Main() or os.Exit(). Intended for in-process
// memory comparison measurements on platforms whose window driver manages its
// own loop goroutine (Linux and Windows).
func RunInProcessWindow(ctx context.Context, cfg ClientConfig) error {
	if ctx == nil {
		ctx = context.Background()
	}
	return runWindowSession(ctx, cfg, false)
}

func runWindowSession(ctx context.Context, cfg ClientConfig, useAppMain bool) error {
	client, err := dialIPC(cfg)
	if err != nil {
		return err
	}

	evCh, closeSub, err := client.Subscribe(ctx)
	if err != nil {
		return err
	}
	subClosed := false
	cleanupSub := func() {
		if !subClosed {
			subClosed = true
			closeSub()
		}
	}

	var snap ipc.StateSnapshot
	if err := client.Call(ctx, ipc.CmdGetState, nil, &snap); err != nil {
		cleanupSub()
		return err
	}
	if !snap.WindowOpen {
		cleanupSub()
		return nil
	}

	shaper, err := LoadShaper()
	if err != nil {
		cleanupSub()
		return fmt.Errorf("load embedded UI fonts: %w", err)
	}

	if cfg.OnSnapshot != nil {
		cfg.OnSnapshot(snap)
	}
	if cfg.Ready != nil {
		close(cfg.Ready)
	}

	// On Linux and FreeBSD when Wayland is disabled/absent and X11 DISPLAY is set,
	// override inherited EGL_PLATFORM=wayland (or unset) so Mesa uses the X11
	// platform instead of dereferencing the X11 Display* pointer as a wl_display*.
	if (runtime.GOOS == "linux" || runtime.GOOS == "freebsd") && os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") != "" {
		if eglPlat := os.Getenv("EGL_PLATFORM"); eglPlat == "" || eglPlat == "wayland" {
			_ = os.Setenv("EGL_PLATFORM", "x11")
		}
	}

	runLoop := func() error {
		defer cleanupSub()

		w := new(app.Window)
		w.Option(
			app.Title("MAIClock"),
			app.Size(defaultWindowWidth, defaultWindowHeight),
			app.MinSize(minWindowWidth, minWindowHeight),
		)

		var shell *Shell
		var closeOnce sync.Once
		signalClose := func() {
			closeOnce.Do(func() {
				w.Perform(system.ActionClose)
				// On Wayland, Window.Perform(ActionClose) runs on the caller's
				// goroutine and does not write to the display wakeup pipe;
				// Invalidate guarantees wlDisplay.dispatch wakes promptly.
				w.Invalidate()
				if useAppMain {
					// On occluded Wayland surfaces, Mesa eglSwapBuffers can
					// block indefinitely waiting for a compositor frame callback
					// so DestroyEvent never arrives; exit the stateless GUI
					// child cleanly instead of forcing daemon SIGKILL.
					time.AfterFunc(300*time.Millisecond, func() {
						os.Exit(0)
					})
				}
			})
		}

		shell = NewShell(ShellConfig{
			Version:     cfg.Version,
			Shaper:      shaper,
			InitialSnap: snap,
			OnCommand: func(cmd string, params any) error {
				callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
				defer cancel()
				if cmd == ipc.CmdStopSound || cmd == ipc.CmdQuit || cmd == ipc.CmdHide || cmd == ipc.CmdShow {
					if err := client.Call(callCtx, cmd, params, nil); err != nil {
						return err
					}
					if cmd == ipc.CmdStopSound {
						cur, _ := shell.Snapshot()
						cur.SoundPlaying = false
						shell.SetSnapshot(cur)
					}
					w.Invalidate()
					return nil
				}
				var updated ipc.StateSnapshot
				if err := client.Call(callCtx, cmd, params, &updated); err != nil {
					return err
				}
				if updated.Revision > 0 {
					shell.SetSnapshot(updated)
					if cfg.OnSnapshot != nil {
						cfg.OnSnapshot(updated)
					}
				}
				w.Invalidate()
				return nil
			},
			OnCloseWindow: signalClose,
			OnQuitDaemon: func() {
				callCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_ = client.Call(callCtx, ipc.CmdQuit, nil, nil)
				cancel()
				signalClose()
			},
			OnInvalidate: w.Invalidate,
		})

		loopCtx, cancelLoop := context.WithCancel(ctx)
		defer cancelLoop()
		shell.SetContext(loopCtx)
		shell.TriggerUpdateCheck(loopCtx)

		var pendingTab atomic.Int32
		pendingTab.Store(-1)
		var tabDone chan struct{}
		if cfg.SetTabCh != nil {
			tabDone = make(chan struct{})
			go func() {
				defer close(tabDone)
				for {
					select {
					case <-loopCtx.Done():
						return
					case tab, ok := <-cfg.SetTabCh:
						if !ok {
							return
						}
						pendingTab.Store(int32(tab))
						w.Invalidate()
					}
				}
			}()
		}

		ipcDone := make(chan struct{})
		go func() {
			defer close(ipcDone)
			for {
				select {
				case <-loopCtx.Done():
					signalClose()
					return
				case ev, ok := <-evCh:
					if !ok {
						signalClose()
						return
					}
					if cfg.OnEvent != nil {
						cfg.OnEvent(ev)
					}
					switch ev.Kind {
					case ipc.EventStateChanged, ipc.EventDeadline:
						callCtx, cancel := context.WithTimeout(loopCtx, 3*time.Second)
						var updated ipc.StateSnapshot
						err := client.Call(callCtx, ipc.CmdGetState, nil, &updated)
						cancel()
						if err == nil {
							shell.SetSnapshot(updated)
							if cfg.OnSnapshot != nil {
								cfg.OnSnapshot(updated)
							}
							w.Invalidate()
						}
					case ipc.EventWindowFocus:
						if cfg.OnFocus != nil {
							cfg.OnFocus()
						}
						w.Perform(system.ActionRaise)
						w.Invalidate()
					case ipc.EventWindowClose, ipc.EventDaemonStopping:
						signalClose()
						return
					}
				}
			}
		}()

		var ops op.Ops
		var firstFrameOnce sync.Once
		for {
			switch e := w.Event().(type) {
			case app.FrameEvent:
				if raw := pendingTab.Swap(-1); raw >= 0 {
					shell.SetActiveTab(TabID(raw))
				}
				frameStart := time.Now()
				gtx := app.NewContext(&ops, e)
				shell.Layout(gtx)
				e.Frame(gtx.Ops)
				if cfg.OnFrame != nil {
					curSnap, _ := shell.Snapshot()
					cfg.OnFrame(shell.ActiveTab(), NextRedrawInterval(shell.ActiveTab(), curSnap.State), time.Since(frameStart))
				}
				if cfg.FirstFrame != nil {
					firstFrameOnce.Do(func() {
						close(cfg.FirstFrame)
					})
				}
			case app.DestroyEvent:
				cancelLoop()
				<-ipcDone
				if tabDone != nil {
					<-tabDone
				}
				return e.Err
			}
		}
	}

	if !useAppMain {
		return runLoop()
	}

	go func() {
		err := runLoop()
		if err != nil {
			fmt.Fprintf(os.Stderr, "maiclock: gui: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}()

	// app.Main blocks on the main OS thread (required on macOS Cocoa; select{} on
	// Linux/Windows) until the window goroutine calls os.Exit above.
	app.Main()
	return nil
}
