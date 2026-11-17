# MAIClock

MAIClock ("Model AI Clock") is a lightweight desktop clock for Linux, Windows 11 and macOS, built in Go with a pure Gio UI. Its main focus is running multiple timers with low idle RAM and CPU use.

> **Status: Phases 1–7 implemented (`app` daemon/CLI lifecycle, `model`, `storage`, `scheduler`, `notify`, `audio`, `tray`, `ipc`, and `ui` pure-Gio window shell, themes, tabs, 3-dot menu, shortcuts, embedded UI fonts, Linux GUI memory comparison, and end-to-end Timer tab with 6 editable quick presets, manual `H:M:S` entry, labels, sound selection, progress rings, per-timer controls, and background alerts).** Stopwatch/Alarms/World creation & edit forms arrive in Phase 8, full Settings/Help/About/Shortcuts dialogs in Phase 9, final resource gating in Phase 10, and OS packaging in Phase 11. Windows 11, macOS, `linux/arm64`, and non-Wayland native X11 remain unverified at runtime.

## Layout

```text
cmd/app/            entry point (built as `maiclock`)
assets/             go:embed root: Inter Regular/Bold subsets in fonts/; tray.png + tray.ico in icons/; 3 MP3 clips in sounds/; tzdata/ placeholder
internal/
  app/              daemon lifecycle, command dispatch, CLI flags, single-instance forwarding, GUI spawner
  model/            domain types, defaults, configurable limits, validation
  storage/          atomic versioned JSON persistence under os.UserConfigDir()
  scheduler/        deadline-driven engine and single-timer scheduler
  notify/           desktop notifications (beeep wrapper)
  audio/            lazy MP3 playback and idle suspend (oto/v3 + go-mp3)
  tray/             system tray icon and dynamic menu (fyne.io/systray + headless backend)
  ipc/              single-instance lock, secured local IPC server/client, wire protocol
  ui/               on-demand pure-Gio GUI shell (themes, tabs, 3-dot menu, shortcuts, redraw cadence, IPC client)
scripts/            ensure-gio-sysroot.sh (workspace-local Linux CGo sysroot helper)
packaging/          linux/ windows/ macos/ (placeholders)
```

The module path is `maiclock`. It is a local module path, not a repository URL. Change it if the project gets a canonical import path.

## Prerequisites

- **Go 1.27.4** (the `go` directive in `go.mod`). Only this toolchain has been tested. On the development machine, Go is at `~/sdk/go1.27.4/bin` and is not on `PATH`. Either add it to `PATH` or pass `GO=...` to make.
- **make** and a POSIX shell for the Makefile targets (optional; see the plain `go` commands below).
- **Linux Gio build headers (`CGO_ENABLED=1`):** `gioui.org/app` requires Wayland, X11, XKB, EGL, and Vulkan headers plus `pkg-config`. On Linux systems with global `-dev` packages installed (`pkg-config libwayland-dev libx11-dev libx11-xcb-dev libxkbcommon-x11-dev libgles-dev libegl-dev libffi-dev libxcursor-dev libvulkan-dev`), host builds work directly. On this development machine where those `-dev` packages are not installed globally, `Makefile` automatically runs [scripts/ensure-gio-sysroot.sh](file:///home/mysticbyte/Desktop/IDE/AGY/TimerGo/scripts/ensure-gio-sysroot.sh) to unpack the cached `.deb` archives from `/var/cache/apt/archives/` into `.cache/gio-sysroot` and puts `.cache/gio-sysroot/bin/pkg-config` on `PATH`.
- **Cross-builds (`make cross`):** build all 6 targets (`linux`/`windows`/`darwin` on `amd64`/`arm64`) with `CGO_ENABLED=0` (`internal/ui/window_nocgo.go` and `internal/tray/backend_nocgo_darwin.go` provide headless stubs where native Gio/tray require CGo; native Linux and macOS GUI/tray releases must be compiled with `CGO_ENABLED=1`).

## CLI and daemon lifecycle

- Running `maiclock` with no flags acquires the exclusive lock in the config directory (`os.UserConfigDir()/maiclock` or `--config-dir` / `MAICLOCK_CONFIG_DIR`) and runs the background daemon + system tray. If another instance is already running, it forwards `--show` over local IPC and exits `0`.
- `--daemon`: run the background daemon without forwarding to an existing instance.
- `--no-tray`: run the daemon with an in-memory headless tray backend (no OS tray icon).
- `--gui`: run the short-lived pure-Gio GUI client process (spawned on demand by the daemon).
- `--show` / `--hide`: open/focus or close the on-demand GUI child process while keeping the daemon running.
- `--start-timer <duration> [--label <text>]`: create and start a timer on the running daemon (e.g. `5m`, `1h30m`).
- `--stop-sound`: stop any active alert sound playback.
- `--status`: query and print daemon status over IPC.
- `--quit`: gracefully close any open GUI process, flush state to disk, and stop the daemon.
- `--version`: print version and exit.

### Pure-Gio window shell, themes, menu & keyboard shortcuts (Phase 6)

- **Window & themes:** Opens on demand (`420x640` dp default, `340x480` dp minimum) using pure Gio vector rendering (`clip.UniformRRect`, `clip.Stroke`, `clip.Path`, `clip.Ellipse`) with no bitmaps, shadows, blur, or gradients. Supports 4 themes (`Midnight` `#0F1218` bg / `#171C26` cards default, `OLED`, `Light`, `Graphite`), configurable `#RRGGBB` accent (`#10B981` emerald default), 3 densities (`Compact`, `Comfortable`, `Spacious`), and 3 text scales (`S`, `M`, `L` across 5 fixed font sizes).
- **Tabs & limits:** Bottom tab bar switches between `Timer`, `Stopwatch`, `Alarms`, and `World`, enforcing configured item limits and showing `"Limit N (change in Settings)"` with Add disabled when full.
- **3-dots (`⋮`) menu:** Opens `Settings`, `Keyboard shortcuts`, `Help`, and `About` overlays.
- **Shortcuts:** `Ctrl+1..4` tabs (plus `Cmd+1..4` on macOS), `Ctrl+N` add, `Space` start/pause/toggle, `R` reset, `Del`/`Backspace` delete, `L` lap stopwatch, `Up`/`Down` select item, `Ctrl+,` Settings, `F1` Help, `Esc` dismiss menu/overlay or close window, `Ctrl+Q` close window, `Ctrl+Shift+Q` quit daemon. Single-key shortcuts are suppressed when `SetInputFocused(true)` is active.
- **Event-driven redraw cadence:** Schedules `1s` (`1 Hz`) invalidations only while a running timer is visible on `Timer`, `100ms` (`10 Hz`) only while a running stopwatch is visible on `Stopwatch`, and `0` periodic redraws otherwise (`Alarms`, `World`, or idle items schedule zero wakeups).

### Timer tab end-to-end (Phase 7)

- **Six editable quick presets:** Displays the 6 configurable presets (`1m`, `5m`, `10m`, `15m`, `30m`, `1h` by default) to start timers immediately with optional label and selected sound (`Chime`, `Beep`, `Pulse`, `Silent`), plus inline `"Edit Presets"` mode supporting `45s`, `5m`, `1h30m`, `MM:SS`, `HH:MM:SS`, or whole minutes, validation feedback, and one-click reset to defaults (persisted via `CmdSettingsUpdate` to both JSON state and the tray menu).
- **Manual `H:M:S` entry & multiple concurrent timers:** Validates `Hours`/`Minutes`/`Seconds`, optional label (`<= 64` runes), alert sound + preview (`CmdTestSound`), and `MaxTimers` limit (`Limit N (change in Settings)`). Each timer card renders remaining countdown (`1 Hz`), flat vector progress ring (or slim row in `Compact` density), `Start`/`Pause`/`Resume`, `Restart` (`CmdTimerRestart`), `Reset`, inline `Edit` (label, sound, and duration when idle/finished), and `Del`. Finished timers fire native notifications and alert audio in the daemon even when the GUI window is closed, and recover cleanly across daemon restarts.

### Local IPC security

- **Unix (Linux/macOS):** Uses a Unix domain socket (`0600`) inside a `0700` user-owned directory (falling back to `/tmp/maiclock-<uid>/ipc-<hash>.sock` when the config path exceeds `sun_path` limits), `flock` locking, a `0600` runtime metadata file (`daemon.json`) holding a 256-bit per-session bearer token, and kernel peer-credential verification (`SO_PEERCRED` on Linux, `LOCAL_PEERCRED` on macOS).
- **Windows:** Uses `LockFileEx` locking, loopback TCP (`127.0.0.1:0`), a protected user-SID-only DACL on the config directory and `daemon.json`, and the 256-bit per-session bearer token.

## Development commands

| Command | What it does |
|---|---|
| `make check` | Ensures Linux Gio sysroot, then runs `fmt-check`, `vet`, `test`, and `build` |
| `make fmt` / `make fmt-check` | `fmt` rewrites files with gofmt. `fmt-check` fails if any file is unformatted |
| `make vet` / `make test` | `go vet ./...` / `go test ./...` |
| `make build` | Host debug build to `bin/maiclock` |
| `make release VERSION=x.y.z` | Stripped host build (`-trimpath -ldflags "-s -w"`) |
| `make cross` | Vets all packages and builds stripped binaries into `dist/` for linux, windows and darwin on amd64 and arm64 (`CGO_ENABLED=0`) |
| `make clean` | Removes `bin/` and `dist/` |

Example without Go on `PATH`: `make check GO=$HOME/sdk/go1.27.4/bin/go`.

For live OS integration checks (skipped or muted by default):

```sh
MAICLOCK_TEST_NOTIFY=1 go test -v -run TestDesktopNotifyIntegration ./internal/notify
MAICLOCK_TEST_AUDIO=1 go test -v -run TestOtoIntegration ./internal/audio
MAICLOCK_TEST_TRAY=1 go test -v -run TestSystrayIntegration ./internal/tray
MAICLOCK_BENCH_GUI=1 go test -v -run TestGUIMemoryComparison ./internal/ui
```

## Native dependencies & platform findings

### Added and verified (build & Linux amd64 runtime)

Runtime behavior is currently verified on **Linux amd64 (Zorin OS 18.1 / Ubuntu 24.04 noble, GNOME Shell 46.0 on Wayland `wayland-0` and XWayland `DISPLAY=:0`, PipeWire-PulseAudio)** only. Windows 11, macOS, `linux/arm64`, standalone non-Wayland X11, and PulseAudio-less ALSA remain unverified at runtime.

| Dependency (phase) | Verified requirements & lifecycle behavior |
|---|---|
| `gioui.org@v0.10.3` (6) | **Linux:** requires CGo (`wayland-client`, `wayland-cursor`, `wayland-egl`, `egl`, `xkbcommon`, `xkbcommon-x11`, `x11`, `x11-xcb`, `xcursor`, `xfixes`, Vulkan headers). `window_gio.go` sets `EGL_PLATFORM=x11` when falling back to X11 (`WAYLAND_DISPLAY=""`, `DISPLAY` set) so inherited `EGL_PLATFORM=wayland` does not cause Mesa `eglInitialize` to dereference an X11 `Display*` as a `wl_display*`. Note `gioui.org/app` calls `runtime.LockOSThread()` on macOS and `app.Main()` blocks indefinitely (`select {}` / `[NSApp run]`). **macOS:** requires CGo (`AppKit`, `QuartzCore`, `Metal`, `Foundation`). **Windows:** pure Go (D3D11/EGL). |
| `fyne.io/systray@v1.12.2` (5) | **Single-use global state per process (`quitOnce`, `quitChan`), `runtime.LockOSThread()` in `init()`.** **Linux/BSD:** pure Go (`CGO_ENABLED=0`), exports `org.kde.StatusNotifierItem` and `com.canonical.dbusmenu` on session D-Bus (no XEmbed fallback). `internal/tray` preflights session D-Bus connectivity. `SetOnTapped` is left unset on Linux so `ItemIsMenu` stays `true`. **Windows:** `CGO_ENABLED=0`, hidden Win32 window + `Shell_NotifyIconW`. **macOS:** requires CGo (`-framework Cocoa`). |
| `github.com/gen2brain/beeep@v0.12.0` (4) | **No CGo.** **Linux/BSD:** session D-Bus (`org.freedesktop.Notifications`) with `notify-send` / `kdialog` fallback. **macOS:** `NSUserNotificationCenter` via `purego` / `osascript`. **Windows:** WinRT toast (`go-toast`) / tray balloon. |
| `github.com/ebitengine/oto/v3@v3.5.1` (4) | **No CGo.** **Singleton context** opened lazily on first audible alert and suspended after 2s idle. **Linux:** PulseAudio fallback to runtime `dlopen("libasound.so.2")`. |
| `github.com/hajimehoshi/go-mp3@v0.3.4` (4) | Pure Go MP3 stream decoder outputting 16-bit signed LE stereo PCM. |
| `time/tzdata` (2) | Pure Go stdlib IANA time-zone data embedded via `internal/model`. |

### Main-thread & event-loop findings (Gio + systray)

- On macOS (`os_macos.go` / `os_macos.m`), `gioui.org/app.Main()` overwrites `[NSApp setDelegate:]` with `GioAppDelegate` (clobbering `fyne.io/systray`'s `SystrayAppDelegate`), sets `NSApplicationActivationPolicyRegular` (forcing a persistent Dock icon and menu bar), and runs `[NSApp run]` indefinitely.
- On Linux and Windows, `gioui.org/app.Main()` blocks in `select {}` while GPU/windowing allocations remain in-process, and `fyne.io/systray` uses single-use globals (`quitOnce`, `quitChan`).
- Running the daemon in the primary process and launching `maiclock --gui` as a short-lived child process solves the event-loop conflict across platforms and allows the OS to reclaim all GPU/window memory immediately on close.

### Phase 6 GUI memory comparison (Linux `amd64`, Mesa RadeonSI/EGL)

Measured via `MAICLOCK_BENCH_GUI=1 go test -v -count=1 -run TestGUIMemoryComparison ./internal/ui` reading Linux `/proc/<pid>/status` (`VmRSS`, `VmHWM`, `Threads`) and `/proc/<pid>/smaps_rollup` (`Rss`, `Pss`, `Private_Dirty`) across two sequential open/close cycles with rendered frames on the live compositor.

#### Wayland (`XDG_SESSION_TYPE=wayland`, `WAYLAND_DISPLAY=wayland-0`)

| Approach & phase | RSS (MB) | PSS (MB) | PrivDirty (MB) | Threads | Notes |
|---|---:|---:|---:|---:|---|
| Child-GUI: Daemon before open | 16.38 | 13.83 | 13.70 | 9 | `--daemon --no-tray` stripped binary |
| Child-GUI #1: GUI child while open | 143.71 | 91.80 | 61.94 | 29 | Daemon RSS 16.70 / PSS 8.39 MB |
| Child-GUI #1: Daemon after `--hide` | 16.73 | 14.19 | 14.05 | 10 | Child exited; back to baseline |
| Child-GUI #2: GUI child while open | 144.71 | 92.87 | 63.00 | 28 | Daemon RSS 16.92 / PSS 8.62 MB |
| Child-GUI #2: Daemon after `--hide` | 16.94 | 14.39 | 14.26 | 10 | +0.56 MB RSS / +0.56 MB PSS vs before open |
| In-Process: Before open | 14.18 | 6.75 | 1.82 | 6 | Test helper + IPC server baseline |
| In-Process #1: While open | 135.58 | 84.58 | 55.58 | 21 | Single process holding `app.Window` |
| In-Process #1: After close (natural) | 123.21 | 72.39 | 43.58 | 11 | `DestroyEvent` completed |
| In-Process #1: After `GC` + `FreeOSMemory` | 118.85 | 68.03 | 39.22 | 11 | +104.67 MB RSS / +61.28 MB PSS retained |
| In-Process #2: While open | 163.13 | 112.06 | 83.05 | 30 | Reopen in same process |
| In-Process #2: After `GC` + `FreeOSMemory` | 145.18 | 94.37 | 65.55 | 14 | Retained footprint grew by +26.34 MB PSS |

#### X11 / XWayland (`XDG_SESSION_TYPE=x11`, `WAYLAND_DISPLAY=""`, `DISPLAY=":0"`)

| Approach & phase | RSS (MB) | PSS (MB) | PrivDirty (MB) | Threads | Notes |
|---|---:|---:|---:|---:|---|
| Child-GUI: Daemon before open | 16.69 | 14.12 | 13.99 | 9 | `--daemon --no-tray` stripped binary |
| Child-GUI #1: GUI child while open | 144.25 | 92.19 | 61.86 | 28 | Daemon RSS 16.94 / PSS 8.61 MB |
| Child-GUI #1: Daemon after `--hide` | 17.03 | 14.47 | 14.34 | 10 | Child exited; back to baseline |
| Child-GUI #2: GUI child while open | 144.78 | 92.68 | 62.33 | 28 | Daemon RSS 17.12 / PSS 8.80 MB |
| Child-GUI #2: Daemon after `--hide` | 17.13 | 14.57 | 14.44 | 10 | +0.44 MB RSS / +0.45 MB PSS vs before open |
| In-Process: Before open | 14.18 | 6.76 | 1.82 | 6 | Test helper + IPC server baseline |
| In-Process #1: While open | 138.87 | 87.61 | 58.11 | 27 | Single process holding `app.Window` |
| In-Process #1: After close (natural) | 119.10 | 68.04 | 38.72 | 11 | `DestroyEvent` completed |
| In-Process #1: After `GC` + `FreeOSMemory` | 116.80 | 65.74 | 36.42 | 12 | +102.62 MB RSS / +58.98 MB PSS retained |
| In-Process #2: While open | 157.55 | 106.17 | 76.66 | 25 | Reopen in same process |
| In-Process #2: After `GC` + `FreeOSMemory` | 132.45 | 81.39 | 52.07 | 13 | Retained footprint grew by +15.65 MB PSS |

**Decision:** Keep the **short-lived child GUI process (`maiclock --gui`)**. Even after `runtime.GC()` and `debug.FreeOSMemory()`, an in-process `app.Window` permanently retains ~66–94 MB PSS (~117–145 MB RSS) of Mesa/EGL/Wayland/X11 driver mappings and worker threads and grows further across reopens. Note also that while open, Gio + Mesa drivers on this GPU consume ~92–93 MB PSS (~144–145 MB RSS, or up to ~199 MB RSS on initial shader compilation in earlier runs), exceeding the planning doc's ~40–70 MB open-window target, while closing the GUI child immediately restores the daemon to ~14.2–14.6 MB PSS (~16.7–17.1 MB RSS).

## Assets

`assets.FS()` exposes `fonts/`, `icons/`, `sounds/`, and `tzdata/`:
- `fonts/`: Latin-subset **Inter Regular** (`ui-regular.ttf`, 70,696 bytes) and **Inter Bold** (`ui-bold.ttf`, 71,576 bytes), licensed under SIL OFL 1.1 and loaded lazily via `LoadShaper()` only while a GUI window is open (`text.NoSystemFonts()`).
- `icons/`: 32x32 tray icons (`tray.png` and `tray.ico`).
- `sounds/`: three synthesized 44,100 Hz mono MP3 alert clips (`chime.mp3`, `beep.mp3`, `pulse.mp3`, ~16.5 KB total), opened lazily by `internal/audio`.
- `tzdata/`: placeholder README until Phase 8 searchable city data.
