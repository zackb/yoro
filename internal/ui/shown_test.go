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
	cals []model.Collection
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
func (s fakeStore) DeleteEvent(context.Context, string, string) error {
	return nil
}
func (s fakeStore) DeleteContact(context.Context, string, string) error {
	return nil
}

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
