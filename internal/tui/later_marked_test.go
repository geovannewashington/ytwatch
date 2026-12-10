package tui

import (
	"testing"

	"github.com/geovannewashington/ytwatch/internal/media"
)

func TestWOnMarkedVideosIgnoresAChannelAmongThem(t *testing.T) {
	m := laterModel(t, 3)
	m.items[2] = media.Video{ID: "UCabcdefghijklmnopqrstuv", Title: "A channel", URL: "https://www.youtube.com/@someone"}
	for _, i := range []int{0, 1, 2} {
		m.selected = i
		typeKey(m, " ")
	}
	typeKey(m, "w")
	if !m.isLater("video000000") || !m.isLater("video000001") || len(m.later) != 2 {
		t.Fatalf("saved %v, status %q", m.later, m.status)
	}

	for _, i := range []int{0, 1, 2} {
		m.selected = i
		typeKey(m, " ")
	}
	typeKey(m, "w")
	if len(m.later) != 0 {
		t.Fatalf("the saved videos were not removed: %v, status %q", m.later, m.status)
	}
}
