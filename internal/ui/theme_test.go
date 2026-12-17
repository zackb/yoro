package ui

import (
	"testing"
	"unicode"
)

// currentIcons snapshots the active icon set by name.
func currentIcons() map[string]string {
	return map[string]string{
		"IconCalendar": IconCalendar,
		"IconContacts": IconContacts,
		"IconEvent":    IconEvent,
		"IconAllDay":   IconAllDay,
		"IconTask":     IconTask,
		"IconClock":    IconClock,
		"IconLocation": IconLocation,
		"IconPerson":   IconPerson,
		"IconEmail":    IconEmail,
		"IconPhone":    IconPhone,
		"IconCake":     IconCake,
		"IconOrg":      IconOrg,
		"IconNote":     IconNote,
		"IconLink":     IconLink,
		"IconHeart":    IconHeart,
		"IconDot":      IconDot,
		"IconCheckOn":  IconCheckOn,
		"IconCheckOff": IconCheckOff,
		"IconSearch":   IconSearch,
		"IconRepeat":   IconRepeat,
		"IconCloud":    IconCloud,
		"IconDisk":     IconDisk,
		"IconWarn":     IconWarn,
		"IconNotify":   IconNotify,
	}
}

func isASCII(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return false
		}
	}
	return true
}

func hasPrivateUse(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Co, r) {
			return true
		}
	}
	return false
}

// TestIconSets pins the icon-set contract: the default (nerd) set uses Private
// Use codepoints, the plain set is pure ASCII (except IconDot, kept in both),
// every icon is non-empty, and switching round-trips.
func TestIconSets(t *testing.T) {
	defer UseNerdIcons() // restore the default for other tests in the package

	nerd := currentIcons()
	for name, v := range nerd {
		if v == "" {
			t.Errorf("nerd %s is empty", name)
		}
	}
	for name, v := range nerd {
		if name == "IconDot" || name == "IconWarn" {
			continue
		}
		if !hasPrivateUse(v) {
			t.Errorf("nerd %s = %q: expected a Private Use codepoint", name, v)
		}
	}

	UsePlainIcons()
	plain := currentIcons()
	for name, v := range plain {
		if v == "" {
			t.Errorf("plain %s is empty", name)
		}
		if name == "IconDot" {
			continue
		}
		if !isASCII(v) {
			t.Errorf("plain %s = %q: expected ASCII only", name, v)
		}
	}
	if plain["IconDot"] != "●" {
		t.Errorf("plain IconDot = %q, want ●", plain["IconDot"])
	}

	UseNerdIcons()
	restored := currentIcons()
	for name, v := range nerd {
		if restored[name] != v {
			t.Errorf("UseNerdIcons did not restore %s: got %q, want %q", name, restored[name], v)
		}
	}
}
