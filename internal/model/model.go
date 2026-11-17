// Package model defines MAIClock's persisted domain types (timers,
// stopwatches, alarms, world clocks and settings), their defaults and their
// validation. It is pure data and has no I/O; see package storage for
// persistence and package scheduler (Phase 3) for runtime behavior.
package model

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"unicode"
	"unicode/utf8"

	// Embed the IANA time zone database so world-clock validation behaves
	// the same on systems without zoneinfo (notably Windows).
	_ "time/tzdata"
)

// ErrInvalid is wrapped by every validation failure.
var ErrInvalid = errors.New("invalid data")

// ErrLimit is returned when adding an item would exceed a configured limit.
var ErrLimit = errors.New("limit reached")

const (
	maxLabelRunes = 64
	maxIDLen      = 64
	maxSoundIDLen = 32
)

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// NewID returns a random 128-bit hex identifier.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("model: crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

func validateID(field, id string) error {
	if id == "" || len(id) > maxIDLen {
		return invalid("%s: id must be 1-%d bytes", field, maxIDLen)
	}
	for _, r := range id {
		if r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_') {
			return invalid("%s: id %q has unsupported characters", field, id)
		}
	}
	return nil
}

func validateText(field, s string, max int, required bool) error {
	if !utf8.ValidString(s) {
		return invalid("%s: not valid UTF-8", field)
	}
	if required && s == "" {
		return invalid("%s: must not be empty", field)
	}
	if utf8.RuneCountInString(s) > max {
		return invalid("%s: longer than %d characters", field, max)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return invalid("%s: contains control characters", field)
		}
	}
	return nil
}

// validateSoundID accepts "" (default sound) or a short [a-z0-9_-] name.
func validateSoundID(field, s string) error {
	if len(s) > maxSoundIDLen {
		return invalid("%s: longer than %d bytes", field, maxSoundIDLen)
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return invalid("%s: %q has unsupported characters", field, s)
		}
	}
	return nil
}

func checkUniqueIDs(kind string, ids []string) error {
	seen := make(map[string]struct{}, len(ids))
	for i, id := range ids {
		if err := validateID(fmt.Sprintf("%s[%d]", kind, i), id); err != nil {
			return err
		}
		if _, dup := seen[id]; dup {
			return invalid("%s[%d]: duplicate id %q", kind, i, id)
		}
		seen[id] = struct{}{}
	}
	return nil
}
