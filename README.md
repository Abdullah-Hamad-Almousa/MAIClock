# MAIClock

MAIClock ("Model AI Clock") is a lightweight desktop clock for Linux, Windows 11 and macOS, built in Go with a pure Gio UI. Its main focus is running multiple timers with low idle RAM and CPU use.

> **Status: Phases 1–10 implemented (`app` daemon/CLI lifecycle, `model`, `storage`, `scheduler`, `notify`, `audio`, `tray`, `ipc`, `autostart`, pure-Gio window shell, Timer/Stopwatch/Alarms/World tabs, full Settings/Keyboard Shortcuts/Help/About dialogs, and Phase 10 Linux amd64 resource/wakeup/redraw verification).** Phase 11 OS packaging remains outstanding. Windows 11, macOS, `linux/arm64`, standalone non-Wayland native X11, and PulseAudio-less ALSA remain unverified at runtime.

## Layout

```text
cmd/app/            entry point (built as `maiclock`)
assets/             go:embed root: Inter Regular/Bold subsets in fonts/; tray.png + tray.ico in icons/; 3 MP3 clips in sounds/; cities.tsv in tzdata/
internal/
  app/              daemon lifecycle, command dispatch, CLI flags, single-instance forwarding, GUI spawner
  autostart/        platform login autostart (Linux XDG .desktop, Windows HKCU Run, unsupported macOS stub)
  model/            domain types, defaults, configurable limits, validation
  storage/          atomic versioned JSON persistence under os.UserConfigDir()
  scheduler/        deadline-driven engine and single-timer scheduler
  notify/           desktop notifications (beeep wrapper)
  audio/            lazy MP3 playback and idle suspend (oto/v3 + go-mp3)
  tray/             system tray icon and dynamic menu (fyne.io/systray + headless backend)
  ipc/              single-instance lock, secured local IPC server/client, wire protocol
  ui/               on-demand pure-Gio GUI shell (themes, tabs, 3-dot menu, shortcuts, dialogs, redraw cadence, IPC client)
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

### Timer, Stopwatch, Alarms & World tabs (Phases 7–8)

- **Timer (Phase 7):** Six editable quick presets (`1m`, `5m`, `10m`, `15m`, `30m`, `1h` default; inline `"Edit Presets"` supporting `45s`, `5m`, `1h30m`, `MM:SS`, `HH:MM:SS`, or whole minutes), manual `H:M:S` entry, optional label (`<= 64` runes), alert sound + preview (`CmdTestSound`), flat vector progress rings (or slim rows in `Compact` density), `Start`/`Pause`/`Resume`, `Restart`, `Reset`, inline `Edit`, and `Del`.
- **Stopwatch (Phase 8):** Multiple independent stopwatches (`MaxStopwatches=4` default) with optional label, `Start Stopwatch` / `+ Add Idle`, `Start`/`Pause`/`Resume`, `Lap` recording (split and cumulative lap table), `Reset`, inline rename (`Edit`), `Del`, and `10 Hz` redraw only while a running stopwatch is visible on the Stopwatch tab.
- **Alarms (Phase 8):** Simple alarms (`MaxAlarms=20` default) supporting `24h` (`07:30`) or `12h` (`7:30pm`) time entry, optional label, repeat weekday toggles (`Su..Sa`) and presets (`Once`, `Daily`, `Weekdays`, `Weekends`), alert sound + preview, `On`/`Off` toggle, inline `Edit`, `Del`, background DST gap/fold handling, and zero periodic UI frame wakeups.
- **World (Phase 8):** Searchable city/country/IANA time-zone clocks (`MaxWorld=8` default) backed lazily by `assets/tzdata/cities.tsv` plus direct `time/tzdata` IANA lookup, custom city/country/zone entry, accurate UTC offset formatting (including `:30` and `:45` offsets), relative day/delta indicator (`Today`, `Tomorrow`, `Yesterday`), `24h`/`12h` toggle, inline `Edit`, `Del`, and zero periodic UI frame wakeups.
- **Limits, Settings & Dialogs (Phases 8–9):**
  - Every tab enforces its configured limit with `"Limit N (change in Settings)"` and disables Add actions when full.
  - **Settings dialog (`Ctrl+,`):** Scrollable dialog covering Theme (`Midnight`, `OLED`, `Light`, `Graphite`), Accent swatches plus custom `#RRGGBB` hex input with validation, Density (`Compact` slim timer rows / `Comfortable` / `Spacious`), Text Size (`S` / `M` / `L`), Clock Format (`24-hour` / `12-hour`), Sound & Alert Volume (`0–100%` steppers, numeric input, `Mute`, and `Chime`/`Beep`/`Pulse` preview + `Stop`), all 6 Quick Presets with validation and `Defaults` reset, Item Limits (`1–100` steppers + direct numeric entry), and Login Autostart where supported.
  - **Keyboard Shortcuts, Help (`F1`), and About dialogs:** Scrollable modal views from the `⋮` menu displaying the complete keyboard shortcut table, daemon/CLI/tab usage notes, and platform limitations.

### Autostart & Unsupported Platform Features

| Feature | Linux (`amd64` / `arm64`) | Windows 11 | macOS (`darwin`) | Notes / Status |
|---|---|---|---|---|
| **Login autostart (`Settings.Autostart`)** | **Supported (tested):** writes `$XDG_CONFIG_HOME/autostart/maiclock.desktop` launching `maiclock --daemon` | **Implemented (untested at runtime):** writes `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\MAIClock` | **Unsupported:** returns `ErrUnsupported` (`autostart` toggle disabled) | Linux XDG autostart requires an XDG-compliant desktop session; macOS Login Items (`SMAppService` / `.app` bundle) are deferred to Phase 11. |
| **Pure-Gio GUI window** | Supported with CGo (`amd64` verified; `arm64` cross-built headless) | Pure Go D3D11/EGL (untested at runtime) | Requires CGo (`CGO_ENABLED=0` cross-builds use headless stub) | Short-lived child process `maiclock --gui` reclaims GPU memory on close. |
| **System tray icon** | Pure Go D-Bus SNI (`amd64` GNOME Wayland/XWayland verified) | Pure Go Win32 tray (untested at runtime) | Requires CGo (`CGO_ENABLED=0` cross-builds return `ErrTrayUnavailable`) | GNOME Shell Wayland needs an AppIndicator extension; XEmbed-only panels without D-Bus SNI are unsupported. |
| **Notifications & Audio** | Verified (`beeep` D-Bus; `oto/v3` PipeWire-PulseAudio) | Cross-compiled (untested at runtime) | Requires `.app` bundle attribution for Notification Center (untested at runtime) | Pure ALSA without PulseAudio/PipeWire on Linux is untested at runtime. |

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

**Decision:** Keep the **short-lived child GUI process (`maiclock --gui`)**. Even after `runtime.GC()` and `debug.FreeOSMemory()`, an in-process `app.Window` permanently retains ~50–83 MB PSS (~117–150 MB RSS) of Mesa/EGL/Wayland/X11 driver mappings and worker threads and grows further across reopens. Closing the child GUI process reclaims all GPU/driver allocations cleanly.

### Phase 10 resource check (memory, CPU wakeups, and redraw behavior)

Measured on the stripped release binary (`make release`: `12,751,888` bytes, `-trimpath -ldflags "-s -w"`, with daemon soft limits `debug.SetGCPercent(50)` and `debug.SetMemoryLimit(24 << 20)`) using Linux `/proc/<pid>/status` (`VmRSS`, `VmHWM`, `Threads`), `/proc/<pid>/smaps_rollup` (`Rss`, `Pss`, `Pss_Anon`, `Pss_File`, `Pss_Shmem`, `Private_Dirty`), `/proc/<pid>/smaps`, `/proc/<pid>/task/*/status` context switches, `/proc/<pid>/stat` CPU ticks, and live `app.FrameEvent` instrumentation (`MAICLOCK_BENCH_GUI=1 go test -v -count=1 -run '^(TestGUIMemoryComparison|TestDaemonWithTrayMemoryAndIdleWakeups|TestGUIRedrawBehaviorLive)$' ./internal/ui`):

- **Environment:** Linux `7.0.0-43-generic` (`x86_64`), Zorin OS 18.1 (Ubuntu 24.04 `noble`), GNOME Shell 46.0 on Wayland (`XDG_SESSION_TYPE="wayland"`, `WAYLAND_DISPLAY="wayland-0"`) and XWayland (`XDG_SESSION_TYPE="x11"`, `WAYLAND_DISPLAY=""`, `DISPLAY=":0"`), Mesa RadeonSI/EGL, PipeWire-PulseAudio.
- **Note on RSS vs PSS vs Combined totals:** `Rss` counts shared pages (such as `libc`, `libEGL`, `libX11`, and the `bin/maiclock` ELF mapping) in full for each process; `Pss` divides shared pages proportionally across processes so **Combined PSS** (`Daemon PSS + GUI Child PSS`) accurately reflects actual physical RAM while both processes run (`Daemon File PSS` halves from `~11.38 MB` to `~5.72 MB` while the child shares `bin/maiclock`).

#### Memory measurements (Linux `amd64`, Mesa RadeonSI/EGL)

| Configuration & phase | Wayland RSS / PSS / PrivDirty (MB) | XWayland RSS / PSS / PrivDirty (MB) | Notes |
|---|---:|---:|---|
| Daemon `--daemon --no-tray` BEFORE open | `16.59` / `13.96` / `9.86` (`10` threads) | `17.33` / `14.73` / `14.62` (`13` threads) | `Anon=2.59–3.34 MB`, `File=11.37–11.38 MB` |
| Daemon `--no-tray` WHILE open (#1 / #2) | `17.61–17.72` / `9.33–9.44` / `3.61–3.72` | `17.47–17.66` / `9.21–9.40` / `3.49–3.68` | `File` pages split with `--gui` child |
| GUI Child (`--no-tray`) WHILE open (#1 / #2) | `156.38` / `88.48` / `75.11` (`#1`); `154.80` / `86.88` / `73.55` (`#2`) | `152.72` / `84.29` / `70.59` (`#1`); `150.28` / `81.80` / `68.12` (`#2`) | `29–37` threads; GPU + Gio + Mesa |
| **Combined (`--no-tray`) WHILE open (#1 / #2)** | **`173.98` / `97.81` / `78.71`** (`#1`); **`172.52` / `96.33` / `77.27`** (`#2`) | **`170.19` / `93.50` / `74.08`** (`#1`); **`167.94` / `91.20` / `71.80`** (`#2`) | Daemon + GUI Child totals |
| Daemon `--no-tray` AFTER `--hide` (#1 / #2) | `17.62–17.75` / `15.00–15.12` | `17.50–17.67` / `14.90–15.07` | GUI child exited; GPU memory reclaimed |
| **Daemon WITH tray (`--daemon`) BEFORE open** | **`18.52` / `15.91` / `15.81`** (`15` threads) | **`17.88` / `15.28` / `15.18`** (`12` threads) | `Anon=3.90–4.53 MB`, `File=11.38 MB` |
| GUI Child (tray daemon) WHILE open (#1 / #2) | `152.96–155.10` / `85.04–87.26` | `153.57–164.77` / `85.18–96.35` | `28–31` threads |
| **Combined (tray daemon) WHILE open (#1 / #2)** | **`171.62` / `95.43`** (`#1`); **`174.17` / `98.07`** (`#2`) | **`172.06` / `95.41`** (`#1`); **`183.47` / `106.79`** (`#2`) | Daemon + GUI Child totals |
| **Daemon WITH tray AFTER `--hide` (#1 / #2)** | **`18.77` / `16.17`** (`#1`); **`19.12` / `16.52`** (`#2`) | **`18.52` / `15.92`** (`#1`); **`18.72` / `16.12`** (`#2`) | `Anon=4.54–5.14 MB`, `File=11.38 MB` |
| In-Process `app.Window` AFTER #2 + `FreeOSMemory` | `149.73` RSS / `82.87` PSS / `69.87` PrivDirty | `139.18` RSS / `71.69` PSS / `58.21` PrivDirty | Permanently retains Mesa/EGL allocations |

#### Idle CPU wakeups & live redraw behavior

- **Daemon idle wakeups (`TestDaemonWithTrayMemoryAndIdleWakeups`):** With the production D-Bus SNI tray enabled and window closed, over two 5-second windows (completely idle, and with an active 10-minute background timer running), both Wayland and XWayland recorded **`d_vol=0`, `d_nonvol=0`, `d_cputicks=0`** (zero thread context switches and zero CPU ticks once settled; verified also with a 10-second `strace` idle window showing `0` syscalls/sec).
- **Redraw behavior (`TestNextRedrawIntervalAndZeroIdleFrames` + `TestGUIRedrawBehaviorLive`):**
  - On **XWayland (`DISPLAY=:0`)**, live `app.Window` frames matched the design cadence: **`0` frames / 2.5s** when idle on `Timer`, **`3` frames / 3.2s (~1 Hz, `nextInterval=1s`, ~5ms/frame)** for a visible running timer, **`0` frames / 2.5s** after switching to `Alarms` with the timer still running, **`21` frames / 2.0s (~10 Hz, `nextInterval=100ms`, ~1.7–3.5ms/frame typ.)** for a visible running stopwatch, and **`0` frames / 2.5s** after switching to `World` with the stopwatch still running (`31ms` clean close).
  - On **Wayland (`wayland-0`, GNOME Shell 46)**, initial startup frames emitted `nextInterval=0s`, and when occluded/unfocused after startup Mutter withheld `wl_surface.frame` callbacks (`0` frames while occluded; clean `310ms` exit on close after adding `w.Invalidate()` + a 300ms stateless-child fallback in `signalClose` to avoid the 2.5s `SIGKILL` path when Mesa `eglSwapBuffers` blocks on an occluded Wayland surface).

#### Plan targets vs actual measurements & regression notes

| Metric | Plan target | Measured (Linux `amd64`) | Assessment / explanation |
|---|---|---|---|
| **Idle daemon memory** | `<= 15 MB` | `--no-tray`: `13.96–14.73 MB` PSS (`16.59–17.33 MB` RSS); with tray: `15.28–15.91 MB` PSS (`17.88–18.52 MB` RSS) | **Near target / slightly exceeded in RSS (and tray PSS):** Private Go + tray heap (`Pss_Anon`) is only `2.59–4.53 MB`, while `11.38 MB` comes from mapping the single portable `bin/maiclock` ELF binary (`text=12.05 MB`) plus ~`0.35 MB` PSS (~`2.4 MB` shared RSS) from CGo `DT_NEEDED` GL/EGL/X11/Wayland libs (`libGLdispatch`, `libxcb-xkb`, `libX11`, `libEGL`, `libwayland-cursor`). |
| **Window open memory** | `~40–70 MB` (mostly GPU driver) | Child: `81.80–96.35 MB` PSS (`150.28–164.77 MB` RSS); Combined: `91.20–106.79 MB` PSS (`167.94–183.47 MB` RSS) | **Exceeded on Mesa RadeonSI/EGL:** Go/Gio+Mesa/EGL/Wayland/X11 driver mappings and shader buffers on this GPU exceed `70 MB` even under PSS. |
| **Window closed** | Back to baseline | Daemon returns to `14.90–15.12 MB` PSS (`--no-tray`) / `15.92–16.52 MB` PSS (with tray) | **Met (GPU/UI reclaimed immediately):** Child exit reclaims ~80–95 MB PSS immediately; small `+0.3–1.1 MB` daemon `Anon` increase reflects normal Go heap settle under `GOGC=50` + `MemoryLimit=24 MiB` with zero goroutine leaks (`TestPhase10DaemonZeroGoroutineLeakAndDeadlineWakeup`). |
| **Idle CPU wakeups** | Wakeups only at next deadline | `0` context switches (`d_vol=0`, `d_nonvol=0`), `0` CPU ticks over 5s idle & active-timer daemon windows | **Met (verified on Linux `amd64`).** |
| **Redraw cadence** | `0` idle, `~1 Hz` visible timer, `~10 Hz` visible stopwatch | Router tests exact (`0` / `1s` / `100ms`); live XWayland `0` / `3 in 3.2s` / `21 in 2.0s` / `0` hidden | **Met on XWayland & router tests;** occluded Wayland surfaces are throttled by GNOME Mutter `wl_surface.frame`. |
| **Windows 11 / macOS / `linux/arm64` / native X11** | All supported desktop targets | **Not measured** (untested at runtime on this host) | Cannot claim target compliance on untested OS/GPU/display backends. |

## Assets

`assets.FS()` exposes `fonts/`, `icons/`, `sounds/`, and `tzdata/`:
- `fonts/`: Latin-subset **Inter Regular** (`ui-regular.ttf`, 70,696 bytes) and **Inter Bold** (`ui-bold.ttf`, 71,576 bytes), licensed under SIL OFL 1.1 and loaded lazily via `LoadShaper()` only while a GUI window is open (`text.NoSystemFonts()`).
- `icons/`: 32x32 tray icons (`tray.png` and `tray.ico`).
- `sounds/`: three synthesized 44,100 Hz mono MP3 alert clips (`chime.mp3`, `beep.mp3`, `pulse.mp3`, ~16.5 KB total), opened lazily by `internal/audio`.
- `tzdata/`: `cities.tsv` searchable city/country/IANA time-zone catalog loaded lazily by `internal/ui` (`LoadCityCatalog`), backed by Go's `time/tzdata`.
