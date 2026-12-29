# ofam.dev/o-json-v3 — API Reference

Generated stripped-down Go API summary for agents (`apidoc`).

## `ofam.dev/o-json-v3/app` (`package app`)

Package app implements the dual-host o-json-v3 workspace on ofam.dev/ochazuke-v3.

### Types
#### `type Workspace`
Workspace is the strictly encapsulated dual-host o-json-v3 application.
```go
type Workspace struct {
	// contains filtered or unexported fields
}
```
- `func New(path, raw string, jsonl bool) *Workspace` — New constructs a Workspace from an optional file path and raw JSON/JSONL text.
- `func (w *Workspace) Do(req ochazuke.ActionRequest) ochazuke.ActionResult` — Do implements ochazuke.App.
- `func (w *Workspace) Facts() ochazuke.Facts` — Facts implements ochazuke.App.
- `func (w *Workspace) HandleKey(k ochazuke.TermKey) ochazuke.ActionResult` — HandleKey handles prompts, faceted picker, fuzzy jumper, and Raw Vim editing.
- `func (w *Workspace) LastJQ() string` — LastJQ returns the last compiled jq expression (from `y j` or pipeline inspection).
- `func (w *Workspace) OutputJSON() string` — OutputJSON returns the current transformed JSON string (ordered, indented).
- `func (w *Workspace) Path() string` — Path returns the workspace's file path (empty for scratch buffers).
- `func (w *Workspace) Read(params ochazuke.ReadParams) ochazuke.ReadResult` — Read implements ochazuke.App (serving both RunStandalone CustomDraw and Wave 4 Bright API rows).
- `func (w *Workspace) Spec() ochazuke.PageSpec` — Spec implements ochazuke.App.
- `func (w *Workspace) TableCursor() (int, int)` — TableCursor returns the active (row, col) cell position in Table view.


## `ofam.dev/o-json-v3/schema` (`package schema`)

Package schema parses ordered JSON/JSONL documents and builds a merged schema tree over all array elements, including presence counts, mixed-type detection, distinct value histo...

### Functions
- `func FormatDiff(before, after string) []string` — FormatDiff builds a compact line-by-line Before -> After diff between two JSON strings.
- `func FuzzyMatch(target, query string) bool` — FuzzyMatch reports whether all space-separated tokens in query appear in target (subsequence or substring).
- `func SplitPath(p string) []string` — SplitPath breaks a schema path like "orders[].items[].sku" into ["orders", "[]", "items", "[]", "sku"].

### Types
#### `type FacetCount`
FacetCount is one distinct scalar value and its occurrence count for faceted filtering.
```go
type FacetCount struct {
	Value	string	`json:"value"`
	Count	int	`json:"count"`
}
```

#### `type Field`
Field is one ordered key/value pair inside an Object Value.
```go
type Field struct {
	Key	string
	Value	*Value
}
```

#### `type Kind`
Kind identifies the JSON value type.
```go
type Kind uint8
```
- `func (k Kind) String() string` — String returns the canonical lowercase JSON type name.

#### `type Node`
Node is one merged node in the left Structure tree.
```go
type Node struct {
	Path		string		`json:"path"`
	ParentPath	string		`json:"parentPath"`
	Key		string		`json:"key"`
	Depth		int		`json:"depth"`
	IsArrayItem	bool		`json:"isArrayItem"`
	Types		[]string	`json:"types"`
	Present		int		`json:"present"`
	Total		int		`json:"total"`
	ArrayItems	int		`json:"arrayItems"`
	Embedded	string		`json:"embedded,omitempty"`
	Facets		[]FacetCount	`json:"facets,omitempty"`
	Children	[]*Node		`json:"children,omitempty"`
	// contains filtered or unexported fields
}
```
- `func Build(root *Value) *Node` — Build constructs the merged schema tree for root.
- `func FlattenVisible(root *Node, collapsed map[string]bool, query string) []*Node` — FlattenVisible returns schema nodes in pre-order respecting collapsed paths and optional query.
- `func (n *Node) PresencePct() int` — PresencePct returns presence percentage (0..100).
- `func (n *Node) TypeSummary() string` — TypeSummary returns a concise type badge (e.g. "string", "array[12]", "mixed(string|number)").

#### `type Value`
Value is an order-preserving JSON value node.
```go
type Value struct {
	Kind	Kind
	Bool	bool
	Num	string
	Str	string
	Items	[]*Value
	Fields	[]Field
}
```
- `func Parse(raw string, lines bool) (*Value, bool, error)` — Parse decodes JSON (or JSONL when lines is true or auto-detected) into an ordered *Value.
- `func ResolvePath(root *Value, schemaPath string) []*Value` — ResolvePath returns all concrete *Value nodes matching schemaPath (supporting `[]` wildcards).
- `func (v *Value) Clone() *Value` — Clone deep-copies v so transforms remain pure and undoable.
- `func (v *Value) Get(key string) *Value` — Get returns the value of key in an Object, or nil.
- `func (v *Value) IsEmpty() bool` — IsEmpty reports whether v is nil, null, or an empty string (used by g j / g k non-empty jumping).
- `func (v *Value) MarshalCompact() string` — MarshalCompact encodes v as single-line JSON preserving key order.
- `func (v *Value) MarshalIndent(indent string) string` — MarshalIndent encodes v preserving exact object key order.
- `func (v *Value) Preview(maxLen int) string` — Preview returns a short single-line summary for table cells and outlines.
- `func (v *Value) ScalarString() string` — ScalarString returns a concise human-readable scalar representation (empty for null/containers).


## `ofam.dev/o-json-v3/transform` (`package transform`)

Package transform implements pure, undoable, toggleable JSON restructuring and filtering pipelines driven directly from the Structure pane, plus jq compilation.

### Types
#### `type Pipeline`
Pipeline manages an undoable, toggleable sequence of Steps. Strictly encapsulated: zero exported fields.
```go
type Pipeline struct {
	// contains filtered or unexported fields
}
```
- `func NewPipeline() *Pipeline` — NewPipeline returns an empty Pipeline.
- `func (p *Pipeline) Apply(base *schema.Value) *schema.Value` — Apply evaluates every enabled step over a clone of base and returns the transformed *schema.Value.
- `func (p *Pipeline) Clear()` — Clear empties all steps.
- `func (p *Pipeline) Delete(i int) bool` — Delete removes step i cleanly without losing later steps.
- `func (p *Pipeline) Len() int` — Len returns the number of steps in the pipeline.
- `func (p *Pipeline) Push(s Step)` — Push appends a step and clears redo history.
- `func (p *Pipeline) Redo() bool` — Redo re-applies the most recently undone step.
- `func (p *Pipeline) Steps() []Step` — Steps returns a copy of all steps in the pipeline.
- `func (p *Pipeline) ToJQ() string` — ToJQ compiles all enabled pipeline steps into a copyable jq expression.
- `func (p *Pipeline) Toggle(i int) bool` — Toggle enables or disables step i without deleting it.
- `func (p *Pipeline) Undo() bool` — Undo pops the last step onto the redo stack.

#### `type Step`
Step is one pure, serializable restructuring or filter operation.
```go
type Step struct {
	Kind		StepKind	`json:"kind"`
	Path		string		`json:"path,omitempty"`
	Paths		[]string	`json:"paths,omitempty"`
	Key		string		`json:"key,omitempty"`
	NewKey		string		`json:"newKey,omitempty"`
	Op		string		`json:"op,omitempty"`
	Value		string		`json:"value,omitempty"`
	Values		[]string	`json:"values,omitempty"`
	Delta		int		`json:"delta,omitempty"`
	Desc		bool		`json:"desc,omitempty"`
	Inner		bool		`json:"inner,omitempty"`
	Disabled	bool		`json:"disabled,omitempty"`
}
```
- `func (s Step) IsFilter() bool` — IsFilter reports whether s is a row-filtering step (shown in the Filter Pill strip).
- `func (s Step) Label() string` — Label returns a concise chip/recipe description of s.

#### `type StepKind`
StepKind identifies one restructuring or filtering operation in a Pipeline.
```go
type StepKind string
```

