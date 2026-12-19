// Package ui implements Yoro's terminal interface: a top-level model that
// switches between a Calendar pane and a Contacts pane, both sharing vim
// navigation and a preview-follows-cursor layout inspired by yazi.
package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/zackb/yoro/internal/store"
)

// Mode selects the active pane.
type Mode int

const (
	ModeCalendar Mode = iota
	ModeContacts
)

// pane is the shared behavior of the calendar and contacts views.
type pane interface {
	setSize(w, h int)
	Update(tea.Msg) (tea.Cmd, bool)
	View() string
	refresh()
	isSearching() bool
	setStatus(string)
}

func (p *calendarPane) isSearching() bool { return p.searching }
func (p *contactsPane) isSearching() bool { return p.searching }

func (p *calendarPane) setStatus(s string) { p.status = s }
func (p *contactsPane) setStatus(s string) { p.status = s }

type storeLoadedMsg struct {
	err      error
	warnings []string
}

// deleteDoneMsg reports the result of an async delete, so the (possibly slow)
// DAV round-trip never blocks the UI thread.
type deleteDoneMsg struct {
	domain Mode
	err    error
}

// saveDoneMsg reports the result of an async create/edit save, for the same
// reason as deleteDoneMsg.
type saveDoneMsg struct {
	domain  Mode
	editing bool
	err     error
}

// App is the root bubbletea model.
type App struct {
	store store.Store
	theme Theme
	keys  KeyMap

	mode          Mode
	width, height int

	cal *calendarPane
	con *contactsPane

	loading  bool
	loadErr  error
	loadWarn []string // non-fatal per-source problems from the last load
	spin     spinner.Model

	create    *createForm    // non-nil while the create overlay is open
	confirm   *confirmPrompt // non-nil while the delete confirmation is open
	busy      bool           // an async mutation (delete) is in flight
	busyLabel string         // spinner caption while busy
	showHelp  bool
	status    string
}

// New constructs the root model over a store.
func New(st store.Store) App {
	theme := DefaultTheme()
	keys := DefaultKeyMap()
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(theme.Accent)
	return App{
		store:   st,
		theme:   theme,
		keys:    keys,
		cal:     newCalendarPane(theme, keys, st),
		con:     newContactsPane(theme, keys, st),
		loading: true,
		spin:    sp,
	}
}

func (a App) Init() tea.Cmd {
	return tea.Batch(a.spin.Tick, a.loadCmd())
}

// loadCmd returns a command that loads every source, skipping hidden calendars
// so they cost no startup time. The hidden set is built here, on the UI thread,
// because the returned command runs concurrently with it.
func (a App) loadCmd() tea.Cmd {
	st := a.store
	st.SetHidden(a.cal.hiddenSet())
	return func() tea.Msg {
		err := st.Load(context.Background())
		return storeLoadedMsg{err: err, warnings: st.Warnings()}
	}
}

func (a App) activePane() pane { return a.paneFor(a.mode) }

// paneFor returns the pane that owns the given domain.
func (a App) paneFor(m Mode) pane {
	if m == ModeContacts {
		return a.con
	}
	return a.cal
}

// setAsyncResult records the outcome of an async mutation on the pane owning the
// domain: "<failMsg>: <err>" on failure, otherwise a refresh followed by okMsg.
func (a *App) setAsyncResult(domain Mode, err error, failMsg, okMsg string) {
	p := a.paneFor(domain)
	if err != nil {
		p.setStatus(failMsg + ": " + a.trim_errmsg(err, failMsg))
		return
	}
	p.refresh()
	p.setStatus(okMsg)
}

// trim_errmsg reduces an async failure to a single status-bar line: only the
// first line of err survives (DAV errors carry multi-line XML bodies that
// would wrap and scroll the whole screen up), cropped so it — preceded on the
// bar by the mode chips and "<failMsg>: " — fits the current window width.
// Before the first WindowSizeMsg (width 0) the first line is kept whole
// rather than cropped away.
func (a App) trim_errmsg(err error, failMsg string) string {
	line, _, _ := strings.Cut(err.Error(), "\n")
	line = strings.TrimSpace(line)
	if a.width <= 0 {
		return line
	}
	calChip, conChip := a.modeChips()
	prefixW := lipgloss.Width(calChip + " " + conChip + "  " + failMsg + ": ")
	return Truncate(line, a.width-prefixW)
}

// noun names the item kind a domain operates on, for status messages.
func (m Mode) noun() string {
	if m == ModeContacts {
		return "contact"
	}
	return "event"
}

func (a App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
		a.layout()
		return a, nil

	case storeLoadedMsg:
		a.loading = false
		a.loadErr = msg.err
		a.loadWarn = msg.warnings
		if msg.err == nil {
			a.cal.refresh()
			a.con.refresh()
		}
		return a, nil

	case spinner.TickMsg:
		if a.loading || a.busy {
			var cmd tea.Cmd
			a.spin, cmd = a.spin.Update(msg)
			return a, cmd
		}
		return a, nil

	case deleteDoneMsg:
		a.busy = false
		a.setAsyncResult(msg.domain, msg.err, "delete failed", "deleted "+msg.domain.noun())
		return a, nil

	case saveDoneMsg:
		a.busy = false
		a.setAsyncResult(msg.domain, msg.err, "save failed", verbed(msg.editing, msg.domain.noun()))
		return a, nil

	case fetchDoneMsg:
		cmd, _ := a.cal.Update(msg)
		return a, cmd

	case tea.KeyMsg:
		return a.handleKey(msg)
	}
	return a, nil
}

func (a App) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Only quit works while loading: the panes are hidden behind the splash, and
	// a calendar enabled mid-load would stay empty.
	if a.loading && !key.Matches(msg, a.keys.Quit) {
		return a, nil
	}

	// The create overlay is modal: it captures all keys until submit/cancel.
	if a.create != nil {
		return a.handleCreate(msg)
	}

	// The delete confirmation is modal: it captures all keys until answered.
	if a.confirm != nil {
		return a.handleConfirm(msg)
	}

	// While an async mutation is in flight, swallow keys so a second action
	// can't race the first.
	if a.busy {
		return a, nil
	}

	// When a pane owns text input (search), route everything to it first.
	if a.activePane().isSearching() {
		cmd, _ := a.activePane().Update(msg)
		return a, cmd
	}

	if a.showHelp {
		if key.Matches(msg, a.keys.Help, a.keys.Escape, a.keys.Quit) {
			a.showHelp = false
		}
		return a, nil
	}

	switch {
	case key.Matches(msg, a.keys.Quit):
		// Remember checkbox state for the next run. Best-effort: quitting
		// must never fail over this. Skipped before the first load so an
		// early quit can't wipe the file with an empty map.
		if len(a.cal.cals) > 0 {
			_ = saveShown(a.cal.visibility())
		}
		return a, tea.Quit
	case key.Matches(msg, a.keys.Help):
		a.showHelp = true
		return a, nil
	case key.Matches(msg, a.keys.NextMode):
		a.mode = (a.mode + 1) % 2
		return a, nil
	case key.Matches(msg, a.keys.Calendar):
		a.mode = ModeCalendar
		return a, nil
	case key.Matches(msg, a.keys.Contacts):
		a.mode = ModeContacts
		return a, nil
	case key.Matches(msg, a.keys.Reload):
		a.loading = true
		return a, tea.Batch(a.spin.Tick, a.loadCmd())
	case key.Matches(msg, a.keys.Create):
		a.openCreate()
		return a, nil
	case key.Matches(msg, a.keys.Edit):
		a.openEdit()
		return a, nil
	case key.Matches(msg, a.keys.Delete):
		a.openDelete()
		return a, nil
	}

	cmd, _ := a.activePane().Update(msg)
	return a, cmd
}

// openCreate opens the create overlay targeting the current pane's selected
// collection, or sets a pane status if there's nothing to target.
func (a *App) openCreate() {
	switch a.mode {
	case ModeCalendar:
		col, ok := a.cal.selectedCalendar()
		if !ok {
			a.cal.status = "no calendar selected"
			return
		}
		day := time.Time{}
		if a.cal.view != viewAgenda {
			day = a.cal.gridDay
		}
		a.create = newEventForm(a.theme, col, a.sourceName(col.Source), day)
	case ModeContacts:
		col, ok := a.con.selectedBook()
		if !ok {
			a.con.status = "no address book selected"
			return
		}
		a.create = newContactForm(a.theme, col, a.sourceName(col.Source))
	}
}

// openEdit opens the form pre-filled from the selected item. Editing a
// recurring event acts on the whole series (the master VEVENT); per-instance
// edits are a later milestone.
func (a *App) openEdit() {
	switch a.mode {
	case ModeCalendar:
		occ, ok := a.cal.selectedOcc()
		if !ok || occ.Event == nil {
			a.cal.status = "no event selected"
			return
		}
		col := a.cal.colByID[occ.CollectionID]
		a.create = newEditEventForm(a.theme, col, a.sourceName(col.Source), *occ.Event)
	case ModeContacts:
		c, ok := a.con.selected()
		if !ok {
			a.con.status = "no contact selected"
			return
		}
		col, ok := a.con.selectedBook()
		if !ok {
			a.con.status = "no address book selected"
			return
		}
		a.create = newEditContactForm(a.theme, col, a.sourceName(col.Source), c)
	}
}

// openDelete opens the confirmation overlay for the selected item. Deleting a
// recurring event removes the whole series (its single object); per-instance
// deletion is a later milestone, mirroring openEdit.
func (a *App) openDelete() {
	switch a.mode {
	case ModeCalendar:
		occ, ok := a.cal.selectedOcc()
		if !ok || occ.Event == nil {
			a.cal.status = "no event selected"
			return
		}
		message := "Delete “" + occ.Summary + "”?"
		if occ.Event.Recurring() {
			message = "Delete “" + occ.Summary + "” and all its occurrences?"
		}
		a.confirm = &confirmPrompt{
			theme:   a.theme,
			title:   "Delete event",
			message: message,
			domain:  ModeCalendar,
			colID:   occ.CollectionID,
			path:    occ.Event.Path,
			etag:    occ.Event.ETag,
		}
	case ModeContacts:
		c, ok := a.con.selected()
		if !ok {
			a.con.status = "no contact selected"
			return
		}
		col, _ := a.con.selectedBook()
		a.confirm = &confirmPrompt{
			theme:   a.theme,
			title:   "Delete contact",
			message: "Delete “" + c.DisplayName() + "”?",
			domain:  ModeContacts,
			colID:   col.ID,
			path:    c.Path,
			etag:    c.ETag,
		}
	}
}

// handleConfirm routes a key to the open delete confirmation, kicking off the
// async deletion on y and dismissing on n/esc.
func (a App) handleConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y":
		c := a.confirm
		a.confirm = nil
		a.busy = true
		a.busyLabel = "deleting " + noun(c.domain)
		return a, tea.Batch(a.spin.Tick, a.deleteCmd(c))
	case "n", "N", "esc", "q":
		a.confirm = nil
	}
	return a, nil
}

// deleteCmd performs the store delete off the UI thread (the DAV round-trip can
// take a moment) and reports completion via deleteDoneMsg.
func (a App) deleteCmd(c *confirmPrompt) tea.Cmd {
	st := a.store
	return func() tea.Msg {
		ctx := context.Background()
		var err error
		switch c.domain {
		case ModeCalendar:
			err = st.DeleteEvent(ctx, c.colID, c.path, c.etag)
		case ModeContacts:
			err = st.DeleteContact(ctx, c.colID, c.path, c.etag)
		}
		return deleteDoneMsg{domain: c.domain, err: err}
	}
}

func noun(m Mode) string {
	if m == ModeContacts {
		return "contact"
	}
	return "event"
}

// handleCreate routes a key to the open create/edit overlay. On submit it
// validates synchronously (so the form stays open to show input errors), then
// kicks off the actual store write off the UI thread.
func (a App) handleCreate(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	submitted, cancelled, cmd := a.create.update(msg)
	switch {
	case cancelled:
		a.create = nil
	case submitted:
		saveCmd, err := a.buildSaveCmd()
		if err != nil {
			a.create.err = err.Error()
			return a, cmd
		}
		domain := a.create.domain
		a.create = nil
		a.busy = true
		a.busyLabel = "saving " + noun(domain)
		return a, tea.Batch(a.spin.Tick, saveCmd)
	}
	return a, cmd
}

// buildSaveCmd validates the form into a model and returns a command that
// persists it (the slow DAV PUT) off the UI thread, reporting via saveDoneMsg. A
// validation error is returned synchronously so the form can stay open to show it.
func (a App) buildSaveCmd() (tea.Cmd, error) {
	st := a.store
	editing := a.create.editing
	domain := a.create.domain
	colID := a.create.target.ID
	switch domain {
	case ModeCalendar:
		e, err := a.create.buildEvent()
		if err != nil {
			return nil, err
		}
		return func() tea.Msg {
			ctx := context.Background()
			if editing {
				err = st.UpdateEvent(ctx, colID, e)
			} else {
				err = st.CreateEvent(ctx, colID, e)
			}
			return saveDoneMsg{domain: domain, editing: editing, err: err}
		}, nil
	case ModeContacts:
		c, err := a.create.buildContact()
		if err != nil {
			return nil, err
		}
		return func() tea.Msg {
			ctx := context.Background()
			if editing {
				err = st.UpdateContact(ctx, colID, c)
			} else {
				err = st.CreateContact(ctx, colID, c)
			}
			return saveDoneMsg{domain: domain, editing: editing, err: err}
		}, nil
	}
	return nil, nil
}

func verbed(editing bool, noun string) string {
	if editing {
		return "updated " + noun
	}
	return "created " + noun
}

// sourceName resolves a source id to its display name.
func (a App) sourceName(id string) string {
	for _, s := range a.store.Sources() {
		if s.ID == id {
			return s.Name
		}
	}
	return id
}

// layout assigns sizes to the panes (full width, height minus the status bar).
func (a *App) layout() {
	ph := a.height - 1
	if ph < 1 {
		ph = 1
	}
	a.cal.setSize(a.width, ph)
	a.con.setSize(a.width, ph)
}

func (a App) View() string {
	if a.width == 0 {
		return ""
	}
	if a.loading {
		body := fmt.Sprintf("%s loading calendars and contacts…", a.spin.View())
		return a.splash(body)
	}
	if a.loadErr != nil {
		return a.splash("failed to load: " + a.loadErr.Error())
	}
	if a.create != nil {
		return a.create.view(a.width, a.height)
	}
	if a.confirm != nil {
		return a.confirm.view(a.width, a.height)
	}
	if a.showHelp {
		return a.helpView()
	}

	body := a.activePane().View()
	return body + "\n" + a.statusBar()
}

// modeChips renders the calendar/contacts mode chips of the status bar.
func (a App) modeChips() (calChip, conChip string) {
	if a.mode == ModeCalendar {
		return a.theme.StatusMode.Render(IconCalendar + " calendar"), a.theme.StatusBar.Render("  contacts")
	}
	return a.theme.StatusBar.Render("  calendar"), a.theme.StatusMode.Render(IconContacts + " contacts")
}

func (a App) statusBar() string {
	calChip, conChip := a.modeChips()

	status := a.paneStatus()
	if a.busy {
		status = a.spin.View() + " " + a.busyLabel + "…"
	}
	hintText := "h/j/k/l move · / search · tab switch · ? help · q quit"
	if a.mode == ModeContacts && len(a.con.sources) > 1 {
		hintText = "s source · " + hintText
	}
	if a.mode == ModeCalendar {
		hintText = "m month · w week · " + hintText
	}
	hints := a.theme.StatusBar.Render(hintText)

	left := calChip + " " + conChip
	if status != "" {
		left += "  " + a.theme.StatusKey.Render(status)
	}
	if n := len(a.loadWarn); n > 0 {
		warn := lipgloss.NewStyle().Foreground(lipgloss.Color("#e0af68")).Bold(true)
		noun := "source"
		if n > 1 {
			noun = "sources"
		}
		left += "  " + warn.Render(fmt.Sprintf("%s %d %s unavailable", IconWarn, n, noun))
	}
	gap := a.width - lipgloss.Width(left) - lipgloss.Width(hints)
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + hints
}

func (a App) paneStatus() string {
	if a.mode == ModeContacts {
		return a.con.status
	}
	return a.cal.status
}

func (a App) helpView() string {
	lines := []string{
		a.theme.Title.Render("Yoro — keybindings"),
		"",
		section(a.theme, "Global"),
		row(a.theme, "tab / 1 / 2", "switch calendar / contacts"),
		row(a.theme, "a", "new event / contact"),
		row(a.theme, "e", "edit selected event / contact"),
		row(a.theme, "d", "delete selected event / contact"),
		row(a.theme, "R", "reload from disk"),
		row(a.theme, "? ", "toggle this help"),
		row(a.theme, "q / ctrl+c", "quit"),
		"",
		section(a.theme, "Navigation"),
		row(a.theme, "h / l", "focus column left / right"),
		row(a.theme, "j / k", "down / up"),
		row(a.theme, "gg / G", "top / bottom"),
		row(a.theme, "ctrl+d / ctrl+u", "half-page down / up"),
		row(a.theme, "ctrl+f / ctrl+b", "page down / up"),
		row(a.theme, "/ ", "search in pane"),
		"",
		section(a.theme, "Calendar"),
		row(a.theme, "t", "jump to today"),
		row(a.theme, "} / {", "next / previous day"),
		row(a.theme, "J / K", "next / previous month"),
		row(a.theme, "m", "toggle month grid (enter: open day)"),
		row(a.theme, "w", "toggle week grid (enter: open day)"),
		row(a.theme, "space", "toggle highlighted collection"),
		row(a.theme, "T", "toggle tasks"),
		"",
		section(a.theme, "Contacts"),
		row(a.theme, "y", "yank email/phone to clipboard"),
		row(a.theme, "s", "switch source (local / DAV)"),
		"",
		a.theme.Help.Render("press ? or esc to close"),
	}
	content := strings.Join(lines, "\n")
	return lipgloss.Place(a.width, a.height, lipgloss.Center, lipgloss.Center,
		a.theme.Column("", content, lipgloss.Width(content)+4, len(lines)+2, true))
}

func section(t Theme, s string) string { return t.ColTitle.Render(s) }
func row(t Theme, keys, desc string) string {
	return t.StatusKey.Render(PadRight(keys, 18)) + t.Value.Render(desc)
}
