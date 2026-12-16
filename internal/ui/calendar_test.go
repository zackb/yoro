package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/zackb/yoro/internal/model"
)

// TestWrapLinesPreservesBreaksAndWraps verifies a multi-line location both keeps
// its author line break and word-wraps long lines to width (no ellipsis), which
// is what the event detail pane relies on.
func TestWrapLinesPreservesBreaksAndWraps(t *testing.T) {
	const width = 30
	loc := "Newmark Theatre\n1111 SW Broadway, Portland, OR  97205, United States"

	lines := wrapLines(loc, width)
	if len(lines) < 3 {
		t.Fatalf("expected the long line to wrap into extra rows, got %d: %q", len(lines), lines)
	}
	if lines[0] != "Newmark Theatre" {
		t.Errorf("author line break not preserved; first row = %q", lines[0])
	}
	for _, l := range lines {
		if lipgloss.Width(l) > width {
			t.Errorf("row exceeds width %d: %q (%d)", width, l, lipgloss.Width(l))
		}
		if strings.Contains(l, "…") {
			t.Errorf("row was truncated with an ellipsis instead of wrapped: %q", l)
		}
	}
}

// TestToggleFetchesSkippedCalendar pins lazy toggle-on: enabling a collection
// skipped at load flips the checkbox immediately, fetches async, and rebuilds
// when the fetch lands.
func TestToggleFetchesSkippedCalendar(t *testing.T) {
	withShownPath(t)
	cals := testCals()
	if err := saveShown(map[string]bool{cals[1].ID: false}); err != nil {
		t.Fatal(err)
	}
	pane := newCalendarPane(DefaultTheme(), DefaultKeyMap(),
		fakeStore{cals: cals, skipped: map[string]bool{cals[1].ID: true}})
	pane.refresh()
	if pane.enabled[cals[1].ID] {
		t.Fatal("expected Personal unchecked from saved state")
	}

	pane.focus = focusLeft
	pane.sidebarIdx = 1
	cmd := pane.toggleCollection()
	if !pane.enabled[cals[1].ID] {
		t.Fatal("checkbox should flip optimistically")
	}
	if cmd == nil {
		t.Fatal("expected a fetch command for a skipped calendar")
	}
	if !pane.fetching[cals[1].ID] {
		t.Error("fetch not marked in flight")
	}
	// A second toggle cycle while in flight must not start another fetch.
	pane.toggleCollection()                         // off
	if cmd := pane.toggleCollection(); cmd != nil { // on again
		t.Error("duplicate fetch started while one is in flight")
	}

	res := cmd()
	msg, ok := res.(fetchDoneMsg)
	if !ok {
		t.Fatalf("cmd returned %T, want fetchDoneMsg", res)
	}
	if msg.err != nil {
		t.Fatalf("fetch failed: %v", msg.err)
	}
	if _, handled := pane.Update(msg); !handled {
		t.Fatal("fetchDoneMsg not handled")
	}
	if pane.fetching[cals[1].ID] {
		t.Error("fetch still marked in flight")
	}

	if _, handled := pane.Update(fetchDoneMsg{colID: cals[1].ID, err: errors.New("boom")}); !handled {
		t.Fatal("error fetchDoneMsg not handled")
	}
	if !strings.Contains(pane.status, "boom") {
		t.Errorf("status should report the error, got %q", pane.status)
	}
}

// TestToggleLoadedNeedsNoFetch confirms toggling a loaded collection (or off)
// issues no fetch command.
func TestToggleLoadedNeedsNoFetch(t *testing.T) {
	withShownPath(t)
	cals := testCals()
	pane := newCalendarPane(DefaultTheme(), DefaultKeyMap(), fakeStore{cals: cals})
	pane.refresh()
	pane.focus = focusLeft

	if cmd := pane.toggleCollection(); cmd != nil {
		t.Error("toggling off should not fetch")
	}
	if cmd := pane.toggleCollection(); cmd != nil {
		t.Error("toggling on a loaded calendar should not fetch")
	}
	if len(pane.fetching) != 0 {
		t.Errorf("nothing should be in flight: %v", pane.fetching)
	}
}

// TestDetailBodyShowsNotify confirms a managed VALARM renders on the EVENT tab
// as "10m before", and checks the trigger display mapping.
func TestDetailBodyShowsNotify(t *testing.T) {
	const width = 40
	now := time.Now()
	occ := model.Occurrence{
		CollectionID: "c1",
		Summary:      "Test event",
		Start:        now,
		End:          now.Add(time.Hour),
		Event:        &model.Event{Alarms: []model.Alarm{{Action: "DISPLAY", Trigger: "-PT10M"}}},
	}
	p := &calendarPane{
		theme:   DefaultTheme(),
		rows:    []agendaRow{{day: dayStart(now), occ: occ}},
		selRows: []int{0},
		colByID: map[string]model.Collection{"c1": {ID: "c1", Name: "Cal"}},
	}
	if body := p.detailBody(width); !strings.Contains(body, "10m before") {
		t.Errorf("detail missing notify line:\n%s", body)
	}
	// Several managed alarms render one bell line each; unmanaged ones stay hidden.
	multi := occ
	multi.Event = &model.Event{Alarms: []model.Alarm{
		{Action: "DISPLAY", Trigger: "-P1D"},
		{Action: "DISPLAY", Trigger: "-PT10M"},
		{Action: "EMAIL", Trigger: "-PT1D"},
	}}
	p.rows[0].occ = multi
	body := p.detailBody(width)
	for _, want := range []string{"1d before", "10m before"} {
		if !strings.Contains(body, want) {
			t.Errorf("detail missing %q:\n%s", want, body)
		}
	}
	for trig, want := range map[string]string{
		"-PT10M": "10m before", "-P1W": "1w before", "PT0S": "at start",
		"PT5M": "5m after", "20260101T090000Z": "20260101T090000Z",
	} {
		if got := displayNotify(trig); got != want {
			t.Errorf("displayNotify(%q) = %q, want %q", trig, got, want)
		}
	}
}

// TestSyncAnchorOutOfBoundsCursor guards the defensive bounds check: a stale
// curIdx (left over after a rebuild dropped rows) must not panic syncAnchor.
func TestSyncAnchorOutOfBoundsCursor(t *testing.T) {
	p := &calendarPane{
		focus:   focusMiddle,
		rows:    []agendaRow{{day: time.Now()}},
		selRows: []int{0},
		curIdx:  5, // stale, past the end of selRows
	}
	p.syncAnchor() // must not panic
}

// TestMonthGridNavigation verifies the day cursor moves by day/week/month and
// that the shown month (anchor) always tracks the cursor's month. The window is
// kept wide so ensureWindow never touches the (nil) store.
func TestMonthGridNavigation(t *testing.T) {
	now := dayStart(time.Now())
	p := &calendarPane{
		view:    viewMonth,
		gridDay: now,
		anchor:  startOfMonth(now),
		window:  model.DateRange{From: now.AddDate(-1, 0, 0), To: now.AddDate(1, 0, 0)},
		enabled: map[string]bool{},
	}

	p.moveGrid(0, 0, 1)
	if !sameDay(p.gridDay, now.AddDate(0, 0, 1)) {
		t.Errorf("day move: gridDay = %v, want %v", p.gridDay, now.AddDate(0, 0, 1))
	}
	p.moveGrid(0, 0, 7)
	if !sameDay(p.gridDay, now.AddDate(0, 0, 8)) {
		t.Errorf("week move: gridDay = %v, want %v", p.gridDay, now.AddDate(0, 0, 8))
	}
	p.moveGrid(0, 1, 0)
	if !p.anchor.Equal(startOfMonth(p.gridDay)) {
		t.Errorf("anchor %v does not track cursor month %v", p.anchor, startOfMonth(p.gridDay))
	}
}

// TestPageMonthClampsDay verifies whole-month paging keeps the cursor on the same
// day-of-month, clamped to the target month's length (Jan 31 -> Feb 28, not Mar 3),
// and always lands the anchor on the target month.
func TestPageMonthClampsDay(t *testing.T) {
	day := func(y int, m time.Month, d int) time.Time {
		return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	}
	wide := model.DateRange{From: day(2025, 1, 1), To: day(2027, 1, 1)}
	cases := []struct {
		name string
		from time.Time
		dir  int
		want time.Time
	}{
		{"jan31 forward clamps to feb28", day(2026, 1, 31), 1, day(2026, 2, 28)},
		{"mar31 back clamps to feb28", day(2026, 3, 31), -1, day(2026, 2, 28)},
		{"mid-month forward keeps day", day(2026, 6, 15), 1, day(2026, 7, 15)},
		{"dec back rolls year", day(2026, 1, 10), -1, day(2025, 12, 10)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &calendarPane{view: viewMonth, gridDay: c.from, anchor: startOfMonth(c.from), window: wide, enabled: map[string]bool{}}
			p.pageMonth(c.dir)
			if !sameDay(p.gridDay, c.want) {
				t.Errorf("gridDay = %v, want %v", p.gridDay, c.want)
			}
			if !p.anchor.Equal(startOfMonth(c.want)) {
				t.Errorf("anchor = %v, want %v", p.anchor, startOfMonth(c.want))
			}
		})
	}
}

// TestToggleMonthViewRoundTrip verifies the selection carries across the toggle:
// entering the grid seeds the day from the agenda cursor; leaving it drops the
// agenda cursor onto the first occurrence on/after that day.
func TestToggleMonthViewRoundTrip(t *testing.T) {
	d1 := dayStart(time.Date(2026, 6, 10, 0, 0, 0, 0, time.Local))
	d2 := d1.AddDate(0, 0, 3)
	p := &calendarPane{
		view: viewAgenda,
		rows: []agendaRow{
			{header: true, day: d1},
			{day: d1, occ: model.Occurrence{Start: d1.Add(9 * time.Hour)}},
			{header: true, day: d2},
			{day: d2, occ: model.Occurrence{Start: d2.Add(9 * time.Hour)}},
		},
		selRows: []int{1, 3},
		curIdx:  1, // on the d2 occurrence
	}

	p.toggleView(viewMonth)
	if p.view != viewMonth {
		t.Fatalf("expected viewMonth after toggle")
	}
	if !sameDay(p.gridDay, d2) {
		t.Errorf("gridDay seeded to %v, want %v", p.gridDay, d2)
	}

	p.gridDay = d1 // move the cursor back to the first day
	p.toggleView(viewMonth)
	if p.view != viewAgenda {
		t.Fatalf("expected viewAgenda after second toggle")
	}
	if p.curIdx != 0 {
		t.Errorf("agenda cursor = %d, want 0 (first occ on/after %v)", p.curIdx, d1)
	}
}

// TestWeekGrid verifies week navigation crosses week boundaries with the anchor
// in step, and that the grid renders events within its width: a title on the
// start hour and a continuation bar on later hours.
func TestWeekGrid(t *testing.T) {
	sun := time.Date(2026, 11, 8, 0, 0, 0, 0, time.Local)
	p := &calendarPane{
		keys:    DefaultKeyMap(),
		view:    viewWeek,
		gridDay: sun,
		anchor:  startOfMonth(sun),
		window:  model.DateRange{From: sun.AddDate(-1, 0, 0), To: sun.AddDate(1, 0, 0)},
		enabled: map[string]bool{},
		height:  20, // 11 visible hours, so j can scroll
		weekTop: 8,
	}
	key := func(s string) { p.updateWeek(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}) }

	key("l")
	if !sameDay(p.gridDay, sun.AddDate(0, 0, 1)) || p.gridDay.Weekday() != time.Monday {
		t.Fatalf("l from Sunday: gridDay = %v, want next Monday", p.gridDay)
	}
	key("J")
	if !sameDay(p.gridDay, sun.AddDate(0, 0, 8)) {
		t.Errorf("J: gridDay = %v, want +7 days", p.gridDay)
	}
	key("K")
	key("j")
	if p.weekTop != 9 {
		t.Errorf("j: weekTop = %d, want 9", p.weekTop)
	}

	mon := p.gridDay
	start := time.Date(mon.Year(), mon.Month(), mon.Day(), 10, 30, 0, 0, time.Local)
	byDay := map[string][]model.Occurrence{
		mon.Format("2006-01-02"): {{Summary: "Standup", Start: start, End: start.Add(2 * time.Hour)}},
	}
	const width = 100
	out := p.weekGridBody(width, p.height-3, byDay)
	lines := strings.Split(out, "\n")
	for _, l := range lines {
		if lipgloss.Width(l) != width {
			t.Fatalf("row width %d, want %d: %q", lipgloss.Width(l), width, l)
		}
	}
	rowFor := func(hour string) string {
		for _, l := range lines {
			if strings.Contains(l, hour) {
				return l
			}
		}
		t.Fatalf("no row for %s", hour)
		return ""
	}
	if !strings.Contains(rowFor("10:00"), "Standup") {
		t.Errorf("10:00 row missing title: %q", rowFor("10:00"))
	}
	if strings.Count(rowFor("12:00"), "│") != 10 {
		t.Errorf("12:00 row should carry a continuation bar: %q", rowFor("12:00"))
	}
	if strings.Contains(rowFor("13:00"), "Standup") || strings.Count(rowFor("13:00"), "│") != 9 {
		t.Errorf("13:00 row should be empty: %q", rowFor("13:00"))
	}
}

// TestWrapLinesBreaksLongWords pins the agenda-detail overflow fix: an
// unbreakable run (long token, hash, URL path) must be hard-split so no row
// exceeds the width. Over-wide rows spill past lipgloss's fixed-width box,
// wrap the terminal, and push the top row off-screen.
func TestWrapLinesBreaksLongWords(t *testing.T) {
	const width = 30
	in := strings.Repeat("ab", 60) // 120 chars, no break opportunity
	lines := wrapLines(in, width)
	if len(lines) < 2 {
		t.Fatalf("expected the long word to split into rows, got %q", lines)
	}
	for _, l := range lines {
		if lipgloss.Width(l) > width {
			t.Errorf("row exceeds width %d: %q", width, l)
		}
	}
	if got := strings.Join(lines, ""); got != in {
		t.Errorf("split lost content: got %q, want %q", got, in)
	}
}

// TestDetailBodyClipsToWidth renders an event whose location and description
// hold unbreakable words and requires every detail row to fit the column.
func TestDetailBodyClipsToWidth(t *testing.T) {
	const width = 30
	word := strings.Repeat("ab", 60)
	now := time.Now()
	occ := model.Occurrence{
		CollectionID: "c1",
		Summary:      "Test event",
		Start:        now,
		End:          now.Add(time.Hour),
		Event:        &model.Event{Location: word, Description: word + " " + word},
	}
	p := &calendarPane{
		theme:   DefaultTheme(),
		rows:    []agendaRow{{day: dayStart(now), occ: occ}},
		selRows: []int{0},
		colByID: map[string]model.Collection{"c1": {ID: "c1", Name: "Cal"}},
	}
	for _, l := range strings.Split(p.detailBody(width), "\n") {
		if lipgloss.Width(l) > width {
			t.Errorf("detail row exceeds width %d: %q", width, l)
		}
	}
}
