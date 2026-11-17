# Packaging: Windows

Distribution resources for Windows 10/11 (`windows/amd64` and `windows/arm64`):

- `maiclock.manifest` — `asInvoker` trustInfo, Common Controls v6, and `PerMonitorV2` DPI awareness
- `maiclock.ico` — multi-resolution icon (`16x16`, `32x32`, `48x48`, `256x256`) at Win32 resource ID `1` (`gioui.org/app` loads `IDI_APPLICATION` then icon ID `1` for window/titlebar icons)
- `maiclock.rc` — Win32 resource script binding `maiclock.ico`, `maiclock.manifest`, and `VERSIONINFO`
- `build.ps1` — PowerShell release build helper (supports `-Console` and `-EmbedResources`)

## Build options and the `-H windowsgui` vs CLI tradeoff

Windows binaries cross-compile cleanly with `CGO_ENABLED=0` (`gioui.org/app` uses pure-Go D3D11/EGL and Win32; `fyne.io/systray` uses pure-Go Win32 `Shell_NotifyIconW`).

- **Desktop GUI release (`-H windowsgui`, default in `build.ps1`):** Prevents a black console window from flashing when launching `maiclock.exe` from Explorer, Start Menu, `HKCU\...\Run\MAIClock` (`--daemon`), or when the daemon spawns `maiclock.exe --gui`. Tradeoff: GUI-subsystem executables do not print `--status`, `--version`, or `--help` to an interactive PowerShell/Command Prompt console unless stdout/stderr is redirected (e.g. `.\maiclock.exe --status | Out-String`).
- **Console build (`-Console` / `make cross`):** Keeps standard terminal stdout/stderr working interactively, but opens a console window when started from Explorer or login autostart.

Embedding icon/manifest resources into `cmd/app` before linking (optional; requires `rsrc` or MinGW `windres` on Windows):

```powershell
# With Win32 resources (via rsrc or windres on PATH) and GUI subsystem:
.\packaging\windows\build.ps1 -Version 0.1.0 -EmbedResources

# Pure-Go release without resource compiler (console attached):
go build -trimpath -ldflags "-s -w -X maiclock/internal/app.version=0.1.0" -o dist\maiclock.exe .\cmd\app
```

## Notification, tray, and autostart requirements (code-verified, runtime-untested)

- **Windows 10/11 notifications (`beeep` v0.12.0 + `go-toast` v1.1.2):** `internal/app` initializes `notify.Config{AppName: "MAIClock", Icon: pngIcon}`. In `beeep`, when `HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\CurrentMajorVersionNumber == 10` (Windows 10 and 11), `beeep` writes the PNG bytes to a temporary file, registers `HKCU\Software\Classes\AppUserModelId\MAIClock` (`DisplayName = "MAIClock"`, `IconUri`, `CustomActivator`), pushes a silent WinRT toast via COM (falling back to PowerShell if COM fails), and sleeps `100ms`. Toast visibility obeys Windows notification/Focus Assist settings; older Windows versions fall back to a Win32 tray balloon notification (`png` converted to a temporary `.ico`).
- **System tray:** `fyne.io/systray` creates a hidden message-only Win32 window and `Shell_NotifyIconW` icon using embedded 32x32 `tray.ico`; left-click opens/focuses the MAIClock window and right-click opens the menu.
- **Autostart:** Enabling autostart in Settings writes `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\MAIClock` with `"<exe>" --daemon`.

> **Verification caveat:** Windows 10/11 builds are verified via `CGO_ENABLED=0 GOOS=windows` compilation and `go vet` from Linux (`windows/amd64` and `windows/arm64`). Runtime GUI rendering, tray interaction, toast notifications, `oto` WASAPI audio, and `build.ps1` execution have not yet been tested on live Windows hardware.
