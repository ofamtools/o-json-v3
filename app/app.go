// Package app implements the dual-host o-json-v3 workspace on ofam.dev/ochazuke-v3.
package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/o-edit/structdoc"
	"ofam.dev/o-json-v3/schema"
	"ofam.dev/o-json-v3/transform"
	ochazuke "ofam.dev/ochazuke-v3"
)

type paneFocus uint8

const (
	focusStructure paneFocus = iota
	focusData
)

type dataLens uint8

const (
	lensTable dataLens = iota
	lensNested
	lensPretty
	lensVim
	lensDiff
	lensRecipe
)

type promptKind uint8

const (
	promptNone promptKind = iota
	promptRename
	promptWrap
	promptAddField
	promptSchemaSearch
	promptRowSearch
	promptFuzzyJump
	promptFacetPicker
)

// Workspace is the strictly encapsulated dual-host o-json-v3 application.
type Workspace struct {
	path          string
	jsonl         bool
	ed            *ochazuke.Editor
	baseVal       *schema.Value
	currentVal    *schema.Value
	parseErr      string
	pipe          *transform.Pipeline
	tree          *schema.Node
	collapsed     map[string]bool
	selected      map[string]bool
	focus         paneFocus
	lens          dataLens
	schemaIdx     int
	schemaQuery   string
	tableRow      int
	tableCol      int
	tableCols     []string
	tableRows     []*schema.Value
	dataScroll    int
	recipeIdx     int
	sortCol       string
	sortDesc      bool
	prompt        promptKind
	promptBuf     *ochazuke.Buffer
	promptTarget  string
	facetPath     string
	facetKey      string
	facetItems    []schema.FacetCount
	facetCursor   int
	facetSelected map[string]bool
	jumpItems     []*schema.Node
	jumpCursor    int
	lastJQ        string
	status        string
}

// New constructs a Workspace from an optional file path and raw JSON/JSONL text.
func New(path, raw string, jsonl bool) *Workspace {
	w := &Workspace{
		path:          path,
		jsonl:         jsonl,
		ed:            ochazuke.NewEditor(raw, ochazuke.EditorOptions{KeepIndent: true}),
		pipe:          transform.NewPipeline(),
		collapsed:     map[string]bool{},
		selected:      map[string]bool{},
		facetSelected: map[string]bool{},
		focus:         focusStructure,
		lens:          lensTable,
		status:        "ctrl+w h/l: pane · space: select · f: facets · @: jump · g j/k: next cell · W/U/r/x/p/F/K/G: reshape",
	}
	w.rebuildFromEditor()
	return w
}

// Path returns the workspace's file path (empty for scratch buffers).
func (w *Workspace) Path() string { return w.path }

// LastJQ returns the last compiled jq expression (from `y j` or pipeline inspection).
func (w *Workspace) LastJQ() string { return w.lastJQ }

// OutputJSON returns the current transformed JSON string (ordered, indented).
func (w *Workspace) OutputJSON() string {
	if w.pipe.Len() == 0 {
		return w.ed.Text()
	}
	if w.currentVal == nil {
		return w.ed.Text()
	}
	return w.currentVal.MarshalIndent("  ")
}

// TableCursor returns the active (row, col) cell position in Table view.
func (w *Workspace) TableCursor() (int, int) { return w.tableRow, w.tableCol }

func (w *Workspace) rebuildFromEditor() {
	val, detectedLines, err := schema.Parse(w.ed.Text(), w.jsonl)
	if err != nil {
		w.parseErr = err.Error()
		return
	}
	w.jsonl = detectedLines
	w.parseErr = ""
	w.baseVal = val
	w.recompute()
}

func (w *Workspace) recompute() {
	if w.baseVal == nil {
		return
	}
	w.currentVal = w.pipe.Apply(w.baseVal)
	w.tree = schema.Build(w.currentVal)
	w.rebuildTableModel()
}

func (w *Workspace) visibleSchema() []*schema.Node {
	return schema.FlattenVisible(w.tree, w.collapsed, w.schemaQuery)
}

func (w *Workspace) focusedSchemaNode() *schema.Node {
	nodes := w.visibleSchema()
	if len(nodes) == 0 {
		return nil
	}
	w.schemaIdx = max(0, min(w.schemaIdx, len(nodes)-1))
	return nodes[w.schemaIdx]
}

func (w *Workspace) rebuildTableModel() {
	w.tableCols = nil
	w.tableRows = nil
	if w.currentVal == nil {
		return
	}
	var rows []*schema.Value
	switch w.currentVal.Kind {
	case schema.KindArray:
		rows = w.currentVal.Items
	case schema.KindObject:
		// If focused schema node is inside a nested array, tabulate that array; else pick first array or single object.
		if fn := w.focusedSchemaNode(); fn != nil {
			arrPath := fn.Path
			if i := strings.LastIndex(arrPath, "[]"); i >= 0 {
				arrPath = arrPath[:i]
			}
			for _, v := range schema.ResolvePath(w.currentVal, arrPath) {
				if v.Kind == schema.KindArray {
					rows = v.Items
					break
				}
			}
		}
		if len(rows) == 0 {
			for _, f := range w.currentVal.Fields {
				if f.Value != nil && f.Value.Kind == schema.KindArray {
					rows = f.Value.Items
					break
				}
			}
		}
		if len(rows) == 0 {
			rows = []*schema.Value{w.currentVal}
		}
	default:
		rows = []*schema.Value{w.currentVal}
	}
	colSeen := map[string]bool{}
	var cols []string
	for _, r := range rows {
		if r != nil && r.Kind == schema.KindObject {
			for _, f := range r.Fields {
				if !colSeen[f.Key] {
					colSeen[f.Key] = true
					cols = append(cols, f.Key)
				}
			}
		}
	}
	if len(cols) == 0 {
		cols = []string{"value"}
	}
	w.tableCols = cols
	w.tableRows = rows
	if len(rows) > 0 {
		w.tableRow = max(0, min(w.tableRow, len(rows)-1))
	} else {
		w.tableRow = 0
	}
	if len(cols) > 0 {
		w.tableCol = max(0, min(w.tableCol, len(cols)-1))
	} else {
		w.tableCol = 0
	}
}

func (w *Workspace) cellValue(row, col int) *schema.Value {
	if row < 0 || row >= len(w.tableRows) || col < 0 || col >= len(w.tableCols) {
		return nil
	}
	r := w.tableRows[row]
	if r == nil {
		return nil
	}
	if r.Kind == schema.KindObject {
		return r.Get(w.tableCols[col])
	}
	return r
}

// jumpNextNonEmptyInColumn moves tableRow to the next (delta=+1) or prev (delta=-1)
// row in the current column whose cell has non-empty content (g j / g k).
func (w *Workspace) jumpNextNonEmptyInColumn(delta int) bool {
	if len(w.tableRows) == 0 || len(w.tableCols) == 0 {
		return false
	}
	for r := w.tableRow + delta; r >= 0 && r < len(w.tableRows); r += delta {
		if v := w.cellValue(r, w.tableCol); !v.IsEmpty() {
			w.tableRow = r
			w.status = fmt.Sprintf("Jumped to row %d (%s = %s)", r+1, w.tableCols[w.tableCol], v.Preview(36))
			return true
		}
	}
	w.status = fmt.Sprintf("No more non-empty cells in column %q", w.tableCols[w.tableCol])
	return false
}

// Spec implements ochazuke.App.
func (w *Workspace) Spec() ochazuke.PageSpec {
	title := "o-json-v3"
	if w.path != "" {
		title += " · " + filepath.Base(w.path)
	}
	return ochazuke.PageSpec{
		ID:      "o-json-v3",
		Title:   title,
		Arrange: "outline",
		Bindings: []ochazuke.Binding{
			{ID: "pane.toggle", Key: "tab", Mode: "normal", Action: "pane.toggle", Label: "Switch pane"},
			{ID: "pane.left", Key: "ctrl+w h", Mode: "normal", Action: "pane.left", Label: "Focus structure"},
			{ID: "pane.right", Key: "ctrl+w l", Mode: "normal", Action: "pane.right", Label: "Focus data"},
			{ID: "lens.table", Key: "1", Mode: "normal", When: "!vim", Action: "lens.table", Label: "Table view"},
			{ID: "lens.nested", Key: "2", Mode: "normal", When: "!vim", Action: "lens.nested", Label: "Nested view"},
			{ID: "lens.pretty", Key: "3", Mode: "normal", When: "!vim", Action: "lens.pretty", Label: "Pretty JSON"},
			{ID: "lens.vim", Key: "4", Mode: "normal", When: "!vim", Action: "lens.vim", Label: "Raw Vim"},
			{ID: "lens.diff", Key: "D", Mode: "normal", When: "!vim", Action: "lens.diff", Label: "Before→After Diff"},
			{ID: "lens.recipe", Key: "P", Mode: "normal", When: "!vim", Action: "lens.recipe", Label: "Recipe steps"},
			{ID: "file.save", Key: "ctrl+s", Mode: "global", Action: "file.save", Label: "Save"},
			{ID: "app.quit", Key: "q", Mode: "normal", When: "!vim", Action: "app.quit", Label: "Quit"},
			{ID: "undo", Key: "u", Mode: "normal", When: "!vim", Action: "edit.undo", Label: "Undo"},
			{ID: "redo", Key: "ctrl+r", Mode: "normal", When: "!vim", Action: "edit.redo", Label: "Redo"},
			{ID: "jump.fuzzy", Key: "@", Mode: "normal", When: "!vim", Action: "jump.fuzzy", Label: "Fuzzy schema jump"},
			{ID: "filter.facet", Key: "f", Mode: "normal", When: "!vim", Action: "filter.facet", Label: "Faceted value filter"},
			{ID: "search", Key: "/", Mode: "normal", When: "!vim", Action: "search.open", Label: "Filter schema/rows"},
			{ID: "yank.jq", Key: "y j", Mode: "normal", When: "!vim", Action: "yank.jq", Label: "Compile jq"},

			// Table & Data navigation (including g j / g k non-empty column jump!)
			{ID: "cell.next_nonempty", Key: "g j", Mode: "normal", When: "!vim", Action: "table.next_nonempty", Label: "Next non-empty cell"},
			{ID: "cell.prev_nonempty", Key: "g k", Mode: "normal", When: "!vim", Action: "table.prev_nonempty", Label: "Prev non-empty cell"},
			{ID: "nav.top", Key: "g g", Mode: "normal", When: "!vim", Action: "nav.top", Label: "Top"},
			{ID: "nav.bottom", Key: "G", Mode: "normal", When: "data && !vim", Action: "nav.bottom", Label: "Bottom"},
			{ID: "nav.down", Key: "j", Mode: "normal", When: "!vim", Action: "nav.down", Label: "Down"},
			{ID: "nav.up", Key: "k", Mode: "normal", When: "!vim", Action: "nav.up", Label: "Up"},
			{ID: "nav.left", Key: "h", Mode: "normal", When: "!vim", Action: "nav.left", Label: "Left / Fold"},
			{ID: "nav.right", Key: "l", Mode: "normal", When: "!vim", Action: "nav.right", Label: "Right / Unfold"},
			{ID: "elem.prev", Key: "[", Mode: "normal", When: "!vim", Action: "elem.prev", Label: "Prev row"},
			{ID: "elem.next", Key: "]", Mode: "normal", When: "!vim", Action: "elem.next", Label: "Next row"},

			// Structure-driven restructuring verbs
			{ID: "struct.select", Key: "space", Mode: "normal", When: "structure", Action: "struct.select", Label: "Select field"},
			{ID: "struct.rename", Key: "r", Mode: "normal", When: "structure", Action: "struct.rename", Label: "Rename key"},
			{ID: "struct.drop", Key: "x", Mode: "normal", When: "!vim", Action: "struct.drop", Label: "Drop field/step"},
			{ID: "struct.project", Key: "p", Mode: "normal", When: "structure", Action: "struct.project", Label: "Project selected"},
			{ID: "struct.wrap", Key: "W", Mode: "normal", When: "structure", Action: "struct.wrap", Label: "Wrap into object"},
			{ID: "struct.unwrap", Key: "U", Mode: "normal", When: "structure", Action: "struct.unwrap", Label: "Hoist / unwrap"},
			{ID: "struct.move_down", Key: "alt+j", Mode: "normal", When: "structure", Action: "struct.move_down", Label: "Move key down"},
			{ID: "struct.move_up", Key: "alt+k", Mode: "normal", When: "structure", Action: "struct.move_up", Label: "Move key up"},
			{ID: "struct.flatten", Key: "F", Mode: "normal", When: "structure", Action: "struct.flatten", Label: "Flatten array"},
			{ID: "struct.key_by", Key: "K", Mode: "normal", When: "structure", Action: "struct.key_by", Label: "Array -> object by key"},
			{ID: "struct.entries", Key: "E", Mode: "normal", When: "structure", Action: "struct.entries", Label: "Object -> entries"},
			{ID: "struct.group", Key: "G", Mode: "normal", When: "structure", Action: "struct.group", Label: "Group by field"},
			{ID: "struct.cast", Key: "T", Mode: "normal", When: "structure", Action: "struct.cast", Label: "Cast / fromjson"},
			{ID: "struct.add", Key: "a", Mode: "normal", When: "structure", Action: "struct.add", Label: "Add field"},
			{ID: "table.sort", Key: "s", Mode: "normal", When: "!vim", Action: "table.sort", Label: "Sort column"},
			{ID: "recipe.toggle", Key: "space", Mode: "normal", When: "recipe", Action: "recipe.toggle", Label: "Toggle step"},
		},
	}
}

// Facts implements ochazuke.App.
func (w *Workspace) Facts() ochazuke.Facts {
	major := "normal"
	if w.prompt != promptNone || (w.focus == focusData && w.lens == lensVim) {
		major = "insert"
	}
	return ochazuke.Facts{
		MajorMode:  major,
		MinorModes: []string{"minor.tool.json"},
		Page:       "o-json-v3",
		Flags: map[string]bool{
			"structure": w.focus == focusStructure && w.prompt == promptNone,
			"data":      w.focus == focusData && w.prompt == promptNone,
			"vim":       w.focus == focusData && w.lens == lensVim,
			"recipe":    w.focus == focusData && w.lens == lensRecipe,
			"prompt":    w.prompt != promptNone,
		},
	}
}

// Read implements ochazuke.App (serving both RunStandalone CustomDraw and Wave 4 Bright API rows).
func (w *Workspace) Read(params ochazuke.ReadParams) ochazuke.ReadResult {
	nodes := w.visibleSchema()
	focused := w.focusedSchemaNode()
	focusedID := ""
	if focused != nil {
		focusedID = focused.Path
	}
	rows := make([]ochazuke.Row, 0, len(nodes))
	for _, n := range nodes {
		mark := ""
		if w.selected[n.Path] {
			mark = "● "
		}
		var badges []string
		badges = append(badges, n.TypeSummary())
		if n.PresencePct() < 100 {
			badges = append(badges, fmt.Sprintf("%d%%", n.PresencePct()))
		}
		if n.Embedded != "" {
			badges = append(badges, n.Embedded)
		}
		rows = append(rows, ochazuke.Row{
			ID:       n.Path,
			ParentID: n.ParentPath,
			Kind:     "json_schema",
			Title:    mark + n.Key,
			Badges:   badges,
			Props: map[string]any{
				"path":        n.Path,
				"types":       n.Types,
				"presencePct": n.PresencePct(),
				"present":     n.Present,
				"total":       n.Total,
				"facets":      n.Facets,
			},
		})
	}
	mode := "structure"
	if w.focus == focusData {
		mode = w.lensName()
	}
	status := w.status
	if w.parseErr != "" {
		status = "Parse error: " + w.parseErr
	}
	return ochazuke.ReadResult{
		Rows:       rows,
		FocusedID:  focusedID,
		Total:      len(rows),
		Mode:       mode,
		Status:     status,
		CustomDraw: w.draw,
	}
}

func (w *Workspace) lensName() string {
	switch w.lens {
	case lensTable:
		return "table"
	case lensNested:
		return "nested"
	case lensPretty:
		return "pretty"
	case lensVim:
		return "vim:" + string(w.ed.Mode())
	case lensDiff:
		return "diff"
	case lensRecipe:
		return "recipe"
	default:
		return "data"
	}
}

// Do implements ochazuke.App.
func (w *Workspace) Do(req ochazuke.ActionRequest) ochazuke.ActionResult {
	switch req.Action {
	case "app.quit":
		return ochazuke.ActionResult{Quit: true}
	case "pane.toggle":
		if w.focus == focusStructure {
			w.focus = focusData
		} else {
			w.focus = focusStructure
		}
		return ochazuke.ActionResult{Dirty: true}
	case "pane.left":
		w.focus = focusStructure
		return ochazuke.ActionResult{Dirty: true}
	case "pane.right":
		w.focus = focusData
		return ochazuke.ActionResult{Dirty: true}
	case "lens.table":
		w.lens, w.focus = lensTable, focusData
		w.rebuildTableModel()
		return ochazuke.ActionResult{Dirty: true}
	case "lens.nested":
		w.lens, w.focus = lensNested, focusData
		return ochazuke.ActionResult{Dirty: true}
	case "lens.pretty":
		w.lens, w.focus = lensPretty, focusData
		return ochazuke.ActionResult{Dirty: true}
	case "lens.vim":
		w.lens, w.focus = lensVim, focusData
		w.status = "Raw Vim mode (Esc+Tab or ctrl+w h returns to Structure)"
		return ochazuke.ActionResult{Dirty: true}
	case "lens.diff":
		if w.lens == lensDiff {
			w.lens = lensTable
		} else {
			w.lens, w.focus = lensDiff, focusData
		}
		return ochazuke.ActionResult{Dirty: true}
	case "lens.recipe":
		if w.lens == lensRecipe {
			w.lens = lensTable
		} else {
			w.lens, w.focus = lensRecipe, focusData
		}
		return ochazuke.ActionResult{Dirty: true}

	case "file.save":
		return w.saveFile()

	case "edit.undo":
		if w.pipe.Undo() {
			w.recompute()
			w.status = "Undone pipeline step"
			return ochazuke.ActionResult{Dirty: true}
		}
		w.ed.Press(ochazuke.Key{Name: "u"})
		w.rebuildFromEditor()
		w.status = "Undone text edit"
		return ochazuke.ActionResult{Dirty: true}

	case "edit.redo":
		if w.pipe.Redo() {
			w.recompute()
			w.status = "Redone pipeline step"
			return ochazuke.ActionResult{Dirty: true}
		}
		w.ed.Press(ochazuke.Key{Name: "ctrl+r"})
		w.rebuildFromEditor()
		w.status = "Redone text edit"
		return ochazuke.ActionResult{Dirty: true}

	case "yank.jq":
		w.lastJQ = w.pipe.ToJQ()
		w.status = "jq: " + w.lastJQ
		return ochazuke.ActionResult{Status: w.status}

	case "table.next_nonempty":
		w.focus = focusData
		w.lens = lensTable
		w.jumpNextNonEmptyInColumn(+1)
		return ochazuke.ActionResult{Dirty: true, Status: w.status}

	case "table.prev_nonempty":
		w.focus = focusData
		w.lens = lensTable
		w.jumpNextNonEmptyInColumn(-1)
		return ochazuke.ActionResult{Dirty: true, Status: w.status}

	case "nav.top":
		if w.focus == focusStructure {
			w.schemaIdx = 0
		} else {
			w.tableRow = 0
			w.dataScroll = 0
		}
		return ochazuke.ActionResult{Dirty: true}

	case "nav.bottom":
		if w.lens == lensTable && len(w.tableRows) > 0 {
			w.tableRow = len(w.tableRows) - 1
		}
		return ochazuke.ActionResult{Dirty: true}

	case "nav.down":
		if w.focus == focusStructure {
			nodes := w.visibleSchema()
			if w.schemaIdx < len(nodes)-1 {
				w.schemaIdx++
				w.syncTableColToSchema()
			}
		} else if w.lens == lensRecipe {
			if w.recipeIdx < w.pipe.Len()-1 {
				w.recipeIdx++
			}
		} else if w.lens == lensTable {
			if w.tableRow < len(w.tableRows)-1 {
				w.tableRow++
			}
		} else {
			w.dataScroll++
		}
		return ochazuke.ActionResult{Dirty: true}

	case "nav.up":
		if w.focus == focusStructure {
			if w.schemaIdx > 0 {
				w.schemaIdx--
				w.syncTableColToSchema()
			}
		} else if w.lens == lensRecipe {
			if w.recipeIdx > 0 {
				w.recipeIdx--
			}
		} else if w.lens == lensTable {
			if w.tableRow > 0 {
				w.tableRow--
			}
		} else if w.dataScroll > 0 {
			w.dataScroll--
		}
		return ochazuke.ActionResult{Dirty: true}

	case "nav.left":
		if w.focus == focusStructure {
			if n := w.focusedSchemaNode(); n != nil && len(n.Children) > 0 {
				w.collapsed[n.Path] = true
			}
		} else if w.lens == lensTable {
			if w.tableCol > 0 {
				w.tableCol--
			} else {
				// Border-crossing h -> back to Structure!
				w.focus = focusStructure
			}
		} else {
			w.focus = focusStructure
		}
		return ochazuke.ActionResult{Dirty: true}

	case "nav.right":
		if w.focus == focusStructure {
			if n := w.focusedSchemaNode(); n != nil && len(n.Children) > 0 && w.collapsed[n.Path] {
				delete(w.collapsed, n.Path)
			} else {
				// Border-crossing l -> into Data!
				w.focus = focusData
			}
		} else if w.lens == lensTable {
			if w.tableCol < len(w.tableCols)-1 {
				w.tableCol++
			}
		}
		return ochazuke.ActionResult{Dirty: true}

	case "elem.prev":
		if w.tableRow > 0 {
			w.tableRow--
		}
		return ochazuke.ActionResult{Dirty: true}

	case "elem.next":
		if w.tableRow < len(w.tableRows)-1 {
			w.tableRow++
		}
		return ochazuke.ActionResult{Dirty: true}

	case "struct.select":
		if n := w.focusedSchemaNode(); n != nil && n.Path != "$" {
			if w.selected[n.Path] {
				delete(w.selected, n.Path)
			} else {
				w.selected[n.Path] = true
			}
			w.status = fmt.Sprintf("%d field(s) selected", len(w.selected))
		}
		return ochazuke.ActionResult{Dirty: true}

	case "struct.rename":
		if n := w.focusedSchemaNode(); n != nil && n.Path != "$" {
			if newKey, ok := req.Args["newKey"].(string); ok && newKey != "" {
				w.applyRename(n.Path, newKey)
				return ochazuke.ActionResult{Dirty: true, Status: w.status}
			}
			w.prompt = promptRename
			w.promptTarget = n.Path
			w.promptBuf = ochazuke.NewBuffer(n.Key)
			w.status = "Rename " + n.Path + " → (Enter to apply, Esc to cancel)"
		}
		return ochazuke.ActionResult{Dirty: true}

	case "struct.drop":
		if w.focus == focusData && w.lens == lensRecipe {
			if w.pipe.Delete(w.recipeIdx) {
				w.recompute()
				w.status = "Removed recipe step"
			}
			return ochazuke.ActionResult{Dirty: true}
		}
		paths := w.selectedPathsOrFocused()
		if len(paths) > 0 {
			w.pipe.Push(transform.Step{Kind: transform.StepDrop, Paths: paths})
			clear(w.selected)
			w.recompute()
			w.status = fmt.Sprintf("Dropped %d field(s)", len(paths))
		}
		return ochazuke.ActionResult{Dirty: true}

	case "struct.project":
		paths := w.selectedPathsOrFocused()
		if len(paths) > 0 {
			w.pipe.Push(transform.Step{Kind: transform.StepProject, Paths: paths})
			clear(w.selected)
			w.recompute()
			w.status = fmt.Sprintf("Projected %d field(s)", len(paths))
		}
		return ochazuke.ActionResult{Dirty: true}

	case "struct.wrap":
		paths := w.selectedPathsOrFocused()
		if len(paths) == 0 {
			return ochazuke.ActionResult{}
		}
		if wrapper, ok := req.Args["wrapper"].(string); ok && wrapper != "" {
			w.pipe.Push(transform.Step{Kind: transform.StepWrap, Paths: paths, NewKey: wrapper})
			clear(w.selected)
			w.recompute()
			w.status = fmt.Sprintf("Wrapped %d field(s) into %s", len(paths), wrapper)
			return ochazuke.ActionResult{Dirty: true}
		}
		w.prompt = promptWrap
		w.promptBuf = ochazuke.NewBuffer("group")
		w.status = fmt.Sprintf("Wrap %d selected field(s) into key name:", len(paths))
		return ochazuke.ActionResult{Dirty: true}

	case "struct.unwrap":
		if n := w.focusedSchemaNode(); n != nil && n.Path != "$" {
			w.pipe.Push(transform.Step{Kind: transform.StepUnwrap, Path: n.Path})
			w.recompute()
			w.status = "Hoisted / unwrapped " + n.Path
		}
		return ochazuke.ActionResult{Dirty: true}

	case "struct.move_down":
		if n := w.focusedSchemaNode(); n != nil && n.Path != "$" {
			w.pipe.Push(transform.Step{Kind: transform.StepReorder, Path: n.Path, Key: n.Key, Delta: +1})
			w.recompute()
			w.status = "Moved " + n.Key + " down"
		}
		return ochazuke.ActionResult{Dirty: true}

	case "struct.move_up":
		if n := w.focusedSchemaNode(); n != nil && n.Path != "$" {
			w.pipe.Push(transform.Step{Kind: transform.StepReorder, Path: n.Path, Key: n.Key, Delta: -1})
			w.recompute()
			w.status = "Moved " + n.Key + " up"
		}
		return ochazuke.ActionResult{Dirty: true}

	case "struct.flatten":
		path := "$"
		if n := w.focusedSchemaNode(); n != nil {
			path = n.Path
		}
		w.pipe.Push(transform.Step{Kind: transform.StepFlatten, Path: path})
		w.recompute()
		w.lens = lensTable
		w.status = "Flattened " + path
		return ochazuke.ActionResult{Dirty: true}

	case "struct.key_by":
		if n := w.focusedSchemaNode(); n != nil && n.Key != "$" {
			w.pipe.Push(transform.Step{Kind: transform.StepKeyBy, Path: n.ParentPath, Key: n.Key})
			w.recompute()
			w.status = "Keyed array by " + n.Key
		}
		return ochazuke.ActionResult{Dirty: true}

	case "struct.entries":
		path := "$"
		if n := w.focusedSchemaNode(); n != nil {
			path = n.Path
		}
		w.pipe.Push(transform.Step{Kind: transform.StepEntries, Path: path, Key: "key"})
		w.recompute()
		w.status = "Converted object to entries"
		return ochazuke.ActionResult{Dirty: true}

	case "struct.group":
		if n := w.focusedSchemaNode(); n != nil && n.Key != "$" {
			w.pipe.Push(transform.Step{Kind: transform.StepGroupBy, Path: n.ParentPath, Key: n.Key})
			w.recompute()
			w.status = "Grouped by " + n.Key
		}
		return ochazuke.ActionResult{Dirty: true}

	case "struct.cast":
		if n := w.focusedSchemaNode(); n != nil {
			mode := "fromjson"
			if n.Embedded != "json" {
				mode = "string"
			}
			w.pipe.Push(transform.Step{Kind: transform.StepCast, Path: n.Path, Value: mode})
			w.recompute()
			w.status = fmt.Sprintf("Cast %s → %s", n.Path, mode)
		}
		return ochazuke.ActionResult{Dirty: true}

	case "struct.add":
		if n := w.focusedSchemaNode(); n != nil {
			w.prompt = promptAddField
			w.promptTarget = n.Path
			w.promptBuf = ochazuke.NewBuffer("newField=null")
			w.status = "Add field as key=jsonValue:"
		}
		return ochazuke.ActionResult{Dirty: true}

	case "table.sort":
		col := ""
		if w.focus == focusData && w.tableCol < len(w.tableCols) {
			col = w.tableCols[w.tableCol]
		} else if n := w.focusedSchemaNode(); n != nil {
			col = n.Key
		}
		if col != "" && col != "$" {
			if w.sortCol == col {
				w.sortDesc = !w.sortDesc
			} else {
				w.sortCol, w.sortDesc = col, false
			}
			w.pipe.Push(transform.Step{Kind: transform.StepSort, Key: col, Desc: w.sortDesc})
			w.recompute()
			w.status = fmt.Sprintf("Sorted by %s", col)
		}
		return ochazuke.ActionResult{Dirty: true}

	case "recipe.toggle":
		if w.pipe.Toggle(w.recipeIdx) {
			w.recompute()
			w.status = "Toggled recipe step"
		}
		return ochazuke.ActionResult{Dirty: true}

	case "jump.fuzzy":
		w.prompt = promptFuzzyJump
		w.promptBuf = ochazuke.NewBuffer("")
		w.jumpItems = schema.FlattenVisible(w.tree, nil, "")
		w.jumpCursor = 0
		w.status = "Fuzzy jump to schema path (Enter to jump, Esc to cancel)"
		return ochazuke.ActionResult{Dirty: true}

	case "filter.facet":
		w.openFacetPicker()
		return ochazuke.ActionResult{Dirty: true}

	case "search.open":
		if w.focus == focusStructure {
			w.prompt = promptSchemaSearch
			w.promptBuf = ochazuke.NewBuffer(w.schemaQuery)
			w.status = "FILTER SCHEMA: type substring/fuzzy tokens"
		} else {
			w.prompt = promptRowSearch
			w.promptBuf = ochazuke.NewBuffer("")
			w.status = "FILTER ROWS: type substring to filter records"
		}
		return ochazuke.ActionResult{Dirty: true}
	}
	return ochazuke.ActionResult{}
}

func (w *Workspace) applyRename(path, newKey string) {
	// If no pipeline steps exist and this is a concrete non-wildcard path, try format-preserving structdoc splice!
	if w.pipe.Len() == 0 && !strings.Contains(path, "[]") {
		if jdoc, err := structdoc.ParseJSON(w.ed.Text(), w.jsonl); err == nil {
			if nodes, err := jdoc.Query(path); err == nil && len(nodes) == 1 {
				if splices, err := jdoc.Rename(nodes[0], newKey); err == nil && len(splices) > 0 {
					ochazuke.ApplySplices(w.ed, splices)
					w.rebuildFromEditor()
					w.status = fmt.Sprintf("Renamed %s → %s (format-preserving splice)", path, newKey)
					return
				}
			}
		}
	}
	w.pipe.Push(transform.Step{Kind: transform.StepRename, Path: path, NewKey: newKey})
	w.recompute()
	w.status = fmt.Sprintf("Renamed %s → %s", path, newKey)
}

func (w *Workspace) openFacetPicker() {
	var target *schema.Node
	if w.focus == focusData && w.tableCol < len(w.tableCols) {
		col := w.tableCols[w.tableCol]
		for _, n := range schema.FlattenVisible(w.tree, nil, "") {
			if n.Key == col && len(n.Facets) > 0 {
				target = n
				break
			}
		}
	}
	if target == nil {
		target = w.focusedSchemaNode()
	}
	if target == nil || len(target.Facets) == 0 {
		w.status = "No scalar values on focused node to facet-filter"
		return
	}
	w.prompt = promptFacetPicker
	w.facetPath = target.ParentPath
	w.facetKey = target.Key
	w.facetItems = slices.Clone(target.Facets)
	w.facetCursor = 0
	w.facetSelected = map[string]bool{}
	w.status = fmt.Sprintf("Facet filter %s (space: toggle · Enter: apply · Esc: cancel)", target.Path)
}

func (w *Workspace) syncTableColToSchema() {
	n := w.focusedSchemaNode()
	if n == nil {
		return
	}
	if idx := slices.Index(w.tableCols, n.Key); idx >= 0 {
		w.tableCol = idx
	}
}

func (w *Workspace) selectedPathsOrFocused() []string {
	if len(w.selected) > 0 {
		var out []string
		for _, n := range schema.FlattenVisible(w.tree, nil, "") {
			if w.selected[n.Path] {
				out = append(out, n.Path)
			}
		}
		return out
	}
	if n := w.focusedSchemaNode(); n != nil && n.Path != "$" {
		return []string{n.Path}
	}
	return nil
}

func (w *Workspace) saveFile() ochazuke.ActionResult {
	if w.path == "" {
		w.status = "Scratch buffer: pass a file path to save"
		return ochazuke.ActionResult{Status: w.status}
	}
	out := w.OutputJSON()
	tmp := w.path + ".o-json-tmp"
	if err := os.WriteFile(tmp, []byte(out), 0o644); err != nil {
		w.status = "Save error: " + err.Error()
		return ochazuke.ActionResult{Status: w.status}
	}
	if err := os.Rename(tmp, w.path); err != nil {
		_ = os.Remove(tmp)
		w.status = "Save rename error: " + err.Error()
		return ochazuke.ActionResult{Status: w.status}
	}
	w.status = "Saved " + w.path
	return ochazuke.ActionResult{Status: w.status}
}

// HandleKey handles prompts, faceted picker, fuzzy jumper, and Raw Vim editing.
func (w *Workspace) HandleKey(k ochazuke.TermKey) ochazuke.ActionResult {
	if w.prompt == promptFacetPicker {
		return w.handleFacetKey(k)
	}
	if w.prompt == promptFuzzyJump {
		return w.handleFuzzyKey(k)
	}
	if w.prompt != promptNone {
		return w.handlePromptKey(k)
	}
	if w.focus == focusData && w.lens == lensVim {
		if k.Name == "tab" && string(w.ed.Mode()) == "normal" {
			w.focus = focusStructure
			return ochazuke.ActionResult{Dirty: true}
		}
		out := w.ed.Press(ochazuke.ToModalKey(k))
		w.rebuildFromEditor()
		for _, ev := range out.Events {
			if string(ev.Kind) == "quit" {
				return ochazuke.ActionResult{Quit: true}
			}
			if string(ev.Kind) == "write" {
				return w.saveFile()
			}
			if ev.Text != "" {
				w.status = ev.Text
			}
		}
		return ochazuke.ActionResult{Dirty: true}
	}
	return ochazuke.ActionResult{}
}

func (w *Workspace) handleFacetKey(k ochazuke.TermKey) ochazuke.ActionResult {
	switch k.Name {
	case "esc":
		w.prompt = promptNone
		w.status = "Facet filter cancelled"
	case "j", "down":
		if w.facetCursor < len(w.facetItems)-1 {
			w.facetCursor++
		}
	case "k", "up":
		if w.facetCursor > 0 {
			w.facetCursor--
		}
	case "space":
		if w.facetCursor < len(w.facetItems) {
			v := w.facetItems[w.facetCursor].Value
			if w.facetSelected[v] {
				delete(w.facetSelected, v)
			} else {
				w.facetSelected[v] = true
			}
		}
	case "enter":
		var vals []string
		for _, it := range w.facetItems {
			if w.facetSelected[it.Value] {
				vals = append(vals, it.Value)
			}
		}
		if len(vals) == 0 && w.facetCursor < len(w.facetItems) {
			vals = []string{w.facetItems[w.facetCursor].Value}
		}
		if len(vals) > 0 {
			w.pipe.Push(transform.Step{Kind: transform.StepFilterIn, Path: w.facetPath, Key: w.facetKey, Values: vals})
			w.recompute()
			w.status = fmt.Sprintf("Filtered %s ∈ {%s} (%d rows)", w.facetKey, strings.Join(vals, ","), len(w.tableRows))
		}
		w.prompt = promptNone
	}
	return ochazuke.ActionResult{Dirty: true}
}

func (w *Workspace) handleFuzzyKey(k ochazuke.TermKey) ochazuke.ActionResult {
	switch k.Name {
	case "esc":
		w.prompt = promptNone
		w.status = "Jump cancelled"
	case "down", "ctrl+n":
		if w.jumpCursor < len(w.jumpItems)-1 {
			w.jumpCursor++
		}
	case "up", "ctrl+p":
		if w.jumpCursor > 0 {
			w.jumpCursor--
		}
	case "enter":
		if w.jumpCursor < len(w.jumpItems) {
			target := w.jumpItems[w.jumpCursor]
			w.schemaQuery = ""
			clear(w.collapsed)
			for i, n := range w.visibleSchema() {
				if n.Path == target.Path {
					w.schemaIdx = i
					break
				}
			}
			w.syncTableColToSchema()
			w.status = "Jumped to " + target.Path
		}
		w.prompt = promptNone
	default:
		if !w.promptBuf.HandleReadline(k) && k.Rune != 0 {
			w.promptBuf.TypeRune(k.Rune)
		}
		w.jumpItems = schema.FlattenVisible(w.tree, nil, w.promptBuf.String())
		w.jumpCursor = 0
	}
	return ochazuke.ActionResult{Dirty: true}
}

func (w *Workspace) handlePromptKey(k ochazuke.TermKey) ochazuke.ActionResult {
	switch k.Name {
	case "esc":
		w.prompt = promptNone
		w.status = "Cancelled"
	case "enter":
		val := strings.TrimSpace(w.promptBuf.String())
		switch w.prompt {
		case promptRename:
			if val != "" {
				w.applyRename(w.promptTarget, val)
			}
		case promptWrap:
			if val != "" {
				paths := w.selectedPathsOrFocused()
				w.pipe.Push(transform.Step{Kind: transform.StepWrap, Paths: paths, NewKey: val})
				clear(w.selected)
				w.recompute()
				w.status = fmt.Sprintf("Wrapped %d field(s) into %s", len(paths), val)
			}
		case promptAddField:
			if fk, fv, ok := strings.Cut(val, "="); ok && strings.TrimSpace(fk) != "" {
				w.pipe.Push(transform.Step{Kind: transform.StepAddField, Path: w.promptTarget, Key: strings.TrimSpace(fk), Value: strings.TrimSpace(fv)})
				w.recompute()
				w.status = "Added field " + strings.TrimSpace(fk)
			}
		case promptSchemaSearch:
			w.schemaQuery = val
			w.schemaIdx = 0
			w.status = fmt.Sprintf("Schema filter: %q", val)
		case promptRowSearch:
			if val != "" {
				w.pipe.Push(transform.Step{Kind: transform.StepFilterSearch, Value: val})
				w.recompute()
				w.status = fmt.Sprintf("Filtered rows matching %q (%d rows)", val, len(w.tableRows))
			}
		}
		w.prompt = promptNone
	default:
		if !w.promptBuf.HandleReadline(k) && k.Rune != 0 {
			w.promptBuf.TypeRune(k.Rune)
		}
	}
	return ochazuke.ActionResult{Dirty: true}
}
