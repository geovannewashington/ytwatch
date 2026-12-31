package tui

import (
	"errors"
	"fmt"
	"os"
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
	m := laterModel(t, later.DefaultLimit+2)
	for i := 0; i < later.DefaultLimit; i++ {
		m.selected = i
		typeKey(m, "w")
	}
	if len(m.later) != later.DefaultLimit {
		t.Fatalf("saved %d, want %d", len(m.later), later.DefaultLimit)
	}

	m.selected = later.DefaultLimit
	typeKey(m, "w")
	if len(m.later) != later.DefaultLimit || m.isLater(m.items[later.DefaultLimit].ID) || !strings.Contains(m.status, "full") {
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
	if !strings.Contains(m.status, "is off") || len(m.later) != 0 {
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
	m.dropWatchedLater(m.items[:2], false)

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
	m.dropWatchedLater(m.items, false)

	if !m.isLater("video000000") {
		t.Fatal("the video left the list with remove_watched off")
	}
}

func TestTranscriptIsSavedInAFileOfTheDownloadFolder(t *testing.T) {
	m := laterModel(t, 1)
	cfg := config.Default()
	cfg.Download.Dir = t.TempDir()
	m.SetConfig(cfg)
	m.transcribing = true

	m.onTranscript(transcriptMsg{video: m.items[0], paragraphs: []string{"Hello there."}, language: "en"})

	path := filepath.Join(cfg.Download.Dir, "transcripts", "Title video000000.txt")
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "Hello there.") || m.transcribing {
		t.Fatalf("file %q: %v %q, status %q", path, err, data, m.status)
	}
	if !strings.Contains(m.status, "Saved the transcript") {
		t.Fatalf("status %q", m.status)
	}
}

func TestTranscriptKeyIgnoresChannelsAndSaysWhyItFailed(t *testing.T) {
	m := laterModel(t, 1)
	m.items[0].URL = "https://www.youtube.com/@someone"
	m.items[0].ID = "UCabcdefghijklmnopqrstuv"
	if cmd := m.readTranscript(false); cmd != nil || !strings.Contains(m.status, "Only a video") {
		t.Fatalf("status %q", m.status)
	}

	m.onTranscript(transcriptMsg{err: errors.New("this video has no captions")})
	if !strings.Contains(m.status, "No transcript") || !strings.Contains(m.status, "no captions") {
		t.Fatalf("status %q", m.status)
	}
}

func TestTranscriptKeySaysAtOnceWhenTheVideoHasNoCaptions(t *testing.T) {
	m := laterModel(t, 2)
	m.items[0].CaptionsKnown = true
	if cmd := m.readTranscript(false); cmd != nil || !strings.Contains(m.status, "no captions") || m.transcribing {
		t.Fatalf("status %q", m.status)
	}

	m.items[1].CaptionsKnown, m.items[1].Captions = true, true
	m.selected = 1
	if cmd := m.readTranscript(false); cmd == nil || !m.transcribing {
		t.Fatalf("no read started: %q", m.status)
	}
}

func TestVideosWithCaptionsAreMarkedAndTheOthersAreNot(t *testing.T) {
	m := laterModel(t, 2)
	m.items[0].CaptionsKnown, m.items[0].Captions = true, true
	m.items[1].CaptionsKnown = true

	rows := ansi.Strip(m.renderResultRows(100, 20))
	if strings.Count(rows, " · CC") != 1 {
		t.Fatalf("CC marks in:\n%s", rows)
	}
	if !strings.Contains(ansi.Strip(m.renderPreview(60, 30)), "transcript (T)") {
		t.Fatal("the preview does not say the video has a transcript")
	}
}

func TestAShortLeavesTheListOnlyWhenItPlayedToItsEnd(t *testing.T) {
	m := laterModel(t, 2)
	m.SetConfig(config.Default())
	for i := range m.items {
		m.items[i].Short = true
		m.selected = i
		typeKey(m, "w")
	}

	m.dropWatchedLater(m.items[:1], false)
	if !m.isLater("video000000") {
		t.Fatal("a Short that was skipped left the list")
	}
	if !m.wantsEnd(m.items[:1]) || m.wantsEnd(m.items) {
		t.Fatal("only a single saved Short is watched for its end")
	}

	m.dropWatchedLater(m.items[:1], true)
	if m.isLater("video000000") || !m.isLater("video000001") {
		t.Fatalf("saved after watching: %v", m.later)
	}
}

func TestXEmptiesTheListOnlyAfterAYes(t *testing.T) {
	m := laterModel(t, 2)
	typeKey(m, "w")

	typeKey(m, "X")
	if m.confirm != nil {
		t.Fatal("X does nothing outside the list")
	}

	typeKey(m, "gl", "X", "n")
	if len(later.Load(m.laterPath)) != 1 {
		t.Fatal("any other key than y keeps the list")
	}

	typeKey(m, "X", "y")
	if len(m.later) != 0 || len(later.Load(m.laterPath)) != 0 || m.listTitle == laterTitle {
		t.Errorf("the list was not emptied: %v, title %q", m.later, m.listTitle)
	}
}

func TestASmallerMaxVideosKeepsWhatIsSaved(t *testing.T) {
	m := laterModel(t, 3)
	typeKey(m, "w")
	m.selected = 1
	typeKey(m, "w")

	m.cfg.Later.MaxVideos = 1
	m.SetLater(m.laterPath)
	m.selected = 2
	typeKey(m, "w")

	if len(later.Load(m.laterPath)) != 2 || !strings.Contains(m.status, "full") {
		t.Errorf("both stay and no more fit: %v, status %q", m.later, m.status)
	}
}

func TestEmptyingTheListLeavesNoneOfItOnScreen(t *testing.T) {
	m := laterModel(t, 3)
	typeKey(m, "w")

	typeKey(m, "gl", "gl")
	m.items, m.ranks = m.laterVideos(), []int{0} // no program runs here to stream the rows in
	m.startNarrow()
	typeKey(m, "video")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	typeKey(m, "X", "y")

	if m.listTitle != "" || m.narrowBase != nil || len(m.parents) != 0 || len(m.items) != 3 {
		t.Errorf("want the results again: title %q, filter %v, parents %d, items %d",
			m.listTitle, m.narrowBase != nil, len(m.parents), len(m.items))
	}
}

func TestXDoesNothingInAPlaylistWithTheSameName(t *testing.T) {
	m := laterModel(t, 2)
	typeKey(m, "w")
	m.pushResults()
	m.listTitle = laterTitle

	typeKey(m, "X")
	if m.confirm != nil {
		t.Error("a YouTube playlist is not the saved list")
	}
}

func TestASavedVideoWithoutALengthLeavesOnceItIsKnown(t *testing.T) {
	m := laterModel(t, 2)
	m.SetConfig(config.Default())
	for i := range m.items {
		m.items[i].Duration = 0
		m.selected = i
		typeKey(m, "w")
	}
	m.progress = map[string]time.Duration{"video000000": 59 * time.Second, "video000001": 10 * time.Second}

	for _, v := range m.items {
		v.Duration = 60
		m.fillLater(v)
	}

	saved := later.Load(m.laterPath)
	if len(saved) != 1 || saved[0].ID != "video000001" || saved[0].Duration != 60 {
		t.Fatalf("saved = %v", saved)
	}
}

func TestTwoWindowsKeepTheVideosOfEachOther(t *testing.T) {
	first := laterModel(t, 2)
	second := laterModel(t, 2)
	second.SetLater(first.laterPath)

	typeKey(first, "w")
	second.selected = 1
	typeKey(second, "w")

	if got := later.Load(first.laterPath); len(got) != 2 {
		t.Fatalf("saved = %v", got)
	}

	// A video that one window removed does not come back from the other.
	typeKey(first, "w")
	if got := later.Load(first.laterPath); len(got) != 1 || got[0].ID != "video000001" {
		t.Fatalf("saved = %v", got)
	}
}

func TestDetailsArriveAlsoWhenAPageWasAddedMeanwhile(t *testing.T) {
	m := laterModel(t, 2)
	m.generation++ // what loadMore does

	m.Update(detailsLoadedMsg{video: media.Video{ID: "video000001", Description: "About it"}})
	if !m.items[1].Detailed || m.items[1].Description != "About it" {
		t.Errorf("the details were dropped: %+v", m.items[1])
	}
}

func TestDetailsReachTheListUnderAChannelCard(t *testing.T) {
	m := laterModel(t, 2)
	m.showChannelCard(media.Video{Channel: "Chan", ChannelID: "UCx"}, "https://www.youtube.com/channel/UCx")

	m.Update(detailsLoadedMsg{video: media.Video{ID: "video000001", Description: "About it"}})
	m.closePlaylist()
	if m.items[1].Description != "About it" {
		t.Errorf("the details were lost: %+v", m.items[1])
	}
}
