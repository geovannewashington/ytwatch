package player

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/media"
)

func TestAVideoStillPlaysWhenOnlyTheWatchOfItsEndCannotHaveASocket(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("mpv is not installed")
	}

	// A temp folder so deep that the path of the socket is too long for mpv.
	long := filepath.Join(t.TempDir(), strings.Repeat("d", 90), strings.Repeat("e", 90))
	if err := os.MkdirAll(long, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", long)

	cfg := config.Default()
	cfg.MPV.UI = "mpv"
	cfg.MPV.Args = []string{"--vo=null", "--ao=null", "--idle=no"}
	v := media.Video{ID: "short000001", Short: true, URL: "https://example.invalid/x", WebpageURL: "https://example.invalid/x"}

	p, err := Start([]media.Video{v}, cfg, Options{WatchEnd: true})
	if err != nil {
		t.Fatalf("the video does not play: %v", err)
	}
	p.Cancel()
	_ = p.Wait()

	if _, err := Start([]media.Video{v}, cfg, Options{ControlSocket: true}); err == nil {
		t.Error("the chat replay needs the socket, so a path that is too long is an error")
	}
}
