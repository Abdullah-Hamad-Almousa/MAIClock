package assets

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"io/fs"
	"testing"

	"gioui.org/font"
	"gioui.org/font/opentype"
)

func TestEmbeddedSounds(t *testing.T) {
	t.Parallel()

	const maxAssetBytes = 16384
	expected := []string{
		"sounds/chime.mp3",
		"sounds/beep.mp3",
		"sounds/pulse.mp3",
	}

	fsys := FS()
	for _, path := range expected {
		info, err := fs.Stat(fsys, path)
		if err != nil {
			t.Fatalf("stat %q: %v", path, err)
		}
		if info.Size() <= 0 {
			t.Fatalf("%q is empty", path)
		}
		if info.Size() > maxAssetBytes {
			t.Fatalf("%q size %d exceeds %d bytes", path, info.Size(), maxAssetBytes)
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			t.Fatalf("read %q: %v", path, err)
		}
		if len(data) != int(info.Size()) {
			t.Fatalf("%q read %d bytes, stat reported %d", path, len(data), info.Size())
		}
	}
}

func TestEmbeddedIcons(t *testing.T) {
	t.Parallel()

	const maxIconBytes = 8192

	pngData, err := TrayIconPNG()
	if err != nil {
		t.Fatalf("TrayIconPNG: %v", err)
	}
	if len(pngData) == 0 || len(pngData) > maxIconBytes {
		t.Fatalf("tray.png size = %d, want (0, %d]", len(pngData), maxIconBytes)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(pngData))
	if err != nil {
		t.Fatalf("png.DecodeConfig(tray.png): %v", err)
	}
	if cfg.Width != 32 || cfg.Height != 32 {
		t.Fatalf("tray.png dimensions = %dx%d, want 32x32", cfg.Width, cfg.Height)
	}

	icoData, err := TrayIconICO()
	if err != nil {
		t.Fatalf("TrayIconICO: %v", err)
	}
	if len(icoData) < 22 || len(icoData) > maxIconBytes {
		t.Fatalf("tray.ico size = %d, want [22, %d]", len(icoData), maxIconBytes)
	}
	reserved := binary.LittleEndian.Uint16(icoData[0:2])
	typ := binary.LittleEndian.Uint16(icoData[2:4])
	count := binary.LittleEndian.Uint16(icoData[4:6])
	if reserved != 0 || typ != 1 || count != 1 {
		t.Fatalf("tray.ico header = (reserved=%d, type=%d, count=%d), want (0, 1, 1)", reserved, typ, count)
	}
	if icoData[6] != 32 || icoData[7] != 32 {
		t.Fatalf("tray.ico entry dimensions = %dx%d, want 32x32", icoData[6], icoData[7])
	}
}

func TestEmbeddedFonts(t *testing.T) {
	t.Parallel()

	const maxFontBytes = 128 * 1024

	cases := []struct {
		name       string
		read       func() ([]byte, error)
		wantWeight font.Weight
	}{
		{name: FontUIRegular, read: FontRegular, wantWeight: font.Normal},
		{name: FontUIBold, read: FontBold, wantWeight: font.Bold},
	}

	for _, tc := range cases {
		data, err := tc.read()
		if err != nil {
			t.Fatalf("%s: read error = %v", tc.name, err)
		}
		if len(data) < 12 || len(data) > maxFontBytes {
			t.Fatalf("%s: size = %d, want [12, %d]", tc.name, len(data), maxFontBytes)
		}
		sfnt := binary.BigEndian.Uint32(data[:4])
		if sfnt != 0x00010000 && sfnt != 0x4F54544F { // 0x00010000 TrueType or 'OTTO' CFF
			t.Fatalf("%s: unexpected SFNT magic %#08x", tc.name, sfnt)
		}
		faces, err := opentype.ParseCollection(data)
		if err != nil {
			t.Fatalf("%s: ParseCollection error = %v", tc.name, err)
		}
		if len(faces) == 0 {
			t.Fatalf("%s: ParseCollection returned 0 faces", tc.name)
		}
		if faces[0].Font.Weight != tc.wantWeight {
			t.Fatalf("%s: Weight = %v, want %v", tc.name, faces[0].Font.Weight, tc.wantWeight)
		}
	}
}
