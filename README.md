# MAIClock

MAIClock ("Model AI Clock") is a lightweight desktop clock for Linux, Windows 11 and macOS, built in Go with a pure Gio UI. Its main focus is running multiple timers with low idle RAM and CPU use.

> **Status: Phases 1–4 implemented (`app`, `model`, `storage`, `scheduler`, `notify`, `audio`, embedded alert sounds).** `cmd/app` still only parses flags and prints its version — daemon lifecycle, system tray, IPC, and GUI arrive in Phases 5–9. Nobody has measured resource use yet; the planning docs set targets, not results.

## Layout

```text
cmd/app/            entry point (built as `maiclock`)
assets/             go:embed root: 3 MP3 clips in sounds/; fonts/, icons/, tzdata/ placeholders
internal/
  app/              process entry logic, flags, version
  model/            domain types, defaults, configurable limits, validation
  storage/          atomic versioned JSON persistence under os.UserConfigDir()
  scheduler/        deadline-driven engine and single-timer scheduler
  notify/           desktop notifications (beeep wrapper)
  audio/            lazy MP3 playback and idle suspend (oto/v3 + go-mp3)
  tray/ ipc/ ui/    package stubs (Phases 5–6+)
packaging/          linux/ windows/ macos/ (placeholders)
```

The module path is `maiclock`. It is a local module path, not a repository URL. Change it if the project gets a canonical import path.

## Prerequisites

- **Go 1.27.4** (the `go` directive in `go.mod`). Only this toolchain has been tested. On the development machine, Go is at `~/sdk/go1.27.4/bin` and is not on `PATH`. Either add it to `PATH` or pass `GO=...` to make.
- **make** and a POSIX shell for the Makefile targets (optional; see the plain `go` commands below).

The scaffold uses only the Go standard library and needs **no CGo or native libraries**. That changes in later phases (see below).

## Development commands

| Command | What it does |
|---|---|
| `make check` | Runs `fmt-check`, `vet`, `test` and `build` together. Run this before committing. |
| `make fmt` / `make fmt-check` | `fmt` rewrites files with gofmt. `fmt-check` fails if any file is unformatted. |
| `make vet` / `make test` | `go vet ./...` / `go test ./...` |
| `make build` | Host debug build to `bin/maiclock` |
| `make release VERSION=x.y.z` | Stripped host build (`-trimpath -ldflags "-s -w"`) |
| `make cross` | Vets all packages and builds stripped binaries into `dist/` for linux, windows and darwin on amd64 and arm64 (`CGO_ENABLED=0`) |
| `make clean` | Removes `bin/` and `dist/` |

Example without Go on `PATH`: `make check GO=$HOME/sdk/go1.27.4/bin/go`.

Equivalent commands without make (for example on Windows):

```sh
gofmt -l .                      # must print nothing
go vet ./...
go test ./...
go build -o bin/maiclock ./cmd/app        # add .exe on Windows
go build -trimpath -ldflags "-s -w -X maiclock/internal/app.version=1.0.0" -o bin/maiclock ./cmd/app
```

For live OS integration checks (skipped or muted by default):

```sh
MAICLOCK_TEST_NOTIFY=1 go test -v -run TestDesktopNotifyIntegration ./internal/notify
MAICLOCK_TEST_AUDIO=1 go test -v -run TestOtoIntegration ./internal/audio
```

Versions are injected with `-X maiclock/internal/app.version=...`. The default is `dev`.

## Native dependencies

### Added and verified (build & Linux amd64 runtime)

All libraries added so far build with `CGO_ENABLED=0` across all six `make cross` targets (`linux`, `windows`, `darwin` on `amd64`/`arm64`). Runtime behavior is currently verified on **Linux amd64 (GNOME Shell 46.0 / PipeWire-PulseAudio)** only; Windows, macOS, `linux/arm64`, and PulseAudio-less ALSA remain unverified at runtime.

| Dependency (phase) | Verified requirements & lifecycle behavior |
|---|---|
| `github.com/gen2brain/beeep@v0.12.0` (4) | **No CGo.** **Linux/BSD:** session D-Bus (`org.freedesktop.Notifications`) with `notify-send` / `kdialog` fallback; requires a desktop notification daemon. **macOS:** `NSUserNotificationCenter` via `purego` with `osascript` fallback; unbundled runs swizzle `NSBundle.bundleIdentifier` to `com.apple.Terminal` and poll up to 2s (full Notification Center support awaits Phase 11 `.app` bundle). **Windows:** writes HKCU `AppUserModelId` registry metadata and pushes WinRT toast via COM (`go-toast`) + 100ms sleep on Win 10/11, or tray balloon requiring a valid PNG icon file on older Windows. MAIClock uses `beeep.Notify` (not `beeep.Alert`, which assumes `/dev/tty` or external players on Unix). |
| `github.com/ebitengine/oto/v3@v3.5.1` (4) | **No CGo.** **Singleton context:** `oto.NewContext` succeeds at most once per process and has no `Close` method. `internal/audio` initializes it lazily on the first audible play, calls `Suspend` after 2s idle (`Resume` on next play), and calls `Player.Reset` on stop/completion. **Linux/BSD:** pure-Go PulseAudio (`github.com/jfreymuth/pulse`), falling back to ALSA via `purego` `dlopen("libasound.so.2")` at runtime (no ALSA `-dev` headers needed). **macOS:** `AudioToolbox.framework` via `purego`. **Windows:** WASAPI via COM / WinMM (`winmm.dll`), with silent `nullContext` fallback if no output device is found. |
| `github.com/hajimehoshi/go-mp3@v0.3.4` (4) | Pure Go stream decoder. Always decodes MP3 input to 16-bit signed little-endian stereo PCM (`oto.FormatSignedInt16LE`, 2 channels) even for mono MP3 files. |
| `time/tzdata` (2) | Pure Go stdlib IANA time-zone data embedded via `internal/model`. |

### Upcoming (unverified in this project)

| Dependency (phase) | Expected requirements (unverified) |
|---|---|
| `gioui.org` (6) | **Linux:** needs CGo, plus `gcc pkg-config libwayland-dev libx11-dev libx11-xcb-dev libxkbcommon-x11-dev libgles2-mesa-dev libegl1-mesa-dev libffi-dev libxcursor-dev libvulkan-dev` (Debian/Ubuntu names, from gioui.org). **macOS:** needs CGo and the Xcode command-line tools. **Windows:** reportedly builds without CGo. Once Gio is added, Linux and macOS cross-builds from one host need a C cross-toolchain or native builders. |
| `fyne.io/systray` (5) | Linux uses the DBus StatusNotifierItem protocol and has no XEmbed fallback. GNOME needs the AppIndicator extension. Reports conflict on whether CGo is needed on each OS. Event-loop ownership with Gio on macOS is a known risk to spike early. |

### Development machine survey (2026-11-17)

- **OS:** Zorin OS 18.1 (Ubuntu 24.04 "noble" base), x86_64, GNOME on **Wayland** (XWayland `DISPLAY=:0` also present).
- **Installed:** `gcc` 13.2, `make`, `libasound2t64` (runtime), `libayatana-appindicator3-1`, `libnotify-bin`. The GNOME AppIndicator extension (`zorin-appindicator@zorinos.com`) is enabled.
- **Missing:** `pkg-config` and every Gio Linux development package listed above. Gio cannot build on this machine until these are installed, for example: `sudo apt install pkg-config libwayland-dev libx11-dev libx11-xcb-dev libxkbcommon-x11-dev libgles-dev libegl-dev libffi-dev libxcursor-dev libvulkan-dev` (on 24.04, `libgles2-mesa-dev`/`libegl1-mesa-dev` are transitional names for `libgles-dev`/`libegl-dev`).

## Assets

`assets.FS()` exposes the embedded `fonts/`, `icons/`, `sounds/` and `tzdata/` directories. `sounds/` contains three synthesized 44,100 Hz mono MP3 alert clips (`chime.mp3`, `beep.mp3`, `pulse.mp3`, ~16.5 KB total), opened and stream-decoded lazily by `internal/audio`. `fonts/`, `icons/` and `tzdata/` currently hold only `README.md` placeholders. Embedded data stays in the binary's read-only section until something reads it; `cmd/app` does not import `assets` or `internal/audio` yet.
