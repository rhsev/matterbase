// Package frame provides the three-zone layout shared by basekit apps:
// an optional topbar, a main row (optional builder column | table 1fr |
// optional preview column), and a statusbar. There is no layout engine
// here, just plain arithmetic over the terminal size.
package frame

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Config describes which zones are active and their preferred sizes. The
// zero value is usable: no topbar, no builder, no preview, a one-line
// statusbar — a bare table.
type Config struct {
	ShowTopbar   bool
	TopbarHeight int // default 1

	ShowBuilder  bool
	BuilderWidth int // default 30, matterbase's #builder width

	ShowPreview bool
	PreviewPct  float64 // default 0.4, matterbase's #preview-pane 40%
	PreviewMax  int     // default 80, matterbase's #preview-pane max-width

	StatusHeight int // default 1
}

// Sizes is the computed layout for one terminal size. Widths/heights are
// outer pane sizes — the space each theme.Pane/PaneFocused box occupies
// including its own border. Use Inner to get the content area within.
type Sizes struct {
	Width, Height int

	TopbarHeight int
	MainHeight   int // the middle row, border rows included
	StatusHeight int

	BuilderWidth int // 0 when hidden
	TableWidth   int
	PreviewWidth int // 0 when hidden
}

// minTable is the floor Compute defends when a narrow terminal can't fit
// builder + table + preview: preview shrinks first, then builder, before
// the table is ever squeezed below this.
const minTable = 20

// Compute divides width/height across the three zones. When builder and
// preview together would leave less than minTable for the table, preview
// is narrowed first and then builder — the table is never sacrificed.
func Compute(cfg Config, width, height int) Sizes {
	topbar := 0
	if cfg.ShowTopbar {
		topbar = cfg.TopbarHeight
		if topbar <= 0 {
			topbar = 1
		}
	}
	status := cfg.StatusHeight
	if status <= 0 {
		status = 1
	}
	mainHeight := max(height-topbar-status, 0)

	builder := 0
	if cfg.ShowBuilder {
		builder = cfg.BuilderWidth
		if builder <= 0 {
			builder = 30
		}
	}

	preview := 0
	if cfg.ShowPreview {
		pct := cfg.PreviewPct
		if pct <= 0 {
			pct = 0.4
		}
		maxW := cfg.PreviewMax
		if maxW <= 0 {
			maxW = 80
		}
		preview = int(float64(width) * pct)
		if preview > maxW {
			preview = maxW
		}
	}

shrink:
	for builder+preview+minTable > width {
		switch {
		case preview > 0:
			preview--
		case builder > 0:
			builder--
		default:
			break shrink
		}
	}
	table := max(width-builder-preview, 0)

	return Sizes{
		Width: width, Height: height,
		TopbarHeight: topbar, MainHeight: mainHeight, StatusHeight: status,
		BuilderWidth: builder, TableWidth: table, PreviewWidth: preview,
	}
}

// Inner returns the content area within a bordered pane (theme.Pane /
// PaneFocused draw a one-cell border on every side).
func Inner(n int) int {
	if n < 2 {
		return 0
	}
	return n - 2
}

// JoinRow assembles the main row from already-rendered, already-sized
// panes. Pass "" for builder/preview to omit a hidden zone.
func JoinRow(builder, table, preview string) string {
	parts := make([]string, 0, 3)
	if builder != "" {
		parts = append(parts, builder)
	}
	parts = append(parts, table)
	if preview != "" {
		parts = append(parts, preview)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}

// JoinColumn assembles the full frame from topbar, main row and status
// line. Pass "" for topbar to omit it.
func JoinColumn(topbar, main, status string) string {
	parts := make([]string, 0, 3)
	if topbar != "" {
		parts = append(parts, topbar)
	}
	parts = append(parts, main, status)
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

// InputFocus tracks whether an input-like widget (text input, select, …)
// currently owns focus. While active, the app routes key messages to the
// focused widget and skips its own global bindings; Esc calls Blur and
// returns focus to the table.
type InputFocus struct {
	active bool
}

func (f *InputFocus) Focus()      { f.active = true }
func (f *InputFocus) Blur()       { f.active = false }
func (f InputFocus) Active() bool { return f.active }

// Sanitize removes characters that make the ANSI width math and real
// terminals disagree — the renderer-desync class: a single such rune in
// a frame makes one screen line wrap, the terminal scrolls, and Bubble
// Tea's diff renderer leaves stale rows behind (duplicated headers,
// double cursor highlights). Found in the wild via U+00AD SOFT HYPHEN in
// web-clipped notes: the width math counts it 0 (format char), tmux and
// most terminals draw a visible hyphen. Every pane content must pass
// through here (or the app's clamp helpers) before it reaches a frame.
// Newlines survive; tabs become a space (terminals expand them to
// 8-column stops, the math counts 0).
//
// Of the escape sequences only colours and text attributes survive (SGR:
// ESC [ parameters m), which is what apex and bat send. Every other
// sequence is removed whole: a note must not move the cursor, clear the
// screen, set the window title or write to the clipboard.
func Sanitize(s string) string {
	if strings.IndexByte(s, 0x1b) >= 0 {
		s = stripEscapes(s)
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == 0x1b:
			return r
		case r == '\t':
			return ' '
		case r < 0x20 || r == 0x7f: // C0 controls + DEL
			return -1
		case r >= 0x80 && r <= 0x9f: // C1 controls
			return -1
		case r == 0x00ad || r == 0xfeff: // soft hyphen, BOM
			return -1
		case r >= 0x200b && r <= 0x200f: // zero-width + bidi marks
			return -1
		case r >= 0x2028 && r <= 0x202e: // line/para separators, bidi embedding
			return -1
		case r >= 0x2060 && r <= 0x2064: // word joiner, invisible operators
			return -1
		}
		return r
	}, s)
}

// stripEscapes removes every escape sequence that is not an SGR sequence.
// A sequence that has no end on its line is not one: only its ESC goes and
// the rest stays as text, so no sequence can swallow a line break.
func stripEscapes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for {
		i := strings.IndexByte(s, 0x1b)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		n, keep := escapeLen(s[i:])
		if keep {
			b.WriteString(s[i : i+n])
		}
		s = s[i+n:]
	}
}

// escapeLen measures the escape sequence at the start of s, which begins
// with ESC, and reports whether it is an SGR sequence.
func escapeLen(s string) (n int, sgr bool) {
	if len(s) < 2 {
		return 1, false
	}
	switch s[1] {
	case '[': // CSI: parameters, intermediates, one final byte
		i := 2
		params := true
		for ; i < len(s) && s[i] >= 0x30 && s[i] <= 0x3f; i++ {
			if s[i] > ';' { // private markers such as ? < = >
				params = false
			}
		}
		plain := true
		for ; i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f; i++ {
			plain = false
		}
		if i >= len(s) || s[i] < 0x40 || s[i] > 0x7e {
			return 1, false
		}
		return i + 1, s[i] == 'm' && params && plain
	case ']', 'P', 'X', '^', '_': // OSC, DCS, SOS, PM, APC: up to BEL or ESC \
		for i := 2; i < len(s); i++ {
			switch {
			case s[i] == '\n':
				return 1, false
			case s[i] == 0x07:
				return i + 1, false
			case s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\':
				return i + 2, false
			}
		}
		return 1, false
	}
	// Any other two-byte sequence, such as ESC c (reset) or ESC 7.
	if s[1] >= 0x30 && s[1] <= 0x7e {
		return 2, false
	}
	return 1, false
}
