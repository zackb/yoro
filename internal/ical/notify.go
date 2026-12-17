package ical

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/zackb/yoro/internal/model"
)

// notifyUnitSecs maps the Notify field's unit letters to seconds.
var notifyUnitSecs = map[byte]int64{'W': 604800, 'D': 86400, 'H': 3600, 'M': 60, 'S': 1}

// maxDurSeconds bounds durations to the time.Duration range so absurd input
// (or hostile files) can't overflow int64 arithmetic.
const maxDurSeconds = int64((1<<63)-1) / int64(time.Second)

// ParseNotify parses a Notify field value like "10m", "1h30m", "2d" or "1w"
// (case-insensitive, spaces allowed) into a canonical negative TRIGGER duration
// such as "-PT10M" — a reminder before the event.
func ParseNotify(input string) (string, error) {
	secs, ok := parseNotifySecs(input)
	if !ok {
		return "", fmt.Errorf("notify must be like 10m, 2h, 1d or 1w")
	}
	return "-" + formatDurSecs(secs), nil
}

// parseNotifySecs parses one or more <number><unit> pairs into total seconds.
func parseNotifySecs(input string) (int64, bool) {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(input), " ", ""))
	if s == "" {
		return 0, false
	}
	var total int64
	num := ""
	seen := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			num += string(c)
			continue
		}
		mult, ok := notifyUnitSecs[c]
		n, err := strconv.ParseInt(num, 10, 64)
		if !ok || num == "" || err != nil {
			return 0, false
		}
		var good bool
		if total, good = addScaled(total, n, mult); !good {
			return 0, false
		}
		num = ""
		seen = true
	}
	if num != "" || !seen {
		return 0, false
	}
	return total, true
}

// SplitTrigger parses a VALARM TRIGGER value, reporting the signed duration.
// Only relative DURATION triggers resolve; absolute date-times, month/year
// components (unquantifiable) and garbage report ok=false.
func SplitTrigger(trigger string) (time.Duration, bool) {
	s := strings.ToUpper(strings.TrimSpace(trigger))
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimLeft(s, "+-")
	if len(s) < 2 || s[0] != 'P' {
		return 0, false
	}
	s = s[1:]
	inTime := false
	num := ""
	var total int64
	seen := false
	part := func(mult int64) bool {
		n, err := strconv.ParseInt(num, 10, 64)
		if err != nil {
			return false
		}
		var good bool
		if total, good = addScaled(total, n, mult); !good {
			return false
		}
		num = ""
		seen = true
		return true
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			num += string(c)
		case c == 'T' && !inTime && num == "":
			inTime = true
		case c == 'W' && !inTime && num != "":
			if !part(604800) {
				return 0, false
			}
		case c == 'D' && !inTime && num != "":
			if !part(86400) {
				return 0, false
			}
		case c == 'H' && inTime && num != "":
			if !part(3600) {
				return 0, false
			}
		case c == 'M' && inTime && num != "":
			if !part(60) {
				return 0, false
			}
		case c == 'S' && inTime && num != "":
			if !part(1) {
				return 0, false
			}
		default:
			return 0, false
		}
	}
	if num != "" || !seen {
		return 0, false
	}
	d := time.Duration(total) * time.Second
	if neg {
		d = -d
	}
	return d, true
}

// addScaled adds n*mult seconds, rejecting overflow past the time.Duration range.
func addScaled(total, n, mult int64) (int64, bool) {
	if n < 0 || n > maxDurSeconds/mult {
		return 0, false
	}
	if add := n * mult; add > maxDurSeconds-total {
		return 0, false
	} else {
		return total + add, true
	}
}

// formatDurSecs renders non-negative seconds canonically: exact weeks as
// "P1W", otherwise days plus a T-part ("P9D", "PT1H30M", "P1DT2H").
func formatDurSecs(total int64) string {
	if total == 0 {
		return "PT0S"
	}
	if total%604800 == 0 {
		return fmt.Sprintf("P%dW", total/604800)
	}
	var b strings.Builder
	b.WriteByte('P')
	d, rest := total/86400, total%86400
	if d > 0 {
		fmt.Fprintf(&b, "%dD", d)
	}
	h, rest := rest/3600, rest%3600
	m, s := rest/60, rest%60
	if h+m+s > 0 {
		b.WriteByte('T')
		if h > 0 {
			fmt.Fprintf(&b, "%dH", h)
		}
		if m > 0 {
			fmt.Fprintf(&b, "%dM", m)
		}
		if s > 0 {
			fmt.Fprintf(&b, "%dS", s)
		}
	}
	return b.String()
}

// HumanizeDuration formats a duration compactly for display and form prefill:
// "1w", "8d", "1h30m", "45s". The sign is dropped; callers add before/after.
func HumanizeDuration(d time.Duration) string {
	total := int64(d / time.Second)
	if total < 0 {
		total = -total
	}
	if total == 0 {
		return "0m"
	}
	if total%604800 == 0 {
		return fmt.Sprintf("%dw", total/604800)
	}
	var b strings.Builder
	if v := total / 86400; v > 0 {
		fmt.Fprintf(&b, "%dd", v)
	}
	if rest := total % 86400; rest > 0 {
		if v := rest / 3600; v > 0 {
			fmt.Fprintf(&b, "%dh", v)
		}
		if v := rest % 3600 / 60; v > 0 {
			fmt.Fprintf(&b, "%dm", v)
		}
		if v := rest % 60; v > 0 {
			fmt.Fprintf(&b, "%ds", v)
		}
	}
	return b.String()
}

// ManagedAlarms returns the VALARMs Notify owns: DISPLAY action (or absent)
// with a relative duration TRIGGER. Absolute and non-DISPLAY alarms pass
// through edits untouched.
func ManagedAlarms(alarms []model.Alarm) []model.Alarm {
	var out []model.Alarm
	for _, a := range alarms {
		act := strings.ToUpper(strings.TrimSpace(a.Action))
		if act != "" && act != "DISPLAY" {
			continue
		}
		if _, ok := SplitTrigger(a.Trigger); !ok {
			continue
		}
		out = append(out, a)
	}
	return out
}

// ParseNotifyList parses a comma-separated Notify field value like "1d, 10m"
// into one canonical negative TRIGGER duration per token. A blank value yields
// no triggers; an empty token ("1d,,10m") or an unparseable one fails the
// whole field so a typo can't silently drop a reminder.
func ParseNotifyList(input string) ([]string, error) {
	if strings.TrimSpace(input) == "" {
		return nil, nil
	}
	parts := strings.Split(input, ",")
	out := make([]string, 0, len(parts))
	for i, p := range parts {
		trig, err := ParseNotify(p)
		if err != nil {
			return nil, fmt.Errorf("notify entry %d: %w", i+1, err)
		}
		out = append(out, trig)
	}
	return out, nil
}

// NotifyTrigger returns the first managed VALARM trigger, or "" when the event
// carries no Notify-style reminder.
func NotifyTrigger(alarms []model.Alarm) string {
	if m := NotifyTriggers(alarms); len(m) > 0 {
		return m[0]
	}
	return ""
}

// NotifyTriggers returns every managed VALARM trigger in order, or nil when the
// event carries no Notify-style reminder.
func NotifyTriggers(alarms []model.Alarm) []string {
	m := ManagedAlarms(alarms)
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for _, a := range m {
		out = append(out, a.Trigger)
	}
	return out
}
