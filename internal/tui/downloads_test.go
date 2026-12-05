package tui

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/media"
)

func TestTheDownloadCountIgnoresPausedOnes(t *testing.T) {
	m := New("test")
	m.dlTotal = 3
	m.downloading = map[string]string{"a": "A", "b": "B", "c": "C"}
	m.Update(downloadDoneMsg{id: "a", path: "/a"})
	m.Update(downloadDoneMsg{id: "b", err: context.Canceled}) // paused by u
	if m.dlDone != 1 || m.dlTotal != 2 {
		t.Fatalf("done = %d of %d, want 1 of 2", m.dlDone, m.dlTotal)
	}
}

func TestEscInTheFormatMenuUndoesTheAudioToggle(t *testing.T) {
	m := New("test")
	m.width, m.height = 100, 30
	m.openFormatMenu([]media.Video{{ID: "video0001"}})
	m.handleFormatKey(runeKey('a'))
	if !m.audioOnly {
		t.Fatal("[a] should switch to audio in the menu")
	}
	m.handleFormatKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.audioOnly {
		t.Fatal("Esc should leave the mode as it was")
	}
}
