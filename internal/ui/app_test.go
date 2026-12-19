package ui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// TestTrimErrMsgKeepsFirstLineOnly confirms a multi-line DAV error is reduced
// to its first line, so it cannot wrap the status bar and scroll the screen.
func TestTrimErrMsgKeepsFirstLineOnly(t *testing.T) {
	app := New(fakeStore{})
	app.width = 200

	err := errors.New("403 Forbidden: <error><need-privileges>\n <resource>\n  <href>/long</href>")
	got := app.trim_errmsg(err, "save failed")
	if strings.Contains(got, "\n") || strings.Contains(got, "<resource>") {
		t.Errorf("trimmed error still spans lines: %q", got)
	}
	if got != "403 Forbidden: <error><need-privileges>" {
		t.Errorf("first line = %q", got)
	}
}

// TestTrimErrMsgCropsToWindow confirms the first line is cropped so the whole
// status text, preceded by the mode chips and the fail prefix, fits the width.
func TestTrimErrMsgCropsToWindow(t *testing.T) {
	app := New(fakeStore{})
	app.width = 80

	long := "403 Forbidden: " + strings.Repeat("x", 300) + "\nsecond line"
	got := app.trim_errmsg(errors.New(long), "delete failed")
	// The pane status is "delete failed: " + the trimmed error; together with
	// the chips rendered before it, it must fit the window width.
	status := "delete failed: " + got
	prefixW := lipgloss.Width(app.cal.theme.StatusMode.Render(IconCalendar+" calendar")) +
		1 + lipgloss.Width("  contacts") + 2
	if w := prefixW + lipgloss.Width(status); w > app.width {
		t.Errorf("preceded status width = %d, want <= %d (status %q)", w, app.width, status)
	}
	if !strings.HasSuffix(got, "…") {
		t.Errorf("cropped error should end with an ellipsis: %q", got)
	}
}

// TestAsyncDoneTrimsLongErrors drives both async handlers: a long multi-line
// failure must land in the pane as a single cropped line.
func TestAsyncDoneTrimsLongErrors(t *testing.T) {
	err := errors.New("403 Forbidden: " + strings.Repeat("y", 200) + "\n <resource>secret</resource>")
	for _, tc := range []struct {
		msg    tea.Msg
		prefix string
	}{
		{deleteDoneMsg{domain: ModeCalendar, err: err}, "delete failed: "},
		{saveDoneMsg{domain: ModeCalendar, err: err}, "save failed: "},
	} {
		var m tea.Model = New(fakeStore{})
		m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		m, _ = m.Update(storeLoadedMsg{})
		m, _ = m.Update(tc.msg)
		status := m.(App).cal.status
		if !strings.HasPrefix(status, tc.prefix) {
			t.Errorf("status = %q, want prefix %q", status, tc.prefix)
		}
		if strings.Contains(status, "\n") || strings.Contains(status, "secret") {
			t.Errorf("status kept later lines: %q", status)
		}
		if lipgloss.Width(status) > 80 {
			t.Errorf("status width = %d, want <= 80: %q", lipgloss.Width(status), status)
		}
	}
}
