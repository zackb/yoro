package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zackb/yoro/internal/model"
	"github.com/zackb/yoro/internal/store"
)

// fakeStore is a minimal store.Store with canned calendars for the visibility
// persistence tests.
type fakeStore struct {
	cals    []model.Collection
	skipped map[string]bool
}

var _ store.Store = fakeStore{}

func (s fakeStore) Load(context.Context) error { return nil }
func (s fakeStore) Warnings() []string         { return nil }
func (s fakeStore) Sources() []store.SourceInfo {
	return []store.SourceInfo{{ID: "local", Name: "local", Type: store.TypeLocal}}
}
func (s fakeStore) Collections() []model.Collection  { return s.cals }
func (s fakeStore) Calendars() []model.Collection    { return s.cals }
func (s fakeStore) AddressBooks() []model.Collection { return nil }
func (s fakeStore) Occurrences(model.DateRange, map[string]bool) []model.Occurrence {
	return nil
}
func (s fakeStore) Contacts(string) []model.Contact { return nil }
func (s fakeStore) Todos(string) []model.Todo       { return nil }
func (s fakeStore) Search(store.Domain, string) []store.Match {
	return nil
}
func (s fakeStore) Reload(context.Context, string) error { return nil }
func (s fakeStore) CreateEvent(context.Context, string, model.Event) error {
	return nil
}
func (s fakeStore) CreateContact(context.Context, string, model.Contact) error {
	return nil
}
func (s fakeStore) UpdateEvent(context.Context, string, model.Event) error {
	return nil
}
func (s fakeStore) UpdateContact(context.Context, string, model.Contact) error {
	return nil
}
func (s fakeStore) DeleteEvent(context.Context, string, string, string) error {
	return nil
}
func (s fakeStore) DeleteContact(context.Context, string, string, string) error {
	return nil
}
func (s fakeStore) SetHidden(hidden map[string]bool) {
	s.skipped = map[string]bool{}
	for id, hide := range hidden {
		if hide {
			s.skipped[id] = true
		}
	}
}
func (s fakeStore) Loaded(colID string) bool { return !s.skipped[colID] }

// hiddenStore records the hidden set App.loadCmd passes to the store.
type hiddenStore struct {
	fakeStore
	got map[string]bool
}

var _ store.Store = &hiddenStore{}

func (s *hiddenStore) SetHidden(hidden map[string]bool) { s.got = hidden }

// testCals returns two calendars with realistic source-namespaced IDs.
func testCals() []model.Collection {
	return []model.Collection{
		{ID: "local\x1fcalendars/work", Source: "local", Name: "Work", Kind: model.KindCalendar},
		{ID: "local\x1fcalendars/personal", Source: "local", Name: "Personal", Kind: model.KindCalendar},
	}
}

// withShownPath points persistence at a temp file for one test.
func withShownPath(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "yoro", "shown-calendars.json")
	old := shownPath
	shownPath = path
	t.Cleanup(func() { shownPath = old })
	return path
}

func readShown(t *testing.T, path string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var out map[string]bool
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return out
}

// TestShownRoundTrip unchecks a calendar and quits; a fresh pane restores the
// persisted checkbox states.
func TestShownRoundTrip(t *testing.T) {
	path := withShownPath(t)
	cals := testCals()

	pane := newCalendarPane(DefaultTheme(), DefaultKeyMap(), fakeStore{cals: cals})
	pane.refresh()
	pane.focus = focusLeft
	pane.sidebarIdx = 1
	pane.toggleCollection() // uncheck Personal
	if pane.enabled[cals[1].ID] {
		t.Fatal("toggle did not uncheck")
	}
	if err := saveShown(pane.enabled); err != nil {
		t.Fatalf("saveShown: %v", err)
	}
	if got := readShown(t, path); len(got) != 2 || !got[cals[0].ID] || got[cals[1].ID] {
		t.Fatalf("file content = %v", got)
	}

	restored := newCalendarPane(DefaultTheme(), DefaultKeyMap(), fakeStore{cals: cals})
	restored.refresh()
	if !restored.enabled[cals[0].ID] || restored.enabled[cals[1].ID] {
		t.Errorf("restored enabled = %v", restored.enabled)
	}
}

// TestShownRefreshKeepsSessionToggles confirms a reload never clobbers an
// in-session toggle with the persisted state.
func TestShownRefreshKeepsSessionToggles(t *testing.T) {
	withShownPath(t)
	cals := testCals()
	if err := saveShown(map[string]bool{cals[0].ID: false}); err != nil {
		t.Fatal(err)
	}
	pane := newCalendarPane(DefaultTheme(), DefaultKeyMap(), fakeStore{cals: cals})
	pane.refresh()
	if pane.enabled[cals[0].ID] {
		t.Fatal("persisted unchecked state not applied")
	}
	// Re-check in-session, then reload: the toggle must survive.
	pane.focus = focusLeft
	pane.toggleCollection()
	pane.refresh()
	if !pane.enabled[cals[0].ID] {
		t.Error("reload clobbered the in-session toggle")
	}
}

// TestShownDefaultsAndCorrupt covers the edges: unknown IDs in the file are
// ignored, missing IDs default to shown, and a corrupt file shows everything.
func TestShownDefaultsAndCorrupt(t *testing.T) {
	path := withShownPath(t)
	cals := testCals()

	if err := saveShown(map[string]bool{"gone": false}); err != nil {
		t.Fatal(err)
	}
	pane := newCalendarPane(DefaultTheme(), DefaultKeyMap(), fakeStore{cals: cals})
	pane.refresh()
	for _, c := range cals {
		if !pane.enabled[c.ID] {
			t.Errorf("%s should default to shown", c.ID)
		}
	}

	if err := os.WriteFile(path, []byte("{nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	pane = newCalendarPane(DefaultTheme(), DefaultKeyMap(), fakeStore{cals: cals})
	pane.refresh()
	for _, c := range cals {
		if !pane.enabled[c.ID] {
			t.Errorf("%s should default to shown with corrupt file", c.ID)
		}
	}
}

// TestHiddenSet merges in-session toggles (winning) with persisted states for
// IDs the session hasn't seen yet.
func TestHiddenSet(t *testing.T) {
	pane := &calendarPane{
		enabled: map[string]bool{"a": true, "b": false},
		saved:   map[string]bool{"b": true, "c": false, "d": true},
	}
	got, want := pane.hiddenSet(), map[string]bool{"b": true, "c": true}
	if len(got) != len(want) || !got["b"] || !got["c"] {
		t.Errorf("hiddenSet = %v, want %v", got, want)
	}
}

// TestLoadAppliesHiddenSet confirms App.loadCmd hands the merged hidden set to
// the store before loading, so the first load already skips unchecked DAV
// calendars.
func TestLoadAppliesHiddenSet(t *testing.T) {
	withShownPath(t)
	cals := testCals()
	if err := saveShown(map[string]bool{cals[1].ID: false}); err != nil {
		t.Fatal(err)
	}
	st := &hiddenStore{fakeStore: fakeStore{cals: cals}}
	app := New(st)
	app.loadCmd()
	if len(st.got) != 1 || !st.got[cals[1].ID] {
		t.Errorf("hidden passed to Load = %v", st.got)
	}
}

// TestQuitPersistsVisibility drives q through the app: after load it writes
// the file, while quitting before the first load writes nothing (so an early
// quit can't wipe remembered states with an empty map).
func TestQuitPersistsVisibility(t *testing.T) {
	path := withShownPath(t)
	cals := testCals()
	q := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}

	app := New(fakeStore{cals: cals})
	if _, cmd := app.handleKey(q); cmd == nil {
		t.Fatal("q should quit")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("quit before load should not write the file")
	}

	app.cal.refresh()
	app.cal.focus = focusLeft
	app.cal.toggleCollection() // uncheck Work (sidebarIdx 0)
	if _, cmd := app.handleKey(q); cmd == nil {
		t.Fatal("q should quit")
	}
	if got := readShown(t, path); len(got) != 2 || got[cals[0].ID] || !got[cals[1].ID] {
		t.Fatalf("file content = %v", got)
	}
}

// TestQuitKeepsUnseenVisibility confirms quitting preserves the saved state of
// calendars whose source didn't load this session.
func TestQuitKeepsUnseenVisibility(t *testing.T) {
	path := withShownPath(t)
	cals := testCals()
	if err := saveShown(map[string]bool{"offline": false, cals[0].ID: false}); err != nil {
		t.Fatal(err)
	}
	app := New(fakeStore{cals: cals})
	app.cal.refresh()
	app.cal.focus = focusLeft
	app.cal.toggleCollection() // re-check Work (sidebarIdx 0)
	app.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})

	got := readShown(t, path)
	if shown, ok := got["offline"]; !ok || shown {
		t.Errorf("unseen calendar lost its hidden state: %v", got)
	}
	if !got[cals[0].ID] {
		t.Errorf("session toggle should win over the saved state: %v", got)
	}
}

// TestKeysIgnoredWhileLoading confirms a calendar can't be toggled during a
// load, while quit still works.
func TestKeysIgnoredWhileLoading(t *testing.T) {
	withShownPath(t)
	cals := testCals()
	app := New(fakeStore{cals: cals})
	app.cal.refresh()
	app.cal.focus = focusLeft
	space := tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}

	app.handleKey(space)
	if !app.cal.enabled[cals[0].ID] {
		t.Error("toggle should be ignored while loading")
	}
	if _, cmd := app.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}); cmd == nil {
		t.Error("quit should work while loading")
	}

	app.loading = false
	app.handleKey(space)
	if app.cal.enabled[cals[0].ID] {
		t.Error("toggle should work once loaded")
	}
}
