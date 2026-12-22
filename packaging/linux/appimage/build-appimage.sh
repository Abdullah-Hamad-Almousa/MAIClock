#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../../.." && pwd)"

BIN_PATH=""
ARCH=""
VERSION="0.1.0"
OUT_FILE=""
RUNTIME_BIN="${APPIMAGE_RUNTIME:-}"

usage() {
	cat <<'EOF'
Usage: build-appimage.sh --bin PATH --arch <x86_64|aarch64|riscv64> --version VER --out FILE [--runtime PATH]

Options:
  --bin PATH       Path to compiled maiclock binary (required)
  --arch ARCH      Target arch: x86_64, aarch64, or riscv64 (required)
  --version VER    Package version (default: 0.1.0)
  --out FILE       Output .AppImage path (required)
  --runtime PATH   Path to AppImage runtime binary (or set APPIMAGE_RUNTIME env var)
EOF
}

while [[ $# -gt 0 ]]; do
	case "$1" in
	--bin)
		BIN_PATH="${2:?missing --bin}"
		shift 2
		;;
	--arch)
		ARCH="${2:?missing --arch}"
		shift 2
		;;
	--version)
		VERSION="${2:?missing --version}"
		shift 2
		;;
	--out)
		OUT_FILE="${2:?missing --out}"
		shift 2
		;;
	--runtime)
		RUNTIME_BIN="${2:?missing --runtime}"
		shift 2
		;;
	-h|--help)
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

if [[ -z "$BIN_PATH" || -z "$ARCH" || -z "$OUT_FILE" ]]; then
	usage >&2
	exit 2
fi
if [[ ! -f "$BIN_PATH" ]]; then
	echo "error: binary not found: $BIN_PATH" >&2
	exit 1
fi

case "$ARCH" in
x86_64|aarch64|riscv64) ;;
*)
	echo "error: unsupported AppImage arch '$ARCH' (expected x86_64, aarch64, or riscv64)" >&2
	exit 2
	;;
esac

if ! command -v mksquashfs >/dev/null 2>&1; then
	echo "error: mksquashfs is required on PATH" >&2
	exit 1
fi

if [[ -z "$RUNTIME_BIN" ]]; then
	echo "error: AppImage runtime not specified (pass --runtime PATH or set APPIMAGE_RUNTIME)" >&2
	exit 1
fi
if [[ ! -s "$RUNTIME_BIN" ]]; then
	echo "error: AppImage runtime not found or empty: $RUNTIME_BIN" >&2
	exit 1
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

APPDIR="$TMP_DIR/MAIClock.AppDir"
mkdir -p \
	"$APPDIR/usr/bin" \
	"$APPDIR/usr/share/applications" \
	"$APPDIR/usr/share/icons/hicolor/scalable/apps" \
	"$APPDIR/usr/share/icons/hicolor/512x512/apps" \
	"$APPDIR/usr/share/icons/hicolor/32x32/apps" \
	"$APPDIR/usr/share/metainfo" \
	"$APPDIR/usr/share/doc/maiclock"

install -Dm755 "$BIN_PATH" "$APPDIR/usr/bin/maiclock"
install -Dm644 "$REPO_ROOT/packaging/linux/maiclock.desktop" "$APPDIR/maiclock.desktop"
install -Dm644 "$REPO_ROOT/packaging/linux/maiclock.desktop" "$APPDIR/usr/share/applications/maiclock.desktop"
install -Dm644 "$REPO_ROOT/packaging/linux/maiclock.svg" "$APPDIR/maiclock.svg"
install -Dm644 "$REPO_ROOT/packaging/linux/maiclock.svg" "$APPDIR/usr/share/icons/hicolor/scalable/apps/maiclock.svg"
install -Dm644 "$REPO_ROOT/packaging/macos/maiclock.png" "$APPDIR/maiclock.png"
install -Dm644 "$REPO_ROOT/packaging/macos/maiclock.png" "$APPDIR/.DirIcon"
install -Dm644 "$REPO_ROOT/packaging/macos/maiclock.png" "$APPDIR/usr/share/icons/hicolor/512x512/apps/maiclock.png"
install -Dm644 "$REPO_ROOT/assets/icons/tray.png" "$APPDIR/usr/share/icons/hicolor/32x32/apps/maiclock.png"
install -Dm644 "$REPO_ROOT/packaging/linux/io.maiclock.app.metainfo.xml" "$APPDIR/usr/share/metainfo/io.maiclock.app.metainfo.xml"
install -Dm644 "$REPO_ROOT/README.md" "$APPDIR/usr/share/doc/maiclock/README.md"

cat >"$APPDIR/AppRun" <<'EOF'
#!/bin/sh
set -eu
HERE="$(dirname "$(readlink -f "$0")")"
export PATH="$HERE/usr/bin${PATH:+:$PATH}"
export XDG_DATA_DIRS="$HERE/usr/share${XDG_DATA_DIRS:+:$XDG_DATA_DIRS}"
exec "$HERE/usr/bin/maiclock" "$@"
EOF
chmod 0755 "$APPDIR/AppRun"

SQUASHFS="$TMP_DIR/appdir.squashfs"
mksquashfs "$APPDIR" "$SQUASHFS" -root-owned -noappend -comp gzip -quiet

mkdir -p "$(dirname "$OUT_FILE")"
OUT_TMP="$TMP_DIR/out.AppImage"
cat "$RUNTIME_BIN" "$SQUASHFS" >"$OUT_TMP"
chmod 0755 "$OUT_TMP"
mv -f "$OUT_TMP" "$OUT_FILE"
