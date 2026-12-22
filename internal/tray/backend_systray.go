//go:build linux || freebsd || windows || (darwin && cgo)

package tray

import (
	"fmt"
	"runtime"
	"sync/atomic"

	"fyne.io/systray"
)

var systrayUsed atomic.Bool

type systrayItem struct {
	item *systray.MenuItem
}

func (s *systrayItem) SetTitle(title string)     { s.item.SetTitle(title) }
func (s *systrayItem) SetTooltip(tooltip string) { s.item.SetTooltip(tooltip) }
func (s *systrayItem) Enable()                   { s.item.Enable() }
func (s *systrayItem) Disable()                  { s.item.Disable() }
func (s *systrayItem) Clicked() <-chan struct{}  { return s.item.ClickedCh }

type systrayBackend struct{}

// DefaultBackend returns the native system tray backend powered by fyne.io/systray.
func DefaultBackend() Backend {
	return &systrayBackend{}
}

func (b *systrayBackend) Run(onReady, onExit func()) error {
	if !systrayUsed.CompareAndSwap(false, true) {
		return fmt.Errorf("%w: systray can only run once per process", ErrTrayUnavailable)
	}
	if err := preflightSystray(); err != nil {
		return err
	}
	systray.Run(onReady, onExit)
	return nil
}

func (b *systrayBackend) Quit() {
	systray.Quit()
}

func (b *systrayBackend) SetIcon(pngBytes, icoBytes []byte) {
	if runtime.GOOS == "windows" {
		if len(icoBytes) > 0 {
			systray.SetIcon(icoBytes)
		}
		return
	}
	if len(pngBytes) > 0 {
		systray.SetIcon(pngBytes)
	}
}

func (b *systrayBackend) SetTitle(title string) {
	systray.SetTitle(title)
}

func (b *systrayBackend) SetTooltip(tooltip string) {
	systray.SetTooltip(tooltip)
}

func (b *systrayBackend) SetOnTapped(fn func()) {
	// On Windows, left-clicking the notification icon opens the window while
	// right-clicking opens the menu. On Linux and FreeBSD StatusNotifierItem,
	// setting SetOnTapped flips ItemIsMenu=false and breaks menu opening on panels
	// that only trigger Activate on click; on macOS, keeping default click->menu
	// matches standard status bar menu ergonomics.
	if runtime.GOOS == "windows" {
		systray.SetOnTapped(fn)
	}
}

func (b *systrayBackend) AddMenuItem(title, tooltip string) Item {
	return &systrayItem{item: systray.AddMenuItem(title, tooltip)}
}

func (b *systrayBackend) AddSeparator() {
	systray.AddSeparator()
}
