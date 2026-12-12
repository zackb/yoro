// Package store loads collections from a Backend, indexes them in memory, and
// exposes a read-only, recurrence-aware facade to the UI. The Backend boundary
// is the seam for a future CalDAV/CardDAV implementation; the UI depends only
// on Store, never on a concrete backend.
package store

import (
	"context"
	"errors"

	"github.com/zackb/yoro/internal/model"
	"github.com/zackb/yoro/internal/store/dav"
)

// Backend reads raw collections and their items. The local filesystem backend
// implements this today; a DAV backend will later implement WriteBackend.
type Backend interface {
	Collections(ctx context.Context) ([]model.Collection, error)
	Events(ctx context.Context, colID string) ([]model.Event, error)
	Todos(ctx context.Context, colID string) ([]model.Todo, error)
	Contacts(ctx context.Context, colID string) ([]model.Contact, error)
}

// Connector is an optional Backend that needs a network handshake before its
// collections can be enumerated. Connect runs inside Load, off the UI thread,
// so a slow or unreachable server never blocks startup.
type Connector interface {
	Connect(ctx context.Context) error
}

// WriteBackend adds mutation. Defined now to fix the seam; implemented by a
// future local-write or DAV backend, not in milestone 1.
type WriteBackend interface {
	Backend
	PutEvent(ctx context.Context, colID string, e model.Event) error
	UpdateEvent(ctx context.Context, colID string, e model.Event) error
	DeleteEvent(ctx context.Context, colID, path, etag string) error
	PutContact(ctx context.Context, colID string, c model.Contact) error
	UpdateContact(ctx context.Context, colID string, c model.Contact) error
	DeleteContact(ctx context.Context, colID, path, etag string) error
}

// Source kinds, mirroring config source types, used for provenance display.
const (
	TypeLocal = "local"
	TypeDAV   = "dav"
)

// SourceInfo identifies a configured source for provenance display in the UI.
type SourceInfo struct {
	ID   string
	Name string
	Type string // TypeLocal | TypeDAV
}

// Source pairs a backend with its identity. The store browses any number of
// sources at once; each collection records the source it came from.
type Source struct {
	SourceInfo
	Backend Backend
}

// LocalSource builds a Source backed by a local filesystem backend.
func LocalSource(id, name, calendarsDir, contactsDir string) Source {
	return Source{
		SourceInfo: SourceInfo{ID: id, Name: name, Type: TypeLocal},
		Backend:    NewLocal(id, calendarsDir, contactsDir),
	}
}

// DAVSource builds a Source backed by a read-only CalDAV/CardDAV backend. The
// backend connects lazily: discovery happens during Store.Load (off the UI
// thread), not here, so construction never touches the network.
func DAVSource(id, name, endpoint, username, password string) Source {
	return Source{
		SourceInfo: SourceInfo{ID: id, Name: name, Type: TypeDAV},
		Backend:    dav.New(id, endpoint, username, password),
	}
}

// Compile-time assurance that the DAV backend satisfies WriteBackend.
var _ WriteBackend = (*dav.DAV)(nil)

// ErrReadOnly is returned when a create targets a source whose backend does not
// support writing.
var ErrReadOnly = errors.New("store: source is read-only")

// Domain selects what a search ranges over.
type Domain int

const (
	DomainCalendar Domain = iota
	DomainContacts
)

// Match is a single search hit.
type Match struct {
	Domain     Domain
	Collection string
	Label      string
	Index      int // position within the relevant ordered slice
}

// Store is the UI-facing facade: it caches parsed data, maintains indexes, and
// expands recurrence within a window.
type Store interface {
	// Load scans and parses everything from every source.
	Load(ctx context.Context) error
	// Warnings returns non-fatal problems from the most recent Load, such as a
	// source that failed to connect or enumerate (one human-readable line each).
	Warnings() []string
	// Sources returns the configured sources, in order, for provenance display.
	Sources() []SourceInfo
	// Collections returns all collections (calendars and address books).
	Collections() []model.Collection
	// Calendars returns just calendar collections.
	Calendars() []model.Collection
	// AddressBooks returns just address-book collections.
	AddressBooks() []model.Collection
	// Occurrences returns recurrence-expanded instances starting within window,
	// limited to enabled collections (nil enabled means "all"), sorted by start.
	Occurrences(window model.DateRange, enabled map[string]bool) []model.Occurrence
	// Contacts returns the contacts of one address book, sorted by display name.
	Contacts(colID string) []model.Contact
	// Todos returns the todos of one calendar.
	Todos(colID string) []model.Todo
	// Search ranges over the given domain.
	Search(domain Domain, query string) []Match
	// Reload re-scans a single collection (seam for future fsnotify/sync).
	Reload(ctx context.Context, colID string) error
	// SetHidden marks collections whose items Load skips (listed but never
	// fetched) so unchecked calendars cost no startup time. A collection
	// absent from the map is fetched. Reload clears the flag for its target.
	SetHidden(hidden map[string]bool)
	// Loaded reports whether a collection's items were fetched. False only
	// for collections skipped as hidden; unknown IDs report true.
	Loaded(colID string) bool
	// CreateEvent persists a new event into colID and refreshes that collection.
	// Returns ErrReadOnly if the owning source can't be written.
	CreateEvent(ctx context.Context, colID string, e model.Event) error
	// CreateContact persists a new contact into colID and refreshes it.
	CreateContact(ctx context.Context, colID string, c model.Contact) error
	// UpdateEvent rewrites an existing event (by UID, at its Path) and refreshes.
	UpdateEvent(ctx context.Context, colID string, e model.Event) error
	// UpdateContact rewrites an existing contact (by UID, at its Path).
	UpdateContact(ctx context.Context, colID string, c model.Contact) error
	// DeleteEvent removes an existing event (at its Path) and refreshes colID. A
	// non-empty etag makes a DAV delete fail if the event changed on the server.
	DeleteEvent(ctx context.Context, colID, path, etag string) error
	// DeleteContact removes an existing contact, like DeleteEvent.
	DeleteContact(ctx context.Context, colID, path, etag string) error
}
