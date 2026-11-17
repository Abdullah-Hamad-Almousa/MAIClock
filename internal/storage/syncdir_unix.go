//go:build !windows

package storage

import "os"

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync() // best effort; failure does not invalidate the rename
		d.Close()
	}
}
