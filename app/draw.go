package app

import (
	"fmt"
	"strings"

	"ofam.dev/o-json-v3/schema"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/screen"
	ochazuke "ofam.dev/ochazuke-v3"
)

func (w *Workspace) draw(s *ochazuke.Screen) {
	pal := ochazuke.DefaultPalette()
	sw, sh := s.Size()
	s.BeginFrame(pal.Bg)

	// Row 0: Sticky Breadcrumb + Lens bar
	crumb := "$"
	if n := w.focusedSchemaNode(); n != nil {
		crumb = n.Path
	}
	if w.lens == lensTable && len(w.tableRows) > 0 && w.tableCol < len(w.tableCols) {
		crumb = fmt.Sprintf("$ › [%d].%s", w.tableRow, w.tableCols[w.tableCol])
	}
	fillBg(s, 0, 0, sw, 1, pal.Surface)
	x := s.DrawBadge(1, 0, sw, strings.ToUpper(w.lensName()), pal.Bg, pal.Accent, true)
	x = s.DrawTruncated(x+1, 0, max(10, sw-x-42), crumb, pal.Text, pal.Surface, vt.AttrBold)
	lenses := "1:Tbl 2:Tree 3:JSON 4:Vim D:Diff P:Pipe"
	if sw > len(lenses)+x+2 {
		s.DrawText(sw-len(lenses)-1, 0, len(lenses), lenses, pal.Muted, pal.Surface, 0)
	}

	topY := 1
	// Optional Row 1: Filter Pill & Recipe Strip
	if w.pipe.Len() > 0 || w.schemaQuery != "" {
		fillBg(s, 0, 1, sw, 1, pal.SurfaceHi)
		px := 1
		if w.schemaQuery != "" {
			px = s.DrawBadge(px, 1, sw, "SCHEMA:/"+w.schemaQuery+"/", pal.Bg, pal.Cyan, false) + 1
		}
		for _, st := range w.pipe.Steps() {
			bg := pal.Amber
			if st.Disabled {
				bg = pal.Muted
			} else if st.IsFilter() {
				bg = pal.Emerald
			}
			px = s.DrawBadge(px, 1, sw-14, st.Label(), pal.Bg, bg, false) + 1
			if px >= sw-16 {
				break
			}
		}
		cnt := fmt.Sprintf("%d rows", len(w.tableRows))
		s.DrawText(max(px, sw-len(cnt)-1), 1, len(cnt), cnt, pal.TextDim, pal.SurfaceHi, 0)
		topY = 2
	}

	bodyH := max(1, sh-topY-1)
	leftW := max(24, min(38, sw/3))
	rightX := leftW + 1
	rightW := max(10, sw-rightX)

	// Left Pane: Structure
	w.drawStructurePane(s, 0, topY, leftW, bodyH, pal)
	// Divider
	for y := topY; y < topY+bodyH; y++ {
		s.DrawText(leftW, y, 1, "│", pal.Border, pal.Bg, 0)
	}
	// Right Pane: Active Lens
	w.drawDataPane(s, rightX, topY, rightW, bodyH, pal)

	// Overlays (Faceted Value Picker / Fuzzy Schema Jumper)
	if w.prompt == promptFacetPicker {
		w.drawFacetOverlay(s, sw, sh, pal)
	} else if w.prompt == promptFuzzyJump {
		w.drawFuzzyOverlay(s, sw, sh, pal)
	}

	// Bottom status / prompt line
	footY := sh - 1
	fillBg(s, 0, footY, sw, 1, pal.Surface)
	if w.prompt != promptNone && w.prompt != promptFacetPicker && w.prompt != promptFuzzyJump {
		label := w.promptLabel()
		s.DrawTruncated(1, footY, sw-2, label+w.promptBuf.String()+"▏", pal.Focus, pal.Surface, vt.AttrBold)
	} else {
		st := w.status
		if w.parseErr != "" {
			st = "JSON error: " + w.parseErr
		}
		s.DrawTruncated(1, footY, sw-2, st, pal.TextDim, pal.Surface, 0)
	}
}

func (w *Workspace) promptLabel() string {
	switch w.prompt {
	case promptRename:
		return "RENAME → "
	case promptWrap:
		return "WRAP KEY → "
	case promptAddField:
		return "ADD FIELD (k=v) → "
	case promptSchemaSearch:
		return "FILTER SCHEMA: "
	case promptRowSearch:
		return "FILTER ROWS: "
	default:
		return ": "
	}
}

func (w *Workspace) drawStructurePane(s *ochazuke.Screen, x, y, width, height int, pal ochazuke.Palette) {
	hdrFG := pal.TextDim
	if w.focus == focusStructure {
		hdrFG = pal.Focus
	}
	hdr := "STRUCTURE"
	if len(w.selected) > 0 {
		hdr = fmt.Sprintf("STRUCTURE (%d sel)", len(w.selected))
	}
	s.DrawTruncated(x+1, y, width-2, hdr, hdrFG, pal.Bg, vt.AttrBold)

	nodes := w.visibleSchema()
	listH := max(1, height-1)
	start := 0
	if w.schemaIdx >= listH {
		start = w.schemaIdx - listH + 1
	}
	for row := 0; row < listH && start+row < len(nodes); row++ {
		idx := start + row
		n := nodes[idx]
		ry := y + 1 + row
		bg := pal.Bg
		fg := pal.Text
		if idx == w.schemaIdx {
			if w.focus == focusStructure {
				bg, fg = pal.FocusBg, pal.Focus
			} else {
				bg = pal.SurfaceHi
			}
			fillBg(s, x, ry, width, 1, bg)
		}
		sel := "  "
		if w.selected[n.Path] {
			sel = "● "
		}
		indent := strings.Repeat(" ", min(n.Depth*2, 10))
		fold := "· "
		if len(n.Children) > 0 {
			if w.collapsed[n.Path] {
				fold = "▸ "
			} else {
				fold = "▾ "
			}
		}
		tbadge := n.TypeSummary()
		pct := ""
		if n.PresencePct() < 100 {
			pct = fmt.Sprintf(" %d%%", n.PresencePct())
		}
		rightInfo := tbadge + pct
		leftMax := max(6, width-len(rightInfo)-2)
		s.DrawTruncated(x+1, ry, leftMax, sel+indent+fold+n.Key, fg, bg, 0)
		s.DrawTruncated(x+width-len(rightInfo)-1, ry, len(rightInfo), rightInfo, pal.Muted, bg, 0)
	}
}

func (w *Workspace) drawDataPane(s *ochazuke.Screen, x, y, width, height int, pal ochazuke.Palette) {
	switch w.lens {
	case lensTable:
		w.drawTableLens(s, x, y, width, height, pal)
	case lensPretty, lensNested:
		w.drawTextLines(s, x, y, width, height, strings.Split(strings.TrimRight(w.OutputJSON(), "\n"), "\n"), pal)
	case lensVim:
		lines := ochazuke.EditorLines(w.ed, max(1, height-1), 2)
		s.DrawTruncated(x+1, y, width-2, "RAW VIM ("+string(w.ed.Mode())+")", pal.Focus, pal.Bg, vt.AttrBold)
		top := w.ed.Top()
		cur := w.ed.Cursor()
		for i, ln := range lines {
			ry := y + 1 + i
			bg := pal.Bg
			if top+i == cur.Line {
				bg = pal.SurfaceHi
				fillBg(s, x, ry, width, 1, bg)
			}
			s.DrawTruncated(x+1, ry, width-2, fmt.Sprintf("%3d │ %s", top+i+1, ln), pal.Text, bg, 0)
		}
	case lensDiff:
		diffLines := schema.FormatDiff(w.ed.Text(), w.OutputJSON())
		s.DrawTruncated(x+1, y, width-2, "DIFF (BEFORE → AFTER)", pal.Focus, pal.Bg, vt.AttrBold)
		for i := 0; i < height-1 && w.dataScroll+i < len(diffLines); i++ {
			ln := diffLines[w.dataScroll+i]
			fg := pal.TextDim
			if strings.HasPrefix(ln, "+ ") {
				fg = pal.Emerald
			} else if strings.HasPrefix(ln, "- ") {
				fg = pal.Rose
			}
			s.DrawTruncated(x+1, y+1+i, width-2, ln, fg, pal.Bg, 0)
		}
	case lensRecipe:
		w.drawRecipeLens(s, x, y, width, height, pal)
	}
}

func (w *Workspace) drawTableLens(s *ochazuke.Screen, x, y, width, height int, pal ochazuke.Palette) {
	hdrFG := pal.TextDim
	if w.focus == focusData {
		hdrFG = pal.Focus
	}
	if len(w.tableCols) == 0 {
		s.DrawTruncated(x+1, y, width-2, "(no rows)", pal.Muted, pal.Bg, 0)
		return
	}
	// Compute column widths, widening the active column so full content is readable.
	colW := make([]int, len(w.tableCols))
	rem := width - 6
	for i := range w.tableCols {
		colW[i] = max(10, min(18, rem/max(1, len(w.tableCols))))
	}
	if w.tableCol < len(colW) {
		colW[w.tableCol] = min(max(colW[w.tableCol]+10, 22), max(14, width-12))
	}

	// Header row
	cx := x + 1
	s.DrawText(cx, y, 4, "#   ", pal.Muted, pal.Bg, vt.AttrBold)
	cx += 5
	for ci, name := range w.tableCols {
		if cx >= x+width-1 {
			break
		}
		cw := min(colW[ci], x+width-cx-1)
		fg := hdrFG
		if ci == w.tableCol && w.focus == focusData {
			fg = pal.Focus
		}
		s.DrawTruncated(cx, y, cw, name, fg, pal.Bg, vt.AttrBold)
		cx += cw + 1
	}

	listH := max(1, height-1)
	start := 0
	if w.tableRow >= listH {
		start = w.tableRow - listH + 1
	}
	for r := 0; r < listH && start+r < len(w.tableRows); r++ {
		ri := start + r
		ry := y + 1 + r
		rowBG := pal.Bg
		if ri == w.tableRow {
			rowBG = pal.SurfaceHi
			fillBg(s, x, ry, width, 1, rowBG)
		}
		cx = x + 1
		s.DrawText(cx, ry, 4, fmt.Sprintf("%-4d", ri+1), pal.Muted, rowBG, 0)
		cx += 5
		for ci := range w.tableCols {
			if cx >= x+width-1 {
				break
			}
			cw := min(colW[ci], x+width-cx-1)
			v := w.cellValue(ri, ci)
			cellText := "·"
			fg := pal.Muted
			if !v.IsEmpty() {
				cellText = v.Preview(cw)
				fg = pal.Text
			}
			bg := rowBG
			if ri == w.tableRow && ci == w.tableCol && w.focus == focusData {
				bg, fg = pal.FocusBg, pal.Focus
				fillBg(s, cx, ry, cw, 1, bg)
			}
			s.DrawTruncated(cx, ry, cw, cellText, fg, bg, 0)
			cx += cw + 1
		}
	}
}

func (w *Workspace) drawRecipeLens(s *ochazuke.Screen, x, y, width, height int, pal ochazuke.Palette) {
	s.DrawTruncated(x+1, y, width-2, "PIPELINE RECIPE (space: toggle · x: delete · y j: copy jq)", pal.Focus, pal.Bg, vt.AttrBold)
	steps := w.pipe.Steps()
	if len(steps) == 0 {
		s.DrawTruncated(x+1, y+2, width-2, "(no transforms yet — edit from Structure pane)", pal.Muted, pal.Bg, 0)
		return
	}
	for i, st := range steps {
		if i >= height-3 {
			break
		}
		ry := y + 1 + i
		bg, fg := pal.Bg, pal.Text
		if i == w.recipeIdx {
			bg, fg = pal.FocusBg, pal.Focus
			fillBg(s, x, ry, width, 1, bg)
		}
		check := "[✓]"
		if st.Disabled {
			check = "[ ]"
			fg = pal.Muted
		}
		s.DrawTruncated(x+1, ry, width-2, fmt.Sprintf("%s %d. %s", check, i+1, st.Label()), fg, bg, 0)
	}
	s.DrawTruncated(x+1, y+height-1, width-2, "jq: "+w.pipe.ToJQ(), pal.Cyan, pal.Bg, 0)
}

func (w *Workspace) drawTextLines(s *ochazuke.Screen, x, y, width, height int, lines []string, pal ochazuke.Palette) {
	s.DrawTruncated(x+1, y, width-2, strings.ToUpper(w.lensName()), pal.Focus, pal.Bg, vt.AttrBold)
	for i := 0; i < height-1 && w.dataScroll+i < len(lines); i++ {
		s.DrawTruncated(x+1, y+1+i, width-2, lines[w.dataScroll+i], pal.Text, pal.Bg, 0)
	}
}

func (w *Workspace) drawFacetOverlay(s *ochazuke.Screen, sw, sh int, pal ochazuke.Palette) {
	ow, oh := min(54, sw-4), min(max(8, len(w.facetItems)+4), sh-4)
	ox, oy := (sw-ow)/2, (sh-oh)/2
	s.DrawBox(screen.Rect{X: ox, Y: oy, W: ow, H: oh}, pal.Focus, pal.Surface, true)
	s.DrawTruncated(ox+2, oy+1, ow-4, "FACET FILTER: "+w.facetKey+" (space toggle · enter apply)", pal.Focus, pal.Surface, vt.AttrBold)
	for i, it := range w.facetItems {
		if i >= oh-3 {
			break
		}
		ry := oy + 2 + i
		bg, fg := pal.Surface, pal.Text
		if i == w.facetCursor {
			bg, fg = pal.FocusBg, pal.Focus
			fillBg(s, ox+1, ry, ow-2, 1, bg)
		}
		chk := "[ ]"
		if w.facetSelected[it.Value] {
			chk = "[✓]"
		}
		s.DrawTruncated(ox+2, ry, ow-4, fmt.Sprintf("%s %-28s (%d)", chk, it.Value, it.Count), fg, bg, 0)
	}
}

func (w *Workspace) drawFuzzyOverlay(s *ochazuke.Screen, sw, sh int, pal ochazuke.Palette) {
	ow, oh := min(60, sw-4), min(14, sh-4)
	ox, oy := (sw-ow)/2, (sh-oh)/2
	s.DrawBox(screen.Rect{X: ox, Y: oy, W: ow, H: oh}, pal.Focus, pal.Surface, true)
	s.DrawTruncated(ox+2, oy+1, ow-4, "@ JUMP: "+w.promptBuf.String()+"▏", pal.Focus, pal.Surface, vt.AttrBold)
	for i, n := range w.jumpItems {
		if i >= oh-3 {
			break
		}
		ry := oy + 2 + i
		bg, fg := pal.Surface, pal.Text
		if i == w.jumpCursor {
			bg, fg = pal.FocusBg, pal.Focus
			fillBg(s, ox+1, ry, ow-2, 1, bg)
		}
		s.DrawTruncated(ox+2, ry, ow-4, fmt.Sprintf("%-34s %s", n.Path, n.TypeSummary()), fg, bg, 0)
	}
}

func fillBg(s *ochazuke.Screen, x, y, w, h int, bg vt.Color) {
	s.FillRect(screen.Rect{X: x, Y: y, W: w, H: h}, ' ', vt.ColorDefault, bg, 0)
}
