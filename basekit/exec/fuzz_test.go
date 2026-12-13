package exec

import (
	"strings"
	"testing"
)

// The fuzz target checks how the editor setting of the config becomes a
// command. It looks programs up and starts none. `go test` runs it over
// its seeds; to search for new inputs:
//
//	go test -run '^$' -fuzz '^FuzzEditorArgv$' -fuzztime 60s -fuzzminimizetime 5s ./basekit/exec

func FuzzEditorArgv(f *testing.F) {
	for _, s := range []string{"hx", "code -w", "  nvim  -u NONE ", "", " \t", "/Applications/My Editor.app/bin/edit --wait", "sh -c 'rm -rf x'", "a\x00b", "vim\n-R"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, editor string) {
		argv := editorArgv(editor)
		if (len(argv) == 0) != (strings.TrimSpace(editor) == "") {
			t.Fatalf("%q gives %q", editor, argv)
		}
		if len(argv) == 0 {
			return
		}
		// The setting is split at blanks and at nothing else: no shell
		// reads it, so a quote or a semicolon stays part of a word.
		if got, want := strings.Join(argv, ""), strings.Join(strings.Fields(editor), ""); len(argv) > 1 && got != want {
			t.Fatalf("%q gives %q", editor, argv)
		}
		if len(argv) == 1 && argv[0] != strings.TrimSpace(editor) && argv[0] != strings.Fields(editor)[0] {
			t.Fatalf("%q gives the program %q", editor, argv[0])
		}
		for _, a := range argv {
			if a == "" || a != strings.TrimSpace(a) {
				t.Fatalf("%q gives the word %q", editor, a)
			}
		}
	})
}
