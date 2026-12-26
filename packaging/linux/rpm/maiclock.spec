Name:           maiclock
Version:        0.2.0
Release:        1%{?dist}
Summary:        Lightweight multi-timer desktop clock

License:        Proprietary
URL:            https://modelai.website
ExclusiveArch:  x86_64 aarch64 riscv64

Source0:        %{name}-%{version}.tar.gz

BuildRequires:  golang >= 1.24
BuildRequires:  pkgconfig(wayland-client)
BuildRequires:  pkgconfig(wayland-cursor)
BuildRequires:  pkgconfig(wayland-egl)
BuildRequires:  pkgconfig(egl)
BuildRequires:  pkgconfig(xkbcommon)
BuildRequires:  pkgconfig(xkbcommon-x11)
BuildRequires:  pkgconfig(x11)
BuildRequires:  pkgconfig(x11-xcb)
BuildRequires:  pkgconfig(xcursor)
BuildRequires:  pkgconfig(xfixes)
BuildRequires:  vulkan-headers

Requires:       libEGL.so.1()(64bit)
Requires:       libwayland-client.so.0()(64bit)
Requires:       libwayland-cursor.so.0()(64bit)
Requires:       libwayland-egl.so.1()(64bit)
Requires:       libX11.so.6()(64bit)
Requires:       libX11-xcb.so.1()(64bit)
Requires:       libXcursor.so.1()(64bit)
Requires:       libXfixes.so.3()(64bit)
Requires:       libxkbcommon.so.0()(64bit)
Requires:       libxkbcommon-x11.so.0()(64bit)
Recommends:     libnotify

%description
MAIClock (Model AI Clock) is a lightweight, offline desktop clock focused on
running multiple concurrent timers with minimal idle RAM and CPU use, built in
Go with a pure Gio UI.

%prep
%autosetup -n %{name}-%{version}

%build
export CGO_ENABLED=1
go build -trimpath -ldflags "-s -w -X maiclock/internal/app.version=%{version}" -o bin/maiclock ./cmd/app

%install
install -Dm755 bin/maiclock %{buildroot}%{_bindir}/maiclock
install -Dm644 packaging/linux/maiclock.desktop %{buildroot}%{_datadir}/applications/maiclock.desktop
install -Dm644 packaging/linux/maiclock.svg %{buildroot}%{_datadir}/icons/hicolor/scalable/apps/maiclock.svg
install -Dm644 packaging/macos/maiclock.png %{buildroot}%{_datadir}/icons/hicolor/512x512/apps/maiclock.png
install -Dm644 assets/icons/tray.png %{buildroot}%{_datadir}/icons/hicolor/32x32/apps/maiclock.png
install -Dm644 packaging/linux/io.maiclock.app.metainfo.xml %{buildroot}%{_datadir}/metainfo/io.maiclock.app.metainfo.xml
install -Dm644 README.md %{buildroot}%{_docdir}/%{name}/README.md

%files
%doc README.md
%{_bindir}/maiclock
%{_datadir}/applications/maiclock.desktop
%{_datadir}/icons/hicolor/scalable/apps/maiclock.svg
%{_datadir}/icons/hicolor/512x512/apps/maiclock.png
%{_datadir}/icons/hicolor/32x32/apps/maiclock.png
%{_datadir}/metainfo/io.maiclock.app.metainfo.xml

%changelog
* Sat Dec 26 2026 Model AI <noreply@modelai.website> - 0.2.0-1
- Show current version and check GitHub Releases for updates
- Repeat alert sounds until stopped by the user
- Expose Start on Login in Settings and System Tray
- Add Model AI developer info, website link, and new moon logo

* Tue Nov 24 2026 MAIClock Contributors <noreply@maiclock.io> - 0.1.0-1
- Multi-architecture Linux RPM packaging release
