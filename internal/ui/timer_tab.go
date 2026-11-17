package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"maiclock/internal/audio"
	"maiclock/internal/ipc"
	"maiclock/internal/model"
)

const maxTimerLabelRunes = 64

type soundChoice struct {
	id   string
	name string
}

var timerSoundChoices = []soundChoice{
	{id: audio.SoundChime, name: "Chime"},
	{id: audio.SoundBeep, name: "Beep"},
	{id: audio.SoundPulse, name: "Pulse"},
	{id: audio.SoundSilent, name: "Silent"},
}

type timerCardWidgets struct {
	toggleBtn  widget.Clickable
	restartBtn widget.Clickable
	resetBtn   widget.Clickable
	editBtn    widget.Clickable
	deleteBtn  widget.Clickable
}

// ParseHMSInput parses separate Hours, Minutes, and Seconds fields into a
// validated countdown duration in (0, model.MaxTimerDuration]. If minsStr and
// secsStr are empty and hoursStr uses ":" or Go duration units ("h", "m", "s"),
// ParseHMSInput delegates to ParseDurationInput.
func ParseHMSInput(hoursStr, minsStr, secsStr string) (time.Duration, error) {
	hRaw := strings.TrimSpace(hoursStr)
	mRaw := strings.TrimSpace(minsStr)
	sRaw := strings.TrimSpace(secsStr)

	if hRaw == "" && mRaw == "" && sRaw == "" {
		return 0, fmt.Errorf("%w: enter hours, minutes, or seconds", model.ErrInvalid)
	}
	if mRaw == "" && sRaw == "" && strings.ContainsAny(hRaw, ":hHmMsS") {
		return ParseDurationInput(hRaw)
	}

	h, err := parseBoundedInt("hours", hRaw, 0, 99)
	if err != nil {
		return 0, err
	}
	m, err := parseBoundedInt("minutes", mRaw, 0, 59)
	if err != nil {
		return 0, err
	}
	sec, err := parseBoundedInt("seconds", sRaw, 0, 59)
	if err != nil {
		return 0, err
	}

	total := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(sec)*time.Second
	if total <= 0 || total > model.MaxTimerDuration {
		return 0, fmt.Errorf("%w: duration must be between 1s and %s", model.ErrInvalid, formatShortDuration(model.MaxTimerDuration))
	}
	return total, nil
}

func parseBoundedInt(field, raw string, minVal, maxVal int) (int, error) {
	if raw == "" {
		return 0, nil
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("%w: %s must be a whole non-negative number", model.ErrInvalid, field)
		}
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < minVal || v > maxVal {
		return 0, fmt.Errorf("%w: %s must be between %d and %d", model.ErrInvalid, field, minVal, maxVal)
	}
	return v, nil
}

// ParseDurationInput parses user-entered preset or shorthand durations:
// Go durations ("1m", "5m30s", "1h30m", "45s"), colon notation ("MM:SS",
// "HH:MM:SS"), or plain whole minutes ("15" -> 15m).
func ParseDurationInput(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("%w: duration is required", model.ErrInvalid)
	}

	if strings.Contains(s, ":") {
		parts := strings.Split(s, ":")
		switch len(parts) {
		case 2:
			m, err := parseBoundedInt("minutes", strings.TrimSpace(parts[0]), 0, 99*60+59)
			if err != nil {
				return 0, err
			}
			sec, err := parseBoundedInt("seconds", strings.TrimSpace(parts[1]), 0, 59)
			if err != nil {
				return 0, err
			}
			if strings.TrimSpace(parts[0]) == "" && strings.TrimSpace(parts[1]) == "" {
				return 0, fmt.Errorf("%w: invalid MM:SS duration %q", model.ErrInvalid, raw)
			}
			d := time.Duration(m)*time.Minute + time.Duration(sec)*time.Second
			if d <= 0 || d > model.MaxTimerDuration {
				return 0, fmt.Errorf("%w: duration must be between 1s and %s", model.ErrInvalid, formatShortDuration(model.MaxTimerDuration))
			}
			return d, nil
		case 3:
			return ParseHMSInput(parts[0], parts[1], parts[2])
		default:
			return 0, fmt.Errorf("%w: invalid duration format %q (expected MM:SS or HH:MM:SS)", model.ErrInvalid, raw)
		}
	}

	allDigits := true
	for _, r := range s {
		if r < '0' || r > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		mins, err := strconv.Atoi(s)
		if err != nil || mins <= 0 {
			return 0, fmt.Errorf("%w: minutes must be at least 1", model.ErrInvalid)
		}
		d := time.Duration(mins) * time.Minute
		if d > model.MaxTimerDuration {
			return 0, fmt.Errorf("%w: duration exceeds %s", model.ErrInvalid, formatShortDuration(model.MaxTimerDuration))
		}
		return d, nil
	}

	d, err := time.ParseDuration(strings.ToLower(s))
	if err != nil || d <= 0 || d%time.Second != 0 || d > model.MaxTimerDuration {
		return 0, fmt.Errorf("%w: invalid duration %q (use e.g. 5m, 1h30m, 45s, or MM:SS)", model.ErrInvalid, raw)
	}
	return d, nil
}

// ValidateTimerLabel trims outer whitespace and enforces model label rules.
func ValidateTimerLabel(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("%w: label is not valid UTF-8", model.ErrInvalid)
	}
	if utf8.RuneCountInString(s) > maxTimerLabelRunes {
		return "", fmt.Errorf("%w: label exceeds %d characters", model.ErrInvalid, maxTimerLabelRunes)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: label contains control characters", model.ErrInvalid)
		}
	}
	return s, nil
}

// FormatPresetInput formats a preset duration for display inside preset editors.
func FormatPresetInput(d time.Duration) string {
	d = d.Round(time.Second)
	if d <= 0 {
		return "1m"
	}
	h := int(d / time.Hour)
	m := int((d % time.Hour) / time.Minute)
	sec := int((d % time.Minute) / time.Second)
	var b strings.Builder
	if h > 0 {
		fmt.Fprintf(&b, "%dh", h)
	}
	if m > 0 {
		fmt.Fprintf(&b, "%dm", m)
	}
	if sec > 0 {
		fmt.Fprintf(&b, "%ds", sec)
	}
	return b.String()
}

func (s *Shell) initTimerTabWidgets() {
	s.hoursEditor.SingleLine = true
	s.hoursEditor.Submit = true
	s.hoursEditor.MaxLen = 12
	s.hoursEditor.InputHint = key.HintNumeric
	s.hoursEditor.Alignment = text.Middle

	s.minsEditor.SingleLine = true
	s.minsEditor.Submit = true
	s.minsEditor.MaxLen = 2
	s.minsEditor.InputHint = key.HintNumeric
	s.minsEditor.Alignment = text.Middle

	s.secsEditor.SingleLine = true
	s.secsEditor.Submit = true
	s.secsEditor.MaxLen = 2
	s.secsEditor.InputHint = key.HintNumeric
	s.secsEditor.Alignment = text.Middle

	s.timerLabelEditor.SingleLine = true
	s.timerLabelEditor.Submit = true
	s.timerLabelEditor.MaxLen = maxTimerLabelRunes

	for i := range s.presetEditors {
		s.presetEditors[i].SingleLine = true
		s.presetEditors[i].Submit = true
		s.presetEditors[i].MaxLen = 12
		s.presetEditors[i].Alignment = text.Middle
	}

	s.editLabelEditor.SingleLine = true
	s.editLabelEditor.Submit = true
	s.editLabelEditor.MaxLen = maxTimerLabelRunes

	s.editHoursEditor.SingleLine = true
	s.editHoursEditor.Submit = true
	s.editHoursEditor.MaxLen = 2
	s.editHoursEditor.InputHint = key.HintNumeric
	s.editHoursEditor.Alignment = text.Middle

	s.editMinsEditor.SingleLine = true
	s.editMinsEditor.Submit = true
	s.editMinsEditor.MaxLen = 2
	s.editMinsEditor.InputHint = key.HintNumeric
	s.editMinsEditor.Alignment = text.Middle

	s.editSecsEditor.SingleLine = true
	s.editSecsEditor.Submit = true
	s.editSecsEditor.MaxLen = 2
	s.editSecsEditor.InputHint = key.HintNumeric
	s.editSecsEditor.Alignment = text.Middle

	s.timerSoundID = audio.DefaultSoundID
	s.editSoundID = audio.DefaultSoundID
}

func (s *Shell) ensureTimerCards(n int) {
	if cap(s.timerCards) < n {
		next := make([]timerCardWidgets, n)
		copy(next, s.timerCards)
		s.timerCards = next
		return
	}
	s.timerCards = s.timerCards[:n]
}

// BeginPresetEdit opens inline editing for the six timer presets, pre-filling
// each input box from current settings.
func (s *Shell) BeginPresetEdit() {
	snap, _ := s.Snapshot()
	for i := 0; i < model.NumPresets; i++ {
		s.presetEditors[i].SetText(FormatPresetInput(snap.State.Settings.Presets[i]))
	}
	s.presetEditMode = true
	s.menuOpen = false
	s.lastError = ""
}

// SetPresetInput sets the text of preset editor idx while in preset edit mode.
func (s *Shell) SetPresetInput(idx int, raw string) {
	if idx >= 0 && idx < model.NumPresets {
		s.presetEditors[idx].SetText(raw)
	}
}

// CancelPresetEdit exits preset editing without changing settings.
func (s *Shell) CancelPresetEdit() {
	s.presetEditMode = false
	s.clearFocusPending = true
	s.lastError = ""
}

// SetManualInput populates the manual timer H:M:S, label, and sound fields.
func (s *Shell) SetManualInput(hours, mins, secs, label, soundID string) {
	s.hoursEditor.SetText(hours)
	s.minsEditor.SetText(mins)
	s.secsEditor.SetText(secs)
	s.timerLabelEditor.SetText(label)
	if soundID != "" {
		s.timerSoundID = normalizeTimerSoundID(soundID)
	}
}

// SetTimerEditInput populates the inline timer edit fields for the active timer edit.
func (s *Shell) SetTimerEditInput(label, hours, mins, secs, soundID string) {
	s.editLabelEditor.SetText(label)
	s.editHoursEditor.SetText(hours)
	s.editMinsEditor.SetText(mins)
	s.editSecsEditor.SetText(secs)
	if soundID != "" {
		s.editSoundID = normalizeTimerSoundID(soundID)
	}
}

// LastError returns the current shell error message shown in the error banner.
func (s *Shell) LastError() string { return s.lastError }

// SavePresetEdits validates all six preset editors and persists them via CmdSettingsUpdate.
func (s *Shell) SavePresetEdits() bool {
	var parsed [model.NumPresets]time.Duration
	for i := 0; i < model.NumPresets; i++ {
		d, err := ParseDurationInput(s.presetEditors[i].Text())
		if err != nil {
			s.lastError = fmt.Sprintf("Preset %d: %v", i+1, err)
			return false
		}
		parsed[i] = d
	}
	s.updateSettings(func(cfg *model.Settings) {
		cfg.Presets = parsed
	})
	if s.lastError != "" {
		return false
	}
	for i := 0; i < model.NumPresets; i++ {
		s.settingsPresetEditors[i].SetText(FormatPresetInput(parsed[i]))
	}
	s.presetEditMode = false
	s.clearFocusPending = true
	return true
}

// ResetPresetsToDefault restores the default 1, 5, 10, 15, 30, 60m presets.
func (s *Shell) ResetPresetsToDefault() {
	defs := model.DefaultPresets()
	for i := 0; i < model.NumPresets; i++ {
		txt := FormatPresetInput(defs[i])
		s.presetEditors[i].SetText(txt)
		s.settingsPresetEditors[i].SetText(txt)
	}
	s.updateSettings(func(cfg *model.Settings) {
		cfg.Presets = defs
	})
}

// TriggerPreset starts a new timer from quick preset index idx using the
// currently selected label (if any) and sound.
func (s *Shell) TriggerPreset(idx int) bool {
	if idx < 0 || idx >= model.NumPresets {
		return false
	}
	snap, _ := s.Snapshot()
	if msg := limitMessage(snap.State, TabTimer); msg != "" {
		s.lastError = msg
		return false
	}
	label, err := ValidateTimerLabel(s.timerLabelEditor.Text())
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	dur := snap.State.Settings.Presets[idx]
	if label == "" {
		label = formatShortDuration(dur) + " Timer"
	}
	soundID := normalizeTimerSoundID(s.timerSoundID)
	if !s.dispatchCmd(ipc.CmdTimerAdd, ipc.TimerAddParams{
		Label:            label,
		Total:            dur,
		SoundID:          soundID,
		StartImmediately: true,
	}) {
		return false
	}
	s.timerLabelEditor.SetText("")
	s.clearFocusPending = true
	return true
}

// SubmitManualTimer validates the manual H:M:S fields, optional label, sound, and
// timer limit, and adds a new timer via CmdTimerAdd.
func (s *Shell) SubmitManualTimer(startNow bool) bool {
	snap, _ := s.Snapshot()
	if msg := limitMessage(snap.State, TabTimer); msg != "" {
		s.lastError = msg
		return false
	}
	dur, err := ParseHMSInput(s.hoursEditor.Text(), s.minsEditor.Text(), s.secsEditor.Text())
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	label, err := ValidateTimerLabel(s.timerLabelEditor.Text())
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	if label == "" {
		label = formatShortDuration(dur) + " Timer"
	}
	soundID := normalizeTimerSoundID(s.timerSoundID)
	if !s.dispatchCmd(ipc.CmdTimerAdd, ipc.TimerAddParams{
		Label:            label,
		Total:            dur,
		SoundID:          soundID,
		StartImmediately: startNow,
	}) {
		return false
	}
	s.hoursEditor.SetText("")
	s.minsEditor.SetText("")
	s.secsEditor.SetText("")
	s.timerLabelEditor.SetText("")
	s.clearFocusPending = true
	return true
}

func (s *Shell) hasManualDurationInput() bool {
	return strings.TrimSpace(s.hoursEditor.Text()) != "" ||
		strings.TrimSpace(s.minsEditor.Text()) != "" ||
		strings.TrimSpace(s.secsEditor.Text()) != ""
}

// BeginTimerEdit opens inline editing for the timer with id.
func (s *Shell) BeginTimerEdit(id string) {
	snap, _ := s.Snapshot()
	for _, t := range snap.State.Timers {
		if t.ID == id {
			s.editingTimerID = t.ID
			s.editLabelEditor.SetText(t.Label)
			h, m, sec := splitHMS(t.Total)
			s.editHoursEditor.SetText(fmt.Sprintf("%d", h))
			s.editMinsEditor.SetText(fmt.Sprintf("%02d", m))
			s.editSecsEditor.SetText(fmt.Sprintf("%02d", sec))
			s.editSoundID = normalizeTimerSoundID(t.SoundID)
			s.lastError = ""
			return
		}
	}
}

// CancelTimerEdit closes any open inline timer editor without saving.
func (s *Shell) CancelTimerEdit() {
	s.editingTimerID = ""
	s.clearFocusPending = true
	s.lastError = ""
}

// SaveTimerEdit validates inline edits for the currently edited timer and
// sends CmdTimerEdit to the daemon.
func (s *Shell) SaveTimerEdit() bool {
	if s.editingTimerID == "" {
		return false
	}
	snap, _ := s.Snapshot()
	var target *model.Timer
	for i := range snap.State.Timers {
		if snap.State.Timers[i].ID == s.editingTimerID {
			target = &snap.State.Timers[i]
			break
		}
	}
	if target == nil {
		s.editingTimerID = ""
		return false
	}

	label, err := ValidateTimerLabel(s.editLabelEditor.Text())
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	soundID := normalizeTimerSoundID(s.editSoundID)
	params := ipc.TimerEditParams{
		ID:      target.ID,
		Label:   &label,
		SoundID: &soundID,
	}

	if target.State == model.StateIdle || target.State == model.StateFinished {
		total, err := ParseHMSInput(s.editHoursEditor.Text(), s.editMinsEditor.Text(), s.editSecsEditor.Text())
		if err != nil {
			s.lastError = err.Error()
			return false
		}
		if total != target.Total {
			params.Total = &total
		}
	}

	if !s.dispatchCmd(ipc.CmdTimerEdit, params) {
		return false
	}
	s.editingTimerID = ""
	s.clearFocusPending = true
	return true
}

func (s *Shell) stopAlertSoundIfFinished(t model.Timer, snap ipc.StateSnapshot) {
	if snap.SoundPlaying && t.State == model.StateFinished {
		s.dispatchCmd(ipc.CmdStopSound, nil)
	}
}

// TimerCardAction triggers "toggle", "restart", "reset", "edit", or "delete"
// on the timer identified by id, matching the timer card's action buttons.
func (s *Shell) TimerCardAction(id, action string) bool {
	snap, _ := s.Snapshot()
	for i, t := range snap.State.Timers {
		if t.ID == id {
			return s.performTimerCardAction(i, t, action, snap)
		}
	}
	return false
}

func (s *Shell) performTimerCardAction(idx int, t model.Timer, action string, snap ipc.StateSnapshot) bool {
	s.setSelectedIndex(TabTimer, idx)
	switch action {
	case "toggle":
		s.stopAlertSoundIfFinished(t, snap)
		switch t.State {
		case model.StateRunning:
			return s.dispatchCmd(ipc.CmdTimerPause, ipc.IDParams{ID: t.ID})
		case model.StatePaused:
			return s.dispatchCmd(ipc.CmdTimerResume, ipc.IDParams{ID: t.ID})
		default:
			return s.dispatchCmd(ipc.CmdTimerStart, ipc.IDParams{ID: t.ID})
		}
	case "restart":
		s.stopAlertSoundIfFinished(t, snap)
		return s.dispatchCmd(ipc.CmdTimerRestart, ipc.IDParams{ID: t.ID})
	case "reset":
		s.stopAlertSoundIfFinished(t, snap)
		return s.dispatchCmd(ipc.CmdTimerReset, ipc.IDParams{ID: t.ID})
	case "edit":
		if s.editingTimerID == t.ID {
			s.CancelTimerEdit()
		} else {
			s.BeginTimerEdit(t.ID)
		}
		return true
	case "delete":
		if s.editingTimerID == t.ID {
			s.editingTimerID = ""
		}
		s.stopAlertSoundIfFinished(t, snap)
		return s.dispatchCmd(ipc.CmdTimerDelete, ipc.IDParams{ID: t.ID})
	default:
		return false
	}
}

func (s *Shell) processTimerClicks(gtx layout.Context) {
	if s.presetEditBtn.Clicked(gtx) {
		if s.presetEditMode {
			s.CancelPresetEdit()
		} else {
			s.BeginPresetEdit()
		}
	}
	if s.presetSaveBtn.Clicked(gtx) {
		s.SavePresetEdits()
	}
	if s.presetDefaultBtn.Clicked(gtx) {
		s.ResetPresetsToDefault()
	}
	if s.presetCancelBtn.Clicked(gtx) {
		s.CancelPresetEdit()
	}
	for i := range s.presetClicks {
		if s.presetClicks[i].Clicked(gtx) {
			s.TriggerPreset(i)
		}
	}

	for i := range s.composerSoundClicks {
		if s.composerSoundClicks[i].Clicked(gtx) && i < len(timerSoundChoices) {
			s.timerSoundID = timerSoundChoices[i].id
		}
	}
	if s.composerTestSoundBtn.Clicked(gtx) {
		s.dispatchCmd(ipc.CmdTestSound, ipc.TestSoundParams{SoundID: normalizeTimerSoundID(s.timerSoundID)})
	}
	if s.manualStartBtn.Clicked(gtx) {
		s.SubmitManualTimer(true)
	}
	if s.manualAddBtn.Clicked(gtx) {
		s.SubmitManualTimer(false)
	}

	if s.editSaveBtn.Clicked(gtx) {
		s.SaveTimerEdit()
	}
	if s.editCancelBtn.Clicked(gtx) {
		s.CancelTimerEdit()
	}
	for i := range s.editSoundClicks {
		if s.editSoundClicks[i].Clicked(gtx) && i < len(timerSoundChoices) {
			s.editSoundID = timerSoundChoices[i].id
		}
	}

	snap, _ := s.Snapshot()
	timers := snap.State.Timers
	for i := 0; i < len(timers) && i < len(s.timerCards); i++ {
		t := timers[i]
		cw := &s.timerCards[i]
		if cw.toggleBtn.Clicked(gtx) {
			s.performTimerCardAction(i, t, "toggle", snap)
		}
		if cw.restartBtn.Clicked(gtx) {
			s.performTimerCardAction(i, t, "restart", snap)
		}
		if cw.resetBtn.Clicked(gtx) {
			s.performTimerCardAction(i, t, "reset", snap)
		}
		if cw.editBtn.Clicked(gtx) {
			s.performTimerCardAction(i, t, "edit", snap)
		}
		if cw.deleteBtn.Clicked(gtx) {
			s.performTimerCardAction(i, t, "delete", snap)
		}
	}
}

func (s *Shell) hasFocusedEditor(gtx layout.Context) bool {
	if s.menuOpen {
		return false
	}
	switch s.activeOverlay {
	case OverlaySettings:
		return s.hasFocusedSettingsEditor(gtx)
	case OverlayNone:
	default:
		return false
	}
	switch s.activeTab {
	case TabTimer:
		return s.hasFocusedTimerEditor(gtx)
	case TabStopwatch:
		return s.hasFocusedStopwatchEditor(gtx)
	case TabAlarms:
		return s.hasFocusedAlarmEditor(gtx)
	case TabWorld:
		return s.hasFocusedWorldEditor(gtx)
	default:
		return false
	}
}

func (s *Shell) hasFocusedTimerEditor(gtx layout.Context) bool {
	if gtx.Focused(&s.hoursEditor) ||
		gtx.Focused(&s.minsEditor) ||
		gtx.Focused(&s.secsEditor) ||
		gtx.Focused(&s.timerLabelEditor) {
		return true
	}
	if s.presetEditMode {
		for i := range s.presetEditors {
			if gtx.Focused(&s.presetEditors[i]) {
				return true
			}
		}
	}
	if s.editingTimerID != "" {
		if gtx.Focused(&s.editLabelEditor) ||
			gtx.Focused(&s.editHoursEditor) ||
			gtx.Focused(&s.editMinsEditor) ||
			gtx.Focused(&s.editSecsEditor) {
			return true
		}
	}
	return false
}

func (s *Shell) timerTabListCount(st model.State) int {
	if len(st.Timers) == 0 {
		return 3 // presets card + composer card + empty hint card
	}
	return 2 + len(st.Timers)
}

func (s *Shell) layoutTimerListRow(gtx layout.Context, pal Palette, met Metrics, snap ipc.StateSnapshot, now time.Time, row int) layout.Dimensions {
	switch row {
	case 0:
		return s.layoutTimerPresetsCard(gtx, pal, met, snap.State)
	case 1:
		return s.layoutTimerComposerCard(gtx, pal, met, snap.State)
	default:
		if len(snap.State.Timers) == 0 {
			return s.layoutEmptyState(gtx, pal, met)
		}
		idx := row - 2
		s.ensureItemClicks(len(snap.State.Timers))
		s.ensureTimerCards(len(snap.State.Timers))
		selected := idx == s.SelectedIndex(TabTimer)
		return s.itemClicks[idx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return s.layoutTimerItemCard(gtx, pal, met, snap.State, now, idx, selected)
		})
	}
}

func (s *Shell) layoutTimerPresetsCard(gtx layout.Context, pal Palette, met Metrics, st model.State) layout.Dimensions {
	atLimit := len(st.Timers) >= st.Settings.MaxTimers
	editLabel := "Edit Presets"
	if s.presetEditMode {
		editLabel = "Done"
	}

	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(met.CardPad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.Text, text.Start, 1, "Quick Presets")
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.presetEditBtn, true, pal.Elevated, pal.Text, pal.Border, met, editLabel)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if s.presetEditMode {
					return s.layoutPresetEditGrid(gtx, pal, met)
				}
				return s.layoutPresetButtonGrid(gtx, pal, met, st.Settings.Presets, atLimit)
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

func (s *Shell) layoutPresetButtonGrid(gtx layout.Context, pal Palette, met Metrics, presets [model.NumPresets]time.Duration, atLimit bool) layout.Dimensions {
	renderRow := func(gtx layout.Context, start int) layout.Dimensions {
		var kids []layout.FlexChild
		for offset := 0; offset < 3; offset++ {
			idx := start + offset
			if offset > 0 {
				kids = append(kids, layout.Rigid(layout.Spacer{Width: met.Gap}.Layout))
			}
			kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				bg, fg, bdr := pal.Elevated, pal.Text, pal.Border
				if atLimit {
					bg, fg = pal.DisabledBg, pal.DisabledText
				}
				return s.layoutFullPillButton(gtx, &s.presetClicks[idx], !atLimit, bg, fg, bdr, met, formatShortDuration(presets[idx]))
			}))
		}
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, kids...)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return renderRow(gtx, 0) }),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return renderRow(gtx, 3) }),
	)
}

func (s *Shell) layoutPresetEditGrid(gtx layout.Context, pal Palette, met Metrics) layout.Dimensions {
	renderRow := func(gtx layout.Context, start int) layout.Dimensions {
		var kids []layout.FlexChild
		for offset := 0; offset < 3; offset++ {
			idx := start + offset
			if offset > 0 {
				kids = append(kids, layout.Rigid(layout.Spacer{Width: met.Gap}.Layout))
			}
			kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if s.layoutEditorBox(gtx, pal, met, &s.presetEditors[idx], "e.g. 5m") {
					s.SavePresetEdits()
				}
				return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X, Y: gtx.Dp(34)}}
			}))
		}
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, kids...)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 2, "Enter durations like 45s, 5m, 1h30m, 05:00, or whole minutes.")
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return renderRow(gtx, 0) }),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return renderRow(gtx, 3) }),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.presetSaveBtn, true, pal.Accent, pal.AccentFg, color.NRGBA{}, met, "Save")
				}),
				layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.presetDefaultBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Defaults")
				}),
				layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.presetCancelBtn, true, pal.Elevated, pal.TextMuted, pal.Border, met, "Cancel")
				}),
			)
		}),
	)
}

func (s *Shell) layoutTimerComposerCard(gtx layout.Context, pal Palette, met Metrics, st model.State) layout.Dimensions {
	atLimit := len(st.Timers) >= st.Settings.MaxTimers

	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(met.CardPad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.Text, text.Start, 1, "New Timer")
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.End}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.layoutLabeledEditor(gtx, pal, met, "Hours", &s.hoursEditor, "00", func() {
							s.SubmitManualTimer(true)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: 4, Right: 4, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.TextMuted, text.Middle, 1, ":")
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.layoutLabeledEditor(gtx, pal, met, "Minutes", &s.minsEditor, "00", func() {
							s.SubmitManualTimer(true)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: 4, Right: 4, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.TextMuted, text.Middle, 1, ":")
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.layoutLabeledEditor(gtx, pal, met, "Seconds", &s.secsEditor, "00", func() {
							s.SubmitManualTimer(true)
						})
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.layoutLabeledEditor(gtx, pal, met, "Label (optional)", &s.timerLabelEditor, "e.g. Deep Focus, Tea", func() {
					s.SubmitManualTimer(true)
				})
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.layoutSoundRow(gtx, pal, met, s.timerSoundID, &s.composerSoundClicks, &s.composerTestSoundBtn)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				bg, fg := pal.Accent, pal.AccentFg
				addBg, addFg := pal.Elevated, pal.Text
				if atLimit {
					bg, fg = pal.DisabledBg, pal.DisabledText
					addBg, addFg = pal.DisabledBg, pal.DisabledText
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.layoutFullPillButton(gtx, &s.manualStartBtn, !atLimit, bg, fg, color.NRGBA{}, met, "Start Timer")
					}),
					layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.manualAddBtn, !atLimit, addBg, addFg, pal.Border, met, "+ Add Idle")
					}),
				)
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

func (s *Shell) layoutSoundRow(
	gtx layout.Context,
	pal Palette,
	met Metrics,
	selectedID string,
	clicks *[4]widget.Clickable,
	testBtn *widget.Clickable,
) layout.Dimensions {
	selectedID = normalizeTimerSoundID(selectedID)
	var kids []layout.FlexChild
	for i, ch := range timerSoundChoices {
		idx := i
		opt := ch
		active := selectedID == opt.id
		kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			bg, fg, bdr := pal.Elevated, pal.TextMuted, pal.Border
			if active {
				bg, fg, bdr = pal.AccentSoft, pal.Accent, pal.Accent
			}
			return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return s.layoutFullPillButton(gtx, &clicks[idx], true, bg, fg, bdr, met, opt.name)
			})
		}))
	}
	if testBtn != nil {
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutPillButton(gtx, testBtn, selectedID != audio.SoundSilent, pal.Elevated, pal.Text, pal.Border, met, "Test")
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 1, "Alert Sound")
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, kids...)
		}),
	)
}

func (s *Shell) layoutTimerItemCard(gtx layout.Context, pal Palette, met Metrics, st model.State, now time.Time, idx int, selected bool) layout.Dimensions {
	t := st.Timers[idx]
	cw := &s.timerCards[idx]
	pad := met.CardPad
	if met.SlimCards {
		pad = unit.Dp(8)
	}

	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(pad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if s.editingTimerID == t.ID {
			return s.layoutTimerEditBody(gtx, pal, met, t, cw)
		}
		return s.layoutTimerActiveBody(gtx, pal, met, t, now, cw)
	})
	call := m.Stop()

	sz := image.Point{X: gtx.Constraints.Max.X, Y: dims.Size.Y}
	radius := gtx.Dp(met.CornerRadius)
	fillRRect(gtx.Ops, sz, radius, pal.Surface)
	borderCol := pal.Border
	borderW := float32(1)
	if t.State == model.StateFinished {
		borderCol = pal.Success
		borderW = 1.5
	} else if selected {
		borderCol = pal.Accent
		borderW = 1.5
	}
	strokeRRect(gtx.Ops, sz, radius, borderW, borderCol)
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

func (s *Shell) layoutTimerActiveBody(gtx layout.Context, pal Palette, met Metrics, t model.Timer, now time.Time, cw *timerCardWidgets) layout.Dimensions {
	rem := timerRemaining(t, now)
	label := t.Label
	if label == "" {
		label = formatShortDuration(t.Total) + " Timer"
	}
	badgeCol := stateColor(pal, t.State)
	clockText := formatCountdown(rem)
	soundName := soundDisplayName(t.SoundID)
	sub := fmt.Sprintf("Total %s · %s · %s", formatShortDuration(t.Total), string(t.State), soundName)

	var frac float32
	if t.Total > 0 {
		frac = float32(rem) / float32(t.Total)
		if frac < 0 {
			frac = 0
		} else if frac > 1 {
			frac = 1
		}
	}

	toggleLabel := "Start"
	toggleBg, toggleFg := pal.Accent, pal.AccentFg
	switch t.State {
	case model.StateRunning:
		toggleLabel = "Pause"
		toggleBg, toggleFg = pal.Warning, nrgba(0x09, 0x0D, 0x12, 0xFF)
	case model.StatePaused:
		toggleLabel = "Resume"
	}

	canReset := t.State != model.StateIdle
	resetBg, resetFg := pal.Elevated, pal.Text
	if !canReset {
		resetBg, resetFg = pal.DisabledBg, pal.DisabledText
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if met.SlimCards {
						return layout.Dimensions{}
					}
					return layout.Inset{Right: met.Gap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						ringPx := gtx.Dp(40)
						drawProgressRing(gtx.Ops, ringPx, frac, pal.Border, badgeCol)
						return layout.Dimensions{Size: image.Point{X: ringPx, Y: ringPx}}
					})
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.Text, text.Start, 1, label)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.paintText(gtx, s.shaper.Regular, met.Caption, badgeCol, text.Start, 1, sub)
						}),
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Bold, met.Title, pal.Text, text.End, 1, clockText)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &cw.toggleBtn, true, toggleBg, toggleFg, color.NRGBA{}, met, toggleLabel)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &cw.restartBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Restart")
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &cw.resetBtn, canReset, resetBg, resetFg, pal.Border, met, "Reset")
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X}}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &cw.editBtn, true, pal.Elevated, pal.TextMuted, pal.Border, met, "Edit")
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &cw.deleteBtn, true, pal.Elevated, pal.Danger, pal.Border, met, "Del")
				}),
			)
		}),
	)
}

func (s *Shell) layoutTimerEditBody(gtx layout.Context, pal Palette, met Metrics, t model.Timer, cw *timerCardWidgets) layout.Dimensions {
	canEditDuration := t.State == model.StateIdle || t.State == model.StateFinished
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Edit Timer")
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutLabeledEditor(gtx, pal, met, "Label", &s.editLabelEditor, "Timer label", func() {
				s.SaveTimerEdit()
			})
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !canEditDuration {
				note := fmt.Sprintf("Duration locked at %s while %s (reset timer to edit).", formatShortDuration(t.Total), t.State)
				return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 2, note)
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.End}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.layoutLabeledEditor(gtx, pal, met, "Hours", &s.editHoursEditor, "0", func() {
						s.SaveTimerEdit()
					})
				}),
				layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.layoutLabeledEditor(gtx, pal, met, "Minutes", &s.editMinsEditor, "00", func() {
						s.SaveTimerEdit()
					})
				}),
				layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.layoutLabeledEditor(gtx, pal, met, "Seconds", &s.editSecsEditor, "00", func() {
						s.SaveTimerEdit()
					})
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutSoundRow(gtx, pal, met, s.editSoundID, &s.editSoundClicks, nil)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.editSaveBtn, true, pal.Accent, pal.AccentFg, color.NRGBA{}, met, "Save")
				}),
				layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.editCancelBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Cancel")
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X}}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &cw.deleteBtn, true, pal.Elevated, pal.Danger, pal.Border, met, "Del")
				}),
			)
		}),
	)
}

func (s *Shell) layoutLabeledEditor(gtx layout.Context, pal Palette, met Metrics, title string, ed *widget.Editor, hint string, onSubmit func()) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 1, title)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if s.layoutEditorBox(gtx, pal, met, ed, hint) && onSubmit != nil {
				onSubmit()
			}
			return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X, Y: gtx.Dp(34)}}
		}),
	)
}

func (s *Shell) layoutEditorBox(gtx layout.Context, pal Palette, met Metrics, ed *widget.Editor, hint string) bool {
	submitted := false
	for {
		ev, ok := ed.Update(gtx)
		if !ok {
			break
		}
		if _, isSub := ev.(widget.SubmitEvent); isSub {
			submitted = true
		}
	}

	mText := op.Record(gtx.Ops)
	paint.ColorOp{Color: pal.Text}.Add(gtx.Ops)
	textMat := mText.Stop()

	mSel := op.Record(gtx.Ops)
	paint.ColorOp{Color: pal.AccentSoft}.Add(gtx.Ops)
	selMat := mSel.Stop()

	focused := gtx.Focused(ed)
	borderCol := pal.Border
	if focused {
		borderCol = pal.Accent
	}

	m := op.Record(gtx.Ops)
	boxDims := layout.Inset{Top: 7, Bottom: 7, Left: 9, Right: 9}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		if ed.Len() == 0 && !focused && hint != "" {
			hDims := s.paintText(gtx, s.shaper.Regular, met.Body, pal.DisabledText, ed.Alignment, 1, hint)
			edGtx := gtx
			edGtx.Constraints.Min.X = edGtx.Constraints.Max.X
			edGtx.Constraints.Min.Y = max(edGtx.Constraints.Min.Y, hDims.Size.Y)
			edDims := ed.Layout(edGtx, s.shaper.Shaper, s.shaper.Regular, met.Body, textMat, selMat)
			return layout.Dimensions{
				Size:     image.Point{X: max(edDims.Size.X, hDims.Size.X), Y: max(edDims.Size.Y, hDims.Size.Y)},
				Baseline: edDims.Baseline,
			}
		}
		return ed.Layout(gtx, s.shaper.Shaper, s.shaper.Regular, met.Body, textMat, selMat)
	})
	call := m.Stop()

	minH := gtx.Dp(34)
	sz := image.Point{X: gtx.Constraints.Max.X, Y: max(minH, boxDims.Size.Y)}
	radius := gtx.Dp(met.CornerRadius)
	fillRRect(gtx.Ops, sz, radius, pal.Elevated)
	strokeRRect(gtx.Ops, sz, radius, 1, borderCol)
	call.Add(gtx.Ops)
	return submitted
}

func (s *Shell) layoutFullPillButton(gtx layout.Context, click *widget.Clickable, enabled bool, bg, fg, border color.NRGBA, met Metrics, label string) layout.Dimensions {
	draw := func(gtx layout.Context) layout.Dimensions {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Top: 6, Bottom: 6, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Caption, fg, text.Middle, 1, label)
		})
		call := m.Stop()
		sz := image.Point{X: max(dims.Size.X, gtx.Constraints.Max.X), Y: dims.Size.Y}
		radius := gtx.Dp(met.ButtonRadius)
		fillRRect(gtx.Ops, sz, radius, bg)
		if border.A > 0 {
			strokeRRect(gtx.Ops, sz, radius, 1, border)
		}
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: sz}
	}
	if !enabled {
		return draw(gtx)
	}
	return click.Layout(gtx, draw)
}

// drawProgressRing renders a flat vector countdown progress ring in pure Gio ops.
func drawProgressRing(ops *op.Ops, px int, frac float32, trackCol, arcCol color.NRGBA) {
	if px <= 8 {
		return
	}
	sz := float32(px)
	cx, cy := sz*0.5, sz*0.5
	strokeW := max(float32(3), sz*0.1)
	r := sz*0.5 - strokeW*0.6

	strokeCircle(ops, cx, cy, r, strokeW, trackCol)
	if frac <= 0 {
		return
	}
	if frac >= 1 {
		strokeCircle(ops, cx, cy, r, strokeW, arcCol)
		return
	}

	const steps = 28
	n := max(1, int(math.Ceil(float64(frac)*steps)))
	startAngle := -math.Pi / 2
	sweep := float64(frac) * 2 * math.Pi

	var p clip.Path
	p.Begin(ops)
	p.MoveTo(f32.Pt(cx+r*float32(math.Cos(startAngle)), cy+r*float32(math.Sin(startAngle))))
	for i := 1; i <= n; i++ {
		ang := startAngle + sweep*float64(i)/float64(n)
		p.LineTo(f32.Pt(cx+r*float32(math.Cos(ang)), cy+r*float32(math.Sin(ang))))
	}
	paint.FillShape(ops, arcCol, clip.Stroke{Path: p.End(), Width: strokeW}.Op())
}

func timerRemaining(t model.Timer, now time.Time) time.Duration {
	switch t.State {
	case model.StateRunning:
		if r := t.EndAt.Sub(now); r > 0 {
			return r
		}
		return 0
	case model.StateFinished:
		return 0
	default:
		return t.Remaining
	}
}

func splitHMS(d time.Duration) (h, m, sec int) {
	d = max(0, d.Round(time.Second))
	h = int(d / time.Hour)
	m = int((d % time.Hour) / time.Minute)
	sec = int((d % time.Minute) / time.Second)
	return h, m, sec
}

func normalizeTimerSoundID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return audio.DefaultSoundID
	}
	return id
}

func soundDisplayName(soundID string) string {
	info, err := audio.ResolveSoundID(soundID)
	if err != nil {
		return "Chime"
	}
	return info.Name
}
