package ui

import (
	"fmt"
	"log"

	tea "github.com/charmbracelet/bubbletea"
)

// outputState holds the O in-session output flush state. hint is a status-bar
// message cleared on the next key press, mirroring reloadState.hint.
type outputState struct {
	hint    string // transient status-bar message; cleared on next key press
	flushed bool   // an O flush wrote the -o file this session
}

type postFlushFinishedMsg struct {
	err         error
	successHint string
	failureHint string
}

// handleFlushOutput exports the current annotations through the configured
// output file and/or post-flush command without exiting. The store is never
// mutated, so annotations persist in-session and can be re-flushed. Feedback
// is reported through output.hint.
func (m Model) handleFlushOutput() (tea.Model, tea.Cmd) {
	n := m.store.OpenCount()
	if n == 0 && m.store.Count() > 0 {
		m.output.hint = "Every note is answered, nothing new to send"
		return m, nil
	}
	if n == 0 {
		m.output.hint = "No annotations to flush"
		return m, nil
	}
	if m.cfg.outputPath == "" && m.postFlushHook == nil {
		m.output.hint = "Output flush requires -o/--output or --post-flush-command"
		return m, nil
	}
	noun := "annotations"
	if n == 1 {
		noun = "annotation"
	}

	var content, writtenHint string
	if m.cfg.outputPath != "" {
		var err error
		content, err = m.store.WriteFile(m.cfg.outputPath)
		if err != nil {
			log.Printf("[WARN] flush annotations to output: %v", err)
			m.output.hint = "Flush failed"
			return m, nil
		}
		m.output.flushed = true
		writtenHint = fmt.Sprintf("Wrote %d %s to output file", n, noun)
	} else {
		content = m.store.FormatOpen()
	}

	screenRow := m.cursorScreenRow()
	m.store.MarkSent()
	if m.cfg.answersDir != "" {
		m.repaintNotes(screenRow)
		writtenHint = fmt.Sprintf("Sent %d %s to Claude", n, noun)
	}

	if m.postFlushHook == nil {
		m.output.hint = writtenHint
		return m, nil
	}

	runningHint := fmt.Sprintf("Running post-flush command with %d %s", n, noun)
	successHint := fmt.Sprintf("Ran post-flush command with %d %s", n, noun)
	failureHint := "Post-flush command failed"
	if writtenHint != "" {
		runningHint = writtenHint + "; running post-flush command"
		successHint = writtenHint + " and ran post-flush command"
		failureHint = writtenHint + "; post-flush command failed"
	}
	cmd := m.postFlushHook.Prepare(content)
	m.output.hint = runningHint
	return m, tea.ExecProcess(cmd, func(runErr error) tea.Msg {
		return postFlushFinishedMsg{
			err:         runErr,
			successHint: successHint,
			failureHint: failureHint,
		}
	})
}

func (m Model) handlePostFlushFinished(msg postFlushFinishedMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	// restore the current tracking state, not the startup flag (see handleEditorFinished)
	if m.mouseTracking {
		cmd = tea.EnableMouseCellMotion
	}
	if msg.err != nil {
		log.Printf("[WARN] post-flush command failed: %v", msg.err)
		m.output.hint = msg.failureHint
		return m, cmd
	}
	m.output.hint = msg.successHint
	return m, cmd
}
