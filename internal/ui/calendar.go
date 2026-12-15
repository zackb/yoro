package ui

import (
	"context"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/reflow/wordwrap"

	"github.com/zackb/yoro/internal/ical"
	"github.com/zackb/yoro/internal/model"
	"github.com/zackb/yoro/internal/store"
)

// agendaRow is one rendered line: either a day header or a selectable occurrence.
type agendaRow struct {
	header bool
	day    time.Time
	occ    model.Occurrence
}

// calView selects the calendar pane's sub-view: the agenda list, the full
// month grid, or the hourly week grid.
type calView int

const (
	viewAgenda calView = iota
	viewMonth
	viewWeek
)

// calendarPane is the agenda + mini-month + detail view.
type calendarPane struct {
	theme Theme
	keys  KeyMap
	store store.Store

	width, height int

	cals        []model.Collection
	colByID     map[string]model.Collection
	enabled     map[string]bool
	saved       map[string]bool // persisted visibility, loaded once at startup
	fetching    map[string]bool // lazy toggle-on Reloads in flight, by collection ID
	sidebarIdx  int
	srcType     map[string]string // source id -> type, for provenance glyphs
	multiSource bool

	window  model.DateRange
	rows    []agendaRow
	selRows []int     // indices into rows that are selectable occurrences
	curIdx  int       // index into selRows
	anchor  time.Time // month shown in the mini-month

	showTasks bool
	focus     focusCol
	status    string

	view    calView   // agenda list, month grid, or week grid
	gridDay time.Time // selected day cursor in the month and week grids
	weekTop int       // first hour shown in the week grid

	searching bool            // are we in search-input mode?
	search    textinput.Model // the search text input
	query     string          // committed/live search query
}

func newCalendarPane(theme Theme, keys KeyMap, st store.Store) *calendarPane {
	now := time.Now()
	ti := textinput.New()
	ti.Prompt = IconSearch + " "
	ti.Placeholder = "search events"
	return &calendarPane{
		theme:    theme,
		keys:     keys,
		store:    st,
		enabled:  map[string]bool{},
		saved:    loadShown(),
		fetching: map[string]bool{},
		anchor:   startOfMonth(now),
		window:   model.DateRange{From: dayStart(now).AddDate(0, 0, -7), To: dayStart(now).AddDate(0, 0, 56)},
		focus:    focusMiddle,
		search:   ti,
	}
}

func (p *calendarPane) refresh() {
	p.cals = p.store.Calendars()
	srcs := p.store.Sources()
	p.multiSource = len(srcs) > 1
	p.srcType = map[string]string{}
	for _, s := range srcs {
		p.srcType[s.ID] = s.Type
	}
	p.colByID = map[string]model.Collection{}
	for _, c := range p.cals {
		p.colByID[c.ID] = c
		if _, ok := p.enabled[c.ID]; !ok {
			// Unknown collections default to the persisted state (or shown
			// when never seen); known ones keep their in-session toggle, so
			// reloads never clobber it.
			p.enabled[c.ID] = p.defaultEnabled(c.ID)
		}
	}
	p.rebuild()
	p.jumpToday()
}

// defaultEnabled resolves a never-before-seen collection to its persisted
// visibility, defaulting to shown.
func (p *calendarPane) defaultEnabled(id string) bool {
	if v, ok := p.saved[id]; ok {
		return v
	}
	return true
}

func (p *calendarPane) setSize(w, h int) { p.width, p.height = w, h }

// rebuild recomputes occurrences and agenda rows for the current window.
func (p *calendarPane) rebuild() {
	occs := p.filterOccs(p.store.Occurrences(p.window, p.enabled))
	p.rows = p.rows[:0]
	p.selRows = p.selRows[:0]

	// Bucket each occurrence under every day it spans so multi-day events appear
	// under each day's header, not just their start day. occs is start-sorted, so
	// appending in order keeps each day's entries ordered by start.
	byDay := map[string][]model.Occurrence{}
	dayOf := map[string]time.Time{}
	winStart := dayStart(p.window.From)
	for _, o := range occs {
		for _, d := range o.Days() {
			// A boundary-crossing event spans days outside the display window; skip
			// those so they don't emit stray headers before/after the window.
			if d.Before(winStart) || !d.Before(p.window.To) {
				continue
			}
			k := d.Format("2006-01-02")
			byDay[k] = append(byDay[k], o)
			dayOf[k] = d
		}
	}
	keys := make([]string, 0, len(byDay))
	for k := range byDay {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	add := func(day time.Time, occ model.Occurrence, header bool) {
		p.rows = append(p.rows, agendaRow{header: header, day: day, occ: occ})
		if !header {
			p.selRows = append(p.selRows, len(p.rows)-1)
		}
	}
	for _, k := range keys {
		d := dayOf[k]
		add(d, model.Occurrence{}, true)
		for _, o := range byDay[k] {
			add(d, o, false)
		}
	}
	p.curIdx = clamp(p.curIdx, 0, max0(len(p.selRows)-1))
}

// filterOccs narrows occurrences to those matching the live search query. With no
// query it is a pass-through, so all occurrence reads (agenda, month grid,
// mini-month) flow through it uniformly.
func (p *calendarPane) filterOccs(occs []model.Occurrence) []model.Occurrence {
	q := strings.ToLower(strings.TrimSpace(p.query))
	if q == "" {
		return occs
	}
	out := occs[:0:0]
	for _, o := range occs {
		if occContains(o, q) {
			out = append(out, o)
		}
	}
	return out
}

// occContains reports whether an occurrence matches a lowercased query across its
// summary, description, location, and attendees.
func occContains(o model.Occurrence, q string) bool {
	if strings.Contains(strings.ToLower(o.Summary), q) {
		return true
	}
	if o.Event != nil {
		if strings.Contains(strings.ToLower(o.Event.Description), q) ||
			strings.Contains(strings.ToLower(o.Event.Location), q) {
			return true
		}
		for _, a := range o.Event.Attendees {
			if strings.Contains(strings.ToLower(a.Name), q) ||
				strings.Contains(strings.ToLower(a.Email), q) {
				return true
			}
		}
	}
	return false
}

func (p *calendarPane) Update(msg tea.Msg) (tea.Cmd, bool) {
	if done, ok := msg.(fetchDoneMsg); ok {
		p.finishFetch(done)
		return nil, true
	}
	if p.searching {
		return p.updateSearch(msg)
	}
	km, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil, false
	}
	if key.Matches(km, p.keys.Month) {
		p.toggleView(viewMonth)
		return nil, true
	}
	if key.Matches(km, p.keys.Week) {
		p.toggleView(viewWeek)
		return nil, true
	}
	switch p.view {
	case viewMonth:
		return p.updateMonth(km)
	case viewWeek:
		return p.updateWeek(km)
	}
	switch {
	case key.Matches(km, p.keys.Left):
		if p.focus > focusLeft {
			p.focus--
		}
	case key.Matches(km, p.keys.Right):
		if p.focus < focusRight {
			p.focus++
		}
	case key.Matches(km, p.keys.Down):
		p.moveDown(1)
	case key.Matches(km, p.keys.Up):
		p.moveUp(1)
	case key.Matches(km, p.keys.HalfDown):
		p.moveDown(max0(p.height / 2))
	case key.Matches(km, p.keys.HalfUp):
		p.moveUp(max0(p.height / 2))
	case key.Matches(km, p.keys.PageDown):
		p.moveDown(max0(p.height))
	case key.Matches(km, p.keys.PageUp):
		p.moveUp(max0(p.height))
	case key.Matches(km, p.keys.Top):
		if km.String() == "g" {
			p.cursorTo(0)
		}
	case key.Matches(km, p.keys.Bottom):
		p.cursorTo(len(p.selRows) - 1)
	case key.Matches(km, p.keys.Today):
		p.jumpToday()
	case key.Matches(km, p.keys.NextDay):
		p.jumpDay(1)
	case key.Matches(km, p.keys.PrevDay):
		p.jumpDay(-1)
	case key.Matches(km, p.keys.NextMonth):
		p.shiftMonth(1)
	case key.Matches(km, p.keys.PrevMonth):
		p.shiftMonth(-1)
	case key.Matches(km, p.keys.Toggle):
		cmd := p.toggleCollection()
		p.syncAnchor()
		return cmd, true
	case key.Matches(km, p.keys.Tasks):
		p.showTasks = !p.showTasks
		p.rebuild()
	case key.Matches(km, p.keys.Search):
		p.startSearch()
	case key.Matches(km, p.keys.Escape):
		if p.query == "" {
			return nil, false
		}
		p.query = ""
		p.rebuild()
	default:
		return nil, false
	}
	p.syncAnchor()
	return nil, true
}

func (p *calendarPane) startSearch() {
	p.searching = true
	p.view = viewAgenda // search always operates on the agenda list
	p.focus = focusMiddle
	p.search.SetValue(p.query)
	p.search.CursorEnd()
	p.search.Focus()
}

func (p *calendarPane) updateSearch(msg tea.Msg) (tea.Cmd, bool) {
	if km, ok := msg.(tea.KeyMsg); ok {
		switch km.String() {
		case "enter":
			p.query = p.search.Value()
			p.searching = false
			p.search.Blur()
			p.rebuild()
			return nil, true
		case "esc":
			p.searching = false
			p.search.Blur()
			return nil, true
		}
	}
	var cmd tea.Cmd
	p.search, cmd = p.search.Update(msg)
	p.query = p.search.Value()
	p.rebuild()
	return cmd, true
}

// toggleView switches to grid view v, or back to the agenda when v is already
// shown. Entering a grid from the agenda seeds the day cursor from the selected
// occurrence (or today); switching between grids keeps it; leaving drops the
// agenda cursor onto that day.
func (p *calendarPane) toggleView(v calView) {
	if p.view == v {
		p.view = viewAgenda
		p.focus = focusMiddle
		p.cursorToDay(p.gridDay)
		return
	}
	if p.view == viewAgenda {
		p.gridDay = dayStart(time.Now())
		if o, ok := p.selectedOcc(); ok {
			p.gridDay = o.Day()
		}
		p.anchor = startOfMonth(p.gridDay)
	}
	p.view = v
	if v == viewWeek {
		p.weekTop = p.firstHour()
	}
}

// cursorToDay places the agenda cursor on the first occurrence on/after day.
func (p *calendarPane) cursorToDay(day time.Time) {
	for i, ri := range p.selRows {
		if !p.rows[ri].day.Before(day) {
			p.curIdx = i
			return
		}
	}
	p.curIdx = max0(len(p.selRows) - 1)
}

// updateMonth handles keys while the month grid is shown. The cursor is a day:
// h/l move ±1 day, j/k move ±1 week, J/K and ctrl-f/ctrl-b page ±1 month, t jumps
// to today, and enter drills back into the agenda list at the selected day.
func (p *calendarPane) updateMonth(km tea.KeyMsg) (tea.Cmd, bool) {
	switch {
	case km.String() == "enter":
		p.toggleView(viewMonth)
	case key.Matches(km, p.keys.Left):
		p.moveGrid(0, 0, -1)
	case key.Matches(km, p.keys.Right):
		p.moveGrid(0, 0, 1)
	case key.Matches(km, p.keys.Up):
		p.moveGrid(0, 0, -7)
	case key.Matches(km, p.keys.Down):
		p.moveGrid(0, 0, 7)
	case key.Matches(km, p.keys.NextMonth), key.Matches(km, p.keys.PageDown):
		p.pageMonth(1)
	case key.Matches(km, p.keys.PrevMonth), key.Matches(km, p.keys.PageUp):
		p.pageMonth(-1)
	case key.Matches(km, p.keys.Today):
		p.gridDay = dayStart(time.Now())
		p.anchor = startOfMonth(p.gridDay)
		p.ensureWindow(p.gridDay)
	default:
		return nil, false
	}
	return nil, true
}

// updateWeek handles keys while the week grid is shown: h/l move ±1 day, j/k
// scroll ±1 hour, ctrl-d/ctrl-u scroll half a page, J/K and ctrl-f/ctrl-b page
// ±1 week, t jumps to today, and enter drills back into the agenda.
func (p *calendarPane) updateWeek(km tea.KeyMsg) (tea.Cmd, bool) {
	switch {
	case km.String() == "enter":
		p.toggleView(viewWeek)
	case key.Matches(km, p.keys.Left):
		p.moveGrid(0, 0, -1)
	case key.Matches(km, p.keys.Right):
		p.moveGrid(0, 0, 1)
	case key.Matches(km, p.keys.Up):
		p.scrollHours(-1)
	case key.Matches(km, p.keys.Down):
		p.scrollHours(1)
	case key.Matches(km, p.keys.HalfUp):
		p.scrollHours(-p.weekHours(p.height-3) / 2)
	case key.Matches(km, p.keys.HalfDown):
		p.scrollHours(p.weekHours(p.height-3) / 2)
	case key.Matches(km, p.keys.NextMonth), key.Matches(km, p.keys.PageDown):
		p.moveGrid(0, 0, 7)
	case key.Matches(km, p.keys.PrevMonth), key.Matches(km, p.keys.PageUp):
		p.moveGrid(0, 0, -7)
	case key.Matches(km, p.keys.Today):
		p.gridDay = dayStart(time.Now())
		p.anchor = startOfMonth(p.gridDay)
		p.ensureWindow(p.gridDay)
		p.weekTop = p.firstHour()
	default:
		return nil, false
	}
	return nil, true
}

// weekChrome is the week grid's non-hour rows: top border, header, rule,
// all-day row, rule, bottom border.
const weekChrome = 6

// weekHours is how many hour rows fit in a week grid body of height h.
func (p *calendarPane) weekHours(h int) int { return clamp(h-weekChrome, 1, 24) }

func (p *calendarPane) scrollHours(n int) {
	p.weekTop = clamp(p.weekTop+n, 0, 24-p.weekHours(p.height-3))
}

// firstHour is the start hour of the earliest timed event in the shown week, or
// 08:00 when there are none.
func (p *calendarPane) firstHour() int {
	byDay := p.occurrencesByDay(p.anchor)
	first := 8
	found := false
	for d := weekStart(p.gridDay); d.Before(weekStart(p.gridDay).AddDate(0, 0, 7)); d = d.AddDate(0, 0, 1) {
		for _, o := range byDay[d.Format("2006-01-02")] {
			if o.AllDay || !sameDay(o.Start, d) {
				continue
			}
			if !found || o.Start.Hour() < first {
				first, found = o.Start.Hour(), true
			}
		}
	}
	return first
}

// moveGrid shifts the day cursor by the given years/months/days, keeps the shown
// month in step, and extends the loaded window to cover the new day.
func (p *calendarPane) moveGrid(years, months, days int) {
	p.gridDay = p.gridDay.AddDate(years, months, days)
	p.anchor = startOfMonth(p.gridDay)
	p.ensureWindow(p.gridDay)
}

// pageMonth pages the grid a whole month forward (dir=1) or backward (dir=-1),
// keeping the cursor on the same day-of-month clamped to the target month's
// length, so paging from Jan 31 lands on Feb 28 rather than overflowing to Mar 3.
func (p *calendarPane) pageMonth(dir int) {
	target := startOfMonth(p.anchor).AddDate(0, dir, 0)
	day := p.gridDay.Day()
	if last := endOfMonth(target).Day(); day > last {
		day = last
	}
	p.gridDay = target.AddDate(0, 0, day-1)
	p.anchor = target
	p.ensureWindow(p.gridDay)
}

func (p *calendarPane) moveDown(n int) {
	if p.focus == focusLeft {
		p.sidebarIdx = clamp(p.sidebarIdx+n, 0, max0(len(p.cals)-1))
		return
	}
	if p.curIdx >= len(p.selRows)-1 {
		p.extendForward()
	}
	p.cursorTo(p.curIdx + n)
}

func (p *calendarPane) moveUp(n int) {
	if p.focus == focusLeft {
		p.sidebarIdx = clamp(p.sidebarIdx-n, 0, max0(len(p.cals)-1))
		return
	}
	if p.curIdx == 0 {
		p.extendBackward()
	}
	p.cursorTo(p.curIdx - n)
}

func (p *calendarPane) cursorTo(i int) { p.curIdx = clamp(i, 0, max0(len(p.selRows)-1)) }

// toggleCollection flips the sidebar-highlighted calendar, returning a fetch
// command when enabling a collection whose items were skipped at load. The
// checkbox flips immediately (optimistic); the fetch lands async and rebuilds.
func (p *calendarPane) toggleCollection() tea.Cmd {
	if p.focus != focusLeft || p.sidebarIdx >= len(p.cals) {
		return nil
	}
	cal := p.cals[p.sidebarIdx]
	p.enabled[cal.ID] = !p.enabled[cal.ID]
	p.rebuild()
	if !p.enabled[cal.ID] || p.store.Loaded(cal.ID) {
		return nil
	}
	if p.fetching == nil {
		p.fetching = map[string]bool{}
	}
	if p.fetching[cal.ID] {
		return nil
	}
	p.fetching[cal.ID] = true
	p.status = "loading " + cal.Name + "…"
	return p.fetchCmd(cal.ID)
}

// fetchCmd reloads one collection off the UI thread (the DAV round-trip can
// take a moment) and reports completion via fetchDoneMsg.
func (p *calendarPane) fetchCmd(colID string) tea.Cmd {
	st := p.store
	return func() tea.Msg {
		err := st.Reload(context.Background(), colID)
		return fetchDoneMsg{colID: colID, err: err}
	}
}

// fetchDoneMsg reports the result of a lazy toggle-on fetch.
type fetchDoneMsg struct {
	colID string
	err   error
}

// finishFetch records a lazy fetch: rebuild so the new items appear (unless
// toggled back off meanwhile), and report the outcome in the status line.
func (p *calendarPane) finishFetch(done fetchDoneMsg) {
	delete(p.fetching, done.colID)
	if done.err != nil {
		p.status = "load failed: " + done.err.Error()
		return
	}
	p.rebuild()
	p.syncAnchor()
	if !p.enabled[done.colID] {
		p.status = ""
		return
	}
	name := done.colID
	if col, ok := p.colByID[done.colID]; ok {
		name = col.Name
	}
	p.status = "loaded " + name
}

// visibility overlays the in-session toggles on the persisted states. Calendars
// the session hasn't seen (e.g. an unreachable source) keep their saved state.
func (p *calendarPane) visibility() map[string]bool {
	out := map[string]bool{}
	maps.Copy(out, p.saved)
	maps.Copy(out, p.enabled)
	return out
}

// hiddenSet returns the calendars Load must skip fetching.
func (p *calendarPane) hiddenSet() map[string]bool {
	out := map[string]bool{}
	for id, enabled := range p.visibility() {
		if !enabled {
			out[id] = true
		}
	}
	return out
}

// jumpToday moves the cursor to the first occurrence on/after today.
func (p *calendarPane) jumpToday() {
	today := dayStart(time.Now())
	p.anchor = startOfMonth(today)
	for i, ri := range p.selRows {
		if !p.rows[ri].day.Before(today) {
			p.curIdx = i
			return
		}
	}
	p.curIdx = max0(len(p.selRows) - 1)
}

// jumpDay moves the cursor to the first occurrence of the next/previous day
// that has events.
func (p *calendarPane) jumpDay(dir int) {
	if len(p.selRows) == 0 {
		return
	}
	curDay := p.rows[p.selRows[p.curIdx]].day
	if dir > 0 {
		for i := p.curIdx + 1; i < len(p.selRows); i++ {
			if p.rows[p.selRows[i]].day.After(curDay) {
				p.curIdx = i
				return
			}
		}
		p.extendForward()
	} else {
		for i := p.curIdx - 1; i >= 0; i-- {
			if p.rows[p.selRows[i]].day.Before(curDay) {
				// move to the first occurrence of that earlier day
				target := p.rows[p.selRows[i]].day
				for j := i; j >= 0; j-- {
					if p.rows[p.selRows[j]].day.Before(target) {
						p.curIdx = j + 1
						return
					}
				}
				p.curIdx = 0
				return
			}
		}
		p.extendBackward()
	}
}

func (p *calendarPane) shiftMonth(dir int) {
	p.anchor = p.anchor.AddDate(0, dir, 0)
	// Ensure the window covers the new month, then jump the agenda into it.
	p.ensureWindow(p.anchor)
	p.ensureWindow(endOfMonth(p.anchor))
	target := p.anchor
	for i, ri := range p.selRows {
		if !p.rows[ri].day.Before(target) {
			p.curIdx = i
			return
		}
	}
}

// syncAnchor keeps the mini-month in step with the cursor's day.
func (p *calendarPane) syncAnchor() {
	if p.focus == focusLeft || p.curIdx < 0 || p.curIdx >= len(p.selRows) {
		return
	}
	p.anchor = startOfMonth(p.rows[p.selRows[p.curIdx]].day)
}

func (p *calendarPane) extendForward() {
	p.window.To = p.window.To.AddDate(0, 0, 56)
	cur := p.curIdx
	p.rebuild()
	// Forward extension appends rows, so the cursor's row is unchanged; clamp
	// defensively in case rebuild dropped rows (e.g. a collection toggled off).
	p.curIdx = clamp(cur, 0, max0(len(p.selRows)-1))
}

func (p *calendarPane) extendBackward() {
	prevLen := len(p.selRows)
	p.window.From = p.window.From.AddDate(0, 0, -56)
	p.rebuild()
	// keep cursor on the same occurrence by offsetting by how many were prepended
	p.curIdx += len(p.selRows) - prevLen
	p.curIdx = clamp(p.curIdx, 0, max0(len(p.selRows)-1))
}

func (p *calendarPane) ensureWindow(day time.Time) {
	if day.Before(p.window.From) {
		p.window.From = startOfMonth(day).AddDate(0, 0, -7)
		p.rebuild()
	}
	if !day.Before(p.window.To) {
		p.window.To = endOfMonth(day).AddDate(0, 0, 7)
		p.rebuild()
	}
}

// selectedCalendar returns the sidebar-highlighted calendar, the target for a
// new event.
func (p *calendarPane) selectedCalendar() (model.Collection, bool) {
	if p.sidebarIdx < 0 || p.sidebarIdx >= len(p.cals) {
		return model.Collection{}, false
	}
	return p.cals[p.sidebarIdx], true
}

func (p *calendarPane) selectedOcc() (model.Occurrence, bool) {
	if p.curIdx < 0 || p.curIdx >= len(p.selRows) {
		return model.Occurrence{}, false
	}
	return p.rows[p.selRows[p.curIdx]].occ, true
}

// ---- rendering ----

func (p *calendarPane) View() string {
	if p.view != viewAgenda {
		return p.gridView()
	}
	w, h := p.width, p.height
	sideW, agendaW, detailW := threeColumns(w, 26, 18, 34, 26, 46)

	agendaTitle := "AGENDA"
	if p.query != "" {
		agendaTitle = fmt.Sprintf("AGENDA (%d)", len(p.selRows))
	}
	side := p.theme.Column("CALENDARS", p.sidebarBody(sideW-2, h-3), sideW, h, p.focus == focusLeft)
	agenda := p.theme.Column(agendaTitle, p.agendaBody(agendaW-2, h-3), agendaW, h, p.focus == focusMiddle)
	detail := p.theme.Column("EVENT", p.detailBody(detailW-2), detailW, h, p.focus == focusRight)
	return lipgloss.JoinHorizontal(lipgloss.Top, side, agenda, detail)
}

// gridView renders the month or week grid alongside the detail column for the
// selected day's events.
func (p *calendarPane) gridView() string {
	w, h := p.width, p.height
	detailW := clamp(w*30/100, 26, 40)
	gridW := max0(w - detailW)

	title := strings.ToUpper(p.anchor.Format("January 2006"))
	body := ""
	if p.view == viewWeek {
		start := weekStart(p.gridDay)
		_, wk := start.ISOWeek()
		title = fmt.Sprintf("WEEK %d · %s", wk, strings.ToUpper(start.Format("Jan 2 2006")))
		body = p.weekGridBody(gridW-2, h-3, p.occurrencesByDay(p.anchor))
	} else {
		body = p.monthGridBody(gridW-2, h-3)
	}
	grid := p.theme.Column(title, body, gridW, h, true)
	detail := p.theme.Column(p.gridDay.Format("Mon, Jan 2"),
		p.monthDetailBody(detailW-2), detailW, h, false)
	return lipgloss.JoinHorizontal(lipgloss.Top, grid, detail)
}

// monthGridBody draws a Monday-based 6-week grid with box-drawing borders around
// every day cell. Each cell shows event titles when wide enough, otherwise falls
// back to colored dots and a +N overflow count.
func (p *calendarPane) monthGridBody(w, h int) string {
	// Reserve a column for the 8 vertical rules (left edge + 6 inner + right edge),
	// then split the rest into 7 cells, handing the remainder to the leftmost cells
	// so the grid fills the full width.
	inner := w - 8
	if inner/7 < 3 {
		return p.theme.ItemDim.Render("window too narrow")
	}
	widths := make([]int, 7)
	for i := range widths {
		widths[i] = inner / 7
		if i < inner%7 {
			widths[i]++
		}
	}
	// Only render the weeks the current month actually occupies (4-6), so paging
	// moves a full month at a time rather than a rolling 6-week window.
	first := startOfMonth(p.anchor)
	offset := (int(first.Weekday()) + 6) % 7 // Monday-based
	numWeeks := (offset + endOfMonth(p.anchor).Day() + 6) / 7

	// Body height minus the border/separator rows (top, header, header rule,
	// numWeeks-1 inner rules, bottom = numWeeks+3), split across the weeks.
	weekH := max0((h - (numWeeks + 3)) / numWeeks)
	if weekH < 1 {
		weekH = 1
	}

	today := dayStart(time.Now())
	byDay := p.occurrencesByDay(p.anchor)

	border := lipgloss.NewStyle().Foreground(p.theme.Border)
	v := border.Render("│")
	hline := func(l, m, r string) string {
		parts := []string{l}
		for i := 0; i < 7; i++ {
			if i > 0 {
				parts = append(parts, m)
			}
			parts = append(parts, strings.Repeat("─", widths[i]))
		}
		parts = append(parts, r)
		return border.Render(strings.Join(parts, ""))
	}
	joinRow := func(cells []string) string { return v + strings.Join(cells, v) + v }

	var b strings.Builder
	b.WriteString(hline("┌", "┬", "┐") + "\n")

	names := []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	hdr := make([]string, 7)
	for i, n := range names {
		hdr[i] = p.theme.Label.Render(PadRight(Truncate(n, widths[i]), widths[i]))
	}
	b.WriteString(joinRow(hdr) + "\n")
	b.WriteString(hline("├", "┼", "┤") + "\n")

	day := first.AddDate(0, 0, -offset)
	for week := 0; week < numWeeks; week++ {
		cells := make([][]string, 7)
		for d := 0; d < 7; d++ {
			cells[d] = p.gridCell(day, today, byDay, widths[d], weekH)
			day = day.AddDate(0, 0, 1)
		}
		for r := 0; r < weekH; r++ {
			row := make([]string, 7)
			for d := 0; d < 7; d++ {
				row[d] = cells[d][r]
			}
			b.WriteString(joinRow(row) + "\n")
		}
		if week < numWeeks-1 {
			b.WriteString(hline("├", "┼", "┤") + "\n")
		}
	}
	b.WriteString(hline("└", "┴", "┘"))
	return b.String()
}

// weekGridBody draws a Monday-based week as an hour gutter plus 7 day columns:
// a header row, an all-day row, then one row per hour scrolled from weekTop.
func (p *calendarPane) weekGridBody(w, h int, byDay map[string][]model.Occurrence) string {
	const gutterW = 5
	// 9 vertical rules: left edge, after the gutter, 6 between days, right edge.
	inner := w - gutterW - 9
	if inner/7 < 3 {
		return p.theme.ItemDim.Render("window too narrow")
	}
	widths := []int{gutterW}
	for i := 0; i < 7; i++ {
		cw := inner / 7
		if i < inner%7 {
			cw++
		}
		widths = append(widths, cw)
	}
	hours := p.weekHours(h)
	top := clamp(p.weekTop, 0, 24-hours)

	border := lipgloss.NewStyle().Foreground(p.theme.Border)
	v := border.Render("│")
	hline := func(l, m, r string) string {
		parts := make([]string, len(widths))
		for i, cw := range widths {
			parts[i] = strings.Repeat("─", cw)
		}
		return border.Render(l + strings.Join(parts, m) + r)
	}
	joinRow := func(cells []string) string { return v + strings.Join(cells, v) + v }

	now := time.Now()
	today := dayStart(now)
	start := weekStart(p.gridDay)
	days := make([]time.Time, 7)
	for i := range days {
		days[i] = start.AddDate(0, 0, i)
	}

	var b strings.Builder
	b.WriteString(hline("┌", "┬", "┐") + "\n")

	row := []string{strings.Repeat(" ", gutterW)}
	for i, d := range days {
		label := PadRight(Truncate(d.Format("Mon 02"), widths[i+1]), widths[i+1])
		switch {
		case sameDay(d, p.gridDay):
			label = p.theme.Today.Render(label)
		case sameDay(d, today):
			label = p.theme.DayHeader.Render(label)
		default:
			label = p.theme.Label.Render(label)
		}
		row = append(row, label)
	}
	b.WriteString(joinRow(row) + "\n")
	b.WriteString(hline("├", "┼", "┤") + "\n")

	row = []string{p.theme.ItemDim.Render(PadRight("all", gutterW))}
	for i, d := range days {
		var allDay []model.Occurrence
		for _, o := range byDay[d.Format("2006-01-02")] {
			if o.AllDay {
				allDay = append(allDay, o)
			}
		}
		cell := strings.Repeat(" ", widths[i+1])
		switch {
		case len(allDay) == 0:
		case widths[i+1] >= 8:
			cell = p.cellTitles(allDay[:1], widths[i+1]-countW(len(allDay)-1), 1)[0] + p.moreCount(len(allDay)-1)
		default:
			cell = p.cellDots(allDay, widths[i+1])
		}
		row = append(row, cell)
	}
	b.WriteString(joinRow(row) + "\n")
	b.WriteString(hline("├", "┼", "┤") + "\n")

	for hr := top; hr < top+hours; hr++ {
		label := PadRight(fmt.Sprintf("%02d:00", hr), gutterW)
		if hr == now.Hour() && !today.Before(start) && today.Before(start.AddDate(0, 0, 7)) {
			label = p.theme.Today.Render(label)
		} else {
			label = p.theme.ItemDim.Render(label)
		}
		row = []string{label}
		for i, d := range days {
			row = append(row, p.weekCell(d, hr, top, byDay[d.Format("2006-01-02")], widths[i+1]))
		}
		b.WriteString(joinRow(row) + "\n")
	}
	b.WriteString(hline("└", "┴", "┘"))
	return b.String()
}

// weekCell renders the timed events overlapping one hour of a day. An event's
// title shows on its start hour (or the top visible row if it started above);
// later hours show a colored bar so the event reads as a block. Overlaps show
// the first event plus a +N count.
// ponytail: no side-by-side lanes for overlaps; add if +N proves too lossy.
func (p *calendarPane) weekCell(day time.Time, hour, top int, occs []model.Occurrence, cellW int) string {
	slot := time.Date(day.Year(), day.Month(), day.Day(), hour, 0, 0, 0, day.Location())
	end := slot.Add(time.Hour)
	var active []model.Occurrence
	for _, o := range occs {
		oe := o.End
		if !oe.After(o.Start) {
			oe = o.Start.Add(time.Minute) // zero-length events still occupy their start hour
		}
		if !o.AllDay && o.Start.Before(end) && oe.After(slot) {
			active = append(active, o)
		}
	}
	if len(active) == 0 {
		return strings.Repeat(" ", cellW)
	}
	o := active[0]
	for _, a := range active {
		if !a.Start.Before(slot) { // prefer an event starting this hour
			o = a
			break
		}
	}
	more := len(active) - 1
	if !o.Start.Before(slot) || hour == top {
		return p.cellTitles([]model.Occurrence{o}, cellW-countW(more), 1)[0] + p.moreCount(more)
	}
	bar := colorGlyph(o.Color, "│")
	return PadRight(bar, cellW-countW(more)) + p.moreCount(more)
}

// countW is the display width of a "+N" overflow marker (0 when n is 0).
func countW(n int) int {
	if n <= 0 {
		return 0
	}
	return len(fmt.Sprintf("+%d", n))
}

func (p *calendarPane) moreCount(n int) string {
	if n <= 0 {
		return ""
	}
	return p.theme.ItemDim.Render(fmt.Sprintf("+%d", n))
}

// gridCell renders one day as the weekH content lines of a cellW-wide block.
// Days outside the shown month (spillover in the first/last week) render blank.
func (p *calendarPane) gridCell(day, today time.Time, byDay map[string][]model.Occurrence, cellW, weekH int) []string {
	if day.Month() != p.anchor.Month() {
		blank := make([]string, weekH)
		for i := range blank {
			blank[i] = strings.Repeat(" ", cellW)
		}
		return blank
	}

	num := fmt.Sprintf("%2d", day.Day())
	switch {
	case sameDay(day, p.gridDay):
		num = p.theme.Today.Render(num)
	case sameDay(day, today):
		num = p.theme.DayHeader.Render(num)
	default:
		num = p.theme.Value.Render(num)
	}

	lines := make([]string, 0, weekH)
	lines = append(lines, PadRight(num, cellW))

	occs := byDay[day.Format("2006-01-02")]
	bodyRows := weekH - 1
	if len(occs) > 0 && bodyRows > 0 {
		if cellW >= 8 {
			lines = append(lines, p.cellTitles(occs, cellW, bodyRows)...)
		} else {
			lines = append(lines, p.cellDots(occs, cellW))
		}
	}
	for len(lines) < weekH {
		lines = append(lines, strings.Repeat(" ", cellW))
	}
	return lines[:weekH]
}

// cellTitles renders up to bodyRows event summaries, with a "+N more" final row
// when there are more events than fit.
func (p *calendarPane) cellTitles(occs []model.Occurrence, cellW, bodyRows int) []string {
	out := make([]string, 0, bodyRows)
	shown := len(occs)
	if shown > bodyRows {
		shown = max0(bodyRows - 1) // leave a row for the overflow count
	}
	for i := 0; i < shown; i++ {
		title := fmt.Sprintf("%s %s", colorDot(occs[i].Color), oneLine(occs[i].Summary))
		out = append(out, p.theme.Value.Render(PadRight(Truncate(title, cellW), cellW)))
	}
	if rest := len(occs) - shown; rest > 0 {
		out = append(out, p.theme.ItemDim.Render(PadRight(Truncate(fmt.Sprintf("+%d more", rest), cellW), cellW)))
	}
	return out
}

// cellDots renders a compact dots + overflow line for narrow cells.
func (p *calendarPane) cellDots(occs []model.Occurrence, cellW int) string {
	maxDots := max0((cellW - 1) / 2)
	if maxDots < 1 {
		maxDots = 1
	}
	parts := make([]string, 0, maxDots+1)
	for i := 0; i < len(occs) && i < maxDots; i++ {
		parts = append(parts, colorDot(occs[i].Color))
	}
	line := strings.Join(parts, " ")
	if rest := len(occs) - maxDots; rest > 0 {
		line += fmt.Sprintf("+%d", rest)
	}
	return PadRight(Truncate(line, cellW), cellW)
}

// monthDetailBody lists the selected day's events in the detail column.
func (p *calendarPane) monthDetailBody(w int) string {
	occs := p.occurrencesByDay(p.anchor)[p.gridDay.Format("2006-01-02")]
	if len(occs) == 0 {
		return p.theme.ItemDim.Render("no events")
	}
	var b strings.Builder
	for _, o := range occs {
		b.WriteString(p.theme.Value.Render(p.occRow(o, w)) + "\n")
	}
	return b.String()
}

// occurrencesByDay buckets the visible 6-week window's occurrences by day key.
func (p *calendarPane) occurrencesByDay(anchor time.Time) map[string][]model.Occurrence {
	out := map[string][]model.Occurrence{}
	win := model.DateRange{From: startOfMonth(anchor).AddDate(0, 0, -7), To: endOfMonth(anchor).AddDate(0, 0, 7)}
	for _, o := range p.filterOccs(p.store.Occurrences(win, p.enabled)) {
		for _, d := range o.Days() {
			k := d.Format("2006-01-02")
			out[k] = append(out[k], o)
		}
	}
	return out
}

func (p *calendarPane) sidebarBody(w, h int) string {
	var b strings.Builder
	for i, c := range p.cals {
		check := IconCheckOff
		if p.enabled[c.ID] {
			check = IconCheckOn
		}
		dot := colorDot(c.Color)
		label := fmt.Sprintf("%s %s %s", check, dot, c.Name)
		if p.multiSource {
			label = fmt.Sprintf("%s %s %s %s", check, sourceGlyph(p.srcType[c.Source]), dot, c.Name)
		}
		sel := p.focus == focusLeft && i == p.sidebarIdx
		b.WriteString(p.theme.SelectStyle(sel, p.focus == focusLeft).Render(PadRight(Truncate(label, w), w)))
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	b.WriteString(p.miniMonth(w))
	return b.String()
}

func (p *calendarPane) miniMonth(w int) string {
	var b strings.Builder
	b.WriteString(p.theme.DayHeader.Render(p.anchor.Format("January 2006")) + "\n")
	b.WriteString(p.theme.Label.Render("Mo Tu We Th Fr Sa Su") + "\n")

	today := dayStart(time.Now())
	curDay := time.Time{}
	if o, ok := p.selectedOcc(); ok {
		curDay = o.Day()
	}
	hasEvents := p.daysWithEvents(p.anchor)

	first := startOfMonth(p.anchor)
	// Monday-based offset
	offset := (int(first.Weekday()) + 6) % 7
	day := first.AddDate(0, 0, -offset)
	for week := 0; week < 6; week++ {
		var cells []string
		for d := 0; d < 7; d++ {
			cell := fmt.Sprintf("%2d", day.Day())
			switch {
			case day.Month() != p.anchor.Month():
				cell = p.theme.ItemDim.Render(cell)
			case sameDay(day, today):
				cell = p.theme.Today.Render(cell)
			case sameDay(day, curDay):
				cell = p.theme.DayHeader.Render(cell)
			case hasEvents[day.Format("2006-01-02")]:
				cell = lipgloss.NewStyle().Foreground(p.theme.Accent).Render(cell)
			default:
				cell = p.theme.Value.Render(cell)
			}
			cells = append(cells, cell)
			day = day.AddDate(0, 0, 1)
		}
		b.WriteString(strings.Join(cells, " ") + "\n")
		if day.Month() != p.anchor.Month() && day.After(endOfMonth(p.anchor)) {
			break
		}
	}
	return b.String()
}

func (p *calendarPane) daysWithEvents(anchor time.Time) map[string]bool {
	out := map[string]bool{}
	win := model.DateRange{From: startOfMonth(anchor).AddDate(0, 0, -7), To: endOfMonth(anchor).AddDate(0, 0, 7)}
	for _, o := range p.filterOccs(p.store.Occurrences(win, p.enabled)) {
		for _, d := range o.Days() {
			out[d.Format("2006-01-02")] = true
		}
	}
	return out
}

func (p *calendarPane) agendaBody(w, h int) string {
	var b strings.Builder
	if p.searching {
		p.search.Width = w
		b.WriteString(p.search.View())
		b.WriteByte('\n')
		h = max0(h - 1)
	}
	if len(p.rows) == 0 {
		msg := "no events in range"
		if p.query != "" {
			msg = "no matching events"
		}
		b.WriteString(p.theme.ItemDim.Render(msg))
		return b.String()
	}
	lines := make([]string, len(p.rows))
	for i, r := range p.rows {
		if r.header {
			lines[i] = p.theme.DayHeader.Render(Truncate(r.day.Format("Mon 02 Jan"), w))
			continue
		}
		lines[i] = p.occRow(r.occ, w)
	}
	cursorRow := 0
	if len(p.selRows) > 0 {
		cursorRow = p.selRows[p.curIdx]
	}
	visible, top := scrollWindow(lines, cursorRow, max0(h))
	for i, line := range visible {
		rowIdx := top + i
		isCursor := len(p.selRows) > 0 && rowIdx == p.selRows[p.curIdx]
		if p.rows[rowIdx].header {
			b.WriteString(line)
		} else {
			b.WriteString(p.theme.SelectStyle(isCursor, p.focus == focusMiddle && !p.searching).Render(PadRight(line, w)))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (p *calendarPane) occRow(o model.Occurrence, w int) string {
	dot := colorDot(o.Color)
	when := o.Start.Format("15:04")
	if o.AllDay {
		when = "all-day"
	}
	repeat := ""
	if o.Event != nil && o.Event.Recurring() {
		repeat = " " + IconRepeat
	}
	line := fmt.Sprintf("%-7s %s %s%s", when, dot, oneLine(o.Summary), repeat)
	return Truncate(line, w)
}

// detailLines renders an icon-prefixed value that may span multiple lines (e.g.
// a multi-line address). It word-wraps to the pane width and indents every row
// after the first under the icon, so both the author's line breaks and long
// lines survive into the pane instead of being truncated.
func (p *calendarPane) detailLines(icon, value string, w int) string {
	iconW := lipgloss.Width(icon) + 1
	indent := strings.Repeat(" ", iconW)
	var b strings.Builder
	for i, line := range wrapLines(value, w-iconW) {
		prefix := icon + " "
		if i > 0 {
			prefix = indent
		}
		b.WriteString(p.theme.Value.Render(prefix+line) + "\n")
	}
	return b.String()
}

func (p *calendarPane) detailBody(w int) string {
	o, ok := p.selectedOcc()
	if !ok {
		return p.theme.ItemDim.Render("no selection")
	}
	var b strings.Builder
	b.WriteString(p.theme.Title.Render(Truncate(oneLine(o.Summary), w)) + "\n\n")

	when := o.Start.Format("Mon, Jan 2 2006")
	if o.AllDay {
		when += "  (all-day)"
	} else {
		when += fmt.Sprintf("  %s – %s", o.Start.Format("15:04"), o.End.Format("15:04"))
	}
	b.WriteString(p.theme.Value.Render(IconClock+" "+Truncate(when, w-2)) + "\n")

	if col, ok := p.colByID[o.CollectionID]; ok {
		b.WriteString(p.theme.Value.Render(colorDot(o.Color)+" "+Truncate(col.Name, w-2)) + "\n")
	}
	ev := o.Event
	if ev == nil {
		return b.String()
	}
	if ev.Location != "" {
		b.WriteString(p.detailLines(IconLocation, ev.Location, w))
	}
	if ev.Recurring() {
		b.WriteString(p.theme.Label.Render(IconRepeat+" "+Truncate(rruleSummary(ev.RRule), w-2)) + "\n")
	}
	if trig := ical.NotifyTrigger(ev.Alarms); trig != "" {
		b.WriteString(p.theme.Label.Render(IconNotify+" "+Truncate(displayNotify(trig), w-2)) + "\n")
	}
	if len(ev.Attendees) > 0 {
		b.WriteString(p.theme.Label.Render(fmt.Sprintf("%s %d attendee(s)", IconPerson, len(ev.Attendees))) + "\n")
	}
	if ev.Description != "" {
		b.WriteString("\n" + p.theme.Value.Render(wrap(ev.Description, w, 8)))
	}
	return b.String()
}

// ---- date helpers ----

func dayStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}
func startOfMonth(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
}
func weekStart(t time.Time) time.Time {
	return dayStart(t).AddDate(0, 0, -((int(t.Weekday()) + 6) % 7)) // Monday-based
}
func endOfMonth(t time.Time) time.Time { return startOfMonth(t).AddDate(0, 1, 0).AddDate(0, 0, -1) }
func sameDay(a, b time.Time) bool {
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

func colorDot(c model.Color) string { return colorGlyph(c, IconDot) }

func colorGlyph(c model.Color, glyph string) string {
	if c.Hex() == "" {
		return lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89")).Render(glyph)
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(c.Hex())).Render(glyph)
}

// displayNotify renders a VALARM trigger for the detail pane: relative
// durations as "10m before", absolute/odd values verbatim.
func displayNotify(trigger string) string {
	d, ok := ical.SplitTrigger(trigger)
	if !ok {
		return trigger
	}
	switch {
	case d < 0:
		return ical.HumanizeDuration(-d) + " before"
	case d > 0:
		return ical.HumanizeDuration(d) + " after"
	default:
		return "at start"
	}
}

// rruleSummary gives a short human description of a recurrence rule.
func rruleSummary(rule string) string {
	rule = strings.ToUpper(rule)
	switch {
	case strings.Contains(rule, "FREQ=DAILY"):
		return "repeats daily"
	case strings.Contains(rule, "FREQ=WEEKLY"):
		return "repeats weekly"
	case strings.Contains(rule, "FREQ=MONTHLY"):
		return "repeats monthly"
	case strings.Contains(rule, "FREQ=YEARLY"):
		return "repeats yearly"
	default:
		return "recurring"
	}
}

// wrap word-wraps s to width w, preserving the author's line breaks, and clips
// to at most maxLines rows.
func wrap(s string, w, maxLines int) string {
	lines := wrapLines(s, w)
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	return strings.Join(lines, "\n")
}

// wrapLines word-wraps s to a display width of w, returning one entry per
// resulting row. Existing newlines in s are preserved as row breaks. Runs
// without a break opportunity (long tokens, hashes, URLs) are hard-split
// mid-word: wordwrap would otherwise emit them as over-wide rows, which spill
// past the fixed-width column, wrap the terminal, and push the top row
// off-screen.
func wrapLines(s string, w int) []string {
	if w < 1 {
		w = 1
	}
	var out []string
	for _, line := range strings.Split(wordwrap.String(s, w), "\n") {
		out = append(out, hardSplit(line, w)...)
	}
	return out
}

// hardSplit breaks line into chunks of at most w display cells, splitting
// mid-word when no break opportunity fits. Lines already within w pass
// through untouched, so normal wrapped text (and blank lines) are unchanged.
func hardSplit(line string, w int) []string {
	if lipgloss.Width(line) <= w {
		return []string{line}
	}
	var (
		out  []string
		cur  strings.Builder
		curW int
	)
	flush := func() {
		out = append(out, cur.String())
		cur.Reset()
		curW = 0
	}
	for _, r := range line {
		rw := lipgloss.Width(string(r))
		if rw > w {
			rw = w // a rune wider than the column still gets its own row
		}
		if curW+rw > w {
			flush()
		}
		cur.WriteRune(r)
		curW += rw
	}
	flush()
	return out
}
