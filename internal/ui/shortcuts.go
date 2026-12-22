package ui

import (
	"runtime"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
)

// TabID identifies one of the four top-level tabs in the window shell.
type TabID uint8

const (
	TabTimer TabID = iota
	TabStopwatch
	TabAlarms
	TabWorld
)

// TabCount is the fixed number of navigation tabs.
const TabCount = 4

// String returns the display label for the tab.
func (t TabID) String() string {
	switch t {
	case TabTimer:
		return "Timer"
	case TabStopwatch:
		return "Stopwatch"
	case TabAlarms:
		return "Alarms"
	case TabWorld:
		return "World"
	default:
		return "Timer"
	}
}

// OverlayID identifies the modal sheet open over the window shell, if any.
type OverlayID uint8

const (
	OverlayNone OverlayID = iota
	OverlaySettings
	OverlayShortcuts
	OverlayHelp
	OverlayAbout
)

// String returns the display title for the overlay.
func (o OverlayID) String() string {
	switch o {
	case OverlaySettings:
		return "Settings"
	case OverlayShortcuts:
		return "Keyboard shortcuts"
	case OverlayHelp:
		return "Help"
	case OverlayAbout:
		return "About MAIClock"
	default:
		return ""
	}
}

// ActionKind identifies an intent produced by a keyboard shortcut or UI control.
type ActionKind uint8

const (
	ActionNone ActionKind = iota
	ActionSwitchTab
	ActionAdd
	ActionToggleStartPause
	ActionReset
	ActionDelete
	ActionLap
	ActionOpenSettings
	ActionOpenHelp
	ActionEscape
	ActionCloseWindow
	ActionQuitApp
	ActionSelectPrev
	ActionSelectNext
)

// Action represents a resolved UI shortcut action.
type Action struct {
	Kind ActionKind
	Tab  TabID
}

// ShortcutEntry describes a planned shortcut for display and documentation.
type ShortcutEntry struct {
	Keys        string
	Description string
}

var shortcutCatalog = []ShortcutEntry{
	{Keys: "Ctrl+1 .. Ctrl+4", Description: "Switch tabs (Timer, Stopwatch, Alarms, World)"},
	{Keys: "Ctrl+N", Description: "Add item in the active tab"},
	{Keys: "Space", Description: "Start or pause selected Timer / Stopwatch, or toggle Alarm"},
	{Keys: "R", Description: "Reset selected Timer or Stopwatch"},
	{Keys: "Del / Backspace", Description: "Delete selected item"},
	{Keys: "L", Description: "Record lap on selected Stopwatch"},
	{Keys: "Up / Down", Description: "Select previous or next item"},
	{Keys: "Ctrl+,", Description: "Open Settings"},
	{Keys: "F1", Description: "Open Help"},
	{Keys: "Esc", Description: "Close menu/dialog, or close window"},
	{Keys: "Ctrl+Q / Ctrl+W", Description: "Close window (keep daemon running)"},
	{Keys: "Ctrl+Shift+Q", Description: "Quit MAIClock daemon"},
}

// ShortcutCatalogForOS returns a copy of the planned keyboard shortcut table
// formatted for the given runtime.GOOS ("darwin" displays Cmd+; others Ctrl+).
func ShortcutCatalogForOS(goos string) []ShortcutEntry {
	out := make([]ShortcutEntry, len(shortcutCatalog))
	copy(out, shortcutCatalog)
	if goos == "darwin" {
		for i := range out {
			out[i].Keys = strings.ReplaceAll(out[i].Keys, "Ctrl+", "Cmd+")
		}
	}
	return out
}

// ShortcutCatalog returns a copy of the planned keyboard shortcut table for the
// current operating system.
func ShortcutCatalog() []ShortcutEntry {
	return ShortcutCatalogForOS(runtime.GOOS)
}

// MatchShortcut translates a Gio key event into a shell Action.
// When inputFocused is true (such as inside a text editor), single-key
// shortcuts without modifiers are suppressed while global modifier/function
// shortcuts continue to apply.
func MatchShortcut(ev key.Event, inputFocused bool) Action {
	if ev.State != key.Press {
		return Action{}
	}

	hasPrimary := ev.Modifiers&(key.ModCtrl|key.ModCommand) != 0
	hasShift := ev.Modifiers&key.ModShift != 0
	hasAlt := ev.Modifiers&key.ModAlt != 0
	hasSuper := ev.Modifiers&key.ModSuper != 0

	if ev.Name == key.NameEscape && ev.Modifiers == 0 {
		return Action{Kind: ActionEscape}
	}
	if ev.Name == key.NameF1 && ev.Modifiers == 0 {
		return Action{Kind: ActionOpenHelp}
	}

	if hasPrimary && !hasAlt && !hasSuper {
		switch ev.Name {
		case "Q":
			if hasShift {
				return Action{Kind: ActionQuitApp}
			}
			return Action{Kind: ActionCloseWindow}
		case "W":
			if !hasShift {
				return Action{Kind: ActionCloseWindow}
			}
		case "1":
			if !hasShift {
				return Action{Kind: ActionSwitchTab, Tab: TabTimer}
			}
		case "2":
			if !hasShift {
				return Action{Kind: ActionSwitchTab, Tab: TabStopwatch}
			}
		case "3":
			if !hasShift {
				return Action{Kind: ActionSwitchTab, Tab: TabAlarms}
			}
		case "4":
			if !hasShift {
				return Action{Kind: ActionSwitchTab, Tab: TabWorld}
			}
		case "N":
			if !hasShift {
				return Action{Kind: ActionAdd}
			}
		case ",":
			if !hasShift {
				return Action{Kind: ActionOpenSettings}
			}
		}
		return Action{}
	}

	if inputFocused || hasPrimary || hasAlt || hasSuper {
		return Action{}
	}

	switch ev.Name {
	case key.NameSpace, " ":
		return Action{Kind: ActionToggleStartPause}
	case "R":
		return Action{Kind: ActionReset}
	case key.NameDeleteForward, key.NameDeleteBackward:
		return Action{Kind: ActionDelete}
	case "L":
		return Action{Kind: ActionLap}
	case key.NameUpArrow:
		return Action{Kind: ActionSelectPrev}
	case key.NameDownArrow:
		return Action{Kind: ActionSelectNext}
	}

	return Action{}
}

func globalKeyFilters() []event.Filter {
	mods := key.ModCtrl | key.ModCommand | key.ModShift | key.ModAlt | key.ModSuper
	return []event.Filter{
		key.Filter{Name: "1", Optional: mods},
		key.Filter{Name: "2", Optional: mods},
		key.Filter{Name: "3", Optional: mods},
		key.Filter{Name: "4", Optional: mods},
		key.Filter{Name: "N", Optional: mods},
		key.Filter{Name: "Q", Optional: mods},
		key.Filter{Name: "W", Optional: mods},
		key.Filter{Name: ",", Optional: mods},
		key.Filter{Name: "R", Optional: mods},
		key.Filter{Name: "L", Optional: mods},
		key.Filter{Name: key.NameSpace, Optional: mods},
		key.Filter{Name: " ", Optional: mods},
		key.Filter{Name: key.NameDeleteForward, Optional: mods},
		key.Filter{Name: key.NameDeleteBackward, Optional: mods},
		key.Filter{Name: key.NameUpArrow, Optional: mods},
		key.Filter{Name: key.NameDownArrow, Optional: mods},
		key.Filter{Name: key.NameF1, Optional: mods},
		key.Filter{Name: key.NameEscape, Optional: mods},
		key.Filter{Optional: mods},
	}
}
