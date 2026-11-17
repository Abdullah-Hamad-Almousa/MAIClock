package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"maiclock/internal/model"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	return New(filepath.Join(t.TempDir(), "sub", FileName))
}

func sampleState(t *testing.T) model.State {
	t.Helper()
	st := model.DefaultState()
	st.Settings.Theme = model.ThemeOLED
	st.Settings.Presets[2] = 12 * time.Minute
	tm, _ := model.NewTimer("tea", 3*time.Minute)
	tm.State, tm.EndAt = model.StateRunning, time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	sw, _ := model.NewStopwatch("lap")
	sw.Laps = []time.Duration{time.Second, 3 * time.Second}
	al, _ := model.NewAlarm("wake", 6, 45, model.Weekdays)
	wc, _ := model.NewWorldClock("Istanbul", "Türkiye", "Europe/Istanbul")
	for _, err := range []error{st.AddTimer(tm), st.AddStopwatch(sw), st.AddAlarm(al), st.AddWorldClock(wc)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func TestDefaultPathUsesUserConfigDir(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)
	t.Setenv("AppData", cfg)
	got, err := DefaultPath()
	if err != nil {
		t.Skip("no user config dir:", err)
	}
	dir, _ := os.UserConfigDir()
	if want := filepath.Join(dir, DirName, FileName); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestMissingFileGivesDefaults(t *testing.T) {
	st, exists, err := newStore(t).Load()
	if err != nil || exists {
		t.Fatalf("exists=%v err=%v", exists, err)
	}
	if !reflect.DeepEqual(st, model.DefaultState()) {
		t.Fatal("not defaults")
	}
}

func TestRoundTrip(t *testing.T) {
	s := newStore(t)
	want := sampleState(t)
	if err := s.Save(want); err != nil {
		t.Fatal(err)
	}
	got, exists, err := s.Load()
	if err != nil || !exists {
		t.Fatalf("exists=%v err=%v", exists, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", got, want)
	}
	raw, _ := os.ReadFile(s.Path())
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m["version"] != float64(CurrentVersion) {
		t.Fatalf("version stamp missing: %s", raw)
	}
	if runtimePerms(t) {
		fi, _ := os.Stat(s.Path())
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("perm = %v", fi.Mode().Perm())
		}
	}
}

func runtimePerms(t *testing.T) bool { return os.PathSeparator == '/' }

func TestSaveRejectsInvalidAndKeepsOldFile(t *testing.T) {
	s := newStore(t)
	good := sampleState(t)
	if err := s.Save(good); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s.Path())
	bad := good
	bad.Settings.Volume = 500
	if err := s.Save(bad); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	after, _ := os.ReadFile(s.Path())
	if string(before) != string(after) {
		t.Fatal("file changed by rejected save")
	}
}

func TestNoTempFilesLeftBehind(t *testing.T) {
	s := newStore(t)
	for i := 0; i < 3; i++ {
		if err := s.Save(model.DefaultState()); err != nil {
			t.Fatal(err)
		}
	}
	ents, _ := os.ReadDir(filepath.Dir(s.Path()))
	if len(ents) != 1 {
		t.Fatalf("dir has %d entries", len(ents))
	}
}

func TestAtomicWriteFailureKeepsOriginal(t *testing.T) {
	s := newStore(t)
	if err := s.Save(sampleState(t)); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s.Path())
	// Rename onto a directory must fail without touching the original.
	dirTarget := filepath.Join(filepath.Dir(s.Path()), "target")
	if err := os.Mkdir(dirTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(dirTarget, []byte("x")); err == nil {
		t.Fatal("expected failure")
	}
	after, _ := os.ReadFile(s.Path())
	if string(before) != string(after) {
		t.Fatal("original modified")
	}
	ents, _ := os.ReadDir(filepath.Dir(s.Path()))
	for _, e := range ents {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("temp file left: %s", e.Name())
		}
	}
}

func TestInvalidDataIsReportedNotReplaced(t *testing.T) {
	cases := map[string]struct {
		body string
		is   error
	}{
		"not json":      {`{nope`, ErrCorrupt},
		"not object":    {`[1,2]`, ErrCorrupt},
		"null":          {`null`, ErrCorrupt},
		"bad version":   {`{"version":"x"}`, ErrCorrupt},
		"zero version":  {`{"version":0}`, ErrCorrupt},
		"unknown field": {`{"version":1,"mystery":1}`, ErrCorrupt},
		"wrong type":    {`{"version":1,"timers":"nope"}`, ErrCorrupt},
		"invalid value": {`{"version":1,"settings":{"theme":"neon"}}`, model.ErrInvalid},
		"short presets": {`{"version":1,"settings":{"presets":[60000000000]}}`, model.ErrInvalid},
		"newer version": {`{"version":99,"future":true}`, ErrNewerVersion},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			os.MkdirAll(filepath.Dir(s.Path()), 0o700)
			os.WriteFile(s.Path(), []byte(c.body), 0o600)
			_, exists, err := s.Load()
			if !exists || !errors.Is(err, c.is) {
				t.Fatalf("exists=%v err=%v", exists, err)
			}
			got, _ := os.ReadFile(s.Path())
			if string(got) != c.body {
				t.Fatal("original file was modified")
			}
			ents, _ := os.ReadDir(filepath.Dir(s.Path()))
			if len(ents) != 1 {
				t.Fatalf("unexpected files: %d", len(ents))
			}
		})
	}
}

func TestMigrationFromUnversioned(t *testing.T) {
	s := newStore(t)
	legacy := `{
  "settings": {"theme": "light", "volume": 30},
  "timers": [{"id":"t1","label":"old","total":60000000000,"state":"idle","remaining":60000000000}],
  "alarms": [{"id":"a1","label":"","hour":8,"minute":0,"days":0,"enabled":true}]
}`
	os.MkdirAll(filepath.Dir(s.Path()), 0o700)
	os.WriteFile(s.Path(), []byte(legacy), 0o600)

	st, _, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if st.Settings.Theme != model.ThemeLight || st.Settings.Volume != 30 {
		t.Errorf("settings lost: %+v", st.Settings)
	}
	if st.Settings.MaxTimers != model.DefaultMaxTimers || st.Settings.Presets != model.DefaultPresets() {
		t.Errorf("missing fields not defaulted: %+v", st.Settings)
	}
	if len(st.Timers) != 1 || st.Timers[0].Label != "old" || len(st.Alarms) != 1 {
		t.Errorf("items lost: %+v", st)
	}
	if st.Stopwatches == nil || st.World == nil {
		t.Error("nil collections")
	}
	bak, err := os.ReadFile(s.Path() + ".v0.bak")
	if err != nil || string(bak) != legacy {
		t.Fatalf("backup missing or altered: %v", err)
	}
	raw, _ := os.ReadFile(s.Path())
	if !strings.Contains(string(raw), `"version": 1`) {
		t.Errorf("not rewritten at current version: %s", raw)
	}
	// Second load: already current, no new backup.
	if _, _, err := s.Load(); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationChainRunsInOrder(t *testing.T) {
	saved := migrations
	defer func() { migrations = saved }()
	var order []int
	migrations = map[int]migration{
		0: func(d map[string]json.RawMessage) (map[string]json.RawMessage, error) {
			order = append(order, 0)
			return d, nil
		},
	}
	if _, from, err := Decode([]byte(`{}`)); err != nil || from != 0 {
		t.Fatalf("from=%d err=%v", from, err)
	}
	if !reflect.DeepEqual(order, []int{0}) {
		t.Fatalf("order = %v", order)
	}
	// A missing step is an error, not silent data loss.
	migrations = map[int]migration{}
	if _, _, err := Decode([]byte(`{}`)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v", err)
	}
	// A failing step surfaces its error.
	boom := errors.New("boom")
	migrations = map[int]migration{
		0: func(map[string]json.RawMessage) (map[string]json.RawMessage, error) { return nil, boom },
	}
	if _, _, err := Decode([]byte(`{}`)); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestLoweredLimitStillLoads(t *testing.T) {
	s := newStore(t)
	st := sampleState(t)
	for i := 0; i < 3; i++ {
		tm, _ := model.NewTimer("", time.Minute)
		st.AddTimer(tm)
	}
	st.Settings.MaxTimers = 1
	if err := s.Save(st); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.Load()
	if err != nil || len(got.Timers) != 4 {
		t.Fatalf("timers=%d err=%v", len(got.Timers), err)
	}
}

func TestRecoverMovesFileAside(t *testing.T) {
	s := newStore(t)
	s.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	if p, err := s.Recover(); p != "" || err != nil {
		t.Fatalf("missing file: %q %v", p, err)
	}
	os.MkdirAll(filepath.Dir(s.Path()), 0o700)
	for i, want := range []string{".corrupt-20260102T030405Z", ".corrupt-20260102T030405Z-1"} {
		body := []byte(`{broken` + string(rune('0'+i)))
		os.WriteFile(s.Path(), body, 0o600)
		dst, err := s.Recover()
		if err != nil || !strings.HasSuffix(dst, want) {
			t.Fatalf("dst=%q err=%v", dst, err)
		}
		if b, _ := os.ReadFile(dst); string(b) != string(body) {
			t.Fatal("content changed")
		}
		if _, err := os.Stat(s.Path()); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("original still present")
		}
	}
	if err := s.Save(model.DefaultState()); err != nil {
		t.Fatal(err)
	}
}

func TestOversizedFileRejected(t *testing.T) {
	s := newStore(t)
	os.MkdirAll(filepath.Dir(s.Path()), 0o700)
	os.WriteFile(s.Path(), []byte(strings.Repeat(" ", maxFileSize+1)), 0o600)
	if _, _, err := s.Load(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v", err)
	}
}
