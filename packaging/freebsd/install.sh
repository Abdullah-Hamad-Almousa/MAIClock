#!/bin/sh
set -eu

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

# Support both repository layout (packaging/freebsd/install.sh) and extracted
# release tarball layout (assets alongside install.sh).
if [ -f "$SCRIPT_DIR/../linux/maiclock.desktop" ]; then
	REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
	DESKTOP_SRC="$REPO_ROOT/packaging/linux/maiclock.desktop"
	SVG_SRC="$REPO_ROOT/packaging/linux/maiclock.svg"
	ICON_32_SRC="$REPO_ROOT/assets/icons/tray.png"
	ICON_512_SRC="$REPO_ROOT/packaging/macos/maiclock.png"
	METAINFO_SRC="$REPO_ROOT/packaging/linux/io.maiclock.app.metainfo.xml"
	LICENSE_SRC="$REPO_ROOT/LICENSE"
	DEFAULT_BIN="$REPO_ROOT/bin/maiclock"
elif [ -f "$SCRIPT_DIR/maiclock.desktop" ]; then
	DESKTOP_SRC="$SCRIPT_DIR/maiclock.desktop"
	SVG_SRC="$SCRIPT_DIR/maiclock.svg"
	ICON_32_SRC="$SCRIPT_DIR/maiclock-32.png"
	if [ ! -f "$ICON_32_SRC" ] && [ -f "$SCRIPT_DIR/tray.png" ]; then
		ICON_32_SRC="$SCRIPT_DIR/tray.png"
	fi
	ICON_512_SRC="$SCRIPT_DIR/maiclock-512.png"
	if [ ! -f "$ICON_512_SRC" ] && [ -f "$SCRIPT_DIR/maiclock.png" ]; then
		ICON_512_SRC="$SCRIPT_DIR/maiclock.png"
	fi
	METAINFO_SRC="$SCRIPT_DIR/io.maiclock.app.metainfo.xml"
	LICENSE_SRC="$SCRIPT_DIR/LICENSE"
	DEFAULT_BIN="$SCRIPT_DIR/maiclock"
else
	DESKTOP_SRC=""
	SVG_SRC=""
	ICON_32_SRC=""
	ICON_512_SRC=""
	METAINFO_SRC=""
	LICENSE_SRC=""
	DEFAULT_BIN="$SCRIPT_DIR/maiclock"
fi

PREFIX="${PREFIX:-/usr/local}"
BIN_SRC="${BIN_SRC:-$DEFAULT_BIN}"
ACTION="install"

usage() {
	cat <<'EOF'
Usage: install.sh [--prefix DIR] [--bin PATH] [--uninstall]

Options:
  --prefix DIR   Install prefix (default: /usr/local; never /usr on FreeBSD)
  --bin PATH     Path to compiled maiclock binary
  --uninstall    Remove installed binary, .desktop entry, icons, metainfo, and license
  -h, --help     Show this help message
EOF
}

while [ $# -gt 0 ]; do
	case "$1" in
	--prefix)
		if [ $# -lt 2 ]; then
			echo "error: missing argument for --prefix" >&2
			exit 2
		fi
		PREFIX="$2"
		shift 2
		;;
	--bin)
		if [ $# -lt 2 ]; then
			echo "error: missing argument for --bin" >&2
			exit 2
		fi
		BIN_SRC="$2"
		shift 2
		;;
	--uninstall)
		ACTION="uninstall"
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

BINDIR="$PREFIX/bin"
APPDIR="$PREFIX/share/applications"
ICON_SCALABLE_DIR="$PREFIX/share/icons/hicolor/scalable/apps"
ICON_32_DIR="$PREFIX/share/icons/hicolor/32x32/apps"
ICON_512_DIR="$PREFIX/share/icons/hicolor/512x512/apps"
METAINFO_DIR="$PREFIX/share/metainfo"
LICENSE_DIR="$PREFIX/share/licenses/maiclock"

if [ "$ACTION" = "uninstall" ]; then
	rm -f \
		"$BINDIR/maiclock" \
		"$APPDIR/maiclock.desktop" \
		"$ICON_SCALABLE_DIR/maiclock.svg" \
		"$ICON_32_DIR/maiclock.png" \
		"$ICON_512_DIR/maiclock.png" \
		"$METAINFO_DIR/io.maiclock.app.metainfo.xml" \
		"$LICENSE_DIR/LICENSE"
	rmdir "$LICENSE_DIR" 2>/dev/null || true
	if command -v update-desktop-database >/dev/null 2>&1; then
		update-desktop-database "$APPDIR" >/dev/null 2>&1 || true
	fi
	if command -v gtk-update-icon-cache >/dev/null 2>&1; then
		gtk-update-icon-cache -q -t "$PREFIX/share/icons/hicolor" >/dev/null 2>&1 || true
	fi
	echo "Removed MAIClock from $PREFIX"
	exit 0
fi

if [ ! -x "$BIN_SRC" ]; then
	echo "error: executable not found at $BIN_SRC" >&2
	exit 1
fi
if [ -z "$DESKTOP_SRC" ] || [ ! -f "$DESKTOP_SRC" ]; then
	echo "error: desktop file not found relative to $SCRIPT_DIR" >&2
	exit 1
fi
if [ ! -f "$SVG_SRC" ]; then
	echo "error: SVG icon not found: $SVG_SRC" >&2
	exit 1
fi
if [ ! -f "$ICON_32_SRC" ]; then
	echo "error: 32x32 tray icon not found: $ICON_32_SRC" >&2
	exit 1
fi
if [ ! -f "$METAINFO_SRC" ]; then
	echo "error: AppStream metainfo not found: $METAINFO_SRC" >&2
	exit 1
fi

mkdir -p \
	"$BINDIR" \
	"$APPDIR" \
	"$ICON_SCALABLE_DIR" \
	"$ICON_32_DIR" \
	"$METAINFO_DIR"

install -m 755 "$BIN_SRC" "$BINDIR/maiclock"
install -m 644 "$SVG_SRC" "$ICON_SCALABLE_DIR/maiclock.svg"
install -m 644 "$ICON_32_SRC" "$ICON_32_DIR/maiclock.png"
if [ -n "$ICON_512_SRC" ] && [ -f "$ICON_512_SRC" ]; then
	mkdir -p "$ICON_512_DIR"
	install -m 644 "$ICON_512_SRC" "$ICON_512_DIR/maiclock.png"
fi
install -m 644 "$METAINFO_SRC" "$METAINFO_DIR/io.maiclock.app.metainfo.xml"
if [ -n "$LICENSE_SRC" ] && [ -f "$LICENSE_SRC" ]; then
	mkdir -p "$LICENSE_DIR"
	install -m 644 "$LICENSE_SRC" "$LICENSE_DIR/LICENSE"
fi

# Rewrite Exec= to the installed binary path so launchers work even when
# a custom --prefix bin directory is not in the graphical session PATH.
EXEC_ESC="$(printf '%s\n' "$BINDIR/maiclock" | sed 's/[&|\\]/\\&/g')"
sed "s|^Exec=.*|Exec=$EXEC_ESC|" "$DESKTOP_SRC" >"$APPDIR/maiclock.desktop"
chmod 644 "$APPDIR/maiclock.desktop"

if command -v desktop-file-validate >/dev/null 2>&1; then
	desktop-file-validate "$APPDIR/maiclock.desktop"
fi
if command -v update-desktop-database >/dev/null 2>&1; then
	update-desktop-database "$APPDIR" >/dev/null 2>&1 || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
	gtk-update-icon-cache -q -t "$PREFIX/share/icons/hicolor" >/dev/null 2>&1 || true
fi

echo "Installed MAIClock to $PREFIX"
