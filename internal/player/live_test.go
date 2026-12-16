package player

import (
	"slices"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/media"
)

func TestALiveStreamKeepsNoSeekableCache(t *testing.T) {
	live := media.Video{ID: "live0000001", IsLive: true}
	vod := media.Video{ID: "vod00000001"}

	if got := liveArgs([]media.Video{live}); !slices.Contains(got, "--demuxer-seekable-cache=no") {
		t.Errorf("a live stream: %v", got)
	}
	if got := liveArgs([]media.Video{vod, live}); len(got) == 0 {
		t.Error("a queue with a live stream got nothing")
	}
	if got := liveArgs([]media.Video{vod}); got != nil {
		t.Errorf("a video that is not live: %v", got)
	}
}

func TestHardwareDecodingIsSafeAndOnByDefault(t *testing.T) {
	if got := hwdecArgs(); !slices.Equal(got, []string{"--hwdec=auto-safe"}) {
		t.Errorf("got %v", got)
	}
}
