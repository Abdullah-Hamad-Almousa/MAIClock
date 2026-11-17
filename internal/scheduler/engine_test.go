package scheduler

import (
	"errors"
	"testing"
	"time"

	"maiclock/internal/model"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func ny(t *testing.T) *time.Location { return mustLoc(t, "America/New_York") }

func timer(t *testing.T, id string, d time.Duration) model.Timer {
	t.Helper()
	tm, err := model.NewTimer(id, d)
	if err != nil {
		t.Fatal(err)
	}
	tm.ID = id
	return tm
}

func alarm(t *testing.T, id string, h, m int, days model.Days) model.Alarm {
	t.Helper()
	a, err := model.NewAlarm(id, h, m, days)
	if err != nil {
		t.Fatal(err)
	}
	a.ID = id
	return a
}

func at(loc *time.Location, y int, mo time.Month, d, h, mi, s int) time.Time {
	return time.Date(y, mo, d, h, mi, s, 0, loc)
}

func ids(evs []Event) []string {
	var o []string
	for _, e := range evs {
		o = append(o, e.ID)
	}
	return o
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestConcurrentDeadlines(t *testing.T) {
	e := NewEngine(time.UTC, 0)
	base := at(time.UTC, 2026, 1, 1, 12, 0, 0)
	for _, c := range []struct {
		id string
		d  time.Duration
	}{{"c", 30 * time.Second}, {"a", 10 * time.Second}, {"b", 10 * time.Second}, {"d", time.Minute}} {
		if err := e.AddTimer(timer(t, c.id, c.d)); err != nil {
			t.Fatal(err)
		}
		if err := e.StartTimer(c.id, base); err != nil {
			t.Fatal(err)
		}
	}
	if n, ok := e.Next(); !ok || !n.Equal(base.Add(10*time.Second)) {
		t.Fatalf("Next = %v %v", n, ok)
	}
	if evs := e.Advance(base.Add(9999 * time.Millisecond)); len(evs) != 0 {
		t.Fatalf("early events: %v", evs)
	}
	// Two share a deadline: ordered by ID. Third elapses in the same batch.
	evs := e.Advance(base.Add(30 * time.Second))
	if !eq(ids(evs), []string{"a", "b", "c"}) {
		t.Fatalf("order = %v", ids(evs))
	}
	if evs[0].Late() != 20*time.Second {
		t.Fatalf("late = %v", evs[0].Late())
	}
	if n, _ := e.Next(); !n.Equal(base.Add(time.Minute)) {
		t.Fatalf("Next after = %v", n)
	}
	if evs := e.Advance(base.Add(30 * time.Second)); len(evs) != 0 {
		t.Fatal("event delivered twice")
	}
	tm, _ := e.Timer("a")
	if tm.State != model.StateFinished || tm.Validate() != nil {
		t.Fatalf("bad finished timer: %+v", tm)
	}
}

func TestPauseResume(t *testing.T) {
	e := NewEngine(time.UTC, 0)
	base := at(time.UTC, 2026, 1, 1, 12, 0, 0)
	_ = e.AddTimer(timer(t, "t", time.Minute))
	if err := e.PauseTimer("t", base); !errors.Is(err, ErrState) {
		t.Fatalf("pause idle: %v", err)
	}
	_ = e.StartTimer("t", base)
	if err := e.StartTimer("t", base); !errors.Is(err, ErrState) {
		t.Fatalf("double start: %v", err)
	}
	if err := e.PauseTimer("t", base.Add(20*time.Second)); err != nil {
		t.Fatal(err)
	}
	tm, _ := e.Timer("t")
	if tm.Remaining != 40*time.Second || tm.State != model.StatePaused || tm.Validate() != nil {
		t.Fatalf("paused: %+v", tm)
	}
	if _, ok := e.Next(); ok {
		t.Fatal("paused timer must have no deadline")
	}
	// Long pause does not consume time.
	if evs := e.Advance(base.Add(time.Hour)); len(evs) != 0 {
		t.Fatal("paused timer fired")
	}
	_ = e.ResumeTimer("t", base.Add(time.Hour))
	if n, _ := e.Next(); !n.Equal(base.Add(time.Hour + 40*time.Second)) {
		t.Fatalf("deadline = %v", n)
	}
	if got := TimerRemaining(mustTimer(e, "t"), base.Add(time.Hour+10*time.Second)); got != 30*time.Second {
		t.Fatalf("remaining = %v", got)
	}
	if err := e.ResetTimer("t"); err != nil {
		t.Fatal(err)
	}
	if tm := mustTimer(e, "t"); tm.State != model.StateIdle || tm.Remaining != time.Minute || !tm.EndAt.IsZero() {
		t.Fatalf("reset: %+v", tm)
	}
	// Pausing exactly at/after expiry clamps to zero rather than going negative.
	_ = e.StartTimer("t", base)
	_ = e.PauseTimer("t", base.Add(2*time.Minute))
	if tm := mustTimer(e, "t"); tm.Remaining != 0 || tm.Validate() != nil {
		t.Fatalf("clamp: %+v", tm)
	}
	// Restart after finish.
	_ = e.ResetTimer("t")
	_ = e.StartTimer("t", base)
	e.Advance(base.Add(time.Minute))
	if err := e.StartTimer("t", base.Add(time.Minute)); err != nil {
		t.Fatalf("restart finished: %v", err)
	}
	if err := e.ResumeTimer("nope", base); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if err := e.AddTimer(timer(t, "t", time.Second)); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("dup: %v", err)
	}
}

func mustTimer(e *Engine, id string) model.Timer { t, _ := e.Timer(id); return t }

func TestRecurringAlarmSkipsWeekend(t *testing.T) {
	loc := time.UTC
	e := NewEngine(loc, 0)
	// 2026-01-02 is a Friday.
	a := alarm(t, "w", 7, 0, model.Weekdays)
	if err := e.SetAlarm(a, at(loc, 2026, 1, 2, 6, 0, 0)); err != nil {
		t.Fatal(err)
	}
	want := []time.Time{
		at(loc, 2026, 1, 2, 7, 0, 0), // Fri
		at(loc, 2026, 1, 5, 7, 0, 0), // Mon
		at(loc, 2026, 1, 6, 7, 0, 0), // Tue
	}
	for i, w := range want {
		n, ok := e.Next()
		if !ok || !n.Equal(w) {
			t.Fatalf("#%d next = %v, want %v", i, n, w)
		}
		evs := e.Advance(w)
		if len(evs) != 1 || evs[0].Kind != AlarmFired || evs[0].Late() != 0 {
			t.Fatalf("#%d events %+v", i, evs)
		}
	}
	// Strictly after: arming exactly at the alarm minute does not fire it now.
	_ = e.SetAlarm(a, at(loc, 2026, 1, 7, 7, 0, 0))
	if n, _ := e.NextAlarm("w"); !n.Equal(at(loc, 2026, 1, 8, 7, 0, 0)) {
		t.Fatalf("next = %v", n)
	}
	// Specific days: Sat+Sun only.
	_ = e.SetAlarm(alarm(t, "we", 9, 30, 1<<time.Saturday|1<<time.Sunday), at(loc, 2026, 1, 2, 0, 0, 0))
	if n, _ := e.NextAlarm("we"); !n.Equal(at(loc, 2026, 1, 3, 9, 30, 0)) {
		t.Fatalf("weekend next = %v", n)
	}
}

func TestOneShotAlarmDisables(t *testing.T) {
	loc := time.UTC
	e := NewEngine(loc, 0)
	_ = e.SetAlarm(alarm(t, "o", 7, 0, 0), at(loc, 2026, 1, 1, 8, 0, 0)) // today's 07:00 passed
	if n, _ := e.NextAlarm("o"); !n.Equal(at(loc, 2026, 1, 2, 7, 0, 0)) {
		t.Fatalf("rolls to tomorrow: %v", n)
	}
	evs := e.Advance(at(loc, 2026, 1, 2, 7, 0, 0))
	if len(evs) != 1 || evs[0].Kind != AlarmFired {
		t.Fatal(evs)
	}
	if a := e.Alarms()[0]; a.Enabled {
		t.Fatal("one-shot stayed enabled")
	}
	if _, ok := e.Next(); ok {
		t.Fatal("deadline remained")
	}
	// Disabled alarms never schedule.
	d := alarm(t, "d", 7, 0, model.AllDays)
	d.Enabled = false
	_ = e.SetAlarm(d, at(loc, 2026, 1, 1, 0, 0, 0))
	if _, ok := e.Next(); ok {
		t.Fatal("disabled alarm scheduled")
	}
}

func TestSuspendYieldsSingleEventAndMissedClassification(t *testing.T) {
	loc := time.UTC
	e := NewEngine(loc, 10*time.Minute)
	_ = e.SetAlarm(alarm(t, "d", 7, 0, model.AllDays), at(loc, 2026, 1, 1, 0, 0, 0))
	// Within window: fired. Next is after "now", not a replay.
	evs := e.Advance(at(loc, 2026, 1, 1, 7, 5, 0))
	if len(evs) != 1 || evs[0].Kind != AlarmFired {
		t.Fatal(evs)
	}
	// Machine asleep three days: exactly one missed event, then next day.
	evs = e.Advance(at(loc, 2026, 1, 4, 12, 0, 0))
	if len(evs) != 1 || evs[0].Kind != AlarmMissed || !evs[0].Scheduled.Equal(at(loc, 2026, 1, 2, 7, 0, 0)) {
		t.Fatalf("%+v", evs)
	}
	if n, _ := e.NextAlarm("d"); !n.Equal(at(loc, 2026, 1, 5, 7, 0, 0)) {
		t.Fatalf("next = %v", n)
	}
}

func TestDSTSpringForwardGap(t *testing.T) {
	loc := ny(t)
	e := NewEngine(loc, 0)
	// 2026-03-08: 02:00 EST jumps to 03:00 EDT. 02:30 does not exist.
	_ = e.SetAlarm(alarm(t, "g", 2, 30, model.AllDays), at(loc, 2026, 3, 7, 12, 0, 0))
	if n, _ := e.NextAlarm("g"); !n.Equal(at(loc, 2026, 3, 8, 3, 30, 0)) {
		t.Fatalf("gap day fires at %v, want 03:30 EDT", n)
	}
	// It fires exactly once that day, then resumes at the normal 02:30.
	fire := at(loc, 2026, 3, 8, 3, 30, 0)
	if evs := e.Advance(fire.Add(-time.Second)); len(evs) != 0 {
		t.Fatal("early")
	}
	if evs := e.Advance(fire); len(evs) != 1 {
		t.Fatal("did not fire")
	}
	if n, _ := e.NextAlarm("g"); !n.Equal(at(loc, 2026, 3, 9, 2, 30, 0)) {
		t.Fatalf("next day = %v", n)
	}
	// An alarm just before the gap is unaffected and keeps its wall time.
	_ = e.SetAlarm(alarm(t, "b", 1, 59, model.AllDays), at(loc, 2026, 3, 8, 0, 0, 0))
	n, _ := e.NextAlarm("b")
	if h, m, _ := n.Clock(); h != 1 || m != 59 {
		t.Fatalf("%v", n)
	}
	// 07:00 daily keeps wall time across the transition (23h apart).
	_ = e.SetAlarm(alarm(t, "m", 7, 0, model.AllDays), at(loc, 2026, 3, 7, 6, 0, 0))
	first, _ := e.NextAlarm("m")
	e.Advance(first)
	second, _ := e.NextAlarm("m")
	if first.Format("15:04") != "07:00" || second.Format("15:04") != "07:00" || second.Sub(first) != 23*time.Hour {
		t.Fatalf("first=%v second=%v", first, second)
	}
}

func TestDSTFallBackFold(t *testing.T) {
	loc := ny(t)
	e := NewEngine(loc, 0)
	// 2026-11-01: 02:00 EDT falls back to 01:00 EST; 01:30 occurs twice.
	_ = e.SetAlarm(alarm(t, "f", 1, 30, model.AllDays), at(loc, 2026, 10, 31, 12, 0, 0))
	first := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC) // 01:30 EDT
	if n, _ := e.NextAlarm("f"); !n.Equal(first) {
		t.Fatalf("fold fires at %v, want first occurrence %v", n, first)
	}
	if evs := e.Advance(first); len(evs) != 1 {
		t.Fatal("did not fire")
	}
	// The second 01:30 (06:30Z) must not fire it again.
	if evs := e.Advance(time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC)); len(evs) != 0 {
		t.Fatalf("fired twice: %v", evs)
	}
	if n, _ := e.NextAlarm("f"); !n.Equal(at(loc, 2026, 11, 2, 1, 30, 0)) {
		t.Fatalf("next = %v", n)
	}
	// Arming during the repeated hour (after the first 01:30) still fires only next day.
	_ = e.SetAlarm(alarm(t, "f2", 1, 30, model.AllDays), time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC))
	if n, _ := e.NextAlarm("f2"); !n.Equal(at(loc, 2026, 11, 2, 1, 30, 0)) {
		t.Fatalf("armed in fold: %v", n)
	}
	// Daily 07:00 across fall-back is 25h apart.
	_ = e.SetAlarm(alarm(t, "m", 7, 0, model.AllDays), at(loc, 2026, 10, 31, 6, 0, 0))
	a, _ := e.NextAlarm("m")
	e.Advance(a)
	b, _ := e.NextAlarm("m")
	e.Advance(b)
	c, _ := e.NextAlarm("m")
	if a.Format("01-02 15:04") != "10-31 07:00" {
		t.Fatalf("a=%v", a)
	}
	if b.Format("01-02 15:04") != "11-01 07:00" || b.Sub(a) != 25*time.Hour || c.Format("01-02 15:04") != "11-02 07:00" {
		t.Fatalf("a=%v b=%v c=%v", a, b, c)
	}
}

func TestSkippedCivilDay(t *testing.T) {
	loc := mustLoc(t, "Pacific/Apia") // 2011-12-30 did not exist
	e := NewEngine(loc, 0)
	_ = e.SetAlarm(alarm(t, "s", 10, 0, model.AllDays), time.Date(2011, 12, 29, 12, 0, 0, 0, time.UTC))
	var fired []string
	for i := 0; i < 4; i++ {
		n, ok := e.Next()
		if !ok {
			t.Fatal("no next")
		}
		fired = append(fired, n.Format("2006-01-02 15:04"))
		e.Advance(n)
	}
	// One firing per existing day, never two for the same instant.
	for i := 1; i < len(fired); i++ {
		if fired[i] == fired[i-1] {
			t.Fatalf("duplicate: %v", fired)
		}
	}
}

func TestRestartRecovery(t *testing.T) {
	loc := time.UTC
	e := NewEngine(loc, 30*time.Minute)
	base := at(loc, 2026, 1, 1, 12, 0, 0)
	run := timer(t, "run", time.Hour)
	run.State, run.EndAt = model.StateRunning, base.Add(time.Hour) // survived serialisation
	paused := timer(t, "paused", time.Hour)
	paused.State, paused.Remaining = model.StatePaused, 17*time.Minute
	future := timer(t, "future", 5*time.Hour)
	future.State, future.EndAt = model.StateRunning, base.Add(5*time.Hour)
	for _, tm := range []model.Timer{run, paused, future} {
		if err := e.AddTimer(tm); err != nil {
			t.Fatal(err)
		}
	}
	lastSeen := base.Add(30 * time.Minute)
	for _, a := range []model.Alarm{
		alarm(t, "within", 13, 15, model.AllDays), // missed by 20 min  -> fired late
		alarm(t, "beyond", 12, 40, model.AllDays), // missed by 55 min  -> missed
		alarm(t, "once", 12, 45, 0),               // one-shot missed   -> disabled
		alarm(t, "later", 20, 0, model.AllDays),   // not yet due
	} {
		if err := e.SetAlarm(a, lastSeen); err != nil {
			t.Fatal(err)
		}
	}
	now := base.Add(95 * time.Minute) // 13:35
	evs := e.Advance(now)
	got := map[string]Kind{}
	for _, ev := range evs {
		got[ev.ID] = ev.Kind
	}
	want := map[string]Kind{"run": TimerFinished, "within": AlarmFired, "beyond": AlarmMissed, "once": AlarmMissed}
	if len(got) != len(want) {
		t.Fatalf("events %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s: %v, want %v", k, got[k], v)
		}
	}
	if mustTimer(e, "paused").State != model.StatePaused || mustTimer(e, "paused").Remaining != 17*time.Minute {
		t.Fatal("paused timer disturbed")
	}
	if mustTimer(e, "future").State != model.StateRunning {
		t.Fatal("future timer disturbed")
	}
	for _, a := range e.Alarms() {
		if a.ID == "once" && a.Enabled {
			t.Fatal("missed one-shot must be disabled, not re-armed")
		}
	}
	// Without a lastSeen, downtime is not replayed.
	e2 := NewEngine(loc, 0)
	_ = e2.SetAlarm(alarm(t, "x", 12, 40, model.AllDays), now)
	if evs := e2.Advance(now); len(evs) != 0 {
		t.Fatalf("replayed: %v", evs)
	}
}

func TestResyncZoneChange(t *testing.T) {
	ist := mustLoc(t, "Europe/Istanbul") // UTC+3
	e := NewEngine(ist, 0)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	_ = e.SetAlarm(alarm(t, "a", 7, 0, model.AllDays), now)
	if n, _ := e.NextAlarm("a"); !n.Equal(time.Date(2026, 1, 1, 4, 0, 0, 0, time.UTC)) {
		t.Fatalf("istanbul: %v", n)
	}
	e.Resync(now, ny(t))
	if n, _ := e.NextAlarm("a"); !n.Equal(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("new york: %v", n)
	}
}

func TestSnapshotsValidate(t *testing.T) {
	e := NewEngine(time.UTC, 0)
	base := at(time.UTC, 2026, 1, 1, 0, 0, 0)
	_ = e.AddTimer(timer(t, "t", time.Minute))
	_ = e.StartTimer("t", base)
	_ = e.SetAlarm(alarm(t, "a", 1, 0, 0), base)
	e.Advance(base.Add(2 * time.Hour))
	st := model.DefaultState()
	st.Timers, st.Alarms = e.Timers(), e.Alarms()
	if err := st.Validate(); err != nil {
		t.Fatalf("engine state no longer persistable: %v", err)
	}
}

func TestUpdateTimer(t *testing.T) {
	e := NewEngine(time.UTC, 0)
	_ = e.AddTimer(timer(t, "a", time.Minute))
	_ = e.AddTimer(timer(t, "b", 2*time.Minute))

	updated := timer(t, "a", 5*time.Minute)
	updated.Label = "Renamed"
	if err := e.UpdateTimer(updated); err != nil {
		t.Fatalf("UpdateTimer error = %v", err)
	}
	got := e.Timers()
	if len(got) != 2 || got[0].ID != "a" || got[0].Label != "Renamed" || got[0].Total != 5*time.Minute {
		t.Fatalf("unexpected timers after UpdateTimer: %+v", got)
	}
	if err := e.UpdateTimer(timer(t, "missing", time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateTimer(missing) = %v, want ErrNotFound", err)
	}
}

func TestRestartTimer(t *testing.T) {
	e := NewEngine(time.UTC, 0)
	base := at(time.UTC, 2026, 1, 1, 12, 0, 0)
	_ = e.AddTimer(timer(t, "t", 5*time.Minute))

	// Idle -> running with full duration.
	if err := e.RestartTimer("t", base); err != nil {
		t.Fatalf("RestartTimer(idle): %v", err)
	}
	tm := mustTimer(e, "t")
	if tm.State != model.StateRunning || tm.Remaining != 5*time.Minute || !tm.EndAt.Equal(base.Add(5*time.Minute)) {
		t.Fatalf("after restart from idle: %+v", tm)
	}

	// Running -> restarted cleanly from new "now".
	if err := e.RestartTimer("t", base.Add(2*time.Minute)); err != nil {
		t.Fatalf("RestartTimer(running): %v", err)
	}
	tm = mustTimer(e, "t")
	if tm.State != model.StateRunning || !tm.EndAt.Equal(base.Add(7*time.Minute)) {
		t.Fatalf("after restart from running: %+v", tm)
	}

	// Paused -> restarts from full 5m, not paused remaining.
	_ = e.PauseTimer("t", base.Add(3*time.Minute))
	if err := e.RestartTimer("t", base.Add(4*time.Minute)); err != nil {
		t.Fatalf("RestartTimer(paused): %v", err)
	}
	tm = mustTimer(e, "t")
	if tm.State != model.StateRunning || tm.Remaining != 5*time.Minute || !tm.EndAt.Equal(base.Add(9*time.Minute)) {
		t.Fatalf("after restart from paused: %+v", tm)
	}

	// Finished -> restarts from full 5m.
	e.Advance(base.Add(9 * time.Minute))
	if mustTimer(e, "t").State != model.StateFinished {
		t.Fatalf("expected finished state")
	}
	if err := e.RestartTimer("t", base.Add(10*time.Minute)); err != nil {
		t.Fatalf("RestartTimer(finished): %v", err)
	}
	tm = mustTimer(e, "t")
	if tm.State != model.StateRunning || !tm.EndAt.Equal(base.Add(15*time.Minute)) {
		t.Fatalf("after restart from finished: %+v", tm)
	}

	if err := e.RestartTimer("missing", base); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RestartTimer(missing) = %v, want ErrNotFound", err)
	}
}
