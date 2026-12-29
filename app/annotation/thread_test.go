package annotation

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func note(text string) Annotation { return Annotation{File: "a.md", Line: 3, Type: "+", Comment: text} }

func texts(t *testing.T, s *Store) []string {
	t.Helper()
	anns := s.Get("a.md")
	require.Len(t, anns, 1)
	var out []string
	for _, msg := range anns[0].Messages() {
		who := "you: "
		if msg.Claude {
			who = "claude: "
		}
		out = append(out, who+msg.Text)
	}
	return out
}

func TestStore_Conversation(t *testing.T) {
	s := NewStore()
	s.Say(note("why?"))
	s.Say(note("why so?"))
	assert.Equal(t, []string{"you: why so?"}, texts(t, s), "an open note is edited in place")
	s.MarkSent()
	require.True(t, s.Answer(note("why so?"), "because"))
	assert.Zero(t, s.OpenCount())
	assert.Empty(t, s.FormatOpen())
	s.Say(note("ok, do it"))
	s.Say(note("ok, do it now"))
	assert.Equal(t, []string{"you: why so?", "claude: because", "you: ok, do it now"}, texts(t, s))
	assert.Equal(t, "## a.md:3 (+)\n[you] why so?\n[claude] because\n[you] ok, do it now\n", s.FormatOpen())
}

func TestStore_AnswerKeepsUnsentText(t *testing.T) {
	t.Run("note edited after it was sent", func(t *testing.T) {
		s := NewStore()
		s.Say(note("why?"))
		s.MarkSent()
		s.Say(note("rename it"))
		require.True(t, s.Answer(note("why?"), "because"))
		assert.Equal(t, []string{"you: why?", "claude: because", "you: rename it"}, texts(t, s))
		assert.Equal(t, 1, s.OpenCount())
	})
	t.Run("second answer while a reply is unsent", func(t *testing.T) {
		s := NewStore()
		s.Say(note("why?"))
		s.MarkSent()
		require.True(t, s.Answer(note("why?"), "because"))
		s.Say(note("do it"))
		require.True(t, s.Answer(note("why?"), "correction"))
		assert.Equal(t, []string{"you: why?", "claude: because", "claude: correction", "you: do it"}, texts(t, s))
	})
	t.Run("deleted, or replaced by a note that was not sent", func(t *testing.T) {
		s := NewStore()
		s.Say(note("why?"))
		s.MarkSent()
		s.Delete("a.md", 3, "+")
		assert.False(t, s.Answer(note("why?"), "because"))
		s.Say(note("other"))
		assert.False(t, s.Answer(note("why?"), "because"))
		assert.Equal(t, []string{"you: other"}, texts(t, s))
	})
}

func TestThread_RoundTrip(t *testing.T) {
	s := NewStore()
	s.Add(Annotation{File: "a.md", Line: 3, Type: "-", Comment: "q\n[claude] not him\n## a.md:9 (+)", Replies: []Message{
		{Claude: true, Text: "one\n\n [you] indented\n## b\nend"}, {Text: ""}, {Claude: true, Text: "last"},
	}})
	s.Add(Annotation{File: "a.md", Line: 5, Type: " ", Comment: "[you] typed by hand\n[claude] too"})
	s.Add(Annotation{File: "a.md", Comment: "file", Replies: []Message{{Claude: true, Text: "yes"}}})
	loaded := NewStore()
	require.NoError(t, loaded.Load(strings.NewReader(s.FormatOutput())))
	assert.Equal(t, s.All(), loaded.All())
}

func TestStore_LateAnswerKeepsResentText(t *testing.T) {
	s := NewStore()
	s.Say(note("why?"))
	s.MarkSent()
	s.Say(note("rename it"))
	s.MarkSent()
	require.True(t, s.Answer(note("why?"), "because"))
	assert.Equal(t, []string{"you: why?", "claude: because", "you: rename it"}, texts(t, s))
	assert.Equal(t, 1, s.OpenCount(), "the text of the second O is not answered")
	assert.Equal(t, Waiting, s.Get("a.md")[0].Delivery())
	require.True(t, s.Answer(note("rename it"), "done"))
	assert.Zero(t, s.OpenCount())
}

func TestStore_ReplyKeepsHunkRange(t *testing.T) {
	s := NewStore()
	s.Say(note("why?"))
	s.MarkSent()
	require.True(t, s.Answer(note("why?"), "because"))
	reply := note("fix the whole hunk")
	reply.EndLine = 9
	s.Say(reply)
	assert.Contains(t, s.FormatOpen(), "## a.md:3-9 (+)\n")
	reply.EndLine = 11
	s.Say(reply)
	assert.Contains(t, s.FormatOpen(), "## a.md:3-11 (+)\n")
}

// TestStore_AnswerMatchesAfterRoundTrips sends each note the way a review does: formatted, picked out, formatted again and parsed.
func TestStore_AnswerMatchesAfterRoundTrips(t *testing.T) {
	trip := func(t *testing.T, content string) Annotation {
		t.Helper()
		for range 2 {
			notes, err := Parse(strings.NewReader(content))
			require.NoError(t, err)
			require.Len(t, notes, 1)
			one := NewStore()
			one.Add(notes[0])
			content = one.FormatOutput()
		}
		notes, err := Parse(strings.NewReader(content))
		require.NoError(t, err)
		return notes[0]
	}
	for _, text := range []string{"## Plan: do X", "[you] said so", "[claude] said so", " ## indented", "text\n", "two\n\nparts\n\n", ""} {
		t.Run(text, func(t *testing.T) {
			s := NewStore()
			s.Say(note(text))
			for i := range 2 {
				s.MarkSent()
				assert.Equal(t, Waiting, s.Get("a.md")[0].Delivery())
				sent := trip(t, s.FormatOpen())
				s.MarkNoted([]Annotation{sent})
				assert.Equal(t, Noted, s.Get("a.md")[0].Delivery())
				require.True(t, s.Answer(sent, "## because"))
				assert.Zero(t, s.OpenCount())
				assert.Len(t, s.Get("a.md")[0].Messages(), 2*(i+1), "nothing is stored twice")
				s.Say(note(text))
			}
		})
	}
}

func TestParse_BlankLinesBetweenRecords(t *testing.T) {
	notes, err := Parse(strings.NewReader("## a.md:3 (+)\ntext\n\n\n## a.md:4 (+)\nmore\n"))
	require.NoError(t, err)
	require.Len(t, notes, 2)
	assert.Equal(t, "text", notes[0].Comment)
}
