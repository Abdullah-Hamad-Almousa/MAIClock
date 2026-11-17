# MAIClock

MAIClock ("Model AI Clock") is a lightweight desktop clock for Linux, Windows 11 and macOS, built in Go with a pure Gio UI. Its main focus is running multiple timers with low idle RAM and CPU use.

> **Status: Phase 1 (scaffold) only.** The executable parses flags and prints its version. Nothing else works yet: there are no timers, scheduler, storage, tray, notifications, audio, IPC or window. Nobody has measured resource use. The planning docs set targets, not results.

## Layout

```text
cmd/app/            entry point (built as `maiclock`)
assets/             go:embed root: fonts/ icons/ sounds/ tzdata/ (placeholders)
internal/
  app/              process entry logic, flags, version (implemented)
  model/ storage/ scheduler/ notify/ audio/ tray/ ipc/ ui/   (package stubs)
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

Versions are injected with `-X maiclock/internal/app.version=...`. The default is `dev`.

## Native dependencies (for upcoming phases)

None of these libraries has been added to `go.mod` yet. The requirements below come from upstream documentation and have **not been verified in this project**. Each phase that adds a dependency must verify its requirements, update this section, and adjust `make cross` (`CROSS_CGO`).

| Dependency (phase) | Expected requirements (unverified) |
|---|---|
| `gioui.org` (6) | **Linux:** needs CGo, plus `gcc pkg-config libwayland-dev libx11-dev libx11-xcb-dev libxkbcommon-x11-dev libgles2-mesa-dev libegl1-mesa-dev libffi-dev libxcursor-dev libvulkan-dev` (Debian/Ubuntu names, from gioui.org). **macOS:** needs CGo and the Xcode command-line tools. **Windows:** reportedly builds without CGo. Once Gio is added, Linux and macOS cross-builds from one host need a C cross-toolchain or native builders. |
| `fyne.io/systray` (5) | Linux uses the DBus StatusNotifierItem protocol and has no XEmbed fallback. GNOME needs the AppIndicator extension. Reports conflict on whether CGo is needed on each OS. Event-loop ownership with Gio on macOS is a known risk to spike early. |
| `github.com/gen2brain/beeep` (4) | Linux uses DBus notifications. macOS notifications need an app bundle ID. Windows behaviour has not been checked. |
| `github.com/ebitengine/oto/v3` (4) | Upstream says it needs no CGo on desktop. Linux uses PulseAudio/PipeWire, falling back to ALSA via `libasound.so.2` loaded at runtime. macOS uses AudioToolbox. |
| `time/tzdata` (8, optional) | Pure Go. Adds about 450 KB of zone data. Decide when the World tab is built, since Windows has no system zoneinfo. |

### Development machine survey (2026-11-17)

- **OS:** Zorin OS 18.1 (Ubuntu 24.04 "noble" base), x86_64, GNOME on **Wayland** (XWayland `DISPLAY=:0` also present).
- **Installed:** `gcc` 13.2, `make`, `libasound2t64` (runtime), `libayatana-appindicator3-1`, `libnotify-bin`. The GNOME AppIndicator extension (`zorin-appindicator@zorinos.com`) is enabled.
- **Missing:** `pkg-config` and every Gio Linux development package listed above. Gio cannot build on this machine until these are installed, for example: `sudo apt install pkg-config libwayland-dev libx11-dev libx11-xcb-dev libxkbcommon-x11-dev libgles-dev libegl-dev libffi-dev libxcursor-dev libvulkan-dev` (on 24.04, `libgles2-mesa-dev`/`libegl1-mesa-dev` are transitional names for `libgles-dev`/`libegl-dev`).

## Assets

`assets.FS()` exposes the embedded `fonts/`, `icons/`, `sounds/` and `tzdata/` directories. Each one currently holds only a `README.md`, because `go:embed` rejects empty directories. Embedded data stays in the binary's read-only section until something reads it. Load assets lazily. The `assets` package is not imported by `cmd/app` yet, so nothing is linked into the binary.
