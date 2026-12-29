package ui

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/revdiff/app/annotation"
	"github.com/umputun/revdiff/app/diff"
)

var longAnswer = strings.TrimSpace(strings.Repeat("a long answer that goes on and on. ", 20))

// threadModel shows a.md: 40 lines, line 3 removed, line 4 added, the cursor on the added one.
func threadModel(t *testing.T) Model {
	t.Helper()
	var lines []diff.DiffLine
	for i := 1; i <= 40; i++ {
		dl := diff.DiffLine{OldNum: i, NewNum: i, Content: "line " + strconv.Itoa(i), ChangeType: diff.ChangeContext}
		switch i {
		case 3:
			dl.NewNum, dl.ChangeType = 0, diff.ChangeRemove
		case 4:
			dl.OldNum, dl.ChangeType = 0, diff.ChangeAdd
		}
		lines = append(lines, dl)
	}
	m := testModel([]string{"a.md"}, map[string][]diff.DiffLine{"a.md": lines})
	m.cfg.outputPath = filepath.Join(t.TempDir(), "out")
	result, _ := m.Update(tea.WindowSizeMsg{Width: 90, Height: 20})
	m = result.(Model)
	m.file.name, m.file.lines = "a.md", lines
	m.layout.focus = paneDiff
	m.nav.diffCursor = 3
	m.layout.viewport.SetContent(m.renderDiff())
	return m
}

func press(m Model, keys ...string) Model {
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		}
		result, _ := m.Update(msg)
		m = result.(Model)
	}
	return m
}

// answer delivers an answer to the note as it was last sent, or to an unknown one when it is gone.
func answer(m Model, line int, typ, text string) Model {
	note := annotation.Annotation{File: "a.md", Line: line, Type: typ, Comment: "gone"}
	for _, a := range m.store.Get("a.md") {
		if a.Line == line && a.Type == typ {
			note = a
		}
	}
	result, _ := m.Update(answersMsg{answers: []noteAnswer{{Annotation: note, text: text}}})
	return result.(Model)
}

func screen(m Model) string { return ansi.Strip(m.renderDiff()) }

// checkRows asserts that every line's computed position matches where it is painted.
func checkRows(t *testing.T, m Model) {
	t.Helper()
	rows := strings.Split(strings.TrimSuffix(screen(m), "\n"), "\n")
	offsets := m.cursorVisualOffsets(nil, m.buildAnnotationSet())
	for i, y := range offsets {
		require.Less(t, y, len(rows))
		assert.Contains(t, rows[y], m.file.lines[i].Content, "row %d", y)
	}
	for y, row := range rows {
		assert.LessOrEqual(t, ansi.StringWidth(row), m.diffContentWidth()+1, "row %d: %q", y, row)
	}
}

func TestThread_Conversation(t *testing.T) {
	m := press(threadModel(t), "enter", "why?", "enter", "O")
	checkRows(t, m)
	m = answer(m, 4, "+", longAnswer)
	assert.Equal(t, "Answer on line 4", m.output.hint)
	assert.NotContains(t, screen(m), "rows", "the newest answer shows in full")
	checkRows(t, m)

	m = press(m, "O")
	assert.Equal(t, "Every note is answered, nothing new to send", m.output.hint)

	m = press(m, "enter")
	assert.Empty(t, m.annot.input.Value(), "enter on an answered thread starts a reply")
	assert.Contains(t, screen(m), "💬 why?")
	assert.NotContains(t, screen(m), "… +", "no folding while typing")
	checkRows(t, m)
	m = press(m, "and now?", "enter")
	assert.Contains(t, screen(m), "\n ▎   🦆 a long answer")
	assert.Contains(t, screen(m), "… +")
	assert.Contains(t, screen(m), "\n ▎   💬 and now?")
	checkRows(t, m)

	m = press(m, "enter")
	assert.Equal(t, "and now?", m.annot.input.Value(), "enter on an open thread edits the last message")
	checkRows(t, m)
	m = press(m, "esc")

	out := press(m, "O")
	content, err := os.ReadFile(out.cfg.outputPath)
	require.NoError(t, err)
	assert.Equal(t, "## a.md:4 (+)\n[you] why?\n[claude] "+longAnswer+"\n[you] and now?\n", string(content))
}

func TestThread_FoldByKeyAndClick(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cursor int
		typ    string
		line   int
	}{{"added", 3, "+", 4}, {"removed", 2, "-", 3}, {"file note", -1, "", 0}} {
		t.Run(tc.name, func(t *testing.T) {
			resized, _ := threadModel(t).Update(tea.WindowSizeMsg{Width: 90, Height: 50})
			m := resized.(Model)
			m.nav.diffCursor = max(tc.cursor, 0)
			key := "enter"
			if tc.line == 0 {
				key = "A"
			}
			m = press(m, key, "why?", "enter", "O")
			m = press(answer(m, tc.line, tc.typ, longAnswer), key, "ok", "enter")
			require.Contains(t, screen(m), "… +")
			m.nav.diffCursor, m.annot.cursorOnAnnotation = tc.cursor, tc.cursor >= 0

			m = press(m, ".")
			assert.Contains(t, screen(m), "… fold")
			assert.NotContains(t, screen(m), "… +")
			checkRows(t, m)
			m = press(m, ".")
			assert.Contains(t, screen(m), "… +")
			checkRows(t, m)

			click := func(m Model, text string) Model {
				m.layout.viewport.SetYOffset(0)
				for y, row := range strings.Split(screen(m), "\n") {
					if strings.Contains(row, text) {
						result, _ := m.Update(tea.MouseMsg{X: 60, Y: y + m.diffTopRow(), Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
						return result.(Model)
					}
				}
				t.Fatalf("no row with %q", text)
				return m
			}
			m.nav.diffCursor, m.annot.cursorOnAnnotation = 5, false
			m = click(m, "🦆")
			assert.Contains(t, screen(m), "… +", "a click elsewhere only selects")
			m = click(m, "… +")
			assert.Contains(t, screen(m), "… fold")
			assert.Equal(t, tc.cursor, m.nav.diffCursor)
			m = click(m, "… fold")
			assert.Contains(t, screen(m), "… +")
		})
	}
}

func TestThread_FoldCutsAtWord(t *testing.T) {
	m := press(threadModel(t), "enter", "why?", "enter", "O")
	words := press(answer(m, 4, "+", longAnswer), "enter", "ok", "enter")
	assert.Regexp(t, `\n ▎ {6}that goes on and on\. a long answer … \+\d+ rows\n`, screen(words))

	m = press(threadModel(t), "enter", "why?", "enter", "O")
	unbroken := press(answer(m, 4, "+", strings.Repeat("x", 400)), "enter", "ok", "enter")
	assert.Regexp(t, `\n ▎ {6}x+ … \+\d+ rows\n`, screen(unbroken))
}

func TestThread_AnswerWaitsForTyping(t *testing.T) {
	m := press(threadModel(t), "enter", "why?", "enter", "O", "j", "j", "enter", "half")
	m = answer(m, 4, "+", "because")
	assert.NotContains(t, screen(m), "because")
	assert.Equal(t, "half", m.annot.input.Value())
	m = press(m, " done", "enter")
	assert.Contains(t, screen(m), "🦆 because")
	assert.Equal(t, "Answer on line 4", m.output.hint)
	assert.Contains(t, screen(m), "💬 half done")
	checkRows(t, m)
}

func TestThread_AnswerKeepsCursorRow(t *testing.T) {
	m := press(threadModel(t), "enter", "why?", "enter", "O")
	m.nav.diffCursor, m.annot.cursorOnAnnotation = 25, false
	m.syncViewportToCursor()
	before := m.cursorViewportY() - m.layout.viewport.YOffset
	m = answer(m, 4, "+", longAnswer)
	assert.Equal(t, before, m.cursorViewportY()-m.layout.viewport.YOffset)
}

func TestThread_AnswerForDeletedNote(t *testing.T) {
	m := press(threadModel(t), "enter", "why?", "enter", "O")
	m.store.Delete("a.md", 4, "+")
	m = answer(m, 4, "+", "because")
	assert.Equal(t, "dropped 1 for a deleted note", m.output.hint)
	assert.Zero(t, m.store.Count())
}

func TestThread_Delete(t *testing.T) {
	m := press(threadModel(t), "enter", "why?", "enter", "O")
	m = answer(m, 4, "+", "because")
	m.annot.cursorOnAnnotation = true
	m = press(m, "d")
	assert.Contains(t, m.output.hint, "Press y")
	m = press(m, "n")
	assert.Equal(t, 1, m.store.Count())
	m = press(m, "d", "y")
	assert.Zero(t, m.store.Count())
}

func TestThread_WheelWhileTyping(t *testing.T) {
	m := press(threadModel(t), "enter", "why?", "enter", "O")
	m = press(answer(m, 4, "+", strings.Repeat(longAnswer+" ", 3)), "enter", "so")
	offset := m.layout.viewport.YOffset
	require.Positive(t, offset, "the input below a long answer is scrolled into view")
	result, _ := m.Update(tea.MouseMsg{X: 60, Y: 8, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	m = result.(Model)
	assert.Less(t, m.layout.viewport.YOffset, offset)
	assert.Equal(t, 3, m.nav.diffCursor)
	m = press(m, "!")
	assert.Equal(t, offset, m.layout.viewport.YOffset, "typing brings the input back")
	assert.Equal(t, "so!", m.annot.input.Value())
}

func TestReadAnswers(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
	write("1", `{"Notes":"## a.md:4 (+)\nwhy?\n","Answer":"one\u001b[31m"}`)
	write("2", "junk")
	write("4", `{"Notes":"## a.md:4 (+)\nwhy?\n\n## a.md:7 (-)\ndo it\n"}`)
	write(".3", "half")
	msg := readAnswers(dir)
	require.Len(t, msg.answers, 1)
	assert.Equal(t, noteAnswer{annotation.Annotation{File: "a.md", Line: 4, Type: "+", Comment: "why?"}, "one"}, msg.answers[0])
	assert.Len(t, msg.noted, 2)
	assert.Equal(t, 1, msg.unreadable)
	left, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.Equal(t, ".3", left[0].Name())
	assert.Empty(t, readAnswers(filepath.Join(dir, "missing")).answers)
}

func TestThread_IconsAreUpright(t *testing.T) {
	m := press(threadModel(t), "enter", "why?", "enter", "O")
	m = press(answer(m, 4, "+", "because"), "enter")
	for _, want := range []string{"▎\x1b[23m💬\x1b[3m why?", "▎   \x1b[23m🦆\x1b[3m because", "▎   \x1b[23m💬\x1b[3m "} {
		assert.Contains(t, m.renderDiff(), want)
	}
}

func TestThread_DeliveryRow(t *testing.T) {
	m := threadModel(t)
	m.cfg.answersDir = t.TempDir()
	m = press(m, "enter", "why?", "enter")
	assert.NotContains(t, screen(m), "🦆")
	m = press(m, "O")
	assert.Contains(t, screen(m), "▎   🦆 …\n")
	assert.Equal(t, "Sent 1 annotation to Claude", m.output.hint)
	checkRows(t, m)

	sent := m.store.Get("a.md")
	result, _ := m.Update(answersMsg{noted: sent})
	m = result.(Model)
	assert.Contains(t, screen(m), "▎   🦆 noted\n")
	checkRows(t, m)
	m = press(m, "O")
	assert.Contains(t, screen(m), "🦆 noted", "sending the same text again changes nothing")

	m = press(m, "enter", "!", "enter")
	assert.NotContains(t, screen(m), "🦆", "an edited note is not sent yet")
	m = press(m, "O")
	result, _ = m.Update(answersMsg{noted: sent})
	m = result.(Model)
	assert.Contains(t, screen(m), "🦆 …", "the old text was read, not the new one")
	m = answer(m, 4, "+", "because")
	assert.Contains(t, screen(m), "▎   🦆 because\n")
	assert.NotContains(t, screen(m), "🦆 …")
	checkRows(t, m)
}

// terminalInput runs raw terminal bytes through Bubble Tea and returns the message they become.
func terminalInput(t *testing.T, raw string) tea.Msg {
	t.Helper()
	var got tea.Msg
	p := tea.NewProgram(inputProbe{&got}, tea.WithInput(strings.NewReader(raw)), tea.WithOutput(io.Discard), tea.WithoutSignals())
	_, err := p.Run()
	require.NoError(t, err)
	return got
}

type inputProbe struct{ got *tea.Msg }

func (p inputProbe) Init() tea.Cmd { return nil }
func (p inputProbe) View() string  { return "" }
func (p inputProbe) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if s, ok := msg.(fmt.Stringer); ok && (isSendKey(msg) || s.String() == "enter") {
		*p.got = msg
		return p, tea.Quit
	}
	return p, nil
}

func TestThread_SendKeySavesAndSends(t *testing.T) {
	assert.False(t, isSendKey(terminalInput(t, "\r")))
	for _, raw := range []string{"\x1b[27;2;13~", "\x1b[13;2u", "\x1b[27;5;13~", "\x1b[13;5u"} {
		key := terminalInput(t, raw)
		m := threadModel(t)
		m.cfg.answersDir = t.TempDir()
		result, _ := press(m, "enter", "why?").Update(key)
		sent := result.(Model)
		assert.False(t, sent.annot.annotating)
		assert.Contains(t, screen(sent), "🦆 …")
		content, err := os.ReadFile(sent.cfg.outputPath)
		require.NoError(t, err)
		assert.Equal(t, "## a.md:4 (+)\nwhy?\n", string(content))

		require.NoError(t, os.Remove(sent.cfg.outputPath))
		result, _ = press(sent, "j", "j", "enter").Update(key)
		assert.False(t, result.(Model).annot.annotating, "an empty input closes")
		assert.NoFileExists(t, sent.cfg.outputPath)
		result, _ = sent.Update(key)
		assert.NoFileExists(t, sent.cfg.outputPath, "the key does nothing outside the input")
	}
}

func TestThread_TabsKeepRowsAligned(t *testing.T) {
	m := press(threadModel(t), "enter", "why?", "enter", "O")
	m = answer(m, 4, "+", "code:\n\t\t\t\tif err := doSomethingLong(ctx, a, b); err != nil {\n\t\t\t\t\treturn err")
	assert.NotContains(t, screen(m), "\t")
	checkRows(t, m)
}

func TestThread_SendKeepsCursorRow(t *testing.T) {
	m := threadModel(t)
	m.cfg.answersDir = t.TempDir()
	for i := 5; i <= 14; i++ {
		m.store.Add(annotation.Annotation{File: "a.md", Line: i, Type: " ", Comment: "note"})
	}
	m.nav.diffCursor = 20
	m.repaintNotes(8)
	require.Equal(t, 8, m.cursorScreenRow())
	m = press(m, "O")
	assert.Equal(t, 8, m.cursorScreenRow())
}

func TestThread_AnswerKeepsFilesNotice(t *testing.T) {
	m := press(threadModel(t), "enter", "why?", "enter", "O")
	m.showFilesNotice("error loading files: gone")
	m = answer(m, 4, "+", "because")
	assert.Contains(t, m.layout.viewport.View(), "error loading files")
	assert.Zero(t, m.store.OpenCount(), "the answer is stored")
}

func TestThread_KeepAnswersOnExitWhileTyping(t *testing.T) {
	m := press(threadModel(t), "enter", "why?", "enter", "O", "j", "enter", "half")
	m = answer(m, 4, "+", "because")
	require.NotContains(t, m.store.FormatOutput(), "because")
	m.KeepAnswers()
	assert.Contains(t, m.store.FormatOutput(), "[claude] because")
}
