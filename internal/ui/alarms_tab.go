package ui

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"maiclock/internal/audio"
	"maiclock/internal/ipc"
	"maiclock/internal/model"
)

const alarmWeekendDays model.Days = 1<<time.Saturday | 1<<time.Sunday

var alarmWeekdayOptions = [7]struct {
	day   time.Weekday
	short string
}{
	{time.Sunday, "Su"},
	{time.Monday, "Mo"},
	{time.Tuesday, "Tu"},
	{time.Wednesday, "We"},
	{time.Thursday, "Th"},
	{time.Friday, "Fr"},
	{time.Saturday, "Sa"},
}

var alarmDayPresets = [4]struct {
	label string
	days  model.Days
}{
	{"Once", 0},
	{"Daily", model.AllDays},
	{"Weekdays", model.Weekdays},
	{"Weekends", alarmWeekendDays},
}

type alarmCardWidgets struct {
	toggleBtn widget.Clickable
	editBtn   widget.Clickable
	deleteBtn widget.Clickable
}

// ParseAlarmTimeInput parses separate 24-hour Hour/Minute inputs or a combined
// 24h/12h time string in hourStr (such as "07:30", "7:30 pm", or "7am") when
// minStr is empty.
func ParseAlarmTimeInput(hourStr, minStr string) (hour, minute int, err error) {
	hRaw := strings.TrimSpace(hourStr)
	mRaw := strings.TrimSpace(minStr)

	if hRaw == "" && mRaw == "" {
		return 0, 0, fmt.Errorf("%w: enter alarm hour and minute", model.ErrInvalid)
	}

	if mRaw == "" {
		lower := strings.ToLower(hRaw)
		isAM := strings.HasSuffix(lower, "am")
		isPM := strings.HasSuffix(lower, "pm")
		if isAM || isPM {
			body := strings.TrimSpace(hRaw[:len(hRaw)-2])
			if body == "" {
				return 0, 0, fmt.Errorf("%w: invalid alarm time %q", model.ErrInvalid, hourStr)
			}
			var h12, m int
			if strings.Contains(body, ":") {
				parts := strings.Split(body, ":")
				if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
					return 0, 0, fmt.Errorf("%w: invalid alarm time %q", model.ErrInvalid, hourStr)
				}
				h12, err = parseBoundedInt("hour", strings.TrimSpace(parts[0]), 1, 12)
				if err != nil {
					return 0, 0, err
				}
				m, err = parseBoundedInt("minute", strings.TrimSpace(parts[1]), 0, 59)
				if err != nil {
					return 0, 0, err
				}
			} else {
				h12, err = parseBoundedInt("hour", body, 1, 12)
				if err != nil {
					return 0, 0, err
				}
			}
			if isAM {
				if h12 == 12 {
					h12 = 0
				}
			} else if h12 != 12 {
				h12 += 12
			}
			return h12, m, nil
		}

		if strings.Contains(hRaw, ":") {
			parts := strings.Split(hRaw, ":")
			if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
				return 0, 0, fmt.Errorf("%w: invalid alarm time %q (expected HH:MM)", model.ErrInvalid, hourStr)
			}
			h, err := parseBoundedInt("hour", strings.TrimSpace(parts[0]), 0, 23)
			if err != nil {
				return 0, 0, err
			}
			m, err := parseBoundedInt("minute", strings.TrimSpace(parts[1]), 0, 59)
			if err != nil {
				return 0, 0, err
			}
			return h, m, nil
		}
	}

	if hRaw == "" {
		return 0, 0, fmt.Errorf("%w: hour is required", model.ErrInvalid)
	}
	h, err := parseBoundedInt("hour", hRaw, 0, 23)
	if err != nil {
		return 0, 0, err
	}
	m, err := parseBoundedInt("minute", mRaw, 0, 59)
	if err != nil {
		return 0, 0, err
	}
	return h, m, nil
}

func (s *Shell) initAlarmTabWidgets() {
	s.alarmHourEditor.SingleLine = true
	s.alarmHourEditor.Submit = true
	s.alarmHourEditor.MaxLen = 10
	s.alarmHourEditor.Alignment = text.Middle

	s.alarmMinEditor.SingleLine = true
	s.alarmMinEditor.Submit = true
	s.alarmMinEditor.MaxLen = 2
	s.alarmMinEditor.InputHint = key.HintNumeric
	s.alarmMinEditor.Alignment = text.Middle

	s.alarmLabelEditor.SingleLine = true
	s.alarmLabelEditor.Submit = true
	s.alarmLabelEditor.MaxLen = maxTimerLabelRunes

	s.alarmEditHourEditor.SingleLine = true
	s.alarmEditHourEditor.Submit = true
	s.alarmEditHourEditor.MaxLen = 10
	s.alarmEditHourEditor.Alignment = text.Middle

	s.alarmEditMinEditor.SingleLine = true
	s.alarmEditMinEditor.Submit = true
	s.alarmEditMinEditor.MaxLen = 2
	s.alarmEditMinEditor.InputHint = key.HintNumeric
	s.alarmEditMinEditor.Alignment = text.Middle

	s.alarmEditLabelEditor.SingleLine = true
	s.alarmEditLabelEditor.Submit = true
	s.alarmEditLabelEditor.MaxLen = maxTimerLabelRunes

	s.alarmSoundID = audio.DefaultSoundID
	s.alarmEditSoundID = audio.DefaultSoundID
}

func (s *Shell) ensureAlarmCards(n int) {
	if cap(s.alarmCards) < n {
		next := make([]alarmCardWidgets, n)
		copy(next, s.alarmCards)
		s.alarmCards = next
		return
	}
	s.alarmCards = s.alarmCards[:n]
}

// SetAlarmComposerInput populates the New Alarm composer fields.
func (s *Shell) SetAlarmComposerInput(hour, min, label string, days model.Days, soundID string) {
	s.alarmHourEditor.SetText(hour)
	s.alarmMinEditor.SetText(min)
	s.alarmLabelEditor.SetText(label)
	s.alarmDays = days & model.AllDays
	if soundID != "" {
		s.alarmSoundID = normalizeTimerSoundID(soundID)
	}
}

// ToggleAlarmComposerDay toggles weekday day in the New Alarm repeat bitmask.
func (s *Shell) ToggleAlarmComposerDay(day time.Weekday) {
	s.alarmDays ^= 1 << uint(day)
}

// SetAlarmEditInput populates the inline alarm edit fields for the active edit.
func (s *Shell) SetAlarmEditInput(hour, min, label string, days model.Days, soundID string) {
	s.alarmEditHourEditor.SetText(hour)
	s.alarmEditMinEditor.SetText(min)
	s.alarmEditLabelEditor.SetText(label)
	s.alarmEditDays = days & model.AllDays
	if soundID != "" {
		s.alarmEditSoundID = normalizeTimerSoundID(soundID)
	}
}

func (s *Shell) hasAlarmTimeInput() bool {
	return strings.TrimSpace(s.alarmHourEditor.Text()) != "" ||
		strings.TrimSpace(s.alarmMinEditor.Text()) != ""
}

// SubmitNewAlarm validates time, label, repeat days, sound, and MaxAlarms, then dispatches CmdAlarmAdd.
func (s *Shell) SubmitNewAlarm() bool {
	snap, _ := s.Snapshot()
	if msg := limitMessage(snap.State, TabAlarms); msg != "" {
		s.lastError = msg
		return false
	}
	hour, minute, err := ParseAlarmTimeInput(s.alarmHourEditor.Text(), s.alarmMinEditor.Text())
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	label, err := ValidateTimerLabel(s.alarmLabelEditor.Text())
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	if label == "" {
		label = "Alarm"
	}
	enabled := true
	if !s.dispatchCmd(ipc.CmdAlarmAdd, ipc.AlarmAddParams{
		Label:   label,
		Hour:    hour,
		Minute:  minute,
		Days:    s.alarmDays,
		Enabled: &enabled,
		SoundID: normalizeTimerSoundID(s.alarmSoundID),
	}) {
		return false
	}
	s.alarmHourEditor.SetText("")
	s.alarmMinEditor.SetText("")
	s.alarmLabelEditor.SetText("")
	s.alarmDays = 0
	s.clearFocusPending = true
	return true
}

// BeginAlarmEdit opens inline editing for the alarm identified by id.
func (s *Shell) BeginAlarmEdit(id string) {
	snap, _ := s.Snapshot()
	for _, a := range snap.State.Alarms {
		if a.ID == id {
			s.editingAlarmID = a.ID
			s.alarmEditHourEditor.SetText(fmt.Sprintf("%02d", a.Hour))
			s.alarmEditMinEditor.SetText(fmt.Sprintf("%02d", a.Minute))
			s.alarmEditLabelEditor.SetText(a.Label)
			s.alarmEditDays = a.Days
			s.alarmEditSoundID = normalizeTimerSoundID(a.SoundID)
			s.lastError = ""
			return
		}
	}
}

// CancelAlarmEdit closes inline alarm editing without saving.
func (s *Shell) CancelAlarmEdit() {
	s.editingAlarmID = ""
	s.clearFocusPending = true
	s.lastError = ""
}

// SaveAlarmEdit validates inline alarm edits and dispatches CmdAlarmEdit.
func (s *Shell) SaveAlarmEdit() bool {
	if s.editingAlarmID == "" {
		return false
	}
	hour, minute, err := ParseAlarmTimeInput(s.alarmEditHourEditor.Text(), s.alarmEditMinEditor.Text())
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	label, err := ValidateTimerLabel(s.alarmEditLabelEditor.Text())
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	if label == "" {
		label = "Alarm"
	}
	days := s.alarmEditDays
	soundID := normalizeTimerSoundID(s.alarmEditSoundID)
	if !s.dispatchCmd(ipc.CmdAlarmEdit, ipc.AlarmEditParams{
		ID:      s.editingAlarmID,
		Label:   &label,
		Hour:    &hour,
		Minute:  &minute,
		Days:    &days,
		SoundID: &soundID,
	}) {
		return false
	}
	s.editingAlarmID = ""
	s.clearFocusPending = true
	return true
}

// AlarmCardAction invokes "toggle", "edit", or "delete" on the alarm identified by id.
func (s *Shell) AlarmCardAction(id, action string) bool {
	snap, _ := s.Snapshot()
	for i, a := range snap.State.Alarms {
		if a.ID == id {
			return s.performAlarmCardAction(i, a, action)
		}
	}
	return false
}

func (s *Shell) performAlarmCardAction(idx int, a model.Alarm, action string) bool {
	s.setSelectedIndex(TabAlarms, idx)
	switch action {
	case "toggle":
		return s.dispatchCmd(ipc.CmdAlarmToggle, ipc.AlarmToggleParams{ID: a.ID})
	case "edit":
		if s.editingAlarmID == a.ID {
			s.CancelAlarmEdit()
		} else {
			s.BeginAlarmEdit(a.ID)
		}
		return true
	case "delete":
		if s.editingAlarmID == a.ID {
			s.editingAlarmID = ""
		}
		return s.dispatchCmd(ipc.CmdAlarmDelete, ipc.IDParams{ID: a.ID})
	default:
		return false
	}
}

func processDayPickerClicks(gtx layout.Context, days *model.Days, dayClicks *[7]widget.Clickable, presetClicks *[4]widget.Clickable) {
	for i := range dayClicks {
		if dayClicks[i].Clicked(gtx) {
			*days ^= 1 << uint(alarmWeekdayOptions[i].day)
		}
	}
	for i := range presetClicks {
		if presetClicks[i].Clicked(gtx) {
			*days = alarmDayPresets[i].days
		}
	}
}

func (s *Shell) processAlarmClicks(gtx layout.Context) {
	processDayPickerClicks(gtx, &s.alarmDays, &s.alarmDayClicks, &s.alarmDayPresetClicks)
	for i := range s.alarmSoundClicks {
		if s.alarmSoundClicks[i].Clicked(gtx) && i < len(timerSoundChoices) {
			s.alarmSoundID = timerSoundChoices[i].id
		}
	}
	if s.alarmTestSoundBtn.Clicked(gtx) {
		s.dispatchCmd(ipc.CmdTestSound, ipc.TestSoundParams{SoundID: normalizeTimerSoundID(s.alarmSoundID)})
	}
	if s.alarmAddBtn.Clicked(gtx) {
		s.SubmitNewAlarm()
	}

	processDayPickerClicks(gtx, &s.alarmEditDays, &s.alarmEditDayClicks, &s.alarmEditDayPresetClicks)
	for i := range s.alarmEditSoundClicks {
		if s.alarmEditSoundClicks[i].Clicked(gtx) && i < len(timerSoundChoices) {
			s.alarmEditSoundID = timerSoundChoices[i].id
		}
	}
	if s.alarmEditSaveBtn.Clicked(gtx) {
		s.SaveAlarmEdit()
	}
	if s.alarmEditCancelBtn.Clicked(gtx) {
		s.CancelAlarmEdit()
	}

	snap, _ := s.Snapshot()
	alarms := snap.State.Alarms
	for i := 0; i < len(alarms) && i < len(s.alarmCards); i++ {
		a := alarms[i]
		cw := &s.alarmCards[i]
		if cw.toggleBtn.Clicked(gtx) {
			s.performAlarmCardAction(i, a, "toggle")
		}
		if cw.editBtn.Clicked(gtx) {
			s.performAlarmCardAction(i, a, "edit")
		}
		if cw.deleteBtn.Clicked(gtx) {
			s.performAlarmCardAction(i, a, "delete")
		}
	}
}

func (s *Shell) hasFocusedAlarmEditor(gtx layout.Context) bool {
	if gtx.Focused(&s.alarmHourEditor) ||
		gtx.Focused(&s.alarmMinEditor) ||
		gtx.Focused(&s.alarmLabelEditor) {
		return true
	}
	if s.editingAlarmID != "" {
		if gtx.Focused(&s.alarmEditHourEditor) ||
			gtx.Focused(&s.alarmEditMinEditor) ||
			gtx.Focused(&s.alarmEditLabelEditor) {
			return true
		}
	}
	return false
}

func (s *Shell) alarmTabListCount(st model.State) int {
	if len(st.Alarms) == 0 {
		return 2 // composer + empty state
	}
	return 1 + len(st.Alarms)
}

func (s *Shell) layoutAlarmListRow(gtx layout.Context, pal Palette, met Metrics, snap ipc.StateSnapshot, row int) layout.Dimensions {
	if row == 0 {
		return s.layoutAlarmComposerCard(gtx, pal, met, snap.State)
	}
	if len(snap.State.Alarms) == 0 {
		return s.layoutEmptyState(gtx, pal, met)
	}
	idx := row - 1
	s.ensureItemClicks(len(snap.State.Alarms))
	s.ensureAlarmCards(len(snap.State.Alarms))
	selected := idx == s.SelectedIndex(TabAlarms)
	return s.itemClicks[idx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return s.layoutAlarmItemCard(gtx, pal, met, snap.State, idx, selected)
	})
}

func (s *Shell) layoutAlarmComposerCard(gtx layout.Context, pal Palette, met Metrics, st model.State) layout.Dimensions {
	atLimit := len(st.Alarms) >= st.Settings.MaxAlarms

	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(met.CardPad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.Text, text.Start, 1, "New Alarm")
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.End}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.layoutLabeledEditor(gtx, pal, met, "Hour (24h or 7:30pm)", &s.alarmHourEditor, "07", func() {
							s.SubmitNewAlarm()
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: 4, Right: 4, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.TextMuted, text.Middle, 1, ":")
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.layoutLabeledEditor(gtx, pal, met, "Minute", &s.alarmMinEditor, "00", func() {
							s.SubmitNewAlarm()
						})
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.layoutLabeledEditor(gtx, pal, met, "Label (optional)", &s.alarmLabelEditor, "e.g. Wake up, Standup", func() {
					s.SubmitNewAlarm()
				})
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.layoutDaysPicker(gtx, pal, met, s.alarmDays, &s.alarmDayClicks, &s.alarmDayPresetClicks)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.layoutSoundRow(gtx, pal, met, s.alarmSoundID, &s.alarmSoundClicks, &s.alarmTestSoundBtn)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				bg, fg := pal.Accent, pal.AccentFg
				if atLimit {
					bg, fg = pal.DisabledBg, pal.DisabledText
				}
				return s.layoutFullPillButton(gtx, &s.alarmAddBtn, !atLimit, bg, fg, color.NRGBA{}, met, "+ Add Alarm")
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

func (s *Shell) layoutDaysPicker(
	gtx layout.Context,
	pal Palette,
	met Metrics,
	days model.Days,
	dayClicks *[7]widget.Clickable,
	presetClicks *[4]widget.Clickable,
) layout.Dimensions {
	var dayKids []layout.FlexChild
	for i, opt := range alarmWeekdayOptions {
		idx := i
		entry := opt
		active := days.Has(entry.day)
		dayKids = append(dayKids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			bg, fg, bdr := pal.Elevated, pal.TextMuted, pal.Border
			if active {
				bg, fg, bdr = pal.AccentSoft, pal.Accent, pal.Accent
			}
			rightPad := 3
			if idx == len(alarmWeekdayOptions)-1 {
				rightPad = 0
			}
			return layout.Inset{Right: unit.Dp(rightPad)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return s.layoutFullPillButton(gtx, &dayClicks[idx], true, bg, fg, bdr, met, entry.short)
			})
		}))
	}

	var presetKids []layout.FlexChild
	for i, p := range alarmDayPresets {
		idx := i
		entry := p
		active := days == entry.days
		presetKids = append(presetKids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			bg, fg, bdr := pal.Elevated, pal.TextMuted, pal.Border
			if active {
				bg, fg, bdr = pal.AccentSoft, pal.Accent, pal.Accent
			}
			rightPad := 4
			if idx == len(alarmDayPresets)-1 {
				rightPad = 0
			}
			return layout.Inset{Right: unit.Dp(rightPad)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return s.layoutFullPillButton(gtx, &presetClicks[idx], true, bg, fg, bdr, met, entry.label)
			})
		}))
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 1, "Repeat")
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, dayKids...)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, presetKids...)
		}),
	)
}

func (s *Shell) layoutAlarmItemCard(gtx layout.Context, pal Palette, met Metrics, st model.State, idx int, selected bool) layout.Dimensions {
	a := st.Alarms[idx]
	cw := &s.alarmCards[idx]
	pad := met.CardPad
	if met.SlimCards {
		pad = unit.Dp(8)
	}

	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(pad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if s.editingAlarmID == a.ID {
			return s.layoutAlarmEditBody(gtx, pal, met, cw)
		}
		return s.layoutAlarmActiveBody(gtx, pal, met, a, st.Settings.TimeFormat24h, cw)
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

func (s *Shell) layoutAlarmActiveBody(gtx layout.Context, pal Palette, met Metrics, a model.Alarm, use24h bool, cw *alarmCardWidgets) layout.Dimensions {
	title := formatAlarmClock(a.Hour, a.Minute, use24h)
	label := strings.TrimSpace(a.Label)
	if label == "" {
		label = "Alarm"
	}
	sub := fmt.Sprintf("%s · %s · %s", label, formatDaysSummary(a.Days), soundDisplayName(a.SoundID))

	toggleLabel := "Off"
	toggleBg, toggleFg, toggleBorder := pal.Elevated, pal.TextMuted, pal.Border
	if a.Enabled {
		toggleLabel = "On"
		toggleBg, toggleFg, toggleBorder = pal.Accent, pal.AccentFg, pal.Accent
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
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
					return s.layoutPillButton(gtx, &cw.toggleBtn, true, toggleBg, toggleFg, toggleBorder, met, toggleLabel)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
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

func (s *Shell) layoutAlarmEditBody(gtx layout.Context, pal Palette, met Metrics, cw *alarmCardWidgets) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Edit Alarm")
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.End}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.layoutLabeledEditor(gtx, pal, met, "Hour", &s.alarmEditHourEditor, "07", func() {
						s.SaveAlarmEdit()
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: 4, Right: 4, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.TextMuted, text.Middle, 1, ":")
					})
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.layoutLabeledEditor(gtx, pal, met, "Minute", &s.alarmEditMinEditor, "00", func() {
						s.SaveAlarmEdit()
					})
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutLabeledEditor(gtx, pal, met, "Label", &s.alarmEditLabelEditor, "Alarm label", func() {
				s.SaveAlarmEdit()
			})
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutDaysPicker(gtx, pal, met, s.alarmEditDays, &s.alarmEditDayClicks, &s.alarmEditDayPresetClicks)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutSoundRow(gtx, pal, met, s.alarmEditSoundID, &s.alarmEditSoundClicks, nil)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.alarmEditSaveBtn, true, pal.Accent, pal.AccentFg, color.NRGBA{}, met, "Save")
				}),
				layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.alarmEditCancelBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Cancel")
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
