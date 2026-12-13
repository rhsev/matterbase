package main

import (
	"strings"
	"testing"
)

func TestClampWidthTruncatesInsteadOfWrapping(t *testing.T) {
	long := strings.Repeat("x", 200)
	got := clampWidth(long, 60)
	if strings.Contains(got, "\n") {
		t.Fatalf("clampWidth must not introduce line breaks, got %d lines", strings.Count(got, "\n")+1)
	}
	if len(got) != 60 {
		t.Fatalf("clampWidth(long, 60) length = %d, want 60", len(got))
	}
}

func TestClampWidthLeavesShortContentUntouched(t *testing.T) {
	short := "short line"
	if got := clampWidth(short, 60); got != short {
		t.Errorf("clampWidth(%q, 60) = %q, want unchanged", short, got)
	}
}

func TestClampWidthTruncatesEveryLine(t *testing.T) {
	multi := strings.Repeat("a", 100) + "\n" + strings.Repeat("b", 100)
	got := clampWidth(multi, 60)
	for i, line := range strings.Split(got, "\n") {
		if len(line) > 60 {
			t.Errorf("line %d has length %d, want <= 60", i, len(line))
		}
	}
	if strings.Count(got, "\n") != 1 {
		t.Errorf("clampWidth must not add or remove lines, got %d newlines, want 1", strings.Count(got, "\n"))
	}
}

// A multi-line sql from the config must not make the top bar or the status
// line a second row. The yanked command keeps its line break.
func TestLineBreaksStayOutOfTopBarAndStatus(t *testing.T) {
	m := newFlowModelWith(t, &Config{NotesDir: t.TempDir(), SQL: "a = 1\nAND b = 2"})
	m.width, m.height = 300, 24
	m.applyLayout()
	m.status = "Copied: " + m.buildCommand()

	if !strings.Contains(m.buildCommand(), "a = 1\nAND b = 2") {
		t.Errorf("the yank command lost its line break: %q", m.buildCommand())
	}
	lines := strings.Split(m.render(), "\n")
	if len(lines) != 24 {
		t.Fatalf("frame is %d lines, terminal 24", len(lines))
	}
	if !strings.Contains(lines[0], "a = 1 AND b = 2") {
		t.Errorf("top bar: %q", lines[0])
	}
	if !strings.Contains(lines[22], "Copied: ") {
		t.Errorf("status line: %q", lines[22])
	}
}

func TestOneLine(t *testing.T) {
	for in, want := range map[string]string{
		"plain":           "plain",
		"a\nb":            "a b",
		"a\r\n\nb\n":      "a b",
		"\nleading":       "leading",
		"keeps  blanks\n": "keeps  blanks",
	} {
		if got := oneLine(in); got != want {
			t.Errorf("oneLine(%q) = %q, want %q", in, got, want)
		}
	}
}
