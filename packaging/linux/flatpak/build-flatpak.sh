#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../../.." && pwd)"

BIN_PATH=""
ARCH=""
VERSION="0.2.0"
OUT_FILE=""

usage() {
	cat <<'EOF'
Usage: build-flatpak.sh --bin PATH --arch <x86_64|aarch64|riscv64> --version VER --out FILE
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
	echo "error: unsupported Flatpak arch '$ARCH' (expected x86_64, aarch64, or riscv64)" >&2
	exit 2
	;;
esac

if ! command -v flatpak >/dev/null 2>&1; then
	echo "error: flatpak CLI is required on PATH" >&2
	exit 1
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

BUILDDIR="$TMP_DIR/build"
REPO_DIR="$TMP_DIR/repo"
mkdir -p \
	"$BUILDDIR/files/bin" \
	"$BUILDDIR/files/share/applications" \
	"$BUILDDIR/files/share/icons/hicolor/scalable/apps" \
	"$BUILDDIR/files/share/icons/hicolor/512x512/apps" \
	"$BUILDDIR/files/share/icons/hicolor/32x32/apps" \
	"$BUILDDIR/files/share/metainfo" \
	"$BUILDDIR/files/share/doc/maiclock"

cat >"$BUILDDIR/metadata" <<EOF
[Application]
name=io.maiclock.app
runtime=org.freedesktop.Platform/$ARCH/25.08
sdk=org.freedesktop.Sdk/$ARCH/25.08
command=maiclock
EOF

install -Dm755 "$BIN_PATH" "$BUILDDIR/files/bin/maiclock"
install -Dm644 "$SCRIPT_DIR/io.maiclock.app.desktop" "$BUILDDIR/files/share/applications/io.maiclock.app.desktop"
install -Dm644 "$REPO_ROOT/packaging/linux/maiclock.svg" "$BUILDDIR/files/share/icons/hicolor/scalable/apps/io.maiclock.app.svg"
install -Dm644 "$REPO_ROOT/packaging/macos/maiclock.png" "$BUILDDIR/files/share/icons/hicolor/512x512/apps/io.maiclock.app.png"
install -Dm644 "$REPO_ROOT/assets/icons/tray.png" "$BUILDDIR/files/share/icons/hicolor/32x32/apps/io.maiclock.app.png"
sed 's|<launchable type="desktop-id">maiclock.desktop</launchable>|<launchable type="desktop-id">io.maiclock.app.desktop</launchable>|' \
	"$REPO_ROOT/packaging/linux/io.maiclock.app.metainfo.xml" >"$BUILDDIR/files/share/metainfo/io.maiclock.app.metainfo.xml"
chmod 0644 "$BUILDDIR/files/share/metainfo/io.maiclock.app.metainfo.xml"
install -Dm644 "$REPO_ROOT/README.md" "$BUILDDIR/files/share/doc/maiclock/README.md"

flatpak build-finish "$BUILDDIR" \
	--command=maiclock \
	--share=ipc \
	--socket=fallback-x11 \
	--socket=wayland \
	--device=dri \
	--socket=pulseaudio \
	--talk-name=org.freedesktop.Notifications \
	--talk-name=org.kde.StatusNotifierWatcher

flatpak build-export --arch="$ARCH" "$REPO_DIR" "$BUILDDIR" stable

mkdir -p "$(dirname "$OUT_FILE")"
OUT_TMP="$TMP_DIR/out.flatpak"
flatpak build-bundle \
	--arch="$ARCH" \
	--runtime-repo=https://flathub.org/repo/flathub.flatpakrepo \
	"$REPO_DIR" \
	"$OUT_TMP" \
	io.maiclock.app \
	stable
mv -f "$OUT_TMP" "$OUT_FILE"
