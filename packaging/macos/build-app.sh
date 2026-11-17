#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"

VERSION="${VERSION:-0.1.0}"
OUT_DIR="${OUT_DIR:-$REPO_ROOT/dist}"
GO="${GO:-go}"
GOARCH="${GOARCH:-$("$GO" env GOARCH)}"
BUNDLE_DIR="$OUT_DIR/MAIClock.app"
CONTENTS_DIR="$BUNDLE_DIR/Contents"
MACOS_DIR="$CONTENTS_DIR/MacOS"
RESOURCES_DIR="$CONTENTS_DIR/Resources"

if [[ "$(uname -s)" != "Darwin" ]]; then
	echo "error: native macOS .app builds require macOS (CGO_ENABLED=1 + Cocoa/Metal/QuartzCore/AppKit)" >&2
	exit 1
fi

rm -rf "$BUNDLE_DIR"
mkdir -p "$MACOS_DIR" "$RESOURCES_DIR"

echo "==> Building MAIClock darwin/$GOARCH (CGO_ENABLED=1, version=$VERSION)"
(
	cd "$REPO_ROOT"
	CGO_ENABLED=1 GOOS=darwin GOARCH="$GOARCH" "$GO" build \
		-trimpath \
		-ldflags "-s -w -X maiclock/internal/app.version=$VERSION" \
		-o "$MACOS_DIR/maiclock" \
		./cmd/app
)

sed \
	-e "s|<string>0.1.0</string>|<string>$VERSION</string>|g" \
	"$SCRIPT_DIR/Info.plist" >"$CONTENTS_DIR/Info.plist"

if command -v sips >/dev/null 2>&1 && command -v iconutil >/dev/null 2>&1; then
	ICONSET="$(mktemp -d "${TMPDIR:-/tmp}/maiclock-iconset.XXXXXX")/MAIClock.iconset"
	mkdir -p "$ICONSET"
	SRC_PNG="$SCRIPT_DIR/maiclock.png"
	sips -z 16 16     "$SRC_PNG" --out "$ICONSET/icon_16x16.png" >/dev/null
	sips -z 32 32     "$SRC_PNG" --out "$ICONSET/icon_16x16@2x.png" >/dev/null
	sips -z 32 32     "$SRC_PNG" --out "$ICONSET/icon_32x32.png" >/dev/null
	sips -z 64 64     "$SRC_PNG" --out "$ICONSET/icon_32x32@2x.png" >/dev/null
	sips -z 128 128   "$SRC_PNG" --out "$ICONSET/icon_128x128.png" >/dev/null
	sips -z 256 256   "$SRC_PNG" --out "$ICONSET/icon_128x128@2x.png" >/dev/null
	sips -z 256 256   "$SRC_PNG" --out "$ICONSET/icon_256x256.png" >/dev/null
	sips -z 512 512   "$SRC_PNG" --out "$ICONSET/icon_256x256@2x.png" >/dev/null
	sips -z 512 512   "$SRC_PNG" --out "$ICONSET/icon_512x512.png" >/dev/null
	cp "$SRC_PNG" "$ICONSET/icon_512x512@2x.png"
	iconutil -c icns "$ICONSET" -o "$RESOURCES_DIR/MAIClock.icns"
	rm -rf "$(dirname "$ICONSET")"
else
	cp "$SCRIPT_DIR/maiclock.png" "$RESOURCES_DIR/MAIClock.png"
	echo "warning: sips/iconutil unavailable; copied PNG instead of MAIClock.icns" >&2
fi

if command -v codesign >/dev/null 2>&1; then
	codesign --force --deep --sign - "$BUNDLE_DIR"
fi

echo "Built $BUNDLE_DIR"
