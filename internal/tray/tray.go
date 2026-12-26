// Package tray owns the system tray icon, menu, and tray interaction controller.
//
// In production, DefaultBackend wraps fyne.io/systray (v1.12.2):
//   - Linux/BSD: exports org.kde.StatusNotifierItem and com.canonical.dbusmenu
//     over session D-Bus (no CGo). GNOME requires an AppIndicator extension.
//     SetOnTapped is left unset so ItemIsMenu stays true and clicking the icon
//     opens the menu reliably across panels.
//   - Windows: creates a hidden message-only Win32 window and Shell_NotifyIconW
//     icon (no CGo), loading a .ico file and wiring left-click to open the
//     MAIClock window.
//   - macOS: uses Cocoa NSStatusItem/NSMenu on the main OS thread, which
//     requires CGo (CGO_ENABLED=1). On CGO_ENABLED=0 darwin cross-builds,
//     DefaultBackend returns ErrTrayUnavailable.
package tray

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"maiclock/internal/model"
)

// ErrTrayUnavailable is returned when the OS system tray cannot be started
// (for example, missing session D-Bus on Linux, headless environment, or
// CGO_ENABLED=0 macOS builds).
var ErrTrayUnavailable = errors.New("tray: system tray unavailable")

// Item is a mutable handle to a single system tray menu entry.
type Item interface {
	SetTitle(title string)
	SetTooltip(tooltip string)
	Enable()
	Disable()
	Clicked() <-chan struct{}
}

// Backend abstracts the underlying platform system tray event loop.
type Backend interface {
	Run(onReady, onExit func()) error
	Quit()
	SetIcon(pngBytes, icoBytes []byte)
	SetTitle(title string)
	SetTooltip(tooltip string)
	SetOnTapped(fn func())
	AddMenuItem(title, tooltip string) Item
	AddSeparator()
}

// Callbacks receives user actions triggered from the system tray.
type Callbacks struct {
	OnReady           func()
	OnOpenWindow      func()
	OnStartPreset     func(index int)
	OnToggleTimers    func()
	OnResetFinished   func()
	OnStopSound       func()
	OnToggleAutostart func()
	OnQuit            func()
}

// MenuState drives dynamic tray menu labels and enabled states.
type MenuState struct {
	WindowOpen         bool
	RunningTimers      int
	PausedTimers       int
	FinishedTimers     int
	EnabledAlarms      int
	RunningStopwatches int
	SoundPlaying       bool
	Autostart          bool
	AutostartSupported bool
	Presets            [model.NumPresets]time.Duration
}

// Config configures a tray Controller.
type Config struct {
	Backend      Backend
	IconPNG      []byte
	IconICO      []byte
	InitialState MenuState
	Callbacks    Callbacks
}

// Controller manages the tray menu items, dynamic state updates, and click dispatch.
type Controller struct {
	backend   Backend
	iconPNG   []byte
	iconICO   []byte
	callbacks Callbacks

	mu           sync.Mutex
	ready        bool
	exited       bool
	pendingState MenuState

	openItem      Item
	statusItem    Item
	presetItems   [model.NumPresets]Item
	toggleItem    Item
	resetItem     Item
	stopSoundItem Item
	autostartItem Item
	quitItem      Item

	quitOnce sync.Once
}

// New creates a tray Controller. Call Run to start its event loop.
func New(cfg Config) *Controller {
	backend := cfg.Backend
	if backend == nil {
		backend = DefaultBackend()
	}
	st := normalizeState(cfg.InitialState)
	return &Controller{
		backend:      backend,
		iconPNG:      append([]byte(nil), cfg.IconPNG...),
		iconICO:      append([]byte(nil), cfg.IconICO...),
		callbacks:    cfg.Callbacks,
		pendingState: st,
	}
}

// Run runs the tray backend until ctx is canceled or Quit is called.
// On platforms where systray requires the main OS thread (notably macOS Cocoa),
// callers must invoke Run from the main goroutine.
func (c *Controller) Run(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	stopCh := make(chan struct{})
	var stopOnce sync.Once
	closeStop := func() {
		stopOnce.Do(func() {
			close(stopCh)
		})
	}
	var wg sync.WaitGroup

	cancelWatch, stopCancelWatch := context.WithCancel(context.Background())
	defer stopCancelWatch()
	go func() {
		select {
		case <-ctx.Done():
			c.Quit()
		case <-cancelWatch.Done():
		}
	}()

	onReady := func() {
		c.backend.SetIcon(c.iconPNG, c.iconICO)
		c.backend.SetTooltip("MAIClock")
		if c.callbacks.OnOpenWindow != nil {
			c.backend.SetOnTapped(c.callbacks.OnOpenWindow)
		}

		c.mu.Lock()
		st := c.pendingState
		c.openItem = c.backend.AddMenuItem("Open MAIClock", "Open the MAIClock window")
		c.statusItem = c.backend.AddMenuItem(formatStatus(st), "Active timers and alarms")
		c.statusItem.Disable()
		c.backend.AddSeparator()

		for i := range c.presetItems {
			title := "Start " + formatPresetDuration(st.Presets[i])
			c.presetItems[i] = c.backend.AddMenuItem(title, "Start a quick countdown timer")
		}
		c.backend.AddSeparator()

		c.toggleItem = c.backend.AddMenuItem("Pause Running Timers", "Pause running timers or resume paused timers")
		c.resetItem = c.backend.AddMenuItem("Reset Finished Timers", "Reset finished timers back to idle")
		c.stopSoundItem = c.backend.AddMenuItem("Stop Alert Sound", "Stop currently playing alert sound")
		c.backend.AddSeparator()

		c.autostartItem = c.backend.AddMenuItem("Start on Login", "Start MAIClock automatically when you log in")
		c.backend.AddSeparator()

		c.quitItem = c.backend.AddMenuItem("Quit MAIClock", "Stop the MAIClock daemon and exit")
		c.ready = true
		c.applyStateLocked(st)
		c.mu.Unlock()

		c.startClickLoops(&wg, stopCh)
		if c.callbacks.OnReady != nil {
			c.callbacks.OnReady()
		}
	}

	onExit := func() {
		c.mu.Lock()
		c.exited = true
		c.mu.Unlock()
		closeStop()
		wg.Wait()
	}

	err := c.backend.Run(onReady, onExit)
	closeStop()
	wg.Wait()
	return err
}

// Quit requests the tray event loop to shut down cleanly. Safe to call repeatedly.
func (c *Controller) Quit() {
	if c == nil {
		return
	}
	c.quitOnce.Do(func() {
		c.backend.Quit()
	})
}

// UpdateState updates tray menu labels and enabled states to match st.
func (c *Controller) UpdateState(st MenuState) {
	if c == nil {
		return
	}
	st = normalizeState(st)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pendingState = st
	if !c.ready || c.exited {
		return
	}
	c.applyStateLocked(st)
}

func (c *Controller) applyStateLocked(st MenuState) {
	if st.WindowOpen {
		c.openItem.SetTitle("Focus MAIClock Window")
	} else {
		c.openItem.SetTitle("Open MAIClock")
	}

	c.statusItem.SetTitle(formatStatus(st))
	c.statusItem.Disable()

	for i := range c.presetItems {
		c.presetItems[i].SetTitle("Start " + formatPresetDuration(st.Presets[i]))
	}

	switch {
	case st.RunningTimers > 0:
		c.toggleItem.SetTitle("Pause Running Timers")
		c.toggleItem.Enable()
	case st.PausedTimers > 0:
		c.toggleItem.SetTitle("Resume Paused Timers")
		c.toggleItem.Enable()
	default:
		c.toggleItem.SetTitle("Pause Running Timers")
		c.toggleItem.Disable()
	}

	if st.FinishedTimers > 0 {
		c.resetItem.Enable()
	} else {
		c.resetItem.Disable()
	}

	if st.SoundPlaying {
		c.stopSoundItem.Enable()
	} else {
		c.stopSoundItem.Disable()
	}

	if c.autostartItem != nil {
		switch {
		case st.Autostart:
			c.autostartItem.SetTitle("✓ Start on Login")
			c.autostartItem.Enable()
		case st.AutostartSupported:
			c.autostartItem.SetTitle("Start on Login")
			c.autostartItem.Enable()
		default:
			c.autostartItem.SetTitle("Start on Login (Unsupported)")
			c.autostartItem.Disable()
		}
	}
}

func (c *Controller) startClickLoops(wg *sync.WaitGroup, stopCh <-chan struct{}) {
	watch := func(item Item, fn func()) {
		if item == nil {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ch := item.Clicked()
			for {
				select {
				case _, ok := <-ch:
					if !ok {
						return
					}
					if fn != nil {
						fn()
					}
				case <-stopCh:
					return
				}
			}
		}()
	}

	watch(c.openItem, c.callbacks.OnOpenWindow)
	for i := range c.presetItems {
		idx := i
		watch(c.presetItems[idx], func() {
			if c.callbacks.OnStartPreset != nil {
				c.callbacks.OnStartPreset(idx)
			}
		})
	}
	watch(c.toggleItem, c.callbacks.OnToggleTimers)
	watch(c.resetItem, c.callbacks.OnResetFinished)
	watch(c.stopSoundItem, c.callbacks.OnStopSound)
	watch(c.autostartItem, c.callbacks.OnToggleAutostart)
	watch(c.quitItem, c.callbacks.OnQuit)
}

func normalizeState(st MenuState) MenuState {
	defaults := model.DefaultPresets()
	for i := range st.Presets {
		if st.Presets[i] <= 0 {
			st.Presets[i] = defaults[i]
		}
	}
	return st
}

func formatStatus(st MenuState) string {
	var parts []string
	if st.RunningTimers > 0 {
		parts = append(parts, plural(st.RunningTimers, "running timer", "running timers"))
	} else if st.PausedTimers > 0 {
		parts = append(parts, plural(st.PausedTimers, "paused timer", "paused timers"))
	}
	if st.FinishedTimers > 0 {
		parts = append(parts, fmt.Sprintf("%d finished", st.FinishedTimers))
	}
	if st.RunningStopwatches > 0 {
		parts = append(parts, plural(st.RunningStopwatches, "stopwatch", "stopwatches"))
	}
	if st.EnabledAlarms > 0 {
		parts = append(parts, plural(st.EnabledAlarms, "alarm", "alarms"))
	}
	if len(parts) == 0 {
		return "No active timers"
	}
	return strings.Join(parts, " · ")
}

func plural(n int, singular, pluralWord string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", singular)
	}
	return fmt.Sprintf("%d %s", n, pluralWord)
}

func formatPresetDuration(d time.Duration) string {
	d = d.Round(time.Second)
	if d <= 0 {
		return "0s"
	}
	h := int(d / time.Hour)
	m := int((d % time.Hour) / time.Minute)
	s := int((d % time.Minute) / time.Second)

	var parts []string
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%dh", h))
	}
	if m > 0 {
		parts = append(parts, fmt.Sprintf("%dm", m))
	}
	if s > 0 || len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%ds", s))
	}
	return strings.Join(parts, " ")
}

// HeadlessSnapshot captures the state of a HeadlessBackend for testing and diagnostics.
type HeadlessSnapshot struct {
	Tooltip   string
	IconPNG   []byte
	IconICO   []byte
	MenuItems []HeadlessItemState
}

// HeadlessItemState describes one entry in a HeadlessBackend menu.
type HeadlessItemState struct {
	Separator bool
	Title     string
	Tooltip   string
	Disabled  bool
}

type headlessItem struct {
	backend *HeadlessBackend
	index   int
	clicked chan struct{}
}

func (i *headlessItem) SetTitle(title string) {
	i.backend.mu.Lock()
	i.backend.items[i.index].Title = title
	i.backend.mu.Unlock()
}

func (i *headlessItem) SetTooltip(tooltip string) {
	i.backend.mu.Lock()
	i.backend.items[i.index].Tooltip = tooltip
	i.backend.mu.Unlock()
}

func (i *headlessItem) Enable() {
	i.backend.mu.Lock()
	i.backend.items[i.index].Disabled = false
	i.backend.mu.Unlock()
}

func (i *headlessItem) Disable() {
	i.backend.mu.Lock()
	i.backend.items[i.index].Disabled = true
	i.backend.mu.Unlock()
}

func (i *headlessItem) Clicked() <-chan struct{} {
	return i.clicked
}

// HeadlessBackend is an in-memory Backend used with --no-tray, when no OS tray
// is available, and in unit tests.
type HeadlessBackend struct {
	mu       sync.Mutex
	iconPNG  []byte
	iconICO  []byte
	title    string
	tooltip  string
	onTapped func()
	items    []HeadlessItemState
	handles  []*headlessItem

	quitOnce sync.Once
	quitCh   chan struct{}
}

// NewHeadlessBackend constructs a ready HeadlessBackend.
func NewHeadlessBackend() *HeadlessBackend {
	return &HeadlessBackend{quitCh: make(chan struct{})}
}

func (b *HeadlessBackend) Run(onReady, onExit func()) error {
	if onReady != nil {
		onReady()
	}
	<-b.quitCh
	if onExit != nil {
		onExit()
	}
	return nil
}

func (b *HeadlessBackend) Quit() {
	b.quitOnce.Do(func() {
		close(b.quitCh)
	})
}

func (b *HeadlessBackend) SetIcon(pngBytes, icoBytes []byte) {
	b.mu.Lock()
	b.iconPNG = append([]byte(nil), pngBytes...)
	b.iconICO = append([]byte(nil), icoBytes...)
	b.mu.Unlock()
}

func (b *HeadlessBackend) SetTitle(title string) {
	b.mu.Lock()
	b.title = title
	b.mu.Unlock()
}

func (b *HeadlessBackend) SetTooltip(tooltip string) {
	b.mu.Lock()
	b.tooltip = tooltip
	b.mu.Unlock()
}

func (b *HeadlessBackend) SetOnTapped(fn func()) {
	b.mu.Lock()
	b.onTapped = fn
	b.mu.Unlock()
}

func (b *HeadlessBackend) AddMenuItem(title, tooltip string) Item {
	b.mu.Lock()
	defer b.mu.Unlock()
	idx := len(b.items)
	b.items = append(b.items, HeadlessItemState{
		Title:   title,
		Tooltip: tooltip,
	})
	h := &headlessItem{
		backend: b,
		index:   idx,
		clicked: make(chan struct{}, 8),
	}
	b.handles = append(b.handles, h)
	return h
}

func (b *HeadlessBackend) AddSeparator() {
	b.mu.Lock()
	b.items = append(b.items, HeadlessItemState{Separator: true})
	b.handles = append(b.handles, nil)
	b.mu.Unlock()
}

// Snapshot returns a copy of the current headless tray state.
func (b *HeadlessBackend) Snapshot() HeadlessSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	items := make([]HeadlessItemState, len(b.items))
	copy(items, b.items)
	return HeadlessSnapshot{
		Tooltip:   b.tooltip,
		IconPNG:   append([]byte(nil), b.iconPNG...),
		IconICO:   append([]byte(nil), b.iconICO...),
		MenuItems: items,
	}
}

// TriggerClickByTitle simulates clicking the first enabled menu item whose title matches.
func (b *HeadlessBackend) TriggerClickByTitle(title string) bool {
	b.mu.Lock()
	var target *headlessItem
	for i, it := range b.items {
		if !it.Separator && !it.Disabled && it.Title == title {
			target = b.handles[i]
			break
		}
	}
	b.mu.Unlock()
	if target == nil {
		return false
	}
	select {
	case target.clicked <- struct{}{}:
		return true
	default:
		return false
	}
}

// TriggerTap simulates a primary tray icon tap when supported.
func (b *HeadlessBackend) TriggerTap() bool {
	b.mu.Lock()
	fn := b.onTapped
	b.mu.Unlock()
	if fn == nil {
		return false
	}
	fn()
	return true
}
