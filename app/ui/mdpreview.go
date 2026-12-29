package ui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/umputun/revdiff/app/diff"
	"github.com/umputun/revdiff/app/ui/mdview"
	"github.com/umputun/revdiff/app/ui/style"
)

// previewCache keeps the rendered markdown of the current file. Like renderCache it is shared by every Model copy.
type previewCache struct {
	key   previewKey
	lines []mdview.Line
}

// previewKey identifies a rendering. The slices are compared by their first element, since a load or a re-highlight replaces them.
type previewKey struct {
	source  *diff.DiffLine
	styled  *string
	count   int
	width   int
	wrap    bool
	tab     string
	palette mdview.Palette
}

// previewing reports whether the current file is shown as rendered markdown.
func (m Model) previewing() bool {
	return !m.modes.rawMarkdown && len(m.file.lines) > 0 && m.isMarkdownFile(m.file.name)
}

// previewLine returns the rendered form of a line of the current file.
func (m Model) previewLine(idx int) mdview.Line {
	key := previewKey{
		source: &m.file.lines[0], count: len(m.file.lines), width: m.wrapBaseWidth(), wrap: m.modes.wrap, tab: m.cfg.tabSpaces,
		palette: mdview.Palette{
			Normal: string(m.resolver.Color(style.ColorKeyNormalFg)),
			Accent: string(m.resolver.Color(style.ColorKeyAccentFg)),
			Muted:  string(m.resolver.Color(style.ColorKeyMutedFg)),
			Code:   string(m.resolver.Color(style.ColorKeyAnnotationFg)),
		},
	}
	if len(m.file.highlighted) > 0 {
		key.styled = &m.file.highlighted[0]
	}
	if m.preview.key != key {
		m.preview.key = key
		m.preview.lines = mdview.Render(mdview.Request{
			Lines: m.file.lines, Raw: m.file.highlighted, Width: key.width, Wrap: key.wrap, Tab: key.tab, Palette: key.palette,
		})
	}
	return m.preview.lines[idx]
}

// previewRows splits a rendered markdown line into screen rows and returns the prefix of the rows after the first.
func (m Model) previewRows(idx int) (rows []string, hang string) {
	line, width := m.previewLine(idx), m.wrapBaseWidth()
	if len(line.Rows) > 1 {
		return line.Rows, line.Hang
	}
	text := line.Rows[0]
	if ansi.StringWidth(text) <= width {
		return line.Rows, ""
	}
	if line.Lead == 0 || width-line.Lead < wrapMinContent {
		return m.wrapContent(text, width), ""
	}
	rows = m.wrapContent(ansi.TruncateLeft(text, line.Lead, ""), width-line.Lead)
	rows[0] = ansi.Truncate(text, line.Lead, "") + rows[0]
	return rows, line.Hang
}

// previewContent returns the rendered line as plain and as styled text.
func (m Model) previewContent(idx int) (plain, styled string) {
	styled = strings.Join(m.previewLine(idx).Rows, "\n")
	return ansi.Strip(styled), styled
}

// togglePreview switches markdown files between the rendered view and the source.
func (m *Model) togglePreview() {
	m.modes.rawMarkdown = !m.modes.rawMarkdown
	m.file.lineWidths = m.computeLineWidths()
	m.clampHorizontalScroll()
	m.syncViewportToCursor()
}
