// Package storage persists model.State as versioned JSON under the OS user
// configuration directory, using atomic replacement.
//
// Data safety rules:
//   - A file is never overwritten by Save unless it was loaded successfully
//     or the caller explicitly recovered it (see Recover).
//   - Before a migrated file is first rewritten, the original bytes are kept
//     as "<name>.v<N>.bak".
//   - Files written by a newer MAIClock (version > CurrentVersion) are
//     refused with ErrNewerVersion and left untouched.
//   - Corrupt or invalid files are reported, not replaced; Recover moves
//     them aside to a ".corrupt-<timestamp>" copy.
package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"maiclock/internal/model"
)

const (
	// CurrentVersion is the on-disk schema version this build writes.
	CurrentVersion = 1

	DirName  = "maiclock"
	FileName = "state.json"

	maxFileSize = 8 << 20 // refuse absurdly large files instead of loading them
)

var (
	// ErrNewerVersion: file was written by a newer MAIClock.
	ErrNewerVersion = errors.New("data file is from a newer MAIClock version")
	// ErrCorrupt: file is not parseable JSON of the expected shape.
	ErrCorrupt = errors.New("data file is corrupt")
)

// envelope is the on-disk document.
type envelope struct {
	Version int `json:"version"`
	model.State
}

// Store reads and writes one data file.
type Store struct {
	path string
	now  func() time.Time
}

// DefaultPath returns <os.UserConfigDir()>/maiclock/state.json.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate user config dir: %w", err)
	}
	return filepath.Join(dir, DirName, FileName), nil
}

// Open returns a Store for the default location.
func Open() (*Store, error) {
	p, err := DefaultPath()
	if err != nil {
		return nil, err
	}
	return New(p), nil
}

// New returns a Store for an explicit file path (used by tests).
func New(path string) *Store { return &Store{path: path, now: time.Now} }

func (s *Store) Path() string { return s.path }

// Load reads the file. A missing file yields DefaultState and no error
// (exists=false). Older files are migrated in memory and, if migration
// changed the version, rewritten after a backup of the original.
func (s *Store) Load() (st model.State, exists bool, err error) {
	raw, err := readLimited(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return model.DefaultState(), false, nil
	}
	if err != nil {
		return model.State{}, true, err
	}
	st, from, err := Decode(raw)
	if err != nil {
		return model.State{}, true, fmt.Errorf("%s: %w", s.path, err)
	}
	if from != CurrentVersion {
		bak := fmt.Sprintf("%s.v%d.bak", s.path, from)
		if err := writeAtomic(bak, raw); err != nil {
			return model.State{}, true, fmt.Errorf("back up before migration: %w", err)
		}
		if err := s.Save(st); err != nil {
			return model.State{}, true, fmt.Errorf("save migrated data: %w", err)
		}
	}
	return st, true, nil
}

// Save validates and atomically writes st.
func (s *Store) Save(st model.State) error {
	data, err := Encode(st)
	if err != nil {
		return err
	}
	return writeAtomic(s.path, data)
}

// Recover moves an unreadable data file aside (never deletes it) so a fresh
// state can be saved. It returns the new location, or "" if no file existed.
func (s *Store) Recover() (string, error) {
	if _, err := os.Stat(s.path); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	dst := fmt.Sprintf("%s.corrupt-%s", s.path, s.now().UTC().Format("20060102T150405Z"))
	for i := 1; ; i++ {
		if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
			break
		}
		dst = fmt.Sprintf("%s.corrupt-%s-%d", s.path, s.now().UTC().Format("20060102T150405Z"), i)
	}
	if err := os.Rename(s.path, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// Encode validates st and returns indented JSON at CurrentVersion.
func Encode(st model.State) ([]byte, error) {
	if err := st.Validate(); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(envelope{Version: CurrentVersion, State: st}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Decode parses, migrates and validates a data document. It returns the
// version the document had on disk.
func Decode(raw []byte) (model.State, int, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return model.State{}, 0, fmt.Errorf("%w: %v", ErrCorrupt, orNull(err))
	}
	from := 0 // no "version" field: legacy unversioned document
	if v, ok := doc["version"]; ok {
		if err := json.Unmarshal(v, &from); err != nil || from < 1 {
			return model.State{}, 0, fmt.Errorf("%w: bad version field %s", ErrCorrupt, v)
		}
	}
	if from > CurrentVersion {
		return model.State{}, from, fmt.Errorf("%w (file v%d, this build v%d)", ErrNewerVersion, from, CurrentVersion)
	}
	for v := from; v < CurrentVersion; v++ {
		step, ok := migrations[v]
		if !ok {
			return model.State{}, from, fmt.Errorf("%w: no migration from v%d", ErrCorrupt, v)
		}
		var err error
		if doc, err = step(doc); err != nil {
			return model.State{}, from, fmt.Errorf("migrate v%d to v%d: %w", v, v+1, err)
		}
	}
	delete(doc, "version")
	body, err := json.Marshal(doc)
	if err != nil {
		return model.State{}, from, err
	}
	// Absent fields keep their defaults; unknown fields are rejected so
	// they are never silently dropped on the next save.
	st := model.DefaultState()
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&st); err != nil {
		return model.State{}, from, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	// Normalize nil collections produced by explicit JSON nulls.
	if st.Timers == nil {
		st.Timers = []model.Timer{}
	}
	if st.Stopwatches == nil {
		st.Stopwatches = []model.Stopwatch{}
	}
	if st.Alarms == nil {
		st.Alarms = []model.Alarm{}
	}
	if st.World == nil {
		st.World = []model.WorldClock{}
	}
	if err := st.Validate(); err != nil {
		return model.State{}, from, err
	}
	return st, from, nil
}

func orNull(err error) any {
	if err == nil {
		return "document is not a JSON object"
	}
	return err
}

// migration upgrades a document from version N (key) to N+1.
type migration func(doc map[string]json.RawMessage) (map[string]json.RawMessage, error)

var migrations = map[int]migration{
	// v0 (unversioned) -> v1: same field layout; the version stamp is added
	// on save and missing fields take their defaults on decode.
	0: func(doc map[string]json.RawMessage) (map[string]json.RawMessage, error) { return doc, nil },
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxFileSize {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrCorrupt, maxFileSize)
	}
	return b, nil
}

// writeAtomic writes data to a temp file in the same directory, syncs it and
// renames it over path. os.Rename replaces an existing file on Linux, macOS
// and Windows (MoveFileEx with REPLACE_EXISTING). The directory is synced
// best-effort on non-Windows systems.
func writeAtomic(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	syncDir(dir)
	return nil
}
