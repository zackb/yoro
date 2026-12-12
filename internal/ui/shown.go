package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// shownPath persists calendar visibility (the sidebar checkboxes) across runs.
// A variable so tests can point it at a temp file.
var shownPath = defaultShownPath()

// defaultShownPath resolves ~/.cache/yoro/shown-calendars.json, honoring
// XDG_CACHE_HOME. Empty when unresolvable, which disables persistence.
func defaultShownPath() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "yoro", "shown-calendars.json")
}

// loadShown reads the persisted visibility map. Any failure (missing or
// corrupt file, unresolvable path) yields nil, and callers fall back to
// showing everything.
func loadShown() map[string]bool {
	if shownPath == "" {
		return nil
	}
	data, err := os.ReadFile(shownPath)
	if err != nil {
		return nil
	}
	var out map[string]bool
	if err := json.Unmarshal(data, &out); err != nil {
		return nil
	}
	return out
}

// saveShown persists the visibility map, creating the parent directory. The
// caller decides error handling; quitting must never fail over this.
func saveShown(enabled map[string]bool) error {
	if shownPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(shownPath), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(enabled, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(shownPath, append(data, '\n'), 0o644)
}
