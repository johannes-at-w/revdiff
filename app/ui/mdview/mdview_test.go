package mdview

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/revdiff/app/diff"
)

func contextLines(src string) []diff.DiffLine {
	parts := strings.Split(src, "\n")
	lines := make([]diff.DiffLine, len(parts))
	for i, p := range parts {
		lines[i] = diff.DiffLine{OldNum: i + 1, NewNum: i + 1, Content: p, ChangeType: diff.ChangeContext}
	}
	return lines
}

func render(lines []diff.DiffLine, width int) []string {
	var out []string
	for _, l := range Render(Request{Lines: lines, Width: width, Wrap: true, Tab: "    "}) {
		rows := l.Rows
		if l.Above != "" {
			rows = append([]string{l.Above}, rows...)
		}
		if l.Below != "" {
			rows = append(rows[:len(rows):len(rows)], l.Below)
		}
		out = append(out, ansi.Strip(strings.Join(rows, "\n")))
	}
	return out
}

func TestRender_Lines(t *testing.T) {
	tests := []struct {
		name, src string
		want      []string
	}{
		{"headings", "# Head *it*\n## Two ##\n### Three\n#### Four", []string{"█ Head it", "▌ Two", "▎ Three", "Four"}},
		{"heading in quote and list", "> - ## Head", []string{"│ • ▌ Head"}},
		{"setext heading", "Head\nmore\n====", []string{"█ Head", "█ more", "===="}},
		{"emphasis over two lines", "a **b\nc** d", []string{"a b", "c d"}},
		{"code span over two lines", "a `b\nc` d", []string{"a b", "c d"}},
		{"entities and escapes", `a &amp; \* b`, []string{"a & * b"}},
		{"terminal escapes are dropped", "a &#27;[31mb", []string{"a [31mb"}},
		{"links", "[t](http://u) https://x.io ![alt](p.png)", []string{"t https://x.io [image: alt]"}},
		{"lists", "- a\n  more\n  1. b\n* c", []string{"• a", "  more", "  1. b", "• c"}},
		{"tasks", "- [x] a\n- [ ] b", []string{"☑ a", "☐ b"}},
		{"quotes", "> a\n>\n> - b", []string{"│ a", "│", "│ • b"}},
		{"rule", "a\n\n***", []string{"a", "", strings.Repeat("─", 30)}},
		{"fenced code is source", "```go\n> **a** | b\n```", []string{"```go", "> **a** | b", "```"}},
		{"html is source", "<div>\n**a**\n</div>", []string{"<div>", "**a**", "</div>"}},
		{"front matter is source", "---\nname: *x*\n---\n# H", []string{"---", "name: *x*", "---", "█ H"}},
		{"table", "| a | b |\n|--:|:-:|\n| long | `x` |\n| 1 \\| 2 |", []string{
			"┌───────┬───┐\n│     a │ b │", "├───────┼───┤", "│  long │ x │", "│ 1 | 2 │   │\n└───────┴───┘"}},
		{"table in quote", "> | a |\n> |---|\n> | b |", []string{"│ ┌───┐\n│ │ a │", "│ ├───┤", "│ │ b │\n│ └───┘"}},
		{"wrapped cell", "| a | b |\n|---|---|\n| x | one two three four five |", []string{
			"┌───┬────────────────────────┐\n│ a │ b                      │", "├───┼────────────────────────┤", "│ x │ one two three four     │\n│   │ five                   │\n└───┴────────────────────────┘"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, render(contextLines(tt.src), 30)) })
	}
}

func TestRender_DiffSidesShareTableColumns(t *testing.T) {
	lines := contextLines("| a |\n|---|\n| old |\n| longer |\nx")
	lines[2].ChangeType, lines[3].ChangeType = diff.ChangeRemove, diff.ChangeAdd
	assert.Equal(t, []string{"┌────────┐\n│ a      │", "├────────┤", "│ old    │", "│ longer │", "│ x      │\n└────────┘"}, render(lines, 40))
}

func TestRender_DividerKeepsItsPlace(t *testing.T) {
	lines := contextLines("**a**\n⋯ 3 lines ⋯\n**b**")
	lines[1].ChangeType = diff.ChangeDivider
	assert.Equal(t, []string{"a", "⋯ 3 lines ⋯", "b"}, render(lines, 40))
}

func TestRender_LeadAndHang(t *testing.T) {
	got := Render(Request{Lines: contextLines("> - [ ] a\n\n10. b\n\n> # c"), Width: 40})
	assert.Equal(t, 4, got[0].Lead)
	assert.Equal(t, "│   ", got[0].Hang)
	assert.Equal(t, 4, got[2].Lead)
	assert.Equal(t, "    ", got[2].Hang)
	assert.Equal(t, 4, got[4].Lead)
	assert.Equal(t, "│   ", got[4].Hang)
}

func TestRender_QuoteBarColor(t *testing.T) {
	pal := Palette{Muted: "<muted>", Quote: "<quote>"}
	got := Render(Request{Lines: contextLines("> - a"), Width: 40, Palette: pal})
	assert.Equal(t, "<quote>│\033[39m <muted>•\033[39m a", got[0].Rows[0])
	assert.Equal(t, "<quote>│\033[39m   ", got[0].Hang)
}

func TestRender_OverLimitsIsSource(t *testing.T) {
	wide := "|" + strings.Repeat("a|", maxColumns)
	assert.Equal(t, []string{"**a**", wide}, render(contextLines("**a**\n"+wide), 40))
	big := strings.Repeat("a", maxSource)
	assert.Equal(t, []string{"**a**", big}, render(contextLines("**a**\n"+big), 40))
}

// TestRender_RealFiles checks the one-result-per-line contract and the table width on the documents of this repository.
func TestRender_RealFiles(t *testing.T) {
	for _, name := range []string{"README.md", "CLAUDE.md", "CHANGELOG.md", "docs/ARCHITECTURE.md"} {
		src, err := os.ReadFile("../../../" + name)
		require.NoError(t, err)
		lines := contextLines(string(src))
		got := Render(Request{Lines: lines, Width: 100, Wrap: true, Tab: "    "})
		require.Len(t, got, len(lines))
		for i, l := range got {
			require.NotEmpty(t, l.Rows, "%s:%d", name, i+1)
			if len(l.Rows) > 1 {
				for _, r := range l.Rows {
					assert.LessOrEqual(t, ansi.StringWidth(r), 100, "%s:%d", name, i+1)
				}
			}
		}
	}
}

func BenchmarkRender(b *testing.B) {
	src, err := os.ReadFile("../../../README.md")
	require.NoError(b, err)
	lines := contextLines(string(src))
	for b.Loop() {
		Render(Request{Lines: lines, Width: 100, Wrap: true, Tab: "    "})
	}
}
