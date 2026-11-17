#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"

PREFIX="${PREFIX:-$HOME/.local}"
BIN_SRC="${BIN_SRC:-$REPO_ROOT/bin/maiclock}"
ACTION="install"

usage() {
	cat <<'EOF'
Usage: install.sh [--prefix DIR] [--bin PATH] [--uninstall]

Options:
  --prefix DIR   Install prefix (default: $HOME/.local; use /usr/local with sudo for system-wide)
  --bin PATH     Path to compiled maiclock binary (default: <repo>/bin/maiclock)
  --uninstall    Remove installed binary, .desktop entry, and icons from PREFIX
EOF
}

while [[ $# -gt 0 ]]; do
	case "$1" in
	--prefix)
		PREFIX="${2:?missing argument for --prefix}"
		shift 2
		;;
	--bin)
		BIN_SRC="${2:?missing argument for --bin}"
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

if [[ "$ACTION" == "uninstall" ]]; then
	rm -f \
		"$BINDIR/maiclock" \
		"$APPDIR/maiclock.desktop" \
		"$ICON_SCALABLE_DIR/maiclock.svg" \
		"$ICON_32_DIR/maiclock.png"
	if command -v update-desktop-database >/dev/null 2>&1; then
		update-desktop-database "$APPDIR" >/dev/null 2>&1 || true
	fi
	if command -v gtk-update-icon-cache >/dev/null 2>&1; then
		gtk-update-icon-cache -q -t "$PREFIX/share/icons/hicolor" >/dev/null 2>&1 || true
	fi
	echo "Removed MAIClock from $PREFIX"
	exit 0
fi

if [[ ! -x "$BIN_SRC" ]]; then
	echo "error: executable not found at $BIN_SRC (build it first with: make release)" >&2
	exit 1
fi

install -Dm755 "$BIN_SRC" "$BINDIR/maiclock"
install -Dm644 "$SCRIPT_DIR/maiclock.svg" "$ICON_SCALABLE_DIR/maiclock.svg"
install -Dm644 "$REPO_ROOT/assets/icons/tray.png" "$ICON_32_DIR/maiclock.png"

mkdir -p "$APPDIR"
# Use the installed binary path in Exec= so desktop launchers find maiclock even
# when $HOME/.local/bin is not in the graphical session PATH.
EXEC_ESC="$(printf '%s\n' "$BINDIR/maiclock" | sed 's/[&|\\]/\\&/g')"
sed "s|^Exec=.*|Exec=$EXEC_ESC|" "$SCRIPT_DIR/maiclock.desktop" >"$APPDIR/maiclock.desktop"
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
