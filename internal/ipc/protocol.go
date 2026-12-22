// Package ipc connects the background daemon, CLI invocations, and the
// on-demand GUI process over local IPC, and provides single-instance locking.
//
// Wire messages are single-line newline-delimited JSON objects bounded by
// MaxMessageSize. Every connection must present the per-session 256-bit
// bearer token stored in <dir>/daemon.json (owner-only permissions) and, on
// Linux, FreeBSD, and macOS Unix sockets, pass kernel peer-credential checks.
package ipc

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"maiclock/internal/autostart"
	"maiclock/internal/model"
	"maiclock/internal/scheduler"
)

// MaxMessageSize caps any single IPC request, response, or event line.
const MaxMessageSize = 1 << 20 // 1 MiB

// Command names handled by the daemon IPC server.
const (
	CmdPing      = "ping"
	CmdStatus    = "status"
	CmdGetState  = "get_state"
	CmdShow      = "show"
	CmdHide      = "hide"
	CmdQuit      = "quit"
	CmdStopSound = "stop_sound"
	CmdTestSound = "test_sound"
	CmdSubscribe = "subscribe"

	CmdTimerAdd     = "timer.add"
	CmdTimerStart   = "timer.start"
	CmdTimerPause   = "timer.pause"
	CmdTimerResume  = "timer.resume"
	CmdTimerToggle  = "timer.toggle"
	CmdTimerRestart = "timer.restart"
	CmdTimerReset   = "timer.reset"
	CmdTimerDelete  = "timer.delete"
	CmdTimerEdit    = "timer.edit"

	CmdStopwatchAdd    = "stopwatch.add"
	CmdStopwatchStart  = "stopwatch.start"
	CmdStopwatchPause  = "stopwatch.pause"
	CmdStopwatchToggle = "stopwatch.toggle"
	CmdStopwatchLap    = "stopwatch.lap"
	CmdStopwatchReset  = "stopwatch.reset"
	CmdStopwatchDelete = "stopwatch.delete"
	CmdStopwatchEdit   = "stopwatch.edit"

	CmdAlarmAdd    = "alarm.add"
	CmdAlarmToggle = "alarm.toggle"
	CmdAlarmEdit   = "alarm.edit"
	CmdAlarmDelete = "alarm.delete"

	CmdWorldAdd    = "world.add"
	CmdWorldEdit   = "world.edit"
	CmdWorldDelete = "world.delete"

	CmdSettingsUpdate = "settings.update"
)

// Machine-readable error codes returned in Response.Code.
const (
	CodeUnauthorized = "unauthorized"
	CodeInvalid      = "invalid"
	CodeLimit        = "limit"
	CodeNotFound     = "not_found"
	CodeState        = "state"
	CodeUnsupported  = "unsupported"
	CodeInternal     = "internal"
)

var (
	// ErrUnauthorized indicates missing/invalid token or mismatched OS peer credentials.
	ErrUnauthorized = errors.New("ipc: unauthorized")
	// ErrAlreadyRunning is returned by AcquireLock when another instance holds the lock.
	ErrAlreadyRunning = errors.New("ipc: another instance is already running")
	// ErrNotRunning is returned when no active daemon can be reached.
	ErrNotRunning = errors.New("ipc: daemon is not running")
	// ErrInsecureRuntime is returned when runtime directory, socket, or metadata permissions are unsafe.
	ErrInsecureRuntime = errors.New("ipc: insecure runtime directory or file permissions")
	// ErrOversized is returned when an IPC message exceeds MaxMessageSize.
	ErrOversized = errors.New("ipc: message exceeds size limit")
	// ErrClosed is returned when operations run against a closed IPC server or client.
	ErrClosed = errors.New("ipc: closed")
	// ErrUnsupported indicates a requested host-platform feature is unsupported in this environment.
	ErrUnsupported = errors.New("ipc: unsupported")
)

// RemoteError preserves the daemon's structured error category across IPC.
type RemoteError struct {
	Code    string
	Message string
	base    error
}

func (e *RemoteError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func (e *RemoteError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.base
}

// EncodeError maps a domain or IPC error into a wire error code and message.
func EncodeError(err error) (code, msg string) {
	if err == nil {
		return "", ""
	}
	switch {
	case errors.Is(err, ErrUnauthorized):
		return CodeUnauthorized, err.Error()
	case errors.Is(err, model.ErrLimit):
		return CodeLimit, err.Error()
	case errors.Is(err, model.ErrInvalid):
		return CodeInvalid, err.Error()
	case errors.Is(err, scheduler.ErrNotFound):
		return CodeNotFound, err.Error()
	case errors.Is(err, scheduler.ErrState):
		return CodeState, err.Error()
	case errors.Is(err, autostart.ErrUnsupported):
		return CodeUnsupported, err.Error()
	default:
		return CodeInternal, err.Error()
	}
}

// DecodeError reconstructs an error matching sentinel errors via errors.Is.
func DecodeError(code, msg string) error {
	if msg == "" {
		msg = "ipc error"
	}
	var base error
	switch code {
	case CodeUnauthorized:
		base = ErrUnauthorized
	case CodeInvalid:
		base = model.ErrInvalid
	case CodeLimit:
		base = model.ErrLimit
	case CodeNotFound:
		base = scheduler.ErrNotFound
	case CodeState:
		base = scheduler.ErrState
	case CodeUnsupported:
		base = ErrUnsupported
	}
	return &RemoteError{Code: code, Message: msg, base: base}
}

// Request is an authenticated IPC command envelope.
type Request struct {
	Token   string          `json:"token"`
	Command string          `json:"command"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response is the daemon's reply to a Request.
type Response struct {
	OK    bool            `json:"ok"`
	Code  string          `json:"code,omitempty"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// StatusPayload is returned by CmdStatus.
type StatusPayload struct {
	Version            string    `json:"version"`
	PID                int       `json:"pid"`
	WindowOpen         bool      `json:"window_open"`
	RunningTimers      int       `json:"running_timers"`
	PausedTimers       int       `json:"paused_timers"`
	FinishedTimers     int       `json:"finished_timers"`
	TotalTimers        int       `json:"total_timers"`
	EnabledAlarms      int       `json:"enabled_alarms"`
	TotalAlarms        int       `json:"total_alarms"`
	RunningStopwatches int       `json:"running_stopwatches"`
	SoundPlaying       bool      `json:"sound_playing"`
	NextDeadline       time.Time `json:"next_deadline,omitempty"`
	Revision           uint64    `json:"revision"`
}

// Capabilities describes optional host-platform capabilities reported by the daemon.
type Capabilities struct {
	AutostartSupported bool   `json:"autostart_supported"`
	AutostartMethod    string `json:"autostart_method,omitempty"`
	AutostartNote      string `json:"autostart_note,omitempty"`
}

// StateSnapshot is returned by CmdGetState and mutation commands.
type StateSnapshot struct {
	State        model.State  `json:"state"`
	Revision     uint64       `json:"revision"`
	ServerNow    time.Time    `json:"server_now"`
	NextDeadline time.Time    `json:"next_deadline,omitempty"`
	WindowOpen   bool         `json:"window_open"`
	SoundPlaying bool         `json:"sound_playing"`
	Capabilities Capabilities `json:"capabilities,omitempty"`
}

// IDParams targets a single timer, stopwatch, alarm, or world clock by ID.
type IDParams struct {
	ID string `json:"id"`
}

// TimerAddParams configures a new countdown timer.
type TimerAddParams struct {
	Label            string        `json:"label,omitempty"`
	Total            time.Duration `json:"total"`
	SoundID          string        `json:"sound_id,omitempty"`
	StartImmediately bool          `json:"start_immediately,omitempty"`
}

// TimerEditParams updates mutable fields on a timer.
type TimerEditParams struct {
	ID      string         `json:"id"`
	Label   *string        `json:"label,omitempty"`
	Total   *time.Duration `json:"total,omitempty"`
	SoundID *string        `json:"sound_id,omitempty"`
}

// StopwatchAddParams configures a new stopwatch.
type StopwatchAddParams struct {
	Label            string `json:"label,omitempty"`
	StartImmediately bool   `json:"start_immediately,omitempty"`
}

// StopwatchEditParams renames an existing stopwatch.
type StopwatchEditParams struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// AlarmAddParams configures a new alarm.
type AlarmAddParams struct {
	Label   string     `json:"label,omitempty"`
	Hour    int        `json:"hour"`
	Minute  int        `json:"minute"`
	Days    model.Days `json:"days,omitempty"`
	Enabled *bool      `json:"enabled,omitempty"`
	SoundID string     `json:"sound_id,omitempty"`
}

// AlarmToggleParams enables, disables, or toggles an alarm.
type AlarmToggleParams struct {
	ID      string `json:"id"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// AlarmEditParams updates fields on an existing alarm.
type AlarmEditParams struct {
	ID      string      `json:"id"`
	Label   *string     `json:"label,omitempty"`
	Hour    *int        `json:"hour,omitempty"`
	Minute  *int        `json:"minute,omitempty"`
	Days    *model.Days `json:"days,omitempty"`
	Enabled *bool       `json:"enabled,omitempty"`
	SoundID *string     `json:"sound_id,omitempty"`
}

// WorldAddParams configures a new world clock entry.
type WorldAddParams struct {
	City    string `json:"city"`
	Country string `json:"country,omitempty"`
	TZ      string `json:"tz"`
}

// WorldEditParams updates fields on a world clock entry.
type WorldEditParams struct {
	ID      string  `json:"id"`
	City    *string `json:"city,omitempty"`
	Country *string `json:"country,omitempty"`
	TZ      *string `json:"tz,omitempty"`
}

// TestSoundParams plays a sample alert sound through the daemon audio player.
type TestSoundParams struct {
	SoundID string `json:"sound_id,omitempty"`
	Volume  *int   `json:"volume,omitempty"`
}

// EventKind identifies daemon push events sent to subscribed IPC clients.
type EventKind string

const (
	EventStateChanged   EventKind = "state_changed"
	EventDeadline       EventKind = "deadline"
	EventWindowFocus    EventKind = "window_focus"
	EventWindowClose    EventKind = "window_close"
	EventDaemonStopping EventKind = "daemon_stopping"
)

// NotificationEvent is pushed over CmdSubscribe streams.
type NotificationEvent struct {
	Kind         EventKind      `json:"kind"`
	Revision     uint64         `json:"revision,omitempty"`
	DeadlineKind scheduler.Kind `json:"deadline_kind,omitempty"`
	ItemID       string         `json:"item_id,omitempty"`
	Timestamp    time.Time      `json:"timestamp"`
}

// DecodeParams unmarshals raw JSON parameters into dst, rejecting trailing bytes.
func DecodeParams(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		return fmt.Errorf("%w: missing parameters", model.ErrInvalid)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("%w: invalid parameters: %v", model.ErrInvalid, err)
	}
	return nil
}
