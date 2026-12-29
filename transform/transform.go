// Package transform implements pure, undoable, toggleable JSON restructuring and
// filtering pipelines driven directly from the Structure pane, plus jq compilation.
package transform

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/o-json-v3/schema"
)

// StepKind identifies one restructuring or filtering operation in a Pipeline.
type StepKind string

const (
	StepRename       StepKind = "rename"
	StepDrop         StepKind = "drop"
	StepProject      StepKind = "project"
	StepWrap         StepKind = "wrap"
	StepUnwrap       StepKind = "unwrap"
	StepReorder      StepKind = "reorder"
	StepFlatten      StepKind = "flatten"
	StepKeyBy        StepKind = "key_by"
	StepEntries      StepKind = "entries"
	StepGroupBy      StepKind = "group_by"
	StepCast         StepKind = "cast"
	StepAddField     StepKind = "add_field"
	StepSort         StepKind = "sort"
	StepFilterIn     StepKind = "filter_in"
	StepFilterExpr   StepKind = "filter_expr"
	StepFilterSearch StepKind = "filter_search"
)

// Step is one pure, serializable restructuring or filter operation.
type Step struct {
	Kind     StepKind `json:"kind"`
	Path     string   `json:"path,omitempty"`
	Paths    []string `json:"paths,omitempty"`
	Key      string   `json:"key,omitempty"`
	NewKey   string   `json:"newKey,omitempty"`
	Op       string   `json:"op,omitempty"`
	Value    string   `json:"value,omitempty"`
	Values   []string `json:"values,omitempty"`
	Delta    int      `json:"delta,omitempty"`
	Desc     bool     `json:"desc,omitempty"`
	Inner    bool     `json:"inner,omitempty"`
	Disabled bool     `json:"disabled,omitempty"`
}

// Label returns a concise chip/recipe description of s.
func (s Step) Label() string {
	switch s.Kind {
	case StepRename:
		return fmt.Sprintf("rename %s → %s", s.Path, s.NewKey)
	case StepDrop:
		if len(s.Paths) > 1 {
			return fmt.Sprintf("drop %d fields", len(s.Paths))
		}
		return "drop " + cmp.Or(s.Path, firstOf(s.Paths))
	case StepProject:
		return fmt.Sprintf("project (%d)", len(s.Paths))
	case StepWrap:
		return fmt.Sprintf("wrap %d → %s", len(s.Paths), s.NewKey)
	case StepUnwrap:
		return "hoist " + s.Path
	case StepReorder:
		dir := "↓"
		if s.Delta < 0 {
			dir = "↑"
		}
		return fmt.Sprintf("move %s %s", s.Key, dir)
	case StepFlatten:
		return "flatten " + cmp.Or(s.Path, "$")
	case StepKeyBy:
		return "key-by " + s.Key
	case StepEntries:
		return "entries " + cmp.Or(s.Path, "$")
	case StepGroupBy:
		return "group-by " + s.Key
	case StepCast:
		return fmt.Sprintf("cast %s → %s", s.Path, s.Value)
	case StepAddField:
		return fmt.Sprintf("add %s=%s", s.Key, s.Value)
	case StepSort:
		dir := "↑"
		if s.Desc {
			dir = "↓"
		}
		return fmt.Sprintf("sort %s %s", s.Key, dir)
	case StepFilterIn:
		return fmt.Sprintf("%s ∈ {%s}", s.Key, strings.Join(s.Values, ","))
	case StepFilterExpr:
		return fmt.Sprintf("%s %s %s", s.Key, s.Op, s.Value)
	case StepFilterSearch:
		return fmt.Sprintf("/%s/", s.Value)
	default:
		return string(s.Kind)
	}
}

// IsFilter reports whether s is a row-filtering step (shown in the Filter Pill strip).
func (s Step) IsFilter() bool {
	return s.Kind == StepFilterIn || s.Kind == StepFilterExpr || s.Kind == StepFilterSearch
}

// Pipeline manages an undoable, toggleable sequence of Steps.
// Strictly encapsulated: zero exported fields.
type Pipeline struct {
	steps []Step
	redo  []Step
}

// NewPipeline returns an empty Pipeline.
func NewPipeline() *Pipeline { return &Pipeline{} }

// Steps returns a copy of all steps in the pipeline.
func (p *Pipeline) Steps() []Step { return slices.Clone(p.steps) }

// Len returns the number of steps in the pipeline.
func (p *Pipeline) Len() int { return len(p.steps) }

// Push appends a step and clears redo history.
func (p *Pipeline) Push(s Step) {
	p.steps = append(p.steps, s)
	p.redo = p.redo[:0]
}

// Undo pops the last step onto the redo stack.
func (p *Pipeline) Undo() bool {
	if len(p.steps) == 0 {
		return false
	}
	last := p.steps[len(p.steps)-1]
	p.steps = p.steps[:len(p.steps)-1]
	p.redo = append(p.redo, last)
	return true
}

// Redo re-applies the most recently undone step.
func (p *Pipeline) Redo() bool {
	if len(p.redo) == 0 {
		return false
	}
	last := p.redo[len(p.redo)-1]
	p.redo = p.redo[:len(p.redo)-1]
	p.steps = append(p.steps, last)
	return true
}

// Toggle enables or disables step i without deleting it.
func (p *Pipeline) Toggle(i int) bool {
	if i < 0 || i >= len(p.steps) {
		return false
	}
	p.steps[i].Disabled = !p.steps[i].Disabled
	return true
}

// Delete removes step i cleanly without losing later steps.
func (p *Pipeline) Delete(i int) bool {
	if i < 0 || i >= len(p.steps) {
		return false
	}
	p.steps = slices.Delete(p.steps, i, i+1)
	p.redo = p.redo[:0]
	return true
}

// Clear empties all steps.
func (p *Pipeline) Clear() {
	p.steps = p.steps[:0]
	p.redo = p.redo[:0]
}

// Apply evaluates every enabled step over a clone of base and returns the transformed *schema.Value.
func (p *Pipeline) Apply(base *schema.Value) *schema.Value {
	cur := base.Clone()
	for _, s := range p.steps {
		if s.Disabled {
			continue
		}
		cur = applyStep(cur, s)
	}
	return cur
}

// ToJQ compiles all enabled pipeline steps into a copyable jq expression.
func (p *Pipeline) ToJQ() string {
	var parts []string
	for _, s := range p.steps {
		if s.Disabled {
			continue
		}
		if q := stepToJQ(s); q != "" {
			parts = append(parts, q)
		}
	}
	if len(parts) == 0 {
		return "."
	}
	return strings.Join(parts, " | ")
}

func stepToJQ(s Step) string {
	switch s.Kind {
	case StepRename:
		_, k := splitParentAndKey(s.Path)
		return fmt.Sprintf("walk(if type == \"object\" and has(%q) then with_entries(if .key == %q then .key = %q else . end) else . end)", k, k, s.NewKey)
	case StepDrop:
		paths := s.Paths
		if len(paths) == 0 && s.Path != "" {
			paths = []string{s.Path}
		}
		var dels []string
		for _, p := range paths {
			dels = append(dels, jqPath(p))
		}
		return "del(" + strings.Join(dels, ", ") + ")"
	case StepProject:
		var pairs []string
		for _, p := range s.Paths {
			_, k := splitParentAndKey(p)
			pairs = append(pairs, fmt.Sprintf("%q: %s", k, jqPath(p)))
		}
		return fmt.Sprintf("if type == \"array\" then map({%s}) else {%s} end", strings.Join(pairs, ", "), strings.Join(pairs, ", "))
	case StepWrap:
		var inner []string
		var dels []string
		for _, p := range s.Paths {
			_, k := splitParentAndKey(p)
			inner = append(inner, fmt.Sprintf("%q: .[%q]", k, k))
			dels = append(dels, fmt.Sprintf(".[%q]", k))
		}
		return fmt.Sprintf("map(. + {%q: {%s}} | del(%s))", s.NewKey, strings.Join(inner, ", "), strings.Join(dels, ", "))
	case StepUnwrap:
		return fmt.Sprintf("# hoist %s", s.Path)
	case StepKeyBy:
		return fmt.Sprintf("INDEX(.[%q])", s.Key)
	case StepEntries:
		col := cmp.Or(s.Key, "key")
		return fmt.Sprintf("to_entries | map({%q: .key, value: .value})", col)
	case StepGroupBy:
		return fmt.Sprintf("group_by(.[%q])", s.Key)
	case StepSort:
		if s.Desc {
			return fmt.Sprintf("sort_by(.[%q]) | reverse", s.Key)
		}
		return fmt.Sprintf("sort_by(.[%q])", s.Key)
	case StepFilterIn:
		quoted := make([]string, len(s.Values))
		for i, v := range s.Values {
			quoted[i] = strconv.Quote(v)
		}
		return fmt.Sprintf("map(select((.[%q] | tostring) as $v | [%s] | index($v)))", s.Key, strings.Join(quoted, ", "))
	case StepFilterExpr:
		return fmt.Sprintf("map(select(.[%q] %s %q))", s.Key, cmp.Or(s.Op, "=="), s.Value)
	case StepFilterSearch:
		return fmt.Sprintf("map(select(tostring | test(%q; \"i\")))", s.Value)
	case StepCast:
		if s.Value == "fromjson" {
			return fmt.Sprintf("%s |= (if type == \"string\" then fromjson else . end)", jqPath(s.Path))
		}
		return fmt.Sprintf("# cast %s to %s", s.Path, s.Value)
	default:
		return "# " + s.Label()
	}
}

func jqPath(p string) string {
	segs := schema.SplitPath(p)
	if len(segs) == 0 {
		return "."
	}
	var b strings.Builder
	for _, s := range segs {
		if s == "[]" {
			b.WriteString("[]")
		} else {
			fmt.Fprintf(&b, ".[%q]", s)
		}
	}
	return b.String()
}

func applyStep(root *schema.Value, s Step) *schema.Value {
	if root == nil {
		return nil
	}
	switch s.Kind {
	case StepRename:
		parentPath, oldKey := splitParentAndKey(s.Path)
		for _, parent := range resolveTargets(root, parentPath) {
			if parent.Kind == schema.KindObject {
				for i := range parent.Fields {
					if parent.Fields[i].Key == oldKey {
						parent.Fields[i].Key = s.NewKey
					}
				}
			}
		}
		return root

	case StepDrop:
		paths := s.Paths
		if len(paths) == 0 && s.Path != "" {
			paths = []string{s.Path}
		}
		for _, p := range paths {
			parentPath, key := splitParentAndKey(p)
			for _, parent := range resolveTargets(root, parentPath) {
				if parent.Kind == schema.KindObject {
					parent.Fields = slices.DeleteFunc(parent.Fields, func(f schema.Field) bool {
						return f.Key == key
					})
				}
			}
		}
		return root

	case StepProject:
		if len(s.Paths) == 0 {
			return root
		}
		// Group selected leaf keys; if root is an array, project each object element.
		if root.Kind == schema.KindArray {
			out := make([]*schema.Value, len(root.Items))
			for i, it := range root.Items {
				out[i] = projectItem(it, s.Paths)
			}
			return &schema.Value{Kind: schema.KindArray, Items: out}
		}
		return projectItem(root, s.Paths)

	case StepWrap:
		if len(s.Paths) == 0 || s.NewKey == "" {
			return root
		}
		parentPath, _ := splitParentAndKey(s.Paths[0])
		keys := make([]string, 0, len(s.Paths))
		keySet := map[string]bool{}
		for _, p := range s.Paths {
			_, k := splitParentAndKey(p)
			if !keySet[k] {
				keySet[k] = true
				keys = append(keys, k)
			}
		}
		for _, parent := range resolveTargets(root, parentPath) {
			if parent.Kind != schema.KindObject {
				continue
			}
			wrapped := &schema.Value{Kind: schema.KindObject}
			var kept []schema.Field
			insertAt := -1
			for _, f := range parent.Fields {
				if keySet[f.Key] {
					if insertAt < 0 {
						insertAt = len(kept)
					}
					wrapped.Fields = append(wrapped.Fields, f)
				} else {
					kept = append(kept, f)
				}
			}
			if len(wrapped.Fields) > 0 {
				nf := schema.Field{Key: s.NewKey, Value: wrapped}
				kept = slices.Insert(kept, max(0, insertAt), nf)
				parent.Fields = kept
			}
		}
		return root

	case StepUnwrap:
		// Lift focused field or flatten focused sub-object up one level into its parent.
		parentPath, key := splitParentAndKey(s.Path)
		grandPath, parentKey := splitParentAndKey(parentPath)
		// Case 1: focused node itself is an Object -> inline its children into parent!
		inlinedAny := false
		for _, parent := range resolveTargets(root, parentPath) {
			if parent.Kind != schema.KindObject {
				continue
			}
			idx := slices.IndexFunc(parent.Fields, func(f schema.Field) bool { return f.Key == key })
			if idx >= 0 && parent.Fields[idx].Value != nil && parent.Fields[idx].Value.Kind == schema.KindObject {
				sub := parent.Fields[idx].Value.Fields
				before := slices.Clone(parent.Fields[:idx])
				after := slices.Clone(parent.Fields[idx+1:])
				parent.Fields = append(append(before, sub...), after...)
				inlinedAny = true
			}
		}
		if inlinedAny || parentKey == "" || parentKey == "[]" {
			return root
		}
		// Case 2: focused node is a leaf inside a nested object -> hoist that single field up into grandparent!
		for _, grand := range resolveTargets(root, grandPath) {
			if grand.Kind != schema.KindObject {
				continue
			}
			sub := grand.Get(parentKey)
			if sub == nil || sub.Kind != schema.KindObject {
				continue
			}
			idx := slices.IndexFunc(sub.Fields, func(f schema.Field) bool { return f.Key == key })
			if idx < 0 {
				continue
			}
			hoisted := sub.Fields[idx]
			sub.Fields = slices.Delete(sub.Fields, idx, idx+1)
			grand.Fields = append(grand.Fields, hoisted)
		}
		return root

	case StepReorder:
		parentPath, key := splitParentAndKey(s.Path)
		if key == "" {
			key = s.Key
		}
		for _, parent := range resolveTargets(root, parentPath) {
			if parent.Kind != schema.KindObject {
				continue
			}
			i := slices.IndexFunc(parent.Fields, func(f schema.Field) bool { return f.Key == key })
			j := i + s.Delta
			if i >= 0 && j >= 0 && j < len(parent.Fields) {
				parent.Fields[i], parent.Fields[j] = parent.Fields[j], parent.Fields[i]
			}
		}
		return root

	case StepFlatten:
		return flattenArray(root, s.Path, s.Inner)

	case StepKeyBy:
		arr := firstArrayTarget(root, s.Path)
		if arr == nil {
			return root
		}
		obj := &schema.Value{Kind: schema.KindObject}
		for i, it := range arr.Items {
			k := fmt.Sprintf("item_%d", i)
			if v := it.Get(s.Key); v != nil && !v.IsEmpty() {
				k = v.ScalarString()
			}
			obj.Fields = append(obj.Fields, schema.Field{Key: k, Value: it})
		}
		if arr == root {
			return obj
		}
		*arr = *obj
		return root

	case StepEntries:
		targets := resolveTargets(root, s.Path)
		keyCol := cmp.Or(s.Key, "key")
		for _, t := range targets {
			if t.Kind != schema.KindObject {
				continue
			}
			arr := &schema.Value{Kind: schema.KindArray}
			for _, f := range t.Fields {
				row := &schema.Value{
					Kind: schema.KindObject,
					Fields: []schema.Field{
						{Key: keyCol, Value: &schema.Value{Kind: schema.KindString, Str: f.Key}},
						{Key: "value", Value: f.Value},
					},
				}
				arr.Items = append(arr.Items, row)
			}
			*t = *arr
		}
		return root

	case StepGroupBy:
		arr := firstArrayTarget(root, s.Path)
		if arr == nil {
			return root
		}
		order := []string{}
		buckets := map[string][]*schema.Value{}
		for _, it := range arr.Items {
			k := "[null]"
			if v := it.Get(s.Key); v != nil && !v.IsEmpty() {
				k = v.ScalarString()
			}
			if _, seen := buckets[k]; !seen {
				order = append(order, k)
			}
			buckets[k] = append(buckets[k], it)
		}
		grouped := &schema.Value{Kind: schema.KindArray}
		for _, k := range order {
			grouped.Items = append(grouped.Items, &schema.Value{
				Kind: schema.KindObject,
				Fields: []schema.Field{
					{Key: s.Key, Value: &schema.Value{Kind: schema.KindString, Str: k}},
					{Key: "count", Value: &schema.Value{Kind: schema.KindNumber, Num: strconv.Itoa(len(buckets[k]))}},
					{Key: "items", Value: &schema.Value{Kind: schema.KindArray, Items: buckets[k]}},
				},
			})
		}
		if arr == root {
			return grouped
		}
		*arr = *grouped
		return root

	case StepCast:
		for _, v := range schema.ResolvePath(root, s.Path) {
			castValue(v, s.Value)
		}
		return root

	case StepAddField:
		val, _, err := schema.Parse(s.Value, false)
		if err != nil {
			val = &schema.Value{Kind: schema.KindString, Str: s.Value}
		}
		for _, parent := range resolveTargets(root, s.Path) {
			if parent.Kind == schema.KindObject {
				parent.Fields = append(parent.Fields, schema.Field{Key: s.Key, Value: val.Clone()})
			} else if parent.Kind == schema.KindArray {
				for _, it := range parent.Items {
					if it.Kind == schema.KindObject {
						it.Fields = append(it.Fields, schema.Field{Key: s.Key, Value: val.Clone()})
					}
				}
			}
		}
		return root

	case StepSort:
		arr := firstArrayTarget(root, s.Path)
		if arr == nil {
			return root
		}
		slices.SortStableFunc(arr.Items, func(a, b *schema.Value) int {
			va, vb := a.Get(s.Key), b.Get(s.Key)
			c := compareValues(va, vb)
			if s.Desc {
				return -c
			}
			return c
		})
		return root

	case StepFilterIn:
		arr := firstArrayTarget(root, s.Path)
		if arr == nil {
			return root
		}
		allowed := map[string]bool{}
		for _, v := range s.Values {
			allowed[v] = true
		}
		var kept []*schema.Value
		for _, it := range arr.Items {
			val := "[null]"
			if v := it.Get(s.Key); v != nil && v.Kind != schema.KindNull {
				val = v.ScalarString()
			}
			if allowed[val] {
				kept = append(kept, it)
			}
		}
		arr.Items = kept
		return root

	case StepFilterExpr:
		arr := firstArrayTarget(root, s.Path)
		if arr == nil {
			return root
		}
		var kept []*schema.Value
		for _, it := range arr.Items {
			if matchExpr(it.Get(s.Key), s.Op, s.Value) {
				kept = append(kept, it)
			}
		}
		arr.Items = kept
		return root

	case StepFilterSearch:
		arr := firstArrayTarget(root, s.Path)
		if arr == nil {
			return root
		}
		q := strings.ToLower(strings.TrimSpace(s.Value))
		if q == "" {
			return root
		}
		var kept []*schema.Value
		for _, it := range arr.Items {
			if strings.Contains(strings.ToLower(it.MarshalCompact()), q) {
				kept = append(kept, it)
			}
		}
		arr.Items = kept
		return root
	}
	return root
}

func projectItem(v *schema.Value, paths []string) *schema.Value {
	if v == nil || v.Kind != schema.KindObject {
		return v
	}
	out := &schema.Value{Kind: schema.KindObject}
	for _, p := range paths {
		rel := strings.TrimPrefix(p, "[].")
		_, leaf := splitParentAndKey(rel)
		matches := schema.ResolvePath(v, rel)
		if len(matches) == 1 {
			out.Fields = append(out.Fields, schema.Field{Key: leaf, Value: matches[0].Clone()})
		} else if len(matches) > 1 {
			out.Fields = append(out.Fields, schema.Field{Key: leaf, Value: &schema.Value{Kind: schema.KindArray, Items: matches}})
		}
	}
	return out
}

func flattenArray(root *schema.Value, arrayPath string, inner bool) *schema.Value {
	// Relational flatten: expand nested array field on each parent object row.
	if root.Kind == schema.KindObject {
		if arr := firstArrayTarget(root, arrayPath); arr != nil && arr != root {
			return flattenObjectWithArray(root, arrayPath, inner)
		}
		return root
	}
	if root.Kind != schema.KindArray {
		return root
	}
	_, childKey := splitParentAndKey(arrayPath)
	if childKey == "" || childKey == "[]" {
		return root
	}
	out := &schema.Value{Kind: schema.KindArray}
	for _, row := range root.Items {
		if row.Kind != schema.KindObject {
			out.Items = append(out.Items, row)
			continue
		}
		sub := row.Get(childKey)
		if sub == nil || sub.Kind != schema.KindArray || len(sub.Items) == 0 {
			if !inner {
				out.Items = append(out.Items, row.Clone())
			}
			continue
		}
		for _, child := range sub.Items {
			merged := &schema.Value{Kind: schema.KindObject}
			for _, f := range row.Fields {
				if f.Key != childKey {
					merged.Fields = append(merged.Fields, schema.Field{Key: f.Key, Value: f.Value.Clone()})
				}
			}
			if child.Kind == schema.KindObject {
				for _, cf := range child.Fields {
					merged.Fields = append(merged.Fields, schema.Field{Key: childKey + "." + cf.Key, Value: cf.Value.Clone()})
				}
			} else {
				merged.Fields = append(merged.Fields, schema.Field{Key: childKey, Value: child.Clone()})
			}
			out.Items = append(out.Items, merged)
		}
	}
	return out
}

func flattenObjectWithArray(root *schema.Value, arrayPath string, inner bool) *schema.Value {
	_, key := splitParentAndKey(arrayPath)
	sub := root.Get(key)
	if sub == nil || sub.Kind != schema.KindArray {
		return root
	}
	out := &schema.Value{Kind: schema.KindArray}
	for _, it := range sub.Items {
		merged := &schema.Value{Kind: schema.KindObject}
		for _, f := range root.Fields {
			if f.Key != key && f.Value.Kind != schema.KindArray && f.Value.Kind != schema.KindObject {
				merged.Fields = append(merged.Fields, schema.Field{Key: f.Key, Value: f.Value.Clone()})
			}
		}
		if it.Kind == schema.KindObject {
			for _, cf := range it.Fields {
				merged.Fields = append(merged.Fields, schema.Field{Key: cf.Key, Value: cf.Value.Clone()})
			}
		} else {
			merged.Fields = append(merged.Fields, schema.Field{Key: key, Value: it.Clone()})
		}
		out.Items = append(out.Items, merged)
	}
	if len(out.Items) == 0 && !inner {
		out.Items = append(out.Items, root.Clone())
	}
	return out
}

func castValue(v *schema.Value, mode string) {
	if v == nil {
		return
	}
	switch mode {
	case "fromjson":
		if v.Kind == schema.KindString {
			if parsed, _, err := schema.Parse(v.Str, false); err == nil {
				*v = *parsed
			}
		}
	case "string":
		if v.Kind != schema.KindString {
			*v = schema.Value{Kind: schema.KindString, Str: v.MarshalCompact()}
		}
	case "number":
		s := strings.TrimSpace(v.ScalarString())
		if _, err := strconv.ParseFloat(s, 64); err == nil {
			*v = schema.Value{Kind: schema.KindNumber, Num: s}
		}
	case "bool":
		switch strings.ToLower(strings.TrimSpace(v.ScalarString())) {
		case "true", "1", "yes":
			*v = schema.Value{Kind: schema.KindBool, Bool: true}
		case "false", "0", "no":
			*v = schema.Value{Kind: schema.KindBool, Bool: false}
		}
	}
}

func compareValues(a, b *schema.Value) int {
	sa, sb := "", ""
	if a != nil {
		sa = a.ScalarString()
	}
	if b != nil {
		sb = b.ScalarString()
	}
	fa, ea := strconv.ParseFloat(sa, 64)
	fb, eb := strconv.ParseFloat(sb, 64)
	if ea == nil && eb == nil {
		return cmp.Compare(fa, fb)
	}
	return cmp.Compare(strings.ToLower(sa), strings.ToLower(sb))
}

func matchExpr(v *schema.Value, op, want string) bool {
	got := ""
	if v != nil && v.Kind != schema.KindNull {
		got = v.ScalarString()
	}
	switch op {
	case "==", "=":
		return strings.EqualFold(got, want)
	case "!=":
		return !strings.EqualFold(got, want)
	case ">":
		return compareValues(v, &schema.Value{Kind: schema.KindNumber, Num: want}) > 0
	case "<":
		return compareValues(v, &schema.Value{Kind: schema.KindNumber, Num: want}) < 0
	case "~", "regex":
		re, err := regexp.Compile("(?i)" + want)
		return err == nil && re.MatchString(got)
	default:
		return strings.Contains(strings.ToLower(got), strings.ToLower(want))
	}
}

func resolveTargets(root *schema.Value, path string) []*schema.Value {
	if path == "" || path == "$" {
		return []*schema.Value{root}
	}
	if path == "[]" && root.Kind == schema.KindArray {
		return root.Items
	}
	return schema.ResolvePath(root, path)
}

func firstArrayTarget(root *schema.Value, path string) *schema.Value {
	if path == "" || path == "$" || path == "[]" {
		if root.Kind == schema.KindArray {
			return root
		}
		// Pick first top-level array field if root is an object wrapper (e.g. {"orders": [...]})
		if root.Kind == schema.KindObject {
			for _, f := range root.Fields {
				if f.Value != nil && f.Value.Kind == schema.KindArray {
					return f.Value
				}
			}
		}
		return nil
	}
	// Strip trailing [].field if path points inside an array
	clean := path
	if idx := strings.LastIndex(clean, "[]"); idx >= 0 {
		clean = clean[:idx]
	}
	if clean == "" {
		if root.Kind == schema.KindArray {
			return root
		}
		return nil
	}
	for _, t := range schema.ResolvePath(root, clean) {
		if t.Kind == schema.KindArray {
			return t
		}
	}
	return nil
}

func splitParentAndKey(path string) (parent, key string) {
	segs := schema.SplitPath(path)
	if len(segs) == 0 {
		return "$", ""
	}
	key = segs[len(segs)-1]
	if len(segs) == 1 {
		return "$", key
	}
	var b strings.Builder
	for i, seg := range segs[:len(segs)-1] {
		if seg == "[]" {
			b.WriteString("[]")
		} else {
			if i > 0 {
				b.WriteByte('.')
			}
			b.WriteString(seg)
		}
	}
	return b.String(), key
}

func firstOf(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	return xs[0]
}

var _ = json.Marshal
