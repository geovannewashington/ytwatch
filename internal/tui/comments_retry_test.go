package tui

import (
	"errors"
	"strings"
	"testing"
)

func TestAFailedPageIsNotAskedForAgainByTheKeys(t *testing.T) {
	m := commentsModel(t)
	m.comments.done = false

	// j near the end asks for the next page, which fails.
	if cmd := m.commentsKey(runeKey('j')); cmd == nil {
		t.Fatal("the next page should be asked for")
	}
	wanted := m.comments.wanted
	m.applyComments(commentsMsg{id: "video0001", wanted: wanted, err: errors.New("network down")})

	for range 5 {
		if cmd := m.commentsKey(runeKey('k')); cmd != nil {
			t.Fatal("keys must not start another read after an error")
		}
		m.commentsKey(runeKey('j'))
	}
	if m.comments.wanted != wanted {
		t.Errorf("wanted grew from %d to %d", wanted, m.comments.wanted)
	}
	if out := m.View(); !strings.Contains(out, "network down") || !strings.Contains(out, "r retries") {
		t.Errorf("the error and the way out should show:\n%s", out)
	}

	// r asks again, once, for the same size.
	if cmd := m.commentsKey(runeKey('r')); cmd == nil || m.comments.wanted != wanted || !m.comments.loading {
		t.Errorf("r should read again: wanted = %d, loading = %v", m.comments.wanted, m.comments.loading)
	}
	if cmd := m.commentsKey(runeKey('r')); cmd != nil {
		t.Error("r does nothing while a read runs")
	}
}
