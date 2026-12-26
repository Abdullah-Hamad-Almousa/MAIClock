package assets

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"io/fs"
	"strings"
	"testing"
	"time"

	"maiclock/internal/model"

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

	const maxLogoBytes = 65536
	logoData, err := LogoPNG()
	if err != nil {
		t.Fatalf("LogoPNG: %v", err)
	}
	if len(logoData) == 0 || len(logoData) > maxLogoBytes {
		t.Fatalf("logo.png size = %d, want (0, %d]", len(logoData), maxLogoBytes)
	}
	logoCfg, err := png.DecodeConfig(bytes.NewReader(logoData))
	if err != nil {
		t.Fatalf("png.DecodeConfig(logo.png): %v", err)
	}
	if logoCfg.Width != 128 || logoCfg.Height != 128 {
		t.Fatalf("logo.png dimensions = %dx%d, want 128x128", logoCfg.Width, logoCfg.Height)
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

func TestEmbeddedCitiesCatalog(t *testing.T) {
	t.Parallel()

	const maxCatalogBytes = 32 * 1024
	data, err := CitiesData()
	if err != nil {
		t.Fatalf("CitiesData error = %v", err)
	}
	if len(data) == 0 || len(data) > maxCatalogBytes {
		t.Fatalf("cities.tsv size = %d bytes, want (0, %d]", len(data), maxCatalogBytes)
	}

	lines := strings.Split(string(data), "\n")
	count := 0
	requiredTZ := map[string]bool{
		"UTC":              false,
		"Asia/Kolkata":     false,
		"Asia/Kathmandu":   false,
		"America/St_Johns": false,
		"Pacific/Chatham":  false,
		"Australia/Eucla":  false,
		"Asia/Tehran":      false,
		"Asia/Yangon":      false,
	}
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) != 3 {
			t.Fatalf("cities.tsv line %d: got %d fields, want 3 (%q)", i+1, len(parts), line)
		}
		city, country, tz := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
		if city == "" || country == "" || tz == "" {
			t.Fatalf("cities.tsv line %d: empty field in %q", i+1, line)
		}
		if _, err := time.LoadLocation(tz); err != nil {
			t.Fatalf("cities.tsv line %d (%s): LoadLocation(%q) error = %v", i+1, city, tz, err)
		}
		if _, err := model.NewWorldClock(city, country, tz); err != nil {
			t.Fatalf("cities.tsv line %d (%s): NewWorldClock error = %v", i+1, city, err)
		}
		if _, wanted := requiredTZ[tz]; wanted {
			requiredTZ[tz] = true
		}
		count++
	}
	if count < 120 {
		t.Fatalf("cities.tsv has %d entries, want >= 120", count)
	}
	for tz, seen := range requiredTZ {
		if !seen {
			t.Errorf("cities.tsv missing required offset/zone sample %q", tz)
		}
	}
}
