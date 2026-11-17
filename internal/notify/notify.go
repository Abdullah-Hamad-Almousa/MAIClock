// Package notify sends native desktop notifications for MAIClock timer and
// alarm events.
//
// It wraps github.com/gen2brain/beeep (v0.12.0) using beeep.Notify rather than
// beeep.Alert. On Unix, beeep.Alert calls beeep.Beep, which tries /dev/tty or
// external CLI audio tools and fails in a background daemon without a TTY; on
// macOS and Windows it plays an OS default chime in addition to our custom audio.
// Keeping notifications silent lets package audio own alert sound and volume.
//
// # Verified platform behavior and limitations (beeep v0.12.0)
//
// All desktop targets build with CGO_ENABLED=0 (Linux/BSD use godbus/dbus,
// macOS uses ebitengine/purego, Windows uses go-toast/COM and win32 APIs):
//
//   - Linux / BSD: Connects to the session D-Bus (org.freedesktop.Notifications)
//     and falls back to notify-send or kdialog. []byte PNG icons are sent via the
//     D-Bus image-data hint or cached under os.UserCacheDir()/beeep for CLI
//     fallbacks. Requires a running notification daemon on the desktop session.
//   - macOS: Uses NSUserNotificationCenter via purego. When run outside a .app
//     bundle (no CFBundleIdentifier), beeep temporarily swizzles
//     NSBundle.bundleIdentifier to "com.apple.Terminal", polls
//     deliveredNotifications for up to 2s, and falls back to osascript. Proper
//     app attribution and Notification Center settings require a packaged .app
//     bundle (Phase 11). Not verified on macOS hardware from this Linux host.
//   - Windows: On Windows 10/11 (CurrentMajorVersionNumber == 10), writes
//     AppUserModelId metadata under HKCU\Software\Classes\AppUserModelId\<Name>,
//     pushes a WinRT toast via COM (with PowerShell fallback), and sleeps 100ms.
//     Older Windows versions use tray balloon notifications and require a valid
//     PNG icon file. Not verified on Windows hardware from this Linux host.
package notify

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gen2brain/beeep"
)

// DefaultAppName is the application name passed to OS notification centers
// when Config.AppName is empty.
const DefaultAppName = "MAIClock"

// ErrInvalidNotice is wrapped when a Notice or notifier configuration is invalid.
var ErrInvalidNotice = errors.New("notify: invalid notice")

// Notice holds the title and optional body text of a desktop notification.
type Notice struct {
	Title string
	Body  string
}

// Validate checks that n contains valid UTF-8, has at least one non-empty
// field, and contains no disallowed control characters ('\n' is permitted in Body).
func (n Notice) Validate() error {
	if strings.TrimSpace(n.Title) == "" && strings.TrimSpace(n.Body) == "" {
		return fmt.Errorf("%w: title and body are both empty", ErrInvalidNotice)
	}
	if err := validateField("title", n.Title, false); err != nil {
		return err
	}
	return validateField("body", n.Body, true)
}

func validateField(name, s string, allowNewline bool) error {
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: %s is not valid UTF-8", ErrInvalidNotice, name)
	}
	for _, r := range s {
		if allowNewline && r == '\n' {
			continue
		}
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: %s contains control characters", ErrInvalidNotice, name)
		}
	}
	return nil
}

// Notifier delivers desktop notifications.
type Notifier interface {
	Notify(n Notice) error
}

// SendFunc delivers a notification for appName. If nil in Config, the package
// uses beeep.Notify serialized with a mutex (because beeep.AppName is global).
type SendFunc func(appName, title, body string, icon any) error

// Config configures a DesktopNotifier.
type Config struct {
	AppName string   // defaults to DefaultAppName
	Icon    any      // nil, "", file path / stock icon string, or PNG []byte
	Send    SendFunc // optional test hook; nil uses beeep.Notify
}

// DesktopNotifier sends desktop notifications via beeep or a test SendFunc.
type DesktopNotifier struct {
	appName string
	icon    any
	send    SendFunc
}

// New validates cfg and returns a ready DesktopNotifier.
func New(cfg Config) (*DesktopNotifier, error) {
	appName := strings.TrimSpace(cfg.AppName)
	if appName == "" {
		appName = DefaultAppName
	} else if err := validateField("app_name", appName, false); err != nil {
		return nil, err
	}

	var icon any
	switch v := cfg.Icon.(type) {
	case nil:
		// Normalize nil to "" because beeep.Notify rejects nil as an unsupported type.
		icon = ""
	case string:
		icon = v
	case []byte:
		icon = slices.Clone(v)
	default:
		return nil, fmt.Errorf("%w: unsupported icon type %T (want string or []byte)", ErrInvalidNotice, cfg.Icon)
	}

	send := cfg.Send
	if send == nil {
		send = defaultSend
	}

	return &DesktopNotifier{
		appName: appName,
		icon:    icon,
		send:    send,
	}, nil
}

// Notify validates n and dispatches it through the configured sender.
func (d *DesktopNotifier) Notify(n Notice) error {
	if d == nil || d.send == nil {
		return fmt.Errorf("%w: notifier is not initialized", ErrInvalidNotice)
	}
	if err := n.Validate(); err != nil {
		return err
	}
	if err := d.send(d.appName, n.Title, n.Body, d.icon); err != nil {
		return fmt.Errorf("notify: %w", err)
	}
	return nil
}

var beeepMu sync.Mutex

func defaultSend(appName, title, body string, icon any) error {
	beeepMu.Lock()
	defer beeepMu.Unlock()

	beeep.AppName = appName
	return beeep.Notify(title, body, icon)
}

// Nop is a Notifier that validates notices and discards them.
type Nop struct{}

// Notify validates n without sending an OS notification.
func (Nop) Notify(n Notice) error {
	return n.Validate()
}

// ForTimerFinished builds a notification for a completed countdown timer.
func ForTimerFinished(label string, total time.Duration) Notice {
	label = strings.TrimSpace(label)
	title := "Timer finished"
	if label != "" {
		title = "Timer finished: " + label
	}
	body := "Countdown complete"
	if total > 0 {
		body = formatDuration(total) + " countdown complete"
	}
	return Notice{Title: title, Body: body}
}

// ForAlarmFired builds a notification for an alarm ringing on schedule.
func ForAlarmFired(label string, hour, minute int, use24h bool) Notice {
	label = strings.TrimSpace(label)
	title := "Alarm"
	if label != "" {
		title = "Alarm: " + label
	}
	return Notice{
		Title: title,
		Body:  formatClockTime(hour, minute, use24h),
	}
}

// ForAlarmMissed builds a notification for an alarm whose catch-up window elapsed.
func ForAlarmMissed(label string, scheduled time.Time, use24h bool) Notice {
	label = strings.TrimSpace(label)
	title := "Missed alarm"
	if label != "" {
		title = "Missed alarm: " + label
	}
	when := formatClockTime(scheduled.Hour(), scheduled.Minute(), use24h)
	return Notice{
		Title: title,
		Body:  fmt.Sprintf("Scheduled for %s (%s)", when, scheduled.Format("2006-01-02")),
	}
}

func formatClockTime(hour, minute int, use24h bool) string {
	if use24h {
		return fmt.Sprintf("%02d:%02d", hour, minute)
	}
	period := "AM"
	if hour >= 12 {
		period = "PM"
	}
	h12 := hour % 12
	if h12 == 0 {
		h12 = 12
	}
	return fmt.Sprintf("%d:%02d %s", h12, minute, period)
}

func formatDuration(d time.Duration) string {
	d = max(d.Round(time.Second), 0)
	h := int(d / time.Hour)
	m := int((d % time.Hour) / time.Minute)
	s := int((d % time.Minute) / time.Second)

	var parts []string
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%dh", h))
	}
	if m > 0 || (h > 0 && s > 0) {
		parts = append(parts, fmt.Sprintf("%dm", m))
	}
	if s > 0 || len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%ds", s))
	}
	return strings.Join(parts, " ")
}
