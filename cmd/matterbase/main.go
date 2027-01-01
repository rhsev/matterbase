// matterbase: the unified record-query view on basekit. builder |
// records | adaptive preview, a yankable grubber | duckdb pipeline,
// in-session JSONL cache.
package main

import (
	"context"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/rhsev/matterbase/basekit/cycler"
	bkexec "github.com/rhsev/matterbase/basekit/exec"
	"github.com/rhsev/matterbase/basekit/frame"
	"github.com/rhsev/matterbase/basekit/input"
	previewpane "github.com/rhsev/matterbase/basekit/preview"
	"github.com/rhsev/matterbase/basekit/recordtable"
	"github.com/rhsev/matterbase/basekit/theme"
	"github.com/rhsev/matterbase/basekit/togglelist"
)

// version is stamped at build time from the tag: the Makefile passes
// -ldflags "-X main.version=$(git describe --tags --dirty)". `go install
// …@v0.8.0` passes no flags, so init falls back to the module version Go
// records in the binary; only a build without either says "dev".
var version = "dev"

func init() {
	if version != "dev" {
		return
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		version = strings.TrimPrefix(bi.Main.Version, "v")
	}
}

// ---------------------------------------------------------------------------
// Model
// ---------------------------------------------------------------------------

type focusZone int

// Builder fields top to bottom, then the table. The preview pane takes
// no focus. focusOrder below is the Tab ring itself.
const (
	focusPresets focusZone = iota
	focusSQL
	focusFormField
	focusFormOp
	focusFormValue
	focusFilename
	focusFulltext
	focusTable
)

type appModel struct {
	// session settings, taken over from the config (applyConfig)
	notesDir      string
	editor        string
	configPath    string
	overrides     cliOverrides
	searchMode    string
	grubberSet    string
	mmd           bool
	arrayFields   []string
	depth         *int
	tableColumns  []string
	columnWidths  map[string]int
	apex          ApexConfig
	collectionDir string

	state QueryState

	cachePath     string
	fulltextCache map[string]string
	gen           int

	table      recordtable.Model
	presets    togglelist.Model
	sqlIn      input.Model
	formField  cycler.Model // SQL form: comfort only, generates into sqlIn
	formOp     cycler.Model
	formValue  input.Model
	filenameIn input.Model
	fulltextIn input.Model
	prev       previewpane.Model
	picker     togglelist.Model
	picking    bool

	focus      focusZone
	inputFocus frame.InputFocus

	previewMode string
	// previewGen counts preview requests; a rendered preview whose
	// generation is stale is dropped. previewCancel stops the renderer of
	// the request still running.
	previewGen    int
	previewCancel context.CancelFunc

	status    string
	statusErr bool

	width, height int
}

func newAppModel(cfg *Config) appModel {
	m := appModel{
		state:         QueryState{Presets: presetsFromConfig(cfg)},
		fulltextCache: map[string]string{},
		previewMode:   "whole",
	}
	if cfg.SQL != "" {
		m.state.SQLWhere = cfg.SQL
	}
	m.applyConfig(cfg)

	f, err := os.CreateTemp("", "matterbase-*.jsonl")
	if err == nil {
		m.cachePath = f.Name()
		// Nothing was written; extractToJSONL replaces the file later.
		_ = f.Close()
	}

	m.table = recordtable.New(recordtable.Config{
		Columns: m.tableColumns,
		Widths:  m.columnWidths,
		Lead:    &recordtable.LeadColumn{Title: "source", Width: 30, Value: leadValue},
	})
	m.presets = togglelist.New(presetItems(m.state.Presets))
	m.sqlIn = input.New(input.Config{Placeholder: "status != 'done'"})
	m.sqlIn.SetValue(m.state.SQLWhere)
	// AllowClear: field and operator start blank until the user picks
	// one; nothing is pre-selected.
	m.formField = cycler.New(cycler.Config{Placeholder: "field", AllowClear: true})
	m.formOp = cycler.New(cycler.Config{Options: sqlFormOperatorOrder, Placeholder: "op", AllowClear: true})
	m.formValue = input.New(input.Config{Placeholder: "value ⏎"})
	m.filenameIn = input.New(input.Config{Placeholder: "_note_file LIKE …"})
	m.fulltextIn = input.New(input.Config{Placeholder: "not in yank", Warning: true})
	m.prev = previewpane.New()
	m.focus = focusTable
	m.table.Focus()

	return m
}

// applyConfig takes over everything the config controls directly —
// startup and the in-session reload (R). Deliberately doesn't touch the
// query state, so the built query survives a reload.
func (m *appModel) applyConfig(cfg *Config) {
	m.notesDir = cfg.NotesDir
	m.editor = cfg.Editor
	if m.editor == "" {
		m.editor = "hx"
	}
	m.configPath = cfg.ConfigPath
	m.searchMode = cfg.GrubberSearchMode
	if m.searchMode == "" {
		m.searchMode = "all"
	}
	m.grubberSet = cfg.GrubberSet
	m.mmd = cfg.GrubberMMD
	m.arrayFields = cfg.ArrayFields
	m.depth = cfg.Depth
	m.tableColumns = cfg.TableColumns
	m.columnWidths = cfg.ColumnWidths
	m.apex = ApexConfig{
		Theme: cfg.ApexTheme, Width: cfg.ApexWidth,
		CodeHighlight: cfg.ApexCodeHighlight, CodeHighlightTheme: cfg.ApexCodeHighlightTheme,
	}
	m.collectionDir = findCollectionDir(m.notesDir)
}

// cliOverrides are the command-line settings that win over the config:
// the PATH argument and --depth. They are applied at startup and again on
// every reload (R), which rereads the config file.
//
// PATH also drops grubber_set: the set names its own directory, so a yank
// through the set would return other records than the table shows.
type cliOverrides struct {
	notesDir string
	depth    *int
}

func (o cliOverrides) apply(cfg *Config) {
	if o.notesDir != "" {
		cfg.NotesDir = o.notesDir
		cfg.GrubberSet = ""
	}
	if o.depth != nil {
		cfg.Depth = o.depth
	}
}

func leadValue(rec Record) string {
	path, _ := rec["_note_file"].(string)
	return filepath.Base(path)
}

func presetItems(presets []Preset) []togglelist.Item {
	items := make([]togglelist.Item, len(presets))
	for i, p := range presets {
		items[i] = togglelist.Item{Label: p.Label, Active: p.Active}
	}
	return items
}

// formFieldKeys lists every non-"_" key across the current records,
// sorted. Unlike recordtable's column
// inference this doesn't drop all-nil fields — the form is just a
// starting point for a clause, the field doesn't need an existing value.
func formFieldKeys(records []Record) []string {
	seen := map[string]bool{}
	for _, rec := range records {
		for k := range rec {
			if !strings.HasPrefix(k, "_") {
				seen[k] = true
			}
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Init must not call refreshCmd directly: cmd builders mutate m.gen via
// pointer receiver, but Init's value receiver is a copy bubbletea throws
// away — the result would arrive with a generation the stored model never
// saw and be dropped as stale. Route through a request message instead;
// Update returns the mutated copy, so the generation survives.
func (m appModel) Init() tea.Cmd {
	return func() tea.Msg { return refreshRequestMsg{} }
}

type refreshRequestMsg struct{}

// ---------------------------------------------------------------------------
// Pipeline plumbing. A rescan (refreshCmd) extracts the notes into the
// JSONL cache and queries it; a query change (runQueryCmd) only replays
// the cache. Each request carries the current generation; a result whose
// generation is stale (a newer request started since) is dropped.
// ---------------------------------------------------------------------------

type pipelineDoneMsg struct {
	gen    int
	result PipelineResult
	// scan marks the result of a rescan, scanOK that the rescan wrote a
	// new cache. A query started while a rescan runs makes the rescan's
	// result stale, but its cache is the one every later query replays.
	scan, scanOK bool
	// fulltextCache is the request's own copy of the full-text file
	// cache, grown by this run. Requests overlap, so none may write into
	// the map the model holds; the current result's copy replaces it.
	fulltextCache map[string]string
}

func (m *appModel) buildCommand() string {
	return m.state.BuildCommand(m.notesDir, BuildCommandOpts{
		SearchMode: m.searchMode, MMD: m.mmd, Depth: m.depth,
		CollectionDir: m.collectionDir, ArrayFields: m.arrayFields, GrubberSet: m.grubberSet,
	})
}

func (m *appModel) refreshCmd() tea.Cmd {
	m.gen++
	gen := m.gen
	notesDir, cachePath := m.notesDir, m.cachePath
	opts := ExtractOpts{SearchMode: m.searchMode, MMD: m.mmd, Depth: m.depth, CollectionDir: m.collectionDir}
	arrayFields := m.arrayFields
	state := m.state.clone()
	return func() tea.Msg {
		var errMsg string
		// A rescan starts an empty file cache: the files may have changed.
		cache := map[string]string{}
		ok := extractToJSONL(notesDir, cachePath, opts, func(s string) { errMsg = s })
		result := PipelineResult{}
		if ok {
			result = runPipeline(cachePath, &state, arrayFields, cache, func(s string) { errMsg = s })
		}
		if result.Error == "" {
			result.Error = errMsg
		}
		return pipelineDoneMsg{gen: gen, result: result, fulltextCache: cache, scan: true, scanOK: ok}
	}
}

func (m *appModel) runQueryCmd() tea.Cmd {
	m.gen++
	gen := m.gen
	cachePath := m.cachePath
	arrayFields := m.arrayFields
	state := m.state.clone()
	cache := maps.Clone(m.fulltextCache)
	return func() tea.Msg {
		var errMsg string
		result := runPipeline(cachePath, &state, arrayFields, cache, func(s string) { errMsg = s })
		if result.Error == "" {
			result.Error = errMsg
		}
		return pipelineDoneMsg{gen: gen, result: result, fulltextCache: cache}
	}
}

// finishQuery takes a pipeline result into the table. A result whose
// generation is stale is dropped, with one exception: a rescan that a
// query overtook. That query replayed the cache from before the rescan,
// so its result is out of date too. A rescan that wrote a new cache gets
// the current query run again on it; one that failed shows its error, as
// it would have without the query. Either way the generation moves on and
// the overtaking query's result is dropped when it arrives.
func (m *appModel) finishQuery(msg pipelineDoneMsg) tea.Cmd {
	if msg.gen != m.gen {
		if !msg.scan {
			return nil
		}
		if msg.scanOK {
			return m.runQueryCmd()
		}
		m.gen++
	}
	if msg.fulltextCache != nil {
		m.fulltextCache = msg.fulltextCache
	}
	m.table.SetRecords(msg.result.Records)
	m.formField.SetOptions(formFieldKeys(msg.result.Records))
	if msg.result.Error != "" {
		m.status, m.statusErr = msg.result.Error, true
	} else {
		shown := len(msg.result.Records)
		word := "record"
		if shown != 1 {
			word = "records"
		}
		if m.state.FulltextActive() {
			m.status = fmt.Sprintf("%d of %d %s  │  %s", shown, msg.result.StructuredCount, word, m.notesDir)
		} else {
			m.status = fmt.Sprintf("%d %s  │  %s", shown, word, m.notesDir)
		}
		m.statusErr = false
	}
	return m.updatePreview()
}

// previewDoneMsg is a preview rendered in the background.
type previewDoneMsg struct {
	gen            int
	title, content string
}

// updatePreview brings the preview pane up to the record under the cursor.
// The field view is rendered right away. A preview that reads the note
// starts apex or bat, which can take long, so it is rendered in a command
// and arrives as previewDoneMsg; the pane keeps its content until then. A
// new request stops the renderer of the one before, so holding a cursor
// key leaves no queue of renderers behind. A hidden pane renders nothing;
// showing it (p) asks again.
func (m *appModel) updatePreview() tea.Cmd {
	m.previewGen++
	if m.previewCancel != nil {
		m.previewCancel()
		m.previewCancel = nil
	}
	if !m.prev.Visible() {
		return nil
	}
	rec, _, ok := m.table.Current()
	if !ok {
		m.prev.SetTitle("", "")
		m.prev.SetContent("")
		return nil
	}
	mode, apex, mmd := m.previewMode, m.apex, m.mmd
	if apex.Width <= 0 {
		apex.Width = m.prev.Width()
	}
	if !previewReadsFile(rec, mode) {
		title, content := renderPreview(context.Background(), rec, mode, apex, mmd)
		m.prev.SetTitle(title, mode)
		m.prev.SetContent(content)
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.previewCancel = cancel
	gen := m.previewGen
	return func() tea.Msg {
		title, content := renderPreview(ctx, rec, mode, apex, mmd)
		return previewDoneMsg{gen: gen, title: title, content: content}
	}
}

func (m *appModel) finishPreview(msg previewDoneMsg) {
	if msg.gen != m.previewGen {
		return
	}
	if m.previewCancel != nil {
		m.previewCancel()
		m.previewCancel = nil
	}
	m.prev.SetTitle(msg.title, m.previewMode)
	m.prev.SetContent(msg.content)
}

// ---------------------------------------------------------------------------
// Update
// ---------------------------------------------------------------------------

func (m appModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.picking {
		if model, cmd, handled := m.updatePicking(msg); handled {
			return model, cmd
		}
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		before := m.prev.Width()
		m.applyLayout()
		var cmd tea.Cmd
		if m.prev.Width() != before {
			cmd = m.updatePreview() // the text is wrapped to the pane
		}
		// A full repaint: after a resize the terminal may hold rows the
		// renderer no longer accounts for. ClearScreen has every row
		// written again from a known state.
		return m, tea.Batch(tea.ClearScreen, cmd)

	case refreshRequestMsg:
		return m, m.refreshCmd()

	case pipelineDoneMsg:
		cmd := m.finishQuery(msg)
		// New records usually mean a new column set (recordtable
		// re-fits/re-ranks columns per SetRecords) and a new header, so
		// the frame is repainted in full here as well.
		return m, tea.Batch(cmd, tea.ClearScreen)

	case recordtable.Highlighted:
		return m, m.updatePreview()

	case previewDoneMsg:
		m.finishPreview(msg)
		return m, nil

	case recordtable.Selected:
		return m, m.openEditorCmd()

	case bkexec.EditorClosed:
		if msg.Err != nil {
			m.status, m.statusErr = "editor: "+msg.Err.Error(), true
		}
		return m, nil

	case togglelist.Toggled:
		if m.focus == focusPresets {
			m.state.Presets[msg.Index].Active = msg.Item.Active
			cmd := m.runQueryCmd()
			return m, cmd
		}
		return m, nil

	// Routed by source, not focus: Esc within the debounce window moves
	// focus away, but the typed term still has to reach the query.
	case input.Changed:
		switch msg.ID {
		case m.filenameIn.ID():
			m.state.FilenameTerm = msg.Value
		case m.fulltextIn.ID():
			m.state.FulltextTerm = msg.Value
		}
		return m, nil

	case input.Debounced:
		if msg.ID == m.filenameIn.ID() || msg.ID == m.fulltextIn.ID() {
			return m, m.runQueryCmd()
		}
		return m, nil

	case input.Submitted:
		return m.handleSubmitted(msg)

	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}

	return m.forwardToInputs(msg)
}

// forwardToInputs hands every message the app doesn't handle itself to
// the text inputs: their debounce ticks and cursor blinks come back
// through here. Each input ignores what isn't its own.
func (m appModel) forwardToInputs(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmds := make([]tea.Cmd, 4)
	m.sqlIn, cmds[0] = m.sqlIn.Update(msg)
	m.formValue, cmds[1] = m.formValue.Update(msg)
	m.filenameIn, cmds[2] = m.filenameIn.Update(msg)
	m.fulltextIn, cmds[3] = m.fulltextIn.Update(msg)
	return m, tea.Batch(cmds...)
}

// handleSubmitted fires on Enter in any builder text input: it runs the
// query right away, unless the debounce has already run it for this
// value, and returns focus to the table. The SQL form only does so on success (a built clause);
// on failure the user stays put to fix the input.
func (m appModel) handleSubmitted(msg input.Submitted) (tea.Model, tea.Cmd) {
	if m.focus == focusFormValue {
		clause := buildClause(m.formField.Value(), m.formOp.Value(), msg.Value)
		if clause == "" {
			m.status, m.statusErr = "sql form: field, operator and value needed", true
			return m, nil
		}
		m.state.SQLWhere = appendClause(m.state.SQLWhere, clause)
		m.sqlIn.SetValue(m.state.SQLWhere)
		m.formValue.SetValue("")
		queryCmd := m.runQueryCmd()
		focusCmd := m.setFocus(focusTable)
		return m, tea.Batch(queryCmd, focusCmd)
	}

	var queryCmd tea.Cmd
	switch m.focus {
	case focusSQL:
		m.state.SQLWhere = msg.Value
		queryCmd = m.runQueryCmd()
	// Filename and full-text query on their own once typing pauses. Enter
	// only has to run the query when that has not happened yet.
	case focusFilename:
		m.state.FilenameTerm = msg.Value
		if msg.Pending {
			queryCmd = m.runQueryCmd()
		}
	case focusFulltext:
		m.state.FulltextTerm = msg.Value
		if msg.Pending {
			queryCmd = m.runQueryCmd()
		}
	}
	focusCmd := m.setFocus(focusTable)
	return m, tea.Batch(queryCmd, focusCmd)
}

func (m *appModel) blurInput() {
	m.sqlIn.Blur()
	m.formField.Blur()
	m.formOp.Blur()
	m.formValue.Blur()
	m.filenameIn.Blur()
	m.fulltextIn.Blur()
	m.inputFocus.Blur()
}

// focusOrder is the Tab ring: the builder column's fields plus the
// table. The presets are one stop, not one per preset.
var focusOrder = []focusZone{
	focusPresets, focusSQL, focusFormField, focusFormOp, focusFormValue,
	focusFilename, focusFulltext, focusTable,
}

func nextZone(current focusZone, dir int) focusZone {
	idx := 0
	for i, z := range focusOrder {
		if z == current {
			idx = i
			break
		}
	}
	idx = (idx + dir + len(focusOrder)) % len(focusOrder)
	return focusOrder[idx]
}

// setFocus moves focus to zone, blurring whatever had it. Tab/Shift+Tab
// cycle through it; Esc jumps straight to focusTable; "/"/"f"/"t" jump
// straight to their input.
func (m *appModel) setFocus(zone focusZone) tea.Cmd {
	m.blurInput()
	m.table.Blur()
	m.focus = zone
	switch zone {
	case focusTable:
		m.table.Focus()
		return nil
	case focusPresets:
		m.inputFocus.Focus()
		return nil
	case focusSQL:
		m.inputFocus.Focus()
		return m.sqlIn.Focus()
	case focusFormField:
		m.inputFocus.Focus()
		m.formField.Focus()
		return nil
	case focusFormOp:
		m.inputFocus.Focus()
		m.formOp.Focus()
		return nil
	case focusFormValue:
		m.inputFocus.Focus()
		return m.formValue.Focus()
	case focusFilename:
		m.inputFocus.Focus()
		return m.filenameIn.Focus()
	case focusFulltext:
		m.inputFocus.Focus()
		return m.fulltextIn.Focus()
	}
	return nil
}

// copyToClipboard is swappable in tests, which must not touch the real
// clipboard.
var copyToClipboard = bkexec.Copy

func (m appModel) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		cmd := m.setFocus(focusTable)
		return m, cmd
	case "tab":
		cmd := m.setFocus(nextZone(m.focus, 1))
		return m, cmd
	case "shift+tab":
		cmd := m.setFocus(nextZone(m.focus, -1))
		return m, cmd
	}

	if m.inputFocus.Active() {
		return m.routeToFocusedInput(msg)
	}

	switch msg.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "y", "Y":
		command := m.buildCommand()
		if err := copyToClipboard(command); err != nil {
			// Y stays open too: quitting would lose the command.
			m.status, m.statusErr = "clipboard: "+err.Error(), true
			return m, nil
		}
		if msg.String() == "Y" {
			return m, tea.Quit
		}
		m.status, m.statusErr = "Copied: "+command, false
		return m, nil
	case "m":
		m.previewMode = nextMode(m.previewMode)
		return m, m.updatePreview()
	case "p":
		m.prev.Toggle()
		m.applyLayout()
		return m, m.updatePreview()
	case "r":
		m.status, m.statusErr = "Refreshed", false
		return m, m.refreshCmd()
	case "R":
		return m.reloadConfig()
	case "-":
		m.state.SQLWhere = removeLastClause(m.state.SQLWhere)
		m.sqlIn.SetValue(m.state.SQLWhere)
		return m, m.runQueryCmd()
	case "c":
		m.openPicker()
		return m, nil
	case "J", "K", "ctrl+f", "ctrl+b":
		if m.prev.Visible() {
			switch msg.String() {
			case "J":
				m.prev.ScrollLines(1)
			case "K":
				m.prev.ScrollLines(-1)
			case "ctrl+f":
				m.prev.ScrollPages(1)
			case "ctrl+b":
				m.prev.ScrollPages(-1)
			}
		}
		return m, nil
	case "/":
		cmd := m.setFocus(focusSQL)
		return m, cmd
	case "f":
		cmd := m.setFocus(focusFilename)
		return m, cmd
	case "t":
		cmd := m.setFocus(focusFulltext)
		return m, cmd
	}

	var cmd tea.Cmd
	m.table, cmd = m.table.Update(msg)
	return m, cmd
}

func (m appModel) routeToFocusedInput(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch m.focus {
	case focusSQL:
		m.sqlIn, cmd = m.sqlIn.Update(msg)
	case focusFormField:
		m.formField, cmd = m.formField.Update(msg)
	case focusFormOp:
		m.formOp, cmd = m.formOp.Update(msg)
	case focusFormValue:
		m.formValue, cmd = m.formValue.Update(msg)
	case focusFilename:
		m.filenameIn, cmd = m.filenameIn.Update(msg)
	case focusFulltext:
		m.fulltextIn, cmd = m.fulltextIn.Update(msg)
	case focusPresets:
		m.presets, cmd = m.presets.Update(msg)
	}
	return m, cmd
}

func (m *appModel) openEditorCmd() tea.Cmd {
	rec, _, ok := m.table.Current()
	if !ok {
		return nil
	}
	path, _ := rec["_note_file"].(string)
	if path == "" || sourceType(path) == "jsonl" {
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		m.status, m.statusErr = "file not found: "+path, true
		return nil
	}
	return bkexec.OpenEditor(m.editor, path)
}

func (m appModel) reloadConfig() (tea.Model, tea.Cmd) {
	if m.configPath == "" {
		m.status, m.statusErr = "config: no file path known, cannot reload", true
		return m, nil
	}
	cfg, errMsg := readConfig(m.configPath)
	if cfg == nil {
		m.status, m.statusErr = "config: "+errMsg, true
		return m, nil
	}
	m.overrides.apply(cfg)
	m.applyConfig(cfg)

	active := map[string]bool{}
	for _, p := range m.state.Presets {
		if p.Active {
			active[p.Label] = true
		}
	}
	m.state.Presets = presetsFromConfig(cfg)
	for i := range m.state.Presets {
		m.state.Presets[i].Active = active[m.state.Presets[i].Label]
	}
	m.presets = togglelist.New(presetItems(m.state.Presets))
	m.table = recordtable.New(recordtable.Config{
		Columns: m.tableColumns, Widths: m.columnWidths,
		Lead: &recordtable.LeadColumn{Title: "source", Width: 30, Value: leadValue},
	})
	m.applyLayout()

	m.status, m.statusErr = "Config reloaded", false
	return m, m.refreshCmd()
}

func (m *appModel) openPicker() {
	shown := map[string]bool{}
	for _, k := range m.table.Columns() {
		shown[k] = true
	}
	var items []togglelist.Item
	for _, k := range m.table.CandidateColumns() {
		items = append(items, togglelist.Item{Label: k, Active: shown[k]})
	}
	m.picker = togglelist.New(items)
	m.picker.SetHeight(m.pickerHeight())
	m.picking = true
}

// pickerHeight is the number of columns the picker lists at once: the
// terminal's height less its border, title, hint and the two blank lines.
// A longer list scrolls.
func (m appModel) pickerHeight() int {
	return max(m.height-6, 1)
}

// updatePicking takes the keys and toggles while the column picker is
// open. Everything else (query results, resizes, debounce ticks) is left
// to the regular Update, so it isn't lost behind the overlay.
func (m appModel) updatePicking(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "c", "esc", "q":
			m.picking = false
			return m, nil, true
		}
		var cmd tea.Cmd
		m.picker, cmd = m.picker.Update(msg)
		return m, cmd, true
	case togglelist.Toggled:
		m.table.SetColumnOverride(m.picker.ActiveLabels())
		return m, nil, true
	}
	return m, nil, false
}

// ---------------------------------------------------------------------------
// Layout
// ---------------------------------------------------------------------------

// sizes computes the pane sizes for the current terminal and preview
// visibility — the one place the layout's proportions are set.
func (m appModel) sizes() frame.Sizes {
	return frame.Compute(frame.Config{
		ShowTopbar: true, TopbarHeight: 1,
		ShowBuilder: true, BuilderWidth: 30,
		ShowPreview: m.prev.Visible(), PreviewPct: 0.4, PreviewMax: 80,
		StatusHeight: 2, // status line + a key-bindings hint line beneath it
	}, m.width, m.height)
}

func (m *appModel) applyLayout() {
	s := m.sizes()

	m.table.SetSize(frame.Inner(s.TableWidth), frame.Inner(s.MainHeight))
	if s.PreviewWidth > 0 {
		m.prev.SetSize(frame.Inner(s.PreviewWidth), frame.Inner(s.MainHeight))
	}
	// The builder pane offers BuilderWidth minus 2 (padding) columns of
	// content; wider input boxes hard-wrap into broken border fragments.
	m.picker.SetHeight(m.pickerHeight())
	inputWidth := s.BuilderWidth - 2
	m.sqlIn.SetWidth(inputWidth)
	m.formField.SetWidth(inputWidth)
	m.formOp.SetWidth(inputWidth)
	m.formValue.SetWidth(inputWidth)
	m.filenameIn.SetWidth(inputWidth)
	m.fulltextIn.SetWidth(inputWidth)
}

// ---------------------------------------------------------------------------
// View
// ---------------------------------------------------------------------------

var (
	builderStyle    = lipgloss.NewStyle().Padding(0, 1)
	sectionLabel    = theme.Label
	footerHintStyle = lipgloss.NewStyle().Padding(0, 1)

	footerKeyStyle  = lipgloss.NewStyle().Foreground(theme.Accent).Bold(true)
	footerDescStyle = lipgloss.NewStyle().Foreground(theme.Muted)
)

// footerHints lists the key-bindings hint line's entries, most useful
// first so a narrow terminal's clampWidth truncation still leaves the
// essentials.
var footerHints = []struct{ key, desc string }{
	{"q", "quit"}, {"y/Y", "yank(+quit)"}, {"m", "mode"}, {"p", "preview"}, {"J/K", "scroll"},
	{"tab", "focus"}, {"esc", "table"}, {"/", "sql"}, {"f", "filename"},
	{"t", "fulltext"}, {"c", "columns"}, {"-", "clear clause"}, {"r/R", "refresh/reload"},
}

// keyHints renders the footer's key-bindings line: accent-colored keys,
// muted descriptions — the color itself separates entries, so no
// "·" divider is needed.
var keyHints = func() string {
	parts := make([]string, len(footerHints))
	for i, h := range footerHints {
		parts[i] = footerKeyStyle.Render(h.key) + " " + footerDescStyle.Render(h.desc)
	}
	return strings.Join(parts, "  ")
}()

// sectionHeader marks the builder-column label of whichever field
// currently has focus, the Tab ring's only visual cue for the presets
// list (the text inputs already show it via their own focus border).
func sectionHeader(label string, focused bool) string {
	if focused {
		return theme.Title.Render(label)
	}
	return sectionLabel.Render(label)
}

// clampWidth truncates every line of s to width without word-wrapping.
// lipgloss's Width() wraps a line that exceeds it (needed here only for
// its side effect of padding short lines to a uniform box width);
// MaxWidth() alone truncates instead. A pane's content should already
// fit its declared width exactly, but content-width miscounts (ANSI
// styling, wide/ambiguous-width characters in real note text) can still
// produce one oversized line; wrapping it breaks the pane's fixed
// height, and a taller-than-declared frame is what desyncs Bubble Tea's
// diff renderer into leaving stray fragments or duplicated headers on
// screen across subsequent frames. Clamping first makes the later
// Width() call's own wrap step a no-op.
// clampWidth and clampBox are the last gate before content reaches a
// frame: frame.Sanitize strips the characters that make width math and
// real terminals disagree (soft hyphens in web-clipped notes were the
// found-in-the-wild case), then MaxWidth/MaxHeight truncate to the box.
func clampWidth(s string, width int) string {
	return lipgloss.NewStyle().MaxWidth(width).Render(frame.Sanitize(s))
}

// oneLine puts s on one line: every run of line breaks becomes a blank.
// The top bar and the status line are one row each, and what they show
// can hold a line break: a multi-line sql in the config, a path, an error.
func oneLine(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' }), " ")
}

// clampBox truncates pane content to its box in both dimensions. Width
// overflow wraps and height overflow scrolls the whole terminal — either
// desyncs Bubble Tea's renderer, so no pane content may ever exceed its
// budget, wherever it came from.
func clampBox(s string, width, height int) string {
	return lipgloss.NewStyle().MaxWidth(width).MaxHeight(max(height, 1)).Render(frame.Sanitize(s))
}

// View hands the frame to Bubble Tea. The program runs on the alternate
// screen, which the view asks for.
func (m appModel) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

// render builds the frame: exactly the terminal's height, never wider.
func (m appModel) render() string {
	if m.width == 0 {
		return ""
	}
	s := m.sizes()

	// MaxWidth truncates instead of wrapping (Width would word-wrap a
	// long yank command across several lines and break the fixed-height
	// topbar row).
	topbar := lipgloss.NewStyle().Padding(0, 1).MaxWidth(s.Width).
		Render(sectionLabel.Render("y ⇒ ") + frame.Sanitize(oneLine(m.buildCommand())))

	formFocused := m.focus == focusFormField || m.focus == focusFormOp || m.focus == focusFormValue
	builderSections := []string{
		sectionHeader("presets", m.focus == focusPresets) + "\n" + m.presets.View(),
		sectionHeader("sql where", m.focus == focusSQL) + "\n" + m.sqlIn.View(),
		sectionHeader("sql form", formFocused) + "\n" +
			m.formField.View() + "\n" + m.formOp.View() + "\n" + m.formValue.View(),
		sectionHeader("filename (as sql)", m.focus == focusFilename) + "\n" + m.filenameIn.View(),
		sectionHeader("full-text (display only)", m.focus == focusFulltext) + "\n" + m.fulltextIn.View(),
	}
	// Leading "\n": one blank line above "presets" so the builder column
	// doesn't sit flush under the topbar.
	builderContent := clampBox("\n"+strings.Join(builderSections, "\n\n"), s.BuilderWidth-2, s.MainHeight)
	// No border on the builder pane (no divider against the table); Width
	// already includes padding, and Height has none, so it spans the full
	// main row like the table pane.
	builder := builderStyle.Width(s.BuilderWidth).Height(s.MainHeight).Render(builderContent)

	tablePane := theme.Pane
	if m.focus == focusTable {
		tablePane = theme.PaneFocused
	}
	tableContent := clampBox(m.table.View(), s.TableWidth-2, s.MainHeight-2)
	// Width and Height of a style are the size of the whole box, border
	// included.
	table := tablePane.Width(s.TableWidth).Height(s.MainHeight).Render(tableContent)

	var previewBox string
	if m.prev.Visible() {
		previewContent := clampBox(m.prev.View(), s.PreviewWidth-2, s.MainHeight-2)
		previewBox = theme.Pane.Width(s.PreviewWidth).Height(s.MainHeight).Render(previewContent)
	}

	main := frame.JoinRow(builder, table, previewBox)

	statusStyle := theme.StatusBar
	if m.statusErr {
		statusStyle = theme.StatusError
	}
	statusLine := statusStyle.Width(s.Width).Render(clampWidth(oneLine(m.status), s.Width-2))
	hintLine := footerHintStyle.Width(s.Width).Render(clampWidth(keyHints, s.Width-2))
	status := statusLine + "\n" + hintLine

	content := frame.JoinColumn(topbar, main, status)

	if m.picking {
		title := theme.Title.Render("columns")
		if from, to := m.picker.Visible(); to-from < len(m.picker.Items()) {
			title += sectionLabel.Render(fmt.Sprintf("  %d–%d of %d", from+1, to, len(m.picker.Items())))
		}
		panel := theme.PaneFocused.Padding(0, 1).Render(
			title + "\n\n" + m.picker.View() +
				"\n\n" + sectionLabel.Render("space toggle · backspace clear all · esc close"),
		)
		// The panel is cut like every pane: a field name wider than the
		// terminal must not widen the frame.
		content = lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, clampBox(panel, m.width, m.height))
	}

	return content
}

// ---------------------------------------------------------------------------
// CLI entry point
// ---------------------------------------------------------------------------

func main() {
	fs := flag.NewFlagSet("matterbase", flag.ExitOnError)
	configPath := fs.String("config", "", "Path to YAML config file")
	depth := fs.Int("depth", -1, "Limit directory recursion depth (0 = root only)")
	showVersion := fs.Bool("version", false, "Print version and exit")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: matterbase --config CONFIG.YML [PATH]")
		fmt.Fprintln(os.Stderr, "\nconfig (YAML):")
		fmt.Fprintln(os.Stderr, "  notes_dir: ~/notes          # required")
		fmt.Fprintln(os.Stderr, "  presets:                    # grubber query sets")
		fmt.Fprintln(os.Stderr, "    - label: active")
		fmt.Fprintln(os.Stderr, `      query: ["status=active"]`)
		fmt.Fprintln(os.Stderr, `  sql: "..."                  # default SQL WHERE`)
		fmt.Fprintln(os.Stderr, "  editor: hx")
		fmt.Fprintln(os.Stderr, "  array_fields: [tags]")
	}
	// ExitOnError: Parse exits on a bad flag and never returns an error.
	_ = fs.Parse(os.Args[1:])

	if *showVersion {
		fmt.Printf("matterbase %s\n", version)
		return
	}
	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "Error: --config is required")
		fs.Usage()
		os.Exit(1)
	}

	ok, foundVersion := checkGrubberVersion()
	if !ok {
		if foundVersion == "not found" {
			fmt.Fprintf(os.Stderr, "Error: grubber binary not found or not runnable: %s\n", grubberBin())
			fmt.Fprintln(os.Stderr, "Install grubber or make sure it is on PATH.")
		} else {
			fmt.Fprintf(os.Stderr, "Error: grubber %d.%d.%d or newer is required (found: %s).\n",
				minGrubberVersion[0], minGrubberVersion[1], minGrubberVersion[2], foundVersion)
		}
		os.Exit(1)
	}

	cfg := loadConfig(*configPath)
	var overrides cliOverrides
	if fs.NArg() > 0 {
		p, err := filepath.Abs(fs.Arg(0))
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
		info, err := os.Stat(p)
		if err != nil || !info.IsDir() {
			fmt.Fprintln(os.Stderr, "Error: not a directory:", p)
			os.Exit(1)
		}
		overrides.notesDir = p
	}
	if *depth >= 0 {
		overrides.depth = depth
	}
	overrides.apply(cfg)

	m := newAppModel(cfg)
	m.overrides = overrides
	err := runWithCache(m.cachePath, func() error {
		_, err := tea.NewProgram(m).Run()
		return err
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

// runWithCache runs the program and removes the record cache afterwards,
// also when the program ends with an error (an interrupt, a kill). The
// caller exits only after this has returned: os.Exit skips deferred calls.
func runWithCache(cachePath string, run func() error) error {
	if cachePath != "" {
		defer func() { _ = os.Remove(cachePath) }()
	}
	return run()
}
