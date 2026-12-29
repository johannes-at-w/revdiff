package mdview

import (
	"bytes"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	east "github.com/yuin/goldmark/v2/extension/ast"
	"github.com/yuin/goldmark/v2/text"
)

// textStyle is the look of a run of text.
type textStyle struct {
	bold, italic, strike bool
	fg                   string
}

// apply wraps s in the escape sequences of the style and closes each of them, leaving any background alone.
func (t textStyle) apply(s string) string {
	if s == "" {
		return ""
	}
	open, shut := t.fg, ""
	if t.fg != "" {
		shut = fgReset
	}
	if t.bold {
		open, shut = open+"\033[1m", shut+"\033[22m"
	}
	if t.italic {
		open, shut = open+"\033[3m", shut+"\033[23m"
	}
	if t.strike {
		open, shut = open+"\033[9m", shut+"\033[29m"
	}
	return open + s + shut
}

// inlines renders the inline children of n, each on the source line it comes from.
func (s *side) inlines(n ast.Node, st textStyle) {
	for c := range n.Children() {
		s.inline(c, st)
	}
}

func (s *side) inline(n ast.Node, st textStyle) {
	pal := s.req.Palette
	switch t := n.(type) {
	case *ast.Text:
		s.write(t.Pos(), t.Value.Value(s.src), st)
	case *ast.CodeSpan:
		st.fg = pal.Code
		s.writeSource(t.Value, st)
	case *ast.RawHTML:
		st.fg = pal.Muted
		s.writeSource(t.Value, st)
	case *ast.Emphasis:
		st.italic = true
		s.inlines(t, st)
	case *ast.Strong:
		st.bold = true
		s.inlines(t, st)
	case *east.Strikethrough:
		st.strike = true
		s.inlines(t, st)
	case *ast.Link:
		st.fg = pal.Accent
		s.inlines(t, st)
	case *ast.AutoLink:
		st.fg = pal.Accent
		s.write(t.Pos(), t.Label.Value(s.src), st)
	case *ast.Image:
		st.fg = pal.Muted
		s.write(t.Pos(), "[image: ", st)
		s.inlines(t, st)
		s.write(t.Pos(), "]", st)
	default:
		s.inlines(n, st)
	}
}

// writeSource writes a value that can span several source lines, each part on its own line.
func (s *side) writeSource(v text.Value, st textStyle) {
	for _, ix := range v.Indices() {
		for pos := ix.Start; pos < ix.Stop; {
			end := ix.Stop
			if nl := bytes.IndexByte(s.src[pos:end], '\n'); nl >= 0 {
				end = pos + nl
			}
			s.write(pos, string(s.src[pos:end]), st)
			pos = end + 1
		}
	}
}

func (s *side) write(pos int, str string, st textStyle) {
	str = s.visible(str)
	if st.strike { // word by word, because a wrapped row does not reopen a strike-through
		words := strings.Split(str, " ")
		for i := range words {
			words[i] = st.apply(words[i])
		}
		str = strings.Join(words, " ")
	} else {
		str = st.apply(str)
	}
	if s.cell != nil {
		s.cell.WriteString(str)
		return
	}
	if b := s.text[s.lineAt(pos)]; b != nil {
		b.WriteString(str)
	}
}
