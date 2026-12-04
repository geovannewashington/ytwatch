package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

func TestPlayFirstDoesNotLeakIntoALaterSearch(t *testing.T) {
	m := New("")
	m.SetConfig(config.Default())
	m.SetLaunch(Launch{Play: true})
	m.generation = 1

	// A search that finds nothing ends it.
	m.Update(searchEventMsg{generation: 1, event: youtube.Event{Kind: youtube.EventSearchDone}})
	if m.playFirst {
		t.Error("an empty search should end the automatic play")
	}

	// A key ends it too: the user took over.
	m.SetLaunch(Launch{Play: true})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
	if m.playFirst {
		t.Error("a key should end the automatic play")
	}
}
