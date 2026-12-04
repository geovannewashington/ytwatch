package player

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/media"
)

func TestSavedStreamsAreNotUsedWhenTheConfigChangesTheLookup(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	cfg := config.Default()
	cfg.MPV.Args = []string{"--volume=60", "--ytdl-format=worst"}

	if args, env := useSavedStreams(cfg, Options{}); args != nil || env != nil {
		t.Errorf("a saved lookup would ignore --ytdl-format: %v %v", args, env)
	}

	ran := filepath.Join(t.TempDir(), "ran")
	fakeYtDlp(t, "echo run >> "+ran)
	if err := Prefetch(context.Background(), media.Video{ID: "abcdefghijk"}, cfg, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("nothing should be looked up in advance either")
	}

	cfg.MPV.Args = []string{"--volume=60"}
	if args, _ := useSavedStreams(cfg, Options{}); len(args) != 1 {
		t.Error("other mpv arguments do not matter")
	}
}
