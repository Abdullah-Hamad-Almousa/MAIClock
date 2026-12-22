#!/usr/bin/env bash
set -euo pipefail

ARCH="${1:-}"
if [[ "$ARCH" != "arm64" && "$ARCH" != "riscv64" ]]; then
	echo "usage: $0 <arm64|riscv64>" >&2
	exit 2
fi

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SYSROOT="$ROOT_DIR/.cache/gio-sysroot-$ARCH"
TOOLS_DIR="$ROOT_DIR/.cache/tools"
ZIG_DIR="$TOOLS_DIR/zig"
ZIG_BIN="$ZIG_DIR/zig"
PORTS_CACHE="$ROOT_DIR/.cache/ubuntu-ports/$ARCH"
REQ_PKGS=(wayland-client wayland-cursor wayland-egl egl xkbcommon x11 xkbcommon-x11 x11-xcb xcursor xfixes)

case "$ARCH" in
arm64)
	DEB_TRIPLE="aarch64-linux-gnu"
	ZIG_TARGET="aarch64-linux-gnu.2.35"
	;;
riscv64)
	DEB_TRIPLE="riscv64-linux-gnu"
	ZIG_TARGET="riscv64-linux-gnu.2.35"
	;;
esac

# Ensure a host pkg-config/pkgconf binary exists before checking or building sysroots.
resolve_host_pkgconf() {
	if command -v pkg-config >/dev/null 2>&1; then
		command -v pkg-config
		return 0
	fi
	if [[ -x "$ROOT_DIR/.cache/gio-sysroot/usr/bin/pkgconf" ]]; then
		echo "$ROOT_DIR/.cache/gio-sysroot/usr/bin/pkgconf"
		return 0
	fi
	"$ROOT_DIR/scripts/ensure-gio-sysroot.sh" >/dev/null
	if [[ -x "$ROOT_DIR/.cache/gio-sysroot/usr/bin/pkgconf" ]]; then
		echo "$ROOT_DIR/.cache/gio-sysroot/usr/bin/pkgconf"
		return 0
	fi
	return 1
}

# Fast path: sysroot pkg-config, cc-wrap, cxx-wrap, and zig already exist and validate.
if [[ -x "$SYSROOT/bin/pkg-config" && -x "$SYSROOT/bin/cc-wrap" && -x "$SYSROOT/bin/cxx-wrap" && -x "$ZIG_BIN" ]]; then
	if "$SYSROOT/bin/pkg-config" --cflags --libs "${REQ_PKGS[@]}" >/dev/null 2>&1; then
		exit 0
	fi
fi

PKGCONF_BIN="$(resolve_host_pkgconf)"

# Step 1: Ensure Zig toolchain (used as zero-sudo cross C/C++ compiler for arm64 and riscv64).
if [[ ! -x "$ZIG_BIN" ]]; then
	mkdir -p "$ZIG_DIR"
	ZIG_URL="$(python3 - <<'PY'
import json, urllib.request
with urllib.request.urlopen("https://ziglang.org/download/index.json", timeout=20) as resp:
    data = json.load(resp)
for ver in ("0.15.2", "0.14.1", "0.16.0"):
    entry = data.get(ver, {}).get("x86_64-linux", {})
    if "tarball" in entry:
        print(entry["tarball"])
        raise SystemExit(0)
raise SystemExit("no suitable Zig x86_64-linux release found")
PY
)"
	echo "Downloading Zig toolchain: $ZIG_URL"
	TMP_ZIG="$(mktemp -d)"
	trap 'rm -rf "$TMP_ZIG"' EXIT
	curl -fSL --retry 3 "$ZIG_URL" -o "$TMP_ZIG/zig.tar.xz"
	tar -xJf "$TMP_ZIG/zig.tar.xz" -C "$ZIG_DIR" --strip-components=1
	rm -rf "$TMP_ZIG"
	trap - EXIT
	if [[ ! -x "$ZIG_BIN" ]]; then
		echo "error: zig binary missing after extraction at $ZIG_BIN" >&2
		exit 1
	fi
fi

# Step 2: Download and verify Ubuntu Noble 24.04 ports packages for Gio CGo headers/libs.
mkdir -p "$PORTS_CACHE" "$SYSROOT/bin"

python3 - "$ARCH" "$PORTS_CACHE" <<'PY'
import gzip
import hashlib
import os
import sys
import urllib.request

arch = sys.argv[1]
cache_dir = sys.argv[2]
base_url = "https://ports.ubuntu.com/ubuntu-ports"

needed_packages = [
    # -dev packages for Wayland, X11, XCB, XKB, EGL, GL/GLVND, Vulkan, FFI
    "libffi-dev",
    "libwayland-dev",
    "libxkbcommon-dev",
    "libxkbcommon-x11-dev",
    "libegl-dev",
    "libgles-dev",
    "libglvnd-dev",
    "libglvnd-core-dev",
    "libgl-dev",
    "libglx-dev",
    "libopengl-dev",
    "libvulkan-dev",
    "libx11-dev",
    "libx11-xcb-dev",
    "libxcb1-dev",
    "libxcb-xkb-dev",
    "libxau-dev",
    "libxdmcp-dev",
    "x11proto-dev",
    "xtrans-dev",
    "libpthread-stubs0-dev",
    "libxcursor-dev",
    "libxfixes-dev",
    "libxrender-dev",
    # Runtime shared objects so .so linker symlinks resolve to target-arch ELFs
    "libffi8",
    "libwayland-client0",
    "libwayland-cursor0",
    "libwayland-egl1",
    "libxkbcommon0",
    "libxkbcommon-x11-0",
    "libegl1",
    "libglvnd0",
    "libx11-6",
    "libx11-xcb1",
    "libxcb1",
    "libxcb-xkb1",
    "libxau6",
    "libxdmcp6",
    "libxcursor1",
    "libxfixes3",
    "libxrender1",
    "libbsd0",
    "libmd0",
]

def fetch(url, dest):
    tmp = dest + ".part"
    req = urllib.request.Request(url, headers={"User-Agent": "maiclock-cross-bootstrap/1.0"})
    with urllib.request.urlopen(req, timeout=60) as resp, open(tmp, "wb") as out:
        while True:
            chunk = resp.read(65536)
            if not chunk:
                break
            out.write(chunk)
    os.replace(tmp, dest)

def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()

index = {}
for suite in ("noble", "noble-updates"):
    for comp in ("main", "universe"):
        idx_path = os.path.join(cache_dir, f"{suite}-{comp}-Packages.gz")
        if not os.path.exists(idx_path):
            idx_url = f"{base_url}/dists/{suite}/{comp}/binary-{arch}/Packages.gz"
            fetch(idx_url, idx_path)
        with gzip.open(idx_path, "rt", encoding="utf-8", errors="replace") as f:
            cur = {}
            for line in f:
                line = line.rstrip("\n")
                if not line:
                    pkg = cur.get("Package")
                    if pkg and "Filename" in cur and "SHA256" in cur:
                        index[pkg] = (cur["Filename"], cur["SHA256"])
                    cur = {}
                    continue
                if line[0] in (" ", "\t"):
                    continue
                if ":" in line:
                    k, v = line.split(":", 1)
                    if k in ("Package", "Filename", "SHA256"):
                        cur[k] = v.strip()
            if cur.get("Package") and "Filename" in cur and "SHA256" in cur:
                index[cur["Package"]] = (cur["Filename"], cur["SHA256"])

missing = [p for p in needed_packages if p not in index]
if missing:
    raise SystemExit(f"missing Ubuntu Noble {arch} packages in ports index: {missing}")

debs_dir = os.path.join(cache_dir, "debs")
os.makedirs(debs_dir, exist_ok=True)
list_path = os.path.join(cache_dir, "deb-list.txt")
paths = []

for pkg in needed_packages:
    rel_url, want_sha = index[pkg]
    deb_name = os.path.basename(rel_url)
    deb_path = os.path.join(debs_dir, deb_name)
    if not (os.path.exists(deb_path) and sha256_file(deb_path) == want_sha):
        print(f"Fetching {pkg} ({arch}): {deb_name}")
        fetch(f"{base_url}/{rel_url}", deb_path)
        got_sha = sha256_file(deb_path)
        if got_sha != want_sha:
            os.remove(deb_path)
            raise SystemExit(f"SHA256 mismatch for {deb_name}: got {got_sha}, want {want_sha}")
    paths.append(deb_path)

with open(list_path, "w", encoding="utf-8") as f:
    for p in paths:
        f.write(p + "\n")
PY

while IFS= read -r deb; do
	[[ -n "$deb" ]] || continue
	dpkg-deb -x "$deb" "$SYSROOT"
done <"$PORTS_CACHE/deb-list.txt"

LIBDIR="$SYSROOT/usr/lib/$DEB_TRIPLE"
PCDIR="$LIBDIR/pkgconfig"

# Step 3: Rewrite prefix=/usr in unpacked .pc files so pkg-config resolves inside $SYSROOT.
for pcdir in "$PCDIR" "$SYSROOT/usr/share/pkgconfig"; do
	if [[ -d "$pcdir" ]]; then
		for pc in "$pcdir"/*.pc; do
			[[ -f "$pc" ]] || continue
			sed -i -E "s|^prefix=/usr/?$|prefix=$SYSROOT/usr|g" "$pc"
		done
	fi
done

# Step 4: Repoint any dangling absolute/relative .so symlinks to the unpacked target-arch libs.
for dir in "$LIBDIR" "$SYSROOT/lib/$DEB_TRIPLE"; do
	[[ -d "$dir" ]] || continue
	for link in "$dir"/*.so "$dir"/*.so.*; do
		[[ -L "$link" ]] || continue
		if [[ ! -e "$link" ]]; then
			target="$(readlink "$link")"
			base="$(basename "$target")"
			if [[ -e "$LIBDIR/$base" ]]; then
				ln -sf "$LIBDIR/$base" "$link"
			elif [[ -e "$SYSROOT/lib/$DEB_TRIPLE/$base" ]]; then
				ln -sf "$SYSROOT/lib/$DEB_TRIPLE/$base" "$link"
			fi
		fi
	done
done

# Step 5: Write isolated pkg-config, cc-wrap, and cxx-wrap scripts.
HOST_SYSROOT_LIBDIR="$ROOT_DIR/.cache/gio-sysroot/usr/lib/x86_64-linux-gnu"
cat >"$SYSROOT/bin/pkg-config" <<EOF
#!/usr/bin/env bash
export LD_LIBRARY_PATH="$HOST_SYSROOT_LIBDIR:\${LD_LIBRARY_PATH:-}"
export PKG_CONFIG_LIBDIR="$PCDIR:$SYSROOT/usr/share/pkgconfig"
export PKG_CONFIG_PATH="\$PKG_CONFIG_LIBDIR"
unset PKG_CONFIG_SYSROOT_DIR
exec "$PKGCONF_BIN" "\$@"
EOF
chmod 0755 "$SYSROOT/bin/pkg-config"

cat >"$SYSROOT/bin/cc-wrap" <<EOF
#!/usr/bin/env bash
set -euo pipefail
export ZIG_GLOBAL_CACHE_DIR="$ROOT_DIR/.cache/zig-cache"
export ZIG_LOCAL_CACHE_DIR="$ROOT_DIR/.cache/zig-cache"
is_compile=0
for arg in "\$@"; do
	case "\$arg" in
	-c|-S|-E|-M|-MM)
		is_compile=1
		break
		;;
	esac
done
if [[ "\$is_compile" -eq 1 ]]; then
	exec "$ZIG_BIN" cc -target "$ZIG_TARGET" -fno-sanitize=undefined -Wno-unused-command-line-argument -isystem "$SYSROOT/usr/include/$DEB_TRIPLE" "\$@"
else
	exec "$ZIG_BIN" cc -target "$ZIG_TARGET" -fno-sanitize=undefined -Wno-unused-command-line-argument -isystem "$SYSROOT/usr/include/$DEB_TRIPLE" -Wl,--allow-shlib-undefined "\$@"
fi
EOF
chmod 0755 "$SYSROOT/bin/cc-wrap"

cat >"$SYSROOT/bin/cxx-wrap" <<EOF
#!/usr/bin/env bash
set -euo pipefail
export ZIG_GLOBAL_CACHE_DIR="$ROOT_DIR/.cache/zig-cache"
export ZIG_LOCAL_CACHE_DIR="$ROOT_DIR/.cache/zig-cache"
is_compile=0
for arg in "\$@"; do
	case "\$arg" in
	-c|-S|-E|-M|-MM)
		is_compile=1
		break
		;;
	esac
done
if [[ "\$is_compile" -eq 1 ]]; then
	exec "$ZIG_BIN" c++ -target "$ZIG_TARGET" -fno-sanitize=undefined -Wno-unused-command-line-argument -isystem "$SYSROOT/usr/include/$DEB_TRIPLE" "\$@"
else
	exec "$ZIG_BIN" c++ -target "$ZIG_TARGET" -fno-sanitize=undefined -Wno-unused-command-line-argument -isystem "$SYSROOT/usr/include/$DEB_TRIPLE" -Wl,--allow-shlib-undefined "\$@"
fi
EOF
chmod 0755 "$SYSROOT/bin/cxx-wrap"

"$SYSROOT/bin/pkg-config" --cflags --libs "${REQ_PKGS[@]}" >/dev/null
echo "Prepared linux/$ARCH Gio cross-compilation sysroot at $SYSROOT"
