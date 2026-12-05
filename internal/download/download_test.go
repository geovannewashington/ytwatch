package download

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/quality"
)

func TestBuildArgsAudioOnlyAndUserArgsLast(t *testing.T) {
	cfg := config.Default()
	cfg.MPV.CookiesFromBrowser = "firefox"
	cfg.Download.Args = []string{"--embed-metadata"}

	args := buildArgs("https://youtu.be/x", "/tmp/d", cfg, Options{AudioOnly: true}, 0)

	want := []string{"-f", audioFormat, "--cookies-from-browser", "firefox", "--embed-metadata", "--", "https://youtu.be/x"}
	if got := args[len(args)-len(want):]; !reflect.DeepEqual(got, want) {
		t.Fatalf("tail = %v, want %v", got, want)
	}
}

func TestBuildArgsVideoPrefersTheOriginalAudio(t *testing.T) {
	args := buildArgs("u", "/tmp/d", config.Default(), Options{}, 0)
	if i := slices.Index(args, "-f"); i < 0 || args[i+1] != quality.Format(quality.Best, 0) {
		t.Fatalf("a download should not use a dubbed track: %v", args)
	}
}

func TestBuildArgsQualityLimitsTheHeight(t *testing.T) {
	args := buildArgs("u", "/tmp/d", config.Default(), Options{Quality: "720p"}, 0)
	i := slices.Index(args, "-f")
	if i < 0 || args[i+1] != "bestvideo[height<=720]+"+quality.OriginalAudio+"/best[height<=720]/best" {
		t.Fatalf("args = %v", args)
	}
	// Audio-only wins over a quality: there is no video to limit.
	args = buildArgs("u", "/tmp/d", config.Default(), Options{Quality: "720p", AudioOnly: true}, 0)
	if i := slices.Index(args, "-f"); i < 0 || args[i+1] != audioFormat {
		t.Fatalf("args = %v", args)
	}
}

func TestBuildArgsFormats(t *testing.T) {
	cfg := config.Default()
	args := buildArgs("u", "/tmp/d", cfg, Options{}, 0)
	i := slices.Index(args, "--merge-output-format")
	if i < 0 || args[i+1] != "mp4" || !slices.Contains(args, "-S") {
		t.Fatalf("default video should be mp4 with H.264 preferred: %v", args)
	}

	cfg.Download.VideoFormat = "mkv"
	args = buildArgs("u", "/tmp/d", cfg, Options{}, 0)
	if i := slices.Index(args, "--merge-output-format"); i < 0 || args[i+1] != "mkv" || slices.Contains(args, "-S") {
		t.Fatalf("mkv should only set the container: %v", args)
	}

	args = buildArgs("u", "/tmp/d", config.Default(), Options{AudioOnly: true}, 0)
	if slices.Contains(args, "-x") {
		t.Fatalf("m4a should not be converted: %v", args)
	}

	cfg.Download.AudioFormat = "mp3"
	args = buildArgs("u", "/tmp/d", cfg, Options{AudioOnly: true}, 0)
	if i := slices.Index(args, "--audio-format"); i < 0 || args[i+1] != "mp3" || !slices.Contains(args, "-x") {
		t.Fatalf("mp3 should be converted: %v", args)
	}
	if slices.Contains(args, "--merge-output-format") {
		t.Fatalf("audio has nothing to merge: %v", args)
	}
}

func TestBuildArgsChosenFormatWinsButIsChecked(t *testing.T) {
	cfg := config.Default()
	args := buildArgs("u", "/tmp/d", cfg, Options{Format: "webm"}, 0)
	if i := slices.Index(args, "--merge-output-format"); i < 0 || args[i+1] != "webm" {
		t.Fatalf("chosen video format ignored: %v", args)
	}
	args = buildArgs("u", "/tmp/d", cfg, Options{AudioOnly: true, Format: "flac"}, 0)
	if i := slices.Index(args, "--audio-format"); i < 0 || args[i+1] != "flac" {
		t.Fatalf("chosen audio format ignored: %v", args)
	}
	// A bad value, such as one from an edited queue file, is not used.
	args = buildArgs("u", "/tmp/d", cfg, Options{Format: "--exec"}, 0)
	if slices.Contains(args, "--exec") {
		t.Fatalf("unchecked format reached yt-dlp: %v", args)
	}
	args = buildArgs("u", "/tmp/d", cfg, Options{AudioOnly: true, Format: "mp4"}, 0)
	if slices.Contains(args, "--audio-format") {
		t.Fatalf("a video format is not an audio format: %v", args)
	}
}

func TestExpandDir(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	got, _ := ExpandDir("~/Videos/ytwatch")
	if want := filepath.Join(home, "Videos", "ytwatch"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got, _ := ExpandDir("/abs/dir"); got != "/abs/dir" {
		t.Fatalf("got %q", got)
	}
}

func TestFailureReason(t *testing.T) {
	stderr := "WARNING: x\nERROR: [youtube] abc: Video unavailable\n"
	if got := failureReason(stderr, errors.New("exit status 1")); got != "[youtube] abc: Video unavailable" {
		t.Fatalf("got %q", got)
	}
	blocked := "ERROR: [youtube] abc: Sign in to confirm you're not a bot.\n"
	if got := failureReason(blocked, errors.New("exit status 1")); !strings.Contains(got, "cookies_from_browser") {
		t.Fatalf("got %q", got)
	}
	if got := failureReason("", errors.New("exit status 1")); got != "exit status 1" {
		t.Fatalf("got %q", got)
	}
}

func TestReadOutputReportsProgressAndReturnsThePath(t *testing.T) {
	var progress atomic.Int32
	out := "ytwatch-progress   4.2%\nytwatch-progress  42.9%\nytwatch-progress bogus\n/home/me/v.mp4\n"
	if got := readOutput(strings.NewReader(out), &progress); got != "/home/me/v.mp4" {
		t.Fatalf("path = %q", got)
	}
	if progress.Load() != 42 {
		t.Fatalf("progress = %d", progress.Load())
	}
	// A nil counter must be fine.
	if got := readOutput(strings.NewReader("ytwatch-progress 1%\n/a.mp4"), nil); got != "/a.mp4" {
		t.Fatalf("path = %q", got)
	}
}

func TestRunRejectsLiveAndUpcoming(t *testing.T) {
	cfg := config.Default()
	for _, v := range []media.Video{
		{ID: "video0001", IsLive: true},
		{ID: "video0002", LiveStatus: "is_upcoming"},
	} {
		if _, err := Run(context.Background(), v, cfg, Options{}); err == nil {
			t.Fatalf("want error for %+v", v)
		}
	}
}
