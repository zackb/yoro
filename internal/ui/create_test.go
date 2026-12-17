package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/zackb/yoro/internal/model"
)

func typeRunes(f *createForm, s string) {
	for _, r := range s {
		f.update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func press(f *createForm, t tea.KeyType) { f.update(tea.KeyMsg{Type: t}) }

// TestContactFormBuildsAllFields drives the form like a user: it fills the
// structured name, adds extra typed rows, cycles a type, fills an address, and
// confirms buildContact captures everything. It also renders at a short height
// to exercise scrolling without panicking.
func TestContactFormBuildsAllFields(t *testing.T) {
	book := model.Collection{Name: "Personal", Kind: model.KindAddressBook}
	f := newContactForm(DefaultTheme(), book, "local")

	// Render small to exercise the scroll window.
	if f.view(60, 14) == "" {
		t.Fatal("empty form view")
	}

	// Focus is on the first field (Prefix). Type the name components.
	typeRunes(f, "Dr.")
	press(f, tea.KeyTab) // First
	typeRunes(f, "Ada")
	press(f, tea.KeyTab) // Middle
	press(f, tea.KeyTab) // Last
	typeRunes(f, "Lovelace")

	// Jump to the first email row and fill it, then add a second.
	f.focus = indexOfGroup(f, "email")
	f.syncFocus()
	typeRunes(f, "ada@home.example")
	f.update(tea.KeyMsg{Type: tea.KeyCtrlT}) // cycle type home->work
	f.update(tea.KeyMsg{Type: tea.KeyCtrlN}) // add a second email row (now focused)
	typeRunes(f, "ada@work.example")

	// Fill the address (focus its first sub-input: Street).
	f.focus = indexOfGroup(f, "address")
	f.syncFocus()
	typeRunes(f, "1 Engine Way")
	press(f, tea.KeyTab) // City
	typeRunes(f, "London")

	c, err := f.buildContact()
	if err != nil {
		t.Fatalf("buildContact: %v", err)
	}
	if c.Name.Given != "Ada" || c.Name.Family != "Lovelace" || c.Name.Prefix != "Dr." {
		t.Errorf("structured name: %+v", c.Name)
	}
	if c.FN != "Dr. Ada Lovelace" {
		t.Errorf("derived FN: %q", c.FN)
	}
	if len(c.Emails) != 2 {
		t.Fatalf("emails: %+v", c.Emails)
	}
	if c.Emails[0].Value != "ada@home.example" || len(c.Emails[0].Types) == 0 || c.Emails[0].Types[0] != "work" {
		t.Errorf("first email/type: %+v", c.Emails[0])
	}
	if c.Emails[1].Value != "ada@work.example" {
		t.Errorf("second email: %+v", c.Emails[1])
	}
	if len(c.Addresses) != 1 || c.Addresses[0].Street != "1 Engine Way" || c.Addresses[0].Locality != "London" {
		t.Errorf("address: %+v", c.Addresses)
	}
}

// TestContactFormRequiresName rejects an empty name.
func TestContactFormRequiresName(t *testing.T) {
	f := newContactForm(DefaultTheme(), model.Collection{Name: "B"}, "")
	if _, err := f.buildContact(); err == nil {
		t.Fatal("expected error for missing name")
	}
}

// TestContactFormDeleteLastRowClears confirms removing the only row of a group
// clears it instead of dropping the group (so it stays addable).
func TestContactFormDeleteLastRowClears(t *testing.T) {
	f := newContactForm(DefaultTheme(), model.Collection{Name: "B"}, "")
	before := f.groupCount("email")
	f.focus = indexOfGroup(f, "email")
	f.syncFocus()
	typeRunes(f, "x@y.z")
	f.update(tea.KeyMsg{Type: tea.KeyCtrlD}) // delete -> should clear, not remove
	if got := f.groupCount("email"); got != before {
		t.Errorf("group count changed: before %d after %d", before, got)
	}
	for i := range f.fields {
		if f.fields[i].group == "email" && f.fields[i].input.Value() != "" {
			t.Errorf("email row not cleared: %q", f.fields[i].input.Value())
		}
	}
}

// TestEventFormBuildsNewFields confirms the calendar form captures location,
// description and URL.
func TestEventFormBuildsNewFields(t *testing.T) {
	f := newEventForm(DefaultTheme(), model.Collection{Name: "Cal"}, "", time.Time{})
	setText(f, "summary", "Standup")
	setText(f, "location", "Room 5")
	setText(f, "description", "daily sync")
	setText(f, "url", "https://meet.example")
	ev, err := f.buildEvent()
	if err != nil {
		t.Fatalf("buildEvent: %v", err)
	}
	if ev.Location != "Room 5" || ev.Description != "daily sync" || ev.URL != "https://meet.example" {
		t.Errorf("event fields: loc=%q desc=%q url=%q", ev.Location, ev.Description, ev.URL)
	}
}

// TestNotifyFieldAboveDescription pins the Notify field just above Description.
func TestNotifyFieldAboveDescription(t *testing.T) {
	f := newEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", time.Time{})
	ni, di := -1, -1
	for i := range f.fields {
		switch f.fields[i].key {
		case "notify":
			ni = i
		case "description":
			di = i
		}
	}
	if ni < 0 || di < 0 || di != ni+1 {
		t.Fatalf("notify at %d, description at %d; want adjacent with notify first", ni, di)
	}
	if f.fields[ni].label != "Notify" {
		t.Errorf("label = %q, want Notify", f.fields[ni].label)
	}
}

// TestEventFormNotifyCapture confirms the Notify field parses to a VALARM trigger.
func TestEventFormNotifyCapture(t *testing.T) {
	f := newEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", time.Time{})
	setText(f, "summary", "Standup")
	setText(f, "notify", "1h30m")
	ev, err := f.buildEvent()
	if err != nil {
		t.Fatalf("buildEvent: %v", err)
	}
	if len(ev.Alarms) != 1 || ev.Alarms[0].Trigger != "-PT1H30M" {
		t.Errorf("alarms: %+v", ev.Alarms)
	}
}

// TestEventFormNotifyValidation rejects unparseable Notify input.
func TestEventFormNotifyValidation(t *testing.T) {
	f := newEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", time.Time{})
	setText(f, "summary", "Standup")
	setText(f, "notify", "soon")
	if _, err := f.buildEvent(); err == nil || !strings.Contains(err.Error(), "notify") {
		t.Errorf("expected a notify error, got %v", err)
	}
}

// TestEventFormNotifyPreserve confirms an untouched Notify field keeps the
// original managed alarms verbatim, while clearing it removes them. Absolute
// alarms are never claimed by the form (UpdateEvent preserves them from raw).
func TestEventFormNotifyPreserve(t *testing.T) {
	start := time.Now()
	orig := model.Event{Summary: "S", Start: start, End: start.Add(time.Hour), Alarms: []model.Alarm{
		{Action: "DISPLAY", Trigger: "-PT2H", Description: "ping"},
		{Action: "DISPLAY", Trigger: "20260616T090000Z"},
	}}

	untouched := newEditEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", orig)
	ev, err := untouched.buildEvent()
	if err != nil {
		t.Fatalf("buildEvent: %v", err)
	}
	if len(ev.Alarms) != 1 || ev.Alarms[0] != orig.Alarms[0] {
		t.Errorf("untouched alarms not verbatim: %+v", ev.Alarms)
	}

	cleared := newEditEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", orig)
	setText(cleared, "notify", "")
	ev, err = cleared.buildEvent()
	if err != nil {
		t.Fatalf("buildEvent: %v", err)
	}
	if len(ev.Alarms) != 0 {
		t.Errorf("cleared notify should drop managed alarms: %+v", ev.Alarms)
	}
}

// TestEventFormNotifyMultiple confirms the Notify field holds several reminders
// as a comma-separated list: prefill joins them, capture parses each to its own
// VALARM, an untouched field keeps them verbatim, and one bad token fails.
func TestEventFormNotifyMultiple(t *testing.T) {
	start := time.Now()
	orig := model.Event{Summary: "S", Start: start, End: start.Add(time.Hour), Alarms: []model.Alarm{
		{Action: "DISPLAY", Trigger: "-P1D", Description: "early"},
		{Action: "DISPLAY", Trigger: "-PT10M", Description: "late"},
		{Action: "EMAIL", Trigger: "-PT1D"},
	}}

	if got := notifyPrefill(orig); got != "1d, 10m" {
		t.Errorf("multi prefill = %q, want %q", got, "1d, 10m")
	}

	// Untouched: both managed alarms survive verbatim; the EMAIL one is not claimed.
	untouched := newEditEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", orig)
	ev, err := untouched.buildEvent()
	if err != nil {
		t.Fatalf("buildEvent: %v", err)
	}
	if len(ev.Alarms) != 2 || ev.Alarms[0] != orig.Alarms[0] || ev.Alarms[1] != orig.Alarms[1] {
		t.Fatalf("untouched multi alarms not verbatim: %+v", ev.Alarms)
	}

	// Edited: each token becomes its own alarm; no merging into one.
	edited := newEditEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", orig)
	setText(edited, "notify", "2d, 1h30m")
	ev, err = edited.buildEvent()
	if err != nil {
		t.Fatalf("buildEvent: %v", err)
	}
	if len(ev.Alarms) != 2 || ev.Alarms[0].Trigger != "-P2D" || ev.Alarms[1].Trigger != "-PT1H30M" {
		t.Errorf("multi capture: %+v", ev.Alarms)
	}

	// One bad token fails the whole field.
	bad := newEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", time.Time{})
	setText(bad, "summary", "Standup")
	setText(bad, "notify", "1d, soon")
	if _, err := bad.buildEvent(); err == nil || !strings.Contains(err.Error(), "notify") {
		t.Errorf("expected a notify error, got %v", err)
	}
}

// TestComposeRRule covers frequency, interval and until serialization for both
// timed and all-day events.
func TestComposeRRule(t *testing.T) {
	cases := []struct {
		freq, interval, until string
		allDay                bool
		want                  string
	}{
		{"None", "1", "", false, ""},
		{"Daily", "1", "", false, "FREQ=DAILY"},
		{"Weekly", "2", "", false, "FREQ=WEEKLY;INTERVAL=2"},
		{"Monthly", "", "", false, "FREQ=MONTHLY"},
		{"Daily", "1", "2026-12-31", false, "FREQ=DAILY;UNTIL=20261231T235959Z"},
		{"Yearly", "1", "2026-12-31", true, "FREQ=YEARLY;UNTIL=20261231"},
	}
	for _, c := range cases {
		if got := composeRRule(c.freq, c.interval, c.until, c.allDay); got != c.want {
			t.Errorf("composeRRule(%q,%q,%q,allDay=%v) = %q, want %q", c.freq, c.interval, c.until, c.allDay, got, c.want)
		}
	}
}

// TestParseRRule covers the picker-modeled subset and the modeled flag that
// flags rules the picker can't represent.
func TestParseRRule(t *testing.T) {
	cases := []struct {
		rule                  string
		freq, interval, until string
		modeled               bool
	}{
		{"", "None", "1", "", true},
		{"FREQ=DAILY", "Daily", "1", "", true},
		{"FREQ=WEEKLY;INTERVAL=2", "Weekly", "2", "", true},
		{"FREQ=MONTHLY;UNTIL=20261231T235959Z", "Monthly", "1", "2026-12-31", true},
		{"FREQ=WEEKLY;BYDAY=MO,WE,FR", "Weekly", "1", "", false},
		{"FREQ=DAILY;COUNT=10", "Daily", "1", "", false},
		{"FREQ=HOURLY", "None", "1", "", false},
	}
	for _, c := range cases {
		freq, interval, until, modeled := parseRRule(c.rule)
		if freq != c.freq || interval != c.interval || until != c.until || modeled != c.modeled {
			t.Errorf("parseRRule(%q) = (%q,%q,%q,%v), want (%q,%q,%q,%v)",
				c.rule, freq, interval, until, modeled, c.freq, c.interval, c.until, c.modeled)
		}
	}
}

// TestEventFormBuildsRecurrence drives the picker and confirms buildEvent emits
// the composed rule.
func TestEventFormBuildsRecurrence(t *testing.T) {
	f := newEventForm(DefaultTheme(), model.Collection{Name: "Cal"}, "", time.Time{})
	setText(f, "summary", "Standup")
	setChoice(f, "repeat", "Weekly")
	setText(f, "interval", "2")
	ev, err := f.buildEvent()
	if err != nil {
		t.Fatalf("buildEvent: %v", err)
	}
	if ev.RRule != "FREQ=WEEKLY;INTERVAL=2" {
		t.Errorf("rrule: %q", ev.RRule)
	}
}

// TestEventFormPreservesUnmodeledRule confirms editing an event with a rule the
// picker can't represent keeps it verbatim when the cadence isn't touched, but
// regenerates from the picker once the user changes it.
func TestEventFormPreservesUnmodeledRule(t *testing.T) {
	start := time.Date(2026, 6, 15, 9, 0, 0, 0, time.Local)
	orig := model.Event{
		UID: "e-1", Summary: "Standup", Start: start, End: start.Add(time.Hour),
		RRule: "FREQ=WEEKLY;BYDAY=MO,WE,FR",
	}

	// Untouched: the BYDAY rule survives verbatim.
	f := newEditEventForm(DefaultTheme(), model.Collection{Name: "Cal"}, "", orig)
	ev, err := f.buildEvent()
	if err != nil {
		t.Fatalf("buildEvent: %v", err)
	}
	if ev.RRule != "FREQ=WEEKLY;BYDAY=MO,WE,FR" {
		t.Errorf("unmodeled rule not preserved: %q", ev.RRule)
	}

	// Changed cadence: regenerate from the picker (BYDAY intentionally dropped).
	f = newEditEventForm(DefaultTheme(), model.Collection{Name: "Cal"}, "", orig)
	setChoice(f, "repeat", "Daily")
	ev, err = f.buildEvent()
	if err != nil {
		t.Fatalf("buildEvent: %v", err)
	}
	if ev.RRule != "FREQ=DAILY" {
		t.Errorf("changed cadence not regenerated: %q", ev.RRule)
	}
}

// TestContactTypeChipIsFocusable confirms the TYPE chip is its own focus stop:
// tabbing past the email value lands on it, and ←/→ cycles the type (no ctrl+t
// needed) while leaving the value untouched.
func TestContactTypeChipIsFocusable(t *testing.T) {
	f := newContactForm(DefaultTheme(), model.Collection{Name: "B"}, "")
	setText(f, "first", "Ada")
	f.focus = indexOfGroup(f, "email")
	f.syncFocus()
	typeRunes(f, "ada@home.example")

	// Tab off the value: the next stop is the chip, not the next field.
	press(f, tea.KeyTab)
	if !f.cur().typ {
		t.Fatalf("tab did not land on the type chip: %+v", f.cur())
	}

	// emailTypes = {home, work, other}: → advances home→work.
	press(f, tea.KeyRight)
	c, err := f.buildContact()
	if err != nil {
		t.Fatalf("buildContact: %v", err)
	}
	if len(c.Emails) != 1 || c.Emails[0].Value != "ada@home.example" {
		t.Fatalf("value corrupted by chip cycling: %+v", c.Emails)
	}
	if len(c.Emails[0].Types) == 0 || c.Emails[0].Types[0] != "work" {
		t.Errorf("type not cycled with arrow: %+v", c.Emails[0].Types)
	}

	// ← steps back to home.
	press(f, tea.KeyLeft)
	c, _ = f.buildContact()
	if len(c.Emails[0].Types) == 0 || c.Emails[0].Types[0] != "home" {
		t.Errorf("left did not return to home: %+v", c.Emails[0].Types)
	}
}

// TestAddressChipIsFirstStop confirms the address TYPE chip — which renders on
// the header line above the components — is the group's first focus stop, so
// tabbing into the address lands on it instead of jumping past the components.
func TestAddressChipIsFirstStop(t *testing.T) {
	f := newContactForm(DefaultTheme(), model.Collection{Name: "B"}, "")
	// Walk to the very first ref of the address group.
	for i, r := range f.refs() {
		if f.fields[r.fi].group == "address" {
			f.focus = i
			break
		}
	}
	f.syncFocus()
	if !(f.cur().typ && f.fields[f.cur().fi].kind == kindAddr) {
		t.Fatalf("address group's first focus stop is not the chip: %+v", f.cur())
	}
	// ←/→ cycles it right here, no tabbing through components first.
	press(f, tea.KeyRight) // addrTypes = {home, work, other}: home->work
	if got := f.fields[f.cur().fi].types[f.fields[f.cur().fi].typeIdx]; got != "work" {
		t.Errorf("address chip not cycled: %q", got)
	}
}

// TestHelpTextIsContextual confirms the add/remove and cycle hints appear only
// where they apply, matching the app's context-sensitive status bar.
func TestHelpTextIsContextual(t *testing.T) {
	f := newContactForm(DefaultTheme(), model.Collection{Name: "B"}, "")

	// A plain field offers no ^n/←→ hints.
	if h := f.helpText(); strings.Contains(h, "^n") || strings.Contains(h, "←/→") {
		t.Errorf("plain field help should be bare: %q", h)
	}

	// On an email row the add/remove hint appears.
	f.focus = indexOfGroup(f, "email")
	f.syncFocus()
	if h := f.helpText(); !strings.Contains(h, "^n add") || !strings.Contains(h, "^d remove") {
		t.Errorf("group field missing add/remove hint: %q", h)
	}

	// Tabbing to the chip adds the type-cycle hint too.
	press(f, tea.KeyTab)
	if h := f.helpText(); !strings.Contains(h, "←/→ type") {
		t.Errorf("chip missing type hint: %q", h)
	}

	// The event recurrence picker labels the cycle hint with the field name.
	e := newEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", time.Time{})
	for i, r := range e.refs() {
		if e.fields[r.fi].key == "repeat" {
			e.focus = i
			break
		}
	}
	e.syncFocus()
	if h := e.helpText(); !strings.Contains(h, "←/→ repeat") {
		t.Errorf("repeat picker missing cycle hint: %q", h)
	}
}

// TestHelpRendersInView guards against the help line being clipped off the
// bottom of the modal (Column reserves a title row, so the height budget must
// account for it). It also confirms the packed hints survive into the output.
func TestHelpRendersInView(t *testing.T) {
	f := newContactForm(DefaultTheme(), model.Collection{Name: "P"}, "local")
	f.focus = indexOfGroup(f, "email")
	f.syncFocus()
	press(f, tea.KeyTab) // chip: the longest (wrapping) help

	out := stripANSI(f.view(100, 40))
	for _, want := range []string{"^n add", "^d remove", "←/→ type", "esc cancel"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered form is missing help hint %q", want)
		}
	}
}

// stripANSI removes escape sequences so rendered output can be substring-checked.
func stripANSI(s string) string {
	var b strings.Builder
	skip := false
	for _, r := range s {
		if r == '\x1b' {
			skip = true
			continue
		}
		if skip {
			if r == 'm' {
				skip = false
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// setChoice selects the given option on a kindChoice field by key.
func setChoice(f *createForm, key, opt string) {
	for i := range f.fields {
		fld := &f.fields[i]
		if fld.kind == kindChoice && fld.key == key {
			fld.typeIdx = indexOf(fld.types, opt)
			return
		}
	}
}

// indexOfGroup returns the focus index of the first editable input of the given
// group, skipping the TYPE chip (which can be the group's first focus stop).
func indexOfGroup(f *createForm, group string) int {
	for i, r := range f.refs() {
		if f.fields[r.fi].group == group && !r.typ {
			return i
		}
	}
	return 0
}

// setText sets the value of a plain text field by key. On the multi-line
// description it distributes val across the stacked inputs by line.
func setText(f *createForm, key, val string) {
	for i := range f.fields {
		fld := &f.fields[i]
		if fld.key != key {
			continue
		}
		switch fld.kind {
		case kindText:
			fld.input.SetValue(val)
			return
		case kindMulti:
			parts := strings.Split(val, "\n")
			for s := range fld.sub {
				v := ""
				if s < len(parts) {
					v = parts[s]
				}
				fld.sub[s].SetValue(v)
			}
			return
		}
	}
}

// TestFormWidthIs80Percent pins the modal sizing: 80% of the terminal width,
// floored so narrow terminals keep the label/input columns usable. Inputs
// stretch to fill the inner width.
func TestFormWidthIs80Percent(t *testing.T) {
	f := newEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", time.Time{})
	if got := modalWidthOf(t, f.view(100, 40)); got != 80 {
		t.Errorf("modal width at term 100 = %d, want 80", got)
	}
	if got := modalWidthOf(t, f.view(60, 40)); got != minFormWidth {
		t.Errorf("modal width at term 60 = %d, want floor %d", got, minFormWidth)
	}
	f.view(100, 40)
	if want := 80 - 2 - (2 + labelW + 1) - inputSlop; f.fields[0].input.Width != want {
		t.Errorf("input width = %d, want %d", f.fields[0].input.Width, want)
	}
}

// modalWidthOf measures the rendered modal's outer width from its top border.
func modalWidthOf(t *testing.T, view string) int {
	t.Helper()
	for _, l := range strings.Split(stripANSI(view), "\n") {
		if i := strings.Index(l, "╭"); i >= 0 {
			if j := strings.Index(l, "╮"); j > i {
				return lipgloss.Width(l[i : j+len("╮")])
			}
		}
	}
	t.Fatal("no modal border found in view")
	return 0
}

// TestEventDescriptionIsBottomMultiline pins the description placement (last
// row) and shape (stacked inputs, one focus stop each, joined with newlines).
func TestEventDescriptionIsBottomMultiline(t *testing.T) {
	f := newEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", time.Time{})
	last := f.fields[len(f.fields)-1]
	if last.key != "description" || last.kind != kindMulti {
		t.Fatalf("last field = %q/%v, want description/kindMulti", last.key, last.kind)
	}
	if len(last.sub) != descRows {
		t.Fatalf("description rows = %d, want %d", len(last.sub), descRows)
	}
	stops := 0
	for _, r := range f.refs() {
		if f.fields[r.fi].key == "description" {
			stops++
		}
	}
	if stops != descRows {
		t.Errorf("description focus stops = %d, want %d", stops, descRows)
	}
	setText(f, "summary", "Standup")
	setText(f, "description", "line one\nline two")
	ev, err := f.buildEvent()
	if err != nil {
		t.Fatalf("buildEvent: %v", err)
	}
	if ev.Description != "line one\nline two" {
		t.Errorf("description = %q", ev.Description)
	}
}

// TestPrefilledInputsShowHead pins the edit-modal readability fix: pre-filled
// values open with the cursor at the start and a scroll window refreshed for
// the rendered width, so the head is visible across the full input — not a
// stale narrow slice (nor the scrolled tail).
func TestPrefilledInputsShowHead(t *testing.T) {
	// MARK sits past the stale 27-char slice a width-26 window shows; only a
	// refreshed full-width window reveals it.
	head := "HEAD-" + strings.Repeat("x", 45) + "-MARK-" + strings.Repeat("y", 100)
	now := time.Now()
	orig := model.Event{Summary: head, Start: now, End: now.Add(time.Hour),
		Location: head, Description: head}
	f := newEditEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", orig)
	if got := f.fields[0].input.Position(); got != 0 {
		t.Errorf("summary cursor = %d, want 0", got)
	}
	for i := range f.fields {
		if f.fields[i].key == "description" && f.fields[i].sub[0].Position() != 0 {
			t.Errorf("description cursor = %d, want 0", f.fields[i].sub[0].Position())
		}
	}
	out := stripANSI(f.view(100, 40))
	if !strings.Contains(out, "HEAD-xxxx") {
		t.Error("rendered form does not show the head of pre-filled values")
	}
	if !strings.Contains(out, "-MARK-") {
		t.Error("stale scroll window: content past the initial narrow slice is not shown")
	}
}

// TestFormBodyLinesFitInnerWidth guards the no-wrap invariant: every rendered
// body row must fit the modal's inner width, or lipgloss word-wraps it onto a
// fragment row and the modal grows a row (pushing the top off-screen).
func TestFormBodyLinesFitInnerWidth(t *testing.T) {
	long := strings.Repeat("z", 200)
	now := time.Now()
	forms := []*createForm{
		newEditEventForm(DefaultTheme(), model.Collection{Name: "C"}, "",
			model.Event{Summary: long, Start: now, End: now.Add(time.Hour),
				Location: long, URL: long, Description: long}),
		newEditContactForm(DefaultTheme(), model.Collection{Name: "B"}, "",
			model.Contact{Name: model.StructuredName{Given: long},
				Emails: []model.TypedValue{{Value: long}}, Note: long}),
	}
	for _, f := range forms {
		f.view(100, 40) // sizes inputs
		lines, _ := f.bodyLines()
		for _, l := range lines {
			if w := lipgloss.Width(l); w > 78 {
				t.Errorf("body row exceeds inner width 78: width %d: %.40q…", w, l)
			}
		}
	}
}

// TestEditDescriptionKeepsLongValues confirms a loaded description with more
// lines than inputs grows instead of dropping content.
func TestEditDescriptionKeepsLongValues(t *testing.T) {
	start := time.Now()
	orig := model.Event{Summary: "S", Start: start, End: start.Add(time.Hour),
		Description: "l1\nl2\nl3\nl4\nl5\nl6\nl7"}
	f := newEditEventForm(DefaultTheme(), model.Collection{Name: "C"}, "", orig)
	ev, err := f.buildEvent()
	if err != nil {
		t.Fatalf("buildEvent: %v", err)
	}
	if ev.Description != orig.Description {
		t.Errorf("description = %q, want %q", ev.Description, orig.Description)
	}
}

// TestEditKeepsETag confirms an edited item carries the loaded ETag, which DAV
// updates need to detect conflicting server changes.
func TestEditKeepsETag(t *testing.T) {
	now := time.Now()
	ef := newEditEventForm(DefaultTheme(), model.Collection{}, "",
		model.Event{Summary: "S", Start: now, End: now.Add(time.Hour), ETag: "v1"})
	ev, err := ef.buildEvent()
	if err != nil {
		t.Fatal(err)
	}
	if ev.ETag != "v1" {
		t.Errorf("event ETag = %q, want v1", ev.ETag)
	}
	cf := newEditContactForm(DefaultTheme(), model.Collection{}, "",
		model.Contact{Name: model.StructuredName{Given: "Ada"}, ETag: "v1"})
	c, err := cf.buildContact()
	if err != nil {
		t.Fatal(err)
	}
	if c.ETag != "v1" {
		t.Errorf("contact ETag = %q, want v1", c.ETag)
	}
}

// TestDeletePromptKeepsETag confirms the delete prompt carries the ETag of the
// item shown to the user.
func TestDeletePromptKeepsETag(t *testing.T) {
	withShownPath(t)
	app := New(fakeStore{})
	app.cal.rows = []agendaRow{{occ: model.Occurrence{Event: &model.Event{Path: "/e", ETag: "v1"}}}}
	app.cal.selRows = []int{0}
	app.openDelete()
	if app.confirm == nil || app.confirm.etag != "v1" {
		t.Errorf("event prompt = %+v, want etag v1", app.confirm)
	}

	app.mode = ModeContacts
	app.con.all = []model.Contact{{Path: "/c", ETag: "v2"}}
	app.con.filtered = []int{0}
	app.openDelete()
	if app.confirm == nil || app.confirm.etag != "v2" {
		t.Errorf("contact prompt = %+v, want etag v2", app.confirm)
	}
}
