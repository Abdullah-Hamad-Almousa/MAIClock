//go:build windows

package storage

// Directories cannot be opened for syncing with os.Open on Windows.
func syncDir(string) {}
