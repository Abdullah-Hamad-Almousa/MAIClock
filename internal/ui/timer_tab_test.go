package ui

import (
	"errors"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"maiclock/internal/audio"
	"maiclock/internal/ipc"
	"maiclock/internal/model"
)

func TestParseHMSAndDurationValidation(t *testing.T) {
	t.Parallel()

	hmsCases := []struct {
		name    string
		h, m, s string
		want    time.Duration
		wantErr bool
	}{
		{"minutes only", "", "5", "", 5 * time.Minute, false},
		{"seconds only", "", "", "45", 45 * time.Second, false},
		{"hours minutes seconds", "1", "30", "15", time.Hour + 30*time.Minute + 15*time.Second, false},
		{"padded zeroes", "00", "02", "09", 2*time.Minute + 9*time.Second, false},
		{"max boundary", "99", "59", "59", model.MaxTimerDuration, false},
		{"shorthand in hours field", "1h15m", "", "", time.Hour + 15*time.Minute, false},
		{"colon in hours field", "02:30", "", "", 2*time.Minute + 30*time.Second, false},
		{"all empty", "", "  ", "", 0, true},
		{"zero total", "0", "0", "0", 0, true},
		{"negative seconds", "0", "1", "-5", 0, true},
		{"non numeric", "0", "ab", "0", 0, true},
		{"minutes overflow", "0", "60", "0", 0, true},
		{"seconds overflow", "0", "0", "60", 0, true},
		{"hours overflow", "100", "0", "0", 0, true},
	}

	for _, tc := range hmsCases {
		t.Run("hms/"+tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseHMSInput(tc.h, tc.m, tc.s)
			if tc.wantErr {
				if !errors.Is(err, model.ErrInvalid) {
					t.Fatalf("ParseHMSInput(%q,%q,%q) err = %v, want ErrInvalid", tc.h, tc.m, tc.s, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("ParseHMSInput(%q,%q,%q) = (%v, %v), want (%v, nil)", tc.h, tc.m, tc.s, got, err, tc.want)
			}
		})
	}

	durCases := []struct {
		raw     string
		want    time.Duration
		wantErr bool
	}{
		{"45s", 45 * time.Second, false},
		{"5m", 5 * time.Minute, false},
		{"1h30m", 90 * time.Minute, false},
		{"15", 15 * time.Minute, false},
		{"05:30", 5*time.Minute + 30*time.Second, false},
		{"01:02:03", time.Hour + 2*time.Minute + 3*time.Second, false},
		{"", 0, true},
		{"0m", 0, true},
		{"-5m", 0, true},
		{"500ms", 0, true},
		{"100h", 0, true},
		{"05:60", 0, true},
		{"1:2:3:4", 0, true},
		{"nope", 0, true},
	}

	for _, tc := range durCases {
		t.Run("dur/"+tc.raw, func(t *testing.T) {
			t.Parallel()
			got, err := ParseDurationInput(tc.raw)
			if tc.wantErr {
				if !errors.Is(err, model.ErrInvalid) {
					t.Fatalf("ParseDurationInput(%q) err = %v, want ErrInvalid", tc.raw, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("ParseDurationInput(%q) = (%v, %v), want (%v, nil)", tc.raw, got, err, tc.want)
			}
		})
	}

	if lbl, err := ValidateTimerLabel("  Deep Focus  "); err != nil || lbl != "Deep Focus" {
		t.Fatalf("ValidateTimerLabel = (%q, %v)", lbl, err)
	}
	if _, err := ValidateTimerLabel("bad\nline"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("control char label err = %v, want ErrInvalid", err)
	}
	if _, err := ValidateTimerLabel(strings.Repeat("a", maxTimerLabelRunes+1)); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("overlong label err = %v, want ErrInvalid", err)
	}
	if got := FormatPresetInput(90 * time.Minute); got != "1h30m" {
		t.Fatalf("FormatPresetInput(90m) = %q, want 1h30m", got)
	}
}

func TestTimerTabPresetsManualEntryAndValidation(t *testing.T) {
	t.Parallel()

	shaper, err := LoadShaper()
	if err != nil {
		t.Fatalf("LoadShaper error = %v", err)
	}

	type cmdCall struct {
		cmd    string
		params any
	}
	var calls []cmdCall

	st := model.DefaultState()
	st.Settings.MaxTimers = 2

	sh := NewShell(ShellConfig{
		Version:     "test",
		Shaper:      shaper,
		InitialSnap: ipc.StateSnapshot{State: st, Revision: 1, ServerNow: time.Now(), WindowOpen: true},
		OnCommand: func(cmd string, params any) error {
			calls = append(calls, cmdCall{cmd: cmd, params: params})
			return nil
		},
	})

	var r input.Router
	var ops op.Ops
	renderOnce := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Now(),
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(420, 900)),
		}
		sh.Layout(gtx)
		r.Frame(&ops)
	}

	renderOnce()

	// Edit all 6 presets -> invalid input rejected with feedback -> valid edits saved -> reset to defaults.
	sh.presetEditBtn.Click()
	renderOnce()
	if !sh.presetEditMode {
		t.Fatal("expected presetEditMode == true after clicking Edit Presets")
	}

	sh.presetEditors[1].SetText("0s")
	sh.presetSaveBtn.Click()
	renderOnce()
	if !sh.presetEditMode || !strings.Contains(sh.lastError, "Preset 2") {
		t.Fatalf("expected Preset 2 validation error and edit mode preserved, got edit=%v err=%q", sh.presetEditMode, sh.lastError)
	}
	if len(calls) != 0 {
		t.Fatalf("unexpected IPC call on invalid preset: %+v", calls)
	}

	newPresets := [model.NumPresets]string{"30s", "2m", "7m30s", "20", "45m", "1h30m"}
	for i, v := range newPresets {
		sh.presetEditors[i].SetText(v)
	}
	sh.presetSaveBtn.Click()
	renderOnce()
	if sh.presetEditMode || sh.lastError != "" {
		t.Fatalf("expected clean save of presets, edit=%v err=%q", sh.presetEditMode, sh.lastError)
	}
	if len(calls) != 1 || calls[0].cmd != ipc.CmdSettingsUpdate {
		t.Fatalf("expected CmdSettingsUpdate, got %+v", calls)
	}
	savedSettings := calls[0].params.(model.Settings)
	wantPresets := [model.NumPresets]time.Duration{
		30 * time.Second, 2 * time.Minute, 7*time.Minute + 30*time.Second,
		20 * time.Minute, 45 * time.Minute, 90 * time.Minute,
	}
	if savedSettings.Presets != wantPresets {
		t.Fatalf("saved presets = %v, want %v", savedSettings.Presets, wantPresets)
	}

	// Trigger preset with custom label + selected sound.
	calls = nil
	sh.timerLabelEditor.SetText("Steep Green Tea")
	sh.composerSoundClicks[1].Click() // Beep
	renderOnce()
	sh.composerTestSoundBtn.Click()
	renderOnce()
	if len(calls) != 1 || calls[0].cmd != ipc.CmdTestSound {
		t.Fatalf("expected CmdTestSound, got %+v", calls)
	}

	calls = nil
	sh.presetClicks[2].Click() // 7m30s
	renderOnce()
	if len(calls) != 1 || calls[0].cmd != ipc.CmdTimerAdd {
		t.Fatalf("expected CmdTimerAdd from preset, got %+v", calls)
	}
	addP := calls[0].params.(ipc.TimerAddParams)
	if addP.Total != 7*time.Minute+30*time.Second || addP.Label != "Steep Green Tea" || addP.SoundID != audio.SoundBeep || !addP.StartImmediately {
		t.Fatalf("preset TimerAddParams = %+v", addP)
	}
	if sh.timerLabelEditor.Text() != "" {
		t.Errorf("expected label editor cleared after preset trigger, got %q", sh.timerLabelEditor.Text())
	}

	// Invalid manual H:M:S must fail cleanly with feedback and zero IPC calls.
	calls = nil
	sh.hoursEditor.SetText("0")
	sh.minsEditor.SetText("75")
	sh.secsEditor.SetText("0")
	sh.manualStartBtn.Click()
	renderOnce()
	if len(calls) != 0 || sh.lastError == "" {
		t.Fatalf("invalid manual duration calls=%+v err=%q", calls, sh.lastError)
	}

	// Valid manual H:M:S submission adds timer and clears fields.
	sh.hoursEditor.SetText("1")
	sh.minsEditor.SetText("2")
	sh.secsEditor.SetText("3")
	sh.timerLabelEditor.SetText("Bake Bread")
	sh.manualStartBtn.Click()
	renderOnce()
	if len(calls) != 1 || calls[0].cmd != ipc.CmdTimerAdd {
		t.Fatalf("expected CmdTimerAdd from manual entry, got %+v", calls)
	}
	manualP := calls[0].params.(ipc.TimerAddParams)
	if manualP.Total != time.Hour+2*time.Minute+3*time.Second || manualP.Label != "Bake Bread" || !manualP.StartImmediately {
		t.Fatalf("manual TimerAddParams = %+v", manualP)
	}
	if sh.hoursEditor.Text() != "" || sh.minsEditor.Text() != "" || sh.secsEditor.Text() != "" {
		t.Errorf("manual H:M:S fields not cleared after submit")
	}

	// Reaching configured MaxTimers (2) disables presets and manual submit with limit feedback.
	t1, _ := model.NewTimer("One", time.Minute)
	t2, _ := model.NewTimer("Two", 2*time.Minute)
	st.Timers = []model.Timer{t1, t2}
	st.Settings = savedSettings
	sh.SetSnapshot(ipc.StateSnapshot{State: st, Revision: 2, ServerNow: time.Now(), WindowOpen: true})
	renderOnce()

	calls = nil
	sh.minsEditor.SetText("5")
	if sh.SubmitManualTimer(true) {
		t.Fatal("expected SubmitManualTimer to fail when at MaxTimers limit")
	}
	if sh.TriggerPreset(0) {
		t.Fatal("expected TriggerPreset to fail when at MaxTimers limit")
	}
	if len(calls) != 0 || sh.lastError != "Limit 2 (change in Settings)" {
		t.Fatalf("limit enforcement calls=%+v err=%q", calls, sh.lastError)
	}

	// Defaults button restores default presets.
	sh.BeginPresetEdit()
	sh.ResetPresetsToDefault()
	snapAfter, _ := sh.Snapshot()
	if snapAfter.State.Settings.Presets != model.DefaultPresets() {
		t.Fatalf("ResetPresetsToDefault = %v, want %v", snapAfter.State.Settings.Presets, model.DefaultPresets())
	}
}

func TestTimerTabMultipleTimersControlsInlineEditAndEditorFocus(t *testing.T) {
	t.Parallel()

	shaper, err := LoadShaper()
	if err != nil {
		t.Fatalf("LoadShaper error = %v", err)
	}

	type cmdCall struct {
		cmd    string
		params any
	}
	var cmds []cmdCall

	now := time.Now()
	tRun, _ := model.NewTimer("Running", 5*time.Minute)
	tRun.State = model.StateRunning
	tRun.EndAt = now.Add(4 * time.Minute)
	tRun.SoundID = audio.SoundChime

	tPause, _ := model.NewTimer("Paused", 10*time.Minute)
	tPause.State = model.StatePaused
	tPause.Remaining = 3 * time.Minute
	tPause.SoundID = audio.SoundBeep

	tFin, _ := model.NewTimer("Done", time.Minute)
	tFin.State = model.StateFinished
	tFin.Remaining = 0
	tFin.SoundID = audio.SoundPulse

	st := model.DefaultState()
	st.Timers = []model.Timer{tRun, tPause, tFin}

	sh := NewShell(ShellConfig{
		Version: "test",
		Shaper:  shaper,
		InitialSnap: ipc.StateSnapshot{
			State:        st,
			Revision:     1,
			ServerNow:    now,
			SoundPlaying: true,
			WindowOpen:   true,
		},
		OnCommand: func(cmd string, params any) error {
			cmds = append(cmds, cmdCall{cmd: cmd, params: params})
			return nil
		},
	})

	var r input.Router
	var ops op.Ops
	renderOnce := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Now(),
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(420, 1400)),
		}
		sh.Layout(gtx)
		r.Frame(&ops)
	}

	renderOnce()

	// Pause running timer[0], Resume paused timer[1], Restart finished timer[2] (also stops sound).
	sh.timerCards[0].toggleBtn.Click()
	renderOnce()
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdTimerPause || cmds[0].params.(ipc.IDParams).ID != tRun.ID {
		t.Fatalf("pause click = %+v", cmds)
	}

	cmds = nil
	sh.timerCards[1].toggleBtn.Click()
	renderOnce()
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdTimerResume || cmds[0].params.(ipc.IDParams).ID != tPause.ID {
		t.Fatalf("resume click = %+v", cmds)
	}

	cmds = nil
	sh.timerCards[2].restartBtn.Click()
	renderOnce()
	if len(cmds) != 2 || cmds[0].cmd != ipc.CmdStopSound || cmds[1].cmd != ipc.CmdTimerRestart || cmds[1].params.(ipc.IDParams).ID != tFin.ID {
		t.Fatalf("restart finished click = %+v", cmds)
	}

	// Inline Edit on finished timer: can edit label, duration, and sound.
	cmds = nil
	sh.timerCards[2].editBtn.Click()
	renderOnce()
	if sh.editingTimerID != tFin.ID {
		t.Fatalf("editingTimerID = %q, want %q", sh.editingTimerID, tFin.ID)
	}
	sh.editLabelEditor.SetText("Revised Done")
	sh.editMinsEditor.SetText("12")
	sh.editSecsEditor.SetText("30")
	sh.editSoundClicks[0].Click() // Chime
	renderOnce()
	sh.editSaveBtn.Click()
	renderOnce()
	if sh.editingTimerID != "" || len(cmds) != 1 || cmds[0].cmd != ipc.CmdTimerEdit {
		t.Fatalf("timer edit save = %+v, editingTimerID=%q", cmds, sh.editingTimerID)
	}
	editP := cmds[0].params.(ipc.TimerEditParams)
	if editP.Label == nil || *editP.Label != "Revised Done" || editP.Total == nil || *editP.Total != 12*time.Minute+30*time.Second || editP.SoundID == nil || *editP.SoundID != audio.SoundChime {
		t.Fatalf("edit params = %+v", editP)
	}

	// Inline Edit on running timer: updates label/sound only (Total nil).
	cmds = nil
	sh.timerCards[0].editBtn.Click()
	renderOnce()
	sh.editLabelEditor.SetText("Sprint Renamed")
	sh.editSaveBtn.Click()
	renderOnce()
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdTimerEdit {
		t.Fatalf("running timer edit = %+v", cmds)
	}
	runEdit := cmds[0].params.(ipc.TimerEditParams)
	if runEdit.Label == nil || *runEdit.Label != "Sprint Renamed" || runEdit.Total != nil {
		t.Fatalf("running timer edit params = %+v", runEdit)
	}

	// Focusing a text editor suppresses single-key shortcuts (Space/R/Del) while Esc still closes edit mode.
	sh.timerCards[0].editBtn.Click()
	renderOnce()
	r.Source().Execute(key.FocusCmd{Tag: &sh.editLabelEditor})
	renderOnce()
	cmds = nil
	r.Queue(
		key.Event{Name: key.NameSpace, State: key.Press},
		key.Event{Name: "R", State: key.Press},
		key.Event{Name: key.NameDeleteForward, State: key.Press},
	)
	renderOnce()
	if len(cmds) != 0 {
		t.Fatalf("single-key shortcuts fired while editor focused: %+v", cmds)
	}
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	renderOnce()
	if sh.editingTimerID != "" {
		t.Fatalf("Esc should cancel active timer edit instead of closing window")
	}

	// Reset and Delete buttons.
	sh.timerCards[1].resetBtn.Click()
	renderOnce()
	sh.timerCards[0].deleteBtn.Click()
	renderOnce()
	if len(cmds) != 2 || cmds[0].cmd != ipc.CmdTimerReset || cmds[1].cmd != ipc.CmdTimerDelete {
		t.Fatalf("reset/delete commands = %+v", cmds)
	}

	// Verify Compact slim-card density also renders cleanly.
	st.Settings.Density = model.DensityCompact
	sh.SetSnapshot(ipc.StateSnapshot{State: st, Revision: 2, ServerNow: now, WindowOpen: true})
	renderOnce()
}

func TestRealPointerClickHitTesting(t *testing.T) {
	t.Parallel()

	shaper, err := LoadShaper()
	if err != nil {
		t.Fatalf("LoadShaper error = %v", err)
	}

	type cmdCall struct {
		cmd    string
		params any
	}
	var cmds []cmdCall

	now := time.Now()
	t1, _ := model.NewTimer("Existing", 5*time.Minute)
	st := model.DefaultState()
	st.Timers = []model.Timer{t1}

	sh := NewShell(ShellConfig{
		Version: "test",
		Shaper:  shaper,
		InitialSnap: ipc.StateSnapshot{
			State:      st,
			Revision:   1,
			ServerNow:  now,
			WindowOpen: true,
		},
		OnCommand: func(cmd string, params any) error {
			cmds = append(cmds, cmdCall{cmd: cmd, params: params})
			return nil
		},
	})

	const winW, winH = 420, 720
	var r input.Router
	var ops op.Ops
	var lastFocusedMins bool
	renderOnce := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Now(),
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(winW, winH)),
		}
		sh.Layout(gtx)
		lastFocusedMins = gtx.Focused(&sh.minsEditor)
		r.Frame(&ops)
	}

	clickAt := func(x, y float32) {
		pos := f32.Pt(x, y)
		r.Queue(
			pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pos},
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
		)
		renderOnce()
	}

	// Initial frame registers hit areas.
	renderOnce()

	// 1. Bottom tab bar clicks switch tabs (y = 720 - 30 = 690).
	clickAt(157, 690)
	if sh.ActiveTab() != TabStopwatch {
		t.Fatalf("clicking Stopwatch tab: ActiveTab = %v, want TabStopwatch", sh.ActiveTab())
	}
	clickAt(262, 690)
	if sh.ActiveTab() != TabAlarms {
		t.Fatalf("clicking Alarms tab: ActiveTab = %v, want TabAlarms", sh.ActiveTab())
	}
	clickAt(367, 690)
	if sh.ActiveTab() != TabWorld {
		t.Fatalf("clicking World tab: ActiveTab = %v, want TabWorld", sh.ActiveTab())
	}
	clickAt(52, 690)
	if sh.ActiveTab() != TabTimer {
		t.Fatalf("clicking Timer tab: ActiveTab = %v, want TabTimer", sh.ActiveTab())
	}

	// 2. Top-right 3-dot menu button opens menu, and clicking backdrop closes it.
	clickAt(389, 26)
	if !sh.MenuOpen() {
		t.Fatal("clicking 3-dot menu button did not open menu")
	}
	clickAt(50, 220)
	if sh.MenuOpen() {
		t.Fatal("clicking outside menu popover did not close menu")
	}

	// 3. Collect semantic node bounds to locate preset[0], minsEditor, and timerCard[0] Start button.
	var editorBounds []image.Rectangle
	var clickBounds []image.Rectangle
	var walkSem func([]input.SemanticNode)
	walkSem = func(nodes []input.SemanticNode) {
		for _, n := range nodes {
			if n.Desc.Class == semantic.Editor {
				editorBounds = append(editorBounds, n.Desc.Bounds)
			} else if n.Desc.Gestures&input.ClickGesture != 0 && n.ParentID != 0 {
				clickBounds = append(clickBounds, n.Desc.Bounds)
			}
			walkSem(n.Children)
		}
	}
	walkSem(r.AppendSemantics(nil))
	if len(editorBounds) < 4 {
		t.Fatalf("expected >= 4 editor semantic nodes on Timer tab, got %d", len(editorBounds))
	}

	// Click near the left/right interior of the empty minsEditor (not just center)
	// to verify full-width hitbox on empty unfocused editors.
	minsRect := editorBounds[1]
	if minsRect.Dx() < 40 {
		t.Fatalf("empty minsEditor width = %d, want >= 40px hitbox", minsRect.Dx())
	}
	clickAt(float32(minsRect.Max.X-6), float32((minsRect.Min.Y+minsRect.Max.Y)/2))
	renderOnce()
	if !lastFocusedMins {
		t.Fatalf("clicking empty minsEditor at x=%d (bounds %v) did not focus minsEditor", minsRect.Max.X-6, minsRect)
	}
	r.Queue(key.EditEvent{Text: "7"})
	renderOnce()
	if got := sh.minsEditor.Text(); got != "7" {
		t.Fatalf("typing after pointer click on minsEditor gave %q, want %q", got, "7")
	}

	// 4. Clicking Quick Preset button #1 inside content area triggers CmdTimerAdd.
	var presetRect image.Rectangle
	for _, b := range clickBounds {
		// Inside list content below top bar (y > 60) and above composer editors (y < minsRect.Min.Y-40), left third.
		if b.Min.Y > 90 && b.Max.Y < minsRect.Min.Y && b.Max.X < 180 {
			presetRect = b
			break
		}
	}
	if presetRect.Empty() {
		t.Fatalf("failed to locate quick preset[0] clickable bounds among %v", clickBounds)
	}
	cmds = nil
	clickAt(float32((presetRect.Min.X+presetRect.Max.X)/2), float32((presetRect.Min.Y+presetRect.Max.Y)/2))
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdTimerAdd {
		t.Fatalf("clicking preset[0] at %v dispatched %+v, want CmdTimerAdd", presetRect, cmds)
	}

	// 5. Clicking existing timer card's Start button (leftmost small pill below composer) starts timer.
	// Find buttons below Start Timer button (largest bottom-of-composer button) near bottom-left of card.
	var startCardBtn image.Rectangle
	for _, b := range clickBounds {
		if b.Min.Y > editorBounds[3].Max.Y+80 && b.Max.Y < 640 && b.Min.X >= 20 && b.Max.X < 100 && b.Dx() < 90 && b.Dy() < 45 {
			startCardBtn = b
			break
		}
	}
	if startCardBtn.Empty() {
		t.Fatalf("failed to locate timer card action button below composer among %v", clickBounds)
	}
	cmds = nil
	clickAt(float32((startCardBtn.Min.X+startCardBtn.Max.X)/2), float32((startCardBtn.Min.Y+startCardBtn.Max.Y)/2))
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdTimerStart {
		t.Fatalf("clicking timer card Start at %v dispatched %+v, want CmdTimerStart", startCardBtn, cmds)
	}
}
