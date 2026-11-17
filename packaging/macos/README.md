# Packaging: macOS

Distribution files for macOS (`darwin/amd64` and `darwin/arm64`):

- `Info.plist` — `.app` bundle metadata with `CFBundleIdentifier` (`io.maiclock.app`), `CFBundleExecutable` (`maiclock`), `CFBundleIconFile` (`MAIClock`), `NSHighResolutionCapable`, and `LSUIElement` (`true` for daemon/menu-bar operation)
- `maiclock.png` — 512x512 PNG application icon source
- `build-app.sh` — macOS build script assembling `dist/MAIClock.app` (`MAIClock.icns` via `sips` + `iconutil`, ad-hoc `codesign`)

## Native CGo requirement (`CGO_ENABLED=1`)

Both `gioui.org/app` (`v0.10.3`) and `fyne.io/systray` (`v1.12.2`) require **CGo on macOS** (`AppKit`, `QuartzCore`, `Metal`, `Foundation`, and `Cocoa`).

- `CGO_ENABLED=0` cross-builds from Linux (`make cross` -> `dist/maiclock-darwin-*`) intentionally compile using headless UI/tray stubs (`internal/ui/window_nocgo.go` and `internal/tray/backend_nocgo_darwin.go`). Those binaries can test compilation and CLI/daemon logic structure, **not** the macOS GUI or menu bar icon.
- Build a real `.app` bundle on macOS with Xcode Command Line Tools installed:

```sh
./packaging/macos/build-app.sh
open dist/MAIClock.app
```

## App-bundle and notification requirements (code-verified, runtime-untested)

- **macOS notifications (`beeep` v0.12.0):** `beeep/notify_darwin.go` calls `NSUserNotificationCenter` via `purego`:
  - **Outside a `.app` bundle (`NSBundle.mainBundle.bundleIdentifier == nil`):** `beeep` detects the missing bundle ID, temporarily swizzles `NSBundle.bundleIdentifier` to `"com.apple.Terminal"`, polls `deliveredNotifications` for up to 2 seconds, and falls back to `osascript` (`display notification ...`) if delivery fails. Notifications are attributed to Terminal rather than MAIClock.
  - **Inside `MAIClock.app` (`CFBundleIdentifier = io.maiclock.app`):** `NSBundle.mainBundle.bundleIdentifier` resolves natively (`notificationBundled = true`), enabling proper MAIClock attribution and per-app macOS Notification Center settings (once permitted by the user).
  - *Note:* `NSUserNotificationCenter` is deprecated in modern macOS (`UNUserNotificationCenter` is not used by `beeep` v0.12.0), and actual delivery behavior on current macOS releases has not yet been tested on live hardware.
- **Event loop ownership (child GUI split):** On macOS, `gioui.org/app.Main()` sets `GioAppDelegate` and runs `[NSApp run]`, conflicting with `fyne.io/systray`'s `SystrayAppDelegate`. Launching `maiclock --gui` as a child process inside `MAIClock.app/Contents/MacOS/maiclock` keeps the Cocoa tray/daemon (`LSUIElement=true`) isolated from the on-demand Gio window process.
- **Autostart limitation:** `Settings -> Start on login` returns `ErrUnsupported` on macOS in this build (`SMAppService` / `LaunchAgents` integration is not implemented yet).

> **Verification caveat:** macOS targets are verified via `CGO_ENABLED=0 GOOS=darwin` compilation and `go vet` from Linux (`darwin/amd64` and `darwin/arm64`) only. Native `CGO_ENABLED=1` macOS builds, `.app` bundle assembly, Cocoa tray, Metal/Gio windowing, audio playback, and Notification Center delivery remain **untested on macOS hardware**.
