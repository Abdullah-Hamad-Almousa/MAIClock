package ui

import (
	"context"
	"encoding/json"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"maiclock/internal/ipc"
	"maiclock/internal/model"
)

func TestRunHandshakeAndLifecycleEvents(t *testing.T) {
	t.Parallel()

	for _, stopKind := range []ipc.EventKind{ipc.EventWindowClose, ipc.EventDaemonStopping} {
		t.Run(string(stopKind), func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			var (
				mu       sync.Mutex
				revision uint64 = 1
			)

			srv, err := ipc.NewServer(ipc.ServerConfig{
				Dir: dir,
				Handler: func(cmd string, _ json.RawMessage) (any, error) {
					if cmd == ipc.CmdGetState {
						mu.Lock()
						rev := revision
						mu.Unlock()
						return ipc.StateSnapshot{
							State:      model.DefaultState(),
							Revision:   rev,
							ServerNow:  time.Now().UTC(),
							WindowOpen: true,
						}, nil
					}
					return nil, nil
				},
			})
			if err != nil {
				t.Fatalf("NewServer error = %v", err)
			}
			defer srv.Close()

			ready := make(chan struct{})
			var (
				snapMu sync.Mutex
				snaps  []uint64
				events []ipc.EventKind
				focusN int
			)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			done := make(chan error, 1)
			go func() {
				done <- Run(ctx, ClientConfig{
					ConfigDir: dir,
					Ready:     ready,
					OnSnapshot: func(s ipc.StateSnapshot) {
						snapMu.Lock()
						snaps = append(snaps, s.Revision)
						snapMu.Unlock()
					},
					OnEvent: func(ev ipc.NotificationEvent) {
						snapMu.Lock()
						events = append(events, ev.Kind)
						snapMu.Unlock()
					},
					OnFocus: func() {
						snapMu.Lock()
						focusN++
						snapMu.Unlock()
					},
				})
			}()

			select {
			case <-ready:
			case <-ctx.Done():
				t.Fatal("ui.Run did not become ready")
			}

			mu.Lock()
			revision = 2
			mu.Unlock()
			srv.Broadcast(ipc.NotificationEvent{Kind: ipc.EventStateChanged, Revision: 2})
			srv.Broadcast(ipc.NotificationEvent{Kind: ipc.EventWindowFocus, Revision: 2})
			srv.Broadcast(ipc.NotificationEvent{Kind: stopKind, Revision: 2})

			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("ui.Run returned error: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("ui.Run did not exit on", stopKind)
			}

			snapMu.Lock()
			defer snapMu.Unlock()
			if len(snaps) < 2 || snaps[0] != 1 || snaps[len(snaps)-1] != 2 {
				t.Errorf("snapshots revisions = %v, want initial 1 and updated 2", snaps)
			}
			if focusN != 1 {
				t.Errorf("focusN = %d, want 1", focusN)
			}
			if len(events) < 3 {
				t.Errorf("events = %v, want at least 3", events)
			}
		})
	}
}

func TestResolveThemeAndMetrics(t *testing.T) {
	t.Parallel()

	s := model.DefaultSettings()
	pal, met := ResolveTheme(s)
	if pal.Bg != nrgba(0x0F, 0x12, 0x18, 0xFF) {
		t.Errorf("Midnight Bg = %+v, want #0F1218", pal.Bg)
	}
	if pal.Surface != nrgba(0x17, 0x1C, 0x26, 0xFF) {
		t.Errorf("Midnight Surface = %+v, want #171C26", pal.Surface)
	}
	if pal.Accent != nrgba(0x10, 0xB9, 0x81, 0xFF) {
		t.Errorf("default Emerald Accent = %+v, want #10B981", pal.Accent)
	}
	if met.SlimCards {
		t.Errorf("Comfortable density should not set SlimCards=true")
	}

	s.Theme = model.ThemeOLED
	s.Accent = "#0EA5E9"
	s.Density = model.DensityCompact
	s.TextScale = model.TextSmall
	palOLED, metCompact := ResolveTheme(s)
	if palOLED.Bg != nrgba(0x00, 0x00, 0x00, 0xFF) {
		t.Errorf("OLED Bg = %+v, want #000000", palOLED.Bg)
	}
	if palOLED.Accent != nrgba(0x0E, 0xA5, 0xE9, 0xFF) {
		t.Errorf("Sky Accent = %+v, want #0EA5E9", palOLED.Accent)
	}
	if !metCompact.SlimCards || metCompact.CardPad >= met.CardPad || metCompact.Display >= met.Display {
		t.Errorf("Compact/Small metrics invalid: %+v vs default %+v", metCompact, met)
	}

	s.Theme = model.ThemeLight
	s.Density = model.DensitySpacious
	s.TextScale = model.TextLarge
	s.Accent = "not-a-hex"
	palLight, metLarge := ResolveTheme(s)
	if palLight.Bg != nrgba(0xF8, 0xFA, 0xFC, 0xFF) || palLight.Surface != nrgba(0xFF, 0xFF, 0xFF, 0xFF) {
		t.Errorf("Light palette mismatch: %+v", palLight)
	}
	if palLight.Accent != defaultAccent {
		t.Errorf("invalid hex fallback Accent = %+v, want default %+v", palLight.Accent, defaultAccent)
	}
	if metLarge.CardPad <= met.CardPad || metLarge.Display <= met.Display {
		t.Errorf("Spacious/Large metrics %+v should exceed default %+v", metLarge, met)
	}

	s.Theme = model.ThemeGraphite
	palGraphite, _ := ResolveTheme(s)
	if palGraphite.Bg != nrgba(0x18, 0x18, 0x1B, 0xFF) {
		t.Errorf("Graphite Bg = %+v, want #18181B", palGraphite.Bg)
	}
}

func TestMatchShortcut(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		ev           key.Event
		inputFocused bool
		want         Action
	}{
		{"ctrl+1", key.Event{Name: "1", Modifiers: key.ModCtrl, State: key.Press}, false, Action{Kind: ActionSwitchTab, Tab: TabTimer}},
		{"ctrl+2", key.Event{Name: "2", Modifiers: key.ModCtrl, State: key.Press}, false, Action{Kind: ActionSwitchTab, Tab: TabStopwatch}},
		{"ctrl+3", key.Event{Name: "3", Modifiers: key.ModCtrl, State: key.Press}, false, Action{Kind: ActionSwitchTab, Tab: TabAlarms}},
		{"ctrl+4", key.Event{Name: "4", Modifiers: key.ModCtrl, State: key.Press}, false, Action{Kind: ActionSwitchTab, Tab: TabWorld}},
		{"cmd+2 macos", key.Event{Name: "2", Modifiers: key.ModCommand, State: key.Press}, false, Action{Kind: ActionSwitchTab, Tab: TabStopwatch}},
		{"cmd+w macos close", key.Event{Name: "W", Modifiers: key.ModCommand, State: key.Press}, false, Action{Kind: ActionCloseWindow}},
		{"cmd+w while typing", key.Event{Name: "W", Modifiers: key.ModCommand, State: key.Press}, true, Action{Kind: ActionCloseWindow}},
		{"ctrl+w close", key.Event{Name: "W", Modifiers: key.ModCtrl, State: key.Press}, false, Action{Kind: ActionCloseWindow}},
		{"cmd+q macos close", key.Event{Name: "Q", Modifiers: key.ModCommand, State: key.Press}, false, Action{Kind: ActionCloseWindow}},
		{"cmd+shift+q macos quit", key.Event{Name: "Q", Modifiers: key.ModCommand | key.ModShift, State: key.Press}, false, Action{Kind: ActionQuitApp}},
		{"cmd+shift+w ignored", key.Event{Name: "W", Modifiers: key.ModCommand | key.ModShift, State: key.Press}, false, Action{}},
		{"ctrl+n", key.Event{Name: "N", Modifiers: key.ModCtrl, State: key.Press}, true, Action{Kind: ActionAdd}},
		{"ctrl+comma", key.Event{Name: ",", Modifiers: key.ModCtrl, State: key.Press}, true, Action{Kind: ActionOpenSettings}},
		{"f1", key.Event{Name: key.NameF1, State: key.Press}, true, Action{Kind: ActionOpenHelp}},
		{"esc", key.Event{Name: key.NameEscape, State: key.Press}, true, Action{Kind: ActionEscape}},
		{"ctrl+q", key.Event{Name: "Q", Modifiers: key.ModCtrl, State: key.Press}, false, Action{Kind: ActionCloseWindow}},
		{"ctrl+shift+q", key.Event{Name: "Q", Modifiers: key.ModCtrl | key.ModShift, State: key.Press}, false, Action{Kind: ActionQuitApp}},
		{"space", key.Event{Name: key.NameSpace, State: key.Press}, false, Action{Kind: ActionToggleStartPause}},
		{"r", key.Event{Name: "R", State: key.Press}, false, Action{Kind: ActionReset}},
		{"del", key.Event{Name: key.NameDeleteForward, State: key.Press}, false, Action{Kind: ActionDelete}},
		{"backspace", key.Event{Name: key.NameDeleteBackward, State: key.Press}, false, Action{Kind: ActionDelete}},
		{"l", key.Event{Name: "L", State: key.Press}, false, Action{Kind: ActionLap}},
		{"up", key.Event{Name: key.NameUpArrow, State: key.Press}, false, Action{Kind: ActionSelectPrev}},
		{"down", key.Event{Name: key.NameDownArrow, State: key.Press}, false, Action{Kind: ActionSelectNext}},
		{"space suppressed when typing", key.Event{Name: key.NameSpace, State: key.Press}, true, Action{}},
		{"r suppressed when typing", key.Event{Name: "R", State: key.Press}, true, Action{}},
		{"release ignored", key.Event{Name: "R", State: key.Release}, false, Action{}},
	}

	for _, tc := range cases {
		got := MatchShortcut(tc.ev, tc.inputFocused)
		if got != tc.want {
			t.Errorf("%s: MatchShortcut(%+v, %v) = %+v, want %+v", tc.name, tc.ev, tc.inputFocused, got, tc.want)
		}
	}
	if len(ShortcutCatalog()) < 10 {
		t.Errorf("ShortcutCatalog too short: %d", len(ShortcutCatalog()))
	}

	darwinCatalog := ShortcutCatalogForOS("darwin")
	foundCmdW := false
	for _, entry := range darwinCatalog {
		if strings.Contains(entry.Keys, "Ctrl+") {
			t.Errorf("darwin catalog unexpectedly contains Ctrl+: %+v", entry)
		}
		if strings.Contains(entry.Keys, "Cmd+W") {
			foundCmdW = true
		}
	}
	if !foundCmdW {
		t.Errorf("darwin catalog missing Cmd+W: %+v", darwinCatalog)
	}

	for _, goos := range []string{"linux", "freebsd"} {
		cat := ShortcutCatalogForOS(goos)
		foundCtrl := false
		for _, entry := range cat {
			if strings.Contains(entry.Keys, "Cmd+") {
				t.Errorf("%s catalog unexpectedly contains Cmd+: %+v", goos, entry)
			}
			if strings.Contains(entry.Keys, "Ctrl+Q") {
				foundCtrl = true
			}
		}
		if !foundCtrl {
			t.Errorf("%s catalog missing Ctrl+Q: %+v", goos, cat)
		}
	}
}

func TestNextRedrawIntervalAndZeroIdleFrames(t *testing.T) {
	t.Parallel()

	shaper, err := LoadShaper()
	if err != nil {
		t.Fatalf("LoadShaper error = %v", err)
	}

	now := time.Now()
	st := model.DefaultState()
	tm, _ := model.NewTimer("Tea", 5*time.Minute)
	tm.State = model.StateRunning
	tm.EndAt = now.Add(5 * time.Minute)
	sw, _ := model.NewStopwatch("Sprint")
	sw.State = model.StateRunning
	sw.StartedAt = now
	st.Timers = []model.Timer{tm}
	st.Stopwatches = []model.Stopwatch{sw}

	if got := NextRedrawInterval(TabTimer, model.DefaultState()); got != 0 {
		t.Errorf("idle Timer interval = %v, want 0", got)
	}
	if got := NextRedrawInterval(TabTimer, st); got != time.Second {
		t.Errorf("running Timer interval = %v, want 1s", got)
	}
	if got := NextRedrawInterval(TabStopwatch, st); got != 100*time.Millisecond {
		t.Errorf("running Stopwatch interval = %v, want 100ms", got)
	}
	if got := NextRedrawInterval(TabAlarms, st); got != 0 {
		t.Errorf("Alarms interval with running timers/stopwatches = %v, want 0", got)
	}
	if got := NextRedrawInterval(TabWorld, st); got != 0 {
		t.Errorf("World interval with running timers/stopwatches = %v, want 0", got)
	}

	sh := NewShell(ShellConfig{
		Version:     "test",
		Shaper:      shaper,
		InitialSnap: ipc.StateSnapshot{State: model.DefaultState(), Revision: 1, ServerNow: now, WindowOpen: true},
	})

	layoutFrame := func(tab TabID, state model.State, at time.Time) (time.Time, bool) {
		sh.SetSnapshot(ipc.StateSnapshot{State: state, Revision: 2, ServerNow: at, WindowOpen: true})
		sh.SetActiveTab(tab)
		var r input.Router
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Now:         at,
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(420, 640)),
		}
		sh.Layout(gtx)
		r.Frame(&ops)
		return r.WakeupTime()
	}

	// Idle state must schedule zero wakeups.
	if wt, ok := layoutFrame(TabTimer, model.DefaultState(), now); ok {
		t.Errorf("idle TabTimer scheduled unexpected wakeup at %v", wt)
	}

	// Running timer on TabTimer schedules +1s (1 Hz).
	wt, ok := layoutFrame(TabTimer, st, now)
	if !ok || wt.Sub(now) != time.Second {
		t.Errorf("running TabTimer WakeupTime = (%v, %v), want delta 1s", wt, ok)
	}

	// Running stopwatch on TabStopwatch schedules +100ms (10 Hz).
	wt, ok = layoutFrame(TabStopwatch, st, now)
	if !ok || wt.Sub(now) != 100*time.Millisecond {
		t.Errorf("running TabStopwatch WakeupTime = (%v, %v), want delta 100ms", wt, ok)
	}

	// Alarms and World tabs schedule zero periodic wakeups even with running timer & stopwatch.
	if wt, ok := layoutFrame(TabAlarms, st, now); ok {
		t.Errorf("TabAlarms scheduled unexpected wakeup at %v", wt)
	}
	if wt, ok := layoutFrame(TabWorld, st, now); ok {
		t.Errorf("TabWorld scheduled unexpected wakeup at %v", wt)
	}
}

func TestShellLayoutTabsMenuLimitsAndOverlays(t *testing.T) {
	t.Parallel()

	shaper, err := LoadShaper()
	if err != nil {
		t.Fatalf("LoadShaper error = %v", err)
	}

	type dispatched struct {
		cmd    string
		params any
	}
	var cmds []dispatched
	var closed, quit int

	st := model.DefaultState()
	st.Settings.Theme = model.ThemeLight
	st.Settings.Density = model.DensityCompact
	st.Settings.TextScale = model.TextLarge
	st.Settings.MaxTimers = 2
	t1, _ := model.NewTimer("T1", time.Minute)
	t2, _ := model.NewTimer("T2", 2*time.Minute)
	st.Timers = []model.Timer{t1, t2}
	sw1, _ := model.NewStopwatch("SW1")
	sw1.State = model.StateRunning
	sw1.StartedAt = time.Now()
	st.Stopwatches = []model.Stopwatch{sw1}
	a1, _ := model.NewAlarm("Wake", 7, 30, model.Weekdays)
	st.Alarms = []model.Alarm{a1}
	w1, _ := model.NewWorldClock("Istanbul", "TR", "Europe/Istanbul")
	st.World = []model.WorldClock{w1}

	sh := NewShell(ShellConfig{
		Version:     "test",
		Shaper:      shaper,
		InitialSnap: ipc.StateSnapshot{State: st, Revision: 1, ServerNow: time.Now(), SoundPlaying: true, WindowOpen: true},
		OnCommand: func(cmd string, params any) error {
			cmds = append(cmds, dispatched{cmd: cmd, params: params})
			return nil
		},
		OnCloseWindow: func() { closed++ },
		OnQuitDaemon:  func() { quit++ },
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
			Constraints: layout.Exact(image.Pt(420, 640)),
		}
		sh.Layout(gtx)
		r.Frame(&ops)
	}

	// Register key filters on frame 1.
	renderOnce()

	// Configured limit reached on Timer tab -> Add via Ctrl+N must not dispatch CmdTimerAdd.
	if !sh.IsAtLimit(TabTimer) {
		t.Fatal("expected TabTimer to report at limit")
	}
	if msg := sh.LimitMessage(TabTimer); msg != "Limit 2 (change in Settings)" {
		t.Fatalf("LimitMessage = %q, want %q", msg, "Limit 2 (change in Settings)")
	}
	r.Queue(key.Event{Name: "N", Modifiers: key.ModCtrl, State: key.Press})
	renderOnce()
	if len(cmds) != 0 {
		t.Fatalf("expected 0 commands when Timer is at limit, got %+v", cmds)
	}
	if !strings.Contains(sh.lastError, "Limit 2 (change in Settings)") {
		t.Errorf("lastError = %q, expected limit hint", sh.lastError)
	}

	// Space toggles selected timer, R resets, Del deletes.
	r.Queue(
		key.Event{Name: key.NameDownArrow, State: key.Press},
		key.Event{Name: key.NameSpace, State: key.Press},
		key.Event{Name: "R", State: key.Press},
		key.Event{Name: key.NameDeleteForward, State: key.Press},
	)
	renderOnce()
	if len(cmds) != 3 || cmds[0].cmd != ipc.CmdTimerToggle || cmds[1].cmd != ipc.CmdTimerReset || cmds[2].cmd != ipc.CmdTimerDelete {
		t.Fatalf("unexpected timer commands: %+v", cmds)
	}
	if sh.SelectedIndex(TabTimer) != 1 {
		t.Errorf("SelectedIndex(TabTimer) = %d, want 1", sh.SelectedIndex(TabTimer))
	}

	// Ctrl+2 switches to Stopwatch; Ctrl+N adds, L records lap.
	cmds = nil
	r.Queue(
		key.Event{Name: "2", Modifiers: key.ModCtrl, State: key.Press},
		key.Event{Name: "N", Modifiers: key.ModCtrl, State: key.Press},
		key.Event{Name: "L", State: key.Press},
	)
	renderOnce()
	if sh.ActiveTab() != TabStopwatch {
		t.Errorf("ActiveTab = %v, want TabStopwatch", sh.ActiveTab())
	}
	if len(cmds) != 2 || cmds[0].cmd != ipc.CmdStopwatchAdd || cmds[1].cmd != ipc.CmdStopwatchLap {
		t.Fatalf("unexpected stopwatch commands: %+v", cmds)
	}

	// Switch to Alarms (Ctrl+3) and World (Ctrl+4) and render all cards.
	r.Queue(key.Event{Name: "3", Modifiers: key.ModCtrl, State: key.Press})
	renderOnce()
	if sh.ActiveTab() != TabAlarms {
		t.Errorf("ActiveTab = %v, want TabAlarms", sh.ActiveTab())
	}
	r.Queue(key.Event{Name: "4", Modifiers: key.ModCtrl, State: key.Press})
	renderOnce()
	if sh.ActiveTab() != TabWorld {
		t.Errorf("ActiveTab = %v, want TabWorld", sh.ActiveTab())
	}

	// Open 3-dots menu via Clickable, open About overlay, dismiss via Esc, then Esc closes window.
	sh.menuBtnClick.Click()
	renderOnce()
	if !sh.MenuOpen() {
		t.Fatal("expected MenuOpen() == true after clicking menu button")
	}
	sh.menuItemClicks[3].Click() // About
	renderOnce()
	if sh.MenuOpen() || sh.ActiveOverlay() != OverlayAbout {
		t.Fatalf("menu/overlay = (%v, %v), want (false, OverlayAbout)", sh.MenuOpen(), sh.ActiveOverlay())
	}
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	renderOnce()
	if sh.ActiveOverlay() != OverlayNone || closed != 0 {
		t.Fatalf("first Esc should close overlay cleanly: overlay=%v closed=%d", sh.ActiveOverlay(), closed)
	}

	// Ctrl+, opens Settings; theme click dispatches CmdSettingsUpdate.
	cmds = nil
	r.Queue(key.Event{Name: ",", Modifiers: key.ModCtrl, State: key.Press})
	renderOnce()
	if sh.ActiveOverlay() != OverlaySettings {
		t.Fatalf("Ctrl+, ActiveOverlay = %v, want OverlaySettings", sh.ActiveOverlay())
	}
	sh.themeClicks[1].Click() // OLED
	renderOnce()
	if len(cmds) != 1 || cmds[0].cmd != ipc.CmdSettingsUpdate {
		t.Fatalf("theme click commands = %+v, want CmdSettingsUpdate", cmds)
	}
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	renderOnce()

	// Final Esc (with menu/overlay closed), Ctrl+Q, and Ctrl+Shift+Q.
	r.Queue(
		key.Event{Name: key.NameEscape, State: key.Press},
		key.Event{Name: "Q", Modifiers: key.ModCtrl, State: key.Press},
		key.Event{Name: "Q", Modifiers: key.ModCtrl | key.ModShift, State: key.Press},
	)
	renderOnce()
	if closed != 2 {
		t.Errorf("closed = %d, want 2 (Esc + Ctrl+Q)", closed)
	}
	if quit != 1 {
		t.Errorf("quit = %d, want 1 (Ctrl+Shift+Q)", quit)
	}
}
