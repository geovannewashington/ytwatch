package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestTheFindMovesTheCursorToAMatchAndReadsNoPages(t *testing.T) {
	m := commentsModel(t)
	m.comments.cursor = commentRow{0, -1}

	m.commentsKey(runeKey('/'))
	var cmd tea.Cmd
	for _, r := range "maker" { // only the second comment matches
		cmd = m.commentsKey(runeKey(r))
	}
	if m.comments.cursor != (commentRow{1, -1}) {
		t.Fatalf("the cursor stays on a hidden comment: %+v", m.comments.cursor)
	}
	if cmd != nil || m.comments.loading {
		t.Fatal("typing the find must not read more pages")
	}
}
