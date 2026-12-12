// Package dav implements a store.WriteBackend over CalDAV and CardDAV
// using emersion/go-webdav. Calendar and address objects come back as the same
// go-ical / go-vcard types Yoro already parses, so the existing decoders are
// reused: an object is re-encoded to its on-the-wire bytes and fed through
// internal/ical or internal/vcard, preserving ETags for conditional writes.
package dav

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/zackb/yoro/internal/ical"
	"github.com/zackb/yoro/internal/model"
	"github.com/zackb/yoro/internal/vcard"
)

// ErrConflict is returned when an update or delete targets an object that changed
// on the server after it was loaded.
var ErrConflict = errors.New("changed on the server since last load; reload and try again")

// conflictClient turns 412 Precondition Failed into ErrConflict, since
// go-webdav's own HTTP error type is internal.
type conflictClient struct{ webdav.HTTPClient }

func (c conflictClient) Do(req *http.Request) (*http.Response, error) {
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusPreconditionFailed {
		resp.Body.Close()
		return nil, ErrConflict
	}
	return resp, nil
}

// ifMatch builds an If-Match condition from a stored (unquoted) ETag. An empty
// ETag yields no condition.
func ifMatch(etag string) webdav.ConditionalMatch {
	if etag == "" {
		return ""
	}
	return webdav.ConditionalMatch(strconv.Quote(etag))
}

// DAV is a CalDAV/CardDAV backend. A single endpoint may expose
// calendars, address books, or both; whichever discovery succeeds is used.
type DAV struct {
	sourceID string
	endpoint string

	// hc and base back the raw PROPFIND fallback used to enumerate address
	// objects on servers (notably Google) that reject the addressbook-query
	// REPORT. base is the endpoint's scheme://host; PROPFIND targets are the
	// absolute collection/object paths returned by discovery.
	hc   webdav.HTTPClient
	base string

	cal      *caldav.Client
	calHome  string
	card     *carddav.Client
	cardHome string
}

// New builds a DAV backend without touching the network. The actual CalDAV and
// CardDAV discovery is deferred to Connect, which the store runs off the UI
// thread so an unreachable server never blocks startup.
func New(sourceID, endpoint, username, password string) *DAV {
	hc := conflictClient{webdav.HTTPClientWithBasicAuth(http.DefaultClient, username, password)}
	d := &DAV{sourceID: sourceID, endpoint: endpoint, hc: hc}
	if u, err := url.Parse(endpoint); err == nil {
		d.base = u.Scheme + "://" + u.Host
	}
	return d
}

// Connect discovers the calendar and address-book home sets with basic auth.
// Discovery failures for one protocol are non-fatal: the backend simply won't
// report that kind of collection. An error is returned only if neither CalDAV
// nor CardDAV could be reached.
func (d *DAV) Connect(ctx context.Context) error {
	if c, err := caldav.NewClient(d.hc, d.endpoint); err == nil {
		if principal, err := c.FindCurrentUserPrincipal(ctx); err == nil {
			if home, err := c.FindCalendarHomeSet(ctx, principal); err == nil {
				d.cal, d.calHome = c, home
			}
		}
	}
	if c, err := carddav.NewClient(d.hc, d.endpoint); err == nil {
		if principal, err := c.FindCurrentUserPrincipal(ctx); err == nil {
			if home, err := c.FindAddressBookHomeSet(ctx, principal); err == nil {
				d.card, d.cardHome = c, home
			}
		}
	}

	if d.cal == nil && d.card == nil {
		return fmt.Errorf("dav: no CalDAV or CardDAV collections discovered at %s", d.endpoint)
	}
	return nil
}

// Collections lists what the server reports. go-webdav returns the readable
// entries alongside any error, so one bad entry doesn't hide the rest.
func (d *DAV) Collections(ctx context.Context) ([]model.Collection, error) {
	var cols []model.Collection
	if d.cal != nil {
		cals, _ := d.cal.FindCalendars(ctx, d.calHome)
		for _, c := range cals {
			cols = append(cols, model.Collection{
				ID:     model.NamespaceID(d.sourceID, c.Path),
				Source: d.sourceID,
				Name:   c.Name,
				Kind:   model.KindCalendar,
			})
		}
	}
	if d.card != nil {
		books, _ := d.card.FindAddressBooks(ctx, d.cardHome)
		for _, b := range books {
			cols = append(cols, model.Collection{
				ID:     model.NamespaceID(d.sourceID, b.Path),
				Source: d.sourceID,
				Name:   b.Name,
				Kind:   model.KindAddressBook,
			})
		}
	}
	return cols, nil
}

// CalendarItems fetches and decodes a calendar in a single CalDAV REPORT,
// returning its events and todos together (the store's preferred entry point).
func (d *DAV) CalendarItems(ctx context.Context, colID string) ([]model.Event, []model.Todo, error) {
	f, err := d.fetchCalendar(ctx, colID)
	if err != nil {
		return nil, nil, err
	}
	return f.Events, f.Todos, nil
}

func (d *DAV) Events(ctx context.Context, colID string) ([]model.Event, error) {
	f, err := d.fetchCalendar(ctx, colID)
	if err != nil {
		return nil, err
	}
	return f.Events, nil
}

func (d *DAV) Todos(ctx context.Context, colID string) ([]model.Todo, error) {
	f, err := d.fetchCalendar(ctx, colID)
	if err != nil {
		return nil, err
	}
	return f.Todos, nil
}

// fetchCalendar issues one CalDAV REPORT for the collection and decodes every
// object into a single File (events and todos together) via the shared parser.
func (d *DAV) fetchCalendar(ctx context.Context, colID string) (ical.File, error) {
	if d.cal == nil {
		return ical.File{}, nil
	}
	objs, err := d.cal.QueryCalendar(ctx, model.NativeID(d.sourceID, colID), &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR", AllProps: true, AllComps: true},
		CompFilter:  caldav.CompFilter{Name: "VCALENDAR"},
	})
	// Malformed objects are reported in err alongside the readable ones.
	if err != nil && len(objs) == 0 {
		return ical.File{}, err
	}
	var out ical.File
	for _, o := range objs {
		if o.Data == nil {
			continue
		}
		data, err := ical.Marshal(o.Data)
		if err != nil {
			continue
		}
		f, err := ical.Parse(data, colID)
		if err != nil {
			continue
		}
		for i := range f.Events {
			f.Events[i].ETag = o.ETag
			f.Events[i].Path = o.Path
		}
		out.Events = append(out.Events, f.Events...)
		out.Todos = append(out.Todos, f.Todos...)
	}
	return out, nil
}

func (d *DAV) Contacts(ctx context.Context, colID string) ([]model.Contact, error) {
	if d.card == nil {
		return nil, nil
	}
	book := model.NativeID(d.sourceID, colID)
	objs, err := d.card.QueryAddressBook(ctx, book, &carddav.AddressBookQuery{
		DataRequest: carddav.AddressDataRequest{AllProp: true},
	})
	// Malformed objects are reported in err alongside the readable ones.
	if err != nil && len(objs) == 0 {
		// Google (and some others) reject the addressbook-query REPORT with 400.
		// Fall back to enumerating object hrefs with a plain PROPFIND, then
		// fetching them via addressbook-multiget, which those servers accept.
		objs, err = d.multiGetAll(ctx, book)
	}
	if err != nil && len(objs) == 0 {
		return nil, err
	}
	var out []model.Contact
	for _, o := range objs {
		data, err := vcard.Marshal(o.Card)
		if err != nil {
			continue
		}
		cs, err := vcard.Parse(data, colID)
		if err != nil {
			continue
		}
		for i := range cs {
			cs[i].ETag = o.ETag
			cs[i].Path = o.Path
		}
		out = append(out, cs...)
	}
	return out, nil
}

// multiGetAll enumerates an address book's object hrefs with a Depth:1 PROPFIND
// (requesting only getetag, which servers reliably return) and fetches them with
// addressbook-multiget. The multiget uses a bare address-data request: go-webdav's
// AllProp emits an <allprop/> child that Google rejects, while an empty
// address-data element already means "all properties".
func (d *DAV) multiGetAll(ctx context.Context, book string) ([]carddav.AddressObject, error) {
	hrefs, err := d.enumerate(ctx, book)
	if err != nil {
		return nil, err
	}
	if len(hrefs) == 0 {
		return nil, nil
	}
	return d.card.MultiGetAddressBook(ctx, book, &carddav.AddressBookMultiGet{
		Paths:       hrefs,
		DataRequest: carddav.AddressDataRequest{},
	})
}

// enumerate issues a Depth:1 PROPFIND for getetag against the collection and
// returns the hrefs of its member objects (those carrying an etag; the
// collection itself, which does not, is skipped).
func (d *DAV) enumerate(ctx context.Context, collection string) ([]string, error) {
	const body = `<?xml version="1.0" encoding="utf-8"?>` +
		`<d:propfind xmlns:d="DAV:"><d:prop><d:getetag/></d:prop></d:propfind>`
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", d.base+collection, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	resp, err := d.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		return nil, fmt.Errorf("dav: enumerate %s: %s", collection, resp.Status)
	}
	var ms struct {
		Responses []struct {
			Href     string `xml:"href"`
			Propstat []struct {
				Status string `xml:"status"`
				ETag   string `xml:"prop>getetag"`
			} `xml:"propstat"`
		} `xml:"response"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&ms); err != nil {
		return nil, err
	}
	var hrefs []string
	for _, r := range ms.Responses {
		for _, ps := range r.Propstat {
			if strings.Contains(ps.Status, " 200 ") && ps.ETag != "" {
				hrefs = append(hrefs, r.Href)
			}
		}
	}
	return hrefs, nil
}

// PutEvent creates or replaces a calendar object. For create the UID is fresh,
// so the object path (<collection>/<UID>.ics) is new and the PUT is unconditional.
func (d *DAV) PutEvent(ctx context.Context, colID string, e model.Event) error {
	if d.cal == nil {
		return fmt.Errorf("dav: source %q has no calendars", d.sourceID)
	}
	path := objectPath(model.NativeID(d.sourceID, colID), e.UID, ".ics")
	_, err := d.cal.PutCalendarObject(ctx, path, ical.BuildEvent(e), nil)
	return err
}

// PutContact creates or replaces an address object.
func (d *DAV) PutContact(ctx context.Context, colID string, c model.Contact) error {
	if d.card == nil {
		return fmt.Errorf("dav: source %q has no address books", d.sourceID)
	}
	path := objectPath(model.NativeID(d.sourceID, colID), c.UID, ".vcf")
	_, err := d.card.PutAddressObject(ctx, path, vcard.BuildContact(c), nil)
	return err
}

// UpdateEvent mutates the event's original object in place and PUTs it back to
// its existing href (e.Path), preserving unmodeled properties. Returns ErrConflict
// if the object changed on the server since it was loaded.
func (d *DAV) UpdateEvent(ctx context.Context, colID string, e model.Event) error {
	if d.cal == nil {
		return fmt.Errorf("dav: source %q has no calendars", d.sourceID)
	}
	cal, err := ical.UpdateEvent(e.Raw, e)
	if err != nil {
		return err
	}
	_, err = d.cal.PutCalendarObject(ctx, e.Path, cal, &caldav.PutCalendarObjectOptions{IfMatch: ifMatch(e.ETag)})
	return err
}

// UpdateContact mutates the contact's original object in place and PUTs it back,
// with the same conflict check as UpdateEvent.
func (d *DAV) UpdateContact(ctx context.Context, colID string, c model.Contact) error {
	if d.card == nil {
		return fmt.Errorf("dav: source %q has no address books", d.sourceID)
	}
	card, err := vcard.UpdateContact(c.Raw, c)
	if err != nil {
		return err
	}
	_, err = d.card.PutAddressObject(ctx, c.Path, card, &carddav.PutAddressObjectOptions{IfMatch: ifMatch(c.ETag)})
	return err
}

// DeleteEvent and DeleteContact remove the object at its existing href (path),
// returning ErrConflict if it no longer matches etag.
func (d *DAV) DeleteEvent(ctx context.Context, colID, path, etag string) error {
	if d.cal == nil {
		return fmt.Errorf("dav: source %q has no calendars", d.sourceID)
	}
	return d.cal.RemoveAll(ctx, path, &webdav.RemoveAllOptions{IfMatch: ifMatch(etag)})
}

func (d *DAV) DeleteContact(ctx context.Context, colID, path, etag string) error {
	if d.card == nil {
		return fmt.Errorf("dav: source %q has no address books", d.sourceID)
	}
	return d.card.RemoveAll(ctx, path, &webdav.RemoveAllOptions{IfMatch: ifMatch(etag)})
}

// objectPath joins a collection href and a UID-derived filename into the object
// href used for PUT, tolerating a missing trailing slash on the collection.
func objectPath(collection, uid, ext string) string {
	return strings.TrimSuffix(collection, "/") + "/" + uid + ext
}
