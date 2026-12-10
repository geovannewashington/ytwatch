package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/later"
	"github.com/geovannewashington/ytwatch/internal/media"
)

func laterModel(t *testing.T, count int) *Model {
	t.Helper()
	m := New("")
	m.width, m.height = 120, 40
	m.searchMode = false
	m.SetLater(filepath.Join(t.TempDir(), "later.json"))
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("video%06d", i)
		m.items = append(m.items, media.Video{ID: id, Title: "Title " + id, Channel: "Chan", Duration: 60, URL: "https://www.youtube.com/watch?v=" + id})
	}

	return m
}

func typeKey(m *Model, keys ...string) {
	for _, k := range keys {
		for _, r := range k {
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}
}

func TestWSavesAndRemovesTheSelectedVideoAndMarksIt(t *testing.T) {
	m := laterModel(t, 3)
	m.selected = 1

	typeKey(m, "w")
	if !m.isLater("video000001") || len(later.Load(m.laterPath)) != 1 {
		t.Fatalf("the video was not saved: %v, status %q", m.later, m.status)
	}
	if !strings.Contains(ansi.Strip(m.renderResultRows(60, 12)), "★ Title video000001") {
		t.Errorf("a saved video has a star:\n%s", ansi.Strip(m.renderResultRows(60, 12)))
	}

	typeKey(m, "w")
	if m.isLater("video000001") || len(later.Load(m.laterPath)) != 0 {
		t.Error("w on a saved video removes it")
	}
}

func TestTheListStopsAtTheLimitAndSaysSo(t *testing.T) {
	m := laterModel(t, later.Limit+2)
	for i := 0; i < later.Limit; i++ {
		m.selected = i
		typeKey(m, "w")
	}
	if len(m.later) != later.Limit {
		t.Fatalf("saved %d, want %d", len(m.later), later.Limit)
	}

	m.selected = later.Limit
	typeKey(m, "w")
	if len(m.later) != later.Limit || m.isLater(m.items[later.Limit].ID) || !strings.Contains(m.status, "full") {
		t.Errorf("the list is full: saved %d, status %q", len(m.later), m.status)
	}
}

func TestStarOnMarkedVideosSavesAllAndOnlyVideos(t *testing.T) {
	m := laterModel(t, 3)
	m.items[2].ID, m.items[2].URL = "PLplaylist0001", "https://www.youtube.com/playlist?list=PLplaylist0001"
	m.marked = map[string]bool{m.items[0].ID: true, m.items[1].ID: true, m.items[2].ID: true}

	typeKey(m, "w")
	if len(m.later) != 2 || m.isLater("PLplaylist0001") {
		t.Errorf("saved = %+v", m.later)
	}
	if len(m.marked) != 0 {
		t.Error("the marks should end")
	}

	m.selected = 2
	typeKey(m, "w")
	if !strings.Contains(m.status, "Only videos") {
		t.Errorf("a playlist cannot be saved, status %q", m.status)
	}
}

func TestGLOpensTheSavedVideosNewestFirstAndDoesNotStartOver(t *testing.T) {
	m := laterModel(t, 3)
	for _, i := range []int{0, 2} {
		m.selected = i
		typeKey(m, "w")
	}

	typeKey(m, "gl")
	if cmd := m.openLater(); cmd == nil {
		t.Fatal("the list should open")
	}
	got := m.laterVideos()
	if len(got) != 2 || got[0].ID != "video000002" || got[1].ID != "video000000" {
		t.Errorf("order = %+v", got)
	}
	if m.listTitle != laterTitle {
		t.Errorf("listTitle = %q", m.listTitle)
	}
	if len(m.playing) != 0 {
		t.Error("gl must not also move or play")
	}
}

func TestWithoutAFileTheKeysSayWatchLaterIsNotAvailable(t *testing.T) {
	m := New("")
	m.width, m.height = 120, 40
	m.searchMode = false
	m.items = []media.Video{{ID: "video000001", Title: "x"}}
	typeKey(m, "w")
	if !strings.Contains(m.status, "not available") || len(m.later) != 0 {
		t.Errorf("status = %q", m.status)
	}
}

func TestAVideoWatchedToItsEndLeavesTheListAndASkippedOneStays(t *testing.T) {
	m := laterModel(t, 3)
	m.SetConfig(config.Default())
	m.selected = 0
	typeKey(m, "w")
	m.selected = 1
	typeKey(m, "w")

	m.progress = map[string]time.Duration{"video000000": 59 * time.Second, "video000001": 10 * time.Second}
	m.dropWatchedLater(m.items[:2])

	if m.isLater("video000000") || !m.isLater("video000001") {
		t.Fatalf("saved after watching: %v", m.later)
	}
	if len(later.Load(m.laterPath)) != 1 || !strings.Contains(m.status, "left Watch later") {
		t.Fatalf("file %v, status %q", later.Load(m.laterPath), m.status)
	}
}

func TestWatchedVideosStayWhenRemoveWatchedIsOff(t *testing.T) {
	m := laterModel(t, 1)
	cfg := config.Default()
	cfg.Later.RemoveWatched = false
	m.SetConfig(cfg)
	typeKey(m, "w")

	m.progress = map[string]time.Duration{"video000000": 60 * time.Second}
	m.dropWatchedLater(m.items)

	if !m.isLater("video000000") {
		t.Fatal("the video left the list with remove_watched off")
	}
}
