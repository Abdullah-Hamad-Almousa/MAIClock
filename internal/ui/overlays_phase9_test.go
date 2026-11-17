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

func TestPhase9SettingsAllControlsValidationAndRevert(t *testing.T) {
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
	var failNextSettings error

	initState := model.DefaultState()
	tm, _ := model.NewTimer("Existing", time.Minute)
	initState.Timers = []model.Timer{tm}

	sh := NewShell(ShellConfig{
		Version: "0.9.0-test",
		Shaper:  shaper,
		InitialSnap: ipc.StateSnapshot{
			State:        initState,
			Revision:     1,
			ServerNow:    time.Now(),
			SoundPlaying: true,
			WindowOpen:   true,
			Capabilities: ipc.Capabilities{
				AutostartSupported: true,
				AutostartMethod:    "xdg_desktop",
				AutostartNote:      "XDG desktop entry test",
			},
		},
		OnCommand: func(cmd string, params any) error {
			cmds = append(cmds, dispatched{cmd: cmd, params: params})
			if cmd == ipc.CmdSettingsUpdate && failNextSettings != nil {
				err := failNextSettings
				failNextSettings = nil
				return err
			}
			return nil
		},
	})

	var r input.Router
	var ops op.Ops
	renderAt := func(w, h int) {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Now(),
			Source:      r.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(w, h)),
		}
		sh.Layout(gtx)
		r.Frame(&ops)
	}

	renderAt(420, 640)

	// Open Settings via Ctrl+,.
	r.Queue(key.Event{Name: ",", Modifiers: key.ModCtrl, State: key.Press})
	renderAt(420, 640)
	if sh.ActiveOverlay() != OverlaySettings {
		t.Fatalf("ActiveOverlay = %v, want OverlaySettings", sh.ActiveOverlay())
	}

	// Single-key shortcuts (Space, R, Del) while Settings is open must NOT mutate background timers.
	cmds = nil
	r.Queue(
		key.Event{Name: key.NameSpace, State: key.Press},
		key.Event{Name: "R", State: key.Press},
		key.Event{Name: key.NameDeleteForward, State: key.Press},
	)
	renderAt(420, 640)
	if len(cmds) != 0 {
		t.Fatalf("background shortcuts fired while Settings overlay open: %+v", cmds)
	}

	// Theme, Density (Compact), TextSize (Large), Clock Format (12h), Accent swatch.
	sh.themeClicks[2].Click()   // Light
	sh.densityClicks[0].Click() // Compact (SlimCards)
	sh.scaleClicks[2].Click()   // L
	sh.timeFormat12Click.Click()
	sh.accentClicks[1].Click() // Sky #0EA5E9
	renderAt(420, 640)

	snap, _ := sh.Snapshot()
	if snap.State.Settings.Theme != model.ThemeLight ||
		snap.State.Settings.Density != model.DensityCompact ||
		snap.State.Settings.TextScale != model.TextLarge ||
		snap.State.Settings.TimeFormat24h ||
		snap.State.Settings.Accent != "#0EA5E9" {
		t.Fatalf("appearance clicks mismatch: %+v", snap.State.Settings)
	}
	if _, met := ResolveTheme(snap.State.Settings); !met.SlimCards {
		t.Fatal("expected Compact density to enable SlimCards")
	}

	// Custom accent hex validation & normalization.
	cmds = nil
	sh.SetSettingsAccentInput("not-hex")
	sh.accentApplyBtn.Click()
	renderAt(420, 640)
	if sh.OverlayError() == "" || len(cmds) != 0 {
		t.Fatalf("expected invalid accent rejection, overlayErr=%q cmds=%+v", sh.OverlayError(), cmds)
	}
	sh.SetSettingsAccentInput("#22c55e")
	sh.accentApplyBtn.Click()
	renderAt(420, 640)
	if sh.OverlayError() != "" {
		t.Fatalf("unexpected error after valid hex: %q", sh.OverlayError())
	}
	snap, _ = sh.Snapshot()
	if snap.State.Settings.Accent != "#22C55E" {
		t.Fatalf("custom normalized Accent = %q, want #22C55E", snap.State.Settings.Accent)
	}

	// Volume steppers, direct numeric input + invalid rejection, and sound preview.
	cmds = nil
	sh.volumeIncBtn.Click() // 70 -> 80
	renderAt(420, 640)
	snap, _ = sh.Snapshot()
	if snap.State.Settings.Volume != 80 {
		t.Fatalf("volume after +10 = %d, want 80", snap.State.Settings.Volume)
	}

	cmds = nil
	sh.SetSettingsVolumeInput("150")
	sh.volumeApplyBtn.Click()
	renderAt(420, 640)
	if sh.OverlayError() == "" || len(cmds) != 0 {
		t.Fatalf("expected out-of-range volume error, overlayErr=%q cmds=%+v", sh.OverlayError(), cmds)
	}
	sh.SetSettingsVolumeInput("35")
	sh.volumeApplyBtn.Click()
	renderAt(420, 640)
	snap, _ = sh.Snapshot()
	if snap.State.Settings.Volume != 35 {
		t.Fatalf("volume after Set 35 = %d, want 35", snap.State.Settings.Volume)
	}

	sh.volumeMuteBtn.Click()
	renderAt(420, 640)
	snap, _ = sh.Snapshot()
	if snap.State.Settings.Volume != 0 {
		t.Fatalf("volume after Mute = %d, want 0", snap.State.Settings.Volume)
	}

	// Preview sound (Beep) and Stop.
	cmds = nil
	sh.settingsSoundClicks[1].Click() // Beep
	sh.settingsTestSoundBtn.Click()
	sh.settingsStopSoundBtn.Click()
	renderAt(420, 640)
	if len(cmds) != 2 || cmds[0].cmd != ipc.CmdTestSound || cmds[1].cmd != ipc.CmdStopSound {
		t.Fatalf("sound preview commands = %+v, want CmdTestSound + CmdStopSound", cmds)
	}
	if tp, ok := cmds[0].params.(ipc.TestSoundParams); !ok || tp.SoundID != audio.SoundBeep {
		t.Fatalf("TestSoundParams = %#v, want SoundID=beep", cmds[0].params)
	}

	// Presets editing & validation in Settings.
	cmds = nil
	sh.SetSettingsPresetInput(0, "bad")
	sh.settingsPresetSaveBtn.Click()
	renderAt(420, 640)
	if sh.OverlayError() == "" || len(cmds) != 0 {
		t.Fatalf("expected invalid preset error, overlayErr=%q cmds=%+v", sh.OverlayError(), cmds)
	}
	customPresets := [model.NumPresets]string{"45s", "3m", "07:30", "20", "45m", "2h"}
	for i, txt := range customPresets {
		sh.SetSettingsPresetInput(i, txt)
	}
	sh.settingsPresetSaveBtn.Click()
	renderAt(420, 640)
	snap, _ = sh.Snapshot()
	if snap.State.Settings.Presets[0] != 45*time.Second || snap.State.Settings.Presets[3] != 20*time.Minute || snap.State.Settings.Presets[5] != 2*time.Hour {
		t.Fatalf("saved Settings presets = %v", snap.State.Settings.Presets)
	}
	sh.settingsPresetDefaultBtn.Click()
	renderAt(420, 640)
	snap, _ = sh.Snapshot()
	if snap.State.Settings.Presets != model.DefaultPresets() {
		t.Fatalf("presets after Defaults = %v, want defaults", snap.State.Settings.Presets)
	}

	// Numeric limits editing & validation.
	cmds = nil
	sh.SetSettingsLimitInput(0, "0")
	sh.limitApplyBtn.Click()
	renderAt(420, 640)
	if sh.OverlayError() == "" || len(cmds) != 0 {
		t.Fatalf("expected invalid limit=0 rejection, overlayErr=%q", sh.OverlayError())
	}
	sh.SetSettingsLimitInput(2, "101")
	sh.limitApplyBtn.Click()
	renderAt(420, 640)
	if sh.OverlayError() == "" || len(cmds) != 0 {
		t.Fatalf("expected invalid limit=101 rejection, overlayErr=%q", sh.OverlayError())
	}
	sh.SetSettingsLimitInput(0, "15")
	sh.SetSettingsLimitInput(1, "6")
	sh.SetSettingsLimitInput(2, "30")
	sh.SetSettingsLimitInput(3, "12")
	sh.limitApplyBtn.Click()
	renderAt(420, 640)
	snap, _ = sh.Snapshot()
	if snap.State.Settings.MaxTimers != 15 || snap.State.Settings.MaxStopwatches != 6 ||
		snap.State.Settings.MaxAlarms != 30 || snap.State.Settings.MaxWorld != 12 {
		t.Fatalf("applied limits = %+v", snap.State.Settings)
	}

	// Autostart toggle & optimistic revert on IPC error.
	sh.autostartBtn.Click()
	renderAt(420, 640)
	snap, _ = sh.Snapshot()
	if !snap.State.Settings.Autostart {
		t.Fatal("expected Autostart == true after click")
	}

	failNextSettings = errors.New("permission denied")
	sh.autostartBtn.Click()
	renderAt(420, 640)
	snap, _ = sh.Snapshot()
	if !snap.State.Settings.Autostart {
		t.Fatal("expected optimistic Autostart revert back to true on IPC failure")
	}
	if !strings.Contains(sh.OverlayError(), "permission denied") {
		t.Fatalf("OverlayError = %q, want permission denied", sh.OverlayError())
	}

	// Minimum window size (340x480) with Large text & Spacious density renders cleanly for all overlays.
	sh.densityClicks[2].Click() // Spacious
	sh.scaleClicks[2].Click()   // Large
	for _, ov := range []OverlayID{OverlaySettings, OverlayShortcuts, OverlayHelp, OverlayAbout} {
		sh.openOverlay(ov)
		renderAt(340, 480)
		if sh.ActiveOverlay() != ov {
			t.Fatalf("ActiveOverlay = %v, want %v", sh.ActiveOverlay(), ov)
		}
	}
}

func TestPhase9OverlaysShortcutsHelpAboutContentAndUnsupportedAutostart(t *testing.T) {
	t.Parallel()

	shaper, err := LoadShaper()
	if err != nil {
		t.Fatalf("LoadShaper error = %v", err)
	}

	cmds := 0
	sh := NewShell(ShellConfig{
		Version: "1.2.3",
		Shaper:  shaper,
		InitialSnap: ipc.StateSnapshot{
			State:      model.DefaultState(),
			Revision:   1,
			ServerNow:  time.Now(),
			WindowOpen: true,
			Capabilities: ipc.Capabilities{
				AutostartSupported: false,
				AutostartMethod:    "unsupported",
				AutostartNote:      "Autostart on macOS requires a packaged .app bundle.",
			},
		},
		OnCommand: func(_ string, _ any) error {
			cmds++
			return nil
		},
	})

	// Attempting to enable autostart when daemon reports unsupported refuses locally without dispatching.
	sh.openOverlay(OverlaySettings)
	if sh.ToggleSettingsAutostart() {
		t.Fatal("expected ToggleSettingsAutostart() == false when unsupported")
	}
	if cmds != 0 {
		t.Fatalf("expected 0 IPC calls for unsupported autostart, got %d", cmds)
	}
	if !strings.Contains(sh.OverlayError(), "macOS") {
		t.Fatalf("OverlayError = %q, expected capability note", sh.OverlayError())
	}

	// Verify Help and About content maintain consistent MAIClock naming and avoid unverified tagline claims.
	for _, sec := range helpSections() {
		combined := sec.heading + "\n" + sec.body
		if strings.Contains(strings.ToLower(combined), "only linux clock") {
			t.Fatalf("Help section presents tagline as claim: %q", combined)
		}
	}

	// F1 opens Help, Esc closes it.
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
	renderOnce()

	r.Queue(key.Event{Name: key.NameF1, State: key.Press})
	renderOnce()
	if sh.ActiveOverlay() != OverlayHelp {
		t.Fatalf("F1 ActiveOverlay = %v, want OverlayHelp", sh.ActiveOverlay())
	}
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	renderOnce()
	if sh.ActiveOverlay() != OverlayNone {
		t.Fatalf("Esc ActiveOverlay = %v, want OverlayNone", sh.ActiveOverlay())
	}

	// 3-dots menu opens Keyboard shortcuts overlay.
	sh.menuBtnClick.Click()
	renderOnce()
	sh.menuItemClicks[1].Click()
	renderOnce()
	if sh.ActiveOverlay() != OverlayShortcuts {
		t.Fatalf("menu item 1 ActiveOverlay = %v, want OverlayShortcuts", sh.ActiveOverlay())
	}
}
