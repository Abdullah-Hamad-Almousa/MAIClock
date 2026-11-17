package scheduler

import (
	"sync"
	"testing"
	"time"

	"maiclock/internal/model"
)

// fakeClock is a manual clock with timers that fire only via Advance.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	timers  []*fakeTimer
	created int
}

type fakeTimer struct {
	c  *fakeClock
	ch chan time.Time
	at time.Time
	on bool
}

func newFake(now time.Time) *fakeClock { return &fakeClock{now: now} }

func (f *fakeClock) Now() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }

func (f *fakeClock) NewTimer(d time.Duration) Timer {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fakeTimer{c: f, ch: make(chan time.Time, 1), at: f.now.Add(d), on: true}
	f.timers = append(f.timers, t)
	f.created++
	return t
}

func (t *fakeTimer) C() <-chan time.Time { return t.ch }
func (t *fakeTimer) Reset(d time.Duration) {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	t.drain()
	t.at, t.on = t.c.now.Add(d), true
}
func (t *fakeTimer) Stop() {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	t.drain()
	t.on = false
}
func (t *fakeTimer) drain() {
	select {
	case <-t.ch:
	default:
	}
}

// Advance moves time forward and fires due timers.
func (f *fakeClock) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
	f.fire()
}

// Step moves the wall clock without firing anything (suspend / clock set).
func (f *fakeClock) Step(d time.Duration) { f.mu.Lock(); f.now = f.now.Add(d); f.mu.Unlock() }

func (f *fakeClock) fire() {
	for _, t := range f.timers {
		if t.on && !t.at.After(f.now) {
			t.on = false
			select {
			case t.ch <- f.now:
			default:
			}
		}
	}
}

// armedAt blocks until the (single) timer is armed for deadline d.
func (f *fakeClock) waitArmed(t *testing.T, d time.Time) {
	t.Helper()
	waitFor(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, tm := range f.timers {
			if tm.on && tm.at.Equal(d) {
				return true
			}
		}
		return false
	})
}

func (f *fakeClock) waitIdle(t *testing.T) {
	t.Helper()
	waitFor(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, tm := range f.timers {
			if tm.on {
				return false
			}
		}
		return true
	})
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(time.Millisecond)
	}
}

func recv(t *testing.T, s *Scheduler) Event {
	t.Helper()
	select {
	case ev, ok := <-s.Events():
		if !ok {
			t.Fatal("events closed")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	return Event{}
}

func noEvent(t *testing.T, s *Scheduler) {
	t.Helper()
	select {
	case ev := <-s.Events():
		t.Fatalf("unexpected %+v", ev)
	case <-time.After(20 * time.Millisecond):
	}
}

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func startTimer(t *testing.T, s *Scheduler, id string, d time.Duration) {
	t.Helper()
	err := s.Update(func(e *Engine, now time.Time) error {
		if err := e.AddTimer(timer(t, id, d)); err != nil {
			return err
		}
		return e.StartTimer(id, now)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSchedulerSingleTimerConcurrentDeadlines(t *testing.T) {
	fc := newFake(t0)
	s := New(Config{Clock: fc, Loc: time.UTC, MaxSleep: -1})
	for i, d := range []time.Duration{30 * time.Second, 10 * time.Second, 20 * time.Second} {
		startTimer(t, s, string(rune('a'+i)), d)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	fc.waitArmed(t, t0.Add(10*time.Second))
	for _, step := range []struct {
		id string
		to time.Duration
		nx time.Duration
	}{{"b", 10, 20}, {"c", 20, 30}} {
		fc.Advance(10 * time.Second)
		if ev := recv(t, s); ev.ID != step.id || ev.Kind != TimerFinished {
			t.Fatalf("got %+v want %s", ev, step.id)
		}
		fc.waitArmed(t, t0.Add(step.nx*time.Second))
	}
	fc.Advance(10 * time.Second)
	if ev := recv(t, s); ev.ID != "a" {
		t.Fatalf("got %+v", ev)
	}
	fc.waitIdle(t) // nothing left: no timer armed, goroutine asleep
	if fc.created != 1 {
		t.Fatalf("%d clock timers created, want exactly 1", fc.created)
	}
}

func TestSchedulerReplansOnChange(t *testing.T) {
	fc := newFake(t0)
	s := New(Config{Clock: fc, Loc: time.UTC, MaxSleep: -1})
	startTimer(t, s, "long", time.Hour)
	_ = s.Start()
	defer s.Stop()
	fc.waitArmed(t, t0.Add(time.Hour))
	startTimer(t, s, "short", time.Minute) // earlier deadline must pre-empt the sleep
	fc.waitArmed(t, t0.Add(time.Minute))
	// Pausing the earliest moves the plan back to the long one.
	_ = s.Update(func(e *Engine, now time.Time) error { return e.PauseTimer("short", now) })
	fc.waitArmed(t, t0.Add(time.Hour))
	// Removing the only one leaves nothing armed.
	_ = s.Update(func(e *Engine, _ time.Time) error { e.RemoveTimer("long"); return nil })
	fc.waitIdle(t)
	noEvent(t, s)
}

func TestSchedulerPauseResumeFlow(t *testing.T) {
	fc := newFake(t0)
	s := New(Config{Clock: fc, Loc: time.UTC, MaxSleep: -1})
	startTimer(t, s, "p", time.Minute)
	_ = s.Start()
	defer s.Stop()
	fc.waitArmed(t, t0.Add(time.Minute))
	fc.Step(20 * time.Second)
	_ = s.Update(func(e *Engine, now time.Time) error { return e.PauseTimer("p", now) })
	fc.waitIdle(t)
	fc.Advance(time.Hour)
	noEvent(t, s)
	resumeAt := fc.Now()
	_ = s.Update(func(e *Engine, now time.Time) error { return e.ResumeTimer("p", now) })
	fc.waitArmed(t, resumeAt.Add(40*time.Second))
	fc.Advance(40 * time.Second)
	if ev := recv(t, s); ev.ID != "p" || ev.Late() != 0 {
		t.Fatalf("%+v", ev)
	}
}

func TestSchedulerAlarmAcrossDST(t *testing.T) {
	loc := ny(t)
	start := at(loc, 2026, 3, 7, 23, 0, 0)
	fc := newFake(start)
	s := New(Config{Clock: fc, Loc: loc, MaxSleep: -1})
	_ = s.Update(func(e *Engine, now time.Time) error {
		return e.SetAlarm(alarm(t, "g", 2, 30, model.AllDays), now)
	})
	_ = s.Start()
	defer s.Stop()
	fire := at(loc, 2026, 3, 8, 3, 30, 0)
	fc.waitArmed(t, fire)
	fc.Advance(fire.Sub(start))
	if ev := recv(t, s); ev.Kind != AlarmFired || !ev.Scheduled.Equal(fire) {
		t.Fatalf("%+v", ev)
	}
	fc.waitArmed(t, at(loc, 2026, 3, 9, 2, 30, 0))
}

func TestSchedulerMaxSleepNoticesClockStep(t *testing.T) {
	fc := newFake(t0)
	s := New(Config{Clock: fc, Loc: time.UTC, MaxSleep: time.Minute})
	startTimer(t, s, "x", 10*time.Hour)
	_ = s.Start()
	defer s.Stop()
	fc.waitArmed(t, t0.Add(time.Minute)) // capped, not 10h
	// Simulated suspend: wall time jumps past the deadline, runtime timer did not.
	fc.Step(11 * time.Hour)
	fc.Advance(0) // timer's own deadline (t0+1m) is long past in wall terms: cap fires
	ev := recv(t, s)
	if ev.ID != "x" || ev.Late() != time.Hour {
		t.Fatalf("%+v", ev)
	}
}

func TestSchedulerResync(t *testing.T) {
	fc := newFake(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	ist := mustLoc(t, "Europe/Istanbul")
	s := New(Config{Clock: fc, Loc: ist, MaxSleep: -1})
	_ = s.Update(func(e *Engine, now time.Time) error { return e.SetAlarm(alarm(t, "a", 7, 0, model.AllDays), now) })
	_ = s.Start()
	defer s.Stop()
	fc.waitArmed(t, time.Date(2026, 1, 1, 4, 0, 0, 0, time.UTC))
	if err := s.Resync(ny(t)); err != nil {
		t.Fatal(err)
	}
	fc.waitArmed(t, time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
}

func TestSchedulerRestartRecovery(t *testing.T) {
	fc := newFake(t0.Add(2 * time.Hour)) // "now" after restart
	s := New(Config{Clock: fc, Loc: time.UTC, MaxSleep: -1})
	expired := timer(t, "gone", time.Hour)
	expired.State, expired.EndAt = model.StateRunning, t0.Add(time.Hour)
	live := timer(t, "live", 3*time.Hour)
	live.State, live.EndAt = model.StateRunning, t0.Add(3*time.Hour)
	_ = s.Update(func(e *Engine, _ time.Time) error {
		if err := e.AddTimer(expired); err != nil {
			return err
		}
		return e.AddTimer(live)
	})
	_ = s.Start()
	defer s.Stop()
	if ev := recv(t, s); ev.ID != "gone" || ev.Late() != time.Hour {
		t.Fatalf("%+v", ev)
	}
	fc.waitArmed(t, t0.Add(3*time.Hour))
}

func TestSchedulerStop(t *testing.T) {
	fc := newFake(t0)
	s := New(Config{Clock: fc, Loc: time.UTC, MaxSleep: -1})
	startTimer(t, s, "a", time.Second)
	startTimer(t, s, "b", 2*time.Second)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != ErrStarted {
		t.Fatalf("second start: %v", err)
	}
	fc.waitArmed(t, t0.Add(time.Second))
	// Fill the delivery buffer with nothing consumed, then expire both; Stop
	// must not hang and must hand back whatever was not consumed.
	fc.Advance(5 * time.Second)
	waitFor(t, func() bool { return len(s.events) == 2 })
	left := s.Stop()
	if len(left) != 0 {
		t.Fatalf("delivered events should not reappear: %v", left)
	}
	if got := len(drain(s)); got != 2 {
		t.Fatalf("buffered events lost: %d", got)
	}
	if err := s.Update(func(*Engine, time.Time) error { return nil }); err != ErrStopped {
		t.Fatalf("update after stop: %v", err)
	}
	if err := s.Start(); err != ErrStopped {
		t.Fatalf("start after stop: %v", err)
	}
	if s.Stop() != nil {
		t.Fatal("second Stop must be a no-op")
	}
}

func drain(s *Scheduler) []Event {
	var o []Event
	for ev := range s.Events() { // closed by Stop
		o = append(o, ev)
	}
	return o
}

func TestSchedulerStopReturnsUndeliveredAndDueEvents(t *testing.T) {
	fc := newFake(t0)
	s := New(Config{Clock: fc, Loc: time.UTC, MaxSleep: -1})
	startTimer(t, s, "due", time.Second)
	// Never started: expiry happens while stopping; must be reported, not lost.
	fc.Step(time.Minute)
	left := s.Stop()
	if len(left) != 1 || left[0].ID != "due" {
		t.Fatalf("left = %+v", left)
	}
	if _, ok := <-s.Events(); ok {
		t.Fatal("events should be closed")
	}
}

func TestSchedulerStopWithBlockedConsumer(t *testing.T) {
	fc := newFake(t0)
	s := New(Config{Clock: fc, Loc: time.UTC, MaxSleep: -1})
	n := cap(s.events) + 5
	for i := 0; i < n; i++ {
		startTimer(t, s, "t"+string(rune('A'+i/26))+string(rune('a'+i%26)), time.Second)
	}
	_ = s.Start()
	fc.waitArmed(t, t0.Add(time.Second))
	fc.Advance(time.Second)
	waitFor(t, func() bool { return len(s.events) == cap(s.events) })
	left := s.Stop() // consumer never read: loop is blocked on send
	if len(left) != 5 {
		t.Fatalf("undelivered = %d, want 5", len(left))
	}
}

func TestConcurrentUpdates(t *testing.T) {
	s := New(Config{Loc: time.UTC}) // real clock, race detector exercise
	_ = s.Start()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				id := string(rune('a'+g)) + string(rune('a'+i%26)) + string(rune('A'+i/26))
				_ = s.Update(func(e *Engine, now time.Time) error {
					if err := e.AddTimer(timer(t, id, time.Hour)); err != nil {
						return err
					}
					if err := e.StartTimer(id, now); err != nil {
						return err
					}
					e.RemoveTimer(id)
					return nil
				})
			}
		}(g)
	}
	wg.Wait()
	s.Stop()
}
