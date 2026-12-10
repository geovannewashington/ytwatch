package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/geovannewashington/ytwatch/internal/later"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/subs"
)

func footerModel(width int) *Model {
	m := New("test")
	m.width, m.height = width, 30
	m.searchMode = false
	m.mouseOn = true
	m.items = []media.Video{
		{ID: "video000001", Title: "A calm video", Channel: "Calm Channel", Duration: 754, ViewCount: 1_200_000, Timestamp: float64(m.now().Unix() - 3*86400), Detailed: true},
		{ID: "video000002", Title: "Another", Channel: "Other", Duration: 60},
	}

	return m
}

func TestTheFooterTellsAboutTheSelectedResultWhenThereIsNoMessage(t *testing.T) {
	m := footerModel(120)
	footer := ansi.Strip(m.renderFooter())
	for _, want := range []string{"A calm video", "Calm Channel", "12:34", "1.2M views", "3d ago", "1/2"} {
		if !strings.Contains(footer, want) {
			t.Errorf("the footer lacks %q: %q", want, footer)
		}
	}

	m.status = "Copied link"
	if footer := ansi.Strip(m.renderFooter()); !strings.Contains(footer, "Copied link") || strings.Contains(footer, "A calm video") {
		t.Errorf("a message takes the place of the summary: %q", footer)
	}

	m.items = nil
	m.status = ""
	if footer := ansi.Strip(m.renderFooter()); !strings.Contains(footer, "0/0") {
		t.Errorf("no results: %q", footer)
	}
}

func TestTheFooterShowsWhatRunsAndWhatChangesTheResultsAndDropsTheLeastImportantFirst(t *testing.T) {
	m := footerModel(160)
	m.quality, m.audioOnly, m.mouseOn = "720p", true, false
	m.later = []later.Entry{{ID: "video000009"}, {ID: "video000008"}}
	m.follows = []subs.Sub{{ID: testChannel, SeenAt: 1, Entries: []subs.Entry{{ID: "vid00000001", Published: 5}, {ID: "vid00000002", Published: 6}}}}
	m.refreshing = 1

	footer := ansi.Strip(m.renderFooter())
	for _, want := range []string{"720p", "♪ audio", "mouse off", "★ 2/20 saved", "● 2 new", "⟳ refreshing", "1/2"} {
		if !strings.Contains(footer, want) {
			t.Errorf("the footer lacks %q: %q", want, footer)
		}
	}

	for _, width := range []int{120, 80, 60} {
		m.width = width
		footer := ansi.Strip(m.renderFooter())
		if lipgloss.Width(footer) > width {
			t.Errorf("at %d the footer is %d wide: %q", width, lipgloss.Width(footer), footer)
		}
		if !strings.Contains(footer, "1/2") {
			t.Errorf("at %d the position is always there: %q", width, footer)
		}
	}

	m.width = 60
	footer = ansi.Strip(m.renderFooter())
	if strings.Contains(footer, "★") || strings.Contains(footer, "720p") || !strings.Contains(footer, "⟳ refreshing") {
		t.Errorf("the least important go first and the running work stays: %q", footer)
	}
}

func TestTheFooterNamesTheVideoThatPlays(t *testing.T) {
	m := footerModel(120)
	m.playing = map[string]string{"video000001": "A calm video"}
	if footer := ansi.Strip(m.renderFooter()); !strings.Contains(footer, "Playing") || !strings.Contains(footer, "A calm video") {
		t.Errorf("footer = %q", footer)
	}
}
