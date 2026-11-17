package model

import (
	"regexp"
	"time"
)

type (
	Theme     string
	Density   string
	TextScale string
)

const (
	ThemeMidnight Theme = "midnight"
	ThemeOLED     Theme = "oled"
	ThemeLight    Theme = "light"
	ThemeGraphite Theme = "graphite"

	DensityCompact     Density = "compact"
	DensityComfortable Density = "comfortable"
	DensitySpacious    Density = "spacious"

	TextSmall  TextScale = "S"
	TextMedium TextScale = "M"
	TextLarge  TextScale = "L"
)

// NumPresets is the fixed number of timer presets.
const NumPresets = 6

// MaxConfigurableLimit is the upper bound for any user-set item limit.
const MaxConfigurableLimit = 100

// Default limits from the product plan.
const (
	DefaultMaxWorld     = 8
	DefaultMaxAlarms    = 20
	DefaultMaxStopwatch = 4
	DefaultMaxTimers    = 10
	DefaultAccent       = "#10B981" // emerald
	DefaultVolume       = 70
)

var accentRE = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

type Settings struct {
	Theme          Theme                     `json:"theme"`
	Accent         string                    `json:"accent"` // #RRGGBB
	Density        Density                   `json:"density"`
	TextScale      TextScale                 `json:"text_scale"`
	TimeFormat24h  bool                      `json:"time_format_24h"`
	MaxWorld       int                       `json:"max_world"`
	MaxAlarms      int                       `json:"max_alarms"`
	MaxStopwatches int                       `json:"max_stopwatches"`
	MaxTimers      int                       `json:"max_timers"`
	Presets        [NumPresets]time.Duration `json:"presets"` // nanoseconds
	Volume         int                       `json:"volume"`  // 0-100
	Autostart      bool                      `json:"autostart"`
}

// DefaultPresets are 1, 5, 10, 15, 30 and 60 minutes.
func DefaultPresets() [NumPresets]time.Duration {
	return [NumPresets]time.Duration{
		time.Minute, 5 * time.Minute, 10 * time.Minute,
		15 * time.Minute, 30 * time.Minute, time.Hour,
	}
}

func DefaultSettings() Settings {
	return Settings{
		Theme: ThemeMidnight, Accent: DefaultAccent, Density: DensityComfortable,
		TextScale: TextMedium, TimeFormat24h: true,
		MaxWorld: DefaultMaxWorld, MaxAlarms: DefaultMaxAlarms,
		MaxStopwatches: DefaultMaxStopwatch, MaxTimers: DefaultMaxTimers,
		Presets: DefaultPresets(), Volume: DefaultVolume,
	}
}

func (s Settings) Validate() error {
	switch s.Theme {
	case ThemeMidnight, ThemeOLED, ThemeLight, ThemeGraphite:
	default:
		return invalid("settings.theme: unknown %q", s.Theme)
	}
	switch s.Density {
	case DensityCompact, DensityComfortable, DensitySpacious:
	default:
		return invalid("settings.density: unknown %q", s.Density)
	}
	switch s.TextScale {
	case TextSmall, TextMedium, TextLarge:
	default:
		return invalid("settings.text_scale: unknown %q", s.TextScale)
	}
	if !accentRE.MatchString(s.Accent) {
		return invalid("settings.accent: %q is not #RRGGBB", s.Accent)
	}
	if s.Volume < 0 || s.Volume > 100 {
		return invalid("settings.volume: %d outside 0-100", s.Volume)
	}
	for name, v := range map[string]int{
		"max_world": s.MaxWorld, "max_alarms": s.MaxAlarms,
		"max_stopwatches": s.MaxStopwatches, "max_timers": s.MaxTimers,
	} {
		if v < 1 || v > MaxConfigurableLimit {
			return invalid("settings.%s: %d outside 1-%d", name, v, MaxConfigurableLimit)
		}
	}
	for i, p := range s.Presets {
		if p <= 0 || p > MaxTimerDuration {
			return invalid("settings.presets[%d]: %v outside (0, %v]", i, p, MaxTimerDuration)
		}
	}
	return nil
}
