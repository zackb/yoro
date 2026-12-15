package ical

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"

	goical "github.com/emersion/go-ical"

	"github.com/zackb/yoro/internal/model"
)

// prodID identifies Yoro as the producer of generated calendars.
const prodID = "-//yoro//yoro//EN"

// BuildEvent constructs a VCALENDAR wrapping a single VEVENT from e. The caller
// must set e.UID. DTSTAMP is set to now. Text fields are escaped by go-ical (the
// inverse of unescapeText). Timed events are written in UTC (portable "Z" form,
// avoiding a TZID=Local that DAV servers reject); all-day events use bare DATE
// values.
func BuildEvent(e model.Event) *goical.Calendar {
	cal := goical.NewCalendar()
	cal.Props.SetText(goical.PropProductID, prodID)
	cal.Props.SetText(goical.PropVersion, "2.0")

	ev := goical.NewEvent()
	ev.Props.SetText(goical.PropUID, e.UID)
	ev.Props.SetDateTime(goical.PropDateTimeStamp, time.Now().UTC())
	applyEventProps(ev.Props, e)
	applyAlarms(ev.Component, e)
	cal.Children = append(cal.Children, ev.Component)
	return cal
}

// UpdateEvent decodes raw (the event's original bytes), mutates the VEVENT whose
// UID matches e in place — preserving unmodeled properties and any sibling
// components — and returns the calendar. SEQUENCE is bumped and DTSTAMP/
// LAST-MODIFIED set to now. The caller re-encodes (local) or PUTs it (DAV).
func UpdateEvent(raw []byte, e model.Event) (*goical.Calendar, error) {
	cal, err := goical.NewDecoder(bytes.NewReader(raw)).Decode()
	if err != nil {
		return nil, err
	}
	var target *goical.Component
	for _, child := range cal.Children {
		if child.Name == goical.CompEvent && text(child, goical.PropUID) == e.UID {
			target = child
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("ical: event %q not found for update", e.UID)
	}
	applyEventProps(target.Props, e)
	applyAlarms(target, e)
	seq := 0
	if s := text(target, goical.PropSequence); s != "" {
		seq, _ = strconv.Atoi(s)
	}
	target.Props.SetText(goical.PropSequence, strconv.Itoa(seq+1))
	now := time.Now().UTC()
	target.Props.SetDateTime(goical.PropDateTimeStamp, now)
	target.Props.SetDateTime("LAST-MODIFIED", now)
	return cal, nil
}

// applyEventProps sets the editable VEVENT properties from e. The form owns
// these fields, so a blank value clears the property (on update) rather than
// preserving the prior one; unmodeled properties are left untouched. Timed
// starts are written in UTC; all-day uses bare DATE values.
func applyEventProps(props goical.Props, e model.Event) {
	if e.Summary != "" {
		props.SetText(goical.PropSummary, e.Summary)
	}
	setOrDel(props, goical.PropLocation, e.Location)
	setOrDel(props, goical.PropDescription, e.Description)
	setOrDel(props, goical.PropURL, e.URL)
	setRecur(props, e.RRule)
	if e.AllDay {
		props.SetDate(goical.PropDateTimeStart, e.Start)
		props.SetDate(goical.PropDateTimeEnd, e.End)
	} else {
		props.SetDateTime(goical.PropDateTimeStart, e.Start.UTC())
		props.SetDateTime(goical.PropDateTimeEnd, e.End.UTC())
	}
}

// setRecur writes RRULE as a RECUR-typed property (value stored verbatim, not
// TEXT-escaped) when rule is non-empty, or removes it when blank. SetText would
// escape the ';'/',' separators and force VALUE=TEXT, both of which corrupt a
// recurrence rule, so we set the raw value directly.
func setRecur(props goical.Props, rule string) {
	if rule == "" {
		props.Del(goical.PropRecurrenceRule)
		return
	}
	prop := goical.NewProp(goical.PropRecurrenceRule)
	prop.SetValueType(goical.ValueRecurrence)
	prop.Value = rule
	props.Set(prop)
}

// applyAlarms syncs the VALARMs Notify manages (DISPLAY + relative trigger)
// with e.Alarms. Managed alarms pair up by position and update TRIGGER in
// place, so sibling properties (REPEAT, DURATION, ATTACH, …) survive; surplus
// managed alarms are dropped and missing ones appended fresh. Absolute and
// non-DISPLAY alarms pass through untouched.
func applyAlarms(target *goical.Component, e model.Event) {
	var kept, managed []*goical.Component
	for _, child := range target.Children {
		if child.Name == goical.CompAlarm && isManagedAlarm(child) {
			managed = append(managed, child)
			continue
		}
		kept = append(kept, child)
	}
	n := len(managed)
	if len(e.Alarms) < n {
		n = len(e.Alarms)
	}
	for i := 0; i < n; i++ {
		updateAlarmTrigger(managed[i], e.Alarms[i])
		kept = append(kept, managed[i])
	}
	for _, a := range e.Alarms[n:] {
		kept = append(kept, newAlarm(a, e.Summary))
	}
	target.Children = kept
}

// updateAlarmTrigger rewrites one managed VALARM's TRIGGER in place,
// preserving sibling properties. An unchanged trigger is a no-op (so untouched
// Notify fields round-trip byte-identically); a changed trigger drops
// ACKNOWLEDGED — an ack for the old trigger must not suppress the new one —
// and picks up a new description when the alarm carries one.
func updateAlarmTrigger(alarm *goical.Component, a model.Alarm) {
	old := alarm.Props.Get(goical.PropTrigger)
	if old == nil || old.Value == a.Trigger {
		return
	}
	np := *old
	np.Value = a.Trigger
	alarm.Props.Set(&np)
	delete(alarm.Props, "ACKNOWLEDGED")
	if a.Description != "" {
		alarm.Props.SetText(goical.PropDescription, a.Description)
	}
}

// newAlarm builds a fresh DISPLAY VALARM: TRIGGER plus DESCRIPTION (the alarm
// text, or the event summary when blank, since DISPLAY requires one).
func newAlarm(a model.Alarm, summary string) *goical.Component {
	desc := a.Description
	if desc == "" {
		desc = summary
	}
	alarm := goical.NewComponent(goical.CompAlarm)
	alarm.Props.SetText(goical.PropAction, "DISPLAY")
	alarm.Props.SetText(goical.PropDescription, desc)
	trig := goical.NewProp(goical.PropTrigger)
	trig.SetValueType(goical.ValueDuration)
	trig.Value = a.Trigger
	alarm.Props.Set(trig)
	return alarm
}

// isManagedAlarm mirrors ManagedAlarms for a raw VALARM component.
func isManagedAlarm(c *goical.Component) bool {
	act := ""
	if p := c.Props.Get(goical.PropAction); p != nil {
		act = strings.ToUpper(strings.TrimSpace(p.Value))
	}
	if act != "" && act != "DISPLAY" {
		return false
	}
	trig := ""
	if p := c.Props.Get(goical.PropTrigger); p != nil {
		trig = p.Value
	}
	_, ok := SplitTrigger(trig)
	return ok
}

// setOrDel writes a TEXT property when val is non-empty, or removes it when
// blank, so the form is the source of truth for the fields it exposes.
func setOrDel(props goical.Props, name, val string) {
	if val == "" {
		delete(props, name)
		return
	}
	props.SetText(name, val)
}

// Marshal encodes a calendar to iCalendar bytes.
func Marshal(cal *goical.Calendar) ([]byte, error) {
	var buf bytes.Buffer
	if err := goical.NewEncoder(&buf).Encode(cal); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
