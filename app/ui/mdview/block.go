package mdview

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	east "github.com/yuin/goldmark/v2/extension/ast"
	"github.com/yuin/goldmark/v2/text"
)

// block renders the block nodes under n. Blocks it does not know keep their source lines.
func (s *side) block(n ast.Node) {
	switch b := n.(type) {
	case *ast.Heading:
		s.begin(b.Source(), "")
		s.inlines(b, textStyle{bold: true, fg: s.req.Palette.Normal})
		s.headingEnd(b)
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
func (s *side) lead(raw, mark string) (row string, width int, hang string) {
	raw = strings.ReplaceAll(raw, "\t", s.req.Tab)
	var plain, cont strings.Builder
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; {
		case c == '>':
			plain.WriteString("▌")
			cont.WriteString("▌")
		case c == '#':
		case c == ' ' && i > 0 && raw[i-1] == '#':
		case (c == '-' || c == '*' || c == '+') && mark != "":
			i++ // the mark brings its own space
		case c == '-' || c == '*' || c == '+':
			plain.WriteString("•")
			cont.WriteByte(' ')
		case c == ' ':
			plain.WriteByte(' ')
			cont.WriteByte(' ')
		default: // ordered list number
			plain.WriteByte(c)
			cont.WriteByte(' ')
		}
	}
	plain.WriteString(mark)
	cont.WriteString(strings.Repeat(" ", ansi.StringWidth(mark)))
	row = plain.String()
	width = ansi.StringWidth(row)
	if strings.TrimSpace(row) != "" {
		row = textStyle{fg: s.req.Palette.Muted}.apply(row)
	}
	return row, width, cont.String()
}

// headingEnd draws the rule of a setext heading on its underline, and leaves the rule of any other heading to flush.
func (s *side) headingEnd(h *ast.Heading) {
	segs := h.Source()
	if len(segs) == 0 {
		return
	}
	last := s.lineAt(segs[len(segs)-1].Start)
	first := strings.TrimLeft(string(s.src[s.starts[last]:s.end(last)]), "> \t0123456789.)-*+")
	if strings.HasPrefix(first, "#") || last+1 >= len(s.starts) {
		s.heading[last] = h.Level
		return
	}
	raw := string(s.src[s.starts[last+1]:s.end(last+1)])
	row, lead, _ := s.lead(raw[:len(raw)-len(strings.TrimLeft(raw, "> \t"))], "")
	s.text[last+1] = &strings.Builder{}
	s.text[last+1].WriteString(row + s.ruleOf(h.Level, s.req.Width-lead, ansi.TruncateLeft(s.text[last].String(), lead, "")))
}

// headingRule returns the row under a heading, empty below level 2.
func (s *side) headingRule(level int, text string, line Line) string {
	if level > 2 {
		return ""
	}
	return textStyle{fg: s.req.Palette.Muted}.apply(line.Hang) + s.ruleOf(level, s.req.Width-line.Lead, ansi.TruncateLeft(text, line.Lead, ""))
}

// ruleOf draws a heavy rule over the whole width for level 1, and a light one as wide as the text for level 2.
func (s *side) ruleOf(level, width int, text string) string {
	rule := strings.Repeat("━", max(3, width))
	if level > 1 {
		rule = strings.Repeat("─", max(3, min(width, ansi.StringWidth(text))))
	}
	return textStyle{fg: s.req.Palette.Muted}.apply(rule)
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
