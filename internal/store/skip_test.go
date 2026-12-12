package store

import (
	"context"
	"sync"
	"testing"

	"github.com/zackb/yoro/internal/model"
)

// recordBackend is a Backend that records which collections were fetched.
type recordBackend struct {
	mu      sync.Mutex
	cals    []model.Collection
	fetched map[string]int
}

func (b *recordBackend) note(colID string) {
	b.mu.Lock()
	b.fetched[colID]++
	b.mu.Unlock()
}

func (b *recordBackend) counts() map[string]int {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]int{}
	for k, v := range b.fetched {
		out[k] = v
	}
	return out
}

func (b *recordBackend) Collections(context.Context) ([]model.Collection, error) {
	return b.cals, nil
}
func (b *recordBackend) Events(_ context.Context, colID string) ([]model.Event, error) {
	b.note(colID)
	return nil, nil
}
func (b *recordBackend) Todos(_ context.Context, colID string) ([]model.Todo, error) {
	b.note(colID)
	return nil, nil
}
func (b *recordBackend) Contacts(context.Context, string) ([]model.Contact, error) {
	return nil, nil
}

// TestLoadSkipsHidden pins the fast-startup contract: hidden collections are
// listed but never fetched, report unloaded, and Reload fetches them back.
func TestLoadSkipsHidden(t *testing.T) {
	cals := []model.Collection{
		{ID: "s\x1fcalendars/a", Source: "s", Name: "A", Kind: model.KindCalendar},
		{ID: "s\x1fcalendars/b", Source: "s", Name: "B", Kind: model.KindCalendar},
	}
	be := &recordBackend{cals: cals, fetched: map[string]int{}}
	st := New(Source{SourceInfo: SourceInfo{ID: "s", Name: "s", Type: TypeLocal}, Backend: be})
	st.SetHidden(map[string]bool{cals[1].ID: true})

	if err := st.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := st.Calendars(); len(got) != 2 {
		t.Fatalf("hidden calendar should still be listed, got %d", len(got))
	}
	// Plain backend: Events + Todos = 2 fetch calls per loaded collection.
	if got := be.counts(); got[cals[0].ID] != 2 || got[cals[1].ID] != 0 {
		t.Fatalf("fetch counts = %v", got)
	}
	if !st.Loaded(cals[0].ID) || st.Loaded(cals[1].ID) {
		t.Fatal("Loaded flags wrong after skip")
	}
	if !st.Loaded("unknown") {
		t.Error("unknown IDs should report loaded")
	}

	if err := st.Reload(context.Background(), cals[1].ID); err != nil {
		t.Fatal(err)
	}
	if !st.Loaded(cals[1].ID) {
		t.Error("Reload should clear the skipped flag")
	}
	if got := be.counts(); got[cals[1].ID] != 2 {
		t.Errorf("Reload should fetch, counts = %v", got)
	}

	st.SetHidden(nil)
	if err := st.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !st.Loaded(cals[1].ID) {
		t.Error("unhidden Load should fetch everything")
	}
}
