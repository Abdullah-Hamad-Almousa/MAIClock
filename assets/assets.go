// Package assets embeds MAIClock's static resources (fonts, icons, sounds and
// time-zone/city data) into the binary with go:embed.
//
// Embedded data lives in the executable's read-only data and is not copied to
// the Go heap until a file is read, so callers should open assets lazily and
// avoid retaining decoded copies longer than needed.
//
// The fonts/ directory contains Latin-subset Regular and Bold UI fonts,
// sounds/ contains 3 embedded MP3 alert clips, icons/ holds the tray icons
// (`tray.png` and `tray.ico`) and in-app logo (`logo.png`), and tzdata/ holds
// `cities.tsv` for the World tab.
package assets

import (
	"embed"
	"io/fs"
)

// Directory names and well-known asset paths inside the embedded filesystem.
const (
	DirFonts  = "fonts"
	DirIcons  = "icons"
	DirSounds = "sounds"
	DirTZData = "tzdata"

	FontUIRegular = "fonts/ui-regular.ttf"
	FontUIBold    = "fonts/ui-bold.ttf"

	IconTrayPNG = "icons/tray.png"
	IconTrayICO = "icons/tray.ico"
	IconLogoPNG = "icons/logo.png"

	CitiesTSV = "tzdata/cities.tsv"
)

//go:embed fonts icons sounds tzdata
var files embed.FS

// FS returns the read-only embedded asset filesystem. Paths are slash
// separated and rooted at the asset directories, e.g. "sounds/chime.mp3".
func FS() fs.FS { return files }

// FontRegular returns the embedded Latin-subset Regular UI font bytes.
func FontRegular() ([]byte, error) { return fs.ReadFile(files, FontUIRegular) }

// FontBold returns the embedded Latin-subset Bold UI font bytes.
func FontBold() ([]byte, error) { return fs.ReadFile(files, FontUIBold) }

// TrayIconPNG returns the embedded PNG system tray icon bytes.
func TrayIconPNG() ([]byte, error) { return fs.ReadFile(files, IconTrayPNG) }

// TrayIconICO returns the embedded Windows ICO system tray icon bytes.
func TrayIconICO() ([]byte, error) { return fs.ReadFile(files, IconTrayICO) }

// LogoPNG returns the embedded PNG application logo bytes for in-app rendering.
func LogoPNG() ([]byte, error) { return fs.ReadFile(files, IconLogoPNG) }

// CitiesData returns the embedded UTF-8 TSV city/country/IANA time-zone catalog.
func CitiesData() ([]byte, error) { return fs.ReadFile(files, CitiesTSV) }
