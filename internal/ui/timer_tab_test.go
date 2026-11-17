package ui

import (
	"errors"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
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
