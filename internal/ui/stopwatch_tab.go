package ui

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"maiclock/internal/ipc"
	"maiclock/internal/model"
)

const maxDisplayedLaps = 8

type stopwatchCardWidgets struct {
	toggleBtn widget.Clickable
	lapBtn    widget.Clickable
	resetBtn  widget.Clickable
	editBtn   widget.Clickable
	deleteBtn widget.Clickable
}

// StopwatchLapRow describes one recorded lap with its per-lap split and cumulative total.
type StopwatchLapRow struct {
	Index int
	Split time.Duration
	Total time.Duration
}

// StopwatchElapsed returns the elapsed duration for sw at now without mutating state.
func StopwatchElapsed(sw model.Stopwatch, now time.Time) time.Duration {
	elapsed := max(0, sw.Accum)
	if sw.State == model.StateRunning && !sw.StartedAt.IsZero() {
		if d := now.Sub(sw.StartedAt); d > 0 {
			elapsed += d
		}
	}
	return elapsed
}

// StopwatchLapSplits computes 1-based lap rows with per-lap split durations from cumulative laps.
func StopwatchLapSplits(laps []time.Duration) []StopwatchLapRow {
	if len(laps) == 0 {
		return nil
	}
	rows := make([]StopwatchLapRow, len(laps))
	var prev time.Duration
	for i, total := range laps {
		split := total - prev
		if split < 0 {
			split = 0
		}
		rows[i] = StopwatchLapRow{
			Index: i + 1,
			Split: split,
			Total: total,
		}
		prev = total
	}
	return rows
}

func (s *Shell) initStopwatchTabWidgets() {
	s.stopwatchLabelEditor.SingleLine = true
	s.stopwatchLabelEditor.Submit = true
	s.stopwatchLabelEditor.MaxLen = maxTimerLabelRunes

	s.stopwatchEditEditor.SingleLine = true
	s.stopwatchEditEditor.Submit = true
	s.stopwatchEditEditor.MaxLen = maxTimerLabelRunes
}

func (s *Shell) ensureStopwatchCards(n int) {
	if cap(s.stopwatchCards) < n {
		next := make([]stopwatchCardWidgets, n)
		copy(next, s.stopwatchCards)
		s.stopwatchCards = next
		return
	}
	s.stopwatchCards = s.stopwatchCards[:n]
}

// SetStopwatchComposerInput sets the label input in the New Stopwatch composer.
func (s *Shell) SetStopwatchComposerInput(label string) {
	s.stopwatchLabelEditor.SetText(label)
}

// SetStopwatchEditInput sets the label input for the active inline stopwatch edit.
func (s *Shell) SetStopwatchEditInput(label string) {
	s.stopwatchEditEditor.SetText(label)
}

// SubmitNewStopwatch validates the optional label and stopwatch limit, then dispatches CmdStopwatchAdd.
func (s *Shell) SubmitNewStopwatch(startImmediately bool) bool {
	snap, _ := s.Snapshot()
	if msg := limitMessage(snap.State, TabStopwatch); msg != "" {
		s.lastError = msg
		return false
	}
	label, err := ValidateTimerLabel(s.stopwatchLabelEditor.Text())
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	if label == "" {
		label = fmt.Sprintf("Stopwatch %d", len(snap.State.Stopwatches)+1)
	}
	if !s.dispatchCmd(ipc.CmdStopwatchAdd, ipc.StopwatchAddParams{
		Label:            label,
		StartImmediately: startImmediately,
	}) {
		return false
	}
	s.stopwatchLabelEditor.SetText("")
	s.clearFocusPending = true
	return true
}

// BeginStopwatchEdit opens inline renaming for the stopwatch with id.
func (s *Shell) BeginStopwatchEdit(id string) {
	snap, _ := s.Snapshot()
	for _, sw := range snap.State.Stopwatches {
		if sw.ID == id {
			s.editingStopwatchID = sw.ID
			s.stopwatchEditEditor.SetText(sw.Label)
			s.lastError = ""
			return
		}
	}
}

// CancelStopwatchEdit closes inline stopwatch editing without saving.
func (s *Shell) CancelStopwatchEdit() {
	s.editingStopwatchID = ""
	s.clearFocusPending = true
	s.lastError = ""
}

// SaveStopwatchEdit validates and dispatches CmdStopwatchEdit for the active inline edit.
func (s *Shell) SaveStopwatchEdit() bool {
	if s.editingStopwatchID == "" {
		return false
	}
	label, err := ValidateTimerLabel(s.stopwatchEditEditor.Text())
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	if !s.dispatchCmd(ipc.CmdStopwatchEdit, ipc.StopwatchEditParams{
		ID:    s.editingStopwatchID,
		Label: label,
	}) {
		return false
	}
	s.editingStopwatchID = ""
	s.clearFocusPending = true
	return true
}

// StopwatchCardAction invokes "toggle", "lap", "reset", "edit", or "delete" on stopwatch id.
func (s *Shell) StopwatchCardAction(id, action string) bool {
	snap, _ := s.Snapshot()
	for i, sw := range snap.State.Stopwatches {
		if sw.ID == id {
			return s.performStopwatchCardAction(i, sw, action)
		}
	}
	return false
}

func (s *Shell) performStopwatchCardAction(idx int, sw model.Stopwatch, action string) bool {
	s.setSelectedIndex(TabStopwatch, idx)
	switch action {
	case "toggle":
		if sw.State == model.StateRunning {
			return s.dispatchCmd(ipc.CmdStopwatchPause, ipc.IDParams{ID: sw.ID})
		}
		return s.dispatchCmd(ipc.CmdStopwatchStart, ipc.IDParams{ID: sw.ID})
	case "lap":
		if sw.State == model.StateIdle {
			return false
		}
		return s.dispatchCmd(ipc.CmdStopwatchLap, ipc.IDParams{ID: sw.ID})
	case "reset":
		if sw.State == model.StateIdle {
			return false
		}
		return s.dispatchCmd(ipc.CmdStopwatchReset, ipc.IDParams{ID: sw.ID})
	case "edit":
		if s.editingStopwatchID == sw.ID {
			s.CancelStopwatchEdit()
		} else {
			s.BeginStopwatchEdit(sw.ID)
		}
		return true
	case "delete":
		if s.editingStopwatchID == sw.ID {
			s.editingStopwatchID = ""
		}
		return s.dispatchCmd(ipc.CmdStopwatchDelete, ipc.IDParams{ID: sw.ID})
	default:
		return false
	}
}

func (s *Shell) processStopwatchClicks(gtx layout.Context) {
	if s.stopwatchStartBtn.Clicked(gtx) {
		s.SubmitNewStopwatch(true)
	}
	if s.stopwatchAddIdleBtn.Clicked(gtx) {
		s.SubmitNewStopwatch(false)
	}
	if s.stopwatchEditSaveBtn.Clicked(gtx) {
		s.SaveStopwatchEdit()
	}
	if s.stopwatchEditCancelBtn.Clicked(gtx) {
		s.CancelStopwatchEdit()
	}

	snap, _ := s.Snapshot()
	stopwatches := snap.State.Stopwatches
	for i := 0; i < len(stopwatches) && i < len(s.stopwatchCards); i++ {
		sw := stopwatches[i]
		cw := &s.stopwatchCards[i]
		if cw.toggleBtn.Clicked(gtx) {
			s.performStopwatchCardAction(i, sw, "toggle")
		}
		if cw.lapBtn.Clicked(gtx) {
			s.performStopwatchCardAction(i, sw, "lap")
		}
		if cw.resetBtn.Clicked(gtx) {
			s.performStopwatchCardAction(i, sw, "reset")
		}
		if cw.editBtn.Clicked(gtx) {
			s.performStopwatchCardAction(i, sw, "edit")
		}
		if cw.deleteBtn.Clicked(gtx) {
			s.performStopwatchCardAction(i, sw, "delete")
		}
	}
}

func (s *Shell) hasFocusedStopwatchEditor(gtx layout.Context) bool {
	if gtx.Focused(&s.stopwatchLabelEditor) {
		return true
	}
	if s.editingStopwatchID != "" && gtx.Focused(&s.stopwatchEditEditor) {
		return true
	}
	return false
}

func (s *Shell) stopwatchTabListCount(st model.State) int {
	if len(st.Stopwatches) == 0 {
		return 2 // composer + empty state
	}
	return 1 + len(st.Stopwatches)
}

func (s *Shell) layoutStopwatchListRow(gtx layout.Context, pal Palette, met Metrics, snap ipc.StateSnapshot, now time.Time, row int) layout.Dimensions {
	if row == 0 {
		return s.layoutStopwatchComposerCard(gtx, pal, met, snap.State)
	}
	if len(snap.State.Stopwatches) == 0 {
		return s.layoutEmptyState(gtx, pal, met)
	}
	idx := row - 1
	s.ensureItemClicks(len(snap.State.Stopwatches))
	s.ensureStopwatchCards(len(snap.State.Stopwatches))
	selected := idx == s.SelectedIndex(TabStopwatch)
	return s.itemClicks[idx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return s.layoutStopwatchItemCard(gtx, pal, met, snap.State, now, idx, selected)
	})
}

func (s *Shell) layoutStopwatchComposerCard(gtx layout.Context, pal Palette, met Metrics, st model.State) layout.Dimensions {
	atLimit := len(st.Stopwatches) >= st.Settings.MaxStopwatches

	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(met.CardPad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.Text, text.Start, 1, "New Stopwatch")
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.layoutLabeledEditor(gtx, pal, met, "Label (optional)", &s.stopwatchLabelEditor, "e.g. Sprint, Workout", func() {
					s.SubmitNewStopwatch(true)
				})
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
						return s.layoutFullPillButton(gtx, &s.stopwatchStartBtn, !atLimit, bg, fg, color.NRGBA{}, met, "Start Stopwatch")
					}),
					layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.stopwatchAddIdleBtn, !atLimit, addBg, addFg, pal.Border, met, "+ Add Idle")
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

func (s *Shell) layoutStopwatchItemCard(gtx layout.Context, pal Palette, met Metrics, st model.State, now time.Time, idx int, selected bool) layout.Dimensions {
	sw := st.Stopwatches[idx]
	cw := &s.stopwatchCards[idx]
	pad := met.CardPad
	if met.SlimCards {
		pad = unit.Dp(8)
	}

	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(pad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if s.editingStopwatchID == sw.ID {
			return s.layoutStopwatchEditBody(gtx, pal, met, cw)
		}
		return s.layoutStopwatchActiveBody(gtx, pal, met, sw, now, cw)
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

func (s *Shell) layoutStopwatchActiveBody(gtx layout.Context, pal Palette, met Metrics, sw model.Stopwatch, now time.Time, cw *stopwatchCardWidgets) layout.Dimensions {
	elapsed := StopwatchElapsed(sw, now)
	label := sw.Label
	if strings.TrimSpace(label) == "" {
		label = "Stopwatch"
	}
	lapWord := "laps"
	if len(sw.Laps) == 1 {
		lapWord = "lap"
	}
	sub := fmt.Sprintf("%s · %d %s", string(sw.State), len(sw.Laps), lapWord)

	toggleLabel := "Start"
	toggleBg, toggleFg := pal.Accent, pal.AccentFg
	switch sw.State {
	case model.StateRunning:
		toggleLabel = "Pause"
		toggleBg, toggleFg = pal.Warning, nrgba(0x09, 0x0D, 0x12, 0xFF)
	case model.StatePaused:
		toggleLabel = "Resume"
	}

	canLap := sw.State != model.StateIdle && len(sw.Laps) < model.MaxLaps
	lapBg, lapFg := pal.Elevated, pal.Text
	if !canLap {
		lapBg, lapFg = pal.DisabledBg, pal.DisabledText
	}
	canReset := sw.State != model.StateIdle
	resetBg, resetFg := pal.Elevated, pal.Text
	if !canReset {
		resetBg, resetFg = pal.DisabledBg, pal.DisabledText
	}

	kids := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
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
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &cw.toggleBtn, true, toggleBg, toggleFg, color.NRGBA{}, met, toggleLabel)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &cw.lapBtn, canLap, lapBg, lapFg, pal.Border, met, "Lap")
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
	}

	if len(sw.Laps) > 0 {
		laps := StopwatchLapSplits(sw.Laps)
		kids = append(kids,
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.layoutStopwatchLaps(gtx, pal, met, laps)
			}),
		)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
}

func (s *Shell) layoutStopwatchLaps(gtx layout.Context, pal Palette, met Metrics, rows []StopwatchLapRow) layout.Dimensions {
	limit := min(len(rows), maxDisplayedLaps)
	var kids []layout.FlexChild
	kids = append(kids,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawHairline(gtx, pal.Border)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Bold, met.Caption, pal.TextMuted, text.Start, 1, "Lap")
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Bold, met.Caption, pal.TextMuted, text.End, 1, "Split")
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Bold, met.Caption, pal.TextMuted, text.End, 1, "Total")
				}),
			)
		}),
	)

	for i := 0; i < limit; i++ {
		r := rows[len(rows)-1-i]
		kids = append(kids,
			layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.Text, text.Start, 1, fmt.Sprintf("#%d", r.Index))
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.Accent, text.End, 1, formatStopwatch(r.Split))
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Bold, met.Caption, pal.Text, text.End, 1, formatStopwatch(r.Total))
					}),
				)
			}),
		)
	}

	if len(rows) > maxDisplayedLaps {
		kids = append(kids,
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				note := fmt.Sprintf("Showing latest %d of %d laps", maxDisplayedLaps, len(rows))
				return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.End, 1, note)
			}),
		)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
}

func (s *Shell) layoutStopwatchEditBody(gtx layout.Context, pal Palette, met Metrics, cw *stopwatchCardWidgets) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Edit Stopwatch")
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutLabeledEditor(gtx, pal, met, "Label", &s.stopwatchEditEditor, "Stopwatch label", func() {
				s.SaveStopwatchEdit()
			})
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.stopwatchEditSaveBtn, true, pal.Accent, pal.AccentFg, color.NRGBA{}, met, "Save")
				}),
				layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.stopwatchEditCancelBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Cancel")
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
