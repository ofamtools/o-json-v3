// Package schema parses ordered JSON/JSONL documents and builds a merged schema tree
// over all array elements, including presence counts, mixed-type detection, distinct
// value histograms (for faceted filtering), and fuzzy path matching.
package schema

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Kind identifies the JSON value type.
type Kind uint8

const (
	KindNull Kind = iota
	KindBool
	KindNumber
	KindString
	KindArray
	KindObject
)

// String returns the canonical lowercase JSON type name.
func (k Kind) String() string {
	switch k {
	case KindNull:
		return "null"
	case KindBool:
		return "bool"
	case KindNumber:
		return "number"
	case KindString:
		return "string"
	case KindArray:
		return "array"
	case KindObject:
		return "object"
	default:
		return "unknown"
	}
}

// Field is one ordered key/value pair inside an Object Value.
type Field struct {
	Key   string
	Value *Value
}

// Value is an order-preserving JSON value node.
type Value struct {
	Kind   Kind
	Bool   bool
	Num    string // exact JSON number literal
	Str    string
	Items  []*Value
	Fields []Field
}

// Clone deep-copies v so transforms remain pure and undoable.
func (v *Value) Clone() *Value {
	if v == nil {
		return nil
	}
	cp := &Value{Kind: v.Kind, Bool: v.Bool, Num: v.Num, Str: v.Str}
	if len(v.Items) > 0 {
		cp.Items = make([]*Value, len(v.Items))
		for i, it := range v.Items {
			cp.Items[i] = it.Clone()
		}
	}
	if len(v.Fields) > 0 {
		cp.Fields = make([]Field, len(v.Fields))
		for i, f := range v.Fields {
			cp.Fields[i] = Field{Key: f.Key, Value: f.Value.Clone()}
		}
	}
	return cp
}

// Get returns the value of key in an Object, or nil.
func (v *Value) Get(key string) *Value {
	if v == nil || v.Kind != KindObject {
		return nil
	}
	for _, f := range v.Fields {
		if f.Key == key {
			return f.Value
		}
	}
	return nil
}

// ScalarString returns a concise human-readable scalar representation (empty for null/containers).
func (v *Value) ScalarString() string {
	if v == nil {
		return ""
	}
	switch v.Kind {
	case KindNull:
		return ""
	case KindBool:
		if v.Bool {
			return "true"
		}
		return "false"
	case KindNumber:
		return v.Num
	case KindString:
		return v.Str
	default:
		return ""
	}
}

// IsEmpty reports whether v is nil, null, or an empty string (used by g j / g k non-empty jumping).
func (v *Value) IsEmpty() bool {
	if v == nil || v.Kind == KindNull {
		return true
	}
	if v.Kind == KindString && strings.TrimSpace(v.Str) == "" {
		return true
	}
	return false
}

// Preview returns a short single-line summary for table cells and outlines.
func (v *Value) Preview(maxLen int) string {
	if v == nil || v.Kind == KindNull {
		return "null"
	}
	var s string
	switch v.Kind {
	case KindBool:
		s = v.ScalarString()
	case KindNumber:
		s = v.Num
	case KindString:
		s = v.Str
	case KindArray:
		s = fmt.Sprintf("[%d]", len(v.Items))
	case KindObject:
		s = fmt.Sprintf("{%d}", len(v.Fields))
	}
	if maxLen > 1 && len([]rune(s)) > maxLen {
		r := []rune(s)
		return string(r[:maxLen-1]) + "…"
	}
	return s
}

// MarshalIndent encodes v preserving exact object key order.
func (v *Value) MarshalIndent(indent string) string {
	var b strings.Builder
	writeValue(&b, v, indent, 0)
	b.WriteByte('\n')
	return b.String()
}

// MarshalCompact encodes v as single-line JSON preserving key order.
func (v *Value) MarshalCompact() string {
	var b strings.Builder
	writeValue(&b, v, "", 0)
	return b.String()
}

func writeValue(b *strings.Builder, v *Value, indent string, depth int) {
	if v == nil || v.Kind == KindNull {
		b.WriteString("null")
		return
	}
	switch v.Kind {
	case KindBool:
		if v.Bool {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case KindNumber:
		b.WriteString(v.Num)
	case KindString:
		raw, _ := json.Marshal(v.Str)
		b.Write(raw)
	case KindArray:
		if len(v.Items) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, it := range v.Items {
			if i > 0 {
				b.WriteByte(',')
			}
			if indent != "" {
				b.WriteByte('\n')
				b.WriteString(strings.Repeat(indent, depth+1))
			}
			writeValue(b, it, indent, depth+1)
		}
		if indent != "" {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat(indent, depth))
		}
		b.WriteByte(']')
	case KindObject:
		if len(v.Fields) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, f := range v.Fields {
			if i > 0 {
				b.WriteByte(',')
			}
			if indent != "" {
				b.WriteByte('\n')
				b.WriteString(strings.Repeat(indent, depth+1))
			}
			kraw, _ := json.Marshal(f.Key)
			b.Write(kraw)
			if indent != "" {
				b.WriteString(": ")
			} else {
				b.WriteByte(':')
			}
			writeValue(b, f.Value, indent, depth+1)
		}
		if indent != "" {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat(indent, depth))
		}
		b.WriteByte('}')
	}
}

// Parse decodes JSON (or JSONL when lines is true or auto-detected) into an ordered *Value.
func Parse(raw string, lines bool) (*Value, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return &Value{Kind: KindObject}, false, nil
	}
	if !lines {
		dec := json.NewDecoder(strings.NewReader(trimmed))
		dec.UseNumber()
		val, err := decodeOne(dec)
		if err == nil {
			// Check if there is a second JSON value (auto-detect JSONL)
			var extra json.Token
			extra, err2 := dec.Token()
			if err2 == io.EOF {
				return val, false, nil
			}
			if err2 == nil && extra != nil {
				lines = true
			}
		} else {
			// Try JSONL fallback if multiple lines
			if strings.Contains(trimmed, "\n") {
				lines = true
			} else {
				return nil, false, err
			}
		}
	}
	// JSONL mode: parse each non-empty line into an array root
	var items []*Value
	for _, ln := range strings.Split(trimmed, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(ln))
		dec.UseNumber()
		val, err := decodeOne(dec)
		if err != nil {
			return nil, true, err
		}
		items = append(items, val)
	}
	return &Value{Kind: KindArray, Items: items}, true, nil
}

func decodeOne(dec *json.Decoder) (*Value, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	return decodeToken(dec, tok)
}

func decodeToken(dec *json.Decoder, tok json.Token) (*Value, error) {
	switch t := tok.(type) {
	case nil:
		return &Value{Kind: KindNull}, nil
	case bool:
		return &Value{Kind: KindBool, Bool: t}, nil
	case json.Number:
		return &Value{Kind: KindNumber, Num: t.String()}, nil
	case string:
		return &Value{Kind: KindString, Str: t}, nil
	case json.Delim:
		switch t {
		case '[':
			var items []*Value
			for dec.More() {
				it, err := decodeOne(dec)
				if err != nil {
					return nil, err
				}
				items = append(items, it)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return &Value{Kind: KindArray, Items: items}, nil
		case '{':
			var fields []Field
			idxByKey := map[string]int{}
			for dec.More() {
				ktok, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, ok := ktok.(string)
				if !ok {
					return nil, fmt.Errorf("expected object key, got %T", ktok)
				}
				val, err := decodeOne(dec)
				if err != nil {
					return nil, err
				}
				if i, dup := idxByKey[k]; dup {
					fields[i].Value = val
				} else {
					idxByKey[k] = len(fields)
					fields = append(fields, Field{Key: k, Value: val})
				}
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return &Value{Kind: KindObject, Fields: fields}, nil
		}
	}
	return nil, fmt.Errorf("unexpected token %v", tok)
}

// FacetCount is one distinct scalar value and its occurrence count for faceted filtering.
type FacetCount struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Node is one merged node in the left Structure tree.
type Node struct {
	Path        string       `json:"path"` // e.g. "$", "orders[]", "orders[].status"
	ParentPath  string       `json:"parentPath"`
	Key         string       `json:"key"`
	Depth       int          `json:"depth"`
	IsArrayItem bool         `json:"isArrayItem"` // true when this node represents array elements ("[]")
	Types       []string     `json:"types"`
	Present     int          `json:"present"`
	Total       int          `json:"total"`
	ArrayItems  int          `json:"arrayItems"`
	Embedded    string       `json:"embedded,omitempty"` // "json" when string values hold JSON
	Facets      []FacetCount `json:"facets,omitempty"`
	Children    []*Node      `json:"children,omitempty"`
	childIndex  map[string]int
	typeSeen    map[string]bool
	facetCounts map[string]int
}

// TypeSummary returns a concise type badge (e.g. "string", "array[12]", "mixed(string|number)").
func (n *Node) TypeSummary() string {
	if len(n.Types) == 0 {
		return "empty"
	}
	if len(n.Types) == 1 {
		if n.Types[0] == "array" {
			return fmt.Sprintf("array[%d]", n.ArrayItems)
		}
		return n.Types[0]
	}
	return "mixed(" + strings.Join(n.Types, "|") + ")"
}

// PresencePct returns presence percentage (0..100).
func (n *Node) PresencePct() int {
	if n.Total <= 0 {
		return 100
	}
	return (n.Present * 100) / n.Total
}

// Build constructs the merged schema tree for root.
func Build(root *Value) *Node {
	r := newNode("$", "", "$", 0, false)
	r.observe(root, 1)
	r.finalize(1)
	return r
}

func newNode(path, parent, key string, depth int, arrItem bool) *Node {
	return &Node{
		Path:        path,
		ParentPath:  parent,
		Key:         key,
		Depth:       depth,
		IsArrayItem: arrItem,
		childIndex:  map[string]int{},
		typeSeen:    map[string]bool{},
		facetCounts: map[string]int{},
	}
}

func (n *Node) observe(v *Value, parentInstances int) {
	if v == nil {
		return
	}
	n.Present++
	tname := v.Kind.String()
	if !n.typeSeen[tname] {
		n.typeSeen[tname] = true
		n.Types = append(n.Types, tname)
	}
	switch v.Kind {
	case KindNull:
		n.facetCounts["[null]"]++
	case KindBool, KindNumber:
		n.facetCounts[v.ScalarString()]++
	case KindString:
		s := v.Str
		if len(s) <= 80 {
			n.facetCounts[s]++
		}
		if n.Embedded == "" && looksLikeJSON(s) {
			n.Embedded = "json"
		}
	case KindArray:
		n.ArrayItems += len(v.Items)
		for _, it := range v.Items {
			if it.Kind == KindObject {
				for _, f := range it.Fields {
					ch := n.child(f.Key, true)
					ch.observe(f.Value, len(v.Items))
				}
			} else if it.Kind == KindArray {
				ch := n.child("[]", true)
				ch.observe(it, len(v.Items))
			} else {
				// Scalar array elements tracked directly on the array node facets
				if it.Kind == KindNull {
					n.facetCounts["[null]"]++
				} else if len(it.ScalarString()) <= 80 {
					n.facetCounts[it.ScalarString()]++
				}
			}
		}
	case KindObject:
		for _, f := range v.Fields {
			ch := n.child(f.Key, false)
			ch.observe(f.Value, parentInstances)
		}
	}
}

func (n *Node) child(key string, viaArray bool) *Node {
	if i, ok := n.childIndex[key]; ok {
		return n.Children[i]
	}
	var p string
	switch {
	case n.Path == "$" && viaArray:
		p = "[]." + formatKey(key)
	case n.Path == "$":
		p = formatKey(key)
	case viaArray:
		p = n.Path + "[]." + formatKey(key)
	default:
		p = n.Path + "." + formatKey(key)
	}
	if key == "[]" {
		p = n.Path + "[]"
	}
	ch := newNode(p, n.Path, key, n.Depth+1, viaArray)
	n.childIndex[key] = len(n.Children)
	n.Children = append(n.Children, ch)
	return ch
}

func formatKey(k string) string {
	if k == "" || strings.ContainsAny(k, ". []\"") {
		return "[" + strconv.Quote(k) + "]"
	}
	return k
}

func (n *Node) finalize(parentTotal int) {
	n.Total = max(parentTotal, n.Present)
	if len(n.facetCounts) > 0 {
		fc := make([]FacetCount, 0, len(n.facetCounts))
		for k, c := range n.facetCounts {
			fc = append(fc, FacetCount{Value: k, Count: c})
		}
		slices.SortFunc(fc, func(a, b FacetCount) int {
			if a.Count != b.Count {
				return cmp.Compare(b.Count, a.Count)
			}
			return cmp.Compare(a.Value, b.Value)
		})
		if len(fc) > 50 {
			fc = fc[:50]
		}
		n.Facets = fc
	}
	childTotal := n.Present
	if n.ArrayItems > 0 {
		childTotal = n.ArrayItems
	}
	for _, ch := range n.Children {
		ch.finalize(childTotal)
	}
}

func looksLikeJSON(s string) bool {
	t := strings.TrimSpace(s)
	if len(t) < 2 {
		return false
	}
	if (t[0] == '{' && t[len(t)-1] == '}') || (t[0] == '[' && t[len(t)-1] == ']') {
		var probe any
		return json.Unmarshal([]byte(t), &probe) == nil
	}
	return false
}

// FlattenVisible returns schema nodes in pre-order respecting collapsed paths and optional query.
func FlattenVisible(root *Node, collapsed map[string]bool, query string) []*Node {
	if root == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		var out []*Node
		var walk func(n *Node)
		walk = func(n *Node) {
			out = append(out, n)
			if collapsed[n.Path] {
				return
			}
			for _, ch := range n.Children {
				walk(ch)
			}
		}
		walk(root)
		return out
	}
	var out []*Node
	var walkFilter func(n *Node) bool
	walkFilter = func(n *Node) bool {
		selfMatch := FuzzyMatch(n.Path, q) || FuzzyMatch(n.Key, q)
		var matchedKids []*Node
		for _, ch := range n.Children {
			before := len(out)
			if walkFilter(ch) {
				matchedKids = append(matchedKids, ch)
			} else {
				out = out[:before]
			}
		}
		if selfMatch || len(matchedKids) > 0 {
			// Ensure parent appears before its matched descendants
			return true
		}
		return false
	}
	// Clean two-pass match map so pre-order is always preserved
	keep := map[string]bool{}
	var mark func(n *Node) bool
	mark = func(n *Node) bool {
		hit := FuzzyMatch(n.Path, q) || FuzzyMatch(n.Key, q)
		for _, ch := range n.Children {
			if mark(ch) {
				hit = true
			}
		}
		if hit {
			keep[n.Path] = true
		}
		return hit
	}
	mark(root)
	var emit func(n *Node)
	emit = func(n *Node) {
		if !keep[n.Path] {
			return
		}
		out = append(out, n)
		for _, ch := range n.Children {
			emit(ch)
		}
	}
	emit(root)
	_ = walkFilter
	return out
}

// FuzzyMatch reports whether all space-separated tokens in query appear in target (subsequence or substring).
func FuzzyMatch(target, query string) bool {
	t := strings.ToLower(target)
	for _, tok := range strings.Fields(strings.ToLower(query)) {
		if strings.Contains(t, tok) {
			continue
		}
		// Subsequence fallback
		ti := 0
		for _, r := range tok {
			idx := strings.IndexRune(t[ti:], r)
			if idx < 0 {
				return false
			}
			ti += idx + len(string(r))
		}
	}
	return true
}

// ResolvePath returns all concrete *Value nodes matching schemaPath (supporting `[]` wildcards).
func ResolvePath(root *Value, schemaPath string) []*Value {
	if root == nil || schemaPath == "" || schemaPath == "$" {
		if root == nil {
			return nil
		}
		return []*Value{root}
	}
	segs := SplitPath(schemaPath)
	cur := []*Value{root}
	for _, seg := range segs {
		var next []*Value
		for _, v := range cur {
			if v == nil {
				continue
			}
			if seg == "[]" {
				if v.Kind == KindArray {
					next = append(next, v.Items...)
				}
				continue
			}
			if v.Kind == KindObject {
				if ch := v.Get(seg); ch != nil {
					next = append(next, ch)
				}
			}
		}
		cur = next
	}
	return cur
}

// SplitPath breaks a schema path like "orders[].items[].sku" into ["orders", "[]", "items", "[]", "sku"].
func SplitPath(p string) []string {
	p = strings.TrimSpace(p)
	if p == "" || p == "$" {
		return nil
	}
	p = strings.TrimPrefix(p, "$.")
	var out []string
	for len(p) > 0 {
		if strings.HasPrefix(p, "[]") {
			out = append(out, "[]")
			p = strings.TrimPrefix(p[2:], ".")
			continue
		}
		if p[0] == '[' && len(p) > 2 && p[1] == '"' {
			if end := strings.Index(p[2:], `"]`); end >= 0 {
				quoted := p[1 : 2+end+1]
				unq, err := strconv.Unquote(quoted)
				if err == nil {
					out = append(out, unq)
				}
				p = strings.TrimPrefix(p[2+end+2:], ".")
				continue
			}
		}
		dot := strings.IndexAny(p, ".[")
		if dot < 0 {
			out = append(out, p)
			break
		}
		if dot > 0 {
			out = append(out, p[:dot])
		}
		if p[dot] == '.' {
			p = p[dot+1:]
		} else {
			p = p[dot:]
		}
	}
	return out
}

// FormatDiff builds a compact line-by-line Before -> After diff between two JSON strings.
func FormatDiff(before, after string) []string {
	bl := strings.Split(strings.TrimRight(before, "\n"), "\n")
	al := strings.Split(strings.TrimRight(after, "\n"), "\n")
	var out []string
	maxN := max(len(bl), len(al))
	for i := 0; i < maxN; i++ {
		var b, a string
		if i < len(bl) {
			b = bl[i]
		}
		if i < len(al) {
			a = al[i]
		}
		if b == a {
			out = append(out, "  "+a)
		} else {
			if i < len(bl) {
				out = append(out, "- "+b)
			}
			if i < len(al) {
				out = append(out, "+ "+a)
			}
		}
	}
	if len(out) == 0 {
		return []string{"(no changes)"}
	}
	return out
}

var _ = bytes.NewBuffer
