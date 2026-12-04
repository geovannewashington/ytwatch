package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/resume"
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

func TestPlayFirstIsTheFirstResultOfYouTubeNotOfTheHistory(t *testing.T) {
	m := resumeModel(t, map[string]time.Duration{"cazehalf001": 600 * time.Second}, map[string]time.Duration{"cazehalf001": time.Hour})
	m.meta["cazehalf001"] = resume.Entry{ID: "cazehalf001", Title: "Game one", Channel: "CazeTV", Duration: 3000}

	if got := m.leftForSearch("cazetv", youtube.Filters{}); len(got) != 1 {
		t.Fatalf("a search brings the video back, got %+v", got)
	}
	m.playFirst = true
	if got := m.leftForSearch("cazetv", youtube.Filters{}); len(got) != 0 {
		t.Errorf("a search that plays its first result brings nothing before it: %+v", got)
	}
}
