package model

import "fmt"

// State is the complete persisted application data.
//
// Validate does not compare item counts to the limits: lowering a limit must
// never make existing user data unloadable. Limits are enforced when adding.
type State struct {
	Settings    Settings     `json:"settings"`
	Timers      []Timer      `json:"timers"`
	Stopwatches []Stopwatch  `json:"stopwatches"`
	Alarms      []Alarm      `json:"alarms"`
	World       []WorldClock `json:"world"`
}

// DefaultState returns empty collections with default settings.
func DefaultState() State {
	return State{
		Settings:    DefaultSettings(),
		Timers:      []Timer{},
		Stopwatches: []Stopwatch{},
		Alarms:      []Alarm{},
		World:       []WorldClock{},
	}
}

func (st State) Validate() error {
	if err := st.Settings.Validate(); err != nil {
		return err
	}
	ids := make([]string, 0, 16)
	for i, t := range st.Timers {
		if err := t.validate(fmt.Sprintf("timers[%d]", i)); err != nil {
			return err
		}
		ids = append(ids, t.ID)
	}
	if err := checkUniqueIDs("timers", ids); err != nil {
		return err
	}
	ids = ids[:0]
	for i, s := range st.Stopwatches {
		if err := s.validate(fmt.Sprintf("stopwatches[%d]", i)); err != nil {
			return err
		}
		ids = append(ids, s.ID)
	}
	if err := checkUniqueIDs("stopwatches", ids); err != nil {
		return err
	}
	ids = ids[:0]
	for i, a := range st.Alarms {
		if err := a.validate(fmt.Sprintf("alarms[%d]", i)); err != nil {
			return err
		}
		ids = append(ids, a.ID)
	}
	if err := checkUniqueIDs("alarms", ids); err != nil {
		return err
	}
	ids = ids[:0]
	for i, w := range st.World {
		if err := w.validate(fmt.Sprintf("world[%d]", i)); err != nil {
			return err
		}
		ids = append(ids, w.ID)
	}
	return checkUniqueIDs("world", ids)
}

func limitErr(kind string, n int) error {
	return fmt.Errorf("%w: %s limit is %d (change in Settings)", ErrLimit, kind, n)
}

// The Add methods validate the item and enforce the configured limit.
func (st *State) AddTimer(t Timer) error {
	if len(st.Timers) >= st.Settings.MaxTimers {
		return limitErr("timer", st.Settings.MaxTimers)
	}
	if err := t.Validate(); err != nil {
		return err
	}
	if st.hasTimer(t.ID) {
		return invalid("timer: duplicate id %q", t.ID)
	}
	st.Timers = append(st.Timers, t)
	return nil
}

func (st *State) AddStopwatch(s Stopwatch) error {
	if len(st.Stopwatches) >= st.Settings.MaxStopwatches {
		return limitErr("stopwatch", st.Settings.MaxStopwatches)
	}
	if err := s.Validate(); err != nil {
		return err
	}
	if st.hasStopwatch(s.ID) {
		return invalid("stopwatch: duplicate id %q", s.ID)
	}
	st.Stopwatches = append(st.Stopwatches, s)
	return nil
}

func (st *State) AddAlarm(a Alarm) error {
	if len(st.Alarms) >= st.Settings.MaxAlarms {
		return limitErr("alarm", st.Settings.MaxAlarms)
	}
	if err := a.Validate(); err != nil {
		return err
	}
	if st.hasAlarm(a.ID) {
		return invalid("alarm: duplicate id %q", a.ID)
	}
	st.Alarms = append(st.Alarms, a)
	return nil
}

func (st *State) AddWorldClock(w WorldClock) error {
	if len(st.World) >= st.Settings.MaxWorld {
		return limitErr("world clock", st.Settings.MaxWorld)
	}
	if err := w.Validate(); err != nil {
		return err
	}
	if st.hasWorld(w.ID) {
		return invalid("world clock: duplicate id %q", w.ID)
	}
	st.World = append(st.World, w)
	return nil
}

func (st *State) hasTimer(id string) bool {
	for _, x := range st.Timers {
		if x.ID == id {
			return true
		}
	}
	return false
}

func (st *State) hasStopwatch(id string) bool {
	for _, x := range st.Stopwatches {
		if x.ID == id {
			return true
		}
	}
	return false
}

func (st *State) hasAlarm(id string) bool {
	for _, x := range st.Alarms {
		if x.ID == id {
			return true
		}
	}
	return false
}

func (st *State) hasWorld(id string) bool {
	for _, x := range st.World {
		if x.ID == id {
			return true
		}
	}
	return false
}
