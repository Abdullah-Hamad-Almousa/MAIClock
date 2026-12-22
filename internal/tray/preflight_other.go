//go:build windows || (darwin && cgo)

package tray

func preflightSystray() error {
	return nil
}
