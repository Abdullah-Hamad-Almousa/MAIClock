package ui

import (
	"image/color"

	"gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/text"
	"gioui.org/unit"

	"maiclock/assets"
	"maiclock/internal/model"
)

// AccentSwatch pairs a human-readable accent label with its #RRGGBB hex value.
type AccentSwatch struct {
	Name string
	Hex  string
}

// AccentSwatches lists preset #RRGGBB accent colors shown in the quick Settings view.
var AccentSwatches = []AccentSwatch{
	{Name: "Emerald", Hex: model.DefaultAccent},
	{Name: "Sky", Hex: "#0EA5E9"},
	{Name: "Amber", Hex: "#F59E0B"},
	{Name: "Rose", Hex: "#F43F5E"},
	{Name: "Violet", Hex: "#8B5CF6"},
}

// Palette holds flat vector colors resolved from model.Settings with zero heap cost.
type Palette struct {
	Bg           color.NRGBA
	Surface      color.NRGBA
	Elevated     color.NRGBA
	Border       color.NRGBA
	Text         color.NRGBA
	TextMuted    color.NRGBA
	Accent       color.NRGBA
	AccentFg     color.NRGBA
	AccentSoft   color.NRGBA
	Danger       color.NRGBA
	Warning      color.NRGBA
	Success      color.NRGBA
	DisabledBg   color.NRGBA
	DisabledText color.NRGBA
	Backdrop     color.NRGBA
}

// Metrics holds spacing, shape radius, and the 5 fixed typography sizes resolved from
// model.Density and model.TextScale.
type Metrics struct {
	OuterPad     unit.Dp
	CardPad      unit.Dp
	Gap          unit.Dp
	CornerRadius unit.Dp
	ButtonRadius unit.Dp
	TopBarHeight unit.Dp
	TabBarHeight unit.Dp
	SlimCards    bool

	Caption  unit.Sp
	Body     unit.Sp
	Subtitle unit.Sp
	Title    unit.Sp
	Display  unit.Sp
}

var (
	paletteMidnight = Palette{
		Bg:           nrgba(0x0F, 0x12, 0x18, 0xFF),
		Surface:      nrgba(0x17, 0x1C, 0x26, 0xFF),
		Elevated:     nrgba(0x1E, 0x25, 0x33, 0xFF),
		Border:       nrgba(0x26, 0x2F, 0x40, 0xFF),
		Text:         nrgba(0xF1, 0xF5, 0xF9, 0xFF),
		TextMuted:    nrgba(0x94, 0xA3, 0xB8, 0xFF),
		Danger:       nrgba(0xEF, 0x44, 0x44, 0xFF),
		Warning:      nrgba(0xF5, 0x9E, 0x0B, 0xFF),
		Success:      nrgba(0x10, 0xB9, 0x81, 0xFF),
		DisabledBg:   nrgba(0x1E, 0x24, 0x30, 0xFF),
		DisabledText: nrgba(0x64, 0x74, 0x8B, 0xFF),
		Backdrop:     nrgba(0x05, 0x07, 0x0A, 0xB8),
	}

	paletteOLED = Palette{
		Bg:           nrgba(0x00, 0x00, 0x00, 0xFF),
		Surface:      nrgba(0x0C, 0x0F, 0x14, 0xFF),
		Elevated:     nrgba(0x15, 0x1A, 0x22, 0xFF),
		Border:       nrgba(0x1F, 0x26, 0x33, 0xFF),
		Text:         nrgba(0xF8, 0xFA, 0xFC, 0xFF),
		TextMuted:    nrgba(0x94, 0xA3, 0xB8, 0xFF),
		Danger:       nrgba(0xEF, 0x44, 0x44, 0xFF),
		Warning:      nrgba(0xF5, 0x9E, 0x0B, 0xFF),
		Success:      nrgba(0x10, 0xB9, 0x81, 0xFF),
		DisabledBg:   nrgba(0x14, 0x18, 0x20, 0xFF),
		DisabledText: nrgba(0x64, 0x74, 0x8B, 0xFF),
		Backdrop:     nrgba(0x00, 0x00, 0x00, 0xCC),
	}

	paletteLight = Palette{
		Bg:           nrgba(0xF8, 0xFA, 0xFC, 0xFF),
		Surface:      nrgba(0xFF, 0xFF, 0xFF, 0xFF),
		Elevated:     nrgba(0xF1, 0xF5, 0xF9, 0xFF),
		Border:       nrgba(0xE2, 0xE8, 0xF0, 0xFF),
		Text:         nrgba(0x0F, 0x17, 0x2A, 0xFF),
		TextMuted:    nrgba(0x64, 0x74, 0x8B, 0xFF),
		Danger:       nrgba(0xDC, 0x26, 0x26, 0xFF),
		Warning:      nrgba(0xD9, 0x77, 0x06, 0xFF),
		Success:      nrgba(0x05, 0x96, 0x69, 0xFF),
		DisabledBg:   nrgba(0xE2, 0xE8, 0xF0, 0xFF),
		DisabledText: nrgba(0x94, 0xA3, 0xB8, 0xFF),
		Backdrop:     nrgba(0x0F, 0x17, 0x2A, 0x7A),
	}

	paletteGraphite = Palette{
		Bg:           nrgba(0x18, 0x18, 0x1B, 0xFF),
		Surface:      nrgba(0x23, 0x23, 0x29, 0xFF),
		Elevated:     nrgba(0x2C, 0x2C, 0x35, 0xFF),
		Border:       nrgba(0x3A, 0x3A, 0x46, 0xFF),
		Text:         nrgba(0xF4, 0xF4, 0xF5, 0xFF),
		TextMuted:    nrgba(0xA1, 0xA1, 0xAA, 0xFF),
		Danger:       nrgba(0xF8, 0x71, 0x71, 0xFF),
		Warning:      nrgba(0xFB, 0xBF, 0x24, 0xFF),
		Success:      nrgba(0x34, 0xD3, 0x99, 0xFF),
		DisabledBg:   nrgba(0x2A, 0x2A, 0x32, 0xFF),
		DisabledText: nrgba(0x71, 0x71, 0x7A, 0xFF),
		Backdrop:     nrgba(0x09, 0x09, 0x0B, 0xB8),
	}

	defaultAccent = nrgba(0x10, 0xB9, 0x81, 0xFF)
)

func nrgba(r, g, b, a uint8) color.NRGBA {
	return color.NRGBA{R: r, G: g, B: b, A: a}
}

// ResolveTheme derives the color Palette and spacing/typography Metrics from settings.
func ResolveTheme(s model.Settings) (Palette, Metrics) {
	var p Palette
	switch s.Theme {
	case model.ThemeOLED:
		p = paletteOLED
	case model.ThemeLight:
		p = paletteLight
	case model.ThemeGraphite:
		p = paletteGraphite
	default:
		p = paletteMidnight
	}

	accent, ok := ParseHexColor(s.Accent)
	if !ok {
		accent = defaultAccent
	}
	p.Accent = accent
	p.AccentSoft = color.NRGBA{R: accent.R, G: accent.G, B: accent.B, A: 0x2E}
	if relativeLuminance(accent) > 0.34 {
		p.AccentFg = nrgba(0x09, 0x0D, 0x12, 0xFF)
	} else {
		p.AccentFg = nrgba(0xFF, 0xFF, 0xFF, 0xFF)
	}

	var m Metrics
	switch s.Density {
	case model.DensityCompact:
		m = Metrics{
			OuterPad:     10,
			CardPad:      10,
			Gap:          6,
			CornerRadius: 10,
			ButtonRadius: 16,
			TopBarHeight: 46,
			TabBarHeight: 54,
			SlimCards:    true,
		}
	case model.DensitySpacious:
		m = Metrics{
			OuterPad:     18,
			CardPad:      18,
			Gap:          12,
			CornerRadius: 16,
			ButtonRadius: 20,
			TopBarHeight: 58,
			TabBarHeight: 66,
			SlimCards:    false,
		}
	default: // DensityComfortable
		m = Metrics{
			OuterPad:     14,
			CardPad:      14,
			Gap:          9,
			CornerRadius: 12,
			ButtonRadius: 18,
			TopBarHeight: 52,
			TabBarHeight: 60,
			SlimCards:    false,
		}
	}

	switch s.TextScale {
	case model.TextSmall:
		m.Caption = 10
		m.Body = 12
		m.Subtitle = 14
		m.Title = 16
		m.Display = 24
	case model.TextLarge:
		m.Caption = 13
		m.Body = 15
		m.Subtitle = 18
		m.Title = 21
		m.Display = 32
	default: // TextMedium
		m.Caption = 11
		m.Body = 13
		m.Subtitle = 16
		m.Title = 18
		m.Display = 28
	}

	return p, m
}

// ParseHexColor parses a #RRGGBB hex string into an opaque color.NRGBA.
func ParseHexColor(hex string) (color.NRGBA, bool) {
	if len(hex) != 7 || hex[0] != '#' {
		return color.NRGBA{}, false
	}
	r, okR := parseHexByte(hex[1], hex[2])
	g, okG := parseHexByte(hex[3], hex[4])
	b, okB := parseHexByte(hex[5], hex[6])
	if !okR || !okG || !okB {
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: r, G: g, B: b, A: 0xFF}, true
}

func parseHexByte(hi, lo byte) (uint8, bool) {
	h, ok1 := parseHexNibble(hi)
	l, ok2 := parseHexNibble(lo)
	if !ok1 || !ok2 {
		return 0, false
	}
	return (h << 4) | l, true
}

func parseHexNibble(c byte) (uint8, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return 10 + (c - 'a'), true
	case c >= 'A' && c <= 'F':
		return 10 + (c - 'A'), true
	default:
		return 0, false
	}
}

func relativeLuminance(c color.NRGBA) float64 {
	return (0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)) / 255.0
}

// LoadedShaper holds a text.Shaper backed exclusively by MAIClock's embedded
// Latin-subset Regular and Bold UI fonts (no system font scanning).
type LoadedShaper struct {
	Shaper  *text.Shaper
	Regular font.Font
	Bold    font.Font
}

// LoadShaper lazily reads and parses the two embedded UI fonts.
func LoadShaper() (LoadedShaper, error) {
	regBytes, err := assets.FontRegular()
	if err != nil {
		return LoadedShaper{}, err
	}
	regFaces, err := opentype.ParseCollection(regBytes)
	if err != nil {
		return LoadedShaper{}, err
	}

	boldBytes, err := assets.FontBold()
	if err != nil {
		return LoadedShaper{}, err
	}
	boldFaces, err := opentype.ParseCollection(boldBytes)
	if err != nil {
		return LoadedShaper{}, err
	}

	faces := make([]font.FontFace, 0, len(regFaces)+len(boldFaces))
	faces = append(faces, regFaces...)
	faces = append(faces, boldFaces...)

	var tf font.Typeface
	if len(regFaces) > 0 {
		tf = regFaces[0].Font.Typeface
	}
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces))
	return LoadedShaper{
		Shaper:  shaper,
		Regular: font.Font{Typeface: tf, Weight: font.Normal},
		Bold:    font.Font{Typeface: tf, Weight: font.Bold},
	}, nil
}
