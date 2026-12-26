package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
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

	"maiclock/assets"
	"maiclock/internal/ipc"
	"maiclock/internal/model"
	"maiclock/internal/update"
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

// UpdateStatusKind identifies the current state of the GUI update check.
type UpdateStatusKind int

const (
	UpdateIdle UpdateStatusKind = iota
	UpdateChecking
	UpdateUpToDate
	UpdateAvailable
	UpdateError
)

// UpdateStatus describes the latest update check state shown in the UI.
type UpdateStatus struct {
	Kind          UpdateStatusKind
	LatestVersion string
	ReleaseURL    string
	Message       string
	CheckedAt     time.Time
}

// ShellConfig configures a Shell instance.
type ShellConfig struct {
	Version       string
	Shaper        LoadedShaper
	InitialSnap   ipc.StateSnapshot
	OnCommand     func(cmd string, params any) error
	OnCloseWindow func()
	OnQuitDaemon  func()
	CheckUpdate   func(ctx context.Context, currentVersion string) (update.Result, error)
	OpenURL       func(rawURL string) error
	OnInvalidate  func()
}

// Shell renders and handles interaction for MAIClock's pure-Gio window shell.
type Shell struct {
	version       string
	shaper        LoadedShaper
	onCommand     func(cmd string, params any) error
	onCloseWindow func()
	onQuitDaemon  func()
	checkUpdate   func(ctx context.Context, currentVersion string) (update.Result, error)
	openURL       func(rawURL string) error
	onInvalidate  func()

	logoOp  paint.ImageOp
	hasLogo bool

	mu                    sync.RWMutex
	snap                  ipc.StateSnapshot
	snapMonoAt            time.Time
	updateStatus          UpdateStatus
	updateBannerDismissed bool
	loopCtx               context.Context

	activeTab     TabID
	menuOpen      bool
	activeOverlay OverlayID
	selectedIdx   [TabCount]int
	inputFocused  bool
	lastError     string
	overlayError  string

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

	// Stopwatch tab state.
	stopwatchLabelEditor   widget.Editor
	stopwatchStartBtn      widget.Clickable
	stopwatchAddIdleBtn    widget.Clickable
	stopwatchCards         []stopwatchCardWidgets
	editingStopwatchID     string
	stopwatchEditEditor    widget.Editor
	stopwatchEditSaveBtn   widget.Clickable
	stopwatchEditCancelBtn widget.Clickable

	// Alarms tab state.
	alarmHourEditor          widget.Editor
	alarmMinEditor           widget.Editor
	alarmLabelEditor         widget.Editor
	alarmDays                model.Days
	alarmDayClicks           [7]widget.Clickable
	alarmDayPresetClicks     [4]widget.Clickable
	alarmSoundID             string
	alarmSoundClicks         [4]widget.Clickable
	alarmTestSoundBtn        widget.Clickable
	alarmAddBtn              widget.Clickable
	alarmCards               []alarmCardWidgets
	editingAlarmID           string
	alarmEditHourEditor      widget.Editor
	alarmEditMinEditor       widget.Editor
	alarmEditLabelEditor     widget.Editor
	alarmEditDays            model.Days
	alarmEditDayClicks       [7]widget.Clickable
	alarmEditDayPresetClicks [4]widget.Clickable
	alarmEditSoundID         string
	alarmEditSoundClicks     [4]widget.Clickable
	alarmEditSaveBtn         widget.Clickable
	alarmEditCancelBtn       widget.Clickable

	// World tab state.
	worldSearchEditor      widget.Editor
	worldSuggestionClicks  [maxWorldSuggestions]widget.Clickable
	worldCustomMode        bool
	worldCustomToggleBtn   widget.Clickable
	worldCityEditor        widget.Editor
	worldCountryEditor     widget.Editor
	worldTZEditor          widget.Editor
	worldAddCustomBtn      widget.Clickable
	worldCards             []worldCardWidgets
	editingWorldID         string
	worldEditCityEditor    widget.Editor
	worldEditCountryEditor widget.Editor
	worldEditTZEditor      widget.Editor
	worldEditSaveBtn       widget.Clickable
	worldEditCancelBtn     widget.Clickable

	settingsList             widget.List
	overlayList              widget.List
	syncedSettings           model.Settings
	themeClicks              [4]widget.Clickable
	accentClicks             [5]widget.Clickable
	accentHexEditor          widget.Editor
	accentApplyBtn           widget.Clickable
	densityClicks            [3]widget.Clickable
	scaleClicks              [3]widget.Clickable
	timeFormat24Click        widget.Clickable
	timeFormat12Click        widget.Clickable
	volumeDecBtn             widget.Clickable
	volumeIncBtn             widget.Clickable
	volumeMuteBtn            widget.Clickable
	volumeEditor             widget.Editor
	volumeApplyBtn           widget.Clickable
	settingsPreviewSoundID   string
	settingsSoundClicks      [3]widget.Clickable
	settingsTestSoundBtn     widget.Clickable
	settingsStopSoundBtn     widget.Clickable
	settingsPresetEditors    [model.NumPresets]widget.Editor
	settingsPresetSaveBtn    widget.Clickable
	settingsPresetDefaultBtn widget.Clickable
	limitDecClicks           [4]widget.Clickable
	limitIncClicks           [4]widget.Clickable
	limitEditors             [4]widget.Editor
	limitApplyBtn            widget.Clickable
	autostartBtn             widget.Clickable
	settingsCheckUpdateBtn   widget.Clickable
	checkUpdateBtn           widget.Clickable
	downloadUpdateBtn        widget.Clickable
	bannerDownloadBtn        widget.Clickable
	bannerDismissBtn         widget.Clickable
	websiteBtn               widget.Clickable
	githubBtn                widget.Clickable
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
		checkUpdate:   cfg.CheckUpdate,
		openURL:       cfg.OpenURL,
		onInvalidate:  cfg.OnInvalidate,
		snap:          snap,
		snapMonoAt:    time.Now(),
		activeTab:     TabTimer,
		keyFilters:    globalKeyFilters(),
	}
	if data, err := assets.LogoPNG(); err == nil {
		if img, err := png.Decode(bytes.NewReader(data)); err == nil {
			imgOp := paint.NewImageOp(img)
			imgOp.Filter = paint.FilterLinear
			s.logoOp = imgOp
			s.hasLogo = true
		}
	}
	s.list.Axis = layout.Vertical
	s.initTimerTabWidgets()
	s.initStopwatchTabWidgets()
	s.initAlarmTabWidgets()
	s.initWorldTabWidgets()
	s.initOverlayWidgets()
	if s.version == "" {
		s.version = "dev"
	}
	return s
}

// SetContext stores the active window lifecycle context used for manual update checks.
func (s *Shell) SetContext(ctx context.Context) {
	s.mu.Lock()
	s.loopCtx = ctx
	s.mu.Unlock()
}

// UpdateStatus returns the latest update check state.
func (s *Shell) UpdateStatus() UpdateStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.updateStatus
}

// TriggerUpdateCheck checks GitHub Releases asynchronously if no check is already running.
func (s *Shell) TriggerUpdateCheck(ctx context.Context) {
	if ctx == nil {
		s.mu.RLock()
		ctx = s.loopCtx
		s.mu.RUnlock()
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	if s.updateStatus.Kind == UpdateChecking {
		s.mu.Unlock()
		return
	}
	s.updateStatus = UpdateStatus{
		Kind:    UpdateChecking,
		Message: "Checking for updates…",
	}
	checkFn := s.checkUpdate
	invalidate := s.onInvalidate
	version := s.version
	s.mu.Unlock()

	if checkFn == nil {
		checkFn = update.Check
	}
	if invalidate != nil {
		invalidate()
	}

	go func() {
		checkCtx, cancel := context.WithTimeout(ctx, update.DefaultTimeout)
		defer cancel()
		res, err := checkFn(checkCtx, version)
		cur := update.NormalizeVersion(version)
		if cur == "" {
			cur = version
		}
		var next UpdateStatus
		switch {
		case errors.Is(err, update.ErrNoReleases):
			next = UpdateStatus{
				Kind:       UpdateUpToDate,
				ReleaseURL: update.ReleasesURL,
				Message:    fmt.Sprintf("Current version v%s (no newer release published)", cur),
				CheckedAt:  time.Now(),
			}
		case err != nil:
			next = UpdateStatus{
				Kind:      UpdateError,
				Message:   "Could not check for updates (" + err.Error() + ")",
				CheckedAt: time.Now(),
			}
		case res.UpdateAvailable:
			next = UpdateStatus{
				Kind:          UpdateAvailable,
				LatestVersion: res.LatestVersion,
				ReleaseURL:    res.ReleaseURL,
				Message:       fmt.Sprintf("Update available: v%s (you have v%s)", res.LatestVersion, cur),
				CheckedAt:     res.CheckedAt,
			}
		default:
			next = UpdateStatus{
				Kind:          UpdateUpToDate,
				LatestVersion: res.LatestVersion,
				ReleaseURL:    res.ReleaseURL,
				Message:       fmt.Sprintf("Up to date (v%s)", cur),
				CheckedAt:     res.CheckedAt,
			}
		}

		s.mu.Lock()
		s.updateStatus = next
		if next.Kind == UpdateAvailable {
			s.updateBannerDismissed = false
		}
		s.mu.Unlock()
		if invalidate != nil {
			invalidate()
		}
	}()
}

func (s *Shell) openExternalURL(rawURL string) {
	fn := s.openURL
	if fn == nil {
		fn = OpenURL
	}
	if err := fn(rawURL); err != nil {
		s.recordError(err.Error())
	}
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
	if snap.Revision > 0 && s.snap.Revision > 0 && snap.Revision < s.snap.Revision {
		s.mu.Unlock()
		return
	}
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
	if s.activeTab != tab {
		s.list.Position = layout.Position{}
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
		s.closeOverlay()
		s.SetActiveTab(act.Tab)
	case ActionOpenSettings:
		s.openOverlay(OverlaySettings)
	case ActionOpenHelp:
		s.openOverlay(OverlayHelp)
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
		if s.editingStopwatchID != "" {
			s.CancelStopwatchEdit()
			return
		}
		if s.editingAlarmID != "" {
			s.CancelAlarmEdit()
			return
		}
		if s.editingWorldID != "" {
			s.CancelWorldEdit()
			return
		}
		if s.activeTab == TabWorld && s.worldCustomMode {
			s.worldCustomMode = false
			s.clearFocusPending = true
			return
		}
		if s.activeOverlay != OverlayNone {
			s.closeOverlay()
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
		if s.activeOverlay != OverlayNone {
			return
		}
		s.moveSelection(-1)
	case ActionSelectNext:
		if s.activeOverlay != OverlayNone {
			return
		}
		s.moveSelection(1)
	case ActionAdd:
		if s.activeOverlay != OverlayNone {
			return
		}
		s.handleAddAction()
	case ActionToggleStartPause:
		if s.activeOverlay != OverlayNone {
			return
		}
		s.handleToggleAction()
	case ActionReset:
		if s.activeOverlay != OverlayNone {
			return
		}
		s.handleResetAction()
	case ActionDelete:
		if s.activeOverlay != OverlayNone {
			return
		}
		s.handleDeleteAction()
	case ActionLap:
		if s.activeOverlay != OverlayNone {
			return
		}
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

func (s *Shell) recordError(msg string) {
	s.lastError = msg
	if s.activeOverlay != OverlayNone {
		s.overlayError = msg
	}
}

func (s *Shell) dispatchCmd(cmd string, params any) bool {
	if s.onCommand == nil {
		return true
	}
	if err := s.onCommand(cmd, params); err != nil {
		s.recordError(err.Error())
		return false
	}
	if cmd == ipc.CmdStopSound {
		s.mu.Lock()
		s.snap.SoundPlaying = false
		s.mu.Unlock()
	}
	s.lastError = ""
	s.overlayError = ""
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
		if strings.TrimSpace(s.stopwatchLabelEditor.Text()) != "" {
			s.SubmitNewStopwatch(true)
			return
		}
		s.dispatchCmd(ipc.CmdStopwatchAdd, ipc.StopwatchAddParams{
			Label: fmt.Sprintf("Stopwatch %d", len(snap.State.Stopwatches)+1),
		})
	case TabAlarms:
		if s.hasAlarmTimeInput() {
			s.SubmitNewAlarm()
			return
		}
		lbl, err := ValidateTimerLabel(s.alarmLabelEditor.Text())
		if err != nil {
			s.lastError = err.Error()
			return
		}
		if lbl == "" {
			lbl = fmt.Sprintf("Alarm %d", len(snap.State.Alarms)+1)
		}
		s.dispatchCmd(ipc.CmdAlarmAdd, ipc.AlarmAddParams{
			Label:   lbl,
			Hour:    8,
			Minute:  0,
			Days:    s.alarmDays,
			SoundID: normalizeTimerSoundID(s.alarmSoundID),
		})
	case TabWorld:
		if s.worldCustomMode && s.hasWorldCustomInput() {
			s.SubmitCustomWorldClock()
			return
		}
		if strings.TrimSpace(s.worldSearchEditor.Text()) != "" {
			s.AddWorldFromSuggestion(0)
			return
		}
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

func (s *Shell) updateSettings(mut func(*model.Settings)) bool {
	snap, _ := s.Snapshot()
	prev := snap.State.Settings
	next := prev
	mut(&next)
	if err := next.Validate(); err != nil {
		s.recordError(err.Error())
		return false
	}
	// Apply optimistically so UI reflects immediately, reverting if daemon rejects (e.g. unsupported autostart).
	s.mu.Lock()
	s.snap.State.Settings = next
	s.mu.Unlock()
	if !s.dispatchCmd(ipc.CmdSettingsUpdate, next) {
		s.mu.Lock()
		s.snap.State.Settings = prev
		s.mu.Unlock()
		return false
	}
	s.lastError = ""
	s.overlayError = ""
	s.syncSettingsEditors(next)
	return true
}

func (s *Shell) processClicks(gtx layout.Context) {
	if s.menuBtnClick.Clicked(gtx) {
		s.menuOpen = !s.menuOpen
	}
	if s.backdropClick.Clicked(gtx) {
		s.menuOpen = false
		s.closeOverlay()
	}
	if s.overlayCloseClick.Clicked(gtx) {
		s.closeOverlay()
	}
	if s.stopSoundClick.Clicked(gtx) {
		s.dispatchCmd(ipc.CmdStopSound, nil)
	}
	if s.addBtnClick.Clicked(gtx) {
		s.handleAddAction()
	}
	if s.bannerDownloadBtn.Clicked(gtx) {
		upd := s.UpdateStatus()
		target := upd.ReleaseURL
		if target == "" {
			target = update.ReleasesURL
		}
		s.openExternalURL(target)
	}
	if s.bannerDismissBtn.Clicked(gtx) {
		s.mu.Lock()
		s.updateBannerDismissed = true
		s.mu.Unlock()
	}

	overlays := [4]OverlayID{OverlaySettings, OverlayShortcuts, OverlayHelp, OverlayAbout}
	for i := range s.menuItemClicks {
		if s.menuItemClicks[i].Clicked(gtx) {
			s.openOverlay(overlays[i])
		}
	}

	for i := range s.tabClicks {
		if s.tabClicks[i].Clicked(gtx) {
			s.closeOverlay()
			s.SetActiveTab(TabID(i))
		}
	}

	for i := range s.itemClicks {
		if s.itemClicks[i].Clicked(gtx) {
			s.setSelectedIndex(s.activeTab, i)
		}
	}
}

func (s *Shell) adjustSettingsLimit(idx, delta int) {
	s.updateSettings(func(cfg *model.Settings) {
		ptrs := [4]*int{&cfg.MaxTimers, &cfg.MaxStopwatches, &cfg.MaxAlarms, &cfg.MaxWorld}
		if idx < 0 || idx >= len(ptrs) {
			return
		}
		next := *ptrs[idx] + delta
		if next < 1 {
			next = 1
		} else if next > model.MaxConfigurableLimit {
			next = model.MaxConfigurableLimit
		}
		*ptrs[idx] = next
	})
}

func (s *Shell) processKeyboard(gtx layout.Context, inputFocused bool) {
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
}

// Layout draws the complete MAIClock window shell and handles input and redraw scheduling.
func (s *Shell) Layout(gtx layout.Context) layout.Dimensions {
	s.processClicks(gtx)
	s.processSettingsClicks(gtx)
	s.processTimerClicks(gtx)
	s.processStopwatchClicks(gtx)
	s.processAlarmClicks(gtx)
	s.processWorldClicks(gtx)
	if s.clearFocusPending {
		s.clearFocusPending = false
		gtx.Execute(key.FocusCmd{Tag: nil})
	}

	snap, snapAt := s.Snapshot()
	if s.activeOverlay != OverlaySettings && snap.State.Settings != s.syncedSettings {
		s.syncSettingsEditors(snap.State.Settings)
	}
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
				return s.layoutOverlay(gtx, pal, met, snap)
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
				return s.layoutLogo(gtx, unit.Dp(26), unit.Dp(6), pal.Border)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !s.hasLogo {
					return layout.Dimensions{}
				}
				return layout.Spacer{Width: unit.Dp(8)}.Layout(gtx)
			}),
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
					return s.layoutPillButton(gtx, &s.stopSoundClick, true, pal.Danger, nrgba(0xFF, 0xFF, 0xFF, 0xFF), color.NRGBA{}, met, "Stop Sound")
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
	if s.editingTimerID != "" && !hasTimerID(snap.State.Timers, s.editingTimerID) {
		s.editingTimerID = ""
	}
	if s.editingStopwatchID != "" && !hasStopwatchID(snap.State.Stopwatches, s.editingStopwatchID) {
		s.editingStopwatchID = ""
	}
	if s.editingAlarmID != "" && !hasAlarmID(snap.State.Alarms, s.editingAlarmID) {
		s.editingAlarmID = ""
	}
	if s.editingWorldID != "" && !hasWorldID(snap.State.World, s.editingWorldID) {
		s.editingWorldID = ""
	}

	return layout.UniformInset(met.OuterPad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		upd := s.UpdateStatus()
		s.mu.RLock()
		dismissed := s.updateBannerDismissed
		s.mu.RUnlock()
		showUpdateBanner := upd.Kind == UpdateAvailable && !dismissed

		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !showUpdateBanner {
					return layout.Dimensions{}
				}
				return layout.Inset{Bottom: met.Gap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					cur := update.NormalizeVersion(s.version)
					if cur == "" {
						cur = s.version
					}
					msg := fmt.Sprintf("New version v%s available (current: v%s)", upd.LatestVersion, cur)
					m := op.Record(gtx.Ops)
					dims := layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: met.CardPad, Right: met.Gap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return s.paintText(gtx, s.shaper.Bold, met.Caption, pal.Text, text.Start, 2, msg)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return s.layoutPillButton(gtx, &s.bannerDownloadBtn, true, pal.Accent, pal.AccentFg, pal.Accent, met, "Download")
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return s.layoutPillButton(gtx, &s.bannerDismissBtn, true, pal.Elevated, pal.TextMuted, pal.Border, met, "Dismiss")
							}),
						)
					})
					call := m.Stop()
					sz := image.Point{X: gtx.Constraints.Max.X, Y: dims.Size.Y}
					radius := gtx.Dp(met.CornerRadius)
					fillRRect(gtx.Ops, sz, radius, pal.Surface)
					strokeRRect(gtx.Ops, sz, radius, 1, pal.Accent)
					call.Add(gtx.Ops)
					return layout.Dimensions{Size: sz}
				})
			}),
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
				s.list.Gap = gtx.Dp(met.Gap)
				switch s.activeTab {
				case TabTimer:
					return s.list.Layout(gtx, s.timerTabListCount(snap.State), func(gtx layout.Context, row int) layout.Dimensions {
						return s.layoutTimerListRow(gtx, pal, met, snap, now, row)
					})
				case TabStopwatch:
					return s.list.Layout(gtx, s.stopwatchTabListCount(snap.State), func(gtx layout.Context, row int) layout.Dimensions {
						return s.layoutStopwatchListRow(gtx, pal, met, snap, now, row)
					})
				case TabAlarms:
					return s.list.Layout(gtx, s.alarmTabListCount(snap.State), func(gtx layout.Context, row int) layout.Dimensions {
						return s.layoutAlarmListRow(gtx, pal, met, snap, row)
					})
				case TabWorld:
					return s.list.Layout(gtx, s.worldTabListCount(snap.State), func(gtx layout.Context, row int) layout.Dimensions {
						return s.layoutWorldListRow(gtx, pal, met, snap, now, row)
					})
				default:
					return s.layoutEmptyState(gtx, pal, met)
				}
			}),
		)
	})
}

func hasTimerID(items []model.Timer, id string) bool {
	for _, x := range items {
		if x.ID == id {
			return true
		}
	}
	return false
}

func hasStopwatchID(items []model.Stopwatch, id string) bool {
	for _, x := range items {
		if x.ID == id {
			return true
		}
	}
	return false
}

func hasAlarmID(items []model.Alarm, id string) bool {
	for _, x := range items {
		if x.ID == id {
			return true
		}
	}
	return false
}

func hasWorldID(items []model.WorldClock, id string) bool {
	for _, x := range items {
		if x.ID == id {
			return true
		}
	}
	return false
}

func (s *Shell) ensureItemClicks(n int) {
	if cap(s.itemClicks) < n {
		s.itemClicks = make([]widget.Clickable, n)
		return
	}
	s.itemClicks = s.itemClicks[:n]
}

func (s *Shell) layoutLogo(gtx layout.Context, sizeDp, radiusDp unit.Dp, borderCol color.NRGBA) layout.Dimensions {
	if !s.hasLogo {
		return layout.Dimensions{}
	}
	px := gtx.Dp(sizeDp)
	rad := gtx.Dp(radiusDp)
	sz := image.Point{X: px, Y: px}
	cgtx := gtx
	cgtx.Constraints = layout.Exact(sz)
	stack := clip.UniformRRect(image.Rectangle{Max: sz}, rad).Push(cgtx.Ops)
	widget.Image{
		Src:      s.logoOp,
		Fit:      widget.Cover,
		Position: layout.Center,
	}.Layout(cgtx)
	stack.Pop()
	strokeRRect(cgtx.Ops, sz, rad, 1, borderCol)
	return layout.Dimensions{Size: sz}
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
	if days == alarmWeekendDays {
		return "Weekends"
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
