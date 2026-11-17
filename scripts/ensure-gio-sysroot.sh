#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SYSROOT="$ROOT_DIR/.cache/gio-sysroot"
REQ_PKGS=(wayland-client wayland-cursor wayland-egl egl xkbcommon x11 xkbcommon-x11 x11-xcb xcursor xfixes)

# Fast path: system pkg-config already has all required Gio packages.
if command -v pkg-config >/dev/null 2>&1; then
	if pkg-config --cflags --libs "${REQ_PKGS[@]}" >/dev/null 2>&1; then
		exit 0
	fi
fi

# Fast path: workspace sysroot wrapper already works.
if [ -x "$SYSROOT/bin/pkg-config" ]; then
	if "$SYSROOT/bin/pkg-config" --cflags --libs "${REQ_PKGS[@]}" >/dev/null 2>&1; then
		exit 0
	fi
fi

if [ ! -d /var/cache/apt/archives ]; then
	echo "error: pkg-config dev packages missing and /var/cache/apt/archives not found" >&2
	exit 1
fi

mkdir -p "$SYSROOT/bin"

DEBS=(
	"pkgconf-bin_*.deb"
	"libpkgconf3_*.deb"
	"libffi-dev_*.deb"
	"libwayland-dev_*.deb"
	"libxkbcommon-dev_*.deb"
	"libegl-dev_*.deb"
	"libgles-dev_*.deb"
	"libglvnd-dev_*.deb"
	"libglvnd-core-dev_*.deb"
	"libgl-dev_*.deb"
	"libglx-dev_*.deb"
	"libopengl-dev_*.deb"
	"libvulkan-dev_*.deb"
	"libx11-dev_*.deb"
	"libxcb1-dev_*.deb"
	"libxau-dev_*.deb"
	"libxdmcp-dev_*.deb"
	"x11proto-dev_*.deb"
	"xtrans-dev_*.deb"
	"libpthread-stubs0-dev_*.deb"
	"libxcursor-dev_*.deb"
	"libxfixes-dev_*.deb"
	"libxrender-dev_*.deb"
)

shopt -s nullglob
for pat in "${DEBS[@]}"; do
	matches=(/var/cache/apt/archives/$pat)
	if [ "${#matches[@]}" -eq 0 ]; then
		echo "error: cached deb matching $pat not found in /var/cache/apt/archives" >&2
		exit 1
	fi
	# Pick the newest version if multiple exist in cache.
	deb="${matches[-1]}"
	dpkg-deb -x "$deb" "$SYSROOT"
done
shopt -u nullglob

# Rewrite prefix=/usr -> prefix=$SYSROOT/usr in unpacked .pc files so
# pkg-config emits -I$SYSROOT/usr/include and -L$SYSROOT/usr/lib/... flags.
for pcdir in "$SYSROOT/usr/lib/x86_64-linux-gnu/pkgconfig" "$SYSROOT/usr/share/pkgconfig"; do
	if [ -d "$pcdir" ]; then
		for pc in "$pcdir"/*.pc; do
			[ -f "$pc" ] || continue
			sed -i "s|^prefix=/usr$|prefix=$SYSROOT/usr|g" "$pc"
		done
	fi
done

LIBDIR="$SYSROOT/usr/lib/x86_64-linux-gnu"
PCDIR="$LIBDIR/pkgconfig"
INCDIR="$SYSROOT/usr/include"

# Repoint broken relative/dangling .so symlinks from unpacked -dev packages to the
# actual runtime shared objects installed in /lib/x86_64-linux-gnu/.
for link in "$LIBDIR"/*.so; do
	[ -L "$link" ] || continue
	if [ ! -e "$link" ]; then
		target="$(readlink "$link")"
		base="$(basename "$target")"
		if [ -e "/lib/x86_64-linux-gnu/$base" ]; then
			ln -sf "/lib/x86_64-linux-gnu/$base" "$link"
		elif [ -e "/usr/lib/x86_64-linux-gnu/$base" ]; then
			ln -sf "/usr/lib/x86_64-linux-gnu/$base" "$link"
		fi
	fi
done

# Ensure Xlib-xcb and xkbcommon-x11 headers, .so symlinks, and .pc files exist
# (runtime shared libraries are installed, while -dev debs may not be in cache).
cat >"$INCDIR/X11/Xlib-xcb.h" <<'EOF'
#ifndef _X11_XLIB_XCB_H_
#define _X11_XLIB_XCB_H_

#include <X11/Xlib.h>
#include <xcb/xcb.h>

#ifdef __cplusplus
extern "C" {
#endif

xcb_connection_t *XGetXCBConnection(Display *dpy);

#ifdef __cplusplus
}
#endif

#endif
EOF

if [ -e /lib/x86_64-linux-gnu/libX11-xcb.so.1 ]; then
	ln -sf /lib/x86_64-linux-gnu/libX11-xcb.so.1 "$LIBDIR/libX11-xcb.so"
fi

cat >"$PCDIR/x11-xcb.pc" <<EOF
prefix=$SYSROOT/usr
exec_prefix=\${prefix}
libdir=\${exec_prefix}/lib/x86_64-linux-gnu
includedir=\${prefix}/include

Name: X11 XCB
Description: X Library XCB interface
Version: 1.8.7
Requires: x11 xcb
Cflags: -I\${includedir}
Libs: -L\${libdir} -lX11-xcb
EOF

mkdir -p "$INCDIR/xkbcommon"
cat >"$INCDIR/xkbcommon/xkbcommon-x11.h" <<'EOF'
#ifndef _XKBCOMMON_X11_H_
#define _XKBCOMMON_X11_H_

#include <stdint.h>
#include <xcb/xcb.h>
#include <xkbcommon/xkbcommon.h>

#ifdef __cplusplus
extern "C" {
#endif

int32_t xkb_x11_get_core_keyboard_device_id(xcb_connection_t *connection);

struct xkb_keymap *xkb_x11_keymap_new_from_device(
	struct xkb_context *context,
	xcb_connection_t *connection,
	int32_t device_id,
	enum xkb_keymap_compile_flags flags);

struct xkb_state *xkb_x11_state_new_from_device(
	struct xkb_keymap *keymap,
	xcb_connection_t *connection,
	int32_t device_id);

#ifdef __cplusplus
}
#endif

#endif
EOF

if [ -e /lib/x86_64-linux-gnu/libxkbcommon-x11.so.0 ]; then
	ln -sf /lib/x86_64-linux-gnu/libxkbcommon-x11.so.0 "$LIBDIR/libxkbcommon-x11.so"
fi

cat >"$PCDIR/xkbcommon-x11.pc" <<EOF
prefix=$SYSROOT/usr
exec_prefix=\${prefix}
libdir=\${exec_prefix}/lib/x86_64-linux-gnu
includedir=\${prefix}/include

Name: xkbcommon-x11
Description: XKB API common to servers and clients - X11 support
Version: 1.6.0
Requires: xkbcommon xcb
Cflags: -I\${includedir}
Libs: -L\${libdir} -lxkbcommon-x11
EOF

cat >"$SYSROOT/bin/pkg-config" <<EOF
#!/usr/bin/env bash
export LD_LIBRARY_PATH="$LIBDIR:\${LD_LIBRARY_PATH:-}"
export PKG_CONFIG_PATH="$PCDIR:$SYSROOT/usr/share/pkgconfig\${PKG_CONFIG_PATH:+:\$PKG_CONFIG_PATH}"
exec "$SYSROOT/usr/bin/pkgconf" "\$@"
EOF
chmod +x "$SYSROOT/bin/pkg-config"

"$SYSROOT/bin/pkg-config" --cflags --libs "${REQ_PKGS[@]}" >/dev/null
