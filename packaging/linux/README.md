# Packaging: Linux

Distribution files for Freedesktop-compliant Linux desktops:

- `maiclock.desktop` — application launcher (`Categories=Utility;Clock;`, `StartupWMClass=maiclock`, `X-GNOME-UsesNotifications=true`)
- `maiclock.svg` — scalable vector application icon (`hicolor/scalable/apps/maiclock.svg`)
- `install.sh` — user-local (`~/.local`) or system-wide (`--prefix /usr/local`) installer and `--uninstall` helper

## Build and install

Native Linux builds require `CGO_ENABLED=1` (Gio uses Wayland, X11, XKB, EGL, and Vulkan headers; see top-level `README.md` for `-dev` packages or `scripts/ensure-gio-sysroot.sh`).

```sh
make release
./packaging/linux/install.sh
```

System-wide install:

```sh
sudo ./packaging/linux/install.sh --prefix /usr/local
```

Uninstall:

```sh
./packaging/linux/install.sh --uninstall
```

## Runtime behavior notes (verified on Linux `amd64`)

- **System tray (`fyne.io/systray`):** Uses session D-Bus `org.kde.StatusNotifierItem` + `com.canonical.dbusmenu` (pure Go, no CGo, no XEmbed fallback). GNOME Shell (Wayland and X11) requires an AppIndicator extension such as Ubuntu AppIndicators / AppIndicator and KStatusNotifierItem Support. Headless sessions or panels without D-Bus SNI can use `--no-tray` plus `--show` / `--hide`.
- **Notifications (`beeep`):** Sends silent `org.freedesktop.Notifications` calls over session D-Bus with the embedded 32x32 PNG (`image-data`), falling back to `notify-send` or `kdialog`. Requires a running desktop notification daemon. Alert sounds are played separately by `internal/audio` (`oto/v3`, PulseAudio/PipeWire or runtime `libasound.so.2`).
- **Autostart (`Settings -> Start on login`):** Writes `$XDG_CONFIG_HOME/autostart/maiclock.desktop` (default `~/.config/autostart/maiclock.desktop`) launching `<exe> --daemon`.
- **Tested vs untested:** Verified on Ubuntu 24.04 / Zorin OS 18.1 `amd64` with GNOME Shell 46.0 (Wayland `wayland-0` and XWayland `DISPLAY=:0`) and PipeWire-PulseAudio. `linux/arm64`, standalone non-Wayland X11, and pure ALSA without PulseAudio/PipeWire are cross-built or untested at runtime.
