package preview

import (
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Wrap wraps rendered ANSI text to width at word boundaries and breaks a
// word only when it is longer than a line. Rules and table rows are cut
// instead, a wrapped one is unreadable. A width of 0 leaves text as it is.
func Wrap(text string, width int) string {
	if width <= 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if lipgloss.Width(line) <= width {
			continue
		}
		first, _ := utf8.DecodeRuneInString(strings.TrimLeft(ansi.Strip(line), " "))
		if first >= 0x2500 && first <= 0x257F { // box drawing
			lines[i] = ansi.Truncate(line, width, "")
		} else {
			lines[i] = lipgloss.Wrap(line, width, "")
		}
	}
	return strings.Join(lines, "\n")
}
