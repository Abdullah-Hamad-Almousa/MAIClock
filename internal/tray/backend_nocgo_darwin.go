//go:build darwin && !cgo

package tray

import "fmt"

type unavailableBackend struct{}

// DefaultBackend returns an unavailable stub when building for darwin with CGO_ENABLED=0
// because fyne.io/systray requires CGo and Cocoa on macOS.
func DefaultBackend() Backend {
	return &unavailableBackend{}
}

func (u *unavailableBackend) Run(_, _ func()) error {
	return fmt.Errorf("%w: macOS tray requires CGO_ENABLED=1", ErrTrayUnavailable)
}

func (u *unavailableBackend) Quit()                           {}
func (u *unavailableBackend) SetIcon(_, _ []byte)             {}
func (u *unavailableBackend) SetTitle(string)                 {}
func (u *unavailableBackend) SetTooltip(string)               {}
func (u *unavailableBackend) SetOnTapped(func())              {}
func (u *unavailableBackend) AddMenuItem(string, string) Item { return nil }
func (u *unavailableBackend) AddSeparator()                   {}
