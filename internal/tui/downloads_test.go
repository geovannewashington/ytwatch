package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/media"
)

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
