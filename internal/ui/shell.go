package ui

import (
	"fmt"
	"image"
	"image/color"
	"sync"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"maiclock/internal/ipc"
	"maiclock/internal/model"
)

const (
	// TimerRedrawInterval ticks visible running countdown timers at ~1 Hz.
	TimerRedrawInterval = time.Second
	// StopwatchRedrawInterval ticks visible running stopwatches at ~10 Hz.
	StopwatchRedrawInterval = 100 * time.Millisecond
)

// NextRedrawInterval reports how soon the next automatic visual redraw should
// occur for the active tab and state. It returns 0 when no periodic redraw is
// needed so idle windows schedule zero frames.
func NextRedrawInterval(tab TabID, st model.State) time.Duration {
	switch tab {
	case TabTimer:
		for _, t := range st.Timers {
			if t.State == model.StateRunning {
				return TimerRedrawInterval
			}
		}
	case TabStopwatch:
		for _, sw := range st.Stopwatches {
			if sw.State == model.StateRunning {
				return StopwatchRedrawInterval
			}
		}
	}
	return 0
}

// ShellConfig configures a Shell instance.
type ShellConfig struct {
	Version       string
	Shaper        LoadedShaper
	InitialSnap   ipc.StateSnapshot
	OnCommand     func(cmd string, params any) error
	OnCloseWindow func()
	OnQuitDaemon  func()
}

// Shell renders and handles interaction for MAIClock's pure-Gio window shell.
type Shell struct {
	version       string
	shaper        LoadedShaper
	onCommand     func(cmd string, params any) error
	onCloseWindow func()
	onQuitDaemon  func()

	mu         sync.RWMutex
	snap       ipc.StateSnapshot
	snapMonoAt time.Time

	activeTab     TabID
	menuOpen      bool
	activeOverlay OverlayID
	selectedIdx   [TabCount]int
	inputFocused  bool
	lastError     string

	keyTag     int
	keyFilters []event.Filter

	tabClicks         [TabCount]widget.Clickable
	menuBtnClick      widget.Clickable
	backdropClick     widget.Clickable
	menuItemClicks    [4]widget.Clickable
	addBtnClick       widget.Clickable
	stopSoundClick    widget.Clickable
	overlayCloseClick widget.Clickable
	list              widget.List
	itemClicks        []widget.Clickable
	clearFocusPending bool

	// Timer tab state (Presets, Manual H:M:S composer, Multi-timer cards, Inline edit).
	presetClicks         [model.NumPresets]widget.Clickable
	presetEditMode       bool
	presetEditBtn        widget.Clickable
	presetSaveBtn        widget.Clickable
	presetDefaultBtn     widget.Clickable
	presetCancelBtn      widget.Clickable
	presetEditors        [model.NumPresets]widget.Editor
	hoursEditor          widget.Editor
	minsEditor           widget.Editor
	secsEditor           widget.Editor
	timerLabelEditor     widget.Editor
	timerSoundID         string
	composerSoundClicks  [4]widget.Clickable
	composerTestSoundBtn widget.Clickable
	manualStartBtn       widget.Clickable
	manualAddBtn         widget.Clickable
	timerCards           []timerCardWidgets
	editingTimerID       string
	editLabelEditor      widget.Editor
	editHoursEditor      widget.Editor
	editMinsEditor       widget.Editor
	editSecsEditor       widget.Editor
	editSoundID          string
	editSoundClicks      [4]widget.Clickable
	editSaveBtn          widget.Clickable
	editCancelBtn        widget.Clickable

	themeClicks   [4]widget.Clickable
	accentClicks  [5]widget.Clickable
	densityClicks [3]widget.Clickable
	scaleClicks   [3]widget.Clickable
}

// NewShell constructs a Shell with default state fallback and prebuilt key filters.
func NewShell(cfg ShellConfig) *Shell {
	snap := cfg.InitialSnap
	if snap.State.Settings.Validate() != nil {
		snap.State = model.DefaultState()
	}
	if snap.ServerNow.IsZero() {
		snap.ServerNow = time.Now()
	}
	s := &Shell{
		version:       cfg.Version,
		shaper:        cfg.Shaper,
		onCommand:     cfg.OnCommand,
		onCloseWindow: cfg.OnCloseWindow,
		onQuitDaemon:  cfg.OnQuitDaemon,
		snap:          snap,
		snapMonoAt:    time.Now(),
		activeTab:     TabTimer,
		keyFilters:    globalKeyFilters(),
	}
	s.list.Axis = layout.Vertical
	s.initTimerTabWidgets()
	if s.version == "" {
		s.version = "dev"
	}
	return s
}

// SetSnapshot updates the displayed daemon state snapshot (safe from IPC goroutines).
func (s *Shell) SetSnapshot(snap ipc.StateSnapshot) {
	if snap.State.Settings.Validate() != nil {
		snap.State.Settings = model.DefaultSettings()
	}
	if snap.ServerNow.IsZero() {
		snap.ServerNow = time.Now()
	}
	s.mu.Lock()
	s.snap = snap
	s.snapMonoAt = time.Now()
	s.clampSelectionLocked()
	s.mu.Unlock()
}

// Snapshot returns a copy of the current StateSnapshot and monotonic clock receipt time.
func (s *Shell) Snapshot() (ipc.StateSnapshot, time.Time) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap, s.snapMonoAt
}

// ActiveTab returns the currently visible tab.
func (s *Shell) ActiveTab() TabID { return s.activeTab }

// SetActiveTab selects the active tab and closes any open 3-dot menu.
func (s *Shell) SetActiveTab(tab TabID) {
	if tab < TabTimer || tab >= TabCount {
		tab = TabTimer
	}
	s.activeTab = tab
	s.menuOpen = false
	s.clearFocusPending = true
	s.mu.Lock()
	s.clampSelectionLocked()
	s.mu.Unlock()
}

// MenuOpen reports whether the 3-dot menu popover is currently visible.
func (s *Shell) MenuOpen() bool { return s.menuOpen }

// ActiveOverlay returns the open modal overlay, or OverlayNone.
func (s *Shell) ActiveOverlay() OverlayID { return s.activeOverlay }

// SetInputFocused controls whether single-key shortcuts are suppressed.
func (s *Shell) SetInputFocused(focused bool) { s.inputFocused = focused }

// SelectedIndex returns the active selection index for tab.
func (s *Shell) SelectedIndex(tab TabID) int {
	if tab < 0 || tab >= TabCount {
		return 0
	}
	s.mu.RLock()
	idx := s.selectedIdx[tab]
	s.mu.RUnlock()
	return idx
}

func (s *Shell) setSelectedIndex(tab TabID, idx int) {
	if tab < 0 || tab >= TabCount {
		return
	}
	s.mu.Lock()
	s.selectedIdx[tab] = idx
	s.mu.Unlock()
}

// TabItemCount returns the number of items currently stored for tab.
func (s *Shell) TabItemCount(tab TabID) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return tabItemCount(s.snap.State, tab)
}

// TabLimit returns the configured maximum item limit for tab.
func (s *Shell) TabLimit(tab TabID) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return tabLimit(s.snap.State.Settings, tab)
}

// IsAtLimit reports whether tab has reached its configured limit.
func (s *Shell) IsAtLimit(tab TabID) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := s.snap.State
	return tabItemCount(st, tab) >= tabLimit(st.Settings, tab)
}

// LimitMessage returns the configured-limit banner text when tab is at limit, or "".
func (s *Shell) LimitMessage(tab TabID) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return limitMessage(s.snap.State, tab)
}

func tabItemCount(st model.State, tab TabID) int {
	switch tab {
	case TabTimer:
		return len(st.Timers)
	case TabStopwatch:
		return len(st.Stopwatches)
	case TabAlarms:
		return len(st.Alarms)
	case TabWorld:
		return len(st.World)
	default:
		return 0
	}
}

func tabLimit(settings model.Settings, tab TabID) int {
	switch tab {
	case TabTimer:
		return settings.MaxTimers
	case TabStopwatch:
		return settings.MaxStopwatches
	case TabAlarms:
		return settings.MaxAlarms
	case TabWorld:
		return settings.MaxWorld
	default:
		return settings.MaxTimers
	}
}

func limitMessage(st model.State, tab TabID) string {
	lim := tabLimit(st.Settings, tab)
	if tabItemCount(st, tab) >= lim {
		return fmt.Sprintf("Limit %d (change in Settings)", lim)
	}
	return ""
}

func (s *Shell) clampSelectionLocked() {
	for tab := TabTimer; tab < TabCount; tab++ {
		n := tabItemCount(s.snap.State, tab)
		if n <= 0 || s.selectedIdx[tab] < 0 {
			s.selectedIdx[tab] = 0
		} else if s.selectedIdx[tab] >= n {
			s.selectedIdx[tab] = n - 1
		}
	}
}

// ApplyAction executes a resolved keyboard shortcut or shell action.
func (s *Shell) ApplyAction(act Action) {
	switch act.Kind {
	case ActionSwitchTab:
		s.SetActiveTab(act.Tab)
	case ActionOpenSettings:
		s.menuOpen = false
		s.activeOverlay = OverlaySettings
	case ActionOpenHelp:
		s.menuOpen = false
		s.activeOverlay = OverlayHelp
	case ActionEscape:
		if s.menuOpen {
			s.menuOpen = false
			return
		}
		if s.presetEditMode {
			s.CancelPresetEdit()
			return
		}
		if s.editingTimerID != "" {
			s.CancelTimerEdit()
			return
		}
		if s.activeOverlay != OverlayNone {
			s.activeOverlay = OverlayNone
			return
		}
		if s.onCloseWindow != nil {
			s.onCloseWindow()
		}
	case ActionCloseWindow:
		if s.onCloseWindow != nil {
			s.onCloseWindow()
		}
	case ActionQuitApp:
		if s.onQuitDaemon != nil {
			s.onQuitDaemon()
		}
	case ActionSelectPrev:
		s.moveSelection(-1)
	case ActionSelectNext:
		s.moveSelection(1)
	case ActionAdd:
		s.handleAddAction()
	case ActionToggleStartPause:
		s.handleToggleAction()
	case ActionReset:
		s.handleResetAction()
	case ActionDelete:
		s.handleDeleteAction()
	case ActionLap:
		s.handleLapAction()
	}
}

func (s *Shell) moveSelection(delta int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := tabItemCount(s.snap.State, s.activeTab)
	if n <= 0 {
		s.selectedIdx[s.activeTab] = 0
		return
	}
	idx := s.selectedIdx[s.activeTab] + delta
	if idx < 0 {
		idx = 0
	} else if idx >= n {
		idx = n - 1
	}
	s.selectedIdx[s.activeTab] = idx
}

func (s *Shell) dispatchCmd(cmd string, params any) bool {
	if s.onCommand == nil {
		return true
	}
	if err := s.onCommand(cmd, params); err != nil {
		s.lastError = err.Error()
		return false
	}
	if cmd == ipc.CmdStopSound {
		s.mu.Lock()
		s.snap.SoundPlaying = false
		s.mu.Unlock()
	}
	s.lastError = ""
	return true
}

func (s *Shell) handleAddAction() {
	s.menuOpen = false
	snap, _ := s.Snapshot()
	if msg := limitMessage(snap.State, s.activeTab); msg != "" {
		s.lastError = msg
		return
	}
	switch s.activeTab {
	case TabTimer:
		if s.hasManualDurationInput() {
			s.SubmitManualTimer(true)
			return
		}
		dur := 5 * time.Minute
		if len(snap.State.Settings.Presets) > 1 && snap.State.Settings.Presets[1] > 0 {
			dur = snap.State.Settings.Presets[1]
		} else if snap.State.Settings.Presets[0] > 0 {
			dur = snap.State.Settings.Presets[0]
		}
		s.dispatchCmd(ipc.CmdTimerAdd, ipc.TimerAddParams{
			Label:   formatShortDuration(dur) + " Timer",
			Total:   dur,
			SoundID: normalizeTimerSoundID(s.timerSoundID),
		})
	case TabStopwatch:
		s.dispatchCmd(ipc.CmdStopwatchAdd, ipc.StopwatchAddParams{
			Label: fmt.Sprintf("Stopwatch %d", len(snap.State.Stopwatches)+1),
		})
	case TabAlarms:
		s.dispatchCmd(ipc.CmdAlarmAdd, ipc.AlarmAddParams{
			Label:  fmt.Sprintf("Alarm %d", len(snap.State.Alarms)+1),
			Hour:   8,
			Minute: 0,
		})
	case TabWorld:
		s.dispatchCmd(ipc.CmdWorldAdd, ipc.WorldAddParams{
			City: "UTC",
			TZ:   "UTC",
		})
	}
}

func (s *Shell) selectedItemID(st model.State, tab TabID) (string, bool) {
	idx := s.SelectedIndex(tab)
	switch tab {
	case TabTimer:
		if idx >= 0 && idx < len(st.Timers) {
			return st.Timers[idx].ID, true
		}
	case TabStopwatch:
		if idx >= 0 && idx < len(st.Stopwatches) {
			return st.Stopwatches[idx].ID, true
		}
	case TabAlarms:
		if idx >= 0 && idx < len(st.Alarms) {
			return st.Alarms[idx].ID, true
		}
	case TabWorld:
		if idx >= 0 && idx < len(st.World) {
			return st.World[idx].ID, true
		}
	}
	return "", false
}

func (s *Shell) handleToggleAction() {
	snap, _ := s.Snapshot()
	id, ok := s.selectedItemID(snap.State, s.activeTab)
	if !ok {
		return
	}
	switch s.activeTab {
	case TabTimer:
		s.dispatchCmd(ipc.CmdTimerToggle, ipc.IDParams{ID: id})
	case TabStopwatch:
		s.dispatchCmd(ipc.CmdStopwatchToggle, ipc.IDParams{ID: id})
	case TabAlarms:
		s.dispatchCmd(ipc.CmdAlarmToggle, ipc.AlarmToggleParams{ID: id})
	}
}

func (s *Shell) handleResetAction() {
	snap, _ := s.Snapshot()
	id, ok := s.selectedItemID(snap.State, s.activeTab)
	if !ok {
		return
	}
	switch s.activeTab {
	case TabTimer:
		s.dispatchCmd(ipc.CmdTimerReset, ipc.IDParams{ID: id})
	case TabStopwatch:
		s.dispatchCmd(ipc.CmdStopwatchReset, ipc.IDParams{ID: id})
	}
}

func (s *Shell) handleDeleteAction() {
	snap, _ := s.Snapshot()
	id, ok := s.selectedItemID(snap.State, s.activeTab)
	if !ok {
		return
	}
	switch s.activeTab {
	case TabTimer:
		s.dispatchCmd(ipc.CmdTimerDelete, ipc.IDParams{ID: id})
	case TabStopwatch:
		s.dispatchCmd(ipc.CmdStopwatchDelete, ipc.IDParams{ID: id})
	case TabAlarms:
		s.dispatchCmd(ipc.CmdAlarmDelete, ipc.IDParams{ID: id})
	case TabWorld:
		s.dispatchCmd(ipc.CmdWorldDelete, ipc.IDParams{ID: id})
	}
}

func (s *Shell) handleLapAction() {
	if s.activeTab != TabStopwatch {
		return
	}
	snap, _ := s.Snapshot()
	id, ok := s.selectedItemID(snap.State, TabStopwatch)
	if !ok {
		return
	}
	s.dispatchCmd(ipc.CmdStopwatchLap, ipc.IDParams{ID: id})
}

func (s *Shell) updateSettings(mut func(*model.Settings)) {
	snap, _ := s.Snapshot()
	next := snap.State.Settings
	mut(&next)
	if err := next.Validate(); err != nil {
		s.lastError = err.Error()
		return
	}
	// Apply optimistically so UI reflects immediately even before IPC echo.
	s.mu.Lock()
	s.snap.State.Settings = next
	s.mu.Unlock()
	s.dispatchCmd(ipc.CmdSettingsUpdate, next)
}

func (s *Shell) processClicks(gtx layout.Context) {
	if s.menuBtnClick.Clicked(gtx) {
		s.menuOpen = !s.menuOpen
	}
	if s.backdropClick.Clicked(gtx) {
		s.menuOpen = false
		s.activeOverlay = OverlayNone
	}
	if s.overlayCloseClick.Clicked(gtx) {
		s.activeOverlay = OverlayNone
	}
	if s.stopSoundClick.Clicked(gtx) {
		s.dispatchCmd(ipc.CmdStopSound, nil)
	}
	if s.addBtnClick.Clicked(gtx) {
		s.handleAddAction()
	}

	overlays := [4]OverlayID{OverlaySettings, OverlayShortcuts, OverlayHelp, OverlayAbout}
	for i := range s.menuItemClicks {
		if s.menuItemClicks[i].Clicked(gtx) {
			s.menuOpen = false
			s.activeOverlay = overlays[i]
		}
	}

	for i := range s.tabClicks {
		if s.tabClicks[i].Clicked(gtx) {
			s.SetActiveTab(TabID(i))
		}
	}

	themes := [4]model.Theme{model.ThemeMidnight, model.ThemeOLED, model.ThemeLight, model.ThemeGraphite}
	for i := range s.themeClicks {
		if s.themeClicks[i].Clicked(gtx) {
			t := themes[i]
			s.updateSettings(func(cfg *model.Settings) { cfg.Theme = t })
		}
	}
	for i := range s.accentClicks {
		if s.accentClicks[i].Clicked(gtx) && i < len(AccentSwatches) {
			hex := AccentSwatches[i].Hex
			s.updateSettings(func(cfg *model.Settings) { cfg.Accent = hex })
		}
	}
	densities := [3]model.Density{model.DensityCompact, model.DensityComfortable, model.DensitySpacious}
	for i := range s.densityClicks {
		if s.densityClicks[i].Clicked(gtx) {
			d := densities[i]
			s.updateSettings(func(cfg *model.Settings) { cfg.Density = d })
		}
	}
	scales := [3]model.TextScale{model.TextSmall, model.TextMedium, model.TextLarge}
	for i := range s.scaleClicks {
		if s.scaleClicks[i].Clicked(gtx) {
			sc := scales[i]
			s.updateSettings(func(cfg *model.Settings) { cfg.TextScale = sc })
		}
	}
	for i := range s.itemClicks {
		if s.itemClicks[i].Clicked(gtx) {
			s.setSelectedIndex(s.activeTab, i)
		}
	}
}

func (s *Shell) processKeyboard(gtx layout.Context, inputFocused bool) {
	keyArea := clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops)
	event.Op(gtx.Ops, &s.keyTag)
	for {
		ev, ok := gtx.Event(s.keyFilters...)
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok {
			act := MatchShortcut(ke, inputFocused)
			if act.Kind != ActionNone {
				s.ApplyAction(act)
			}
		}
	}
	keyArea.Pop()
}

// Layout draws the complete MAIClock window shell and handles input and redraw scheduling.
func (s *Shell) Layout(gtx layout.Context) layout.Dimensions {
	s.processClicks(gtx)
	s.processTimerClicks(gtx)
	if s.clearFocusPending {
		s.clearFocusPending = false
		gtx.Execute(key.FocusCmd{Tag: nil})
	}

	snap, snapAt := s.Snapshot()
	pal, met := ResolveTheme(snap.State.Settings)
	estimatedNow := snap.ServerNow.Add(time.Since(snapAt))

	// Base flat background fill.
	paint.FillShape(gtx.Ops, pal.Bg, clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Op())

	layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutTopBar(gtx, pal, met, snap)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return drawHairline(gtx, pal.Border)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.layoutContent(gtx, pal, met, snap, estimatedNow)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return drawHairline(gtx, pal.Border)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutTabBar(gtx, pal, met, snap.State)
				}),
			)
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if s.menuOpen {
				return s.layoutMenuPopover(gtx, pal, met)
			}
			return layout.Dimensions{}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if s.activeOverlay != OverlayNone {
				return s.layoutOverlay(gtx, pal, met, snap.State.Settings)
			}
			return layout.Dimensions{}
		}),
	)

	// Process global shortcuts after child editors so text inputs consume
	// navigation/delete/enter keys first and suppress single-key shortcuts.
	editorFocused := s.inputFocused || s.hasFocusedEditor(gtx)
	s.processKeyboard(gtx, editorFocused)
	if s.clearFocusPending {
		s.clearFocusPending = false
		gtx.Execute(key.FocusCmd{Tag: nil})
	}

	// Schedule next visual frame ONLY when the active tab has an actively ticking item.
	if interval := NextRedrawInterval(s.activeTab, snap.State); interval > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(interval)})
	}

	return layout.Dimensions{Size: gtx.Constraints.Max}
}

func (s *Shell) layoutTopBar(gtx layout.Context, pal Palette, met Metrics, snap ipc.StateSnapshot) layout.Dimensions {
	count := tabItemCount(snap.State, s.activeTab)
	lim := tabLimit(snap.State.Settings, s.activeTab)
	atLimit := count >= lim

	fillRect(gtx.Ops, image.Point{X: gtx.Constraints.Max.X, Y: gtx.Dp(met.TopBarHeight)}, pal.Surface)

	return layout.Inset{
		Left:   met.OuterPad,
		Right:  met.OuterPad,
		Top:    met.Gap,
		Bottom: met.Gap,
	}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Title, pal.Text, text.Start, 1, "MAIClock")
			}),
			layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				badge := fmt.Sprintf("%s %d/%d", s.activeTab.String(), count, lim)
				return s.layoutPillTag(gtx, pal.Elevated, pal.Border, pal.TextMuted, met, badge)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X}}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !snap.SoundPlaying {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: met.Gap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.stopSoundClick, true, pal.Danger, nrgba(0xFF, 0xFF, 0xFF, 0xFF), color.NRGBA{}, met, "Mute")
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				bg, fg := pal.Accent, pal.AccentFg
				if atLimit {
					bg, fg = pal.DisabledBg, pal.DisabledText
				}
				return layout.Inset{Right: met.Gap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.addBtnClick, !atLimit, bg, fg, color.NRGBA{}, met, "+ Add")
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.layoutMenuButton(gtx, pal, met)
			}),
		)
	})
}

func (s *Shell) layoutMenuButton(gtx layout.Context, pal Palette, met Metrics) layout.Dimensions {
	bg := pal.Elevated
	border := pal.Border
	if s.menuOpen {
		bg = pal.AccentSoft
		border = pal.Accent
	}
	btnSize := gtx.Dp(unit.Dp(34))
	radius := gtx.Dp(met.CornerRadius)
	return s.menuBtnClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		sz := image.Point{X: btnSize, Y: btnSize}
		fillRRect(gtx.Ops, sz, radius, bg)
		strokeRRect(gtx.Ops, sz, radius, 1, border)

		dotR := max(2, btnSize/16)
		cx := btnSize / 2
		for _, cy := range []int{btnSize/2 - btnSize/5, btnSize / 2, btnSize/2 + btnSize/5} {
			r := image.Rect(cx-dotR, cy-dotR, cx+dotR, cy+dotR)
			paint.FillShape(gtx.Ops, pal.Text, clip.Ellipse(r).Op(gtx.Ops))
		}
		return layout.Dimensions{Size: sz}
	})
}

func (s *Shell) layoutContent(gtx layout.Context, pal Palette, met Metrics, snap ipc.StateSnapshot, now time.Time) layout.Dimensions {
	count := tabItemCount(snap.State, s.activeTab)
	lim := tabLimit(snap.State.Settings, s.activeTab)
	limitBanner := ""
	if count >= lim {
		limitBanner = fmt.Sprintf("Limit %d (change in Settings)", lim)
	}
	if s.editingTimerID != "" {
		found := false
		for _, t := range snap.State.Timers {
			if t.ID == s.editingTimerID {
				found = true
				break
			}
		}
		if !found {
			s.editingTimerID = ""
		}
	}

	return layout.UniformInset(met.OuterPad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if limitBanner == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: met.Gap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return s.layoutBanner(gtx, pal.Warning, pal.Surface, pal.Text, met, limitBanner)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if s.lastError == "" || s.lastError == limitBanner {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: met.Gap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return s.layoutBanner(gtx, pal.Danger, pal.Surface, pal.Danger, met, s.lastError)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if s.activeTab == TabTimer {
					s.list.Gap = gtx.Dp(met.Gap)
					totalRows := s.timerTabListCount(snap.State)
					return s.list.Layout(gtx, totalRows, func(gtx layout.Context, row int) layout.Dimensions {
						return s.layoutTimerListRow(gtx, pal, met, snap, now, row)
					})
				}
				if count == 0 {
					return s.layoutEmptyState(gtx, pal, met)
				}
				s.ensureItemClicks(count)
				s.list.Gap = gtx.Dp(met.Gap)
				return s.list.Layout(gtx, count, func(gtx layout.Context, idx int) layout.Dimensions {
					selected := idx == s.SelectedIndex(s.activeTab)
					return s.itemClicks[idx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return s.layoutTabItemCard(gtx, pal, met, snap.State, now, idx, selected)
					})
				})
			}),
		)
	})
}

func (s *Shell) ensureItemClicks(n int) {
	if cap(s.itemClicks) < n {
		s.itemClicks = make([]widget.Clickable, n)
		return
	}
	s.itemClicks = s.itemClicks[:n]
}

func (s *Shell) layoutBanner(gtx layout.Context, borderCol, bg, fg color.NRGBA, met Metrics, msg string) layout.Dimensions {
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: met.Gap, Bottom: met.Gap, Left: met.CardPad, Right: met.CardPad}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return s.paintText(gtx, s.shaper.Bold, met.Caption, fg, text.Start, 2, msg)
	})
	call := m.Stop()
	sz := image.Point{X: gtx.Constraints.Max.X, Y: dims.Size.Y}
	radius := gtx.Dp(met.CornerRadius)
	fillRRect(gtx.Ops, sz, radius, bg)
	strokeRRect(gtx.Ops, sz, radius, 1, borderCol)
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

func (s *Shell) layoutEmptyState(gtx layout.Context, pal Palette, met Metrics) layout.Dimensions {
	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(met.CardPad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		title := fmt.Sprintf("No %s items yet", s.activeTab.String())
		hint := emptyHintForTab(s.activeTab)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.Text, text.Start, 1, title)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Regular, met.Body, pal.TextMuted, text.Start, 4, hint)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.Accent, text.Start, 2, "Shortcuts: Ctrl+N Add · Space Start/Pause · Ctrl+1..4 Switch Tabs")
			}),
		)
	})
	call := m.Stop()
	sz := image.Point{X: gtx.Constraints.Max.X, Y: dims.Size.Y}
	radius := gtx.Dp(met.CornerRadius)
	fillRRect(gtx.Ops, sz, radius, pal.Surface)
	strokeRRect(gtx.Ops, sz, radius, 1, pal.Border)
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

func emptyHintForTab(tab TabID) string {
	switch tab {
	case TabTimer:
		return "Add multiple concurrent countdown timers. Running timers trigger desktop notifications and alert sounds even when this window is closed."
	case TabStopwatch:
		return "Track independent stopwatches with lap history at up to 10 Hz while visible."
	case TabAlarms:
		return "Schedule one-shot or repeating weekly alarms handled by the background scheduler."
	case TabWorld:
		return "Keep key cities and IANA time zones visible at a glance."
	default:
		return ""
	}
}

func (s *Shell) layoutTabItemCard(gtx layout.Context, pal Palette, met Metrics, st model.State, now time.Time, idx int, selected bool) layout.Dimensions {
	pad := met.CardPad
	if met.SlimCards {
		pad = unit.Dp(8)
	}

	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(pad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		switch s.activeTab {
		case TabStopwatch:
			return s.layoutStopwatchCardBody(gtx, pal, met, st.Stopwatches[idx], now)
		case TabAlarms:
			return s.layoutAlarmCardBody(gtx, pal, met, st.Alarms[idx], st.Settings.TimeFormat24h)
		case TabWorld:
			return s.layoutWorldCardBody(gtx, pal, met, st.World[idx], now, st.Settings.TimeFormat24h)
		default:
			return layout.Dimensions{}
		}
	})
	call := m.Stop()

	sz := image.Point{X: gtx.Constraints.Max.X, Y: dims.Size.Y}
	radius := gtx.Dp(met.CornerRadius)
	fillRRect(gtx.Ops, sz, radius, pal.Surface)
	borderCol := pal.Border
	borderW := float32(1)
	if selected {
		borderCol = pal.Accent
		borderW = 1.5
	}
	strokeRRect(gtx.Ops, sz, radius, borderW, borderCol)
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

func (s *Shell) layoutStopwatchCardBody(gtx layout.Context, pal Palette, met Metrics, sw model.Stopwatch, now time.Time) layout.Dimensions {
	elapsed := sw.Accum
	if sw.State == model.StateRunning {
		if d := now.Sub(sw.StartedAt); d > 0 {
			elapsed += d
		}
	}
	label := sw.Label
	if label == "" {
		label = "Stopwatch"
	}
	sub := fmt.Sprintf("%s · %d laps", string(sw.State), len(sw.Laps))
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.Text, text.Start, 1, label)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Regular, met.Caption, stateColor(pal, sw.State), text.Start, 1, sub)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Title, pal.Text, text.End, 1, formatStopwatch(elapsed))
		}),
	)
}

func (s *Shell) layoutAlarmCardBody(gtx layout.Context, pal Palette, met Metrics, a model.Alarm, use24h bool) layout.Dimensions {
	title := formatAlarmClock(a.Hour, a.Minute, use24h)
	label := a.Label
	if label == "" {
		label = "Alarm"
	}
	status := "Off"
	statusCol := pal.TextMuted
	if a.Enabled {
		status = "On"
		statusCol = pal.Accent
	}
	sub := fmt.Sprintf("%s · %s", label, formatDaysSummary(a.Days))
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Bold, met.Title, pal.Text, text.Start, 1, title)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 1, sub)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutPillTag(gtx, pal.Elevated, statusCol, statusCol, met, status)
		}),
	)
}

func (s *Shell) layoutWorldCardBody(gtx layout.Context, pal Palette, met Metrics, wc model.WorldClock, now time.Time, use24h bool) layout.Dimensions {
	loc, err := wc.Location()
	timeStr := "--:--"
	zoneSub := wc.TZ
	if err == nil {
		localNow := now.In(loc)
		if use24h {
			timeStr = localNow.Format("15:04")
		} else {
			timeStr = localNow.Format("3:04 PM")
		}
		abbr, offset := localNow.Zone()
		zoneSub = fmt.Sprintf("%s · %s (UTC%+d)", wc.TZ, abbr, offset/3600)
	}
	city := wc.City
	if wc.Country != "" {
		city = wc.City + ", " + wc.Country
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.Text, text.Start, 1, city)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 1, zoneSub)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Title, pal.Text, text.End, 1, timeStr)
		}),
	)
}

func (s *Shell) layoutTabBar(gtx layout.Context, pal Palette, met Metrics, st model.State) layout.Dimensions {
	barH := gtx.Dp(met.TabBarHeight)
	fillRect(gtx.Ops, image.Point{X: gtx.Constraints.Max.X, Y: barH}, pal.Surface)

	children := make([]layout.FlexChild, 0, TabCount)
	for tab := TabTimer; tab < TabCount; tab++ {
		t := tab
		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return s.layoutTabButton(gtx, pal, met, st, t, barH)
		}))
	}
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
}

func (s *Shell) layoutTabButton(gtx layout.Context, pal Palette, met Metrics, st model.State, tab TabID, barH int) layout.Dimensions {
	active := s.activeTab == tab
	col := pal.TextMuted
	if active {
		col = pal.Accent
	}
	count := tabItemCount(st, tab)
	label := tab.String()
	if count > 0 {
		label = fmt.Sprintf("%s (%d)", label, count)
	}

	return s.tabClicks[tab].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		w := gtx.Constraints.Max.X
		if w <= 0 {
			w = gtx.Dp(80)
		}
		sz := image.Point{X: w, Y: barH}
		if active {
			// Flat vector active indicator bar across the top edge of the selected tab.
			fillRect(gtx.Ops, image.Point{X: w, Y: max(2, gtx.Dp(2.5))}, pal.Accent)
		}

		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					iconPx := gtx.Dp(18)
					drawTabIcon(gtx.Ops, tab, iconPx, col)
					return layout.Dimensions{Size: image.Point{X: iconPx, Y: iconPx}}
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					fnt := s.shaper.Regular
					if active {
						fnt = s.shaper.Bold
					}
					return s.paintText(gtx, fnt, met.Caption, col, text.Middle, 1, label)
				}),
			)
		})
		return layout.Dimensions{Size: sz}
	})
}

func (s *Shell) layoutMenuPopover(gtx layout.Context, pal Palette, met Metrics) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return s.backdropClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.NE.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{
					Top:   met.TopBarHeight + unit.Dp(4),
					Right: met.OuterPad,
				}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					cardGtx := gtx
					cardGtx.Constraints.Min = image.Point{}
					cardGtx.Constraints.Max.X = min(gtx.Dp(210), gtx.Constraints.Max.X-gtx.Dp(met.OuterPad)*2)

					m := op.Record(cardGtx.Ops)
					items := []struct {
						label string
						hint  string
					}{
						{"Settings", "Ctrl+,"},
						{"Keyboard shortcuts", ""},
						{"Help", "F1"},
						{"About", ""},
					}
					dims := layout.UniformInset(unit.Dp(6)).Layout(cardGtx, func(gtx layout.Context) layout.Dimensions {
						var kids []layout.FlexChild
						for i, it := range items {
							idx := i
							entry := it
							kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return s.menuItemClicks[idx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Top: 8, Bottom: 8, Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
											layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												return s.paintText(gtx, s.shaper.Regular, met.Body, pal.Text, text.Start, 1, entry.label)
											}),
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												if entry.hint == "" {
													return layout.Dimensions{}
												}
												return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.End, 1, entry.hint)
											}),
										)
									})
								})
							}))
						}
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
					})
					call := m.Stop()
					radius := gtx.Dp(met.CornerRadius)
					fillRRect(gtx.Ops, dims.Size, radius, pal.Elevated)
					strokeRRect(gtx.Ops, dims.Size, radius, 1, pal.Border)
					call.Add(gtx.Ops)
					return dims
				})
			})
		}),
	)
}

func (s *Shell) layoutOverlay(gtx layout.Context, pal Palette, met Metrics, settings model.Settings) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return s.backdropClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				fillRect(gtx.Ops, gtx.Constraints.Max, pal.Backdrop)
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				maxW := min(gtx.Dp(380), gtx.Constraints.Max.X-gtx.Dp(met.OuterPad)*2)
				maxH := gtx.Constraints.Max.Y - gtx.Dp(met.OuterPad)*2
				cardGtx := gtx
				cardGtx.Constraints.Min = image.Point{X: maxW}
				cardGtx.Constraints.Max = image.Point{X: maxW, Y: maxH}

				m := op.Record(cardGtx.Ops)
				dims := layout.UniformInset(met.CardPad).Layout(cardGtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return s.paintText(gtx, s.shaper.Bold, met.Title, pal.Text, text.Start, 1, s.activeOverlay.String())
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return s.layoutPillButton(gtx, &s.overlayCloseClick, true, pal.Elevated, pal.Text, pal.Border, met, "Close (Esc)")
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return drawHairline(gtx, pal.Border)
						}),
						layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.layoutOverlayBody(gtx, pal, met, settings)
						}),
					)
				})
				call := m.Stop()
				radius := gtx.Dp(met.CornerRadius)
				fillRRect(gtx.Ops, dims.Size, radius, pal.Surface)
				strokeRRect(gtx.Ops, dims.Size, radius, 1, pal.Border)
				call.Add(gtx.Ops)
				return dims
			})
		}),
	)
}

func (s *Shell) layoutOverlayBody(gtx layout.Context, pal Palette, met Metrics, settings model.Settings) layout.Dimensions {
	switch s.activeOverlay {
	case OverlaySettings:
		return s.layoutSettingsOverlay(gtx, pal, met, settings)
	case OverlayShortcuts:
		return s.layoutShortcutsOverlay(gtx, pal, met)
	case OverlayHelp:
		return s.layoutTextOverlay(gtx, pal, met, []string{
			"MAIClock runs a lightweight daemon in the background so your timers, alarms, notifications, and sounds keep running after closing this window.",
			"Closing this window (Esc or Ctrl+Q) frees the Gio window and GPU memory while keeping the tray menu active.",
			"Use Ctrl+Shift+Q or Tray -> Quit to stop the background daemon completely.",
			"CLI flags: --show, --hide, --start-timer 5m --label Tea, --status, --stop-sound, --quit.",
		})
	case OverlayAbout:
		return s.layoutTextOverlay(gtx, pal, met, []string{
			fmt.Sprintf("MAIClock (Model AI Clock) %s", s.version),
			"RAM-first multi-timer desktop clock built with Go and pure Gio.",
			"Window shell: Phase 6 (theme, tabs, 3-dots menu, keyboard shortcut framework, zero idle frames).",
		})
	default:
		return layout.Dimensions{}
	}
}

func (s *Shell) layoutSettingsOverlay(gtx layout.Context, pal Palette, met Metrics, settings model.Settings) layout.Dimensions {
	themes := []struct {
		label string
		val   model.Theme
	}{
		{"Midnight", model.ThemeMidnight},
		{"OLED", model.ThemeOLED},
		{"Light", model.ThemeLight},
		{"Graphite", model.ThemeGraphite},
	}
	densities := []struct {
		label string
		val   model.Density
	}{
		{"Compact", model.DensityCompact},
		{"Comfy", model.DensityComfortable},
		{"Spacious", model.DensitySpacious},
	}
	scales := []model.TextScale{model.TextSmall, model.TextMedium, model.TextLarge}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Theme")
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var kids []layout.FlexChild
			for i, t := range themes {
				idx := i
				opt := t
				selected := settings.Theme == opt.val
				kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					bg, fg, bdr := pal.Elevated, pal.Text, pal.Border
					if selected {
						bg, fg, bdr = pal.Accent, pal.AccentFg, pal.Accent
					}
					return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.themeClicks[idx], true, bg, fg, bdr, met, opt.label)
					})
				}))
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, kids...)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Accent")
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var kids []layout.FlexChild
			for i, sw := range AccentSwatches {
				idx := i
				entry := sw
				selected := settings.Accent == entry.Hex
				kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					col, _ := ParseHexColor(entry.Hex)
					fg := pal.AccentFg
					if relativeLuminance(col) <= 0.34 {
						fg = nrgba(0xFF, 0xFF, 0xFF, 0xFF)
					} else {
						fg = nrgba(0x09, 0x0D, 0x12, 0xFF)
					}
					bdr := pal.Border
					if selected {
						bdr = pal.Text
					}
					return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.accentClicks[idx], true, col, fg, bdr, met, entry.Name)
					})
				}))
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, kids...)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Density")
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var kids []layout.FlexChild
			for i, d := range densities {
				idx := i
				opt := d
				selected := settings.Density == opt.val
				kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					bg, fg, bdr := pal.Elevated, pal.Text, pal.Border
					if selected {
						bg, fg, bdr = pal.Accent, pal.AccentFg, pal.Accent
					}
					return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.densityClicks[idx], true, bg, fg, bdr, met, opt.label)
					})
				}))
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, kids...)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Text Size")
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var kids []layout.FlexChild
			for i, sc := range scales {
				idx := i
				opt := sc
				selected := settings.TextScale == opt
				kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					bg, fg, bdr := pal.Elevated, pal.Text, pal.Border
					if selected {
						bg, fg, bdr = pal.Accent, pal.AccentFg, pal.Accent
					}
					return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.scaleClicks[idx], true, bg, fg, bdr, met, string(opt))
					})
				}))
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, kids...)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			info := fmt.Sprintf("Limits: Timers %d · Stopwatch %d · Alarms %d · World %d (full editor in Phase 9)",
				settings.MaxTimers, settings.MaxStopwatches, settings.MaxAlarms, settings.MaxWorld)
			return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 2, info)
		}),
	)
}

func (s *Shell) layoutShortcutsOverlay(gtx layout.Context, pal Palette, met Metrics) layout.Dimensions {
	entries := shortcutCatalog
	kids := make([]layout.FlexChild, 0, len(entries))
	for _, e := range entries {
		entry := e
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: 5}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return s.layoutPillTag(gtx, pal.Elevated, pal.Border, pal.Accent, met, entry.Keys)
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.Text, text.Start, 2, entry.Description)
					}),
				)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
}

func (s *Shell) layoutTextOverlay(gtx layout.Context, pal Palette, met Metrics, lines []string) layout.Dimensions {
	kids := make([]layout.FlexChild, 0, len(lines))
	for _, line := range lines {
		txt := line
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: met.Gap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Regular, met.Body, pal.TextMuted, text.Start, 4, txt)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
}

func (s *Shell) layoutPillButton(gtx layout.Context, click *widget.Clickable, enabled bool, bg, fg, border color.NRGBA, met Metrics, label string) layout.Dimensions {
	draw := func(gtx layout.Context) layout.Dimensions {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Top: 6, Bottom: 6, Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Caption, fg, text.Middle, 1, label)
		})
		call := m.Stop()
		radius := gtx.Dp(met.ButtonRadius)
		fillRRect(gtx.Ops, dims.Size, radius, bg)
		if border.A > 0 {
			strokeRRect(gtx.Ops, dims.Size, radius, 1, border)
		}
		call.Add(gtx.Ops)
		return dims
	}
	if !enabled {
		return draw(gtx)
	}
	return click.Layout(gtx, draw)
}

func (s *Shell) layoutPillTag(gtx layout.Context, bg, border, fg color.NRGBA, met Metrics, label string) layout.Dimensions {
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 3, Bottom: 3, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return s.paintText(gtx, s.shaper.Bold, met.Caption, fg, text.Middle, 1, label)
	})
	call := m.Stop()
	radius := gtx.Dp(met.ButtonRadius)
	fillRRect(gtx.Ops, dims.Size, radius, bg)
	if border.A > 0 {
		strokeRRect(gtx.Ops, dims.Size, radius, 1, border)
	}
	call.Add(gtx.Ops)
	return dims
}

func (s *Shell) paintText(gtx layout.Context, fnt font.Font, size unit.Sp, col color.NRGBA, align text.Alignment, maxLines int, txt string) layout.Dimensions {
	if s.shaper.Shaper == nil {
		// Defensive fallback if Layout is invoked with a zero Shell without NewShell.
		return layout.Dimensions{Size: image.Point{X: min(gtx.Constraints.Max.X, 40), Y: gtx.Sp(size)}}
	}
	m := op.Record(gtx.Ops)
	paint.ColorOp{Color: col}.Add(gtx.Ops)
	mat := m.Stop()

	lbl := widget.Label{
		Alignment: align,
		MaxLines:  maxLines,
	}
	return lbl.Layout(gtx, s.shaper.Shaper, fnt, size, txt, mat)
}

func fillRect(ops *op.Ops, size image.Point, col color.NRGBA) {
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	paint.FillShape(ops, col, clip.Rect(image.Rectangle{Max: size}).Op())
}

func fillRRect(ops *op.Ops, size image.Point, radius int, col color.NRGBA) {
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	radius = min(radius, min(size.X, size.Y)/2)
	paint.FillShape(ops, col, clip.UniformRRect(image.Rectangle{Max: size}, radius).Op(ops))
}

func strokeRRect(ops *op.Ops, size image.Point, radius int, width float32, col color.NRGBA) {
	if size.X <= 0 || size.Y <= 0 || col.A == 0 {
		return
	}
	radius = min(radius, min(size.X, size.Y)/2)
	path := clip.UniformRRect(image.Rectangle{Max: size}, radius).Path(ops)
	paint.FillShape(ops, col, clip.Stroke{Path: path, Width: width}.Op())
}

func drawHairline(gtx layout.Context, col color.NRGBA) layout.Dimensions {
	w := gtx.Constraints.Max.X
	if w <= 0 {
		return layout.Dimensions{}
	}
	fillRect(gtx.Ops, image.Point{X: w, Y: 1}, col)
	return layout.Dimensions{Size: image.Point{X: w, Y: 1}}
}

// drawTabIcon renders simple flat vector icons for the 4 bottom tabs using Gio paths only.
func drawTabIcon(ops *op.Ops, tab TabID, px int, col color.NRGBA) {
	if px <= 4 {
		return
	}
	sz := float32(px)
	cx, cy := sz*0.5, sz*0.54
	r := sz * 0.34
	strokeW := max(float32(1.4), sz*0.09)

	strokeLine := func(x1, y1, x2, y2 float32) {
		var p clip.Path
		p.Begin(ops)
		p.MoveTo(f32.Pt(x1, y1))
		p.LineTo(f32.Pt(x2, y2))
		paint.FillShape(ops, col, clip.Stroke{Path: p.End(), Width: strokeW}.Op())
	}

	switch tab {
	case TabTimer:
		strokeCircle(ops, cx, cy, r, strokeW, col)
		strokeLine(cx, cy, cx, cy-r*0.58)
		strokeLine(cx, cy, cx+r*0.42, cy+r*0.18)
		strokeLine(cx-r*0.35, sz*0.1, cx+r*0.35, sz*0.1)
	case TabStopwatch:
		strokeCircle(ops, cx, cy+sz*0.04, r, strokeW, col)
		strokeLine(cx-r*0.3, sz*0.1, cx+r*0.3, sz*0.1)
		strokeLine(cx+r*0.7, cy-r*0.7, cx+r*0.95, cy-r*0.95)
		strokeLine(cx, cy+sz*0.04, cx+r*0.45, cy-r*0.4)
	case TabAlarms:
		var p clip.Path
		p.Begin(ops)
		p.MoveTo(f32.Pt(cx-r*0.85, cy+r*0.6))
		p.LineTo(f32.Pt(cx-r*0.65, cy-r*0.25))
		p.QuadTo(f32.Pt(cx, cy-r*1.15), f32.Pt(cx+r*0.65, cy-r*0.25))
		p.LineTo(f32.Pt(cx+r*0.85, cy+r*0.6))
		p.Close()
		paint.FillShape(ops, col, clip.Stroke{Path: p.End(), Width: strokeW}.Op())
		strokeLine(cx-r*0.25, cy+r*0.85, cx+r*0.25, cy+r*0.85)
	case TabWorld:
		strokeCircle(ops, cx, sz*0.5, r, strokeW, col)
		strokeLine(cx-r, sz*0.5, cx+r, sz*0.5)
		strokeLine(cx, sz*0.5-r, cx, sz*0.5+r)
	}
}

func strokeCircle(ops *op.Ops, cx, cy, r, width float32, col color.NRGBA) {
	const k = 0.55228475
	c := r * k
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(f32.Pt(cx, cy-r))
	p.CubeTo(f32.Pt(cx+c, cy-r), f32.Pt(cx+r, cy-c), f32.Pt(cx+r, cy))
	p.CubeTo(f32.Pt(cx+r, cy+c), f32.Pt(cx+c, cy+r), f32.Pt(cx, cy+r))
	p.CubeTo(f32.Pt(cx-c, cy+r), f32.Pt(cx-r, cy+c), f32.Pt(cx-r, cy))
	p.CubeTo(f32.Pt(cx-r, cy-c), f32.Pt(cx-c, cy-r), f32.Pt(cx, cy-r))
	p.Close()
	paint.FillShape(ops, col, clip.Stroke{Path: p.End(), Width: width}.Op())
}

func stateColor(pal Palette, st model.RunState) color.NRGBA {
	switch st {
	case model.StateRunning:
		return pal.Accent
	case model.StatePaused:
		return pal.Warning
	case model.StateFinished:
		return pal.Success
	default:
		return pal.TextMuted
	}
}

func formatCountdown(d time.Duration) string {
	d = max(0, d.Round(time.Second))
	h := int(d / time.Hour)
	m := int((d % time.Hour) / time.Minute)
	sec := int((d % time.Minute) / time.Second)
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%02d:%02d", m, sec)
}

func formatStopwatch(d time.Duration) string {
	d = max(0, d)
	tenths := int((d % time.Second) / (100 * time.Millisecond))
	h := int(d / time.Hour)
	m := int((d % time.Hour) / time.Minute)
	sec := int((d % time.Minute) / time.Second)
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d.%d", h, m, sec, tenths)
	}
	return fmt.Sprintf("%02d:%02d.%d", m, sec, tenths)
}

func formatShortDuration(d time.Duration) string {
	d = d.Round(time.Second)
	if d%time.Hour == 0 && d >= time.Hour {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	if d%time.Minute == 0 && d >= time.Minute {
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return d.String()
}

func formatAlarmClock(hour, minute int, use24h bool) string {
	if use24h {
		return fmt.Sprintf("%02d:%02d", hour, minute)
	}
	ampm := "AM"
	h := hour
	if h >= 12 {
		ampm = "PM"
	}
	h %= 12
	if h == 0 {
		h = 12
	}
	return fmt.Sprintf("%d:%02d %s", h, minute, ampm)
}

func formatDaysSummary(days model.Days) string {
	if days == 0 {
		return "Once"
	}
	if days == model.AllDays {
		return "Every day"
	}
	if days == model.Weekdays {
		return "Weekdays"
	}
	names := [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	out := ""
	for d := time.Sunday; d <= time.Saturday; d++ {
		if days.Has(d) {
			if out != "" {
				out += " "
			}
			out += names[d]
		}
	}
	return out
}
