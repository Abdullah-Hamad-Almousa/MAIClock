package scheduler

import (
	"errors"
	"sync"
	"time"
)

// ErrStopped is returned by operations after Stop.
var ErrStopped = errors.New("scheduler: stopped")

// ErrStarted is returned by a second Start.
var ErrStarted = errors.New("scheduler: already started")

// DefaultMaxSleep bounds a single sleep so that wall-clock steps and system
// suspend (during which Go's runtime timers may not advance) are noticed.
// It is a safety re-check of ONE deadline, not per-item polling; with nothing
// scheduled the goroutine sleeps indefinitely. Call Resync on OS resume or
// clock-change notifications for immediate accuracy.
const DefaultMaxSleep = time.Minute

// Timer abstracts time.Timer (Go 1.23+ semantics: Stop/Reset leave no stale
// value in C).
type Timer interface {
	C() <-chan time.Time
	Reset(d time.Duration)
	Stop()
}

// Clock abstracts time for deterministic tests.
type Clock interface {
	Now() time.Time
	NewTimer(d time.Duration) Timer
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }
func (realClock) NewTimer(d time.Duration) Timer {
	return realTimer{time.NewTimer(d)}
}

type realTimer struct{ t *time.Timer }

func (r realTimer) C() <-chan time.Time   { return r.t.C }
func (r realTimer) Reset(d time.Duration) { r.t.Reset(d) }
func (r realTimer) Stop()                 { r.t.Stop() }

// Config configures a Scheduler. Zero values select defaults.
type Config struct {
	Clock    Clock          // default: real time
	Loc      *time.Location // default: time.Local
	CatchUp  time.Duration  // default: DefaultCatchUpWindow
	MaxSleep time.Duration  // default: DefaultMaxSleep; negative disables the cap
}

// Scheduler runs an Engine on one goroutine with one timer.
type Scheduler struct {
	clock    Clock
	maxSleep time.Duration

	mu      sync.Mutex
	eng     *Engine
	pending []Event // produced but not yet delivered
	started bool
	stopped bool

	wake   chan struct{} // cap 1: "state changed, re-plan"
	stop   chan struct{}
	done   chan struct{}
	events chan Event
}

// New returns an unstarted Scheduler. Load state with Update, then Start.
func New(cfg Config) *Scheduler {
	if cfg.Clock == nil {
		cfg.Clock = realClock{}
	}
	if cfg.MaxSleep == 0 {
		cfg.MaxSleep = DefaultMaxSleep
	}
	return &Scheduler{
		clock:    cfg.Clock,
		maxSleep: cfg.MaxSleep,
		eng:      NewEngine(cfg.Loc, cfg.CatchUp),
		wake:     make(chan struct{}, 1),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		events:   make(chan Event, 64),
	}
}

// Events delivers elapsed deadlines in order. It is closed after Stop. The
// consumer should keep draining; a stalled consumer delays later events (but
// never Update callers).
func (s *Scheduler) Events() <-chan Event { return s.events }

// Update runs fn with exclusive access to the engine. Due deadlines are
// processed first so fn sees current state, and the scheduler re-plans
// afterwards. fn must not block or call Scheduler methods.
func (s *Scheduler) Update(fn func(e *Engine, now time.Time) error) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return ErrStopped
	}
	now := s.clock.Now()
	s.pending = append(s.pending, s.eng.Advance(now)...)
	err := fn(s.eng, now)
	s.mu.Unlock()
	s.poke()
	return err
}

// Resync re-evaluates alarms after a clock or zone change (nil keeps the
// current location). Due alarms are processed first.
func (s *Scheduler) Resync(loc *time.Location) error {
	return s.Update(func(e *Engine, now time.Time) error { e.Resync(now, loc); return nil })
}

func (s *Scheduler) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Start launches the scheduling goroutine.
func (s *Scheduler) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return ErrStopped
	}
	if s.started {
		return ErrStarted
	}
	s.started = true
	go s.run()
	return nil
}

// Stop halts the scheduler, waits for the goroutine, closes Events and
// returns events that were produced but not delivered, so callers can still
// notify or persist them. Engine state is final once Stop returns. Safe to
// call repeatedly and without Start (later calls return nil).
func (s *Scheduler) Stop() []Event {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		<-s.done
		return nil
	}
	s.stopped = true
	started := s.started
	// Capture anything due right now so it is returned, not lost.
	s.pending = append(s.pending, s.eng.Advance(s.clock.Now())...)
	s.mu.Unlock()
	close(s.stop)
	if started {
		<-s.done
	} else {
		close(s.events)
		close(s.done)
	}
	s.mu.Lock()
	left := s.pending
	s.pending = nil
	s.mu.Unlock()
	return left
}

func (s *Scheduler) run() {
	defer close(s.done)
	defer close(s.events)
	tm := s.clock.NewTimer(time.Hour)
	tm.Stop()
	for {
		s.mu.Lock()
		now := s.clock.Now()
		s.pending = append(s.pending, s.eng.Advance(now)...)
		next, ok := s.eng.Next()
		s.mu.Unlock()

		// Deliver without holding the lock. Each event is removed from
		// pending only once sent, so Stop can hand back the rest.
		for {
			s.mu.Lock()
			if len(s.pending) == 0 {
				s.mu.Unlock()
				break
			}
			ev := s.pending[0]
			s.mu.Unlock()
			select {
			case s.events <- ev:
				s.mu.Lock()
				s.pending = s.pending[1:]
				s.mu.Unlock()
			case <-s.stop:
				return
			}
		}

		var c <-chan time.Time
		if ok {
			d := next.Sub(s.clock.Now())
			if d < 0 {
				d = 0
			}
			if s.maxSleep > 0 && d > s.maxSleep {
				d = s.maxSleep
			}
			tm.Reset(d)
			c = tm.C()
		} else {
			tm.Stop()
		}
		select {
		case <-c:
		case <-s.wake:
		case <-s.stop:
			tm.Stop()
			return
		}
	}
}
