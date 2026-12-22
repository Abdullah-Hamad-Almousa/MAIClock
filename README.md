# MAIClock

MAIClock ("Model AI Clock") is a lightweight, offline desktop clock focused on running multiple timers with minimal idle RAM and CPU use, built in Go with a pure Gio UI (`gioui.org`).

> **Project status:** Phases 1–11 are implemented (`app`, `model`, `storage`, `scheduler`, `notify`, `audio`, `tray`, `ipc`, `autostart`, pure-Gio shell + Timer/Stopwatch/Alarms/World tabs, Settings/Help/About/Shortcuts dialogs, Phase 10 Linux `amd64` resource measurements, and multi-architecture distribution packaging). Runtime execution is currently verified **only on Linux `amd64`** (Wayland and XWayland with PipeWire-PulseAudio). Windows 11 (`amd64` and `arm64`), macOS, `linux/arm64`, `linux/riscv64`, standalone non-Wayland native X11, and pure ALSA without PulseAudio/PipeWire remain **untested at runtime**.

## Quick Setup & Build

### Prerequisites

- **Go 1.27.4** (`go.mod` toolchain; on machines where it is installed under `~/sdk/go1.27.4/bin`, pass `GO=$HOME/sdk/go1.27.4/bin/go`).
- **Linux (`CGO_ENABLED=1`):** `gioui.org/app` (`v0.10.3`) requires CGo headers (`pkg-config`, Wayland, X11, XCB, XKB, EGL, GLES/GLVND, FFI, Xcursor, Vulkan headers). If those `-dev` packages are not installed globally, `Makefile` runs `scripts/ensure-gio-sysroot.sh` automatically on Linux to unpack cached `.deb` packages into `.cache/gio-sysroot`. Cross-compiling `linux/arm64` and `linux/riscv64` GUI binaries on `x86_64` uses `scripts/ensure-linux-cross.sh` (cached Zig `cc` + Ubuntu Noble ports sysroot under `.cache/`).
- **Windows (`CGO_ENABLED=0`):** Pure-Go Win32/D3D11/EGL builds compile natively or cross-compile from Linux (`make cross` or `make versions`). Embedding `.ico`/`.manifest`/`VERSIONINFO` resources works via `go-winres` (`packaging/windows/winres.json`), `rsrc`, or MinGW `windres`, and `packaging/windows/installer.nsi` builds separate `amd64` and `arm64` NSIS installers.
- **macOS (`CGO_ENABLED=1`):** Requires native macOS compilation with Xcode Command Line Tools (`AppKit`, `QuartzCore`, `Metal`, `Foundation`, `Cocoa` for both Gio and `fyne.io/systray`). Linux `CGO_ENABLED=0` cross-builds (`dist/maiclock-darwin-*`) compile using headless UI/tray stubs only.

### Build, Install & Packaging Commands

| Command | Purpose |
|---|---|
| `make check` | Ensures Linux sysroot, runs `fmt-check`, `vet`, `test`, and debug `build` (`bin/maiclock`) |
| `make release VERSION=0.1.0` | Stripped native host binary (`-trimpath -ldflags "-s -w"`) -> `bin/maiclock` |
| `make cross` | Vets and cross-compiles stripped `CGO_ENABLED=0` binaries for 7 targets -> `dist/` |
| `make versions RELEASE_VERSION=0.1.0` | Builds Linux (`tar.gz`, `.deb`, `.rpm`, Arch `.pkg.tar.zst` + `PKGBUILD`, AppImage, Flatpak across `amd64`/`arm64`/`riscv64`), Windows (`amd64`/`arm64` `.zip` + NSIS `-setup.exe`), and `SHA256SUMS.txt` into `~/Desktop/versions` |
| `make package-check` | Validates `.desktop` entries, AppStream metainfo, `PKGBUILD`, and packaging shell scripts |
| `./packaging/linux/install.sh` | Installs Linux binary, `.desktop` launcher, and `hicolor` icons (default `~/.local`; supports `--prefix` and `--uninstall`) |
| `.\packaging\windows\build.ps1` | Windows release build (`-H windowsgui` default, optional `-Console` and `-EmbedResources`) |
| `./packaging/macos/build-app.sh` | Builds native macOS `dist/MAIClock.app` bundle with `CFBundleIdentifier` and `.icns` |

Distribution materials:
- **Linux:** `packaging/linux/maiclock.desktop`, `packaging/linux/maiclock.svg`, `packaging/linux/io.maiclock.app.metainfo.xml`, `packaging/linux/nfpm.yaml`, `packaging/linux/rpm/maiclock.spec`, `packaging/linux/arch/PKGBUILD`, `packaging/linux/appimage/build-appimage.sh`, `packaging/linux/flatpak/io.maiclock.app.yml`, `packaging/linux/install.sh`, `packaging/linux/README.md`
- **Windows:** `packaging/windows/maiclock.manifest`, `packaging/windows/maiclock.rc`, `packaging/windows/winres.json`, `packaging/windows/maiclock.ico`, `packaging/windows/installer.nsi`, `packaging/windows/build.ps1`, `packaging/windows/README.md`
- **macOS:** `packaging/macos/Info.plist`, `packaging/macos/maiclock.png`, `packaging/macos/build-app.sh`, `packaging/macos/README.md`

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
- **IPC runtime files:** Unix uses a `0600` domain socket inside a `0700` directory (falling back to `/tmp/maiclock-<uid>/`), `flock`, `daemon.json` (`0600` bearer token), and peer credentials (`SO_PEERCRED`/`LOCAL_PEERCRED`). Windows uses `LockFileEx`, loopback TCP, user-SID DACL, and the bearer token.
- **Settings (`Ctrl+,`):** Themes (`Midnight`, `OLED`, `Light`, `Graphite`), `#RRGGBB` accent (emerald `#10B981` default), density (`Compact`, `Comfortable`, `Spacious`), text size (`S`/`M`/`L`), clock format (`24h`/`12h`), alert sound preview & volume (`0–100%` + mute via lazy `oto/v3` + `go-mp3`), 6 timer presets, tab item limits (`1–100`), and login autostart where supported.

## Keyboard Shortcuts

Single-key shortcuts are automatically paused while typing in a text field (`SetInputFocused`). On macOS, use `Cmd` in place of `Ctrl`.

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
| `Ctrl+Q` | Close window (keep daemon running) |
| `Ctrl+Shift+Q` | Quit MAIClock daemon |

## Tray Availability, Notifications & Platform Matrix

| Feature | Linux (`amd64` / `arm64` / `riscv64`) | Windows 10 / 11 (`amd64` / `arm64`) | macOS (`darwin`) |
|---|---|---|---|
| **GUI Window (`gioui.org`)** | Requires `CGO_ENABLED=1` (Wayland + X11 + EGL + Vulkan). Verified on Linux `amd64` Wayland & XWayland; `arm64` and `riscv64` cross-built with `CGO_ENABLED=1` via Zig + Ubuntu Noble ports sysroot (`make versions`). | Pure Go (`CGO_ENABLED=0` D3D11/EGL + Win32). Packaged as `.zip` and separate `amd64`/`arm64` NSIS installers; untested at runtime. | Requires `CGO_ENABLED=1` (`AppKit`/`Metal`). Cross-builds (`CGO_ENABLED=0`) use headless stub; untested at runtime. |
| **System Tray (`fyne.io/systray`)** | Pure Go session D-Bus `org.kde.StatusNotifierItem` (no XEmbed fallback). GNOME Shell requires an AppIndicator extension. Verified on Linux `amd64`. | Pure Go hidden Win32 window + `Shell_NotifyIconW` (`tray.ico`); left-click opens window, right-click opens menu. Untested at runtime. | Requires `CGO_ENABLED=1` Cocoa `NSStatusItem`. `CGO_ENABLED=0` cross-builds return `ErrTrayUnavailable`. Untested at runtime. |
| **Notifications (`beeep` v0.12.0)** | Session D-Bus `org.freedesktop.Notifications` (fallback `notify-send`/`kdialog`) + embedded 32x32 PNG. Requires running desktop notification daemon. Verified on Linux `amd64`. | Silent WinRT toast via COM (`go-toast`, PowerShell fallback) writing `HKCU\Software\Classes\AppUserModelId\MAIClock`; older Windows falls back to tray balloon. Obeys Windows notification/Focus Assist settings; untested at runtime. | `NSUserNotificationCenter` via `purego` (`osascript` fallback). **Outside `.app` bundles**, `beeep` swizzles `NSBundle.bundleIdentifier` to `com.apple.Terminal`; **`MAIClock.app` with `CFBundleIdentifier` (`io.maiclock.app`) is required** for native MAIClock Notification Center attribution. Untested at runtime. |
| **Login Autostart** | Supported (tested): writes `$XDG_CONFIG_HOME/autostart/maiclock.desktop` (`<exe> --daemon`, honoring `$APPIMAGE` when bundled; disabled inside Flatpak). | Implemented (untested): writes `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\MAIClock`. | Unsupported: returns `ErrUnsupported` (`autostart` switch disabled). |

All notifications are sent silently (`beeep.Notify`) so `internal/audio` (`oto/v3`) owns custom chime/beep/pulse playback and volume control.

## Resource Check Summary & Known Limitations

Measured on Linux `amd64` (kernel `7.0.0-43-generic`, Zorin OS 18.1 / Ubuntu 24.04, GNOME Shell 46.0, Mesa RadeonSI/EGL, PipeWire-PulseAudio) using stripped `bin/maiclock` (`12,751,888` bytes, `GOGC=50`, `MemoryLimit=24 MiB`):

- **Idle daemon memory:** `--no-tray` `13.96–14.73 MB` PSS (`16.59–17.33 MB` RSS); with tray `15.28–15.91 MB` PSS (`17.88–18.52 MB` RSS). `Pss_Anon` heap is `2.59–4.53 MB`; `~11.38 MB` comes from mapping the single ELF binary + shared CGo GL/EGL/X11/Wayland `.so` pages.
- **Window open / closed:** Child GUI `--gui` open uses `81.80–96.35 MB` PSS (`150.28–164.77 MB` RSS; combined `91.20–106.79 MB` PSS) — exceeding the `~40–70 MB` plan target on Mesa RadeonSI — and returns daemon memory to `14.90–16.52 MB` PSS immediately upon close (whereas an in-process window retained `71.69–94.37 MB` PSS after `GC` + `FreeOSMemory`).
- **Idle CPU & redraw cadence:** Tray daemon idle and active-timer 5-second windows both measured **`0` context switches (`d_vol=0`, `d_nonvol=0`)** and **`0` CPU ticks**. Live XWayland redraws measured `0` frames idle, `3` in `3.2s` (~1 Hz) for running timers, `21` in `2.0s` (~10 Hz) for running stopwatches, and `0` on non-visible tabs.

### Known Limitations

1. **Untested runtime targets:** Windows 11 (`amd64` and `arm64`), macOS, `linux/arm64`, `linux/riscv64`, standalone non-Wayland X11, and pure ALSA without PulseAudio/PipeWire have not been executed on live hardware. Note also that `riscv64` Flatpak bundles depend on a `riscv64` Freedesktop runtime repository being configured on the target device.
2. **Wayland occlusion throttling:** GNOME Shell Mutter withholds `wl_surface.frame` callbacks when windows are occluded; `signalClose` uses `w.Invalidate()` plus a `300ms` child exit fallback so `--hide` completes cleanly instead of hitting the daemon's `SIGKILL` timeout.
3. **Windows `-H windowsgui` CLI stdio:** Building with `-H windowsgui` hides console popups for tray/autostart launches, meaning interactive console flags (`--status`, `--help`, `--version`) require stdout redirection or a console-subsystem build.
4. **macOS `CGO_ENABLED=0` & Login Items:** Cross-compiled `darwin` binaries do not include Cocoa GUI/tray support, and macOS Login Items (`Settings.Autostart`) and code signing/notarization are not yet implemented.

## License

Copyright (c) 2026 Abdullah Hamad Almousa. All Rights Reserved. See [LICENSE](LICENSE) for details.
