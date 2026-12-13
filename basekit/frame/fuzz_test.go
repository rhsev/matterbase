package frame

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// The fuzz target checks what Sanitize promises for any text a note or a
// renderer can hand to a pane. `go test` runs it over its seeds; to search
// for new inputs:
//
//	go test -run '^$' -fuzz '^FuzzSanitize$' -fuzztime 60s -fuzzminimizetime 5s ./basekit/frame
//
// Without -fuzzminimizetime the search can stand still for up to a minute
// while it shortens an input it wants to keep.

// removed reports whether Sanitize may not let r through.
func removed(r rune) bool {
	switch {
	case r == '\n' || r == 0x1b:
		return false
	case r < 0x20 || r == 0x7f:
		return true
	case r >= 0x80 && r <= 0x9f:
		return true
	case r == 0x00ad || r == 0xfeff:
		return true
	case r >= 0x200b && r <= 0x200f, r >= 0x2028 && r <= 0x202e, r >= 0x2060 && r <= 0x2064:
		return true
	}
	return false
}

// onlyColour reports whether every ESC in s starts an SGR sequence, the
// one kind of escape sequence a pane may carry: ESC [ parameters m.
func onlyColour(s string) bool {
	for {
		i := strings.IndexByte(s, 0x1b)
		if i < 0 {
			return true
		}
		s = s[i+1:]
		if !strings.HasPrefix(s, "[") {
			return false
		}
		s = strings.TrimLeft(s[1:], "0123456789;:")
		if !strings.HasPrefix(s, "m") {
			return false
		}
	}
}

func FuzzSanitize(f *testing.F) {
	for _, s := range []string{
		"plain text\nsecond line",
		"\x1b[1;38;2;244;161;46mtitle\x1b[0m  value",
		"2024-09-27\tcalled him\r\nweird line\n",
		"soft\u00adhyphen, zero\u200bwidth, \u200e bidi, \ufeffBOM, \u2028 separator",
		"a\x00b\x07c\x7fd\u0085e\u009bf",
		"bad \xff\xc2 bytes \xe2\x80\n",
		"\x1b[1mbold\x1b[0m \x1b[?25l\x1b[2 q\x1b]8;;https://example.org\x1b\\link\x1b]8;;\x1b\\ \x1bc\x1b]0;open\nnext\x1b[3",
	} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		got := Sanitize(s)

		for i, r := range got {
			if removed(r) || r == '\t' {
				t.Fatalf("U+%04X is left at byte %d: %q -> %q", r, i, s, got)
			}
		}
		// Lines stay lines: a pane's height is counted in newlines.
		if before, after := strings.Count(s, "\n"), strings.Count(got, "\n"); after != before {
			t.Fatalf("%d newlines before, %d after: %q -> %q", before, after, s, got)
		}
		if utf8.ValidString(s) && len(got) > len(s) {
			t.Fatalf("Sanitize made the text longer: %q -> %q", s, got)
		}
		if again := Sanitize(got); again != got {
			t.Fatalf("not idempotent:\n%q\n%q\n%q", s, got, again)
		}

		// A note may colour its text and nothing else: no sequence that
		// moves the cursor, clears the screen or sets the window title.
		if !onlyColour(got) {
			t.Fatalf("an escape sequence other than a colour is left: %q -> %q", s, got)
		}
	})
}
