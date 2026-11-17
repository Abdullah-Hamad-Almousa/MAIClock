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

func TestStopwatchTabTimingLapsControlsEditLimitsAndRedraw(t *testing.T) {
	t.Parallel()

	shaper, err := LoadShaper()
	if err != nil {
		t.Fatalf("LoadShaper error = %v", err)
	}

	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	// Verify pure timing and lap split calculations without per-item ticking.
	idleSW, _ := model.NewStopwatch("Idle")
	if got := StopwatchElapsed(idleSW, now.Add(time.Minute)); got != 0 {
		t.Fatalf("idle elapsed = %v, want 0", got)
	}
	runSW, _ := model.NewStopwatch("Run")
	runSW.State = model.StateRunning
	runSW.StartedAt = now
	runSW.Accum = 5 * time.Second
	if got := StopwatchElapsed(runSW, now.Add(12*time.Second+300*time.Millisecond)); got != 17*time.Second+300*time.Millisecond {
		t.Fatalf("running elapsed = %v, want 17.3s", got)
	}
	if got := StopwatchElapsed(runSW, now.Add(-2*time.Second)); got != 5*time.Second {
		t.Fatalf("clock-skew elapsed = %v, want clamped Accum 5s", got)
	}
	pauseSW, _ := model.NewStopwatch("Paused")
	pauseSW.State = model.StatePaused
	pauseSW.Accum = 22 * time.Second
	if got := StopwatchElapsed(pauseSW, now.Add(time.Hour)); got != 22*time.Second {
		t.Fatalf("paused elapsed = %v, want 22s", got)
	}

	splits := StopwatchLapSplits([]time.Duration{
		5 * time.Second,
		12*time.Second + 500*time.Millisecond,
		20 * time.Second,
	})
	if len(splits) != 3 {
		t.Fatalf("splits len = %d, want 3", len(splits))
	}
	if splits[0].Index != 1 || splits[0].Split != 5*time.Second || splits[0].Total != 5*time.Second {
		t.Fatalf("lap 1 = %+v", splits[0])
	}
	if splits[1].Index != 2 || splits[1].Split != 7*time.Second+500*time.Millisecond || splits[1].Total != 12*time.Second+500*time.Millisecond {
		t.Fatalf("lap 2 = %+v", splits[1])
	}
	if splits[2].Index != 3 || splits[2].Split != 7*time.Second+500*time.Millisecond || splits[2].Total != 20*time.Second {
		t.Fatalf("lap 3 = %+v", splits[2])
	}

	type cmdCall struct {
		cmd    string
		params any
	}
	var cmds []cmdCall

	st := model.DefaultState()
	st.Settings.MaxStopwatches = 2

	sh := NewShell(ShellConfig{
		Version:     "test",
		Shaper:      shaper,
		InitialSnap: ipc.StateSnapshot{State: st, Revision: 1, ServerNow: now, WindowOpen: true},
		OnCommand: func(cmd string, params any) error {
			cmds = append(cmds, cmdCall{cmd: cmd, params: params})
			return nil
		},
	})
	sh.SetActiveTab(TabStopwatch)

	var r input.Router
	var ops op.Ops
	renderOnce := func(at time.Time) (time.Time, bool) {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         at,
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(420, 900)),
		}
		sh.Layout(gtx)
		r.Frame(&ops)
		return r.WakeupTime()
	}

	// Empty Stopwatch tab schedules zero periodic wakeups.
	if wt, ok := renderOnce(now); ok {
		t.Fatalf("idle empty TabStopwatch scheduled wakeup %v", wt)
	}

	// Composer label validation rejects control chars cleanly without IPC.
	if _, err := ValidateTimerLabel("bad\nlabel"); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("ValidateTimerLabel control char err = %v, want ErrInvalid", err)
	}
	sh.SetStopwatchComposerInput("bad\x00label")
	if sh.SubmitNewStopwatch(true) {
		t.Fatal("expected control character label to fail")
	}
	if len(cmds) != 0 || sh.LastError() == "" {
		t.Fatalf("invalid label cmds=%+v err=%q", cmds, sh.LastError())
	}

	// Submit running stopwatch and idle stopwatch via buttons.
	sh.stopwatchLabelEditor.SetText("Track Sprint")
	sh.stopwatchStartBtn.Click()
	renderOnce(now)
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdStopwatchAdd {
		t.Fatalf("start stopwatch cmds = %+v", cmds)
	}
	add1 := cmds[0].params.(ipc.StopwatchAddParams)
	if add1.Label != "Track Sprint" || !add1.StartImmediately {
		t.Fatalf("add1 = %+v", add1)
	}
	if sh.stopwatchLabelEditor.Text() != "" {
		t.Errorf("composer label not cleared: %q", sh.stopwatchLabelEditor.Text())
	}

	cmds = nil
	sh.stopwatchAddIdleBtn.Click()
	renderOnce(now)
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdStopwatchAdd {
		t.Fatalf("add idle stopwatch cmds = %+v", cmds)
	}
	add2 := cmds[0].params.(ipc.StopwatchAddParams)
	if add2.Label != "Stopwatch 1" || add2.StartImmediately {
		t.Fatalf("add2 = %+v", add2)
	}

	// Populate state with 2 stopwatches (at limit=2): one running with 10 laps, one paused.
	swRun, _ := model.NewStopwatch("Sprint")
	swRun.State = model.StateRunning
	swRun.StartedAt = now.Add(-15 * time.Second)
	for i := 1; i <= 10; i++ {
		swRun.Laps = append(swRun.Laps, time.Duration(i)*time.Second)
	}
	swPause, _ := model.NewStopwatch("Intervals")
	swPause.State = model.StatePaused
	swPause.Accum = 45 * time.Second
	swPause.Laps = []time.Duration{20 * time.Second, 45 * time.Second}
	st.Stopwatches = []model.Stopwatch{swRun, swPause}
	sh.SetSnapshot(ipc.StateSnapshot{State: st, Revision: 2, ServerNow: now, WindowOpen: true})

	// Running stopwatch on Stopwatch tab schedules 10 Hz (100ms) redraw; other tabs do not.
	wt, ok := renderOnce(now)
	if !ok || wt.Sub(now) != 100*time.Millisecond {
		t.Fatalf("running TabStopwatch wakeup = (%v, %v), want +100ms", wt, ok)
	}
	sh.SetActiveTab(TabWorld)
	if wt, ok := renderOnce(now); ok {
		t.Fatalf("TabWorld scheduled wakeup %v while stopwatch running", wt)
	}
	sh.SetActiveTab(TabStopwatch)
	renderOnce(now)

	// Card controls: pause swRun, lap swPause, reset swPause, inline edit swRun, delete swPause.
	cmds = nil
	sh.stopwatchCards[0].toggleBtn.Click()
	renderOnce(now)
	sh.stopwatchCards[1].lapBtn.Click()
	renderOnce(now)
	sh.stopwatchCards[1].resetBtn.Click()
	renderOnce(now)
	if len(cmds) != 3 ||
		cmds[0].cmd != ipc.CmdStopwatchPause ||
		cmds[1].cmd != ipc.CmdStopwatchLap ||
		cmds[2].cmd != ipc.CmdStopwatchReset {
		t.Fatalf("card control cmds = %+v", cmds)
	}

	// Inline rename + focus suppression + Esc cancel + Save.
	cmds = nil
	sh.stopwatchCards[0].editBtn.Click()
	renderOnce(now)
	if sh.editingStopwatchID != swRun.ID {
		t.Fatalf("editingStopwatchID = %q, want %q", sh.editingStopwatchID, swRun.ID)
	}
	r.Source().Execute(key.FocusCmd{Tag: &sh.stopwatchEditEditor})
	renderOnce(now)
	r.Queue(
		key.Event{Name: "L", State: key.Press},
		key.Event{Name: "R", State: key.Press},
		key.Event{Name: key.NameSpace, State: key.Press},
	)
	renderOnce(now)
	if len(cmds) != 0 {
		t.Fatalf("single-key shortcuts leaked while stopwatch edit editor focused: %+v", cmds)
	}
	sh.SetStopwatchEditInput("5K Tempo")
	sh.stopwatchEditSaveBtn.Click()
	renderOnce(now)
	if sh.editingStopwatchID != "" || len(cmds) != 1 || cmds[0].cmd != ipc.CmdStopwatchEdit {
		t.Fatalf("save stopwatch edit cmds = %+v, editing=%q", cmds, sh.editingStopwatchID)
	}
	editP := cmds[0].params.(ipc.StopwatchEditParams)
	if editP.ID != swRun.ID || editP.Label != "5K Tempo" {
		t.Fatalf("editP = %+v", editP)
	}

	// Limit enforcement and Settings stepper adjustment.
	cmds = nil
	sh.SetStopwatchComposerInput("Third")
	if sh.SubmitNewStopwatch(true) {
		t.Fatal("expected limit error when MaxStopwatches=2")
	}
	if len(cmds) != 0 || sh.LastError() != "Limit 2 (change in Settings)" {
		t.Fatalf("limit err = %q, cmds=%+v", sh.LastError(), cmds)
	}

	// Open Settings and increment MaxStopwatches (index 1) and toggle 12-hour format.
	r.Queue(key.Event{Name: ",", Modifiers: key.ModCtrl, State: key.Press})
	renderOnce(now)
	if sh.ActiveOverlay() != OverlaySettings {
		t.Fatalf("ActiveOverlay = %v, want OverlaySettings", sh.ActiveOverlay())
	}
	sh.limitIncClicks[1].Click()
	sh.timeFormat12Click.Click()
	renderOnce(now)
	snapAfter, _ := sh.Snapshot()
	if snapAfter.State.Settings.MaxStopwatches != 3 || snapAfter.State.Settings.TimeFormat24h {
		t.Fatalf("settings after stepper/format clicks = %+v", snapAfter.State.Settings)
	}
	if sh.IsAtLimit(TabStopwatch) {
		t.Fatal("TabStopwatch should no longer be at limit after raising MaxStopwatches to 3")
	}

	// When no stopwatch is running, Stopwatch tab schedules zero wakeups.
	st.Stopwatches[0].State = model.StatePaused
	st.Stopwatches[0].Accum = 15 * time.Second
	st.Stopwatches[0].StartedAt = time.Time{}
	sh.SetSnapshot(ipc.StateSnapshot{State: st, Revision: 3, ServerNow: now, WindowOpen: true})
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	renderOnce(now)
	if wt, ok := renderOnce(now); ok {
		t.Fatalf("paused TabStopwatch scheduled wakeup %v", wt)
	}
}

func TestAlarmsTabParsingControlsDaysSoundEditLimitsAndZeroWakeup(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		h, m     string
		wantH    int
		wantM    int
		wantFail bool
	}{
		{"24h normal", "07", "30", 7, 30, false},
		{"midnight", "0", "0", 0, 0, false},
		{"late night", "23", "59", 23, 59, false},
		{"hour only defaults min 0", "9", "", 9, 0, false},
		{"combined 24h", "18:45", "", 18, 45, false},
		{"12h am", "7:05 am", "", 7, 5, false},
		{"12h noon", "12:30pm", "", 12, 30, false},
		{"12h midnight", "12:00am", "", 0, 0, false},
		{"12h evening shorthand", "7pm", "", 19, 0, false},
		{"empty", "", "", 0, 0, true},
		{"missing hour", "", "30", 0, 0, true},
		{"hour overflow", "24", "00", 0, 0, true},
		{"minute overflow", "10", "60", 0, 0, true},
		{"negative", "-1", "10", 0, 0, true},
		{"12h hour zero", "0:15am", "", 0, 0, true},
		{"12h hour 13", "13:00pm", "", 0, 0, true},
		{"trailing colon", "7:", "", 0, 0, true},
		{"leading colon", ":30", "", 0, 0, true},
		{"non numeric", "ab", "00", 0, 0, true},
	}
	for _, tc := range cases {
		t.Run("parse/"+tc.name, func(t *testing.T) {
			t.Parallel()
			gotH, gotM, err := ParseAlarmTimeInput(tc.h, tc.m)
			if tc.wantFail {
				if !errors.Is(err, model.ErrInvalid) {
					t.Fatalf("ParseAlarmTimeInput(%q, %q) err = %v, want ErrInvalid", tc.h, tc.m, err)
				}
				return
			}
			if err != nil || gotH != tc.wantH || gotM != tc.wantM {
				t.Fatalf("ParseAlarmTimeInput(%q, %q) = (%d, %d, %v), want (%d, %d, nil)", tc.h, tc.m, gotH, gotM, err, tc.wantH, tc.wantM)
			}
		})
	}

	shaper, err := LoadShaper()
	if err != nil {
		t.Fatalf("LoadShaper error = %v", err)
	}

	type cmdCall struct {
		cmd    string
		params any
	}
	var cmds []cmdCall

	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	st := model.DefaultState()
	st.Settings.MaxAlarms = 2

	sh := NewShell(ShellConfig{
		Version:     "test",
		Shaper:      shaper,
		InitialSnap: ipc.StateSnapshot{State: st, Revision: 1, ServerNow: now, WindowOpen: true},
		OnCommand: func(cmd string, params any) error {
			cmds = append(cmds, cmdCall{cmd: cmd, params: params})
			return nil
		},
	})
	sh.SetActiveTab(TabAlarms)

	var r input.Router
	var ops op.Ops
	renderOnce := func() (time.Time, bool) {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         now,
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(420, 1000)),
		}
		sh.Layout(gtx)
		r.Frame(&ops)
		return r.WakeupTime()
	}

	if wt, ok := renderOnce(); ok {
		t.Fatalf("Alarms tab scheduled unexpected wakeup %v", wt)
	}

	// Click Weekdays preset, render, then toggle Saturday on, pick Pulse sound, test sound, submit alarm.
	sh.alarmDayPresetClicks[2].Click() // Weekdays
	renderOnce()
	sh.alarmDayClicks[6].Click()   // Saturday
	sh.alarmSoundClicks[2].Click() // Pulse
	sh.alarmHourEditor.SetText("6")
	sh.alarmMinEditor.SetText("45")
	sh.alarmLabelEditor.SetText("Morning Run")
	renderOnce()

	cmds = nil
	sh.alarmTestSoundBtn.Click()
	renderOnce()
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdTestSound || cmds[0].params.(ipc.TestSoundParams).SoundID != audio.SoundPulse {
		t.Fatalf("alarm test sound cmds = %+v", cmds)
	}

	cmds = nil
	sh.alarmAddBtn.Click()
	renderOnce()
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdAlarmAdd {
		t.Fatalf("alarm add cmds = %+v", cmds)
	}
	addP := cmds[0].params.(ipc.AlarmAddParams)
	wantDays := model.Weekdays | (1 << uint(time.Saturday))
	if addP.Hour != 6 || addP.Minute != 45 || addP.Label != "Morning Run" || addP.Days != wantDays || addP.SoundID != audio.SoundPulse || addP.Enabled == nil || !*addP.Enabled {
		t.Fatalf("AlarmAddParams = %+v", addP)
	}
	if sh.alarmHourEditor.Text() != "" || sh.alarmMinEditor.Text() != "" || sh.alarmDays != 0 {
		t.Errorf("alarm composer not reset after submit: h=%q m=%q days=%v", sh.alarmHourEditor.Text(), sh.alarmMinEditor.Text(), sh.alarmDays)
	}

	// Render existing alarms (at limit=2), verify On/Off toggle, inline Edit, Delete, and zero wakeup.
	a1, _ := model.NewAlarm("Standup", 9, 30, model.Weekdays)
	a1.SoundID = audio.SoundChime
	a2, _ := model.NewAlarm("Weekend", 10, 0, alarmWeekendDays)
	a2.Enabled = false
	a2.SoundID = audio.SoundSilent
	st.Alarms = []model.Alarm{a1, a2}
	sh.SetSnapshot(ipc.StateSnapshot{State: st, Revision: 2, ServerNow: now, WindowOpen: true})
	if wt, ok := renderOnce(); ok {
		t.Fatalf("populated Alarms tab scheduled unexpected wakeup %v", wt)
	}

	cmds = nil
	sh.alarmCards[0].toggleBtn.Click()
	renderOnce()
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdAlarmToggle || cmds[0].params.(ipc.AlarmToggleParams).ID != a1.ID {
		t.Fatalf("alarm toggle cmds = %+v", cmds)
	}

	// Inline Edit: focus suppression + edit days to Daily + save.
	cmds = nil
	sh.alarmCards[1].editBtn.Click()
	renderOnce()
	if sh.editingAlarmID != a2.ID {
		t.Fatalf("editingAlarmID = %q, want %q", sh.editingAlarmID, a2.ID)
	}
	r.Source().Execute(key.FocusCmd{Tag: &sh.alarmEditLabelEditor})
	renderOnce()
	r.Queue(key.Event{Name: key.NameSpace, State: key.Press})
	renderOnce()
	if len(cmds) != 0 {
		t.Fatalf("Space fired while alarm edit editor focused: %+v", cmds)
	}
	sh.SetAlarmEditInput("08", "15", "Updated", model.AllDays, audio.SoundBeep)
	sh.alarmEditSaveBtn.Click()
	renderOnce()
	if sh.editingAlarmID != "" || len(cmds) != 1 || cmds[0].cmd != ipc.CmdAlarmEdit {
		t.Fatalf("alarm edit save cmds = %+v", cmds)
	}
	editP := cmds[0].params.(ipc.AlarmEditParams)
	if *editP.Hour != 8 || *editP.Minute != 15 || *editP.Label != "Updated" || *editP.Days != model.AllDays || *editP.SoundID != audio.SoundBeep {
		t.Fatalf("AlarmEditParams = %+v", editP)
	}

	// Limit feedback blocks new alarm submission.
	cmds = nil
	sh.SetAlarmComposerInput("12", "00", "Extra", 0, audio.SoundChime)
	if sh.SubmitNewAlarm() {
		t.Fatal("expected SubmitNewAlarm to fail at MaxAlarms=2")
	}
	if len(cmds) != 0 || sh.LastError() != "Limit 2 (change in Settings)" {
		t.Fatalf("alarm limit feedback cmds=%+v err=%q", cmds, sh.LastError())
	}

	// Delete alarm button.
	sh.alarmCards[0].deleteBtn.Click()
	renderOnce()
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdAlarmDelete || cmds[0].params.(ipc.IDParams).ID != a1.ID {
		t.Fatalf("alarm delete cmds = %+v", cmds)
	}
}

func TestWorldTabSearchTZOffsetsDSTCustomEditLimitsAndZeroWakeup(t *testing.T) {
	t.Parallel()

	catalog, err := LoadCityCatalog()
	if err != nil {
		t.Fatalf("LoadCityCatalog error = %v", err)
	}
	if len(catalog) < 120 {
		t.Fatalf("LoadCityCatalog len = %d, want >= 120", len(catalog))
	}

	// Search by city, country, multi-token, IANA path, and uncataloged valid IANA fallback.
	if res := SearchCities("tokyo", 5); len(res) == 0 || res[0].City != "Tokyo" || res[0].TZ != "Asia/Tokyo" {
		t.Fatalf("SearchCities(tokyo) = %+v", res)
	}
	if res := SearchCities("india", 6); len(res) == 0 || res[0].TZ != "Asia/Kolkata" {
		t.Fatalf("SearchCities(india) = %+v", res)
	}
	if res := SearchCities("new york", 5); len(res) == 0 || res[0].TZ != "America/New_York" {
		t.Fatalf("SearchCities(new york) = %+v", res)
	}
	if res := SearchCities("America/Indiana/Knox", 5); len(res) != 1 || res[0].TZ != "America/Indiana/Knox" || res[0].City != "Knox" {
		t.Fatalf("SearchCities fallback IANA = %+v", res)
	}
	if res := SearchCities("NoSuchPlaceXYZ999", 5); len(res) != 0 {
		t.Fatalf("SearchCities unknown = %+v, want empty", res)
	}

	// Fractional and negative UTC offsets.
	offsetCases := []struct {
		sec  int
		want string
	}{
		{0, "UTC+0"},
		{3 * 3600, "UTC+3"},
		{-5 * 3600, "UTC-5"},
		{5*3600 + 30*60, "UTC+5:30"},
		{5*3600 + 45*60, "UTC+5:45"},
		{-(3*3600 + 30*60), "UTC-3:30"},
	}
	for _, tc := range offsetCases {
		if got := FormatUTCOffset(tc.sec); got != tc.want {
			t.Errorf("FormatUTCOffset(%d) = %q, want %q", tc.sec, got, tc.want)
		}
	}

	// DST & relative calendar day formatting across winter/summer instants.
	nyWC, _ := model.NewWorldClock("New York", "United States", "America/New_York")
	chathamWC, _ := model.NewWorldClock("Chatham Islands", "New Zealand", "Pacific/Chatham")
	kolkataWC, _ := model.NewWorldClock("Kolkata", "India", "Asia/Kolkata")
	laWC, _ := model.NewWorldClock("Los Angeles", "United States", "America/Los_Angeles")
	tokyoLoc, _ := time.LoadLocation("Asia/Tokyo")

	winterUTC := time.Date(2026, 1, 15, 22, 0, 0, 0, time.UTC) // Tokyo 2026-01-16 07:00 (+9), NY 2026-01-15 17:00 (-5)
	summerUTC := time.Date(2026, 7, 15, 22, 0, 0, 0, time.UTC) // NY 2026-07-15 18:00 (-4 EDT)

	tText, subText, relText, err := FormatWorldClockDisplay(nyWC, winterUTC, time.UTC, true)
	if err != nil || tText != "17:00" || !strings.Contains(subText, "UTC-5") || relText != "Today · -5h" {
		t.Fatalf("NY winter = (%q, %q, %q, %v)", tText, subText, relText, err)
	}
	tText, subText, relText, err = FormatWorldClockDisplay(nyWC, summerUTC, time.UTC, false)
	if err != nil || tText != "6:00 PM" || !strings.Contains(subText, "UTC-4") || relText != "Today · -4h" {
		t.Fatalf("NY summer 12h = (%q, %q, %q, %v)", tText, subText, relText, err)
	}
	tText, subText, relText, err = FormatWorldClockDisplay(kolkataWC, winterUTC, time.UTC, true)
	if err != nil || !strings.Contains(subText, "UTC+5:30") || !strings.HasPrefix(relText, "Tomorrow") || !strings.Contains(relText, "+5h30m") {
		t.Fatalf("Kolkata vs UTC = (%q, %q, %q, %v)", tText, subText, relText, err)
	}
	_, subChatham, _, err := FormatWorldClockDisplay(chathamWC, winterUTC, time.UTC, true) // Jan is NZDT (+13:45)
	if err != nil || !strings.Contains(subChatham, "UTC+13:45") {
		t.Fatalf("Chatham Jan DST = (%q, %v)", subChatham, err)
	}
	_, _, relLA, err := FormatWorldClockDisplay(laWC, winterUTC, tokyoLoc, true) // Tokyo is Jan 16 07:00, LA is Jan 15 14:00
	if err != nil || !strings.HasPrefix(relLA, "Yesterday") || !strings.Contains(relLA, "-17h") {
		t.Fatalf("LA vs Tokyo = (%q, %v)", relLA, err)
	}

	// Render World tab UI, search & add suggestion, custom mode validation/submit, inline edit, limit, and zero wakeup.
	shaper, err := LoadShaper()
	if err != nil {
		t.Fatalf("LoadShaper error = %v", err)
	}
	type cmdCall struct {
		cmd    string
		params any
	}
	var cmds []cmdCall

	st := model.DefaultState()
	st.Settings.MaxWorld = 2
	sh := NewShell(ShellConfig{
		Version:     "test",
		Shaper:      shaper,
		InitialSnap: ipc.StateSnapshot{State: st, Revision: 1, ServerNow: winterUTC, WindowOpen: true},
		OnCommand: func(cmd string, params any) error {
			cmds = append(cmds, cmdCall{cmd: cmd, params: params})
			return nil
		},
	})
	sh.SetActiveTab(TabWorld)

	var r input.Router
	var ops op.Ops
	renderOnce := func() (time.Time, bool) {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         winterUTC,
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(420, 1000)),
		}
		sh.Layout(gtx)
		r.Frame(&ops)
		return r.WakeupTime()
	}

	if wt, ok := renderOnce(); ok {
		t.Fatalf("World tab scheduled unexpected wakeup %v", wt)
	}

	// Search Kathmandu and click suggestion #0 (+ Add).
	sh.SetWorldSearchQuery("Kathmandu")
	renderOnce()
	sh.worldSuggestionClicks[0].Click()
	renderOnce()
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdWorldAdd {
		t.Fatalf("world suggestion add cmds = %+v", cmds)
	}
	wAdd := cmds[0].params.(ipc.WorldAddParams)
	if wAdd.City != "Kathmandu" || wAdd.TZ != "Asia/Kathmandu" {
		t.Fatalf("WorldAddParams = %+v", wAdd)
	}
	if sh.worldSearchEditor.Text() != "" {
		t.Errorf("worldSearchEditor not cleared after add: %q", sh.worldSearchEditor.Text())
	}

	// Switch to Custom Zone mode, reject invalid zone, submit valid zone, Esc cancels custom mode.
	cmds = nil
	sh.worldCustomToggleBtn.Click()
	renderOnce()
	if !sh.worldCustomMode {
		t.Fatal("expected worldCustomMode == true")
	}
	sh.SetWorldCustomInput("Home", "USA", "Local")
	if sh.SubmitCustomWorldClock() {
		t.Fatal("expected 'Local' TZ to be rejected")
	}
	if len(cmds) != 0 || sh.LastError() == "" {
		t.Fatalf("invalid custom world err = %q, cmds=%+v", sh.LastError(), cmds)
	}
	sh.SetWorldCustomInput("Knox", "United States", "America/Indiana/Knox")
	sh.worldAddCustomBtn.Click()
	renderOnce()
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdWorldAdd {
		t.Fatalf("custom world add cmds = %+v", cmds)
	}
	if sh.worldCustomMode {
		t.Fatal("expected worldCustomMode == false after successful add")
	}

	// Populate 2 world clocks (at limit=2), test inline edit, focus suppression, limit feedback, and delete.
	st.World = []model.WorldClock{kolkataWC, nyWC}
	sh.SetSnapshot(ipc.StateSnapshot{State: st, Revision: 2, ServerNow: winterUTC, WindowOpen: true})
	if wt, ok := renderOnce(); ok {
		t.Fatalf("populated World tab scheduled unexpected wakeup %v", wt)
	}

	cmds = nil
	sh.worldCards[0].editBtn.Click()
	renderOnce()
	if sh.editingWorldID != kolkataWC.ID {
		t.Fatalf("editingWorldID = %q, want %q", sh.editingWorldID, kolkataWC.ID)
	}
	r.Source().Execute(key.FocusCmd{Tag: &sh.worldEditCityEditor})
	renderOnce()
	r.Queue(key.Event{Name: key.NameDeleteBackward, State: key.Press})
	renderOnce()
	if len(cmds) != 0 {
		t.Fatalf("Backspace fired delete while world edit editor focused: %+v", cmds)
	}
	sh.SetWorldEditInput("Mumbai", "India", "Asia/Kolkata")
	sh.worldEditSaveBtn.Click()
	renderOnce()
	if sh.editingWorldID != "" || len(cmds) != 1 || cmds[0].cmd != ipc.CmdWorldEdit {
		t.Fatalf("world edit cmds = %+v", cmds)
	}
	wEdit := cmds[0].params.(ipc.WorldEditParams)
	if *wEdit.City != "Mumbai" || *wEdit.Country != "India" || *wEdit.TZ != "Asia/Kolkata" {
		t.Fatalf("WorldEditParams = %+v", wEdit)
	}

	// Limit feedback blocks suggestion add and custom add.
	cmds = nil
	sh.SetWorldSearchQuery("Tokyo")
	if sh.AddWorldFromSuggestion(0) {
		t.Fatal("expected AddWorldFromSuggestion to fail at MaxWorld=2")
	}
	if len(cmds) != 0 || sh.LastError() != "Limit 2 (change in Settings)" {
		t.Fatalf("world limit err = %q, cmds=%+v", sh.LastError(), cmds)
	}

	// Delete world clock.
	sh.worldCards[1].deleteBtn.Click()
	renderOnce()
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdWorldDelete || cmds[0].params.(ipc.IDParams).ID != nyWC.ID {
		t.Fatalf("world delete cmds = %+v", cmds)
	}
}

func TestPhase8PointerClickHitTesting(t *testing.T) {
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

	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	sw1, _ := model.NewStopwatch("Existing SW")
	a1, _ := model.NewAlarm("Morning", 7, 30, model.Weekdays)
	w1, _ := model.NewWorldClock("Tokyo", "Japan", "Asia/Tokyo")

	st := model.DefaultState()
	st.Stopwatches = []model.Stopwatch{sw1}
	st.Alarms = []model.Alarm{a1}
	st.World = []model.WorldClock{w1}

	sh := NewShell(ShellConfig{
		Version:     "test",
		Shaper:      shaper,
		InitialSnap: ipc.StateSnapshot{State: st, Revision: 1, ServerNow: now, WindowOpen: true},
		OnCommand: func(cmd string, params any) error {
			cmds = append(cmds, cmdCall{cmd: cmd, params: params})
			return nil
		},
	})

	const winW, winH = 420, 900
	var r input.Router
	var ops op.Ops
	var focusSW, focusAlarmH, focusWorld bool
	renderOnce := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         now,
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(winW, winH)),
		}
		sh.Layout(gtx)
		focusSW = gtx.Focused(&sh.stopwatchLabelEditor)
		focusAlarmH = gtx.Focused(&sh.alarmHourEditor)
		focusWorld = gtx.Focused(&sh.worldSearchEditor)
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

	collectSemantics := func() (editors, buttons []image.Rectangle) {
		var walk func([]input.SemanticNode)
		walk = func(nodes []input.SemanticNode) {
			for _, n := range nodes {
				if n.Desc.Class == semantic.Editor {
					editors = append(editors, n.Desc.Bounds)
				} else if n.Desc.Gestures&input.ClickGesture != 0 && n.ParentID != 0 {
					buttons = append(buttons, n.Desc.Bounds)
				}
				walk(n.Children)
			}
		}
		walk(r.AppendSemantics(nil))
		return editors, buttons
	}

	// 1. TabStopwatch: focus empty label editor via pointer click, type, then click Start Stopwatch.
	sh.SetActiveTab(TabStopwatch)
	renderOnce()
	editors, buttons := collectSemantics()
	if len(editors) < 1 {
		t.Fatalf("expected >= 1 editor on Stopwatch tab, got %d", len(editors))
	}
	edR := editors[0]
	clickAt(float32(edR.Max.X-8), float32((edR.Min.Y+edR.Max.Y)/2))
	renderOnce()
	if !focusSW {
		t.Fatalf("pointer click on stopwatchLabelEditor (%v) did not focus it", edR)
	}
	r.Queue(key.EditEvent{Text: "Swim"})
	renderOnce()
	if sh.stopwatchLabelEditor.Text() != "Swim" {
		t.Fatalf("stopwatchLabelEditor.Text() = %q, want Swim", sh.stopwatchLabelEditor.Text())
	}
	var startBtnR image.Rectangle
	for _, b := range buttons {
		if b.Min.Y > edR.Max.Y && b.Max.Y < edR.Max.Y+80 && b.Dx() > 150 {
			startBtnR = b
			break
		}
	}
	if startBtnR.Empty() {
		t.Fatalf("failed to find Start Stopwatch button below %v among %v", edR, buttons)
	}
	cmds = nil
	clickAt(float32((startBtnR.Min.X+startBtnR.Max.X)/2), float32((startBtnR.Min.Y+startBtnR.Max.Y)/2))
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdStopwatchAdd {
		t.Fatalf("clicking Start Stopwatch dispatched %+v", cmds)
	}

	// 2. TabAlarms: focus empty hour editor via pointer click, type, then click + Add Alarm.
	sh.SetActiveTab(TabAlarms)
	renderOnce()
	editors, buttons = collectSemantics()
	if len(editors) < 3 {
		t.Fatalf("expected >= 3 editors on Alarms tab, got %d", len(editors))
	}
	hourR := editors[0]
	clickAt(float32(hourR.Max.X-8), float32((hourR.Min.Y+hourR.Max.Y)/2))
	renderOnce()
	if !focusAlarmH {
		t.Fatalf("pointer click on alarmHourEditor (%v) did not focus it", hourR)
	}
	r.Queue(key.EditEvent{Text: "07:15"})
	renderOnce()
	var addAlarmR image.Rectangle
	for _, b := range buttons {
		if b.Min.Y > editors[2].Max.Y && b.Dx() > 250 {
			addAlarmR = b
			break
		}
	}
	if addAlarmR.Empty() {
		t.Fatalf("failed to find + Add Alarm button among %v", buttons)
	}
	cmds = nil
	clickAt(float32((addAlarmR.Min.X+addAlarmR.Max.X)/2), float32((addAlarmR.Min.Y+addAlarmR.Max.Y)/2))
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdAlarmAdd {
		t.Fatalf("clicking + Add Alarm dispatched %+v", cmds)
	}
	if p := cmds[0].params.(ipc.AlarmAddParams); p.Hour != 7 || p.Minute != 15 {
		t.Fatalf("pointer-submitted alarm = %+v, want 07:15", p)
	}

	// 3. TabWorld: focus search editor via pointer click, type "Sydney", then click suggestion[0] + Add.
	sh.SetActiveTab(TabWorld)
	renderOnce()
	editors, buttons = collectSemantics()
	if len(editors) < 1 {
		t.Fatalf("expected >= 1 editor on World tab, got %d", len(editors))
	}
	searchR := editors[0]
	clickAt(float32(searchR.Max.X-8), float32((searchR.Min.Y+searchR.Max.Y)/2))
	renderOnce()
	if !focusWorld {
		t.Fatalf("pointer click on worldSearchEditor (%v) did not focus it", searchR)
	}
	r.Queue(key.EditEvent{Text: "Sydney"})
	renderOnce()
	_, buttons = collectSemantics()
	var sugAddR image.Rectangle
	for _, b := range buttons {
		if b.Min.Y > searchR.Max.Y && b.Min.Y < searchR.Max.Y+120 && b.Min.X > 250 && b.Dx() < 100 {
			sugAddR = b
			break
		}
	}
	if sugAddR.Empty() {
		t.Fatalf("failed to find suggestion[0] + Add button below %v among %v", searchR, buttons)
	}
	cmds = nil
	clickAt(float32((sugAddR.Min.X+sugAddR.Max.X)/2), float32((sugAddR.Min.Y+sugAddR.Max.Y)/2))
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdWorldAdd {
		t.Fatalf("clicking World suggestion[0] + Add dispatched %+v", cmds)
	}
	if p := cmds[0].params.(ipc.WorldAddParams); p.City != "Sydney" || p.TZ != "Australia/Sydney" {
		t.Fatalf("pointer-added world clock = %+v", p)
	}
}
