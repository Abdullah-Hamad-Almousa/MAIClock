#!/bin/sh
set -eu

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"

VERSION="${VERSION:-0.1.0}"
BIN_PATH=""
OUT_DIR="${OUT_DIR:-$REPO_ROOT/dist}"
ABI=""
ARCH=""
BUILD_PKG=1
BUILD_TARBALL=0

usage() {
	cat <<'EOF'
Usage: build-pkg.sh --bin PATH [options]

Builds a native FreeBSD .pkg using `pkg create -M +MANIFEST -r <stage> -o <out>`
and/or a release .tar.gz compatible with packaging/freebsd/install.sh.

Options:
  --version VER    Package version (default: $VERSION or 0.1.0; leading 'v' stripped)
  --bin PATH       Path to compiled FreeBSD maiclock binary (required)
  --out DIR        Output directory (default: $OUT_DIR or <repo>/dist)
  --abi ABI        FreeBSD package ABI (default: `pkg config abi`)
  --arch ARCH      Architecture label for tarball/validation: amd64 or arm64
  --tarball        Also create maiclock-<version>-freebsd-<arch>.tar.gz
  --tarball-only   Only create the .tar.gz (skips `pkg create`)
  -h, --help       Show this help message
EOF
}

while [ $# -gt 0 ]; do
	case "$1" in
	--version)
		if [ $# -lt 2 ]; then
			echo "error: missing argument for --version" >&2
			exit 2
		fi
		VERSION="$2"
		shift 2
		;;
	--bin)
		if [ $# -lt 2 ]; then
			echo "error: missing argument for --bin" >&2
			exit 2
		fi
		BIN_PATH="$2"
		shift 2
		;;
	--out)
		if [ $# -lt 2 ]; then
			echo "error: missing argument for --out" >&2
			exit 2
		fi
		OUT_DIR="$2"
		shift 2
		;;
	--abi)
		if [ $# -lt 2 ]; then
			echo "error: missing argument for --abi" >&2
			exit 2
		fi
		ABI="$2"
		shift 2
		;;
	--arch)
		if [ $# -lt 2 ]; then
			echo "error: missing argument for --arch" >&2
			exit 2
		fi
		ARCH="$2"
		shift 2
		;;
	--tarball)
		BUILD_TARBALL=1
		shift
		;;
	--tarball-only)
		BUILD_PKG=0
		BUILD_TARBALL=1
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

if [ -z "$BIN_PATH" ]; then
	echo "error: --bin PATH is required" >&2
	usage >&2
	exit 2
fi
if [ ! -f "$BIN_PATH" ]; then
	echo "error: binary not found: $BIN_PATH" >&2
	exit 1
fi

if [ -n "$ARCH" ]; then
	case "$ARCH" in
	amd64 | arm64) ;;
	*)
		echo "error: unsupported FreeBSD arch '$ARCH' (expected amd64 or arm64)" >&2
		exit 2
		;;
	esac
fi

SHORT_VERSION="${VERSION#v}"
# FreeBSD pkg versions cannot contain '-' (reserved for name-version separator).
PKG_VERSION="$(printf '%s' "$SHORT_VERSION" | tr '-' '.')"

mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/maiclock-freebsd-pkg.XXXXXX")"
trap 'rm -rf "$TMP_DIR"' EXIT

if [ "$BUILD_TARBALL" -eq 1 ]; then
	TAR_ARCH="$ARCH"
	if [ -z "$TAR_ARCH" ]; then
		case "$(uname -m)" in
		amd64 | x86_64) TAR_ARCH="amd64" ;;
		arm64 | aarch64) TAR_ARCH="arm64" ;;
		*) TAR_ARCH="$(uname -m)" ;;
		esac
	fi
	TAR_NAME="maiclock-$SHORT_VERSION-freebsd-$TAR_ARCH"
	TAR_STAGE="$TMP_DIR/$TAR_NAME"
	mkdir -p "$TAR_STAGE"
	install -m 755 "$BIN_PATH" "$TAR_STAGE/maiclock"
	install -m 755 "$SCRIPT_DIR/install.sh" "$TAR_STAGE/install.sh"
	install -m 644 "$REPO_ROOT/packaging/linux/maiclock.desktop" "$TAR_STAGE/maiclock.desktop"
	install -m 644 "$REPO_ROOT/packaging/linux/maiclock.svg" "$TAR_STAGE/maiclock.svg"
	install -m 644 "$REPO_ROOT/assets/icons/tray.png" "$TAR_STAGE/maiclock-32.png"
	install -m 644 "$REPO_ROOT/packaging/macos/maiclock.png" "$TAR_STAGE/maiclock-512.png"
	install -m 644 "$REPO_ROOT/packaging/linux/io.maiclock.app.metainfo.xml" "$TAR_STAGE/io.maiclock.app.metainfo.xml"
	if [ -f "$REPO_ROOT/LICENSE" ]; then
		install -m 644 "$REPO_ROOT/LICENSE" "$TAR_STAGE/LICENSE"
	fi
	if [ -f "$SCRIPT_DIR/README.md" ]; then
		install -m 644 "$SCRIPT_DIR/README.md" "$TAR_STAGE/README.md"
	fi
	TAR_OUT="$OUT_DIR/$TAR_NAME.tar.gz"
	tar -C "$TMP_DIR" -czf "$TAR_OUT" "$TAR_NAME"
	echo "Built $TAR_OUT"
fi

if [ "$BUILD_PKG" -eq 0 ]; then
	exit 0
fi

if ! command -v pkg >/dev/null 2>&1; then
	echo "error: FreeBSD 'pkg' tool is required on PATH to build .pkg packages" >&2
	exit 1
fi

if [ -z "$ABI" ]; then
	ABI="$(pkg config abi)"
fi

STAGE="$TMP_DIR/stage"
PREFIX="/usr/local"
mkdir -p \
	"$STAGE$PREFIX/bin" \
	"$STAGE$PREFIX/share/applications" \
	"$STAGE$PREFIX/share/icons/hicolor/scalable/apps" \
	"$STAGE$PREFIX/share/icons/hicolor/32x32/apps" \
	"$STAGE$PREFIX/share/icons/hicolor/512x512/apps" \
	"$STAGE$PREFIX/share/metainfo" \
	"$STAGE$PREFIX/share/licenses/maiclock"

install -m 755 "$BIN_PATH" "$STAGE$PREFIX/bin/maiclock"
sed "s|^Exec=.*|Exec=$PREFIX/bin/maiclock|" \
	"$REPO_ROOT/packaging/linux/maiclock.desktop" >"$STAGE$PREFIX/share/applications/maiclock.desktop"
chmod 644 "$STAGE$PREFIX/share/applications/maiclock.desktop"
install -m 644 "$REPO_ROOT/packaging/linux/maiclock.svg" "$STAGE$PREFIX/share/icons/hicolor/scalable/apps/maiclock.svg"
install -m 644 "$REPO_ROOT/assets/icons/tray.png" "$STAGE$PREFIX/share/icons/hicolor/32x32/apps/maiclock.png"
install -m 644 "$REPO_ROOT/packaging/macos/maiclock.png" "$STAGE$PREFIX/share/icons/hicolor/512x512/apps/maiclock.png"
install -m 644 "$REPO_ROOT/packaging/linux/io.maiclock.app.metainfo.xml" "$STAGE$PREFIX/share/metainfo/io.maiclock.app.metainfo.xml"
if [ -f "$REPO_ROOT/LICENSE" ]; then
	install -m 644 "$REPO_ROOT/LICENSE" "$STAGE$PREFIX/share/licenses/maiclock/LICENSE"
fi

# Resolve installed origin and version for runtime deps when available.
dep_entry() {
	pkg_name="$1"
	fallback_origin="$2"
	origin="$(pkg query '%o' "$pkg_name" 2>/dev/null || true)"
	ver="$(pkg query '%v' "$pkg_name" 2>/dev/null || true)"
	if [ -z "$origin" ]; then
		origin="$fallback_origin"
	fi
	if [ -z "$ver" ]; then
		printf '    "%s": { "origin": "%s" }' "$pkg_name" "$origin"
	else
		printf '    "%s": { "origin": "%s", "version": "%s" }' "$pkg_name" "$origin" "$ver"
	fi
}

PLIST="$TMP_DIR/pkg-plist"
{
	echo "bin/maiclock"
	echo "share/applications/maiclock.desktop"
	echo "share/icons/hicolor/scalable/apps/maiclock.svg"
	echo "share/icons/hicolor/32x32/apps/maiclock.png"
	echo "share/icons/hicolor/512x512/apps/maiclock.png"
	echo "share/metainfo/io.maiclock.app.metainfo.xml"
	if [ -f "$STAGE$PREFIX/share/licenses/maiclock/LICENSE" ]; then
		echo "share/licenses/maiclock/LICENSE"
	fi
} >"$PLIST"

MANIFEST="$TMP_DIR/+MANIFEST"
{
	cat <<EOF
{
  "name": "maiclock",
  "origin": "deskutils/maiclock",
  "version": "$PKG_VERSION",
  "comment": "Lightweight multi-timer desktop clock",
  "maintainer": "noreply@maiclock.io",
  "www": "https://github.com/Abdullah-Hamad-Almousa/MAIClock",
  "abi": "$ABI",
  "prefix": "$PREFIX",
  "desc": "MAIClock (Model AI Clock) is a lightweight, offline desktop clock built with Go and Gio featuring concurrent countdown timers, stopwatches, alarms, and a world clock.",
  "categories": ["deskutils"],
  "deps": {
EOF
	dep_entry "libX11" "x11/libX11"; printf ',\n'
	dep_entry "libXcursor" "x11/libXcursor"; printf ',\n'
	dep_entry "libXfixes" "x11/libXfixes"; printf ',\n'
	dep_entry "libxkbcommon" "x11/libxkbcommon"; printf ',\n'
	dep_entry "wayland" "graphics/wayland"; printf ',\n'
	dep_entry "libglvnd" "graphics/libglvnd"; printf ',\n'
	dep_entry "mesa-libs" "graphics/mesa-libs"; printf '\n'
	cat <<'EOF'
  },
  "messages": [
    {
      "type": "install",
      "message": "Optional runtime dependencies for MAIClock:\n- Audio alerts (oto/v3): install pulseaudio or pipewire (or alsa-lib + alsa-plugins for ALSA-OSS).\n- Desktop notifications: install libnotify (notify-send) and run a notification daemon.\n- System tray (StatusNotifierItem): requires a running session D-Bus (dbus-launch / DBUS_SESSION_BUS_ADDRESS)."
    }
  ]
}
EOF
} >"$MANIFEST"

pkg create -M "$MANIFEST" -p "$PLIST" -r "$STAGE" -o "$OUT_DIR"
echo "Built FreeBSD package in $OUT_DIR (name=maiclock, version=$PKG_VERSION, abi=$ABI)"
