package ui

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/umputun/revdiff/app/annotation"
	"github.com/umputun/revdiff/app/diff"
	"github.com/umputun/revdiff/app/keymap"
	"github.com/umputun/revdiff/app/ui/style"
)

// annotKeyFile is the lookup key for file-level annotations in wrappedAnnotationLineCount.
const annotKeyFile = "file"

// annotRuleGlyph is the block-quote rule that starts every annotation row when a marker is set.
const annotRuleGlyph = "▎"

// annotRule returns the cached rule that starts every annotation row, empty for an empty marker.
func (m Model) annotRule() string {
	return m.cfg.annotRule
}

// annotPrefix returns the cached annotation line prefix (marker + space).
func (m Model) annotPrefix() string {
	return m.cfg.annotPrefix
}

// annotFilePrefix returns the cached file-level annotation prefix (marker + " file: ").
func (m Model) annotFilePrefix() string {
	return m.cfg.annotFilePrefix
}

// annotCharLimit caps annotation text length. sized for multi-item lists and
// small pasted data slices, not for full-document content.
const annotCharLimit = 8000

// hunkKeywordRe matches whole-word "hunk" (case-insensitive).
// "block" was removed as it triggers false positives in casual usage (e.g., "this code block is fine").
var hunkKeywordRe = regexp.MustCompile(`(?i)\bhunk\b`)

// newAnnotationInput creates and focuses a text input for annotation editing.
// prefixWidth accounts for the visible prefix characters (cursor col + emoji + label + margin).
func (m *Model) newAnnotationInput(placeholder string, prefixWidth int) (textinput.Model, tea.Cmd) {
	ti := textinput.New()
	ti.Placeholder = placeholder
	// static cursor, set before Focus so no blink command is scheduled. the input is painted
	// inside renderDiff, so a blink could only become visible by re-rendering every diff line
	// (~7us per line) twice a second for a session that is otherwise idle. a static cursor is
	// what the user already sees between blinks on a large diff.
	ti.Cursor.SetMode(cursor.CursorStatic)
	cmd := ti.Focus()
	ti.CharLimit = annotCharLimit
	ti.Width = max(10, m.diffContentWidth()-prefixWidth)

	// set DiffBg on all textinput sub-styles so View() output inherits the pane background.
	// wrapping View() externally doesn't work because lipgloss Render emits \033[0m resets.
	inputStyle := m.resolver.Style(style.StyleKeyAnnotInputText)
	ti.PromptStyle = inputStyle
	ti.TextStyle = inputStyle
	cursorStyle := m.resolver.Style(style.StyleKeyAnnotInputCursor)
	ti.Cursor.TextStyle = cursorStyle
	ti.Cursor.Style = cursorStyle
	ti.PlaceholderStyle = m.resolver.Style(style.StyleKeyAnnotInputPlaceholder)

	return ti, cmd
}

// startAnnotation enters annotation input mode for the current cursor line.
func (m *Model) startAnnotation() tea.Cmd {
	m.clearPendingInputState()
	m.annot.fileAnnotating = false
	dl, ok := m.cursorDiffLine()
	if !ok || dl.ChangeType == diff.ChangeDivider {
		return nil
	}
	// prevent annotating hidden or placeholder removed lines in collapsed mode
	hunks := m.findHunks()
	if m.isCollapsedHidden(m.nav.diffCursor, hunks) {
		return nil
	}
	if m.isDeleteOnlyPlaceholder(m.nav.diffCursor, hunks) {
		return nil
	}

	editorKey := m.editorKeyDisplay()
	placeholder := "annotation..."
	if editorKey != "" {
		placeholder = fmt.Sprintf("annotation... (%s for editor)", editorKey)
	}

	// pre-fill with existing annotation if one exists. multi-line comments are
	// NOT set via ti.SetValue because textinput's sanitizer collapses \n to
	// space; instead, stash the original in existingMultiline and hint at it
	// via the placeholder so the editor key can seed the editor from it and
	// Enter with empty input preserves it unchanged.
	lineNum := m.diffLineNum(dl)
	var preFill, existingMultiline string
	for _, a := range m.store.Get(m.file.name) {
		if a.Line != lineNum || a.Type != string(dl.ChangeType) {
			continue
		}
		if strings.Contains(a.Draft(), "\n") {
			existingMultiline = a.Draft()
			placeholder = m.multiLinePlaceholder()
		} else {
			preFill = a.Draft()
		}
		break
	}

	_, prefix := m.inputThread()
	ti, cmd := m.newAnnotationInput(placeholder, 3+lipgloss.Width(m.annotRule())+lipgloss.Width(prefix)) // cursor col + rule + annotation prefix + border margin
	if preFill != "" {
		ti.SetValue(preFill)
	}

	m.annot.input = ti
	m.annot.annotating = true
	m.annot.existingMultiline = existingMultiline
	m.ensureAnnotationInputVisible()
	return cmd
}

// ensureAnnotationInputVisible scrolls the viewport so the annotation input
// row is visible. the input is rendered below the diff line and its thread, so keeping
// the cursor line visible is not always sufficient when cursor is on the last
// visible row.
func (m *Model) ensureAnnotationInputVisible() {
	if !m.annot.annotating || m.layout.viewport.Height <= 0 {
		return
	}
	rows, _ := m.inputThread()
	inputY := len(rows)
	if !m.annot.fileAnnotating {
		if m.nav.diffCursor < 0 || m.nav.diffCursor >= len(m.file.lines) {
			return
		}
		inputY += m.cursorViewportY()
		if !m.annot.cursorOnAnnotation {
			inputY += m.wrappedLineCount(m.nav.diffCursor)
		}
		m.layout.viewport.SetContent(m.renderDiff()) // SetYOffset clamps to the content, which must hold the input row
	}
	switch {
	case inputY < m.layout.viewport.YOffset:
		m.layout.viewport.SetYOffset(inputY)
	case inputY >= m.layout.viewport.YOffset+m.layout.viewport.Height:
		m.layout.viewport.SetYOffset(inputY - m.layout.viewport.Height + 1)
	}
}

// startFileAnnotation enters annotation input mode for a file-level annotation (Line=0).
func (m *Model) startFileAnnotation() tea.Cmd {
	m.clearPendingInputState()
	if m.file.name == "" {
		return nil
	}
	m.nav.diffCursor = -1 // position cursor on the file annotation line
	m.annot.fileAnnotating = true

	editorKey := m.editorKeyDisplay()
	placeholder := "file-level annotation..."
	if editorKey != "" {
		placeholder = fmt.Sprintf("file-level annotation... (%s for editor)", editorKey)
	}

	// pre-fill with existing file-level annotation if one exists. multi-line
	// comments bypass ti.SetValue (textinput sanitizer flattens \n to space);
	// instead stash in existingMultiline so the editor key can seed and Enter
	// with empty input preserves it unchanged.
	var preFill, existingMultiline string
	for _, a := range m.store.Get(m.file.name) {
		if a.Line != 0 {
			continue
		}
		if strings.Contains(a.Draft(), "\n") {
			existingMultiline = a.Draft()
			placeholder = m.multiLinePlaceholder()
		} else {
			preFill = a.Draft()
		}
		break
	}

	_, prefix := m.inputThread()
	ti, cmd := m.newAnnotationInput(placeholder, 3+lipgloss.Width(m.annotRule())+lipgloss.Width(prefix)) // cursor col + rule + file annotation prefix + border margin
	if preFill != "" {
		ti.SetValue(preFill)
	}

	m.annot.input = ti
	m.annot.annotating = true
	m.annot.existingMultiline = existingMultiline
	m.layout.viewport.GotoTop()
	m.ensureAnnotationInputVisible()
	return cmd
}

// saveAnnotation saves the current text input as an annotation on the cursor line.
// Thin wrapper around saveComment that reads model state for the current target.
func (m *Model) saveAnnotation() {
	text := m.annot.input.Value()
	if text == "" {
		m.cancelAnnotation()
		return
	}

	if m.annot.fileAnnotating {
		m.saveComment(text, m.file.name, true, 0, "")
		return
	}

	dl, ok := m.cursorDiffLine()
	if !ok {
		m.cancelAnnotation()
		return
	}
	m.saveComment(text, m.file.name, false, m.diffLineNum(dl), string(dl.ChangeType))
}

// saveComment persists the annotation text for the explicitly provided target.
// Target fields are taken as arguments (not read from model state) so the
// Enter-key path and the editor-finished path can both use it without
// temporal coupling on cursor position or current file. Hunk-end detection for
// line-level saves re-derives the diffLines index from the (line, changeType)
// pair so cursor movement during an external editor session does not skew the
// range; when fileName matches the currently loaded file, m.file.lines is
// scanned, otherwise EndLine expansion is skipped (no hunk context available).
func (m *Model) saveComment(text, fileName string, fileLevel bool, line int, changeType string) {
	if text == "" {
		m.cancelAnnotation()
		return
	}

	if fileLevel {
		a := annotation.Annotation{File: fileName, Line: 0, Type: "", Comment: text}
		m.store.Say(a)
		delete(m.annot.expanded, m.expandedKey(a))
		m.annot.annotating = false
		m.annot.fileAnnotating = false
		m.annot.existingMultiline = ""
		m.nav.diffCursor = -1 // position cursor on the file annotation line
		m.tree.RefreshFilter(m.annotatedFiles())
		m.layout.viewport.SetContent(m.renderDiff())
		m.layout.viewport.GotoTop()
		return
	}

	a := annotation.Annotation{File: fileName, Line: line, Type: changeType, Comment: text}
	if hunkKeywordRe.MatchString(text) && fileName == m.file.name {
		// re-derive the diff-line index from (line, changeType) so hunk-end
		// detection survives cursor drift during an external editor session.
		// only scan when the captured file still matches the loaded one —
		// otherwise m.file.lines describes a different file and would mislead.
		for i, dl := range m.file.lines {
			if string(dl.ChangeType) != changeType {
				continue
			}
			if m.diffLineNum(dl) != line {
				continue
			}
			if endLine := m.hunkEndLine(i); endLine > line {
				a.EndLine = endLine
			}
			break
		}
	}
	m.store.Say(a)
	delete(m.annot.expanded, m.expandedKey(a))
	m.annot.annotating = false
	m.annot.fileAnnotating = false // defensive hygiene: parity with file-level branch
	m.annot.existingMultiline = ""
	m.tree.RefreshFilter(m.annotatedFiles())
	// sync scroll so a newly added multi-row annotation stays visible when the
	// cursor sits near the bottom of the viewport.
	m.syncViewportToCursor()
}

// cancelAnnotation exits annotation input mode without saving.
func (m *Model) cancelAnnotation() {
	m.annot.annotating = false
	m.annot.fileAnnotating = false
	m.annot.existingMultiline = ""
	m.layout.viewport.SetContent(m.renderDiff())
}

// requestDelete deletes the annotation under the cursor, after a confirmation when Claude answered in it.
func (m *Model) requestDelete() tea.Cmd {
	if a, ok := m.cursorAnnotation(); ok && a.Answered() && m.cursorLineHasAnnotation() && !m.cfg.noStatusBar {
		m.annot.deletePending = true
		m.output.hint = "Delete the whole thread with its answers? Press y to confirm, any other key to cancel"
		return nil
	}
	return m.deleteAnnotation()
}

// handlePendingDelete finishes requestDelete: y deletes the thread, any other key keeps it.
func (m Model) handlePendingDelete(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.annot.deletePending = false
	var cmd tea.Cmd
	if msg.String() == "y" {
		cmd = m.deleteAnnotation()
	}
	m.applyAnswers()
	return m, cmd
}

// deleteFileAnnotation removes the file-level annotation and adjusts cursor position.
func (m *Model) deleteFileAnnotation() tea.Cmd {
	if !m.store.Delete(m.file.name, 0, "") {
		return nil
	}
	m.clearPendingJumps() // clear before refreshFilter which may trigger file load
	m.skipInitialDividers()

	m.tree.RefreshFilter(m.annotatedFiles())

	if newFile := m.tree.SelectedFile(); newFile != "" && newFile != m.file.name {
		return m.requestFileDiff(newFile)
	}

	m.syncViewportToCursor()
	return nil
}

// deleteAnnotation removes the annotation on the current cursor line if one exists.
// handles both file-level annotations (cursor at -1) and regular line annotations.
// only works when cursor is on the annotation sub-line (cursorOnAnnotation=true) or file annotation line.
// returns a command to load the new file if the tree selection changed after filter refresh.
func (m *Model) deleteAnnotation() tea.Cmd {
	if m.cursorOnFileAnnotationLine() {
		return m.deleteFileAnnotation()
	}

	if !m.annot.cursorOnAnnotation {
		return nil
	}

	dl, ok := m.cursorDiffLine()
	if !ok || dl.ChangeType == diff.ChangeDivider {
		return nil
	}

	lineNum := m.diffLineNum(dl)
	if m.store.Delete(m.file.name, lineNum, string(dl.ChangeType)) {
		m.clearPendingJumps() // clear before refreshFilter which may trigger file load
		m.annot.cursorOnAnnotation = false
		m.tree.RefreshFilter(m.annotatedFiles())

		// if filter moved cursor to a different file, load the new selection
		if newFile := m.tree.SelectedFile(); newFile != "" && newFile != m.file.name {
			return m.requestFileDiff(newFile)
		}

		m.syncViewportToCursor()
	}
	return nil
}

// editorKeyDisplay returns the display name for the open_editor binding
// (e.g. "Ctrl+E") for use in placeholder text. Returns empty when unbound.
// Filters out chord bindings since they don't fire during annotation input.
func (m Model) editorKeyDisplay() string {
	keys := m.keymap.KeysFor(keymap.ActionOpenEditor)
	var single []string
	for _, k := range keys {
		if strings.Index(k, ">") <= 0 {
			single = append(single, m.displayKeyName(k))
		}
	}
	return strings.Join(single, " / ")
}

func (m Model) multiLinePlaceholder() string {
	if key := m.editorKeyDisplay(); key != "" {
		return fmt.Sprintf("[existing multi-line — %s to edit]", key)
	}
	return "[existing multi-line]"
}

// handleAnnotateKey handles key messages during annotation input mode.
func (m Model) handleAnnotateKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter:
		m.saveAnnotation()
		m.applyAnswers()
		return m, nil
	case tea.KeyEsc:
		m.cancelAnnotation()
		m.applyAnswers()
		return m, nil
	default:
		if m.keymap.Resolve(msg.String()) == keymap.ActionOpenEditor {
			cmd := m.openEditor()
			return m, cmd
		}
		var cmd tea.Cmd
		m.annot.input, cmd = m.annot.input.Update(msg)
		m.layout.viewport.SetContent(m.renderDiff()) // re-render so typed characters are visible immediately
		m.ensureAnnotationInputVisible()             // the wheel may have scrolled it away
		return m, cmd
	}
}

// sendKeySequences are the two ways a terminal reports Shift+Enter and Ctrl+Enter, printed the way Bubble Tea prints a sequence it does not know.
var sendKeySequences = []string{
	fmt.Sprintf("?CSI%+v?", []byte("27;2;13~")),
	fmt.Sprintf("?CSI%+v?", []byte("13;2u")),
	fmt.Sprintf("?CSI%+v?", []byte("27;5;13~")),
	fmt.Sprintf("?CSI%+v?", []byte("13;5u")),
}

func isSendKey(msg tea.Msg) bool {
	s, ok := msg.(fmt.Stringer)
	return ok && slices.Contains(sendKeySequences, s.String())
}

// saveAndSend saves the annotation being typed and sends the notes as O does. An empty input only closes.
func (m Model) saveAndSend() (tea.Model, tea.Cmd) {
	empty := m.annot.input.Value() == "" && m.annot.existingMultiline == ""
	m.saveAnnotation()
	m.applyAnswers()
	if empty {
		return m, nil
	}
	return m.handleFlushOutput()
}

// cursorLineHasAnnotation checks if the cursor is on a deletable annotation line.
// returns true only when cursor is on the file annotation line or on an annotation sub-line.
func (m Model) cursorLineHasAnnotation() bool {
	return m.cursorOnFileAnnotationLine() || m.annot.cursorOnAnnotation
}

// hasFileAnnotation checks if the current file has a file-level annotation (Line=0).
func (m Model) hasFileAnnotation() bool {
	for _, a := range m.store.Get(m.file.name) {
		if a.Line == 0 {
			return true
		}
	}
	return false
}

// cursorOnFileAnnotationLine returns true if the diff cursor is on the file-level annotation line.
func (m Model) cursorOnFileAnnotationLine() bool {
	return m.nav.diffCursor == -1 && m.hasFileAnnotation()
}

// diffLineNum returns the display line number for a diff line.
func (m Model) diffLineNum(dl diff.DiffLine) int {
	if dl.ChangeType == diff.ChangeRemove {
		return dl.OldNum
	}
	return dl.NewNum
}

// hunkEndLine returns the display line number of the last line in the change hunk
// containing diffLines[idx]. only walks forward through lines of the same change type
// as the starting line, so both start and end use the same number space (old or new).
// returns 0 if idx is not inside a change hunk.
func (m Model) hunkEndLine(idx int) int {
	if idx < 0 || idx >= len(m.file.lines) {
		return 0
	}
	dl := m.file.lines[idx]
	if dl.ChangeType != diff.ChangeAdd && dl.ChangeType != diff.ChangeRemove {
		return 0
	}

	// walk forward from idx to find the last contiguous line of the same change type
	startType := dl.ChangeType
	last := idx
	for i := idx + 1; i < len(m.file.lines); i++ {
		if m.file.lines[i].ChangeType != startType {
			break
		}
		last = i
	}
	return m.diffLineNum(m.file.lines[last])
}

// annotCacheKey is the lookup key for annotationState.rowCache. fields are
// the comparable inputs to the wrap+style pipeline: cache hits require all
// three to match. width self-invalidates: a different pane width produces a
// different key and triggers a fresh compute. field order matches the
// (prefix, body, width) API convention used by annotationVisualRows and
// composeAnnotationRows.
type annotCacheKey struct {
	prefix, body string
	width        int
}

// annotationPrefixBody resolves the (prefix, body) pair for the annotation
// identified by key. file-level annotations (key == annotKeyFile) get the
// file-level prefix; line-level annotations get the line prefix. returns ("", "")
// when no annotation matches the key.
func (m Model) annotationPrefixBody(key string) (prefix, body string) {
	for _, a := range m.store.Get(m.file.name) {
		if key == annotKeyFile && a.Line == 0 {
			return m.annotFilePrefix(), a.Comment
		}
		if key != annotKeyFile && m.annotationKey(a.Line, a.Type) == key {
			return m.annotPrefix(), a.Comment
		}
	}
	return "", ""
}

// annotationVisualRows is the single source of truth for how an annotation is
// painted: it returns the fully-styled visual rows for (prefix, body) at the
// current pane width. wrappedAnnotationLineCount uses len() of this; the
// painter iterates these rows directly. results are memoized on rowCache;
// invalidation is the caller's responsibility (handleFileLoaded, applyTheme,
// cancelThemeSelect). pointer receiver is mandatory: the method writes to
// m.annot.rowCache and the consistency with invalidateRenderCaches protects
// against future LRU/slice replacements that would silently no-op on a value
// receiver.
func (m *Model) annotationVisualRows(prefix, body string) []string {
	// 1 for cursor column; clamp to wrapMinContent so the cache key normalizes
	// tiny-pane widths that all produce identical no-wrap output.
	wrapW := max(m.diffContentWidth()-1, wrapMinContent)
	body = strings.ReplaceAll(body, "\t", m.cfg.tabSpaces) // a tab has no width for the wrap, but takes columns on screen
	key := annotCacheKey{prefix: prefix, body: body, width: wrapW}
	if rows, ok := m.annot.rowCache[key]; ok {
		return rows
	}
	rows := m.composeAnnotationRows(prefix, body, wrapW)
	m.annot.rowCache[key] = rows
	return rows
}

// composeAnnotationRows builds the styled visual rows for an annotation.
// splits body on "\n" into logical lines, applies prefix on row 0 and a matching-width
// plain-space indent on continuation rows so body columns line up, starts each row
// with annotRule (none for an empty marker), and wraps each visual row in AnnotationInline.
//
// IMPORTANT: the returned rows bake in the resolver's AnnotationInline styling
// envelope. applyTheme rebuilds the resolver — invalidation of rowCache on
// applyTheme is load-bearing. anyone adding a runtime color toggle that affects
// AnnotationInline MUST also invalidate the cache.
func (m Model) composeAnnotationRows(prefix, body string, wrapW int) []string {
	rule := m.annotRule()
	indent := strings.Repeat(" ", lipgloss.Width(prefix))
	var rows []string
	for i, segment := range strings.Split(body, "\n") {
		lead := indent
		if i == 0 {
			lead = prefix
		}
		for _, line := range m.wrapAnnotationSegment(lead, segment, wrapW-lipgloss.Width(rule)) {
			text, found := strings.CutPrefix(line, lead)
			if !found {
				rows = append(rows, m.annotationRow("", line))
				continue
			}
			rows = append(rows, m.annotationRow(lead, text))
		}
	}
	return rows
}

// annotationRow styles one annotation row in italics, with the icon in lead upright.
func (m Model) annotationRow(lead, text string) string {
	if icon := strings.TrimSuffix(strings.TrimSpace(lead), " file:"); icon != "" && icon != "file:" {
		lead = strings.Replace(lead, icon, "\033[23m"+icon+"\033[3m", 1)
	}
	return m.renderer.AnnotationInline(m.annotRule() + lead + text)
}

// wrapAnnotationSegment wraps one logical line at wrapW, hanging continuation rows under the text after lead.
func (m Model) wrapAnnotationSegment(lead, segment string, wrapW int) []string {
	line := lead + segment
	if wrapW < wrapMinContent || lipgloss.Width(line) <= wrapW {
		return []string{line}
	}
	indent := strings.Repeat(" ", lipgloss.Width(lead))
	textW := wrapW - len(indent)
	if textW < wrapMinContent {
		return m.wrapContent(line, wrapW)
	}
	lines := m.wrapContent(segment, textW)
	lines[0] = lead + lines[0]
	for i := 1; i < len(lines); i++ {
		lines[i] = indent + lines[i]
	}
	return lines
}

// wrappedAnnotationLineCount returns the number of visual rows an annotation occupies.
// annotations always wrap at the pane width regardless of wrapMode.
// resolves (prefix, body) via annotationPrefixBody and defers to the chokepoint
// annotationVisualRows so the height query and the painter cannot drift apart.
// returns 1 when no annotation matches the key (preserves prior behavior). when an
// annotation exists with an empty body, the chokepoint produces a single prefix-only
// row, matching master's behavior for blank annotations preloaded via --annotations.
func (m *Model) wrappedAnnotationLineCount(key string) int {
	prefix, body := m.annotationPrefixBody(key)
	if prefix == "" && body == "" {
		return 1
	}
	line, changeType := 0, ""
	if key != annotKeyFile {
		num, typ, _ := strings.Cut(key, ":")
		line, _ = strconv.Atoi(num)
		changeType = typ
	}
	a, ok := m.annotationAt(line, changeType)
	if !ok || (len(a.Replies) == 0 && m.deliveryLabel(a) == "") {
		return len(m.annotationVisualRows(prefix, body))
	}
	if at, onIt := m.cursorAnnotation(); m.annot.annotating && onIt && at.Line == line && at.Type == changeType {
		rows, _ := m.inputThread()
		return len(rows) + 1
	}
	return len(m.threadOf(a).rows)
}

// hunkLineHeight returns the visual row count for a single diff line,
// including collapsed visibility, wrap, and inline annotation.
func (m Model) hunkLineHeight(idx int, hunks []int, annotationSet map[string]bool) int {
	if m.isCollapsedHidden(idx, hunks) {
		return 0
	}
	if m.isDeleteOnlyPlaceholder(idx, hunks) {
		return m.deletePlaceholderVisualHeight(idx)
	}
	h := m.wrappedLineCount(idx)
	dl := m.file.lines[idx]
	if dl.ChangeType != diff.ChangeDivider {
		key := m.annotationKey(m.diffLineNum(dl), string(dl.ChangeType))
		if annotationSet[key] {
			h += m.wrappedAnnotationLineCount(key)
		}
	}
	return h
}

// cursorViewportY computes the actual viewport Y position of the cursor,
// accounting for injected annotation lines and the file-level annotation line.
// in collapsed mode, hidden removed lines (those in non-expanded hunks) are not counted.
func (m Model) cursorViewportY() int {
	var hunks []int
	if m.modes.collapsed.enabled {
		hunks = m.findHunks()
	}
	return m.cursorViewportYUsing(hunks, m.buildAnnotationSet())
}

// cursorViewportYUsing is the same as cursorViewportY but accepts pre-built
// hunks and annotationSet to avoid redundant computation when the caller
// already has them (e.g. centerHunkInViewport).
func (m Model) cursorViewportYUsing(hunks []int, annotationSet map[string]bool) int {
	if m.file.name == "" || len(m.file.lines) == 0 {
		return max(0, m.nav.diffCursor)
	}

	fileAnnotationOffset := 0
	if m.hasFileAnnotation() {
		fileAnnotationOffset = m.wrappedAnnotationLineCount(annotKeyFile)
	}

	if m.nav.diffCursor == -1 {
		return 0
	}

	y := fileAnnotationOffset
	for i := 0; i < m.nav.diffCursor && i < len(m.file.lines); i++ {
		y += m.hunkLineHeight(i, hunks, annotationSet)
	}
	if m.annot.cursorOnAnnotation {
		y += m.wrappedLineCount(m.nav.diffCursor)
	}
	return y
}

// cursorVisualOffsets returns the top visual row for every diff line. Page
// motions build this index once so each cursor step can read its visual
// position in O(1) instead of rescanning all preceding lines.
func (m Model) cursorVisualOffsets(hunks []int, annotationSet map[string]bool) []int {
	offsets := make([]int, len(m.file.lines))
	y := 0
	if m.hasFileAnnotation() {
		y = m.wrappedAnnotationLineCount(annotKeyFile)
	}
	for i := range m.file.lines {
		offsets[i] = y
		y += m.hunkLineHeight(i, hunks, annotationSet)
	}
	return offsets
}

// cursorViewportYFromOffsets returns the current cursor's visual row from a
// pre-built line-offset index. offsets must come from cursorVisualOffsets for
// the current m.file.lines, and m.nav.diffCursor must be in [-1, len(offsets)).
func (m Model) cursorViewportYFromOffsets(offsets []int) int {
	if m.file.name == "" || len(offsets) == 0 {
		return max(0, m.nav.diffCursor)
	}
	if m.nav.diffCursor == -1 {
		return 0
	}
	y := offsets[m.nav.diffCursor]
	if m.annot.cursorOnAnnotation {
		y += m.wrappedLineCount(m.nav.diffCursor)
	}
	return y
}

// cursorVisualRange returns the top and bottom viewport Y coordinates the
// cursor currently occupies. when the cursor is on a diff row, bottom spans
// any wrap-continuation rows plus any injected annotation rows below it;
// when the cursor is on an annotation sub-line, bottom spans only the
// annotation rows (the diff row sits above top). callers keeping the cursor
// "visible" use this range to preserve the full logical extent, not just the
// top row.
func (m Model) cursorVisualRange() (top, bottom int) {
	var hunks []int
	if m.modes.collapsed.enabled {
		hunks = m.findHunks()
	}
	annotationSet := m.buildAnnotationSet()
	top = m.cursorViewportYUsing(hunks, annotationSet)
	h := max(m.cursorVisualHeight(hunks, annotationSet), 1)
	return top, top + h - 1
}

// rowOnAnnotationSubLine reports whether relRow (0-based, relative to the first
// visual row of the diff line at idx) targets the injected annotation sub-line
// below that diff line. h is the total visual height of the diff line (wrap rows
// plus any injected annotation rows). delete-only placeholders always return
// false because renderCollapsedDiff skips annotation rendering for them, even
// when the underlying removed line has an annotation.
func (m Model) rowOnAnnotationSubLine(idx, relRow, h int, hunks []int, annSet map[string]bool) bool {
	if m.isDeleteOnlyPlaceholder(idx, hunks) {
		return false
	}
	dl := m.file.lines[idx]
	if dl.ChangeType == diff.ChangeDivider {
		return false
	}
	key := m.annotationKey(m.diffLineNum(dl), string(dl.ChangeType))
	if !annSet[key] {
		return false
	}
	annRows := m.wrappedAnnotationLineCount(key)
	return annRows > 0 && relRow >= h-annRows
}

// visualRowToDiffLine maps a visual row within the diff viewport content back
// to a diff-line index. row is 0-based relative to the first visible content
// row of the viewport (caller must add YOffset and subtract any header rows).
// when the file has a file-level annotation, rows covered by that annotation
// map to idx=-1. the onAnnotation return value mirrors the semantics of
// m.annot.cursorOnAnnotation: true when the row falls on an injected
// annotation sub-line rather than the diff line (or its wrap-continuation)
// itself. this is the inverse of cursorVisualRange + cursorViewportYUsing.
//
// edge cases: empty m.file.lines returns (m.nav.diffCursor, false); row < 0
// returns (-1, false) when a file-level annotation is present, else
// (firstVisibleIdx, false); rows past the last line return the last valid
// index.
func (m Model) visualRowToDiffLine(row int) (idx int, onAnnotation bool) {
	if len(m.file.lines) == 0 {
		if m.hasFileAnnotation() && row >= 0 && row < m.wrappedAnnotationLineCount(annotKeyFile) {
			return -1, false
		}
		return m.nav.diffCursor, false
	}

	var hunks []int
	if m.modes.collapsed.enabled {
		hunks = m.findHunks()
	}
	annSet := m.buildAnnotationSet()

	running := 0
	if m.hasFileAnnotation() {
		fileRows := m.wrappedAnnotationLineCount(annotKeyFile)
		if row < fileRows {
			return -1, false
		}
		running = fileRows
	} else if row < 0 {
		// no file annotation, row above the top: pick the first visible line
		for i := range m.file.lines {
			if m.hunkLineHeight(i, hunks, annSet) > 0 {
				return i, false
			}
		}
		return 0, false
	}

	for i := range m.file.lines {
		h := m.hunkLineHeight(i, hunks, annSet)
		if h == 0 {
			continue
		}
		if row < running+h {
			return i, m.rowOnAnnotationSubLine(i, row-running, h, hunks, annSet)
		}
		running += h
	}
	// row past the last visible line: return the last visible line index
	for i := range slices.Backward(m.file.lines) {
		if m.hunkLineHeight(i, hunks, annSet) > 0 {
			return i, false
		}
	}
	return len(m.file.lines) - 1, false
}

// cursorVisualHeight returns the number of visual rows occupied by the cursor.
// branches, in order of evaluation:
//   - cursor on the file-level annotation line → file annotation's wrapped row count
//   - diffCursor out of range (empty or not loaded) → 1
//   - cursor on annotation sub-line of a divider (defensive; unreachable today) → 1
//   - cursor on annotation sub-line of a regular line → annotation's own wrapped row count
//   - cursor on the diff row → hunkLineHeight (wrap + injected annotation rows)
//
// hunks and annotationSet are supplied by the caller to avoid redundant
// computation when they are already built; both must describe the current file.
func (m Model) cursorVisualHeight(hunks []int, annotationSet map[string]bool) int {
	if m.cursorOnFileAnnotationLine() {
		return m.wrappedAnnotationLineCount(annotKeyFile)
	}
	if m.nav.diffCursor < 0 || m.nav.diffCursor >= len(m.file.lines) {
		return 1
	}
	dl := m.file.lines[m.nav.diffCursor]
	if m.annot.cursorOnAnnotation {
		if dl.ChangeType == diff.ChangeDivider {
			return 1
		}
		return m.wrappedAnnotationLineCount(m.annotationKey(m.diffLineNum(dl), string(dl.ChangeType)))
	}
	return m.hunkLineHeight(m.nav.diffCursor, hunks, annotationSet)
}

// buildAnnotationSet returns a set of annotation keys for the current file.
// excludes file-level annotations (Line=0) since they are rendered separately.
func (m Model) buildAnnotationSet() map[string]bool {
	annotations := m.store.Get(m.file.name)
	set := make(map[string]bool, len(annotations))
	for _, a := range annotations {
		if a.Line == 0 {
			continue
		}
		set[m.annotationKey(a.Line, a.Type)] = true
	}
	return set
}

// annotationKey creates a lookup key from line number and change type.
func (m Model) annotationKey(line int, changeType string) string {
	return fmt.Sprintf("%d:%s", line, changeType)
}
