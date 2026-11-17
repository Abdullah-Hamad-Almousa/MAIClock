// Package assets embeds MAIClock's static resources (fonts, icons, sounds and
// time-zone/city data) into the binary with go:embed.
//
// Embedded data lives in the executable's read-only data and is not copied to
// the Go heap until a file is read, so callers should open assets lazily and
// avoid retaining decoded copies longer than needed.
//
// Each directory currently holds only a README.md placeholder; real assets
// are added by the phases that need them.
package assets

import (
	"embed"
	"io/fs"
)

// Directory names inside the embedded filesystem.
const (
	DirFonts  = "fonts"
	DirIcons  = "icons"
	DirSounds = "sounds"
	DirTZData = "tzdata"
)

//go:embed fonts icons sounds tzdata
var files embed.FS

// FS returns the read-only embedded asset filesystem. Paths are slash
// separated and rooted at the asset directories, e.g. "sounds/chime.mp3".
func FS() fs.FS { return files }
