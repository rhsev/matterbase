package frame

import "testing"

func TestSanitize(t *testing.T) {
	cases := []struct{ in, want string }{
		{"plain text", "plain text"},
		{"soft\u00adhyphen", "softhyphen"},
		{"zero\u200bwidth\u200e", "zerowidth"},
		{"tab\there", "tab here"},
		{"cr\r\nkept", "cr\nkept"},
		{"\x1b[31mred\x1b[0m", "\x1b[31mred\x1b[0m"}, // SGR survives
		{"a\ufeffb\u2028c", "abc"},
		// Only colours and attributes survive of the escape sequences.
		{"\x1b[1;38;2;244;161;46mbold\x1b[m", "\x1b[1;38;2;244;161;46mbold\x1b[m"},
		{"a\x1b[2Jb\x1b[10;5Hc\x1b[?25ld", "abcd"},
		{"a\x1b]0;title\x07b\x1b]52;c;aGk=\x1b\\c", "abc"},
		{"\x1b]8;;https://example.org\x1b\\link\x1b]8;;\x1b\\", "link"},
		{"a\x1bcb\x1bPq\x1b\\c", "abc"},
		// A sequence without an end loses its ESC and keeps its line break.
		{"a\x1b]0;open\nb\x1b[3", "a]0;open\nb[3"},
	}
	for _, c := range cases {
		if got := Sanitize(c.in); got != c.want {
			t.Errorf("Sanitize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
