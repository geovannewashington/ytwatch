package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/geovannewashington/ytwatch/internal/later"
	"github.com/geovannewashington/ytwatch/internal/media"
)

func TestEveryListHasTheSameLineAndItFitsTheWidth(t *testing.T) {
	video := media.Video{ID: "video000001", Title: "One"}
	channel := media.Video{ID: testChannel, Title: "Chan", WebpageURL: channelAddress(testChannel)}
	card := channel
	card.FeedCard = true

	for _, tc := range []struct {
		name  string
		items []media.Video
		setup func(m *Model)
		want  []string
	}{
		{"video", []media.Video{video}, nil, []string{"j/k move", "Enter play", "d download", "w later", "/ find", "i search", "q quit", "? help"}},
		{"in a channel", []media.Video{video}, func(m *Model) { m.channel = &channelView{} }, []string{"Tab tabs", "Esc back", "? help"}},
		{"channel result", []media.Video{channel}, nil, []string{"Enter browse channel", "S follow", "? help"}},
		{"followed channel", []media.Video{card}, nil, []string{"Enter open", "S unfollow", "R refresh", "A mark seen"}},
		{"no results", nil, nil, []string{"f filters", "gh history", "gl later", "i search", "q quit", "? help"}},
	} {
		for _, width := range []int{0, 120, 80, 70, 50} {
			m := New("test")
			m.width = width
			m.items = tc.items
			if tc.setup != nil {
				tc.setup(m)
			}

			hints := m.keyHints()
			if width > 0 && lipgloss.Width(hints) > width {
				t.Errorf("%s at %d: %q is %d wide", tc.name, width, hints, lipgloss.Width(hints))
			}
			if !strings.HasSuffix(hints, "? help") {
				t.Errorf("%s at %d: help is always last: %q", tc.name, width, hints)
			}
			if width == 0 {
				for _, want := range tc.want {
					if !strings.Contains(hints, want) {
						t.Errorf("%s: %q lacks %q", tc.name, hints, want)
					}
				}
			}
		}
	}
}

func TestTheLeastImportantKeysAreDroppedFirst(t *testing.T) {
	m := New("test")
	m.items = []media.Video{{ID: "video000001", Title: "One"}}

	m.width = 0
	long := m.keyHints()
	m.width = 76
	short := m.keyHints()
	if !strings.Contains(short, "j/k move · Enter play · d download · w later") || strings.Contains(short, "gh history") || strings.Contains(short, "/ find") {
		t.Errorf("the line at 76 columns: %q", short)
	}
	if len(short) >= len(long) || !strings.HasSuffix(short, "i search · q quit · ? help") {
		t.Errorf("long = %q, short = %q", long, short)
	}

	m.width = 0
	m.later = []later.Entry{{ID: "video000001"}}
	if !strings.Contains(m.keyHints(), "w unsave") {
		t.Error("a saved video says w unsave")
	}
}
