package ui

import "github.com/charmbracelet/lipgloss"

// The nerd icon set: nerd-font glyphs used throughout the UI by default. They
// degrade to mojibake on terminals without a nerd font; call UsePlainIcons to
// switch to the ASCII set below instead.
//
// These are written as \U escapes (not literal glyphs) on purpose: the
// codepoints live in the Private Use Area, and pasted literals get silently
// stripped by some editors and tooling, leaving empty strings. Escapes are
// plain ASCII and survive. Codepoints from the Nerd Fonts glyph map.
const (
	nerdCalendar = "\U000F00ED" // nf-md-calendar
	nerdContacts = "\U000F0006" // nf-md-account_box
	nerdEvent    = "\U000F00EE" // nf-md-calendar_blank
	nerdAllDay   = "\U000F05A8" // nf-md-white_balance_sunny
	nerdTask     = "\U000F0135" // nf-md-checkbox_marked_outline
	nerdClock    = "\U000F0150" // nf-md-clock_outline
	nerdLocation = "\U000F034E" // nf-md-map_marker
	nerdPerson   = "\U000F0004" // nf-md-account
	nerdEmail    = "\U000F01EE" // nf-md-email
	nerdPhone    = "\U000F03F2" // nf-md-phone
	nerdCake     = "\U000F00EB" // nf-md-cake_variant
	nerdOrg      = "\U000F0991" // nf-md-office_building
	nerdNote     = "\U000F039E" // nf-md-note_text
	nerdLink     = "\U000F0339" // nf-md-link_variant
	nerdHeart    = "\U000F02D1" // nf-md-heart
	nerdCheckOn  = "\U000F0132" // nf-md-checkbox_marked
	nerdCheckOff = "\U000F0131" // nf-md-checkbox_blank_outline
	nerdSearch   = "\U000F0349" // nf-md-magnify
	nerdRepeat   = "\U000F0456" // nf-md-repeat
	nerdCloud    = "\U000F0163" // nf-md-cloud_outline — a remote (DAV) source
	nerdDisk     = "\U000F024B" // nf-md-folder — a local (vdir) source
	nerdWarn     = "⚠"          // U+26A0 — wide on some terminals, hence switchable
	nerdNotify   = "\U000F009C" // nf-md-bell_outline — a VALARM reminder
)

// Icons is the active icon set. Variables (not constants) so the UI can switch
// between the nerd set above and the plain ASCII set in UsePlainIcons. All call
// sites size text dynamically (Truncate/PadRight), so the wider plain
// checkboxes don't disturb layout.
var (
	IconCalendar = nerdCalendar
	IconContacts = nerdContacts
	IconEvent    = nerdEvent
	IconAllDay   = nerdAllDay
	IconTask     = nerdTask
	IconClock    = nerdClock
	IconLocation = nerdLocation
	IconPerson   = nerdPerson
	IconEmail    = nerdEmail
	IconPhone    = nerdPhone
	IconCake     = nerdCake
	IconOrg      = nerdOrg
	IconNote     = nerdNote
	IconLink     = nerdLink
	IconHeart    = nerdHeart
	IconDot      = "●" // standard glyph, kept in both sets
	IconCheckOn  = nerdCheckOn
	IconCheckOff = nerdCheckOff
	IconSearch   = nerdSearch
	IconRepeat   = nerdRepeat
	IconCloud    = nerdCloud
	IconDisk     = nerdDisk
	IconWarn     = nerdWarn
	IconNotify   = nerdNotify
)

// UsePlainIcons switches the icon set to ASCII fallbacks for terminals without
// a nerd font. Single characters where possible; each reads in context (the
// trailing count/label next to it disambiguates).
func UsePlainIcons() {
	IconCalendar = "C"
	IconContacts = "A"
	IconEvent = "*"
	IconAllDay = "o"
	IconTask = "x"
	IconClock = "@"
	IconLocation = ">"
	IconPerson = "o"
	IconEmail = "@"
	IconPhone = "#"
	IconCake = "*"
	IconOrg = "&"
	IconNote = "="
	IconLink = "~"
	IconHeart = "v"
	IconDot = "●"
	IconCheckOn = "[x]"
	IconCheckOff = "[ ]"
	IconSearch = "/"
	IconRepeat = "R"
	IconCloud = "R"
	IconDisk = "D"
	IconWarn = "!"
	IconNotify = "n"
}

// UseNerdIcons restores the default Nerd Fonts icon set.
func UseNerdIcons() {
	IconCalendar = nerdCalendar
	IconContacts = nerdContacts
	IconEvent = nerdEvent
	IconAllDay = nerdAllDay
	IconTask = nerdTask
	IconClock = nerdClock
	IconLocation = nerdLocation
	IconPerson = nerdPerson
	IconEmail = nerdEmail
	IconPhone = nerdPhone
	IconCake = nerdCake
	IconOrg = nerdOrg
	IconNote = nerdNote
	IconLink = nerdLink
	IconHeart = nerdHeart
	IconDot = "●"
	IconCheckOn = nerdCheckOn
	IconCheckOff = nerdCheckOff
	IconSearch = nerdSearch
	IconRepeat = nerdRepeat
	IconCloud = nerdCloud
	IconDisk = nerdDisk
	IconWarn = nerdWarn
	IconNotify = nerdNotify
}

// sourceGlyph returns the provenance glyph for a source type.
func sourceGlyph(sourceType string) string {
	if sourceType == "dav" {
		return IconCloud
	}
	return IconDisk
}

// Theme holds the styles for the whole app. A single accent color drives focus.
type Theme struct {
	Accent    lipgloss.Color
	Subtle    lipgloss.Color
	Muted     lipgloss.Color
	Border    lipgloss.Color
	FocusBord lipgloss.Color

	Title      lipgloss.Style
	StatusBar  lipgloss.Style
	StatusKey  lipgloss.Style
	StatusMode lipgloss.Style

	boxStyle lipgloss.Style
	boxFocus lipgloss.Style
	ColTitle lipgloss.Style

	Item         lipgloss.Style
	ItemSelected lipgloss.Style
	ItemDim      lipgloss.Style

	Label lipgloss.Style
	Value lipgloss.Style

	DayHeader lipgloss.Style
	TimeCol   lipgloss.Style
	Today     lipgloss.Style
	Help      lipgloss.Style
}

// DefaultTheme returns Yoro's default styling.
func DefaultTheme() Theme {
	accent := lipgloss.Color("#7aa2f7")
	subtle := lipgloss.Color("#9aa5ce")
	muted := lipgloss.Color("#565f89")
	border := lipgloss.Color("#3b4261")
	focus := accent

	t := Theme{
		Accent:    accent,
		Subtle:    subtle,
		Muted:     muted,
		Border:    border,
		FocusBord: focus,
	}

	t.Title = lipgloss.NewStyle().Bold(true).Foreground(accent)
	t.StatusBar = lipgloss.NewStyle().Foreground(subtle)
	t.StatusKey = lipgloss.NewStyle().Foreground(accent).Bold(true)
	t.StatusMode = lipgloss.NewStyle().Foreground(lipgloss.Color("#1a1b26")).
		Background(accent).Bold(true).Padding(0, 1)

	t.boxStyle = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).BorderForeground(border)
	t.boxFocus = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).BorderForeground(focus)
	t.ColTitle = lipgloss.NewStyle().Bold(true).Foreground(subtle)

	t.Item = lipgloss.NewStyle().Foreground(lipgloss.Color("#c0caf5"))
	t.ItemSelected = lipgloss.NewStyle().Foreground(lipgloss.Color("#1a1b26")).
		Background(accent).Bold(true)
	t.ItemDim = lipgloss.NewStyle().Foreground(muted)

	t.Label = lipgloss.NewStyle().Foreground(muted)
	t.Value = lipgloss.NewStyle().Foreground(lipgloss.Color("#c0caf5"))

	t.DayHeader = lipgloss.NewStyle().Bold(true).Foreground(accent)
	t.TimeCol = lipgloss.NewStyle().Foreground(subtle)
	t.Today = lipgloss.NewStyle().Foreground(lipgloss.Color("#1a1b26")).
		Background(accent).Bold(true)
	t.Help = lipgloss.NewStyle().Foreground(subtle)

	return t
}

// SelectStyle returns the style for a row given whether it is the cursor row and
// whether its column is focused.
func (t Theme) SelectStyle(selected, focused bool) lipgloss.Style {
	switch {
	case selected && focused:
		return t.ItemSelected
	case selected:
		return t.Item.Bold(true).Background(lipgloss.Color("#292e42"))
	default:
		return t.Item
	}
}
