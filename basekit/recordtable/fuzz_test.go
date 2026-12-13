package recordtable

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

// The fuzz target feeds the table what grubber prints: a JSON list of
// records with any keys and values. `go test` runs it over its seeds; to
// search for new inputs:
//
//	go test -run '^$' -fuzz '^FuzzSetRecords$' -fuzztime 60s -fuzzminimizetime 5s ./basekit/recordtable

func FuzzSetRecords(f *testing.F) {
	for _, s := range []string{
		`[{"title":"quarterly report","status":"active","amount":1200,"_note_file":"/notes/q1.md","_line":12}]`,
		`[{"a":1,"b":null},{"a":"x\ny","c":[1,"two",[3],{"k":null}],"d":{"e":1.5e300}},{"_only":"meta"}]`,
		`[{"big":12345678901234567890,"neg":-0.0,"t":true,"":"empty key","wide":"日本語のテキスト"},{}]`,
		`[{"title":"tab\there\r\nand \u001b[31mred\u001b[0m"}]`,
		`[]`,
	} {
		f.Add([]byte(s), uint8(80), uint8(20), uint8(1))
	}

	f.Fuzz(func(t *testing.T, data []byte, w, h, moves uint8) {
		var recs []Record
		if err := json.Unmarshal(data, &recs); err != nil {
			t.Skip("not a JSON list of records")
		}
		for _, rec := range recs {
			if rec == nil {
				t.Skip("grubber prints no null record")
			}
		}
		width, height := int(w), 3+int(h)

		m := New(Config{Lead: &LeadColumn{Title: "source", Width: 30, Value: func(r Record) string {
			s, _ := r["_note_file"].(string)
			return s
		}}})
		m.SetSize(width, height)
		m.SetRecords(recs)

		if m.Len() != len(recs) {
			t.Fatalf("Len %d, %d records", m.Len(), len(recs))
		}
		candidates := m.CandidateColumns()
		if !slices.IsSorted(candidates) {
			t.Fatalf("candidates are not sorted: %q", candidates)
		}
		shown := m.Columns()
		if m.HiddenColumns() != len(candidates)-len(shown) {
			t.Fatalf("%d candidates, %d shown, %d hidden", len(candidates), len(shown), m.HiddenColumns())
		}
		if len(candidates) > 0 && len(shown) == 0 {
			t.Fatalf("no column shown of %q", candidates)
		}
		for _, k := range shown {
			if strings.HasPrefix(k, "_") || !slices.Contains(candidates, k) {
				t.Fatalf("column %q is no candidate of %q", k, candidates)
			}
		}
		// A column is a candidate when some record holds a value for it.
		for _, k := range candidates {
			if !slices.ContainsFunc(recs, func(r Record) bool { return r[k] != nil }) {
				t.Fatalf("candidate %q has no value in any record", k)
			}
		}

		for i := 0; i <= int(moves%8); i++ {
			if got := lipgloss.Height(m.View()); got > height {
				t.Fatalf("view is %d lines, the table has %d", got, height)
			}
			_, at, ok := m.Current()
			if ok != (len(recs) > 0) || ok && (at < 0 || at >= len(recs)) {
				t.Fatalf("cursor at %d (%v) of %d records", at, ok, len(recs))
			}
			m.tbl.MoveDown(1)
		}

		// A reload keeps the cursor on a record.
		m.SetRecords(recs[:len(recs)/2])
		if _, at, ok := m.Current(); ok != (len(recs)/2 > 0) || ok && at >= len(recs)/2 {
			t.Fatalf("cursor at %d (%v) after a reload with %d records", at, ok, len(recs)/2)
		}
		if got := lipgloss.Height(m.View()); got > height {
			t.Fatalf("view is %d lines after a reload, the table has %d", got, height)
		}
	})
}

func FuzzCellString(f *testing.F) {
	for _, s := range []string{`"plain"`, `1500000`, `1.5e300`, `[1,"a\nb",[null]]`, `{"k":"v\n w"}`, `null`, `"a\r\nb c"`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var v any
		if err := json.Unmarshal(data, &v); err != nil {
			t.Skip("not JSON")
		}
		got := cellString(v)
		// A cell is one line of a row.
		if strings.Contains(got, "\n") {
			t.Fatalf("cell has a line break: %q -> %q", data, got)
		}
		if v == nil && got != "" {
			t.Fatalf("null reads as %q", got)
		}
	})
}
