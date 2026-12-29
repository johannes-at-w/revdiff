package ui

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/umputun/revdiff/app/annotation"
	"github.com/umputun/revdiff/app/diff"
)

const answersPollInterval = 500 * time.Millisecond

// noteAnswer is Claude's answer to a note as it was sent.
type noteAnswer struct {
	annotation.Annotation
	text string
}

// answersMsg carries the answers read from the answers directory and the number of files that held none.
type answersMsg struct {
	answers    []noteAnswer
	noted      []annotation.Annotation // notes Claude read without answering them
	unreadable int
}

func (msg answersMsg) empty() bool {
	return len(msg.answers) == 0 && len(msg.noted) == 0 && msg.unreadable == 0
}

// waitForAnswers returns a command that ends when the answers directory has files; nil without --review.
func (m Model) waitForAnswers() tea.Cmd {
	dir := m.cfg.answersDir
	if dir == "" {
		return nil
	}
	return func() tea.Msg {
		for {
			if msg := readAnswers(dir); !msg.empty() {
				return msg
			}
			time.Sleep(answersPollInterval)
		}
	}
}

// readAnswers takes the files of dir in name order and deletes each one. Dotfiles are answers still being written.
func readAnswers(dir string) answersMsg {
	var msg answersMsg
	entries, err := os.ReadDir(dir)
	if err != nil {
		return msg
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		content, err := os.ReadFile(path) //nolint:gosec // the directory is of the caller's own --review
		if err != nil || os.Remove(path) != nil {
			continue
		}
		var reply annotation.Reply
		if err = json.Unmarshal(content, &reply); err != nil {
			log.Printf("[WARN] %s: %v", path, err)
			msg.unreadable++
			continue
		}
		notes, err := annotation.Parse(strings.NewReader(reply.Notes))
		if err != nil {
			log.Printf("[WARN] %s: %v", path, err)
			msg.unreadable++
			continue
		}
		if reply.Answer == "" {
			msg.noted = append(msg.noted, notes...)
			continue
		}
		for _, note := range notes {
			msg.answers = append(msg.answers, noteAnswer{Annotation: note, text: diff.SanitizeCommitText(reply.Answer)})
		}
	}
	return msg
}

func (m Model) handleAnswers(msg answersMsg) (tea.Model, tea.Cmd) {
	m.annot.pendingAnswers.answers = append(m.annot.pendingAnswers.answers, msg.answers...)
	m.annot.pendingAnswers.noted = append(m.annot.pendingAnswers.noted, msg.noted...)
	m.annot.pendingAnswers.unreadable += msg.unreadable
	m.applyAnswers()
	return m, m.waitForAnswers()
}

// applyAnswers adds the waiting answers to their threads, keeps the cursor on its screen row and reports in the status bar.
// Does nothing while an annotation is typed or a delete waits for its confirmation; the callers that end those states call it again.
func (m *Model) applyAnswers() {
	waiting := m.annot.pendingAnswers
	if m.annot.annotating || m.annot.deletePending || waiting.empty() {
		return
	}
	m.annot.pendingAnswers = answersMsg{}
	m.flushWheelPending()
	screenRow := m.cursorScreenRow()

	var placed []string
	dropped, reveal := 0, false
	at, onThread := m.cursorAnnotation()
	for _, a := range waiting.answers {
		if !m.store.Answer(a.Annotation, a.text) {
			dropped++
			continue
		}
		where := "the file note"
		if a.Line > 0 {
			where = fmt.Sprintf("line %d", a.Line)
		}
		if a.File != m.file.name {
			where += " of " + filepath.Base(a.File)
		}
		placed = append(placed, where)
		reveal = reveal || (onThread && at.File == a.File && at.Line == a.Line && at.Type == a.Type)
	}

	m.store.MarkNoted(waiting.noted)

	if m.repaintNotes(screenRow) && reveal {
		m.revealLastMessage()
	}

	var hints []string
	if len(placed) > 0 {
		hints = append(hints, "Answer on "+strings.Join(placed, ", "))
	}
	if dropped > 0 {
		hints = append(hints, fmt.Sprintf("dropped %d for a deleted note", dropped))
	}
	if waiting.unreadable > 0 {
		hints = append(hints, fmt.Sprintf("dropped %d unreadable", waiting.unreadable))
	}
	if len(hints) > 0 {
		m.output.hint = strings.Join(hints, "; ")
	}
}

func (m Model) cursorScreenRow() int {
	return m.cursorViewportY() - m.layout.viewport.YOffset
}

// repaintNotes redraws the diff after notes changed their height and puts the cursor back on screenRow.
// Returns false, drawing nothing, while the pane shows a file-list notice.
func (m *Model) repaintNotes(screenRow int) bool {
	if m.showsFilesNotice() {
		return false
	}
	m.layout.viewport.SetContent(m.renderDiff())
	m.layout.viewport.SetYOffset(m.cursorViewportY() - screenRow)
	return true
}

// KeepAnswers stores the answers that still wait for the user to finish typing, for an exit in the middle of a note.
func (m Model) KeepAnswers() {
	for _, a := range m.annot.pendingAnswers.answers {
		m.store.Answer(a.Annotation, a.text)
	}
}

// revealLastMessage scrolls down until the end of the cursor's thread shows, but never past the start of its last message.
func (m *Model) revealLastMessage() {
	a, ok := m.cursorAnnotation()
	if !ok {
		return
	}
	top := m.cursorViewportY()
	if !m.cursorLineHasAnnotation() {
		top += m.wrappedLineCount(m.nav.diffCursor)
	}
	msgs := a.Messages()
	last := len(msgs) - 1
	end := top + len(m.threadOf(a).rows)
	start := end - len(m.annotationVisualRows(m.messagePrefix(m.threadPrefix(a), last, msgs[last].Claude), msgs[last].Text))
	if offset := min(start, end-m.layout.viewport.Height); offset > m.layout.viewport.YOffset {
		m.layout.viewport.SetYOffset(offset)
	}
}
