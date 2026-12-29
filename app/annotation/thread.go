package annotation

import (
	"slices"
	"strings"
)

// Author tags start each message of a thread in the output format.
const (
	userTag   = "[you] "
	claudeTag = "[claude] "
)

// Message is one entry of a thread.
type Message struct {
	Claude bool // written by Claude, false for the user
	Text   string
}

// Messages returns the whole thread: Comment as the user's first message, then Replies.
func (a Annotation) Messages() []Message {
	return append([]Message{{Text: a.Comment}}, a.Replies...)
}

// Open reports whether the last message is the user's.
func (a Annotation) Open() bool {
	return len(a.Replies) == 0 || !a.Replies[len(a.Replies)-1].Claude
}

// Answered reports whether the thread holds a message from Claude.
func (a Annotation) Answered() bool {
	for _, r := range a.Replies {
		if r.Claude {
			return true
		}
	}
	return false
}

// Delivery is what happened to the open message since the last O.
type Delivery int

const (
	NotSent Delivery = iota // new, edited since, or answered
	Waiting                 // sent, Claude has not come back to it
	Noted                   // sent, read by Claude without an answer
)

// Delivery returns the state of the open message.
func (a Annotation) Delivery() Delivery {
	switch {
	case !a.Open() || !a.delivered || a.sent != a.Draft():
		return NotSent
	case a.noted:
		return Noted
	default:
		return Waiting
	}
}

// Draft returns the user's last message while the thread is open, empty when the next message is a new reply.
func (a Annotation) Draft() string {
	if !a.Open() {
		return ""
	}
	if n := len(a.Replies); n > 0 {
		return a.Replies[n-1].Text
	}
	return a.Comment
}

// setDraft replaces the user's last message; the thread must be open.
func (a *Annotation) setDraft(text string) {
	if n := len(a.Replies); n > 0 {
		a.Replies[n-1].Text = text
		return
	}
	a.Comment = text
}

// Say stores the user's message: a new annotation, a new text for the last message of an open thread, or a reply to an answer.
func (s *Store) Say(a Annotation) {
	a.Comment = strings.TrimRight(a.Comment, "\n") // Parse drops them too, and Answer compares the two texts
	i, ok := s.find(a.File, a.Line, a.Type)
	if !ok {
		s.Add(a)
		return
	}
	cur := &s.annotations[a.File][i]
	switch {
	case len(cur.Replies) == 0:
		cur.Comment, cur.EndLine = a.Comment, a.EndLine
	case cur.Open():
		cur.setDraft(a.Comment)
	default:
		cur.Replies = append(cur.Replies, Message{Text: a.Comment})
	}
	if a.EndLine > 0 {
		cur.EndLine = a.EndLine
	}
}

// MarkSent records the open messages as delivered to Claude, so that Answer can tell them from later edits.
func (s *Store) MarkSent() {
	for _, anns := range s.annotations {
		for i := range anns {
			if a := &anns[i]; a.Open() && (!a.delivered || a.sent != a.Draft()) {
				a.sent, a.delivered, a.noted = a.Draft(), true, false
			}
		}
	}
}

// Answer adds text as Claude's message below the open message of note, a record from FormatOpen.
// A draft that differs from that message was written later and stays open below the answer.
// Returns false when the thread is gone, or was replaced by a note that was never sent.
func (s *Store) Answer(note Annotation, text string) bool {
	i, ok := s.find(note.File, note.Line, note.Type)
	if !ok {
		return false
	}
	cur := &s.annotations[note.File][i]
	asked, answer := note.Draft(), Message{Claude: true, Text: text}
	if len(cur.Replies) == 0 && !cur.delivered {
		return false
	}
	switch draft := cur.Draft(); {
	case !cur.Open() || draft == asked:
		cur.Replies = append(cur.Replies, answer)
	case slices.Contains(cur.Messages()[:len(cur.Replies)], Message{Text: asked}):
		cur.Replies = append(cur.Replies[:len(cur.Replies)-1], answer, Message{Text: draft})
	default:
		cur.setDraft(asked)
		cur.Replies = append(cur.Replies, answer, Message{Text: draft})
	}
	if cur.sent == asked {
		cur.sent, cur.delivered, cur.noted = "", false, false
	}
	return true
}

// MarkNoted records that Claude read the notes in sent, records from FormatOpen, without answering them.
func (s *Store) MarkNoted(sent []Annotation) {
	for _, a := range sent {
		if i, ok := s.find(a.File, a.Line, a.Type); ok {
			cur := &s.annotations[a.File][i]
			cur.noted = cur.noted || (cur.delivered && cur.sent == a.Draft())
		}
	}
}

// OpenCount returns the number of open threads.
func (s *Store) OpenCount() int {
	n := 0
	for _, anns := range s.annotations {
		for _, a := range anns {
			if a.Open() {
				n++
			}
		}
	}
	return n
}

// FormatOpen is FormatOutput limited to the open threads.
func (s *Store) FormatOpen() string {
	return s.format(Annotation.Open)
}

// cutAuthor splits a thread line into its author and text; ok is false for a line without an author tag.
func cutAuthor(line string) (msg Message, ok bool) {
	if text, found := strings.CutPrefix(line, userTag); found {
		return Message{Text: text}, true
	}
	if text, found := strings.CutPrefix(line, claudeTag); found {
		return Message{Claude: true, Text: text}, true
	}
	return Message{}, false
}

// reservedLine reports whether a body line, indented or not, starts like a record header or an author tag.
func reservedLine(line string) bool {
	line = strings.TrimLeft(line, " ")
	_, tagged := cutAuthor(line)
	return tagged || strings.HasPrefix(line, "## ")
}

// Reply is what Claude sends back for notes it received: an answer to them, or an empty Answer when it only read them.
type Reply struct {
	Notes  string // records as FormatOpen wrote them
	Answer string
}
