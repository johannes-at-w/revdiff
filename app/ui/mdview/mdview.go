// Package mdview renders markdown source lines for the diff pane, one result per source line,
// so annotations, search and line numbers keep pointing at the source.
package mdview

import (
	"log"
	"slices"
	"strings"
	"unicode"

	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"

	"github.com/umputun/revdiff/app/diff"
)

const fgReset = "\033[39m"

// Limits on what is parsed. goldmark pads every table row to the header's columns and has quadratic paths, so larger input is shown as source.
const (
	maxSource  = 1 << 20 // bytes of the whole file
	maxColumns = 200     // pipes in one line
)

// Palette holds the foreground escape sequences of the active theme; empty values render without color.
type Palette struct {
	Normal string
	Accent string
	Muted  string
	Code   string
}

// Request is the input of Render.
type Request struct {
	Lines   []diff.DiffLine
	Raw     []string // styled source, parallel to Lines, shown for code, HTML and anything else that is not rendered; nil uses the line content
	Width   int      // columns available to a line
	Wrap    bool     // a line may take several rows: table cells wrap to fit Width, and lines get Above and Below
	Tab     string   // replacement for a tab
	Palette Palette
}

// Line is the rendered form of one source line.
type Line struct {
	Rows []string // one row, or several for a table row with wrapped cells
	Lead int      // visible width of the quote bars and list marker the row starts with
	Hang string   // what continuation rows start with to line up with the text after the lead

	Above, Below string // rows drawn around Rows, only with Request.Wrap: a table's outer borders and the rule under a heading
}

// Render returns one Line per request line. In a diff the removed lines are parsed with the old file, all others with the new one.
// Input over the limits, or that the parser fails on, comes back as source.
func Render(req Request) []Line {
	r := &renderer{req: req}
	r.reset()
	if withinLimits(req.Lines) {
		r.render()
	}
	for i := range r.out {
		if len(r.out[i].Rows) == 0 {
			r.out[i].Rows = []string{r.raw(i)}
		}
	}
	return r.out
}

func withinLimits(lines []diff.DiffLine) bool {
	total := 0
	for _, dl := range lines {
		total += len(dl.Content)
		if total > maxSource || strings.Count(dl.Content, "|") > maxColumns {
			return false
		}
	}
	return true
}

type renderer struct {
	req  Request
	out  []Line
	rows []*tableRow // table rows waiting for the column widths, parallel to out
}

func (r *renderer) reset() {
	r.out = make([]Line, len(r.req.Lines))
	r.rows = make([]*tableRow, len(r.req.Lines))
}

func (r *renderer) render() {
	defer func() {
		if e := recover(); e != nil { // a crash here would take the user's annotations with it
			log.Printf("[WARN] markdown preview failed, showing the source: %v", e)
			r.reset()
		}
	}()
	newSide := func(ct diff.ChangeType) bool { return ct != diff.ChangeRemove }
	oldOnly := func(ct diff.ChangeType) bool { return ct == diff.ChangeRemove }
	r.renderSide(diff.ChangeRemove, newSide)
	if slices.ContainsFunc(r.req.Lines, func(dl diff.DiffLine) bool { return oldOnly(dl.ChangeType) }) {
		r.renderSide(diff.ChangeAdd, oldOnly)
	}
	r.layoutTables()
}

func (r *renderer) raw(i int) string {
	s := r.req.Lines[i].Content
	if i < len(r.req.Raw) {
		s = r.req.Raw[i]
	}
	return strings.ReplaceAll(s, "\t", r.req.Tab)
}

// renderSide parses one version of the file, the lines whose change type is not skip, and stores the lines wanted by keep.
func (r *renderer) renderSide(skip diff.ChangeType, keep func(diff.ChangeType) bool) {
	s := side{renderer: r}
	var src strings.Builder
	for i, dl := range r.req.Lines {
		if dl.ChangeType == skip {
			continue
		}
		s.starts = append(s.starts, src.Len())
		if dl.ChangeType == diff.ChangeDivider || !keep(dl.ChangeType) {
			i = -1
		}
		s.idx = append(s.idx, i)
		if dl.ChangeType != diff.ChangeDivider {
			src.WriteString(dl.Content)
		}
		src.WriteByte('\n')
	}
	if len(s.starts) == 0 {
		return
	}
	s.src = []byte(src.String())
	s.blankFrontMatter()
	s.text = make([]*strings.Builder, len(s.starts))
	s.literal = make([]bool, len(s.starts))
	s.heading = make([]int, len(s.starts))
	p := parser.New(parser.WithExtensions(extension.GFMParser))
	s.block(p.Parse(s.src))
	s.flush()
}

// visible drops control characters, which an entity such as &#27; can decode to, and expands tabs.
func (r *renderer) visible(s string) string {
	s = strings.ReplaceAll(s, "\t", r.req.Tab)
	return strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return -1
		}
		return c
	}, s)
}

// side is one version of the file: its source and the rendered text collected per line.
type side struct {
	*renderer
	src     []byte
	starts  []int // offset of each line in src
	idx     []int // index of each line in req.Lines, -1 for lines this side does not store
	text    []*strings.Builder
	literal []bool // code and HTML lines, shown as source
	heading []int  // level of the heading that ends on the line and has no line of its own for the rule, else 0
	cell    *strings.Builder
}

// blankFrontMatter hides a leading YAML block from the parser, which would read it as a rule and a heading.
func (s *side) blankFrontMatter() {
	line := func(i int) string { return strings.TrimRight(string(s.src[s.starts[i]:s.end(i)]), " \t\r") }
	if len(s.starts) == 0 || line(0) != "---" {
		return
	}
	for i := 1; i < len(s.starts); i++ {
		if l := line(i); l != "---" && l != "..." {
			continue
		}
		for o := range s.end(i) {
			if s.src[o] != '\n' {
				s.src[o] = ' '
			}
		}
		return
	}
}

// end returns the offset of the newline that closes line i.
func (s *side) end(i int) int {
	if i+1 < len(s.starts) {
		return s.starts[i+1] - 1
	}
	return len(s.src) - 1
}

// lineAt returns the line that holds the source offset.
func (s *side) lineAt(pos int) int {
	lo, hi := 0, len(s.starts)
	for hi-lo > 1 {
		if mid := (lo + hi) / 2; s.starts[mid] <= pos {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

// flush stores the collected text in the request's order.
func (s *side) flush() {
	for i, idx := range s.idx {
		if idx < 0 || s.literal[i] {
			continue
		}
		if b := s.text[i]; b != nil {
			s.out[idx].Rows = []string{b.String()}
			if level := s.heading[i]; level > 0 && s.req.Wrap {
				s.out[idx].Below = s.headingRule(level, b.String(), s.out[idx])
			}
			continue
		}
		if raw := string(s.src[s.starts[i]:s.end(i)]); s.rows[idx] == nil && isQuoteOnly(raw) {
			row, lead, hang := s.lead(raw, "")
			s.out[idx] = Line{Rows: []string{row}, Lead: lead, Hang: hang}
		}
	}
}

func isQuoteOnly(raw string) bool {
	return strings.Contains(raw, ">") && strings.Trim(raw, "> \t\r") == ""
}
