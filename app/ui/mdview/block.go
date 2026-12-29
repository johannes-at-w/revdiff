package mdview

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	east "github.com/yuin/goldmark/v2/extension/ast"
	"github.com/yuin/goldmark/v2/text"
)

// headingMarks are the bars in front of headings of level 1, 2 and 3.
var headingMarks = []string{"█", "▌", "▎"}

// block renders the block nodes under n. Blocks it does not know keep their source lines.
func (s *side) block(n ast.Node) {
	switch b := n.(type) {
	case *ast.Heading:
		s.begin(b.Source(), "")
		s.headingMark(b)
		s.inlines(b, textStyle{bold: true, fg: s.req.Palette.Normal})
	case *ast.Paragraph:
		s.begin(b.Source(), taskMark(b))
		s.inlines(b, textStyle{fg: s.req.Palette.Normal})
	case *ast.CodeBlock:
		s.markLiteral(b.Value.Segments())
	case *ast.HTMLBlock:
		s.markLiteral(b.Value.Segments())
	case *ast.ThematicBreak:
		s.rule(b.Pos())
	case *east.Table:
		s.table(b)
	default:
		for c := range n.Children() {
			s.block(c)
		}
	}
}

func (s *side) markLiteral(segs []text.Segment) {
	for _, seg := range segs {
		s.literal[s.lineAt(seg.Start)] = true
	}
}

// taskMark returns the checkbox of the task item whose first paragraph p is, or an empty string.
func taskMark(p ast.Node) string {
	if p.PreviousSibling() != nil {
		return ""
	}
	status, ok := extension.TaskStatusOf(p.Parent())
	switch {
	case !ok:
		return ""
	case status == extension.TaskStatusCompleted:
		return "☑ "
	default:
		return "☐ "
	}
}

// begin opens the text of each line of a block with its lead. mark follows the lead of the first line.
func (s *side) begin(segs []text.Segment, mark string) {
	for i, seg := range segs {
		line := s.lineAt(seg.Start)
		if i > 0 {
			mark = ""
		}
		row, lead, hang := s.lead(string(s.src[s.starts[line]:seg.Start]), mark)
		s.text[line] = &strings.Builder{}
		s.text[line].WriteString(row)
		if idx := s.idx[line]; idx >= 0 {
			s.out[idx].Lead, s.out[idx].Hang = lead, hang
		}
	}
}

// lead turns the source in front of a block's text into quote bars, list markers and indentation.
// A task mark takes the place of the bullet. width is the number of columns the lead takes.
func (s *side) lead(raw, mark string) (text string, width int, hang string) {
	raw = strings.ReplaceAll(raw, "\t", s.req.Tab)
	var row, cont strings.Builder
	marker := func(m string) { row.WriteString(textStyle{fg: s.req.Palette.Muted}.apply(m)) }
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; {
		case c == '>':
			bar := textStyle{fg: s.req.Palette.Quote}.apply("│")
			row.WriteString(bar)
			cont.WriteString(bar)
		case c == '#':
		case c == ' ' && i > 0 && raw[i-1] == '#':
		case (c == '-' || c == '*' || c == '+') && mark != "":
			i++ // the mark brings its own space
		case c == '-' || c == '*' || c == '+':
			marker("•")
			cont.WriteByte(' ')
		case c == ' ':
			row.WriteByte(' ')
			cont.WriteByte(' ')
		default: // ordered list number
			marker(string(c))
			cont.WriteByte(' ')
		}
	}
	marker(mark)
	cont.WriteString(strings.Repeat(" ", ansi.StringWidth(mark)))
	return row.String(), ansi.StringWidth(row.String()), cont.String()
}

// headingMark puts the mark of the heading's level in front of each of its lines. Levels below 3 have none.
func (s *side) headingMark(h *ast.Heading) {
	if h.Level > len(headingMarks) {
		return
	}
	mark := headingMarks[h.Level-1] + " "
	for _, seg := range h.Source() {
		line := s.lineAt(seg.Start)
		s.text[line].WriteString(textStyle{fg: s.req.Palette.Normal}.apply(mark))
		if idx := s.idx[line]; idx >= 0 {
			s.out[idx].Lead += ansi.StringWidth(mark)
			s.out[idx].Hang += strings.Repeat(" ", ansi.StringWidth(mark))
		}
	}
}

func (s *side) rule(pos int) {
	if pos < 0 {
		return
	}
	line := s.lineAt(pos)
	row, lead, _ := s.lead(string(s.src[s.starts[line]:pos]), "")
	s.text[line] = &strings.Builder{}
	s.text[line].WriteString(row + textStyle{fg: s.req.Palette.Muted}.apply(strings.Repeat("─", max(3, s.req.Width-lead))))
}
