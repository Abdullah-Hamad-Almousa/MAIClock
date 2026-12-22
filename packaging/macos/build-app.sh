#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"

VERSION="${VERSION:-0.1.0}"
COMMIT="${COMMIT:-}"
BUILD_DATE="${BUILD_DATE:-}"
OUT_DIR="${OUT_DIR:-$REPO_ROOT/dist}"
GO="${GO:-go}"
GOARCH="${GOARCH:-}"
BIN_PATH=""
MAKE_DMG=0
MAKE_ZIP=0

usage() {
	cat <<'EOF'
Usage: build-app.sh [options]

Options:
  --version VER      Bundle/app semver (default: $VERSION or 0.1.0; leading 'v' stripped)
  --commit SHA       Optional git commit SHA for -ldflags injection
  --build-date DATE  Optional UTC build date (RFC3339) for -ldflags injection
  --arch ARCH        Target macOS architecture: arm64 or amd64 (default: $GOARCH or host)
  --bin PATH         Use pre-built macOS binary instead of compiling ./cmd/app
  --out DIR          Output directory (default: $OUT_DIR or <repo>/dist)
  --dmg              Also create MAIClock-<version>-macos-<arch>.dmg via hdiutil
  --zip              Also create maiclock-<version>-macos-<arch>.zip via ditto
  -h, --help         Show this help message

Environment:
  APPLE_SIGN_IDENTITY  If set, signs with hardened runtime and timestamp:
                       codesign --force --deep --options runtime --timestamp --sign "$APPLE_SIGN_IDENTITY"
                       Otherwise performs ad-hoc signing (--sign -).
  APPLE_NOTARY_PROFILE Optional keychain profile name for xcrun notarytool (documented hook;
                       not invoked unless you run notarization explicitly after signing).
EOF
}

while [[ $# -gt 0 ]]; do
	case "$1" in
	--version)
		VERSION="${2:?missing argument for --version}"
		shift 2
		;;
	--commit)
		COMMIT="${2:?missing argument for --commit}"
		shift 2
		;;
	--build-date)
		BUILD_DATE="${2:?missing argument for --build-date}"
		shift 2
		;;
	--arch)
		GOARCH="${2:?missing argument for --arch}"
		shift 2
		;;
	--bin)
		BIN_PATH="${2:?missing argument for --bin}"
		shift 2
		;;
	--out)
		OUT_DIR="${2:?missing argument for --out}"
		shift 2
		;;
	--dmg)
		MAKE_DMG=1
		shift
		;;
	--zip)
		MAKE_ZIP=1
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		echo "error: unknown option $1" >&2
		usage >&2
		exit 2
		;;
	esac
done

if [[ -z "$GOARCH" ]]; then
	GOARCH="$("$GO" env GOARCH)"
fi

case "$GOARCH" in
arm64 | amd64) ;;
*)
	echo "error: unsupported macOS arch '$GOARCH' (expected arm64 or amd64)" >&2
	exit 2
	;;
esac

if [[ "$(uname -s)" != "Darwin" ]]; then
	echo "error: native macOS .app builds require macOS (CGO_ENABLED=1 + Cocoa/Metal/QuartzCore/AppKit)" >&2
	exit 1
fi

if [[ ! -x /usr/libexec/PlistBuddy ]]; then
	echo "error: /usr/libexec/PlistBuddy is required to stamp Info.plist" >&2
	exit 1
fi

SHORT_VERSION="${VERSION#v}"
if [[ "$SHORT_VERSION" =~ ^([0-9]+\.[0-9]+\.[0-9]+) ]]; then
	BUNDLE_VERSION="${BASH_REMATCH[1]}"
else
	BUNDLE_VERSION="0.0.0"
	echo "warning: version '$SHORT_VERSION' does not start with X.Y.Z; using CFBundleVersion=$BUNDLE_VERSION" >&2
fi

mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"

BUNDLE_DIR="$OUT_DIR/MAIClock.app"
CONTENTS_DIR="$BUNDLE_DIR/Contents"
MACOS_DIR="$CONTENTS_DIR/MacOS"
RESOURCES_DIR="$CONTENTS_DIR/Resources"

TMP_WORK="$(mktemp -d "${TMPDIR:-/tmp}/maiclock-macos-build.XXXXXX")"
trap 'rm -rf "$TMP_WORK"' EXIT

rm -rf "$BUNDLE_DIR"
mkdir -p "$MACOS_DIR" "$RESOURCES_DIR"

if [[ -n "$BIN_PATH" ]]; then
	if [[ ! -f "$BIN_PATH" ]]; then
		echo "error: pre-built binary not found: $BIN_PATH" >&2
		exit 1
	fi
	echo "==> Using pre-built binary $BIN_PATH (arch=$GOARCH, version=$SHORT_VERSION)"
	install -m 755 "$BIN_PATH" "$MACOS_DIR/maiclock"
else
	LDFLAGS="-s -w -X maiclock/internal/app.version=$SHORT_VERSION"
	if [[ -n "$COMMIT" ]]; then
		LDFLAGS="$LDFLAGS -X maiclock/internal/app.commit=$COMMIT"
	fi
	if [[ -n "$BUILD_DATE" ]]; then
		LDFLAGS="$LDFLAGS -X maiclock/internal/app.buildDate=$BUILD_DATE"
	fi
	echo "==> Building MAIClock darwin/$GOARCH (CGO_ENABLED=1, version=$SHORT_VERSION)"
	(
		cd "$REPO_ROOT"
		CGO_ENABLED=1 GOOS=darwin GOARCH="$GOARCH" "$GO" build \
			-trimpath \
			-ldflags "$LDFLAGS" \
			-o "$MACOS_DIR/maiclock" \
			./cmd/app
	)
fi

install -m 644 "$SCRIPT_DIR/Info.plist" "$CONTENTS_DIR/Info.plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $SHORT_VERSION" "$CONTENTS_DIR/Info.plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleVersion $BUNDLE_VERSION" "$CONTENTS_DIR/Info.plist"

SRC_PNG="$SCRIPT_DIR/maiclock.png"
SRC_PNG_1024="$SCRIPT_DIR/maiclock-1024.png"

if command -v sips >/dev/null 2>&1 && command -v iconutil >/dev/null 2>&1; then
	ICONSET="$TMP_WORK/MAIClock.iconset"
	mkdir -p "$ICONSET"
	BASE_PNG="$SRC_PNG"
	if [[ -f "$SRC_PNG_1024" ]]; then
		BASE_PNG="$SRC_PNG_1024"
	fi
	sips -z 16 16   "$BASE_PNG" --out "$ICONSET/icon_16x16.png" >/dev/null
	sips -z 32 32   "$BASE_PNG" --out "$ICONSET/icon_16x16@2x.png" >/dev/null
	sips -z 32 32   "$BASE_PNG" --out "$ICONSET/icon_32x32.png" >/dev/null
	sips -z 64 64   "$BASE_PNG" --out "$ICONSET/icon_32x32@2x.png" >/dev/null
	sips -z 128 128 "$BASE_PNG" --out "$ICONSET/icon_128x128.png" >/dev/null
	sips -z 256 256 "$BASE_PNG" --out "$ICONSET/icon_128x128@2x.png" >/dev/null
	sips -z 256 256 "$BASE_PNG" --out "$ICONSET/icon_256x256.png" >/dev/null
	sips -z 512 512 "$BASE_PNG" --out "$ICONSET/icon_256x256@2x.png" >/dev/null
	sips -z 512 512 "$BASE_PNG" --out "$ICONSET/icon_512x512.png" >/dev/null
	if [[ -f "$SRC_PNG_1024" ]]; then
		cp "$SRC_PNG_1024" "$ICONSET/icon_512x512@2x.png"
	else
		sips -z 1024 1024 "$SRC_PNG" --out "$ICONSET/icon_512x512@2x.png" >/dev/null
	fi
	iconutil -c icns "$ICONSET" -o "$RESOURCES_DIR/MAIClock.icns"
else
	cp "$SRC_PNG" "$RESOURCES_DIR/MAIClock.png"
	echo "warning: sips/iconutil unavailable; copied PNG instead of MAIClock.icns" >&2
fi

if command -v codesign >/dev/null 2>&1; then
	if [[ -n "${APPLE_SIGN_IDENTITY:-}" ]]; then
		echo "==> Signing $BUNDLE_DIR with Developer ID identity"
		codesign --force --deep --options runtime --timestamp --sign "$APPLE_SIGN_IDENTITY" "$BUNDLE_DIR"
	else
		echo "==> Ad-hoc signing $BUNDLE_DIR"
		codesign --force --deep --sign - "$BUNDLE_DIR"
	fi
fi

# Optional notarization hook (Developer ID builds only):
#   xcrun notarytool submit "$ZIP_OR_DMG" --keychain-profile "$APPLE_NOTARY_PROFILE" --wait
#   xcrun stapler staple "$BUNDLE_DIR"

echo "Built $BUNDLE_DIR"

if [[ "$MAKE_ZIP" -eq 1 ]]; then
	ZIP_PATH="$OUT_DIR/maiclock-$SHORT_VERSION-macos-$GOARCH.zip"
	rm -f "$ZIP_PATH"
	ditto -c -k --sequesterRsrc --keepParent "$BUNDLE_DIR" "$ZIP_PATH"
	echo "Built $ZIP_PATH"
fi

if [[ "$MAKE_DMG" -eq 1 ]]; then
	DMG_STAGE="$TMP_WORK/dmg-stage"
	mkdir -p "$DMG_STAGE"
	ditto "$BUNDLE_DIR" "$DMG_STAGE/MAIClock.app"
	ln -s /Applications "$DMG_STAGE/Applications"
	DMG_PATH="$OUT_DIR/MAIClock-$SHORT_VERSION-macos-$GOARCH.dmg"
	rm -f "$DMG_PATH"
	hdiutil create -volname "MAIClock" -srcfolder "$DMG_STAGE" -ov -format UDZO "$DMG_PATH" >/dev/null
	echo "Built $DMG_PATH"
fi
