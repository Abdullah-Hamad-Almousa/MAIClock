package assets

import (
	"io/fs"
	"testing"
)

func TestEmbeddedDirectories(t *testing.T) {
	for _, dir := range []string{DirFonts, DirIcons, DirSounds, DirTZData} {
		info, err := fs.Stat(FS(), dir)
		if err != nil {
			t.Errorf("embedded directory %q: %v", dir, err)
			continue
		}
		if !info.IsDir() {
			t.Errorf("embedded %q is not a directory", dir)
		}
	}
}
