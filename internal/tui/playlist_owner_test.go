package tui

import (
	"strings"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

func TestThePlaylistOwnerCannotSendTerminalCommands(t *testing.T) {
	m := New("test")
	m.listLink = true
	m.handleSearchEvent(youtube.Event{Kind: youtube.EventResult, Video: media.Video{
		ID: "video000001", PlaylistTitle: "List", PlaylistOwnerID: "\x1b[2J@evil\x07",
	}})
	if strings.ContainsAny(m.listOwner, "\x1b\x07") || !strings.Contains(m.listOwner, "@evil") {
		t.Errorf("owner = %q", m.listOwner)
	}
}
