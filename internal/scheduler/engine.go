// Package scheduler drives timer and alarm deadlines from wall-clock
// timestamps using one goroutine and one time.Timer (no per-item polling).
//
// It has two layers:
//
//   - Engine: a pure, goroutine-free state machine. Every method takes "now"
//     explicitly, so behaviour is fully deterministic and testable.
//   - Scheduler: owns an Engine, sleeps until the single earliest deadline,
//     and delivers Events on a channel.
//
// # Time model
//
// All deadlines are absolute wall-clock instants (monotonic readings are
// stripped with Round(0)). This is deliberate: Go's monotonic clock does not
// advance during system suspend on every OS, and persisted deadlines have no
// monotonic reading anyway. Consequence: if the user steps the system clock
// forward, timers expire early by that amount; backward, they expire later.
// This matches "ends at 10:30" semantics and is the only behaviour that is
// consistent across restarts.
//
// # Alarm ambiguity (cannot be removed, only specified)
//
//  1. Nonexistent local time (DST spring-forward gap, e.g. 02:30 on the day
//     clocks jump 02:00→03:00): the alarm fires at the shifted time, i.e.
//     pre-transition offset applied (03:30 local). It fires once that day.
//  2. Repeated local time (DST fall-back fold, e.g. 01:30 occurs twice):
//     the alarm fires at the FIRST occurrence only, never twice.
//  3. Skipped whole calendar days (e.g. Samoa, Dec 2011) follow rule 1 and
//     still fire once.
//  4. Downtime: the persisted model stores no "last fired" time, so after a
//     restart the engine cannot know what was missed unless the caller
//     supplies the last instant the app was alive (armedFrom in SetAlarm).
//     Without it, alarms are armed from "now" and anything that elapsed while
//     the app was not running is NOT reported. With it, the earliest missed
//     occurrence per alarm is reported once: as AlarmFired if no later than
//     the catch-up window, otherwise as AlarmMissed (no sound intended).
//     A one-shot alarm that is missed is disabled, never re-armed for
//     tomorrow.
//  5. Time zone / system zone changes are not observable by the engine; call
//     Resync with the new location so alarms keep meaning "07:00 local".
//     time.Local itself is fixed at process start by Go.
//  6. An alarm fires at second 0 of its minute. A slow host can deliver it
//     late; Event.Late reports by how much.
//  7. Alarms edited to a time earlier than "now" today roll to the next
//     matching day; there is no "fire immediately".
package scheduler

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"maiclock/internal/model"
)

var (
	ErrNotFound  = errors.New("scheduler: not found")
	ErrState     = errors.New("scheduler: invalid state for operation")
	ErrDuplicate = errors.New("scheduler: duplicate id")
)

// DefaultCatchUpWindow is how late an alarm may be delivered and still count
// as fired (instead of missed).
const DefaultCatchUpWindow = 15 * time.Minute

// Kind identifies an Event.
type Kind string

const (
	TimerFinished Kind = "timer_finished"
	AlarmFired    Kind = "alarm_fired"
	AlarmMissed   Kind = "alarm_missed" // too late to ring; surface as a notice only
)

// Event reports a deadline that has elapsed.
type Event struct {
	Kind      Kind
	ID        string
	Scheduled time.Time // the deadline that elapsed
	Fired     time.Time // "now" when it was processed
}

// Late is how long after its deadline the event was processed.
func (e Event) Late() time.Duration { return e.Fired.Sub(e.Scheduled) }

type alarmEntry struct {
	model.Alarm
	next time.Time // zero when disabled
}

// Engine is the deterministic core. Not safe for concurrent use.
type Engine struct {
	loc    *time.Location
	window time.Duration
	timers []model.Timer
	alarms []alarmEntry
}

// NewEngine returns an Engine. A nil loc means time.Local; a non-positive
// window means DefaultCatchUpWindow.
func NewEngine(loc *time.Location, catchUp time.Duration) *Engine {
	if loc == nil {
		loc = time.Local
	}
	if catchUp <= 0 {
		catchUp = DefaultCatchUpWindow
	}
	return &Engine{loc: loc, window: catchUp}
}

func wall(t time.Time) time.Time { return t.Round(0) }

// ---- timers ----

func (e *Engine) timerIdx(id string) int {
	for i := range e.timers {
		if e.timers[i].ID == id {
			return i
		}
	}
	return -1
}

// AddTimer registers a validated timer. A running timer keeps its EndAt, so
// one that elapsed during downtime finishes on the next Advance.
func (e *Engine) AddTimer(t model.Timer) error {
	if err := t.Validate(); err != nil {
		return err
	}
	if e.timerIdx(t.ID) >= 0 {
		return fmt.Errorf("%w: timer %q", ErrDuplicate, t.ID)
	}
	t.EndAt = wall(t.EndAt)
	e.timers = append(e.timers, t)
	return nil
}

func (e *Engine) RemoveTimer(id string) bool {
	i := e.timerIdx(id)
	if i < 0 {
		return false
	}
	e.timers = append(e.timers[:i], e.timers[i+1:]...)
	return true
}

// UpdateTimer validates and replaces an existing timer in place.
func (e *Engine) UpdateTimer(t model.Timer) error {
	if err := t.Validate(); err != nil {
		return err
	}
	i := e.timerIdx(t.ID)
	if i < 0 {
		return fmt.Errorf("%w: timer %q", ErrNotFound, t.ID)
	}
	t.EndAt = wall(t.EndAt)
	e.timers[i] = t
	return nil
}

// Timers returns a copy in insertion order.
func (e *Engine) Timers() []model.Timer { return append([]model.Timer(nil), e.timers...) }

// Timer returns a copy of one timer.
func (e *Engine) Timer(id string) (model.Timer, bool) {
	if i := e.timerIdx(id); i >= 0 {
		return e.timers[i], true
	}
	return model.Timer{}, false
}

// TimerRemaining reports the time left at now.
func TimerRemaining(t model.Timer, now time.Time) time.Duration {
	switch t.State {
	case model.StateRunning:
		if r := t.EndAt.Sub(now); r > 0 {
			return r
		}
		return 0
	case model.StateFinished:
		return 0
	default:
		return t.Remaining
	}
}

func (e *Engine) timerFor(id string, ok ...model.RunState) (*model.Timer, error) {
	i := e.timerIdx(id)
	if i < 0 {
		return nil, fmt.Errorf("%w: timer %q", ErrNotFound, id)
	}
	t := &e.timers[i]
	for _, s := range ok {
		if t.State == s {
			return t, nil
		}
	}
	return nil, fmt.Errorf("%w: timer is %s", ErrState, t.State)
}

// StartTimer starts an idle or finished timer from its full duration.
func (e *Engine) StartTimer(id string, now time.Time) error {
	t, err := e.timerFor(id, model.StateIdle, model.StateFinished)
	if err != nil {
		return err
	}
	t.State, t.Remaining, t.EndAt = model.StateRunning, t.Total, wall(now).Add(t.Total)
	return nil
}

// PauseTimer freezes a running timer, storing what is left.
func (e *Engine) PauseTimer(id string, now time.Time) error {
	t, err := e.timerFor(id, model.StateRunning)
	if err != nil {
		return err
	}
	t.Remaining = TimerRemaining(*t, now)
	t.State, t.EndAt = model.StatePaused, time.Time{}
	return nil
}

// ResumeTimer continues a paused timer.
func (e *Engine) ResumeTimer(id string, now time.Time) error {
	t, err := e.timerFor(id, model.StatePaused)
	if err != nil {
		return err
	}
	t.State, t.EndAt = model.StateRunning, wall(now).Add(t.Remaining)
	return nil
}

// ResetTimer returns any timer to idle with its full duration.
func (e *Engine) ResetTimer(id string) error {
	t, err := e.timerFor(id, model.StateIdle, model.StateRunning, model.StatePaused, model.StateFinished)
	if err != nil {
		return err
	}
	t.State, t.Remaining, t.EndAt = model.StateIdle, t.Total, time.Time{}
	return nil
}

// RestartTimer immediately starts any timer from its full Total duration.
func (e *Engine) RestartTimer(id string, now time.Time) error {
	t, err := e.timerFor(id, model.StateIdle, model.StateRunning, model.StatePaused, model.StateFinished)
	if err != nil {
		return err
	}
	t.State, t.Remaining, t.EndAt = model.StateRunning, t.Total, wall(now).Add(t.Total)
	return nil
}

// ---- alarms ----

func (e *Engine) alarmIdx(id string) int {
	for i := range e.alarms {
		if e.alarms[i].ID == id {
			return i
		}
	}
	return -1
}

// SetAlarm adds or replaces an alarm. If enabled, its next occurrence is the
// first one strictly after armedFrom: pass "now" for a live edit, or the last
// time the app was known alive when restoring after a restart (see package
// doc, point 4).
func (e *Engine) SetAlarm(a model.Alarm, armedFrom time.Time) error {
	if err := a.Validate(); err != nil {
		return err
	}
	ent := alarmEntry{Alarm: a}
	if a.Enabled {
		ent.next = nextOccurrence(a.Hour, a.Minute, a.Days, wall(armedFrom), e.loc)
	}
	if i := e.alarmIdx(a.ID); i >= 0 {
		e.alarms[i] = ent
	} else {
		e.alarms = append(e.alarms, ent)
	}
	return nil
}

func (e *Engine) RemoveAlarm(id string) bool {
	i := e.alarmIdx(id)
	if i < 0 {
		return false
	}
	e.alarms = append(e.alarms[:i], e.alarms[i+1:]...)
	return true
}

// Alarms returns a copy of the alarm models in insertion order.
func (e *Engine) Alarms() []model.Alarm {
	out := make([]model.Alarm, len(e.alarms))
	for i := range e.alarms {
		out[i] = e.alarms[i].Alarm
	}
	return out
}

// NextAlarm returns the next occurrence of an enabled alarm.
func (e *Engine) NextAlarm(id string) (time.Time, bool) {
	if i := e.alarmIdx(id); i >= 0 && !e.alarms[i].next.IsZero() {
		return e.alarms[i].next, true
	}
	return time.Time{}, false
}

// Resync re-evaluates alarms after a time-zone or clock change. A non-nil loc
// replaces the engine's location. Call Advance(now) first (Scheduler.Resync
// does) so due alarms are not skipped.
func (e *Engine) Resync(now time.Time, loc *time.Location) {
	if loc != nil {
		e.loc = loc
	}
	for i := range e.alarms {
		a := &e.alarms[i]
		if a.Enabled {
			a.next = nextOccurrence(a.Hour, a.Minute, a.Days, wall(now), e.loc)
		}
	}
}

// ---- driving ----

// Next returns the earliest pending deadline across timers and alarms.
func (e *Engine) Next() (time.Time, bool) {
	var best time.Time
	ok := false
	consider := func(t time.Time) {
		if !ok || t.Before(best) {
			best, ok = t, true
		}
	}
	for i := range e.timers {
		if e.timers[i].State == model.StateRunning {
			consider(e.timers[i].EndAt)
		}
	}
	for i := range e.alarms {
		if !e.alarms[i].next.IsZero() {
			consider(e.alarms[i].next)
		}
	}
	return best, ok
}

// Advance processes every deadline at or before now and returns the events,
// ordered by scheduled time then ID. It updates the models: finished timers
// become StateFinished; one-shot alarms are disabled; recurring alarms move
// to their next occurrence after now (a long suspend yields one event, not a
// burst).
func (e *Engine) Advance(now time.Time) []Event {
	now = wall(now)
	var evs []Event
	for i := range e.timers {
		t := &e.timers[i]
		if t.State == model.StateRunning && !t.EndAt.After(now) {
			evs = append(evs, Event{TimerFinished, t.ID, t.EndAt, now})
			t.State, t.Remaining = model.StateFinished, 0
		}
	}
	for i := range e.alarms {
		a := &e.alarms[i]
		if a.next.IsZero() || a.next.After(now) {
			continue
		}
		kind := AlarmFired
		if now.Sub(a.next) > e.window {
			kind = AlarmMissed
		}
		evs = append(evs, Event{kind, a.ID, a.next, now})
		if a.Days == 0 {
			a.Enabled, a.next = false, time.Time{}
		} else {
			a.next = nextOccurrence(a.Hour, a.Minute, a.Days, now, e.loc)
		}
	}
	sort.SliceStable(evs, func(i, j int) bool {
		if !evs[i].Scheduled.Equal(evs[j].Scheduled) {
			return evs[i].Scheduled.Before(evs[j].Scheduled)
		}
		return evs[i].ID < evs[j].ID
	})
	return evs
}

// ---- local-time resolution ----

// nextOccurrence returns the first instant strictly after "after" at which
// the local wall clock in loc reads hour:minute on an allowed weekday
// (days==0 allows any day). Gap and fold handling: see package doc.
func nextOccurrence(hour, minute int, days model.Days, after time.Time, loc *time.Location) time.Time {
	y, m, d := after.In(loc).Date()
	for off := -1; off <= 8; off++ {
		cd := time.Date(y, m, d+off, 0, 0, 0, 0, time.UTC) // civil date, no zone rules
		if days != 0 && !days.Has(cd.Weekday()) {
			continue
		}
		if inst := resolveLocal(cd.Year(), cd.Month(), cd.Day(), hour, minute, loc); inst.After(after) {
			return inst
		}
	}
	return time.Time{} // unreachable for validated alarms
}

// resolveLocal maps a civil date/time to one deterministic instant, instead
// of relying on time.Date, whose choice in a gap or fold is unspecified.
func resolveLocal(y int, mo time.Month, d, h, mi int, loc *time.Location) time.Time {
	w := time.Date(y, mo, d, h, mi, 0, 0, time.UTC) // wall reading as if UTC
	_, before := w.Add(-24 * time.Hour).In(loc).Zone()
	_, after := w.Add(24 * time.Hour).In(loc).Zone()
	offs := []int{before}
	if after != before {
		offs = append(offs, after)
	}
	var valid []time.Time
	for _, o := range offs {
		inst := w.Add(-time.Duration(o) * time.Second)
		ly, lm, ld := inst.In(loc).Date()
		lh, lmi, _ := inst.In(loc).Clock()
		if ly == y && lm == mo && ld == d && lh == h && lmi == mi {
			valid = append(valid, inst)
		}
	}
	switch len(valid) {
	case 0: // gap: apply the pre-transition offset (shift forward)
		return w.Add(-time.Duration(before) * time.Second).In(loc)
	case 1:
		return valid[0].In(loc)
	default: // fold: first occurrence
		if valid[1].Before(valid[0]) {
			valid[0] = valid[1]
		}
		return valid[0].In(loc)
	}
}
