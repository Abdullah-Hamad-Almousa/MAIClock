package model

import (
	"fmt"
	"time"
)

// RunState is the lifecycle state of a timer or stopwatch.
type RunState string

const (
	StateIdle     RunState = "idle"
	StateRunning  RunState = "running"
	StatePaused   RunState = "paused"
	StateFinished RunState = "finished" // timers only
)

// MaxTimerDuration is the longest allowed timer.
const MaxTimerDuration = 99*time.Hour + 59*time.Minute + 59*time.Second

// MaxLaps bounds lap storage per stopwatch.
const MaxLaps = 1000

// Timer is a countdown. While running, EndAt (wall clock) is authoritative;
// while paused, Remaining is.
type Timer struct {
	ID        string        `json:"id"`
	Label     string        `json:"label"`
	Total     time.Duration `json:"total"` // nanoseconds
	State     RunState      `json:"state"`
	EndAt     time.Time     `json:"end_at,omitempty"`
	Remaining time.Duration `json:"remaining,omitempty"` // nanoseconds
	SoundID   string        `json:"sound_id,omitempty"`
}

// NewTimer returns a validated idle timer with a fresh ID.
func NewTimer(label string, total time.Duration) (Timer, error) {
	t := Timer{ID: NewID(), Label: label, Total: total, State: StateIdle, Remaining: total}
	return t, t.Validate()
}

func (t Timer) Validate() error { return t.validate("timer") }

func (t Timer) validate(f string) error {
	if err := validateID(f, t.ID); err != nil {
		return err
	}
	if err := validateText(f+".label", t.Label, maxLabelRunes, false); err != nil {
		return err
	}
	if err := validateSoundID(f+".sound_id", t.SoundID); err != nil {
		return err
	}
	if t.Total <= 0 || t.Total > MaxTimerDuration {
		return invalid("%s.total: %v outside (0, %v]", f, t.Total, MaxTimerDuration)
	}
	if t.Remaining < 0 || t.Remaining > t.Total {
		return invalid("%s.remaining: %v outside [0, total]", f, t.Remaining)
	}
	switch t.State {
	case StateIdle, StateFinished:
	case StateRunning:
		if t.EndAt.IsZero() {
			return invalid("%s: running timer needs end_at", f)
		}
	case StatePaused:
	default:
		return invalid("%s.state: unknown state %q", f, t.State)
	}
	return nil
}

// Stopwatch counts up; Laps hold cumulative elapsed time at each lap.
type Stopwatch struct {
	ID        string          `json:"id"`
	Label     string          `json:"label"`
	State     RunState        `json:"state"`
	StartedAt time.Time       `json:"started_at,omitempty"`
	Accum     time.Duration   `json:"accum"`          // nanoseconds accumulated before StartedAt
	Laps      []time.Duration `json:"laps,omitempty"` // cumulative elapsed, non-decreasing
}

func NewStopwatch(label string) (Stopwatch, error) {
	s := Stopwatch{ID: NewID(), Label: label, State: StateIdle}
	return s, s.Validate()
}

func (s Stopwatch) Validate() error { return s.validate("stopwatch") }

func (s Stopwatch) validate(f string) error {
	if err := validateID(f, s.ID); err != nil {
		return err
	}
	if err := validateText(f+".label", s.Label, maxLabelRunes, false); err != nil {
		return err
	}
	switch s.State {
	case StateIdle, StatePaused:
	case StateRunning:
		if s.StartedAt.IsZero() {
			return invalid("%s: running stopwatch needs started_at", f)
		}
	default:
		return invalid("%s.state: unknown state %q", f, s.State)
	}
	if s.Accum < 0 {
		return invalid("%s.accum: negative", f)
	}
	if len(s.Laps) > MaxLaps {
		return invalid("%s.laps: more than %d", f, MaxLaps)
	}
	var prev time.Duration
	for i, l := range s.Laps {
		if l < prev {
			return invalid("%s.laps[%d]: %v is negative or decreasing", f, i, l)
		}
		prev = l
	}
	return nil
}

// Days is a weekday bitmask: bit n is time.Weekday(n) (Sunday=0).
// Zero means a one-shot alarm for the next occurrence.
type Days uint8

const (
	AllDays  Days = 0x7f
	Weekdays Days = 1<<time.Monday | 1<<time.Tuesday | 1<<time.Wednesday | 1<<time.Thursday | 1<<time.Friday
)

func (d Days) Has(w time.Weekday) bool { return d&(1<<uint(w)) != 0 }

type Alarm struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Hour    int    `json:"hour"`
	Minute  int    `json:"minute"`
	Days    Days   `json:"days"`
	Enabled bool   `json:"enabled"`
	SoundID string `json:"sound_id,omitempty"`
}

func NewAlarm(label string, hour, minute int, days Days) (Alarm, error) {
	a := Alarm{ID: NewID(), Label: label, Hour: hour, Minute: minute, Days: days, Enabled: true}
	return a, a.Validate()
}

func (a Alarm) Validate() error { return a.validate("alarm") }

func (a Alarm) validate(f string) error {
	if err := validateID(f, a.ID); err != nil {
		return err
	}
	if err := validateText(f+".label", a.Label, maxLabelRunes, false); err != nil {
		return err
	}
	if err := validateSoundID(f+".sound_id", a.SoundID); err != nil {
		return err
	}
	if a.Hour < 0 || a.Hour > 23 {
		return invalid("%s.hour: %d outside 0-23", f, a.Hour)
	}
	if a.Minute < 0 || a.Minute > 59 {
		return invalid("%s.minute: %d outside 0-59", f, a.Minute)
	}
	if a.Days&^AllDays != 0 {
		return invalid("%s.days: unknown bits %#x", f, uint8(a.Days))
	}
	return nil
}

type WorldClock struct {
	ID      string `json:"id"`
	City    string `json:"city"`
	Country string `json:"country,omitempty"`
	TZ      string `json:"tz"` // IANA name, e.g. "Europe/Istanbul"
}

func NewWorldClock(city, country, tz string) (WorldClock, error) {
	w := WorldClock{ID: NewID(), City: city, Country: country, TZ: tz}
	return w, w.Validate()
}

func (w WorldClock) Validate() error { return w.validate("world") }

func (w WorldClock) validate(f string) error {
	if err := validateID(f, w.ID); err != nil {
		return err
	}
	if err := validateText(f+".city", w.City, maxLabelRunes, true); err != nil {
		return err
	}
	if err := validateText(f+".country", w.Country, maxLabelRunes, false); err != nil {
		return err
	}
	if w.TZ == "" || w.TZ == "Local" {
		return invalid("%s.tz: must be an explicit IANA name", f)
	}
	if _, err := time.LoadLocation(w.TZ); err != nil {
		return invalid("%s.tz: %v", f, err)
	}
	return nil
}

// Location resolves the time zone; call only on validated clocks.
func (w WorldClock) Location() (*time.Location, error) {
	loc, err := time.LoadLocation(w.TZ)
	if err != nil {
		return nil, fmt.Errorf("world clock %q: %w", w.ID, err)
	}
	return loc, nil
}
