package ui

import (
	"fmt"
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"

	"maiclock/internal/audio"
	"maiclock/internal/autostart"
	"maiclock/internal/ipc"
	"maiclock/internal/model"
	"maiclock/internal/update"
)

var settingsSoundChoices = [3]soundChoice{
	{id: audio.SoundChime, name: "Chime"},
	{id: audio.SoundBeep, name: "Beep"},
	{id: audio.SoundPulse, name: "Pulse"},
}

func (s *Shell) initOverlayWidgets() {
	s.settingsList.Axis = layout.Vertical
	s.overlayList.Axis = layout.Vertical

	s.accentHexEditor.SingleLine = true
	s.accentHexEditor.Submit = true
	s.accentHexEditor.MaxLen = 7

	s.volumeEditor.SingleLine = true
	s.volumeEditor.Submit = true
	s.volumeEditor.MaxLen = 3
	s.volumeEditor.InputHint = key.HintNumeric
	s.volumeEditor.Alignment = text.Middle

	for i := range s.limitEditors {
		s.limitEditors[i].SingleLine = true
		s.limitEditors[i].Submit = true
		s.limitEditors[i].MaxLen = 3
		s.limitEditors[i].InputHint = key.HintNumeric
		s.limitEditors[i].Alignment = text.Middle
	}

	for i := range s.settingsPresetEditors {
		s.settingsPresetEditors[i].SingleLine = true
		s.settingsPresetEditors[i].Submit = true
		s.settingsPresetEditors[i].MaxLen = 12
		s.settingsPresetEditors[i].Alignment = text.Middle
	}

	s.settingsPreviewSoundID = audio.DefaultSoundID
	snap, _ := s.Snapshot()
	s.syncSettingsEditors(snap.State.Settings)
}

func (s *Shell) openOverlay(ov OverlayID) {
	s.menuOpen = false
	s.activeOverlay = ov
	s.overlayError = ""
	s.overlayList.Position = layout.Position{}
	if ov == OverlaySettings {
		s.settingsList.Position = layout.Position{}
		snap, _ := s.Snapshot()
		s.syncSettingsEditors(snap.State.Settings)
	}
}

func (s *Shell) closeOverlay() {
	if s.activeOverlay == OverlayNone {
		return
	}
	s.activeOverlay = OverlayNone
	s.overlayError = ""
	s.clearFocusPending = true
}

func (s *Shell) syncSettingsEditors(settings model.Settings) {
	s.syncedSettings = settings
	s.accentHexEditor.SetText(strings.ToUpper(settings.Accent))
	s.volumeEditor.SetText(strconv.Itoa(settings.Volume))
	limits := [4]int{settings.MaxTimers, settings.MaxStopwatches, settings.MaxAlarms, settings.MaxWorld}
	for i, v := range limits {
		s.limitEditors[i].SetText(strconv.Itoa(v))
	}
	for i := 0; i < model.NumPresets; i++ {
		s.settingsPresetEditors[i].SetText(FormatPresetInput(settings.Presets[i]))
	}
}

func (s *Shell) hasFocusedSettingsEditor(gtx layout.Context) bool {
	if gtx.Focused(&s.accentHexEditor) || gtx.Focused(&s.volumeEditor) {
		return true
	}
	for i := range s.limitEditors {
		if gtx.Focused(&s.limitEditors[i]) {
			return true
		}
	}
	for i := range s.settingsPresetEditors {
		if gtx.Focused(&s.settingsPresetEditors[i]) {
			return true
		}
	}
	return false
}

// OverlayError returns the current modal validation/command error message, if any.
func (s *Shell) OverlayError() string { return s.overlayError }

// SetSettingsAccentInput sets the custom #RRGGBB accent editor text in Settings.
func (s *Shell) SetSettingsAccentInput(hex string) {
	s.accentHexEditor.SetText(hex)
}

// ApplySettingsAccent validates and saves the custom #RRGGBB accent hex value.
func (s *Shell) ApplySettingsAccent() bool {
	raw := strings.TrimSpace(s.accentHexEditor.Text())
	if _, ok := ParseHexColor(raw); !ok {
		s.recordError("settings.accent: must be a #RRGGBB hex color (e.g. #10B981)")
		return false
	}
	norm := strings.ToUpper(raw)
	return s.updateSettings(func(cfg *model.Settings) {
		cfg.Accent = norm
	})
}

// SetSettingsVolumeInput sets the numeric alert volume text in Settings.
func (s *Shell) SetSettingsVolumeInput(raw string) {
	s.volumeEditor.SetText(raw)
}

// ApplySettingsVolume validates and saves the typed alert volume (0-100).
func (s *Shell) ApplySettingsVolume() bool {
	raw := strings.TrimSpace(s.volumeEditor.Text())
	if raw == "" {
		s.recordError("settings.volume: enter a whole number between 0 and 100")
		return false
	}
	vol, err := parseBoundedInt("volume", raw, 0, 100)
	if err != nil {
		s.recordError(err.Error())
		return false
	}
	return s.updateSettings(func(cfg *model.Settings) {
		cfg.Volume = vol
	})
}

func (s *Shell) adjustSettingsVolume(delta int) bool {
	snap, _ := s.Snapshot()
	next := snap.State.Settings.Volume + delta
	if next < 0 {
		next = 0
	} else if next > 100 {
		next = 100
	}
	return s.updateSettings(func(cfg *model.Settings) {
		cfg.Volume = next
	})
}

func (s *Shell) setSettingsVolume(vol int) bool {
	return s.updateSettings(func(cfg *model.Settings) {
		cfg.Volume = vol
	})
}

// SetSettingsLimitInput sets the numeric limit editor text at index idx (0=Timers,
// 1=Stopwatch, 2=Alarms, 3=World).
func (s *Shell) SetSettingsLimitInput(idx int, raw string) {
	if idx >= 0 && idx < len(s.limitEditors) {
		s.limitEditors[idx].SetText(raw)
	}
}

// ApplySettingsLimits validates and saves all four typed item limits (1-100).
func (s *Shell) ApplySettingsLimits() bool {
	names := [4]string{"Timers limit", "Stopwatch limit", "Alarms limit", "World clocks limit"}
	var vals [4]int
	for i := range s.limitEditors {
		raw := strings.TrimSpace(s.limitEditors[i].Text())
		if raw == "" {
			s.recordError(fmt.Sprintf("%s must be a whole number between 1 and %d", names[i], model.MaxConfigurableLimit))
			return false
		}
		v, err := parseBoundedInt(names[i], raw, 1, model.MaxConfigurableLimit)
		if err != nil {
			s.recordError(err.Error())
			return false
		}
		vals[i] = v
	}
	return s.updateSettings(func(cfg *model.Settings) {
		cfg.MaxTimers = vals[0]
		cfg.MaxStopwatches = vals[1]
		cfg.MaxAlarms = vals[2]
		cfg.MaxWorld = vals[3]
	})
}

// SetSettingsPresetInput sets the preset duration editor text in Settings for idx (0..5).
func (s *Shell) SetSettingsPresetInput(idx int, raw string) {
	if idx >= 0 && idx < model.NumPresets {
		s.settingsPresetEditors[idx].SetText(raw)
	}
}

// SaveSettingsPresets validates and saves the 6 preset durations edited in Settings.
func (s *Shell) SaveSettingsPresets() bool {
	var parsed [model.NumPresets]time.Duration
	for i := 0; i < model.NumPresets; i++ {
		d, err := ParseDurationInput(s.settingsPresetEditors[i].Text())
		if err != nil {
			s.recordError(fmt.Sprintf("Preset %d: %v", i+1, err))
			return false
		}
		parsed[i] = d
	}
	if !s.updateSettings(func(cfg *model.Settings) {
		cfg.Presets = parsed
	}) {
		return false
	}
	for i := 0; i < model.NumPresets; i++ {
		s.presetEditors[i].SetText(FormatPresetInput(parsed[i]))
	}
	s.clearFocusPending = true
	return true
}

// ToggleSettingsAutostart toggles Settings.Autostart when supported by the host daemon.
func (s *Shell) ToggleSettingsAutostart() bool {
	snap, _ := s.Snapshot()
	want := !snap.State.Settings.Autostart
	if want && !snap.Capabilities.AutostartSupported {
		note := strings.TrimSpace(snap.Capabilities.AutostartNote)
		if note == "" {
			note = autostart.ErrUnsupported.Error()
		}
		s.recordError(note)
		return false
	}
	return s.updateSettings(func(cfg *model.Settings) {
		cfg.Autostart = want
	})
}

func (s *Shell) processSettingsClicks(gtx layout.Context) {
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
	if s.accentApplyBtn.Clicked(gtx) {
		s.ApplySettingsAccent()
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
	if s.timeFormat24Click.Clicked(gtx) {
		s.updateSettings(func(cfg *model.Settings) { cfg.TimeFormat24h = true })
	}
	if s.timeFormat12Click.Clicked(gtx) {
		s.updateSettings(func(cfg *model.Settings) { cfg.TimeFormat24h = false })
	}
	if s.volumeDecBtn.Clicked(gtx) {
		s.adjustSettingsVolume(-10)
	}
	if s.volumeIncBtn.Clicked(gtx) {
		s.adjustSettingsVolume(10)
	}
	if s.volumeMuteBtn.Clicked(gtx) {
		s.setSettingsVolume(0)
	}
	if s.volumeApplyBtn.Clicked(gtx) {
		s.ApplySettingsVolume()
	}
	for i := range s.settingsSoundClicks {
		if s.settingsSoundClicks[i].Clicked(gtx) {
			s.settingsPreviewSoundID = settingsSoundChoices[i].id
		}
	}
	if s.settingsTestSoundBtn.Clicked(gtx) {
		s.dispatchCmd(ipc.CmdTestSound, ipc.TestSoundParams{SoundID: normalizeTimerSoundID(s.settingsPreviewSoundID)})
	}
	if s.settingsStopSoundBtn.Clicked(gtx) {
		s.dispatchCmd(ipc.CmdStopSound, nil)
	}
	if s.settingsPresetSaveBtn.Clicked(gtx) {
		s.SaveSettingsPresets()
	}
	if s.settingsPresetDefaultBtn.Clicked(gtx) {
		s.ResetPresetsToDefault()
	}
	for i := range s.limitDecClicks {
		if s.limitDecClicks[i].Clicked(gtx) {
			s.adjustSettingsLimit(i, -1)
		}
		if s.limitIncClicks[i].Clicked(gtx) {
			s.adjustSettingsLimit(i, 1)
		}
	}
	if s.limitApplyBtn.Clicked(gtx) {
		s.ApplySettingsLimits()
	}
	if s.autostartBtn.Clicked(gtx) {
		s.ToggleSettingsAutostart()
	}
	if s.settingsCheckUpdateBtn.Clicked(gtx) || s.checkUpdateBtn.Clicked(gtx) {
		s.TriggerUpdateCheck(nil)
	}
	if s.downloadUpdateBtn.Clicked(gtx) {
		upd := s.UpdateStatus()
		target := upd.ReleaseURL
		if target == "" {
			target = update.ReleasesURL
		}
		s.openExternalURL(target)
	}
	if s.websiteBtn.Clicked(gtx) {
		s.openExternalURL(update.WebsiteURL)
	}
	if s.githubBtn.Clicked(gtx) {
		s.openExternalURL(update.RepoURL)
	}
}

func (s *Shell) layoutOverlay(gtx layout.Context, pal Palette, met Metrics, snap ipc.StateSnapshot) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return s.backdropClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				fillRect(gtx.Ops, gtx.Constraints.Max, pal.Backdrop)
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				maxW := min(gtx.Dp(392), gtx.Constraints.Max.X-gtx.Dp(met.OuterPad)*2)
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
							if s.overlayError == "" {
								return layout.Dimensions{}
							}
							return layout.Inset{Bottom: met.Gap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return s.layoutBanner(gtx, pal.Danger, pal.Elevated, pal.Danger, met, s.overlayError)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.layoutOverlayBody(gtx, pal, met, snap)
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

func (s *Shell) layoutOverlayBody(gtx layout.Context, pal Palette, met Metrics, snap ipc.StateSnapshot) layout.Dimensions {
	switch s.activeOverlay {
	case OverlaySettings:
		return s.layoutSettingsOverlay(gtx, pal, met, snap)
	case OverlayShortcuts:
		return s.layoutShortcutsOverlay(gtx, pal, met)
	case OverlayHelp:
		return s.layoutHelpOverlay(gtx, pal, met)
	case OverlayAbout:
		return s.layoutAboutOverlay(gtx, pal, met)
	default:
		return layout.Dimensions{}
	}
}

func (s *Shell) layoutSettingsOverlay(gtx layout.Context, pal Palette, met Metrics, snap ipc.StateSnapshot) layout.Dimensions {
	settings := snap.State.Settings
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
	limitRows := []struct {
		label string
		value int
	}{
		{"Timers", settings.MaxTimers},
		{"Stopwatch", settings.MaxStopwatches},
		{"Alarms", settings.MaxAlarms},
		{"World Clocks", settings.MaxWorld},
	}

	return s.settingsList.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		kids := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Start on Login")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				supported := snap.Capabilities.AutostartSupported
				canToggle := supported || settings.Autostart
				label := "Off"
				bg, fg, bdr := pal.Elevated, pal.Text, pal.Border
				if settings.Autostart {
					label = "On"
					bg, fg, bdr = pal.Accent, pal.AccentFg, pal.Accent
				}
				if !canToggle {
					label = "Unsupported"
					bg, fg, bdr = pal.DisabledBg, pal.DisabledText, pal.Border
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Regular, met.Body, pal.Text, text.Start, 2, "Start MAIClock automatically when you log in")
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.autostartBtn, canToggle, bg, fg, bdr, met, label)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				note := strings.TrimSpace(snap.Capabilities.AutostartNote)
				if note == "" {
					note = "Login autostart status is reported by the active MAIClock daemon (supported on Linux and FreeBSD XDG sessions, Windows HKCU Run, and macOS LaunchAgents)."
				}
				return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 4, note)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Theme")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				var row []layout.FlexChild
				for i, t := range themes {
					idx := i
					opt := t
					selected := settings.Theme == opt.val
					row = append(row, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						bg, fg, bdr := pal.Elevated, pal.Text, pal.Border
						if selected {
							bg, fg, bdr = pal.Accent, pal.AccentFg, pal.Accent
						}
						return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return s.layoutPillButton(gtx, &s.themeClicks[idx], true, bg, fg, bdr, met, opt.label)
						})
					}))
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, row...)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Accent Color (#RRGGBB)")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				var row []layout.FlexChild
				for i, sw := range AccentSwatches {
					idx := i
					entry := sw
					selected := strings.EqualFold(settings.Accent, entry.Hex)
					row = append(row, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						col, _ := ParseHexColor(entry.Hex)
						fg := nrgba(0xFF, 0xFF, 0xFF, 0xFF)
						if relativeLuminance(col) > 0.34 {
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
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, row...)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						sz := image.Pt(gtx.Dp(26), gtx.Dp(26))
						fillRRect(gtx.Ops, sz, gtx.Dp(met.CornerRadius), pal.Accent)
						strokeRRect(gtx.Ops, sz, gtx.Dp(met.CornerRadius), 1, pal.Border)
						return layout.Dimensions{Size: sz}
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if s.layoutEditorBox(gtx, pal, met, &s.accentHexEditor, "#10B981") {
							s.ApplySettingsAccent()
						}
						return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X, Y: gtx.Dp(34)}}
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.accentApplyBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Apply")
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Density (Compact uses slim timer rows)")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				var row []layout.FlexChild
				for i, d := range densities {
					idx := i
					opt := d
					selected := settings.Density == opt.val
					row = append(row, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						bg, fg, bdr := pal.Elevated, pal.Text, pal.Border
						if selected {
							bg, fg, bdr = pal.Accent, pal.AccentFg, pal.Accent
						}
						return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return s.layoutPillButton(gtx, &s.densityClicks[idx], true, bg, fg, bdr, met, opt.label)
						})
					}))
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, row...)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Text Size")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				var row []layout.FlexChild
				for i, sc := range scales {
					idx := i
					opt := sc
					selected := settings.TextScale == opt
					row = append(row, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						bg, fg, bdr := pal.Elevated, pal.Text, pal.Border
						if selected {
							bg, fg, bdr = pal.Accent, pal.AccentFg, pal.Accent
						}
						return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return s.layoutPillButton(gtx, &s.scaleClicks[idx], true, bg, fg, bdr, met, string(opt))
						})
					}))
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, row...)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Clock Format")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				bg24, fg24, bdr24 := pal.Elevated, pal.Text, pal.Border
				bg12, fg12, bdr12 := pal.Elevated, pal.Text, pal.Border
				if settings.TimeFormat24h {
					bg24, fg24, bdr24 = pal.Accent, pal.AccentFg, pal.Accent
				} else {
					bg12, fg12, bdr12 = pal.Accent, pal.AccentFg, pal.Accent
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return s.layoutPillButton(gtx, &s.timeFormat24Click, true, bg24, fg24, bdr24, met, "24-hour")
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.timeFormat12Click, true, bg12, fg12, bdr12, met, "12-hour")
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Sound & Alert Volume (0-100%)")
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillTag(gtx, pal.Elevated, pal.Border, pal.Accent, met, fmt.Sprintf("%d%%", settings.Volume))
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				canDec := settings.Volume > 0
				canInc := settings.Volume < 100
				decBg, decFg := pal.Elevated, pal.Text
				if !canDec {
					decBg, decFg = pal.DisabledBg, pal.DisabledText
				}
				incBg, incFg := pal.Elevated, pal.Text
				if !canInc {
					incBg, incFg = pal.DisabledBg, pal.DisabledText
				}
				muteBg, muteFg, muteBdr := pal.Elevated, pal.Text, pal.Border
				if settings.Volume == 0 {
					muteBg, muteFg, muteBdr = pal.AccentSoft, pal.Accent, pal.Accent
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.volumeDecBtn, canDec, decBg, decFg, pal.Border, met, "-10")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if s.layoutEditorBox(gtx, pal, met, &s.volumeEditor, "70") {
							s.ApplySettingsVolume()
						}
						return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X, Y: gtx.Dp(34)}}
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.volumeIncBtn, canInc, incBg, incFg, pal.Border, met, "+10")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.volumeApplyBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Set")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.volumeMuteBtn, true, muteBg, muteFg, muteBdr, met, "Mute")
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				var row []layout.FlexChild
				for i, ch := range settingsSoundChoices {
					idx := i
					opt := ch
					active := normalizeTimerSoundID(s.settingsPreviewSoundID) == opt.id
					row = append(row, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						bg, fg, bdr := pal.Elevated, pal.TextMuted, pal.Border
						if active {
							bg, fg, bdr = pal.AccentSoft, pal.Accent, pal.Accent
						}
						return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return s.layoutFullPillButton(gtx, &s.settingsSoundClicks[idx], true, bg, fg, bdr, met, opt.name)
						})
					}))
				}
				row = append(row, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.settingsTestSoundBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Test")
				}))
				if snap.SoundPlaying {
					row = append(row,
						layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.layoutPillButton(gtx, &s.settingsStopSoundBtn, true, pal.Danger, nrgba(0xFF, 0xFF, 0xFF, 0xFF), color.NRGBA{}, met, "Stop")
						}),
					)
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, row...)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Timer Quick Presets (6 slots)")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 2, "Examples: 45s, 5m, 1h30m, 05:00, or whole minutes.")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				renderRow := func(gtx layout.Context, start int) layout.Dimensions {
					var row []layout.FlexChild
					for offset := 0; offset < 3; offset++ {
						idx := start + offset
						if offset > 0 {
							row = append(row, layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout))
						}
						row = append(row, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							if s.layoutEditorBox(gtx, pal, met, &s.settingsPresetEditors[idx], "5m") {
								s.SaveSettingsPresets()
							}
							return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X, Y: gtx.Dp(34)}}
						}))
					}
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, row...)
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return renderRow(gtx, 0) }),
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return renderRow(gtx, 3) }),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.settingsPresetSaveBtn, true, pal.Accent, pal.AccentFg, color.NRGBA{}, met, "Save Presets")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.settingsPresetDefaultBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Defaults")
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Item Limits (1-100)")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		}

		for i, lr := range limitRows {
			idx := i
			entry := lr
			kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				canDec := entry.value > 1
				canInc := entry.value < model.MaxConfigurableLimit
				decBg, decFg := pal.Elevated, pal.Text
				if !canDec {
					decBg, decFg = pal.DisabledBg, pal.DisabledText
				}
				incBg, incFg := pal.Elevated, pal.Text
				if !canInc {
					incBg, incFg = pal.DisabledBg, pal.DisabledText
				}
				return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return s.paintText(gtx, s.shaper.Regular, met.Body, pal.Text, text.Start, 1, entry.label)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.layoutPillButton(gtx, &s.limitDecClicks[idx], canDec, decBg, decFg, pal.Border, met, "-")
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							edGtx := gtx
							edGtx.Constraints.Min.X = gtx.Dp(48)
							edGtx.Constraints.Max.X = gtx.Dp(48)
							if s.layoutEditorBox(edGtx, pal, met, &s.limitEditors[idx], "10") {
								s.ApplySettingsLimits()
							}
							return layout.Dimensions{Size: image.Point{X: gtx.Dp(48), Y: gtx.Dp(34)}}
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.layoutPillButton(gtx, &s.limitIncClicks[idx], canInc, incBg, incFg, pal.Border, met, "+")
						}),
					)
				})
			}))
		}

		kids = append(kids,
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.limitApplyBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Apply Limits")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 2, "Lowering a limit keeps existing items; new adds wait until below limit.")
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Version & Updates")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				upd := s.UpdateStatus()
				cur := update.NormalizeVersion(s.version)
				if cur == "" {
					cur = s.version
				}
				statusText := fmt.Sprintf("Current version: v%s", cur)
				statusCol := pal.TextMuted
				if upd.Message != "" {
					statusText = upd.Message
					switch upd.Kind {
					case UpdateAvailable:
						statusCol = pal.Accent
					case UpdateError:
						statusCol = pal.Danger
					}
				}
				checking := upd.Kind == UpdateChecking
				btnLabel := "Check Now"
				btnBg, btnFg, btnBdr := pal.Elevated, pal.Text, pal.Border
				if checking {
					btnLabel = "Checking…"
					btnBg, btnFg = pal.DisabledBg, pal.DisabledText
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Regular, met.Caption, statusCol, text.Start, 2, statusText)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.settingsCheckUpdateBtn, !checking, btnBg, btnFg, btnBdr, met, btnLabel)
					}),
				)
			}),
		)

		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
}

func (s *Shell) layoutShortcutsOverlay(gtx layout.Context, pal Palette, met Metrics) layout.Dimensions {
	entries := ShortcutCatalog()
	return s.overlayList.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		kids := make([]layout.FlexChild, 0, len(entries)+2)
		for _, e := range entries {
			entry := e
			kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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
		kids = append(kids,
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 3,
					"Note: Use Cmd instead of Ctrl on macOS. Single-key shortcuts (Space, R, L, Del, Up/Down) are paused automatically while typing inside a text field.")
			}),
		)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
}

type infoSection struct {
	heading string
	body    string
}

func helpSections() []infoSection {
	return []infoSection{
		{
			heading: "Daemon & Window Lifecycle",
			body: "MAIClock keeps a lightweight scheduler daemon running in the background so timers, alarms, desktop notifications, and alert sounds continue when this window is closed.\n" +
				"Closing the window (Esc, Ctrl+Q/W, Cmd+Q/W on macOS, or window close) exits the Gio child process so GPU/window memory returns to baseline. Reopen anytime from the tray icon or `maiclock --show`. Use Ctrl+Shift+Q (Cmd+Shift+Q on macOS) or Tray -> Quit to stop the daemon cleanly.",
		},
		{
			heading: "Tabs & Configurable Limits",
			body: "Timer runs multiple concurrent countdowns with 6 editable presets and custom H:M:S entry (default limit 10).\n" +
				"Stopwatch tracks independent lap stopwatches (default limit 4).\n" +
				"Alarms schedule one-shot or weekly repeating alerts in 24h/12h format (default limit 20).\n" +
				"World searches embedded cities and IANA time zones with UTC/DST offsets (default limit 8). All four limits are configurable from 1 to 100 in Settings.",
		},
		{
			heading: "CLI Quick Reference",
			body: "maiclock --show | --hide | --status | --stop-sound | --quit\n" +
				"maiclock --start-timer 5m --label Tea\n" +
				"maiclock --no-tray --config-dir <path> --version",
		},
		{
			heading: "Platform Support & Limitations",
			body: "• Linux: Native Gio UI (Wayland/X11), D-Bus SNI tray, desktop notifications, and XDG autostart. GNOME Shell requires an AppIndicator extension for system tray icons.\n" +
				"• FreeBSD: Native Gio UI (Wayland/X11), D-Bus SNI tray, desktop notifications, and XDG autostart. PulseAudio, PipeWire, or ALSA-OSS plugin is recommended for alert audio.\n" +
				"• macOS: Native Gio UI (AppKit/Metal), Cocoa status-bar tray, desktop notifications, and per-user LaunchAgent autostart (~/Library/LaunchAgents/io.maiclock.app.plist).\n" +
				"• Windows: Native Gio UI, system tray, toast notifications, and HKCU Run autostart (`CGO_ENABLED=0`).",
		},
	}
}

func (s *Shell) layoutHelpOverlay(gtx layout.Context, pal Palette, met Metrics) layout.Dimensions {
	return s.layoutInfoSections(gtx, pal, met, helpSections())
}

func (s *Shell) layoutAboutOverlay(gtx layout.Context, pal Palette, met Metrics) layout.Dimensions {
	upd := s.UpdateStatus()
	cur := update.NormalizeVersion(s.version)
	if cur == "" {
		cur = s.version
	}

	sections := []infoSection{
		{
			heading: "Architecture & Privacy",
			body:    "Uses a single-timer deadline scheduler for timers and alarms, timestamp-based recovery across restarts, and atomic versioned JSON storage under os.UserConfigDir()/maiclock. Zero telemetry or tracking; the background daemon makes zero network requests, and the GUI only queries GitHub Releases to check for updates.",
		},
		{
			heading: "Embedded Assets & Tooling",
			body:    "UI typography uses an embedded Latin subset of Inter (SIL OFL 1.1). World clocks use Go stdlib time/tzdata plus an embedded city catalog loaded only while the GUI is open; alert clips are synthesized mono MP3 files decoded lazily on playback.",
		},
		{
			heading: "Platform Verification Status",
			body:    "Supports Linux (amd64/arm64/riscv64), FreeBSD (amd64/arm64), macOS (arm64/amd64), and Windows (amd64/arm64). Linux amd64 Wayland/XWayland is verified interactively; native builds and smoke tests run per platform in CI.",
		},
	}

	return s.overlayList.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		updateMsg := fmt.Sprintf("Current version: v%s", cur)
		updateCol := pal.TextMuted
		if upd.Message != "" {
			updateMsg = upd.Message
			switch upd.Kind {
			case UpdateAvailable:
				updateCol = pal.Accent
			case UpdateError:
				updateCol = pal.Danger
			}
		}
		checking := upd.Kind == UpdateChecking
		checkLabel := "Check Now"
		checkBg, checkFg, checkBdr := pal.Elevated, pal.Text, pal.Border
		if checking {
			checkLabel = "Checking…"
			checkBg, checkFg = pal.DisabledBg, pal.DisabledText
		}

		kids := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutLogo(gtx, unit.Dp(64), unit.Dp(14), pal.Border)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !s.hasLogo {
							return layout.Dimensions{}
						}
						return layout.Spacer{Width: unit.Dp(12)}.Layout(gtx)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return s.paintText(gtx, s.shaper.Bold, met.Title, pal.Text, text.Start, 1, "MAIClock")
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return s.paintText(gtx, s.shaper.Bold, met.Caption, pal.Accent, text.Start, 1, "Version "+s.version)
							}),
							layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 1, "Developed by Model AI")
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 1, "© Model AI. All Rights Reserved.")
							}),
						)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return drawHairline(gtx, pal.Border)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Software Updates")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Regular, met.Caption, updateCol, text.Start, 3, updateMsg)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				btns := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.checkUpdateBtn, !checking, checkBg, checkFg, checkBdr, met, checkLabel)
					}),
				}
				if upd.Kind == UpdateAvailable {
					dlLabel := "Download v" + upd.LatestVersion
					btns = append(btns,
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.layoutPillButton(gtx, &s.downloadUpdateBtn, true, pal.Accent, pal.AccentFg, pal.Accent, met, dlLabel)
						}),
					)
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, btns...)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Development & Links")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				details := fmt.Sprintf("Developer: Model AI\nWebsite: %s\nRepository: %s\nLicense: © Model AI. All Rights Reserved.",
					update.WebsiteURL, update.RepoURL)
				return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 6, details)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.websiteBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Website (modelai.website)")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.githubBtn, true, pal.Elevated, pal.Text, pal.Border, met, "GitHub Repository")
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return drawHairline(gtx, pal.Border)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 3,
					"A lightweight, RAM-first multi-timer desktop clock built with Go and pure Gio.")
			}),
		}

		for _, sec := range sections {
			entry := sec
			kids = append(kids,
				layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 2, entry.heading)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 12, entry.body)
				}),
			)
		}

		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
}

func (s *Shell) layoutInfoSections(gtx layout.Context, pal Palette, met Metrics, sections []infoSection) layout.Dimensions {
	return s.overlayList.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		kids := make([]layout.FlexChild, 0, len(sections)*3)
		for i, sec := range sections {
			entry := sec
			if i > 0 {
				kids = append(kids, layout.Rigid(layout.Spacer{Height: met.Gap}.Layout))
			}
			kids = append(kids,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 2, entry.heading)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 12, entry.body)
				}),
			)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
}
