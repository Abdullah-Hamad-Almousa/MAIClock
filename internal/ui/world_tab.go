package ui

import (
	"fmt"
	"image"
	"image/color"
	"sort"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"maiclock/assets"
	"maiclock/internal/ipc"
	"maiclock/internal/model"
)

const maxWorldSuggestions = 6

// CityEntry represents one searchable city/country/IANA time-zone entry.
type CityEntry struct {
	City    string
	Country string
	TZ      string
}

type worldCardWidgets struct {
	editBtn   widget.Clickable
	deleteBtn widget.Clickable
}

var (
	cityCatalogOnce sync.Once
	cityCatalog     []CityEntry
	cityCatalogErr  error
)

// LoadCityCatalog lazily reads and parses the embedded city/time-zone TSV on first call.
func LoadCityCatalog() ([]CityEntry, error) {
	cityCatalogOnce.Do(func() {
		raw, err := assets.CitiesData()
		if err != nil {
			cityCatalogErr = err
			return
		}
		lines := strings.Split(string(raw), "\n")
		entries := make([]CityEntry, 0, len(lines))
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.Split(line, "\t")
			if len(parts) != 3 {
				continue
			}
			city := strings.TrimSpace(parts[0])
			country := strings.TrimSpace(parts[1])
			tz := strings.TrimSpace(parts[2])
			if city == "" || tz == "" {
				continue
			}
			entries = append(entries, CityEntry{
				City:    city,
				Country: country,
				TZ:      tz,
			})
		}
		cityCatalog = entries
	})
	return cityCatalog, cityCatalogErr
}

// SearchCities filters and ranks embedded cities by query across City, Country,
// and IANA TZ, falling back to direct time.LoadLocation resolution when query
// names an explicit IANA zone not already in the matched results.
func SearchCities(query string, limit int) []CityEntry {
	if limit <= 0 {
		limit = maxWorldSuggestions
	}
	catalog, err := LoadCityCatalog()
	if err != nil {
		return nil
	}

	q := strings.TrimSpace(query)
	if q == "" {
		if len(catalog) > limit {
			return append([]CityEntry(nil), catalog[:limit]...)
		}
		return append([]CityEntry(nil), catalog...)
	}

	qLower := strings.ToLower(q)
	tokens := strings.Fields(qLower)

	type scoredEntry struct {
		entry CityEntry
		score int
	}
	var scored []scoredEntry
	hasExactTZ := false

	for _, e := range catalog {
		cityL := strings.ToLower(e.City)
		countryL := strings.ToLower(e.Country)
		tzL := strings.ToLower(e.TZ)
		tzNorm := strings.ReplaceAll(strings.ReplaceAll(tzL, "_", " "), "/", " ")

		score := 0
		matchedAll := true
		for _, tok := range tokens {
			tokScore := 0
			if strings.Contains(cityL, tok) {
				tokScore += 100
			}
			if strings.Contains(tzL, tok) || strings.Contains(tzNorm, tok) {
				tokScore += 60
			}
			if strings.Contains(countryL, tok) {
				tokScore += 40
			}
			if tokScore == 0 {
				matchedAll = false
				break
			}
			score += tokScore
		}
		if !matchedAll {
			continue
		}

		if cityL == qLower || tzL == qLower {
			score += 1000
		} else if strings.HasPrefix(cityL, qLower) {
			score += 500
		} else if countryL == qLower {
			score += 400
		} else if strings.HasPrefix(countryL, qLower) || strings.HasPrefix(tzL, qLower) {
			score += 250
		}

		if strings.EqualFold(e.TZ, q) {
			hasExactTZ = true
		}
		scored = append(scored, scoredEntry{entry: e, score: score})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		if scored[i].entry.City != scored[j].entry.City {
			return scored[i].entry.City < scored[j].entry.City
		}
		return scored[i].entry.TZ < scored[j].entry.TZ
	})

	out := make([]CityEntry, 0, min(limit, len(scored)+1))
	if !hasExactTZ && !strings.EqualFold(q, "Local") {
		if _, err := time.LoadLocation(q); err == nil {
			out = append(out, CityEntry{
				City: cityNameFromTZ(q),
				TZ:   q,
			})
		}
	}
	for _, s := range scored {
		if len(out) >= limit {
			break
		}
		out = append(out, s.entry)
	}
	return out
}

func cityNameFromTZ(tz string) string {
	idx := strings.LastIndex(tz, "/")
	if idx >= 0 && idx+1 < len(tz) {
		tz = tz[idx+1:]
	}
	return strings.ReplaceAll(tz, "_", " ")
}

// FormatUTCOffset formats an offset in seconds (such as +19800 for UTC+5:30 or
// +20700 for UTC+5:45) without truncating sub-hour offsets.
func FormatUTCOffset(offsetSeconds int) string {
	if offsetSeconds == 0 {
		return "UTC+0"
	}
	sign := "+"
	if offsetSeconds < 0 {
		sign = "-"
		offsetSeconds = -offsetSeconds
	}
	hours := offsetSeconds / 3600
	mins := (offsetSeconds % 3600) / 60
	if mins == 0 {
		return fmt.Sprintf("UTC%s%d", sign, hours)
	}
	return fmt.Sprintf("UTC%s%d:%02d", sign, hours, mins)
}

func formatOffsetDelta(deltaSeconds int) string {
	if deltaSeconds == 0 {
		return "0h"
	}
	sign := "+"
	if deltaSeconds < 0 {
		sign = "-"
		deltaSeconds = -deltaSeconds
	}
	hours := deltaSeconds / 3600
	mins := (deltaSeconds % 3600) / 60
	if mins == 0 {
		return fmt.Sprintf("%s%dh", sign, hours)
	}
	if hours == 0 {
		return fmt.Sprintf("%s%dm", sign, mins)
	}
	return fmt.Sprintf("%s%dh%dm", sign, hours, mins)
}

// FormatWorldClockDisplay formats local time, zone/UTC offset subtitle, and relative
// calendar day/delta against refLoc (defaulting to time.Local if nil).
func FormatWorldClockDisplay(wc model.WorldClock, now time.Time, refLoc *time.Location, use24h bool) (timeText, subtitleText, dayRelText string, err error) {
	loc, err := wc.Location()
	if err != nil {
		return "--:--", wc.TZ, "", err
	}
	if refLoc == nil {
		refLoc = time.Local
	}

	localNow := now.In(loc)
	refNow := now.In(refLoc)

	if use24h {
		timeText = localNow.Format("15:04")
	} else {
		timeText = localNow.Format("3:04 PM")
	}

	abbr, offset := localNow.Zone()
	subtitleText = fmt.Sprintf("%s · %s (%s)", wc.TZ, abbr, FormatUTCOffset(offset))

	ly, lm, ld := localNow.Date()
	ry, rm, rd := refNow.Date()
	localDay := time.Date(ly, lm, ld, 0, 0, 0, 0, time.UTC)
	refDay := time.Date(ry, rm, rd, 0, 0, 0, 0, time.UTC)
	diffDays := int(localDay.Sub(refDay) / (24 * time.Hour))

	var dayWord string
	switch diffDays {
	case 0:
		dayWord = "Today"
	case 1:
		dayWord = "Tomorrow"
	case -1:
		dayWord = "Yesterday"
	default:
		dayWord = fmt.Sprintf("%+dd", diffDays)
	}

	_, refOffset := refNow.Zone()
	deltaSec := offset - refOffset
	if deltaSec == 0 {
		dayRelText = dayWord
	} else {
		dayRelText = fmt.Sprintf("%s · %s", dayWord, formatOffsetDelta(deltaSec))
	}
	return timeText, subtitleText, dayRelText, nil
}

func (s *Shell) initWorldTabWidgets() {
	s.worldSearchEditor.SingleLine = true
	s.worldSearchEditor.Submit = true
	s.worldSearchEditor.MaxLen = maxTimerLabelRunes

	s.worldCityEditor.SingleLine = true
	s.worldCityEditor.Submit = true
	s.worldCityEditor.MaxLen = maxTimerLabelRunes

	s.worldCountryEditor.SingleLine = true
	s.worldCountryEditor.Submit = true
	s.worldCountryEditor.MaxLen = maxTimerLabelRunes

	s.worldTZEditor.SingleLine = true
	s.worldTZEditor.Submit = true
	s.worldTZEditor.MaxLen = maxTimerLabelRunes

	s.worldEditCityEditor.SingleLine = true
	s.worldEditCityEditor.Submit = true
	s.worldEditCityEditor.MaxLen = maxTimerLabelRunes

	s.worldEditCountryEditor.SingleLine = true
	s.worldEditCountryEditor.Submit = true
	s.worldEditCountryEditor.MaxLen = maxTimerLabelRunes

	s.worldEditTZEditor.SingleLine = true
	s.worldEditTZEditor.Submit = true
	s.worldEditTZEditor.MaxLen = maxTimerLabelRunes
}

func (s *Shell) ensureWorldCards(n int) {
	if cap(s.worldCards) < n {
		next := make([]worldCardWidgets, n)
		copy(next, s.worldCards)
		s.worldCards = next
		return
	}
	s.worldCards = s.worldCards[:n]
}

// SetWorldSearchQuery updates the search input on the World tab.
func (s *Shell) SetWorldSearchQuery(q string) {
	s.worldSearchEditor.SetText(q)
}

// WorldSuggestions returns up to limit matching cities for the current search query.
func (s *Shell) WorldSuggestions(limit int) []CityEntry {
	return SearchCities(s.worldSearchEditor.Text(), limit)
}

// SetWorldCustomInput switches to custom zone entry mode and populates City, Country, and TZ.
func (s *Shell) SetWorldCustomInput(city, country, tz string) {
	s.worldCustomMode = true
	s.worldCityEditor.SetText(city)
	s.worldCountryEditor.SetText(country)
	s.worldTZEditor.SetText(tz)
}

// SetWorldEditInput populates the inline edit fields for the currently edited world clock.
func (s *Shell) SetWorldEditInput(city, country, tz string) {
	s.worldEditCityEditor.SetText(city)
	s.worldEditCountryEditor.SetText(country)
	s.worldEditTZEditor.SetText(tz)
}

func (s *Shell) hasWorldCustomInput() bool {
	return strings.TrimSpace(s.worldCityEditor.Text()) != "" ||
		strings.TrimSpace(s.worldTZEditor.Text()) != ""
}

// AddWorldFromSuggestion adds the idx-th currently matching suggestion via CmdWorldAdd.
func (s *Shell) AddWorldFromSuggestion(idx int) bool {
	snap, _ := s.Snapshot()
	if msg := limitMessage(snap.State, TabWorld); msg != "" {
		s.lastError = msg
		return false
	}
	matches := s.WorldSuggestions(maxWorldSuggestions)
	if idx < 0 || idx >= len(matches) {
		s.lastError = fmt.Errorf("%w: no matching city or time zone", model.ErrInvalid).Error()
		return false
	}
	entry := matches[idx]
	if !s.dispatchCmd(ipc.CmdWorldAdd, ipc.WorldAddParams{
		City:    entry.City,
		Country: entry.Country,
		TZ:      entry.TZ,
	}) {
		return false
	}
	s.worldSearchEditor.SetText("")
	s.clearFocusPending = true
	return true
}

func validateWorldFields(rawCity, rawCountry, rawTZ string) (city, country, tz string, err error) {
	city, err = ValidateTimerLabel(rawCity)
	if err != nil {
		return "", "", "", err
	}
	if city == "" {
		return "", "", "", fmt.Errorf("%w: city is required", model.ErrInvalid)
	}
	country, err = ValidateTimerLabel(rawCountry)
	if err != nil {
		return "", "", "", err
	}
	tz = strings.TrimSpace(rawTZ)
	if tz == "" || strings.EqualFold(tz, "Local") {
		return "", "", "", fmt.Errorf("%w: enter an explicit IANA time zone (e.g. Europe/Istanbul)", model.ErrInvalid)
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return "", "", "", fmt.Errorf("%w: unknown IANA time zone %q", model.ErrInvalid, tz)
	}
	return city, country, tz, nil
}

// SubmitCustomWorldClock validates custom City, Country, and IANA TZ fields and dispatches CmdWorldAdd.
func (s *Shell) SubmitCustomWorldClock() bool {
	snap, _ := s.Snapshot()
	if msg := limitMessage(snap.State, TabWorld); msg != "" {
		s.lastError = msg
		return false
	}
	city, country, tz, err := validateWorldFields(
		s.worldCityEditor.Text(),
		s.worldCountryEditor.Text(),
		s.worldTZEditor.Text(),
	)
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	if !s.dispatchCmd(ipc.CmdWorldAdd, ipc.WorldAddParams{
		City:    city,
		Country: country,
		TZ:      tz,
	}) {
		return false
	}
	s.worldCityEditor.SetText("")
	s.worldCountryEditor.SetText("")
	s.worldTZEditor.SetText("")
	s.worldCustomMode = false
	s.clearFocusPending = true
	return true
}

// BeginWorldEdit opens inline editing for the world clock identified by id.
func (s *Shell) BeginWorldEdit(id string) {
	snap, _ := s.Snapshot()
	for _, wc := range snap.State.World {
		if wc.ID == id {
			s.editingWorldID = wc.ID
			s.worldEditCityEditor.SetText(wc.City)
			s.worldEditCountryEditor.SetText(wc.Country)
			s.worldEditTZEditor.SetText(wc.TZ)
			s.lastError = ""
			return
		}
	}
}

// CancelWorldEdit closes inline world clock editing without saving.
func (s *Shell) CancelWorldEdit() {
	s.editingWorldID = ""
	s.clearFocusPending = true
	s.lastError = ""
}

// SaveWorldEdit validates inline world clock edits and dispatches CmdWorldEdit.
func (s *Shell) SaveWorldEdit() bool {
	if s.editingWorldID == "" {
		return false
	}
	city, country, tz, err := validateWorldFields(
		s.worldEditCityEditor.Text(),
		s.worldEditCountryEditor.Text(),
		s.worldEditTZEditor.Text(),
	)
	if err != nil {
		s.lastError = err.Error()
		return false
	}
	if !s.dispatchCmd(ipc.CmdWorldEdit, ipc.WorldEditParams{
		ID:      s.editingWorldID,
		City:    &city,
		Country: &country,
		TZ:      &tz,
	}) {
		return false
	}
	s.editingWorldID = ""
	s.clearFocusPending = true
	return true
}

// WorldCardAction invokes "edit" or "delete" on the world clock identified by id.
func (s *Shell) WorldCardAction(id, action string) bool {
	snap, _ := s.Snapshot()
	for i, wc := range snap.State.World {
		if wc.ID == id {
			return s.performWorldCardAction(i, wc, action)
		}
	}
	return false
}

func (s *Shell) performWorldCardAction(idx int, wc model.WorldClock, action string) bool {
	s.setSelectedIndex(TabWorld, idx)
	switch action {
	case "edit":
		if s.editingWorldID == wc.ID {
			s.CancelWorldEdit()
		} else {
			s.BeginWorldEdit(wc.ID)
		}
		return true
	case "delete":
		if s.editingWorldID == wc.ID {
			s.editingWorldID = ""
		}
		return s.dispatchCmd(ipc.CmdWorldDelete, ipc.IDParams{ID: wc.ID})
	default:
		return false
	}
}

func (s *Shell) processWorldClicks(gtx layout.Context) {
	if s.worldCustomToggleBtn.Clicked(gtx) {
		s.worldCustomMode = !s.worldCustomMode
		s.lastError = ""
		s.clearFocusPending = true
	}
	for i := range s.worldSuggestionClicks {
		if s.worldSuggestionClicks[i].Clicked(gtx) {
			s.AddWorldFromSuggestion(i)
		}
	}
	if s.worldAddCustomBtn.Clicked(gtx) {
		s.SubmitCustomWorldClock()
	}
	if s.worldEditSaveBtn.Clicked(gtx) {
		s.SaveWorldEdit()
	}
	if s.worldEditCancelBtn.Clicked(gtx) {
		s.CancelWorldEdit()
	}

	snap, _ := s.Snapshot()
	world := snap.State.World
	for i := 0; i < len(world) && i < len(s.worldCards); i++ {
		wc := world[i]
		cw := &s.worldCards[i]
		if cw.editBtn.Clicked(gtx) {
			s.performWorldCardAction(i, wc, "edit")
		}
		if cw.deleteBtn.Clicked(gtx) {
			s.performWorldCardAction(i, wc, "delete")
		}
	}
}

func (s *Shell) hasFocusedWorldEditor(gtx layout.Context) bool {
	if gtx.Focused(&s.worldSearchEditor) {
		return true
	}
	if s.worldCustomMode {
		if gtx.Focused(&s.worldCityEditor) ||
			gtx.Focused(&s.worldCountryEditor) ||
			gtx.Focused(&s.worldTZEditor) {
			return true
		}
	}
	if s.editingWorldID != "" {
		if gtx.Focused(&s.worldEditCityEditor) ||
			gtx.Focused(&s.worldEditCountryEditor) ||
			gtx.Focused(&s.worldEditTZEditor) {
			return true
		}
	}
	return false
}

func (s *Shell) worldTabListCount(st model.State) int {
	if len(st.World) == 0 {
		return 2 // search/composer + empty state
	}
	return 1 + len(st.World)
}

func (s *Shell) layoutWorldListRow(gtx layout.Context, pal Palette, met Metrics, snap ipc.StateSnapshot, now time.Time, row int) layout.Dimensions {
	if row == 0 {
		return s.layoutWorldComposerCard(gtx, pal, met, snap.State, now)
	}
	if len(snap.State.World) == 0 {
		return s.layoutEmptyState(gtx, pal, met)
	}
	idx := row - 1
	s.ensureItemClicks(len(snap.State.World))
	s.ensureWorldCards(len(snap.State.World))
	selected := idx == s.SelectedIndex(TabWorld)
	return s.itemClicks[idx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return s.layoutWorldItemCard(gtx, pal, met, snap.State, now, idx, selected)
	})
}

func (s *Shell) layoutWorldComposerCard(gtx layout.Context, pal Palette, met Metrics, st model.State, now time.Time) layout.Dimensions {
	atLimit := len(st.World) >= st.Settings.MaxWorld
	modeBtnLabel := "Custom Zone"
	if s.worldCustomMode {
		modeBtnLabel = "Search Cities"
	}

	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(met.CardPad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		kids := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.Text, text.Start, 1, "Add World Clock")
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutPillButton(gtx, &s.worldCustomToggleBtn, true, pal.Elevated, pal.Text, pal.Border, met, modeBtnLabel)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		}

		if s.worldCustomMode {
			kids = append(kids,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.End}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return s.layoutLabeledEditor(gtx, pal, met, "City", &s.worldCityEditor, "e.g. Istanbul", func() {
								s.SubmitCustomWorldClock()
							})
						}),
						layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return s.layoutLabeledEditor(gtx, pal, met, "Country (optional)", &s.worldCountryEditor, "e.g. Turkey", func() {
								s.SubmitCustomWorldClock()
							})
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutLabeledEditor(gtx, pal, met, "IANA Time Zone", &s.worldTZEditor, "e.g. Europe/Istanbul or America/New_York", func() {
						s.SubmitCustomWorldClock()
					})
				}),
				layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					bg, fg := pal.Accent, pal.AccentFg
					if atLimit {
						bg, fg = pal.DisabledBg, pal.DisabledText
					}
					return s.layoutFullPillButton(gtx, &s.worldAddCustomBtn, !atLimit, bg, fg, color.NRGBA{}, met, "+ Add City")
				}),
			)
		} else {
			matches := s.WorldSuggestions(maxWorldSuggestions)
			kids = append(kids,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutLabeledEditor(gtx, pal, met, "Search City, Country, or IANA Zone", &s.worldSearchEditor, "e.g. Tokyo, India, Europe/London", func() {
						s.AddWorldFromSuggestion(0)
					})
				}),
				layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
			)
			if len(matches) == 0 {
				kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 2, "No matching cities. Enter an exact IANA zone (e.g. Pacific/Chatham) or switch to Custom Zone.")
				}))
			} else {
				for i := 0; i < len(matches) && i < maxWorldSuggestions; i++ {
					idx := i
					entry := matches[i]
					kids = append(kids,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.layoutWorldSuggestionRow(gtx, pal, met, entry, now, st.Settings.TimeFormat24h, atLimit, &s.worldSuggestionClicks[idx])
						}),
					)
					if i+1 < len(matches) {
						kids = append(kids, layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout))
					}
				}
			}
		}

		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
	call := m.Stop()

	sz := image.Point{X: gtx.Constraints.Max.X, Y: dims.Size.Y}
	radius := gtx.Dp(met.CornerRadius)
	fillRRect(gtx.Ops, sz, radius, pal.Surface)
	strokeRRect(gtx.Ops, sz, radius, 1, pal.Border)
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

func (s *Shell) layoutWorldSuggestionRow(
	gtx layout.Context,
	pal Palette,
	met Metrics,
	entry CityEntry,
	now time.Time,
	use24h bool,
	atLimit bool,
	click *widget.Clickable,
) layout.Dimensions {
	title := entry.City
	if entry.Country != "" {
		title = entry.City + ", " + entry.Country
	}
	sub := entry.TZ
	if loc, err := time.LoadLocation(entry.TZ); err == nil {
		localNow := now.In(loc)
		clockStr := localNow.Format("15:04")
		if !use24h {
			clockStr = localNow.Format("3:04 PM")
		}
		_, offset := localNow.Zone()
		sub = fmt.Sprintf("%s · %s (%s)", entry.TZ, clockStr, FormatUTCOffset(offset))
	}

	bg, fg := pal.AccentSoft, pal.Accent
	bdr := pal.Accent
	if atLimit {
		bg, fg, bdr = pal.DisabledBg, pal.DisabledText, pal.Border
	}

	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 6, Bottom: 6, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, title)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 1, sub)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.layoutPillButton(gtx, click, !atLimit, bg, fg, bdr, met, "+ Add")
			}),
		)
	})
	call := m.Stop()

	sz := image.Point{X: gtx.Constraints.Max.X, Y: dims.Size.Y}
	radius := gtx.Dp(met.CornerRadius)
	fillRRect(gtx.Ops, sz, radius, pal.Elevated)
	strokeRRect(gtx.Ops, sz, radius, 1, pal.Border)
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

func (s *Shell) layoutWorldItemCard(gtx layout.Context, pal Palette, met Metrics, st model.State, now time.Time, idx int, selected bool) layout.Dimensions {
	wc := st.World[idx]
	cw := &s.worldCards[idx]
	pad := met.CardPad
	if met.SlimCards {
		pad = unit.Dp(8)
	}

	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(pad).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if s.editingWorldID == wc.ID {
			return s.layoutWorldEditBody(gtx, pal, met, cw)
		}
		return s.layoutWorldActiveBody(gtx, pal, met, wc, now, st.Settings.TimeFormat24h, cw)
	})
	call := m.Stop()

	sz := image.Point{X: gtx.Constraints.Max.X, Y: dims.Size.Y}
	radius := gtx.Dp(met.CornerRadius)
	fillRRect(gtx.Ops, sz, radius, pal.Surface)
	borderCol := pal.Border
	borderW := float32(1)
	if selected {
		borderCol = pal.Accent
		borderW = 1.5
	}
	strokeRRect(gtx.Ops, sz, radius, borderW, borderCol)
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

func (s *Shell) layoutWorldActiveBody(gtx layout.Context, pal Palette, met Metrics, wc model.WorldClock, now time.Time, use24h bool, cw *worldCardWidgets) layout.Dimensions {
	timeStr, zoneSub, dayRel, _ := FormatWorldClockDisplay(wc, now, time.Local, use24h)
	city := wc.City
	if wc.Country != "" {
		city = wc.City + ", " + wc.Country
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.paintText(gtx, s.shaper.Bold, met.Subtitle, pal.Text, text.Start, 1, city)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.TextMuted, text.Start, 1, zoneSub)
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.paintText(gtx, s.shaper.Bold, met.Title, pal.Text, text.End, 1, timeStr)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if dayRel == "" {
								return layout.Dimensions{}
							}
							return s.paintText(gtx, s.shaper.Regular, met.Caption, pal.Accent, text.End, 1, dayRel)
						}),
					)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X}}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &cw.editBtn, true, pal.Elevated, pal.TextMuted, pal.Border, met, "Edit")
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &cw.deleteBtn, true, pal.Elevated, pal.Danger, pal.Border, met, "Del")
				}),
			)
		}),
	)
}

func (s *Shell) layoutWorldEditBody(gtx layout.Context, pal Palette, met Metrics, cw *worldCardWidgets) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.paintText(gtx, s.shaper.Bold, met.Body, pal.Text, text.Start, 1, "Edit World Clock")
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.End}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.layoutLabeledEditor(gtx, pal, met, "City", &s.worldEditCityEditor, "City", func() {
						s.SaveWorldEdit()
					})
				}),
				layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return s.layoutLabeledEditor(gtx, pal, met, "Country", &s.worldEditCountryEditor, "Country", func() {
						s.SaveWorldEdit()
					})
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutLabeledEditor(gtx, pal, met, "IANA Time Zone", &s.worldEditTZEditor, "e.g. Europe/Istanbul", func() {
				s.SaveWorldEdit()
			})
		}),
		layout.Rigid(layout.Spacer{Height: met.Gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.worldEditSaveBtn, true, pal.Accent, pal.AccentFg, color.NRGBA{}, met, "Save")
				}),
				layout.Rigid(layout.Spacer{Width: met.Gap}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &s.worldEditCancelBtn, true, pal.Elevated, pal.Text, pal.Border, met, "Cancel")
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X}}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutPillButton(gtx, &cw.deleteBtn, true, pal.Elevated, pal.Danger, pal.Border, met, "Del")
				}),
			)
		}),
	)
}
