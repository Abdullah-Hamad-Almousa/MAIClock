package model

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDefaultSettings(t *testing.T) {
	s := DefaultSettings()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{1, 5, 10, 15, 30, 60}
	if len(s.Presets) != 6 {
		t.Fatalf("presets = %d", len(s.Presets))
	}
	for i, m := range want {
		if s.Presets[i] != m*time.Minute {
			t.Errorf("preset %d = %v", i, s.Presets[i])
		}
	}
	if s.MaxWorld != 8 || s.MaxAlarms != 20 || s.MaxStopwatches != 4 || s.MaxTimers != 10 {
		t.Errorf("limits = %+v", s)
	}
	if err := DefaultState().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsValidation(t *testing.T) {
	tests := map[string]func(*Settings){
		"theme":    func(s *Settings) { s.Theme = "neon" },
		"density":  func(s *Settings) { s.Density = "" },
		"scale":    func(s *Settings) { s.TextScale = "XL" },
		"accent":   func(s *Settings) { s.Accent = "green" },
		"volume":   func(s *Settings) { s.Volume = 101 },
		"limit0":   func(s *Settings) { s.MaxTimers = 0 },
		"limitbig": func(s *Settings) { s.MaxWorld = MaxConfigurableLimit + 1 },
		"preset0":  func(s *Settings) { s.Presets[3] = 0 },
		"presetHi": func(s *Settings) { s.Presets[0] = MaxTimerDuration + 1 },
	}
	for name, mut := range tests {
		t.Run(name, func(t *testing.T) {
			s := DefaultSettings()
			mut(&s)
			if err := s.Validate(); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestTimerValidation(t *testing.T) {
	if _, err := NewTimer("tea", 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	good := Timer{ID: "a", Total: time.Minute, State: StateIdle, Remaining: time.Minute}
	bad := map[string]func(*Timer){
		"zero total":     func(x *Timer) { x.Total = 0 },
		"too long":       func(x *Timer) { x.Total = MaxTimerDuration + 1 },
		"neg remaining":  func(x *Timer) { x.Remaining = -1 },
		"rem > total":    func(x *Timer) { x.Remaining = 2 * time.Minute },
		"bad state":      func(x *Timer) { x.State = "weird" },
		"running no end": func(x *Timer) { x.State = StateRunning },
		"empty id":       func(x *Timer) { x.ID = "" },
		"bad id":         func(x *Timer) { x.ID = "a/b" },
		"control label":  func(x *Timer) { x.Label = "a\nb" },
		"long label":     func(x *Timer) { x.Label = strings.Repeat("x", 65) },
		"bad sound":      func(x *Timer) { x.SoundID = "Bad Sound" },
	}
	for name, mut := range bad {
		t.Run(name, func(t *testing.T) {
			x := good
			mut(&x)
			if err := x.Validate(); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	x := good
	x.State, x.EndAt = StateRunning, time.Now().Add(time.Minute)
	if err := x.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestStopwatchValidation(t *testing.T) {
	if _, err := NewStopwatch("run"); err != nil {
		t.Fatal(err)
	}
	cases := map[string]Stopwatch{
		"running no start": {ID: "s", State: StateRunning},
		"neg accum":        {ID: "s", State: StateIdle, Accum: -1},
		"decreasing laps":  {ID: "s", State: StatePaused, Laps: []time.Duration{5, 3}},
		"finished":         {ID: "s", State: StateFinished},
		"too many laps":    {ID: "s", State: StateIdle, Laps: make([]time.Duration, MaxLaps+1)},
	}
	for name, s := range cases {
		if err := s.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestAlarmValidation(t *testing.T) {
	if _, err := NewAlarm("wake", 7, 30, Weekdays); err != nil {
		t.Fatal(err)
	}
	if !Weekdays.Has(time.Monday) || Weekdays.Has(time.Sunday) {
		t.Error("Weekdays mask wrong")
	}
	for name, a := range map[string]Alarm{
		"hour":   {ID: "a", Hour: 24},
		"minute": {ID: "a", Minute: 60},
		"neg":    {ID: "a", Hour: -1},
		"days":   {ID: "a", Days: 0x80},
	} {
		if err := a.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestWorldClockValidation(t *testing.T) {
	w, err := NewWorldClock("Istanbul", "Türkiye", "Europe/Istanbul")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Location(); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]WorldClock{
		"no city": {ID: "w", TZ: "UTC"},
		"no tz":   {ID: "w", City: "X"},
		"local":   {ID: "w", City: "X", TZ: "Local"},
		"unknown": {ID: "w", City: "X", TZ: "Mars/Olympus"},
	} {
		if err := c.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestStateLimitsAndDuplicates(t *testing.T) {
	st := DefaultState()
	st.Settings.MaxTimers = 2
	for i := 0; i < 2; i++ {
		tm, _ := NewTimer("", time.Minute)
		if err := st.AddTimer(tm); err != nil {
			t.Fatal(err)
		}
	}
	tm, _ := NewTimer("", time.Minute)
	if err := st.AddTimer(tm); !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "2") {
		t.Fatalf("err = %v", err)
	}
	if len(st.Timers) != 2 {
		t.Fatal("limit exceeded")
	}
	// Lowering a limit below the current count keeps data valid.
	st.Settings.MaxTimers = 1
	if err := st.Validate(); err != nil {
		t.Fatalf("lowered limit must not invalidate data: %v", err)
	}
	st.Settings.MaxTimers = 5
	if err := st.AddTimer(st.Timers[0]); !errors.Is(err, ErrInvalid) {
		t.Fatalf("dup add err = %v", err)
	}
	st.Timers = append(st.Timers, st.Timers[0])
	if err := st.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("dup validate err = %v", err)
	}
}

func TestAddLimitsPerKind(t *testing.T) {
	st := DefaultState()
	st.Settings.MaxStopwatches, st.Settings.MaxAlarms, st.Settings.MaxWorld = 1, 1, 1
	s1, _ := NewStopwatch("")
	s2, _ := NewStopwatch("")
	a1, _ := NewAlarm("", 1, 1, 0)
	a2, _ := NewAlarm("", 2, 2, 0)
	w1, _ := NewWorldClock("A", "", "UTC")
	w2, _ := NewWorldClock("B", "", "Asia/Tokyo")
	for _, err := range []error{st.AddStopwatch(s1), st.AddAlarm(a1), st.AddWorldClock(w1)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, err := range []error{st.AddStopwatch(s2), st.AddAlarm(a2), st.AddWorldClock(w2)} {
		if !errors.Is(err, ErrLimit) {
			t.Fatalf("err = %v", err)
		}
	}
}

func TestNewIDUnique(t *testing.T) {
	a, b := NewID(), NewID()
	if a == b || len(a) != 32 || validateID("x", a) != nil {
		t.Fatalf("ids %q %q", a, b)
	}
}
