package notify

import (
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

func TestNewValidation(t *testing.T) {
	t.Parallel()

	n, err := New(Config{})
	if err != nil {
		t.Fatalf("New(default) error = %v", err)
	}
	if n.appName != DefaultAppName {
		t.Fatalf("appName = %q, want %q", n.appName, DefaultAppName)
	}
	if s, ok := n.icon.(string); !ok || s != "" {
		t.Fatalf("icon = %#v (%T), want empty string", n.icon, n.icon)
	}

	if _, err := New(Config{Icon: 123}); !errors.Is(err, ErrInvalidNotice) {
		t.Fatalf("New(int icon) err = %v, want ErrInvalidNotice", err)
	}
	if _, err := New(Config{AppName: "Bad\x00App"}); !errors.Is(err, ErrInvalidNotice) {
		t.Fatalf("New(control app name) err = %v, want ErrInvalidNotice", err)
	}

	rawIcon := []byte{1, 2, 3}
	nBytes, err := New(Config{Icon: rawIcon})
	if err != nil {
		t.Fatalf("New([]byte icon) error = %v", err)
	}
	rawIcon[0] = 99
	gotIcon := nBytes.icon.([]byte)
	if gotIcon[0] != 1 {
		t.Fatalf("icon slice was aliased to caller slice: got %v", gotIcon)
	}
}

func TestNoticeValidate(t *testing.T) {
	t.Parallel()

	valid := []Notice{
		{Title: "Timer", Body: "Done"},
		{Title: "Only title"},
		{Body: "Only body"},
		{Title: "Alarm", Body: "Line 1\nLine 2"},
	}
	for _, n := range valid {
		if err := n.Validate(); err != nil {
			t.Errorf("Notice(%+v).Validate() unexpected error: %v", n, err)
		}
	}

	invalid := []Notice{
		{},
		{Title: "   ", Body: "\n\t"},
		{Title: "Bad\nTitle", Body: "Body"},
		{Title: "Bad\x07Bell", Body: "Body"},
		{Title: "Timer", Body: "Bad\x00Null"},
		{Title: string([]byte{0xff, 0xfe}), Body: "Body"},
		{Title: "Timer", Body: string([]byte{0xff})},
	}
	for _, n := range invalid {
		if err := n.Validate(); !errors.Is(err, ErrInvalidNotice) {
			t.Errorf("Notice(%+v).Validate() = %v, want ErrInvalidNotice", n, err)
		}
	}
}

func TestDesktopNotifierSendAndErrors(t *testing.T) {
	t.Parallel()

	var (
		gotApp   string
		gotTitle string
		gotBody  string
		gotIcon  any
		calls    int
	)

	n, err := New(Config{
		AppName: "MAIClock Test",
		Icon:    "clock.png",
		Send: func(appName, title, body string, icon any) error {
			calls++
			gotApp, gotTitle, gotBody, gotIcon = appName, title, body, icon
			return nil
		},
	})
	if err != nil {
		t.Fatalf("New error = %v", err)
	}

	if err := n.Notify(Notice{Title: "Tea", Body: "Ready"}); err != nil {
		t.Fatalf("Notify error = %v", err)
	}
	if calls != 1 || gotApp != "MAIClock Test" || gotTitle != "Tea" || gotBody != "Ready" || gotIcon != "clock.png" {
		t.Fatalf("captured = (%d, %q, %q, %q, %v)", calls, gotApp, gotTitle, gotBody, gotIcon)
	}

	if err := n.Notify(Notice{}); !errors.Is(err, ErrInvalidNotice) {
		t.Fatalf("empty Notify err = %v, want ErrInvalidNotice", err)
	}
	if calls != 1 {
		t.Fatalf("invalid Notice still called send (calls=%d)", calls)
	}

	sentinel := errors.New("dbus unavailable")
	failing, err := New(Config{
		Send: func(string, string, string, any) error { return sentinel },
	})
	if err != nil {
		t.Fatalf("New error = %v", err)
	}
	if err := failing.Notify(Notice{Title: "Timer"}); !errors.Is(err, sentinel) {
		t.Fatalf("Notify err = %v, want wrapped %v", err, sentinel)
	}

	var nilNotifier *DesktopNotifier
	if err := nilNotifier.Notify(Notice{Title: "x"}); !errors.Is(err, ErrInvalidNotice) {
		t.Fatalf("nil DesktopNotifier.Notify err = %v, want ErrInvalidNotice", err)
	}
}

func TestDesktopNotifierConcurrent(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	count := 0
	n, err := New(Config{
		Send: func(string, string, string, any) error {
			mu.Lock()
			count++
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("New error = %v", err)
	}

	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if err := n.Notify(Notice{Title: "Concurrent", Body: "Tick"}); err != nil {
				t.Errorf("Notify error: %v", err)
			}
		})
	}
	wg.Wait()

	if count != 16 {
		t.Fatalf("count = %d, want 16", count)
	}
}

func TestNopNotifier(t *testing.T) {
	t.Parallel()

	var n Notifier = Nop{}
	if err := n.Notify(Notice{Title: "OK"}); err != nil {
		t.Fatalf("Nop.Notify valid err = %v", err)
	}
	if err := n.Notify(Notice{}); !errors.Is(err, ErrInvalidNotice) {
		t.Fatalf("Nop.Notify invalid err = %v, want ErrInvalidNotice", err)
	}
}

func TestNoticeBuilders(t *testing.T) {
	t.Parallel()

	t1 := ForTimerFinished("Tea", 5*time.Minute)
	if t1.Title != "Timer finished: Tea" || t1.Body != "5m countdown complete" {
		t.Fatalf("ForTimerFinished(Tea) = %+v", t1)
	}
	if err := t1.Validate(); err != nil {
		t.Fatalf("validate failed: %v", err)
	}

	t2 := ForTimerFinished("", time.Hour+5*time.Second)
	if t2.Title != "Timer finished" || t2.Body != "1h 0m 5s countdown complete" {
		t.Fatalf("ForTimerFinished(empty) = %+v", t2)
	}

	a24 := ForAlarmFired("Standup", 19, 5, true)
	if a24.Title != "Alarm: Standup" || a24.Body != "19:05" {
		t.Fatalf("ForAlarmFired 24h = %+v", a24)
	}

	a12Midnight := ForAlarmFired("", 0, 5, false)
	if a12Midnight.Title != "Alarm" || a12Midnight.Body != "12:05 AM" {
		t.Fatalf("ForAlarmFired 12h midnight = %+v", a12Midnight)
	}
	a12Noon := ForAlarmFired("Lunch", 12, 0, false)
	if a12Noon.Title != "Alarm: Lunch" || a12Noon.Body != "12:00 PM" {
		t.Fatalf("ForAlarmFired 12h noon = %+v", a12Noon)
	}
	a12PM := ForAlarmFired("Tea", 13, 30, false)
	if a12PM.Body != "1:30 PM" {
		t.Fatalf("ForAlarmFired 12h pm = %+v", a12PM)
	}

	sched := time.Date(2026, 11, 17, 7, 30, 0, 0, time.UTC)
	m := ForAlarmMissed("Morning", sched, false)
	if m.Title != "Missed alarm: Morning" || m.Body != "Scheduled for 7:30 AM (2026-11-17)" {
		t.Fatalf("ForAlarmMissed = %+v", m)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("validate missed notice: %v", err)
	}
}

func TestDesktopNotifyIntegration(t *testing.T) {
	if os.Getenv("MAICLOCK_TEST_NOTIFY") != "1" {
		t.Skip("set MAICLOCK_TEST_NOTIFY=1 to send a live desktop notification via beeep")
	}

	n, err := New(Config{})
	if err != nil {
		t.Fatalf("New error = %v", err)
	}
	if err := n.Notify(ForTimerFinished("Integration Test", 5*time.Second)); err != nil {
		t.Fatalf("live Notify error = %v", err)
	}
}
