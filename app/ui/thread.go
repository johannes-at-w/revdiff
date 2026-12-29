package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/umputun/revdiff/app/annotation"
	"github.com/umputun/revdiff/app/diff"
	"github.com/umputun/revdiff/app/ui/style"
)

const (
	claudeMarker = "🦆"   // starts Claude's messages
	threadIndent = "   " // sets every message after the first one step to the right
	foldAbove    = 3     // an older answer with more rows than this folds
	foldedRows   = 2     // rows a folded answer keeps
)

// threadView is a painted thread. toggles marks the rows that fold or unfold it on a click.
type threadView struct {
	rows    []string
	toggles map[int]bool
}

// messagePrefix returns the marker and indent of the i-th message; first is the prefix of the annotation itself.
func (m Model) messagePrefix(first string, i int, claude bool) string {
	switch {
	case i == 0:
		return first
	case claude:
		return threadIndent + claudeMarker + " "
	default:
		return threadIndent + m.annotPrefix()
	}
}

// viewThread paints msgs. An answer with a message after it folds to foldedRows rows unless the thread is expanded.
func (m *Model) viewThread(first string, msgs []annotation.Message, expanded bool) threadView {
	view := threadView{toggles: map[int]bool{}}
	for i, msg := range msgs {
		prefix := m.messagePrefix(first, i, msg.Claude)
		rows := m.annotationVisualRows(prefix, msg.Text)
		if msg.Claude && i < len(msgs)-1 && len(rows) > foldAbove {
			if expanded {
				label := strings.Repeat(" ", lipgloss.Width(prefix)) + "… fold"
				rows = append(slices.Clone(rows), m.annotationRow("", label))
			} else {
				rows = m.foldRows(rows)
			}
			view.toggles[len(view.rows)+len(rows)-1] = true
		}
		view.rows = append(view.rows, rows...)
	}
	return view
}

// foldRows keeps the first foldedRows rows and ends the last one with the number of hidden rows.
func (m Model) foldRows(rows []string) []string {
	label := fmt.Sprintf(" … +%d rows", len(rows)-foldedRows)
	width := max(m.diffContentWidth()-1, wrapMinContent)
	last := strings.TrimRight(ansi.Strip(rows[foldedRows-1]), " ")
	if keep := max(width-lipgloss.Width(label), 0); lipgloss.Width(last) > keep {
		last = ansi.Truncate(last, keep, "")
		words := strings.TrimRight(last[:strings.LastIndex(last, " ")+1], " ")
		if strings.TrimPrefix(words, m.annotRule()) != "" {
			last = words
		}
	}
	return append(slices.Clone(rows[:foldedRows-1]), m.annotationRow("", strings.TrimPrefix(last, m.annotRule())+label))
}

// annotationAt returns the current file's annotation at a line, line 0 for the file-level one.
func (m Model) annotationAt(line int, changeType string) (annotation.Annotation, bool) {
	for _, a := range m.store.Get(m.file.name) {
		if a.Line == line && a.Type == changeType {
			return a, true
		}
	}
	return annotation.Annotation{}, false
}

// cursorAnnotation returns the annotation of the cursor line, or the file-level one when the cursor is on it.
func (m Model) cursorAnnotation() (annotation.Annotation, bool) {
	if m.nav.diffCursor == -1 {
		return m.annotationAt(0, "")
	}
	dl, ok := m.cursorDiffLine()
	if !ok || dl.ChangeType == diff.ChangeDivider {
		return annotation.Annotation{}, false
	}
	return m.annotationAt(m.diffLineNum(dl), string(dl.ChangeType))
}

func (m Model) expandedKey(a annotation.Annotation) string {
	return a.File + "\x00" + m.annotationKey(a.Line, a.Type)
}

// threadCacheKey joins the thread's messages into one string, equal only for equal threads.
func threadCacheKey(a annotation.Annotation) string {
	key := fmt.Sprintf("%d:%s", a.Delivery(), a.Comment)
	for _, r := range a.Replies {
		key += fmt.Sprintf("\x00%t:%s", r.Claude, r.Text)
	}
	return key
}

// threadPrefix returns the prefix of a's first message.
func (m Model) threadPrefix(a annotation.Annotation) string {
	if a.Line == 0 {
		return m.annotFilePrefix()
	}
	return m.annotPrefix()
}

// threadOf paints a's whole thread in its current fold state.
func (m *Model) threadOf(a annotation.Annotation) threadView {
	view := m.viewThread(m.threadPrefix(a), a.Messages(), m.annot.expanded[m.expandedKey(a)])
	if label := m.deliveryLabel(a); label != "" {
		text := string(m.resolver.Color(style.ColorKeyMutedFg)) + label
		view.rows = append(slices.Clip(view.rows), m.annotationRow(m.messagePrefix("", 1, true), text))
	}
	return view
}

// deliveryLabel is what Claude's row says until an answer comes: "…" while the note waits, "noted" once Claude read it.
// Empty for a note that was not sent, and without --review, where nothing comes back.
func (m Model) deliveryLabel(a annotation.Annotation) string {
	if m.cfg.answersDir == "" {
		return ""
	}
	switch a.Delivery() {
	case annotation.Waiting:
		return "…"
	case annotation.Noted:
		return "noted"
	default:
		return ""
	}
}

// inputThread returns the rows shown above the annotation input and the prefix of the input row.
// The message being edited is left out, so the answer before it shows in full.
func (m *Model) inputThread() (rows []string, prefix string) {
	first := m.annotPrefix()
	if m.annot.fileAnnotating {
		first = m.annotFilePrefix()
	}
	a, ok := m.cursorAnnotation()
	if !ok || len(a.Replies) == 0 {
		return nil, first
	}
	msgs := a.Messages()
	if a.Open() {
		msgs = msgs[:len(msgs)-1]
	}
	return m.viewThread(first, msgs, m.annot.expanded[m.expandedKey(a)]).rows, m.messagePrefix(first, len(msgs), false)
}

// renderInput writes the annotation input with the thread it belongs to above it.
func (m Model) renderInput(b *strings.Builder) {
	rows, prefix := m.inputThread()
	m.writeAnnotationRows(b, " ", rows)
	line := " " + m.annotationRow(prefix, "") + m.annot.input.View()
	// strip textinput's unstyled trailing padding so extendLineBg can re-pad with DiffBg
	line = strings.TrimRight(line, " ")
	b.WriteString(m.extendLineBg(line, m.resolver.Color(style.ColorKeyDiffPaneBg)) + "\n")
}

// toggleThread folds or unfolds the older answers of the thread under the cursor.
// Returns false when the cursor is not on a thread with something to fold.
func (m *Model) toggleThread() bool {
	if !m.cursorLineHasAnnotation() {
		return false
	}
	a, ok := m.cursorAnnotation()
	if !ok || len(m.threadOf(a).toggles) == 0 {
		return false
	}
	key := m.expandedKey(a)
	if m.annot.expanded[key] {
		delete(m.annot.expanded, key)
	} else {
		m.annot.expanded[key] = true
	}
	offset := m.layout.viewport.YOffset
	m.layout.viewport.SetContent(m.renderDiff())
	m.layout.viewport.SetYOffset(min(offset, m.cursorViewportY()))
	return true
}

// clickedToggle reports whether a viewport content row is a fold mark of the thread under the cursor.
func (m Model) clickedToggle(row int) bool {
	if !m.cursorLineHasAnnotation() {
		return false
	}
	a, ok := m.cursorAnnotation()
	return ok && m.threadOf(a).toggles[row-m.cursorViewportY()]
}
