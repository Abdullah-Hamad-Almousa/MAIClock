# Packaging: Linux

Distribution definitions and builders for Linux across **`amd64` (`x86_64`)**, **`arm64` (`aarch64`)**, and **`riscv64`**:

- `maiclock.desktop` — application launcher (`Categories=Utility;Clock;`, `StartupWMClass=maiclock`, `X-GNOME-UsesNotifications=true`)
- `maiclock.svg` — scalable vector application icon (`hicolor/scalable/apps/maiclock.svg`)
- `io.maiclock.app.metainfo.xml` — AppStream 1.0 metadata (`io.maiclock.app`)
- `install.sh` — user-local (`~/.local`) or system-wide (`--prefix /usr/local`) installer and `--uninstall` helper
- `nfpm.yaml` + `scripts/{postinstall,postremove}.sh` — builds `.deb`, `.rpm`, and Arch `.pkg.tar.zst` packages
- `rpm/maiclock.spec` — native `rpmbuild` spec for Fedora/RHEL/openSUSE (`x86_64`, `aarch64`, `riscv64`)
- `arch/PKGBUILD` & `arch/.SRCINFO` — native Arch Linux `makepkg` recipe (`x86_64`, `aarch64`, `riscv64`)
- `appimage/build-appimage.sh` — builds self-contained `.AppImage` bundles (`x86_64` & `aarch64` via `AppImage/type2-runtime`; `riscv64` via `VHSgunzo/uruntime`); requires `--runtime PATH` or `APPIMAGE_RUNTIME`
- `flatpak/io.maiclock.app.yml`, `flatpak/io.maiclock.app.desktop`, `flatpak/build-flatpak.sh` — Flatpak manifest and single-file `.flatpak` bundle builder targeting `org.freedesktop.Platform//25.08`

## Build all Linux formats & architectures

Automated native/CGO builds for `amd64`, `arm64`, and `riscv64` (producing `.tar.gz`, `.deb`, `.rpm`, `.pkg.tar.zst`, `.AppImage`, and `.flatpak` artifacts) run in **GitHub Actions** via `.github/workflows/build-packages.yml`.

## Local single-format builds

### `deb` / `rpm` / Arch `.pkg.tar.zst` (`nfpm`)

```sh
make release
VERSION=0.2.0 NFPM_ARCH=amd64 BIN_PATH=bin/maiclock \
  nfpm package -f packaging/linux/nfpm.yaml -p deb -t dist/maiclock_0.2.0_amd64.deb
```

### AppImage

Provide a verified AppImage runtime (`AppImage/type2-runtime` for `x86_64`/`aarch64`, or `uruntime` for `riscv64`) via `--runtime` or `APPIMAGE_RUNTIME`:

```sh
./packaging/linux/appimage/build-appimage.sh \
  --bin bin/maiclock \
  --arch x86_64 \
  --version 0.2.0 \
  --runtime /path/to/runtime-x86_64 \
  --out dist/MAIClock-0.2.0-x86_64.AppImage
```

### Flatpak

```sh
./packaging/linux/flatpak/build-flatpak.sh \
  --bin bin/maiclock \
  --arch x86_64 \
  --version 0.2.0 \
  --out dist/io.maiclock.app-0.2.0-x86_64.flatpak
```

## Native single-format install

Tarball / source install:

```sh
make release
./packaging/linux/install.sh                 # user-local (~/.local)
sudo ./packaging/linux/install.sh --prefix /usr/local
./packaging/linux/install.sh --uninstall
```

Arch Linux (`makepkg`):

```sh
cd packaging/linux/arch && makepkg -si
```

Flatpak local install:

```sh
flatpak install --user path/to/io.maiclock.app-0.2.0-x86_64.flatpak
flatpak run io.maiclock.app
```

## Runtime behavior notes

- **System tray (`fyne.io/systray`):** Uses session D-Bus `org.kde.StatusNotifierItem` + `com.canonical.dbusmenu` (pure Go, no CGo, no XEmbed fallback). GNOME Shell (Wayland and X11) requires an AppIndicator extension such as Ubuntu AppIndicators / AppIndicator and KStatusNotifierItem Support. Headless sessions or panels without D-Bus SNI can use `--no-tray` plus `--show` / `--hide`.
- **Notifications (`beeep`):** Sends silent `org.freedesktop.Notifications` calls over session D-Bus with the embedded 32x32 PNG (`image-data`), falling back to `notify-send` or `kdialog`. Requires a running desktop notification daemon. Alert sounds are played separately by `internal/audio` (`oto/v3`, PulseAudio/PipeWire or runtime `libasound.so.2`).
- **Autostart (`Settings -> Start on login`):** Writes `$XDG_CONFIG_HOME/autostart/maiclock.desktop` launching `<exe> --daemon`. When running from an AppImage, `$APPIMAGE` is recorded so autostart targets the stable `.AppImage` file rather than a temporary `/tmp/.mount_*` path. Inside Flatpak (`/.flatpak-info`), built-in autostart reports unsupported so users configure host Startup Applications (`flatpak run io.maiclock.app --daemon`).
- **Tested vs untested:** Verified on Ubuntu 24.04 / Zorin OS 18.1 `amd64` with GNOME Shell 46.0 (Wayland `wayland-0` and XWayland `DISPLAY=:0`) and PipeWire-PulseAudio. `linux/arm64`, `linux/riscv64`, standalone non-Wayland X11, and pure ALSA without PulseAudio/PipeWire remain untested on target hardware. `riscv64` Flatpak bundles additionally require a `riscv64` Freedesktop runtime remote on the target device.
