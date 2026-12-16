package player

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/geovannewashington/ytwatch/internal/captions"
	"github.com/geovannewashington/ytwatch/internal/config"
)

// translateTimeout bounds one translation: yt-dlp looks the video up first.
const translateTimeout = 90 * time.Second

// langCode is what a language code of YouTube looks like. It goes to yt-dlp as
// an argument, so nothing else is let through.
var langCode = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8}){0,2}$`)

// FetchTranslation returns the automatic captions of video id in language lang,
// as YouTube translates them, cleaned of the rolling lines (see package
// captions). YouTube refuses a translation (HTTP 429) to a client without the
// cookies of a browser, and mpv has none, so this asks yt-dlp, which uses the
// cookies of the config.
func FetchTranslation(ctx context.Context, cfg config.Config, id, lang string) (string, error) {
	if !validID(id) || !langCode.MatchString(lang) {
		return "", errors.New("captions: not a video or a language")
	}

	dir, err := os.MkdirTemp("", "ytwatch-captions-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)

	ctx, cancel := context.WithTimeout(ctx, translateTimeout)
	defer cancel()

	_, extractor := lookupSettings(cfg, Options{})
	args := []string{
		"--no-warnings", "--skip-download", "--no-playlist", "--write-auto-subs",
		"--sub-langs", lang, "--sub-format", "srt/best",
		"--extractor-args", extractor,
		"-o", filepath.Join(dir, "%(id)s"),
	}
	if cfg.MPV.CookiesFromBrowser != "" {
		args = append(args, "--cookies-from-browser", cfg.MPV.CookiesFromBrowser)
	}

	cmd := exec.CommandContext(ctx, "yt-dlp", append(args, "--", "https://www.youtube.com/watch?v="+id)...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("captions: yt-dlp failed: %s", lastLine(string(output)))
	}

	files, _ := filepath.Glob(filepath.Join(dir, id+".*"))
	if len(files) == 0 {
		return "", errors.New("captions: YouTube has no such translation")
	}
	data, err := os.ReadFile(files[0])
	if err != nil || len(data) > maxCaptionSize {
		return "", errors.New("captions: unreadable or too big")
	}

	text := string(data)
	if clean, ok := captions.Unroll(text); ok {
		text = clean
	}

	return text, nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")

	return strings.TrimSpace(lines[len(lines)-1])
}
