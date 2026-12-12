package dav

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/zackb/yoro/internal/model"
)

const (
	goodEvent = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//t//t//EN\r\nBEGIN:VEVENT\r\nUID:e1\r\nDTSTAMP:20260601T000000Z\r\nDTSTART:20260601T090000Z\r\nDTEND:20260601T100000Z\r\nSUMMARY:Standup\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	goodCard  = "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:c1\r\nFN:Ada\r\nN:Lovelace;Ada;;;\r\nEND:VCARD\r\n"
)

// testDAV returns a backend wired to handler, skipping discovery.
func testDAV(t *testing.T, handler http.HandlerFunc) *DAV {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	d := New("s", srv.URL, "u", "p")
	var err error
	if d.cal, err = caldav.NewClient(d.hc, srv.URL); err != nil {
		t.Fatal(err)
	}
	if d.card, err = carddav.NewClient(d.hc, srv.URL); err != nil {
		t.Fatal(err)
	}
	return d
}

// TestConditionalWrites checks that updates and deletes send the loaded ETag as
// If-Match, omit it when unknown, and report a 412 as ErrConflict.
func TestConditionalWrites(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	ops := map[string]func(d *DAV, etag string) error{
		"UpdateEvent": func(d *DAV, etag string) error {
			return d.UpdateEvent(ctx, "", model.Event{UID: "e1", Summary: "x", Start: start, End: start.Add(time.Hour),
				Path: "/cal/e1.ics", ETag: etag, Raw: []byte(goodEvent)})
		},
		"UpdateContact": func(d *DAV, etag string) error {
			return d.UpdateContact(ctx, "", model.Contact{UID: "c1", FN: "x",
				Path: "/book/c1.vcf", ETag: etag, Raw: []byte(goodCard)})
		},
		"DeleteEvent":   func(d *DAV, etag string) error { return d.DeleteEvent(ctx, "", "/cal/e1.ics", etag) },
		"DeleteContact": func(d *DAV, etag string) error { return d.DeleteContact(ctx, "", "/book/c1.vcf", etag) },
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			var got []string
			status := http.StatusNoContent
			d := testDAV(t, func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Values("If-Match")
				w.WriteHeader(status)
			})

			if err := op(d, "v1"); err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0] != `"v1"` {
				t.Errorf("If-Match = %q, want quoted ETag", got)
			}
			if err := op(d, ""); err != nil {
				t.Fatal(err)
			}
			if len(got) != 0 {
				t.Errorf("If-Match = %q, want none without an ETag", got)
			}
			status = http.StatusPreconditionFailed
			if err := op(d, "v1"); !errors.Is(err, ErrConflict) {
				t.Errorf("err = %v, want ErrConflict", err)
			}
		})
	}
}

// multistatus renders a REPORT response holding one object per data string.
func multistatus(prop string, data ...string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="urn:ietf:params:xml:ns:carddav">`)
	for i, s := range data {
		fmt.Fprintf(&b, `<d:response><d:href>/col/%d</d:href><d:propstat><d:prop><d:getetag>"v%d"</d:getetag><%s>%s</%s></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, i, i, prop, s, prop)
	}
	b.WriteString(`</d:multistatus>`)
	return b.String()
}

// TestMalformedObjectsAreSkipped confirms one unreadable object doesn't hide the
// rest of its collection, while a wholly unreadable one is still an error.
func TestMalformedObjectsAreSkipped(t *testing.T) {
	ctx := context.Background()
	var body string
	d := testDAV(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		io.WriteString(w, body)
	})
	colID := model.NamespaceID("s", "/col/")

	body = multistatus("c:calendar-data", "garbage", goodEvent)
	evs, err := d.Events(ctx, colID)
	if err != nil || len(evs) != 1 || evs[0].Summary != "Standup" || evs[0].ETag != "v1" {
		t.Errorf("Events = %+v, %v; want only the readable event", evs, err)
	}
	body = multistatus("c:calendar-data", "garbage")
	if _, err := d.Events(ctx, colID); err == nil {
		t.Error("Events: want an error when nothing is readable")
	}

	body = multistatus("a:address-data", "garbage", goodCard)
	cs, err := d.Contacts(ctx, colID)
	if err != nil || len(cs) != 1 || cs[0].FN != "Ada" || cs[0].ETag != "v1" {
		t.Errorf("Contacts = %+v, %v; want only the readable contact", cs, err)
	}
}
