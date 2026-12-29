# MAIClock

[![Release](https://img.shields.io/github/v/release/Abdullah-Hamad-Almousa/MAIClock)](https://github.com/Abdullah-Hamad-Almousa/MAIClock/releases/latest)
[![Release Status](https://github.com/Abdullah-Hamad-Almousa/MAIClock/actions/workflows/release.yml/badge.svg)](https://github.com/Abdullah-Hamad-Almousa/MAIClock/actions/workflows/release.yml)
[![Downloads](https://img.shields.io/github/downloads/Abdullah-Hamad-Almousa/MAIClock/total)](https://github.com/Abdullah-Hamad-Almousa/MAIClock/releases)

MAIClock is a lightweight Go desktop time toolkit that works offline and lets you keep several timers, stopwatches, alarms, and world clocks in one window.

**Platforms** Windows, macOS, Linux, and FreeBSD.

- Run multiple countdown timers at the same time.
- Track elapsed time with a precision stopwatch that records split and cumulative laps.
- Set one-time or recurring alarms for selected days.
- View local times across multiple time zones.

[MAIClock on ModelAI](https://www.modelai.website/apps/maiclock/) · [Latest release](https://github.com/Abdullah-Hamad-Almousa/MAIClock/releases/latest)

> **Project status:** `app`, `model`, `storage`, `scheduler`, `notify`, `audio`, `tray`, `ipc`, `autostart`, pure-Gio shell + Timer/Stopwatch/Alarms/World tabs, Settings/Help/About/Shortcuts dialogs, Linux `amd64` resource measurements, and multi-platform packaging + GitHub Actions CI are implemented. Local runtime verification has been performed on **Linux `amd64`** (Wayland and XWayland with PipeWire-PulseAudio). Headless CI smoke checks cover Linux (`amd64`/`arm64`), Windows (`amd64`), macOS (`arm64`/`amd64`), and FreeBSD (`amd64`). Full GUI runtime execution on Windows 11 (`amd64`/`arm64`), macOS, FreeBSD, `linux/arm64`, `linux/riscv64`, standalone native X11, and pure ALSA without PulseAudio/PipeWire remains to be verified on interactive desktops.

## Quick Setup & Build

### Prerequisites

- **Go 1.27.4** (`go.mod` toolchain; if installed outside `PATH`, e.g. `~/sdk/go1.27.4/bin`, pass `GO=$HOME/sdk/go1.27.4/bin/go`).
- **Linux (`CGO_ENABLED=1`):** `gioui.org/app` (`v0.10.3`) requires system CGo development packages:
  - Debian / Ubuntu: `pkg-config`, `libwayland-dev`, `libx11-dev`, `libx11-xcb-dev`, `libxcb1-dev`, `libxcb-xkb-dev`, `libxkbcommon-dev`, `libxkbcommon-x11-dev`, `libxcursor-dev`, `libxfixes-dev`, `libxrender-dev`, `libegl-dev`, `libgles-dev`, `libglvnd-dev`, `libvulkan-dev`, `libffi-dev`
  - Optional packaging tools: `squashfs-tools` (AppImage), `flatpak` (Flatpak), `nfpm` (`.deb`/`.rpm`/`.pkg.tar.zst`)
- **Windows (`CGO_ENABLED=0`):** Pure-Go Win32/D3D11/EGL builds compile natively or cross-compile from Unix. Embedding `.ico`/`.manifest`/`VERSIONINFO` resources uses `go-winres` (`packaging/windows/winres.json`), and `packaging/windows/installer.nsi` builds separate `amd64` and `arm64` NSIS installers (`makensis`).
- **macOS (`CGO_ENABLED=1`):** Requires native macOS compilation with Xcode Command Line Tools (`AppKit`, `QuartzCore`, `Metal`, `Foundation`, `Cocoa` for both Gio and `fyne.io/systray`).
- **FreeBSD (`CGO_ENABLED=1`):** Install build dependencies with `pkg`:
  - Build deps: `wayland`, `libX11`, `libXcursor`, `libXfixes`, `libxkbcommon`, `libglvnd`, `mesa-libs`, `vulkan-headers`, `pkgconf` (plus `binutils` on `freebsd/arm64` for Go's `ld.bfd`; `vulkan-headers` is required by Gio unless building with `-tags novulkan`)
  - Official Go 1.27.4 tarball if `pkg` Go lags `go.mod`
  - Recommended runtime audio & notification deps: `pulseaudio` or `pipewire` (or `alsa-lib` + `alsa-plugins` for ALSA-OSS), plus `libnotify` and a running session D-Bus (`oto/v3` uses PulseAudio/PipeWire-Pulse or ALSA, not raw `/dev/dsp` OSS).

### Local Build & Test Commands

| Command | Purpose |
|---|---|
| `make check` | Runs `fmt-check`, `vet`, `test`, and debug `build` (`bin/maiclock`) |
| `make vet-all` | Cross-vets `linux`, `windows`, `darwin`, and `freebsd` with `CGO_ENABLED=0` |
| `make release VERSION=0.2.0` | Stripped native host binary (`-trimpath -ldflags "-s -w"`) -> `bin/maiclock` |
| `make release VERSION=0.2.0 COMMIT=<sha> BUILD_DATE=<rfc3339>` | Same as above with version metadata embedded for `--version` and About |
| `make package-check` | Validates `.desktop` entries, AppStream metainfo, `PKGBUILD`, and packaging shell scripts |
| `make clean` | Removes `bin/` and `dist/` |
| `./packaging/linux/install.sh` | Installs Linux binary, `.desktop` launcher, and `hicolor` icons (default `~/.local`; supports `--prefix` and `--uninstall`) |
| `./packaging/freebsd/install.sh` | POSIX `sh` installer for FreeBSD (default `/usr/local`; supports `--prefix`, `--bin`, and `--uninstall`) |
| `./packaging/freebsd/build-pkg.sh` | Builds native FreeBSD `.pkg` archive via `pkg create` |
| `.\packaging\windows\build.ps1` | Windows release build (`-H windowsgui` default, optional `-Console`, `-EmbedResources`, `-Commit`, `-BuildDate`) |
| `./packaging/macos/build-app.sh` | Builds native macOS `MAIClock.app` bundle (with `.dmg` / `.zip` and optional code-signing flags) |

### GitHub Actions CI & Package Builds

Multi-platform builds and packages are produced by GitHub Actions rather than local cross-compilation scripts:

- **`.github/workflows/ci.yml`** (runs on `push` to `master`, `pull_request`, and `workflow_dispatch`):
  - `lint-and-validate`: `gofmt`, `go mod verify`, and `make package-check`.
  - `test` matrix: native `go vet`, `go test`, and headless `--version` / `--daemon --no-tray` smoke tests on Linux (`amd64` with `-race` and `arm64`), Windows (`amd64`), macOS (`arm64` and `amd64`), and FreeBSD (`amd64` via `vmactions/freebsd-vm`).
  - `packages` (on `push` to `master` and `workflow_dispatch`): invokes `build-packages.yml` and uploads development build artifacts (`retention-days: 7`).
- **`.github/workflows/build-packages.yml`** (`workflow_call` + `workflow_dispatch`):
  - **Linux `amd64` & `arm64`** (native `CGO_ENABLED=1`): `.tar.gz`, `.deb`, `.rpm`, `.pkg.tar.zst` (pinned `nfpm`), `.AppImage` (pinned `AppImage/type2-runtime` + SHA-256), `.flatpak`.
  - **Linux `riscv64`** (`gcc-riscv64-linux-gnu` + Ubuntu Noble `riscv64` multiarch apt libs): `.tar.gz`, `.deb`, `.rpm`, `.pkg.tar.zst`, `.AppImage` (pinned `uruntime` v0.8.5 + SHA-256).
  - **Windows `amd64` & `arm64`** (`CGO_ENABLED=0`, `-H windowsgui`): `.zip` and NSIS `-setup.exe`.
  - **macOS `arm64` & `amd64`** (native `CGO_ENABLED=1`): `.dmg` and `.zip` (ad-hoc signed, with optional Developer ID hooks).
  - **FreeBSD `amd64` & `arm64`** (native `CGO_ENABLED=1` via `vmactions/freebsd-vm` + Go 1.27.4 verified via SHA-256): `.tar.gz` and native `.pkg`.
- **`.github/workflows/release.yml`** (GitHub Releases; configured by `.github/release.yml`):
  - Triggered by pushing a strict semver tag (`vX.Y.Z` or `vX.Y.Z-prerelease`, e.g. `v0.1.0` or `v0.2.0-rc.1`) or manually via `workflow_dispatch` (`tag`, `draft` default `true`, `prerelease` `auto`/`true`/`false`).
  - Calls `build-packages.yml`, verifies all downloaded assets are non-empty, generates sorted `SHA256SUMS.txt`, and creates/updates the GitHub Release with auto-generated release notes.

Distribution materials:
- **Linux:** `packaging/linux/maiclock.desktop`, `packaging/linux/maiclock.svg`, `packaging/linux/io.maiclock.app.metainfo.xml`, `packaging/linux/nfpm.yaml`, `packaging/linux/rpm/maiclock.spec`, `packaging/linux/arch/PKGBUILD`, `packaging/linux/appimage/build-appimage.sh`, `packaging/linux/flatpak/build-flatpak.sh`, `packaging/linux/flatpak/io.maiclock.app.yml`, `packaging/linux/install.sh`, `packaging/linux/README.md`
- **Windows:** `packaging/windows/maiclock.manifest`, `packaging/windows/maiclock.rc`, `packaging/windows/winres.json`, `packaging/windows/maiclock.ico`, `packaging/windows/installer.nsi`, `packaging/windows/build.ps1`, `packaging/windows/README.md`
- **macOS:** `packaging/macos/Info.plist`, `packaging/macos/maiclock.png`, `packaging/macos/build-app.sh`, `packaging/macos/README.md`
- **FreeBSD:** `packaging/freebsd/install.sh`, `packaging/freebsd/build-pkg.sh`, `packaging/freebsd/README.md`

## Usage, CLI & Architecture

Running `maiclock` with no flags starts a single-instance background daemon + system tray and opens the MAIClock window immediately (or focuses it over local IPC if already running); pass `--daemon` (used by login autostart) to start silently in the system tray. Opening the UI spawns a short-lived `maiclock --gui` child process so the OS reclaims GPU/driver memory completely when the window closes.

- **CLI flags:** `--daemon`, `--no-tray`, `--gui`, `--show`, `--hide`, `--start-timer <dur> [--label <text>]`, `--stop-sound`, `--status`, `--quit`, `--config-dir <dir>` (or `MAICLOCK_CONFIG_DIR`), `--version`.
- **Tabs & default limits (all configurable `1–100`):**
  - **Timer** (`10`): multiple concurrent countdowns, 6 editable presets (`1m, 5m, 10m, 15m, 30m, 1h`), custom `H:M:S`, per-timer sound & progress ring/slim rows.
  - **Stopwatch** (`4`): independent stopwatches with split and cumulative lap tables.
  - **Alarms** (`20`): `24h`/`12h` alarms with `Once`/`Daily`/`Weekdays`/`Weekends` or per-day repeats, sound, and DST gap/fold handling.
  - **World** (`8`): offline searchable catalog (`assets/tzdata/cities.tsv` + `time/tzdata`) loaded only while the GUI is open, showing UTC/DST offsets and day delta.
- **3-dots (`⋮`) menu:** `Settings`, `Keyboard shortcuts`, `Help`, `About`.

## Configuration & Storage

- **State & settings file:** `<os.UserConfigDir()>/maiclock/state.json` (versioned atomic JSON; refuses newer schema versions without overwriting; backs up older versions on migration; zero network calls or telemetry).
- **IPC runtime files:** Unix uses a `0600` domain socket inside a `0700` directory (falling back to `/tmp/maiclock-<uid>/`), `flock`, `daemon.json` (`0600` bearer token), and peer credentials (`SO_PEERCRED` on Linux, `LOCAL_PEERCRED` on FreeBSD and macOS). Windows uses `LockFileEx`, loopback TCP, user-SID DACL, and the bearer token.
- **Settings (`Ctrl+,` / `Cmd+,`):** Themes (`Midnight`, `OLED`, `Light`, `Graphite`), `#RRGGBB` accent (emerald `#10B981` default), density (`Compact`, `Comfortable`, `Spacious`), text size (`S`/`M`/`L`), clock format (`24h`/`12h`), alert sound preview & volume (`0–100%` + mute via lazy `oto/v3` + `go-mp3`), 6 timer presets, tab item limits (`1–100`), and login autostart.

## Keyboard Shortcuts

Single-key shortcuts are automatically paused while typing in a text field (`SetInputFocused`). On macOS, use `Cmd` in place of `Ctrl` (including `Cmd+W` to close the window).

| Shortcut | Action |
|---|---|
| `Ctrl+1` .. `Ctrl+4` | Switch tabs (`Timer`, `Stopwatch`, `Alarms`, `World`) |
| `Ctrl+N` | Add item in the active tab |
| `Space` | Start / pause selected Timer or Stopwatch, or toggle Alarm |
| `R` | Reset selected Timer or Stopwatch |
| `Del` / `Backspace` | Delete selected item |
| `L` | Record lap on selected Stopwatch |
| `Up` / `Down` | Select previous / next item |
| `Ctrl+,` | Open Settings |
| `F1` | Open Help |
| `Esc` | Dismiss menu/dialog, or close window |
| `Ctrl+Q` / `Cmd+W` | Close window (keep daemon running) |
| `Ctrl+Shift+Q` | Quit MAIClock daemon |

## Tray Availability, Notifications & Platform Matrix

| Feature | Linux (`amd64` / `arm64` / `riscv64`) | FreeBSD (`amd64` / `arm64`) | Windows 10 / 11 (`amd64` / `arm64`) | macOS (`arm64` / `amd64`) |
|---|---|---|---|---|
| **GUI Window (`gioui.org`)** | Requires `CGO_ENABLED=1` (Wayland + X11 + EGL + Vulkan). Verified on Linux `amd64` Wayland & XWayland. | Requires `CGO_ENABLED=1` (Wayland + X11 + EGL + Vulkan; `EGL_PLATFORM=x11` fallback enabled on X11). | Pure Go (`CGO_ENABLED=0` D3D11/EGL + Win32). Packaged as `.zip` and separate `amd64`/`arm64` NSIS installers. | Requires `CGO_ENABLED=1` (`AppKit`/`Metal`), built natively on macOS CI runners. |
| **System Tray (`fyne.io/systray`)** | Pure Go session D-Bus `org.kde.StatusNotifierItem` (no XEmbed fallback). GNOME Shell requires an AppIndicator extension. | Pure Go session D-Bus `org.kde.StatusNotifierItem` with D-Bus preflight guard. | Pure Go hidden Win32 window + `Shell_NotifyIconW` (`tray.ico`); left-click opens window, right-click opens menu. | Native Cocoa `NSStatusItem` (`CGO_ENABLED=1`). |
| **Notifications (`beeep` v0.12.0)** | Session D-Bus `org.freedesktop.Notifications` (fallback `notify-send`/`kdialog`) + embedded 32x32 PNG. | Session D-Bus `org.freedesktop.Notifications` (fallback `notify-send` via `libnotify`). | Silent WinRT toast via COM (`go-toast`, PowerShell fallback) writing `HKCU\Software\Classes\AppUserModelId\MAIClock`; older Windows falls back to tray balloon. | `NSUserNotificationCenter` via `purego` (`osascript` fallback), dispatched non-blocking so alert audio is never delayed. Requires `MAIClock.app` (`CFBundleIdentifier: io.maiclock.app`). |
| **Audio (`oto/v3`)** | PulseAudio / PipeWire-Pulse or ALSA. | PulseAudio / PipeWire-Pulse or `alsa-lib` + `alsa-plugins` (ALSA-OSS). No raw `/dev/dsp` backend. | WASAPI via `oto/v3`. | CoreAudio / `AudioToolbox.framework` via `purego`. |
| **Login Autostart** | Writes `$XDG_CONFIG_HOME/autostart/maiclock.desktop` (`<exe> --daemon`, honoring `$APPIMAGE`; disabled inside Flatpak). | Writes `$XDG_CONFIG_HOME/autostart/maiclock.desktop` (`<exe> --daemon`). | Writes `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\MAIClock`. | Writes `~/Library/LaunchAgents/io.maiclock.app.plist` (`RunAtLoad=true`, `KeepAlive=false`). |

All notifications are sent silently (`beeep.Notify`) so `internal/audio` (`oto/v3`) owns custom chime/beep/pulse playback and volume control.

## Resource Check Summary & Known Limitations

Measured on Linux `amd64` (kernel `7.0.0-43-generic`, Zorin OS 18.1 / Ubuntu 24.04, GNOME Shell 46.0, Mesa RadeonSI/EGL, PipeWire-PulseAudio) using stripped `bin/maiclock` (`12,751,888` bytes, `GOGC=50`, `MemoryLimit=24 MiB`):

- **Idle daemon memory:** `--no-tray` `13.96–14.73 MB` PSS (`16.59–17.33 MB` RSS); with tray `15.28–15.91 MB` PSS (`17.88–18.52 MB` RSS). `Pss_Anon` heap is `2.59–4.53 MB`; `~11.38 MB` comes from mapping the single ELF binary + shared CGo GL/EGL/X11/Wayland `.so` pages.
- **Window open / closed:** Child GUI `--gui` open uses `81.80–96.35 MB` PSS (`150.28–164.77 MB` RSS; combined `91.20–106.79 MB` PSS) — exceeding the `~40–70 MB` plan target on Mesa RadeonSI — and returns daemon memory to `14.90–16.52 MB` PSS immediately upon close (whereas an in-process window retained `71.69–94.37 MB` PSS after `GC` + `FreeOSMemory`).
- **Idle CPU & redraw cadence:** Tray daemon idle and active-timer 5-second windows both measured **`0` context switches (`d_vol=0`, `d_nonvol=0`)** and **`0` CPU ticks**. Live XWayland redraws measured `0` frames idle, `3` in `3.2s` (~1 Hz) for running timers, `21` in `2.0s` (~10 Hz) for running stopwatches, and `0` on non-visible tabs.

### Known Limitations

1. **Interactive desktop verification:** Windows 11 (`amd64`/`arm64`), macOS, FreeBSD, `linux/arm64`, `linux/riscv64`, standalone non-Wayland X11, and pure ALSA without PulseAudio/PipeWire have not yet been verified on interactive hardware desktops. Note also that `riscv64` Flatpak bundles depend on a `riscv64` Freedesktop runtime repository being configured on the target device.
2. **Wayland occlusion throttling:** GNOME Shell Mutter withholds `wl_surface.frame` callbacks when windows are occluded; `signalClose` uses `w.Invalidate()` plus a `300ms` child exit fallback so `--hide` completes cleanly instead of hitting the daemon's `SIGKILL` timeout.
3. **Windows `-H windowsgui` CLI stdio:** Building with `-H windowsgui` hides console popups for tray/autostart launches, meaning interactive console flags (`--status`, `--help`, `--version`) require stdout redirection or a console-subsystem build.
4. **macOS signing & notarization:** CI defaults to ad-hoc code signing (`codesign --sign -`). Developer ID signing and notarization require supplying `APPLE_SIGN_IDENTITY` (and `notarytool` credentials).

## License

## Website & License

Website: https://modelai.website

© Model AI. All Rights Reserved. See [LICENSE](LICENSE) for details.
