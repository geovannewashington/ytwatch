package tui

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/youtube"
)

func reply(id, author, text string) youtube.Comment {
	return youtube.Comment{ID: id, Author: author, Text: text, Parent: "top"}
}

func TestRepliesFollowWhatTheyAnswer(t *testing.T) {
	top := youtube.Comment{ID: "top", Author: "@ana"}
	list, levels := arrangeReplies(top, []youtube.Comment{
		reply("1", "@bob", "Agreed"),
		reply("2", "@dan", "Another thing"),
		reply("3", "@cy", "\u200b @Bob  Same here"),
		reply("4", "@bob", "@cy, why?"),
		reply("5", "@eve", "@nobody hello"),
		reply("6", "@eve", "@ana thanks"),
		reply("7", "@gil", "@bob"),
		reply("7", "@gil", "the same reply twice"),
	})

	var got []string
	for i, r := range list {
		got = append(got, strings.Repeat(">", levels[i])+r.ID+" "+r.Text)
	}
	want := []string{
		">1 Agreed", ">>3 Same here", ">>>4 why?", ">2 Another thing", ">5 @nobody hello", ">6 thanks", ">7 @bob",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestRepliesWithAParentThatIsNotThereStay(t *testing.T) {
	list, levels := arrangeReplies(youtube.Comment{ID: "top"}, []youtube.Comment{
		{ID: "a", Parent: "b"}, {ID: "b", Parent: "a"}, {ID: "c", Parent: "gone"},
	})
	if len(list) != 3 || levels[0] != 1 || levels[1] != 2 || levels[2] != 1 {
		t.Errorf("list = %v, levels = %v", list, levels)
	}
}

// threadModel has one comment with a conversation five levels deep.
func threadModel(t *testing.T) *Model {
	t.Helper()

	m := commentsModel(t)
	c := &m.comments.threads[0]
	c.setReplies([]youtube.Comment{
		{ID: "r1", Author: "@bob", Text: "one", Parent: "c1"},
		{ID: "r2", Author: "@cy", Text: "@bob two", Parent: "c1"},
		{ID: "r3", Author: "@dan", Text: "@cy three", Parent: "c1"},
		{ID: "r4", Author: "@eve", Text: "@dan four", Parent: "c1"},
	})
	m.comments.unfolded["c1"] = true

	return m
}

func TestTheTreeShowsWhoAnswersWho(t *testing.T) {
	out := threadModel(t).View()
	for _, want := range []string{"  │ @bob", "  │ │ @cy", "  │ │ │ @dan", "  │ │ │ @eve replying to @dan", "  │ │ │ four"} {
		if !strings.Contains(out, want) {
			t.Errorf("the tree has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "@bob two") {
		t.Error("the place of the reply says who it answers, so the name goes")
	}
}

func TestAMatchSaysWhoItAnswers(t *testing.T) {
	m := threadModel(t)
	m.comments.find = "two"
	if out := m.View(); !strings.Contains(out, "@cy replying to @bob") {
		t.Errorf("a match has no tree around it:\n%s", out)
	}
}

func TestRepliesOfTheWebsiteAreReadWhenTheyAreOpened(t *testing.T) {
	m := commentsModel(t)
	m.comments.threads[0].ReplyCount = 30
	if m.moreReplies() != nil {
		t.Fatal("replies must not be read before they are opened")
	}
	if out := m.View(); !strings.Contains(out, "▸ 30 replies") {
		t.Fatalf("the number of replies is known before they are read:\n%s", out)
	}

	if cmd := m.commentsKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd == nil || !strings.Contains(m.View(), "loading...") {
		t.Fatal("Enter should read the replies")
	}
	first := []youtube.Comment{{ID: "r1", Author: "@bob", Text: "one", Parent: "c1"}, {ID: "r2", Author: "@cy", Text: "two", Parent: "c1"}}
	m.Update(repliesMsg{id: "video0001", thread: "c1", rest: true, replies: map[string][]youtube.Comment{"c1": first}})
	if out := m.View(); !strings.Contains(out, "one") || !strings.Contains(out, "n loads more · 2 of 30 read") {
		t.Fatalf("the replies and the way to more should show:\n%s", out)
	}

	// The cursor stays on its reply when another one comes before it.
	m.comments.cursor = commentRow{0, 1}
	if m.commentsKey(runeKey('n')) == nil {
		t.Fatal("n should read more")
	}
	if m.commentsKey(runeKey('n')) != nil {
		t.Error("only one read of a thread runs at a time")
	}
	all := append(first, youtube.Comment{ID: "r3", Author: "@dan", Text: "@bob three", Parent: "c1"})
	m.Update(repliesMsg{id: "video0001", thread: "c1", replies: map[string][]youtube.Comment{"c1": all}})
	if got := m.comments.selectedID(); got != "r2" {
		t.Errorf("the cursor went to %q", got)
	}
	if out := m.View(); strings.Contains(out, "loads more") || !strings.Contains(out, "▾ 3 replies") {
		t.Errorf("all are read:\n%s", out)
	}
}

func TestRepliesThatFailCanBeOpenedAgain(t *testing.T) {
	m := commentsModel(t)
	m.comments.threads[0].ReplyCount = 3
	m.commentsKey(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(repliesMsg{id: "video0001", thread: "c1", err: errors.New("down")})
	if !strings.Contains(m.status, "Could not read the replies") {
		t.Errorf("status = %q", m.status)
	}
	if m.commentsKey(tea.KeyMsg{Type: tea.KeyEnter}) == nil {
		t.Error("Enter should try again")
	}
}

func TestLinesOfACommentAreNotTooLongToRead(t *testing.T) {
	m := commentsModel(t)
	m.width, m.leftShare = 300, 70
	m.comments.threads[0].Text = strings.Repeat("word ", 100)
	for _, line := range m.comments.commentBlock(commentRow{0, -1}, 200) {
		if n := len([]rune(line)); n > maxCommentWidth+2 {
			t.Errorf("a line has %d columns", n)
		}
	}
}

func manyThreads(m *Model, from, to int) {
	for i := from; i < to; i++ {
		id := "t" + strconv.Itoa(i)
		m.comments.threads = append(m.comments.threads, thread{Comment: youtube.Comment{ID: id, Author: "@" + id, Text: "x", ReplyCount: 1}})
	}
}

func TestOpeningAllTwiceReadsTheNewThreadsToo(t *testing.T) {
	m := commentsModel(t)
	m.comments.threads, m.comments.repliesBusy = nil, false
	manyThreads(m, 0, 2)

	if m.openThreads() == nil {
		t.Fatal("e reads the replies")
	}
	manyThreads(m, 2, 4)
	if m.openThreads() != nil {
		t.Fatal("one read at a time")
	}

	reply := func(ids ...string) map[string][]youtube.Comment {
		replies := map[string][]youtube.Comment{}
		for _, id := range ids {
			replies[id] = []youtube.Comment{{ID: id + ".1", Parent: id, Author: "@r", Text: "y"}}
		}
		return replies
	}
	cmd := m.applyReplies(repliesMsg{id: "video0001", parents: 2, replies: reply("t0", "t1"), more: map[string]bool{"t0": true}})
	if cmd == nil || m.comments.repliesFor != 4 || !m.comments.unfolded["t3"] {
		t.Fatalf("the others are read next: %+v", m.comments)
	}
	if got := m.comments.threads[0].ReplyCount; got != 2 {
		t.Errorf("there are more replies, so n must work: %d", got)
	}

	// One of them could not be read.
	m.applyReplies(repliesMsg{id: "video0001", parents: 4, replies: reply("t0", "t1", "t2")})
	if m.comments.unfolded["t3"] || !m.comments.unfolded["t2"] || !strings.Contains(m.status, "Could not read") {
		t.Errorf("unfolded = %v, status = %q", m.comments.unfolded, m.status)
	}
}

func TestOpeningAllFoldsThemAgainAfterAnError(t *testing.T) {
	m := commentsModel(t)
	m.comments.threads, m.comments.repliesBusy = nil, false
	manyThreads(m, 0, 2)

	m.openThreads()
	m.applyReplies(repliesMsg{id: "video0001", parents: 2, err: errors.New("down")})
	if len(m.comments.unfolded) != 0 || !strings.Contains(m.status, "Could not read") {
		t.Errorf("unfolded = %v, status = %q", m.comments.unfolded, m.status)
	}
}
