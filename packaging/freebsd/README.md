# Packaging: FreeBSD

Distribution scripts and notes for FreeBSD (**`freebsd/amd64`** and **`freebsd/arm64`**):

- `install.sh` — POSIX `#!/bin/sh` installer and `--uninstall` helper (default prefix `/usr/local`; never `/usr`). Works both inside the repository and from an extracted release `.tar.gz`.
- `build-pkg.sh` — POSIX `#!/bin/sh` packager creating a native FreeBSD `.pkg` via `pkg create` and/or a release `.tar.gz` matching `install.sh`.

## Build prerequisites (`CGO_ENABLED=1`)

`gioui.org/app` (`v0.10.3`) requires **CGo** plus X11, Wayland, EGL, xkbcommon, and Vulkan headers on FreeBSD:

```sh
sudo pkg install -y \
  go \
  wayland \
  libX11 \
  libXcursor \
  libXfixes \
  libxkbcommon \
  libglvnd \
  mesa-libs \
  vulkan-headers \
  pkgconf \
  gmake
```

> **Note on `vulkan-headers`:** Gio requires `vulkan-headers` at compile time unless you build with `-tags novulkan`.
>
> **Note on `freebsd/arm64`:** Go's external linker on `freebsd/arm64` requires GNU `ld.bfd` (issue #35197). Install `binutils` (`sudo pkg install -y binutils`) in addition to the packages above.
>
> **Note on `go` version:** `go.mod` pins Go `1.27.4`. If FreeBSD `pkg`'s `go` package is older, install the official tarball (`go1.27.4.freebsd-amd64.tar.gz` or `go1.27.4.freebsd-arm64.tar.gz`) and prepend it to `PATH`.

## Building from source (`gmake` vs `go build`)

Stock FreeBSD `make` is BSD make, not GNU make. Use `gmake` for the repository `Makefile`, or invoke `go build` directly:

```sh
# With GNU make
gmake release

# Or directly with go
CGO_ENABLED=1 go build -trimpath -ldflags "-s -w -X maiclock/internal/app.version=0.2.0" -o bin/maiclock ./cmd/app
```

## Installing with `install.sh`

From the repository:

```sh
sudo ./packaging/freebsd/install.sh --bin bin/maiclock
# Custom prefix (e.g. user-local):
./packaging/freebsd/install.sh --bin bin/maiclock --prefix "$HOME/.local"
# Uninstall:
sudo ./packaging/freebsd/install.sh --uninstall
```

From an extracted release tarball (`maiclock-<ver>-freebsd-<arch>.tar.gz`, which places `maiclock`, `install.sh`, `maiclock.desktop`, `maiclock.svg`, `maiclock-32.png`, `maiclock-512.png`, `io.maiclock.app.metainfo.xml`, and `LICENSE` together):

```sh
tar -xzf maiclock-0.2.0-freebsd-amd64.tar.gz
cd maiclock-0.2.0-freebsd-amd64
sudo ./install.sh
```

## Building a native `.pkg` (and `.tar.gz`)

```sh
./packaging/freebsd/build-pkg.sh \
  --version 0.2.0 \
  --bin bin/maiclock \
  --arch amd64 \
  --out dist \
  --tarball
```

Flags:

| Flag | Description |
|---|---|
| `--version VER` | Package version (leading `v` stripped; `-` converted to `.` for FreeBSD `pkg` manifest). |
| `--bin PATH` | Path to compiled FreeBSD `maiclock` binary (required). |
| `--out DIR` | Output directory (default: `dist/`). |
| `--abi ABI` | Override FreeBSD ABI (defaults to `pkg config abi`). |
| `--arch ARCH` | Target architecture label (`amd64` or `arm64`). |
| `--tarball` | Also emit `maiclock-<version>-freebsd-<arch>.tar.gz`. |
| `--tarball-only` | Emit only the `.tar.gz` without calling `pkg create`. |

## Runtime dependencies & desktop notes

- **Required (declared in `+MANIFEST`):** `libX11`, `libXcursor`, `libXfixes`, `libxkbcommon`, `wayland`, `libglvnd`, `mesa-libs`.
- **Audio alerts (`oto/v3`):** `oto/v3` has no native `/dev/dsp` OSS backend; it tries PulseAudio/PipeWire-Pulse first and then `libasound.so.2`. Install `pulseaudio` or `pipewire` (or `alsa-lib` + `alsa-plugins` for ALSA-OSS).
- **System tray (`fyne.io/systray`):** Uses session D-Bus `org.kde.StatusNotifierItem` (`DBUS_SESSION_BUS_ADDRESS` must be set; otherwise MAIClock cleanly reports tray unavailable).
- **Notifications (`beeep` v0.12.0):** Uses session D-Bus `org.freedesktop.Notifications` or `notify-send` (`libnotify`).
- **Autostart:** `Settings -> Start on login` writes `$XDG_CONFIG_HOME/autostart/maiclock.desktop`.

## GitHub Actions builds

FreeBSD `amd64` and `arm64` `.tar.gz` and `.pkg` artifacts are built in native FreeBSD VMs (`vmactions/freebsd-vm@v1`) by `.github/workflows/build-packages.yml`.
