package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/revdiff/app/diff"
)

func previewModel(t *testing.T, name string, lines []diff.DiffLine, wrap bool) Model {
	t.Helper()
	m := testModel([]string{name}, map[string][]diff.DiffLine{name: lines})
	m.modes.wrap = wrap
	m.layout.width, m.layout.height = 50, 40
	m.layout.treeWidth = 0
	m.file.singleFile = true
	result, _ := m.Update(fileLoadedMsg{file: name, lines: lines})
	m = result.(Model)
	m.layout.focus = paneDiff
	return m
}

func previewLines() []diff.DiffLine {
	return []diff.DiffLine{
		{OldNum: 1, NewNum: 1, Content: "**Plan** for the release", ChangeType: diff.ChangeContext},
		{OldNum: 2, NewNum: 2, Content: "", ChangeType: diff.ChangeContext},
		{OldNum: 3, NewNum: 3, Content: "| key | meaning |", ChangeType: diff.ChangeContext},
		{OldNum: 4, NewNum: 4, Content: "|---|---|", ChangeType: diff.ChangeContext},
		{OldNum: 5, NewNum: 5, Content: "| a | a cell that is long enough to need more than one row on screen |", ChangeType: diff.ChangeContext},
		{OldNum: 6, Content: "| b | removed |", ChangeType: diff.ChangeRemove},
		{NewNum: 6, Content: "| b | added |", ChangeType: diff.ChangeAdd},
		{OldNum: 7, NewNum: 7, Content: "", ChangeType: diff.ChangeContext},
		{OldNum: 8, NewNum: 8, Content: "- [ ] a task that is also long enough to need more than one row", ChangeType: diff.ChangeContext},
	}
}

func TestModel_PreviewRowsMatchCount(t *testing.T) {
	for _, collapsed := range []bool{false, true} {
		m := previewModel(t, "plan.md", previewLines(), true)
		m.modes.collapsed.enabled = collapsed
		want := 0
		for i := range m.file.lines {
			if collapsed && m.file.lines[i].ChangeType == diff.ChangeRemove {
				continue
			}
			want += m.wrappedLineCount(i)
		}
		out := ansi.Strip(m.renderDiff())
		assert.Equal(t, want, strings.Count(out, "\n"), "collapsed=%v", collapsed)
		assert.Contains(t, out, "Plan for the release")
		assert.Contains(t, out, "☐ a task")
		assert.Greater(t, m.wrappedLineCount(4), 1)
		for _, row := range strings.Split(out, "\n") {
			assert.LessOrEqual(t, ansi.StringWidth(row), m.layout.width)
		}
	}
}

func TestModel_PreviewScreenRowMapsToSourceLine(t *testing.T) {
	m := previewModel(t, "plan.md", previewLines(), true)
	row := 0
	for i := range m.file.lines {
		for range m.wrappedLineCount(i) {
			idx, onAnnotation := m.visualRowToDiffLine(row)
			assert.Equal(t, i, idx, "screen row %d", row)
			assert.False(t, onAnnotation)
			row++
		}
	}
}

func TestModel_PreviewAnnotationKeepsSourceLine(t *testing.T) {
	for i, want := range map[int]string{4: "## plan.md:5 ( )", 5: "## plan.md:6 (-)", 6: "## plan.md:6 (+)", 8: "## plan.md:8 ( )"} {
		m := previewModel(t, "plan.md", previewLines(), true)
		m.nav.diffCursor = i
		m.startAnnotation()
		m.annot.input.SetValue("note")
		m.saveAnnotation()
		assert.Contains(t, m.store.FormatOutput(), want)
	}
}

func TestModel_PreviewToggle(t *testing.T) {
	press := func(m Model) Model {
		result, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
		return result.(Model)
	}
	m := previewModel(t, "plan.md", previewLines(), true)
	assert.NotContains(t, m.renderDiff(), "**Plan**")
	m = press(m)
	assert.Contains(t, m.renderDiff(), "**Plan**")
	m = press(m)
	assert.NotContains(t, m.renderDiff(), "**Plan**")
}

func TestModel_PreviewOnlyForMarkdown(t *testing.T) {
	m := previewModel(t, "plan.txt", previewLines(), true)
	assert.Contains(t, m.renderDiff(), "**Plan**")
}

func TestModel_PreviewWithoutWrapIsOneRowPerLine(t *testing.T) {
	m := previewModel(t, "plan.md", previewLines(), false)
	require.Equal(t, len(m.file.lines), strings.Count(m.renderDiff(), "\n"))
	assert.Positive(t, m.maxHorizontalScroll(), "the long table row can be scrolled to its end")
}

func TestModel_PreviewFrameRows(t *testing.T) {
	lines := append([]diff.DiffLine{{NewNum: 1, Content: "# Title", ChangeType: diff.ChangeAdd}}, previewLines()[1:8]...)
	for _, collapsed := range []bool{false, true} {
		m := previewModel(t, "plan.md", lines, true)
		m.modes.collapsed.enabled = collapsed
		m.modes.lineNumbers = true
		m.nav.diffCursor = 2
		rows := strings.Split(ansi.Strip(m.renderDiff()), "\n")
		var top, bottom int
		for i, row := range rows {
			if strings.Contains(row, "┌") {
				top = i
			}
			if strings.Contains(row, "└") {
				bottom = i
			}
			if strings.ContainsAny(row, "━┌└") {
				assert.NotRegexp(t, `[▶↪+\d]`, row)
			}
		}
		require.Positive(t, top)
		assert.Contains(t, rows[top+1], "▶")
		assert.Contains(t, rows[top+1], "key")
		assert.Contains(t, rows[bottom-1], "added")
		assert.Contains(t, strings.Join(rows, "\n"), "━━━")
	}
}
