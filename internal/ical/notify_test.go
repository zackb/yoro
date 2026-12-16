package ical

import (
	"testing"
	"time"

	"github.com/zackb/yoro/internal/model"
)

func TestParseNotify(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"10m", "-PT10M"},
		{"10M", "-PT10M"},
		{"2d", "-P2D"},
		{"1w", "-P1W"},
		{"3h", "-PT3H"},
		{"1W", "-P1W"},
		{"1h30m", "-PT1H30M"},
		{"1H 30M", "-PT1H30M"},
		{" 2d ", "-P2D"},
		{"1w2d", "-P9D"}, // weeks only stay weeks when exact
		{"2w", "-P2W"},
		{"36h", "-P1DT12H"},
		{"45s", "-PT45S"},
		{"0m", "-PT0S"},
	}
	for _, c := range cases {
		if got, err := ParseNotify(c.in); err != nil || got != c.want {
			t.Errorf("ParseNotify(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{"", "abc", "10", "m", "1x", "1m2", "P1D", "-PT10M", "1.5h", "99999999999999999999999w"} {
		if got, err := ParseNotify(in); err == nil {
			t.Errorf("ParseNotify(%q) = %q, want error", in, got)
		}
	}
}

func TestSplitTrigger(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"-PT10M", -10 * time.Minute, true},
		{"-P1W", -7 * 24 * time.Hour, true},
		{"-P2D", -48 * time.Hour, true},
		{"-PT1H30M", -90 * time.Minute, true},
		{"-P1DT2H", -26 * time.Hour, true},
		{"PT0S", 0, true},
		{"+PT5M", 5 * time.Minute, true},
		{"-pt10m", -10 * time.Minute, true}, // lenient case
		{"20260101T090000Z", 0, false},      // absolute date-time
		{"P1M", 0, false},                   // months unquantifiable
		{"P1Y", 0, false},
		{"garbage", 0, false},
		{"", 0, false},
		{"P", 0, false},
		{"-PT", 0, false},
	}
	for _, c := range cases {
		if got, ok := SplitTrigger(c.in); ok != c.ok || (ok && got != c.want) {
			t.Errorf("SplitTrigger(%q) = %v, %v; want %v, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestHumanizeDuration(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want string
	}{
		{10 * time.Minute, "10m"},
		{2 * 24 * time.Hour, "2d"},
		{7 * 24 * time.Hour, "1w"},
		{90 * time.Minute, "1h30m"},
		{36 * time.Hour, "1d12h"},
		{45 * time.Second, "45s"},
		{0, "0m"},
		{-10 * time.Minute, "10m"}, // sign dropped; callers add before/after
	}
	for _, c := range cases {
		if got := HumanizeDuration(c.in); got != c.want {
			t.Errorf("HumanizeDuration(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestParseNotifyList(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"10m", []string{"-PT10M"}},
		{"1d, 10m", []string{"-P1D", "-PT10M"}},
		{"1D,10M", []string{"-P1D", "-PT10M"}},
		{" 1h30m , 2d ", []string{"-PT1H30M", "-P2D"}},
		{"", nil},
		{"   ", nil},
	}
	for _, c := range cases {
		got, err := ParseNotifyList(c.in)
		if err != nil || len(got) != len(c.want) {
			t.Errorf("ParseNotifyList(%q) = %q, %v; want %q", c.in, got, err, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("ParseNotifyList(%q)[%d] = %q, want %q", c.in, i, got[i], c.want[i])
			}
		}
	}
	for _, in := range []string{"soon", "1d, soon", "1d,,10m", "1d,", ",10m"} {
		if got, err := ParseNotifyList(in); err == nil {
			t.Errorf("ParseNotifyList(%q) = %q, want error", in, got)
		}
	}
}

func TestNotifyTriggersKeepsAllManaged(t *testing.T) {
	alarms := []model.Alarm{
		{Action: "EMAIL", Trigger: "-PT1D"},              // unmanaged action
		{Action: "DISPLAY", Trigger: "20260101T090000Z"}, // absolute trigger
		{Action: "DISPLAY", Trigger: "-P1D"},             // managed
		{Action: "DISPLAY", Trigger: "-PT10M"},           // managed, later
	}
	got := NotifyTriggers(alarms)
	if len(got) != 2 || got[0] != "-P1D" || got[1] != "-PT10M" {
		t.Errorf("NotifyTriggers = %q, want [-P1D -PT10M]", got)
	}
	if got := NotifyTriggers(nil); len(got) != 0 {
		t.Errorf("NotifyTriggers(nil) = %q, want empty", got)
	}
}

func TestNotifyTriggerPicksManaged(t *testing.T) {
	alarms := []model.Alarm{
		{Action: "EMAIL", Trigger: "-PT1D"},              // unmanaged action
		{Action: "DISPLAY", Trigger: "20260101T090000Z"}, // absolute trigger
		{Action: "DISPLAY", Trigger: "-PT10M"},           // managed
		{Action: "DISPLAY", Trigger: "-PT1H"},            // managed, later
	}
	if got := NotifyTrigger(alarms); got != "-PT10M" {
		t.Errorf("NotifyTrigger = %q, want -PT10M", got)
	}
	if got := ManagedAlarms(alarms); len(got) != 2 {
		t.Errorf("ManagedAlarms = %+v, want the 2 relative DISPLAY alarms", got)
	}
	if got := NotifyTrigger(nil); got != "" {
		t.Errorf("NotifyTrigger(nil) = %q, want empty", got)
	}
	// Absent ACTION counts as DISPLAY-ish.
	if got := NotifyTrigger([]model.Alarm{{Trigger: "-PT5M"}}); got != "-PT5M" {
		t.Errorf("actionless trigger not managed: %q", got)
	}
}
