package mdview

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark/v2/ast"
	east "github.com/yuin/goldmark/v2/extension/ast"

	"github.com/umputun/revdiff/app/ui/style"
)

// minColumn is the width below which a table column is not shrunk to fit the pane.
const minColumn = 4

// tableRow is a table row before layout. The delimiter row has no cells.
type tableRow struct {
	lead  Line // the quote bars or indentation in front of the table
	cells []string
	align []east.Alignment
}

func (s *side) table(t *east.Table) {
	for part := range t.Children() {
		if head, ok := part.(*east.TableHeader); ok {
			s.tableRow(head, textStyle{bold: true, fg: s.req.Palette.Normal})
			if line := s.lineAt(head.Pos()); line+1 < len(s.starts) {
				raw := string(s.src[s.starts[line+1]:s.end(line+1)])
				s.addRow(line+1, raw[:len(raw)-len(strings.TrimLeft(raw, "> \t"))], &tableRow{})
			}
			continue
		}
		for row := range part.Children() {
			s.tableRow(row, textStyle{fg: s.req.Palette.Normal})
		}
	}
}

func (s *side) tableRow(n ast.Node, st textStyle) {
	row := &tableRow{}
	for c := range n.Children() {
		s.cell = &strings.Builder{}
		s.inlines(c, st)
		row.cells = append(row.cells, s.cell.String())
		s.cell = nil
		align := east.AlignNone
		if tc, ok := c.(*east.TableCell); ok {
			align = tc.Alignment
		}
		row.align = append(row.align, align)
	}
	line := s.lineAt(n.Pos())
	s.addRow(line, string(s.src[s.starts[line]:n.Pos()]), row)
}

func (s *side) addRow(line int, lead string, row *tableRow) {
	idx := s.idx[line]
	if idx < 0 {
		return
	}
	text, width, hang := s.lead(lead, "")
	row.lead = Line{Rows: []string{text}, Lead: width, Hang: hang}
	s.rows[idx] = row
}

// layoutTables draws each run of adjacent table rows with shared column widths, so the removed and added rows of a diff line up.
func (r *renderer) layoutTables() {
	for i := 0; i < len(r.rows); i++ {
		end := i
		for end < len(r.rows) && r.rows[end] != nil {
			end++
		}
		if end == i {
			continue
		}
		widths, first := r.columnWidths(r.rows[i:end]), i
		for ; i < end; i++ {
			r.out[i] = Line{Rows: r.drawRow(r.rows[i], widths), Hang: r.rows[i].lead.Hang}
		}
		if r.req.Wrap {
			lead := textStyle{fg: r.req.Palette.Muted}
			r.out[first].Above = lead.apply(r.out[first].Hang) + r.border(widths, "┌┬┐")
			r.out[end-1].Below = lead.apply(r.out[end-1].Hang) + r.border(widths, "└┴┘")
		}
	}
}

func (r *renderer) columnWidths(rows []*tableRow) []int {
	var widths []int
	lead := 0
	for _, row := range rows {
		lead = max(lead, row.lead.Lead)
		for c, cell := range row.cells {
			if c == len(widths) {
				widths = append(widths, 1)
			}
			widths[c] = max(widths[c], ansi.StringWidth(cell))
		}
	}
	if !r.req.Wrap || len(widths) == 0 {
		return widths
	}
	total := lead + 1
	for _, w := range widths {
		total += w + 3
	}
	for ; total > r.req.Width; total-- {
		widest := slices.Index(widths, slices.Max(widths))
		if widths[widest] <= minColumn {
			break
		}
		widths[widest]--
	}
	return widths
}

// drawRow returns the screen rows of a table row: one, or as many as its tallest wrapped cell needs.
// Only the first one carries the lead; the caller draws Line.Hang in front of the others.
func (r *renderer) drawRow(row *tableRow, widths []int) []string {
	border := textStyle{fg: r.req.Palette.Muted}
	if row.cells == nil {
		return []string{row.lead.Rows[0] + r.border(widths, "├┼┤")}
	}
	cells, height := make([][]string, len(widths)), 1
	for c, cell := range row.cells {
		cells[c] = wrapCell(cell, widths[c])
		height = max(height, len(cells[c]))
	}
	bar := border.apply("│")
	out := make([]string, height)
	for y := range out {
		var b strings.Builder
		if y == 0 {
			b.WriteString(row.lead.Rows[0])
		}
		b.WriteString(bar)
		for c, w := range widths {
			text, align := "", east.AlignNone
			if y < len(cells[c]) {
				text, align = cells[c][y], row.align[c]
			}
			b.WriteString(" " + pad(text, w, align) + " " + bar)
		}
		out[y] = b.String()
	}
	return out
}

// border draws a horizontal table line; joints holds its left end, column joint and right end.
func (r *renderer) border(widths []int, joints string) string {
	j := []rune(joints)
	segs := make([]string, len(widths))
	for c, w := range widths {
		segs[c] = strings.Repeat("─", w+2)
	}
	return textStyle{fg: r.req.Palette.Muted}.apply(string(j[0]) + strings.Join(segs, string(j[1])) + string(j[2]))
}

// wrapCell wraps a styled cell. Each returned row opens and closes its own style.
func wrapCell(cell string, width int) []string {
	rows := style.SGR{}.Reemit(strings.Split(ansi.Wrap(cell, width, ""), "\n"))
	for i := range rows[:len(rows)-1] {
		rows[i] += "\033[22;23m" + fgReset
	}
	return rows
}

func pad(s string, width int, align east.Alignment) string {
	gap := max(0, width-ansi.StringWidth(s))
	switch align {
	case east.AlignRight:
		return strings.Repeat(" ", gap) + s
	case east.AlignCenter:
		return strings.Repeat(" ", gap/2) + s + strings.Repeat(" ", gap-gap/2)
	default:
		return s + strings.Repeat(" ", gap)
	}
}
