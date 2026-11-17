package assets

import (
	"io/fs"
	"testing"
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
