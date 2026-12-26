# Packaging: Windows

Distribution resources and installers for Windows 10/11 (**`windows/amd64`** and **`windows/arm64`**):

- `maiclock.manifest` — `asInvoker` trustInfo, Common Controls v6, and `PerMonitorV2` DPI awareness
- `maiclock.ico` — multi-resolution icon (`16x16`, `32x32`, `48x48`, `256x256`) at Win32 resource ID `1` (`gioui.org/app` loads `IDI_APPLICATION` then icon ID `1` for window/titlebar icons)
- `winres.json` — `go-winres` configuration binding `maiclock.ico`, `maiclock.manifest`, and `VERSIONINFO` for both `amd64` and `arm64`
- `maiclock.rc` — legacy Win32 resource script for `windres`
- `installer.nsi` — Unicode NSIS installer producing separate per-architecture installers (`maiclock-<ver>-windows-amd64-setup.exe` and `maiclock-<ver>-windows-arm64-setup.exe`)
- `build.ps1` — PowerShell release build helper (supports `-Version`, `-Commit`, `-BuildDate`, `-OutDir`, `-Arch`, `-Console`, and `-EmbedResources` via `go-winres`, `windres`, or `rsrc`; normalizes prerelease semver like `0.2.0-rc.1` to `0.2.0.0` for `go-winres`)

## Build options and installers

Windows binaries cross-compile cleanly with `CGO_ENABLED=0` (`gioui.org/app` uses pure-Go D3D11/EGL and Win32; `fyne.io/systray` uses pure-Go Win32 `Shell_NotifyIconW`).

- **GitHub Actions (recommended):** `.github/workflows/build-packages.yml` runs on `windows-2025` to produce portable `.zip` and separate `amd64` & `arm64` NSIS `-setup.exe` installers using `build.ps1` and `makensis`.
- **From Windows PowerShell (with `go-winres`, `windres`, or `rsrc` on `PATH`):**
  ```powershell
  .\packaging\windows\build.ps1 -Version 0.2.0 -Commit abc1234 -BuildDate 2026-12-22T00:00:00Z -Arch amd64 -EmbedResources
  .\packaging\windows\build.ps1 -Version 0.2.0 -Commit abc1234 -BuildDate 2026-12-22T00:00:00Z -Arch arm64 -EmbedResources
  ```

### NSIS Installer (`installer.nsi`) features

- Separate `amd64` (`x64`) and `arm64` (`ARM64`) installers; the ARM64 installer checks `IsWow64Process2` and refuses to install on non-ARM64 Windows systems, while the x64 installer alerts ARM64 users that a native ARM64 installer is available.
- Per-user installation into `%LOCALAPPDATA%\Programs\MAIClock` (no UAC elevation required), cleanly shutting down any running `maiclock.exe --quit` before upgrading or uninstalling.
- Start Menu shortcuts, optional Desktop shortcut, optional Windows login autostart (`HKCU\Software\Microsoft\Windows\CurrentVersion\Run\MAIClock`), and Apps & Features / Add-Remove Programs uninstaller registration (preserves user data in `%APPDATA%\maiclock`).

### `-H windowsgui` vs CLI tradeoff

- **Desktop GUI release (`-H windowsgui`, default):** Prevents a black console window from flashing when launching `maiclock.exe` from Explorer, Start Menu, `HKCU\...\Run\MAIClock` (`--daemon`), or when the daemon spawns `maiclock.exe --gui`. Tradeoff: GUI-subsystem executables do not print `--status`, `--version`, or `--help` to an interactive PowerShell/Command Prompt console unless stdout/stderr is redirected (e.g. `.\maiclock.exe --status | Out-String`).
- **Console build (`-Console`):** Keeps standard terminal stdout/stderr working interactively, but opens a console window when started from Explorer or login autostart.

## Notification, tray, and autostart requirements (code-verified, runtime-untested)

- **Windows 10/11 notifications (`beeep` v0.12.0 + `go-toast` v1.1.2):** `internal/app` initializes `notify.Config{AppName: "MAIClock", Icon: pngIcon}`. In `beeep`, when `HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\CurrentMajorVersionNumber == 10` (Windows 10 and 11), `beeep` writes the PNG bytes to a temporary file, registers `HKCU\Software\Classes\AppUserModelId\MAIClock` (`DisplayName = "MAIClock"`, `IconUri`, `CustomActivator`), pushes a silent WinRT toast via COM (falling back to PowerShell if COM fails), and sleeps `100ms`. Toast visibility obeys Windows notification/Focus Assist settings; older Windows versions fall back to a Win32 tray balloon notification (`png` converted to a temporary `.ico`).
- **System tray:** `fyne.io/systray` creates a hidden message-only Win32 window and `Shell_NotifyIconW` icon using embedded 32x32 `tray.ico`; left-click opens/focuses the MAIClock window and right-click opens the menu.
- **Autostart:** Enabling autostart in Settings writes `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\MAIClock` with `"<exe>" --daemon`.

> **Verification caveat:** Windows 10/11 binaries (`amd64` and `arm64`) and NSIS installers are verified via `CGO_ENABLED=0 GOOS=windows` compilation, `go vet`, `go-winres` `.rsrc` embedding, and `makensis` compilation on Linux. Runtime GUI rendering, installer UI execution, tray interaction, toast notifications, `oto` WASAPI audio, and `build.ps1` execution have not yet been tested on live Windows hardware.
