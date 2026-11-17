//go:build (windows || (darwin && cgo)) && !linux

package tray

func preflightSystray() error {
	return nil
}
