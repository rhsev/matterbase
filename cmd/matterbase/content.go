// Content extraction and rendering: pure functions plus apex/bat
// subprocess rendering; no TUI dependency.
package main

import (
	"context"
	"fmt"
	"github.com/rhsev/grubber/entry"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	bkexec "github.com/rhsev/matterbase/basekit/exec"
	previewpane "github.com/rhsev/matterbase/basekit/preview"
)

var (
	markdownSuffixes = map[string]bool{".md": true, ".markdown": true, "": true}
	typstSuffixes    = map[string]bool{".typ": true, ".typst": true}
)

// sourceType classifies a record's source file, driving the adaptive
// preview: "markdown", "typst", "jsonl", or "other".
func sourceType(path string) string {
	suffix := strings.ToLower(filepath.Ext(path))
	switch {
	case markdownSuffixes[suffix]:
		return "markdown"
	case typstSuffixes[suffix]:
		return "typst"
	case suffix == ".jsonl":
		return "jsonl"
	default:
		return "other"
	}
}

// valueString renders a decoded field value as it reads in the note. It
// serves both the record view and the fingerprint matching in
// extractSectionForRecord, which compares a record decoded from JSON with
// a YAML block decoded by yaml.v3. The two decoders disagree on types:
// JSON gives float64 for 5 where YAML gives int, and YAML turns
// 2026-10-11 into a time.Time where JSON keeps the string. Both sides
// must come out as the same text.
func valueString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case time.Time:
		if x.Hour() == 0 && x.Minute() == 0 && x.Second() == 0 && x.Nanosecond() == 0 {
			return x.Format(time.DateOnly)
		}
		return x.Format(time.RFC3339)
	default:
		return fmt.Sprint(x)
	}
}

// extractSectionForRecord returns the entry of the YAML block that holds
// record: its heading, its prose and the block itself, by the rules of
// grubber's package entry (the prose is the text between the block and the
// nearest boundary above it; text after a block belongs to no entry). The
// block is found by the record's _line where grubber gave one, else by its id,
// else by every field it carries. lineOffset is the number of file lines
// before body; a negative one means _line cannot be used.
func extractSectionForRecord(body string, record Record, frontmatterKeys map[string]bool, lineOffset int) string {
	lines := strings.Split(body, "\n")
	blocks := entry.ParseBlocks(lines)
	b, ok := blockByLine(blocks, record, lineOffset)
	if !ok {
		b, ok = blockByFields(blocks, record, frontmatterKeys)
	}
	if !ok {
		return ""
	}
	var parts []string
	if h := headingLineFor(lines, b); h != "" {
		parts = append(parts, h)
	}
	if prose := b.Prose(lines); prose != "" {
		parts = append(parts, prose)
	}
	parts = append(parts, strings.Join(lines[b.Open:b.Close+1], "\n"))
	return strings.Join(parts, "\n\n")
}

// blockByLine finds the block whose opening fence is at the record's _line.
func blockByLine(blocks []entry.Block, record Record, lineOffset int) (entry.Block, bool) {
	line, ok := record["_line"].(float64)
	if !ok || lineOffset < 0 {
		return entry.Block{}, false
	}
	for _, b := range blocks {
		if b.Open+lineOffset+1 == int(line) {
			return b, true
		}
	}
	return entry.Block{}, false
}

// blockByFields finds the first block that carries the record's id, or,
// without an id, every field of the record that is not injected or inherited
// from the frontmatter.
func blockByFields(blocks []entry.Block, record Record, frontmatterKeys map[string]bool) (entry.Block, bool) {
	matchFields := map[string]string{}
	if id, ok := record["id"]; ok && id != nil && !frontmatterKeys["id"] {
		matchFields["id"] = valueString(id)
	} else {
		for k, v := range record {
			if strings.HasPrefix(k, "_") || frontmatterKeys[k] || v == nil {
				continue
			}
			matchFields[k] = valueString(v)
		}
	}
	if len(matchFields) == 0 {
		return entry.Block{}, false
	}
	for _, b := range blocks {
		if b.Fields == nil {
			continue
		}
		match := true
		for k, want := range matchFields {
			got := ""
			if v, ok := b.Fields[k]; ok {
				got = valueString(v)
			}
			if got != want {
				match = false
				break
			}
		}
		if match {
			return b, true
		}
	}
	return entry.Block{}, false
}

// headingLineFor returns the heading line of b's entry as it stands in the
// note, so the preview keeps its level.
func headingLineFor(lines []string, b entry.Block) string {
	if b.Heading == "" {
		return ""
	}
	for i := b.Open - 1; i >= 0; i-- {
		l := lines[i]
		if strings.HasPrefix(l, "#") && strings.TrimSpace(strings.TrimRight(strings.TrimSpace(strings.TrimLeft(l, "#")), "#")) == b.Heading {
			return l
		}
	}
	return ""
}

// normalizeNote drops a byte order mark and turns \r\n into \n, the form
// in which grubber's package entry reads a note's lines.
func normalizeNote(content string) string {
	content = strings.TrimPrefix(content, "\ufeff")
	return strings.ReplaceAll(content, "\r\n", "\n")
}

// splitFrontmatter splits content into (frontmatter text, body, keys): YAML
// frontmatter, or with mmd a MultiMarkdown header. Where either ends, and
// what the header's keys are called, is grubber's rule (package entry), so
// the preview cuts a note where the records were cut and knows the fields
// they inherited. content is normalized (normalizeNote).
func splitFrontmatter(content string, mmd bool) (string, string, map[string]bool) {
	keys := map[string]bool{}
	if fm, body, ok := entry.Frontmatter([]byte(content)); ok {
		var fmData map[string]any
		if err := yaml.Unmarshal(fm, &fmData); err == nil {
			for k := range fmData {
				keys[k] = true
			}
		}
		return strings.Trim(string(fm), "\n"), string(body), keys
	}
	if mmd {
		if meta, header, body := entry.MMDHeader(content); len(meta) > 0 {
			for k := range meta {
				keys[k] = true
			}
			return header, body, keys
		}
	}
	return "", content, keys
}

// ApexConfig holds matterbase's apex_* config keys and the width of the
// preview pane.
type ApexConfig struct {
	Theme              string
	Width              int
	CodeHighlight      string
	CodeHighlightTheme string
}

func withTermEnv() []string {
	env := os.Environ()
	has := func(key string) bool {
		prefix := key + "="
		for _, e := range env {
			if strings.HasPrefix(e, prefix) {
				return true
			}
		}
		return false
	}
	if !has("TERM") {
		env = append(env, "TERM=xterm-256color")
	}
	if !has("COLORTERM") {
		env = append(env, "COLORTERM=truecolor")
	}
	return env
}

// apexNoWrap is wider than any line of a note.
const apexNoWrap = 1 << 20

// renderWithApex renders path (or tmpContent, written to a .md tempfile
// when non-nil) via apex. Returns ANSI text, or "" if apex is
// unavailable or fails. Cancelling ctx stops apex. The text is wrapped to
// cfg.Width here: apex 1.1.65 counts bytes, so it breaks lines early and
// cuts an umlaut or a rule character in half.
func renderWithApex(ctx context.Context, path string, cfg ApexConfig, tmpContent *string) string {
	renderPath := path
	if tmpContent != nil {
		f, err := os.CreateTemp("", "matterbase-*.md")
		if err != nil {
			return ""
		}
		// The file is a copy for apex. A failed Close or Remove leaves a
		// temp file behind and changes nothing the user sees.
		defer func() { _ = os.Remove(f.Name()) }()
		defer func() { _ = f.Close() }()
		if _, err := f.WriteString(*tmpContent); err != nil {
			return ""
		}
		renderPath = f.Name()
	}
	args := []string{renderPath, "--plugins", "-t", "terminal256"}
	if cfg.CodeHighlight != "" {
		args = append(args, "--code-highlight", cfg.CodeHighlight)
	}
	if cfg.CodeHighlightTheme != "" {
		args = append(args, "--code-highlight-theme", cfg.CodeHighlightTheme)
	}
	if cfg.Theme != "" {
		args = append(args, "--theme", cfg.Theme)
	}
	args = append(args, "--width", strconv.Itoa(apexNoWrap))
	out, err := bkexec.Run(ctx, 10*time.Second, withTermEnv(), "apex", args...)
	if err != nil {
		return ""
	}
	return previewpane.Wrap(string(out), cfg.Width)
}

// renderWithBat syntax-highlights path via bat. Returns ANSI text or "".
func renderWithBat(ctx context.Context, path string) string {
	out, err := bkexec.Run(ctx, 5*time.Second, withTermEnv(),
		"bat", "--color=always", "--style=plain", "--paging=never", path)
	if err != nil {
		return ""
	}
	return string(out)
}
