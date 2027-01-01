package preview

import (
	"strings"
	"testing"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestWrap(t *testing.T) {
	words := strings.TrimSpace(strings.Repeat("größere Geräte prüfen ", 10))
	path := "/" + strings.Repeat("ä", 80)
	rule := strings.Repeat("═", 90)
	out := Wrap("\x1b[94m"+words+"\x1b[0m\n"+path+"\n"+rule+"\n  "+rule+"\nshort", 30)

	if !utf8.ValidString(out) {
		t.Errorf("a character was cut in half:\n%q", out)
	}
	lines := strings.Split(ansi.Strip(out), "\n")
	for _, line := range lines {
		if w := lipgloss.Width(line); w > 30 {
			t.Errorf("line is %d wide, want at most 30: %q", w, line)
		}
	}
	n := len(lines)
	if lines[n-1] != "short" || lines[n-2] != "  "+rule[:28*3] || lines[n-3] != rule[:30*3] {
		t.Errorf("a rule must stay one line:\n%s", strings.Join(lines, "\n"))
	}
	if got := strings.Join(lines[n-6:n-3], ""); got != path {
		t.Errorf("a long path must be kept whole across lines, got %q", got)
	}
	if got := strings.Join(strings.Fields(strings.Join(lines[:n-6], " ")), " "); got != words {
		t.Errorf("words were broken or lost:\n%q", got)
	}
}

func TestWrapWithoutWidth(t *testing.T) {
	text := strings.Repeat("word ", 50)
	if got := Wrap(text, 0); got != text {
		t.Errorf("no width means no wrapping, got %q", got)
	}
}
