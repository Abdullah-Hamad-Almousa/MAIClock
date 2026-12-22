# Packaging: macOS

Distribution files for macOS (`darwin/amd64` and `darwin/arm64`):

- `Info.plist` — `.app` bundle metadata with `CFBundleIdentifier` (`io.maiclock.app`), `CFBundleExecutable` (`maiclock`), `CFBundleIconFile` (`MAIClock`), `LSMinimumSystemVersion` (`11.0`), `NSHighResolutionCapable`, and `LSUIElement` (`true` for menu-bar/daemon operation)
- `maiclock.png` — 512x512 PNG application icon source (also reused by Linux AppImage/Flatpak/nfpm packages; do not overwrite with a 1024x1024 image)
- `maiclock-1024.png` — 1024x1024 Retina PNG rendered from `packaging/linux/maiclock.svg` for `icon_512x512@2x.png` in `MAIClock.icns`
- `build-app.sh` — macOS build & packaging script producing `MAIClock.app`, optional `.dmg`, and optional `.zip`

## Native CGo requirement (`CGO_ENABLED=1`)

Both `gioui.org/app` (`v0.10.3`) and `fyne.io/systray` (`v1.12.2`) require **CGo on macOS** (`AppKit`, `QuartzCore`, `Metal`, `Foundation`, and `Cocoa`).

- Build genuine `.app` bundles on macOS with Xcode Command Line Tools installed (or via GitHub Actions on `macos-15` for `arm64` and `macos-15-intel` for `amd64`).
- `CGO_ENABLED=0` cross-compiles are only useful for non-GUI vet/compilation checks (`internal/ui/window_nocgo.go` and `internal/tray/backend_nocgo_darwin.go`).

## Using `build-app.sh`

```sh
# Build dist/MAIClock.app for the host architecture (ad-hoc signed)
./packaging/macos/build-app.sh --version 0.1.0

# Build .app, .dmg, and .zip with version metadata injection
./packaging/macos/build-app.sh \
  --version 0.1.0 \
  --commit "$(git rev-parse --short HEAD)" \
  --build-date "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arch arm64 \
  --out dist \
  --dmg \
  --zip

# Package a pre-built binary
./packaging/macos/build-app.sh --bin dist/maiclock --arch amd64 --version 0.1.0 --out dist --dmg --zip
```

### Flags

| Flag | Description |
|---|---|
| `--version VER` | App semver (leading `v` stripped). `CFBundleShortVersionString` receives the full semver; `CFBundleVersion` is normalized to numeric `X.Y.Z` via `/usr/libexec/PlistBuddy`. |
| `--commit SHA` | Optional commit SHA injected via `-X maiclock/internal/app.commit=...`. |
| `--build-date DATE` | Optional UTC RFC3339 build timestamp injected via `-X maiclock/internal/app.buildDate=...`. |
| `--arch ARCH` | Target architecture: `arm64` or `amd64`. |
| `--bin PATH` | Package a pre-built binary instead of compiling `./cmd/app`. |
| `--out DIR` | Output directory (default: `dist/`). |
| `--dmg` | Also create `MAIClock-<version>-macos-<arch>.dmg` with an `/Applications` symlink via `hdiutil create`. |
| `--zip` | Also create `maiclock-<version>-macos-<arch>.zip` via `ditto -c -k --sequesterRsrc --keepParent`. |

### Icon generation

`build-app.sh` prefers `maiclock-1024.png` for generating the `.iconset` and copies it directly to `icon_512x512@2x.png` (falling back to `sips -z 1024 1024 maiclock.png` if `maiclock-1024.png` is missing) so `iconutil` always receives a true 1024x1024 `@2x` asset.

### Signing & optional notarization

- **Default (ad-hoc):** Runs `codesign --force --deep --sign - "$OUT_DIR/MAIClock.app"`.
- **Developer ID signing:** Set `APPLE_SIGN_IDENTITY="Developer ID Application: ..."` to sign with `--options runtime --timestamp`.
- **Notarization hook (manual / release secret):** After signing and creating the `.zip` or `.dmg`, submit with:
  ```sh
  xcrun notarytool submit dist/MAIClock-0.1.0-macos-arm64.dmg --keychain-profile "$APPLE_NOTARY_PROFILE" --wait
  xcrun stapler staple dist/MAIClock-0.1.0-macos-arm64.dmg
  ```

## GitHub Actions builds

Release-grade macOS `arm64` and `amd64` `.dmg` and `.zip` artifacts are built natively by `.github/workflows/build-packages.yml` on `macos-15` and `macos-15-intel`, then verified with `codesign --verify --deep --strict`.

## App-bundle, tray, autostart, and notification notes

- **Notifications (`beeep` v0.12.0):** Inside `MAIClock.app` (`CFBundleIdentifier = io.maiclock.app`), `NSBundle.mainBundle.bundleIdentifier` resolves natively for proper MAIClock attribution. Alert audio playback is dispatched independently so `beeep`'s macOS fallback polling never delays sound.
- **Event loop ownership (child GUI split):** The menu bar daemon runs `systray.Run()` with `LSUIElement=true`, while `--gui` launches a separate child process where Gio manages the window.
- **Autostart (`LaunchAgent`):** `Settings -> Start on login` manages `~/Library/LaunchAgents/io.maiclock.app.plist` (`RunAtLoad=true`, `KeepAlive=false`, `LimitLoadToSessionType=Aqua`) without requiring macOS 13+ `SMAppService` entitlements.
