#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TOOLS_DIR="$ROOT_DIR/.cache/tools"
TOOLS_BIN="$TOOLS_DIR/bin"
APPIMAGE_DIR="$TOOLS_DIR/appimage"
NSIS_DIR="$TOOLS_DIR/nsis"

WANT_NFPM=0
WANT_WINRES=0
WANT_NSIS=0
WANT_APPIMAGE=0

if [[ $# -eq 0 ]]; then
	WANT_NFPM=1
	WANT_WINRES=1
	WANT_NSIS=1
	WANT_APPIMAGE=1
else
	for arg in "$@"; do
		case "$arg" in
		--all)
			WANT_NFPM=1
			WANT_WINRES=1
			WANT_NSIS=1
			WANT_APPIMAGE=1
			;;
		--nfpm)
			WANT_NFPM=1
			;;
		--winres)
			WANT_WINRES=1
			;;
		--nsis)
			WANT_NSIS=1
			;;
		--appimage)
			WANT_APPIMAGE=1
			;;
		-h|--help)
			cat <<'EOF'
Usage: ensure-packaging-tools.sh [--all|--nfpm|--winres|--nsis|--appimage]
Downloads and caches packaging tools under .cache/tools/ without sudo.
EOF
			exit 0
			;;
		*)
			echo "error: unknown option $arg" >&2
			exit 2
			;;
		esac
	done
fi

resolve_go() {
	if [[ -n "${GO:-}" && -x "${GO}" ]]; then
		echo "$GO"
		return 0
	fi
	if command -v go >/dev/null 2>&1; then
		command -v go
		return 0
	fi
	if [[ -x "$HOME/sdk/go1.27.4/bin/go" ]]; then
		echo "$HOME/sdk/go1.27.4/bin/go"
		return 0
	fi
	echo "error: go binary not found (set GO=/path/to/go)" >&2
	return 1
}

mkdir -p "$TOOLS_BIN" "$APPIMAGE_DIR"

if [[ "$WANT_NFPM" -eq 1 && ! -x "$TOOLS_BIN/nfpm" ]]; then
	GO_BIN="$(resolve_go)"
	echo "Installing nfpm v2.49.0 into $TOOLS_BIN..."
	GOBIN="$TOOLS_BIN" "$GO_BIN" install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.0
fi

if [[ "$WANT_WINRES" -eq 1 && ! -x "$TOOLS_BIN/go-winres" ]]; then
	GO_BIN="$(resolve_go)"
	echo "Installing go-winres v0.3.3 into $TOOLS_BIN..."
	GOBIN="$TOOLS_BIN" "$GO_BIN" install github.com/tc-hib/go-winres@v0.3.3
fi

if [[ "$WANT_NSIS" -eq 1 && ! -x "$TOOLS_BIN/makensis" ]]; then
	if command -v makensis >/dev/null 2>&1; then
		cat >"$TOOLS_BIN/makensis" <<EOF
#!/usr/bin/env bash
exec "$(command -v makensis)" "\$@"
EOF
		chmod 0755 "$TOOLS_BIN/makensis"
	else
		echo "Bootstrapping makensis into $NSIS_DIR (no sudo)..."
		mkdir -p "$NSIS_DIR/debs" "$NSIS_DIR/root"
		(cd "$NSIS_DIR/debs" && apt-get download nsis nsis-common >/dev/null)
		for deb in "$NSIS_DIR/debs"/*.deb; do
			dpkg-deb -x "$deb" "$NSIS_DIR/root"
		done
		cat >"$TOOLS_BIN/makensis" <<EOF
#!/usr/bin/env bash
export NSISDIR="$NSIS_DIR/root/usr/share/nsis"
exec "$NSIS_DIR/root/usr/bin/makensis" -NOCONFIG "\$@"
EOF
		chmod 0755 "$TOOLS_BIN/makensis"
	fi
	"$TOOLS_BIN/makensis" -VERSION >/dev/null
fi

download_runtime() {
	local name="$1"
	local url="$2"
	local expected_re="$3"
	local dest="$APPIMAGE_DIR/$name"

	if [[ -s "$dest" ]]; then
		local desc
		desc="$(file -b "$dest")"
		if [[ "$desc" =~ $expected_re ]]; then
			return 0
		fi
		rm -f "$dest"
	fi

	echo "Downloading AppImage runtime: $name"
	local tmp="${dest}.part"
	curl -fSL --retry 3 "$url" -o "$tmp"
	chmod 0755 "$tmp"
	local desc
	desc="$(file -b "$tmp")"
	if [[ ! "$desc" =~ $expected_re ]]; then
		rm -f "$tmp"
		echo "error: downloaded $name has unexpected file type: $desc" >&2
		exit 1
	fi
	mv -f "$tmp" "$dest"
}

if [[ "$WANT_APPIMAGE" -eq 1 ]]; then
	download_runtime \
		"runtime-x86_64" \
		"https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-x86_64" \
		"ELF.*x86-64"
	download_runtime \
		"runtime-aarch64" \
		"https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-aarch64" \
		"ELF.*(AArch64|aarch64)"
	download_runtime \
		"runtime-riscv64" \
		"https://github.com/VHSgunzo/uruntime/releases/download/v0.8.5/uruntime-appimage-squashfs-lite-riscv64" \
		"ELF.*RISC-V"
fi
