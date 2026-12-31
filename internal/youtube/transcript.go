package youtube

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/geovannewashington/ytwatch/internal/captions"
	"github.com/geovannewashington/ytwatch/internal/locale"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/transcript"
)

// ErrNoCaptions means that the video has no captions in the wanted languages.
var ErrNoCaptions = errors.New("this video has no captions")

// FetchTranscript downloads the captions of the video id and returns its
// paragraphs and the language they are in. languages are the wanted ones, in
// order of preference, such as "en,pt-BR". For each of them the original
// captions of the video ("en-orig", the speech written down) come before the
// plain "en", which YouTube may have translated from another language: a
// translated track is often refused with "429 Too Many Requests". yt-dlp writes
// the files in a folder of its own that is deleted at the end.
func FetchTranscript(ctx context.Context, id string, loc locale.Locale, languages string) ([]string, string, error) {
	if !(media.Video{ID: id}).HasVideoID() {
		return nil, "", errors.New("not a video")
	}

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	dir, err := os.MkdirTemp("", "ytwatch-transcript-")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(dir)

	wanted := []string{}
	for _, l := range strings.Split(languages, ",") {
		if l = strings.TrimSpace(l); l != "" {
			wanted = append(wanted, l)
		}
	}
	if len(wanted) == 0 {
		wanted = append(wanted, "en")
	}

	// The embedded client is asked too, see fetchGroup. The player script is
	// not skipped, as that client needs it.
	args := loc.YtDlpArgs("player_client=default,web_embedded")
	requested := captionNames(wanted)

	args = append(args,
		"--skip-download", "--ignore-errors", "--write-subs", "--write-auto-subs", "--sub-format", "json3/vtt",
		"--sub-langs", strings.Join(captions.TrackPatterns(requested), ","),
		"--no-playlist", "--ignore-no-formats-error",
		"--socket-timeout", "7", "--extractor-retries", "1", "--retries", "1",
		"-o", filepath.Join(dir, "%(id)s"), "--", "https://www.youtube.com/watch?v="+id,
	)
	// A refused track must not hide one that worked, so errors only count when
	// no file was written. With --ignore-errors yt-dlp can exit with success
	// after a refusal, so what it says is read too.
	var problems bytes.Buffer
	cmd := exec.CommandContext(ctx, "yt-dlp", args...)
	cmd.Stderr = &problems
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}

	files, _ := filepath.Glob(filepath.Join(dir, "*.json3"))
	others, _ := filepath.Glob(filepath.Join(dir, "*.vtt"))
	files = append(files, others...) // json3 wins over vtt of the same track
	best, lang := pickCaption(files, id, requested)
	if best == "" {
		refused := strings.Contains(problems.String(), "Unable to download video subtitles")
		if runErr != nil || refused {
			return nil, "", errors.New("YouTube refused the captions, try again later")
		}

		return nil, "", fmt.Errorf("%w in %s", ErrNoCaptions, strings.Join(wanted, ", "))
	}

	file, err := os.Open(best)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, transcript.MaxFileSize))
	if err != nil {
		return nil, "", err
	}

	paragraphs, err := transcript.Parse(data)
	if err != nil {
		return nil, "", err
	}

	return paragraphs, strings.TrimSuffix(lang, "-orig"), nil
}

// pickCaption chooses among the caption files the one that comes first in
// requested, and returns its path and language.
func pickCaption(files []string, id string, requested []string) (path, lang string) {
	rank := len(requested)
	for _, file := range files {
		name := strings.TrimPrefix(filepath.Base(file), id+".")
		l := captions.TrackLanguage(strings.TrimSuffix(name, filepath.Ext(name)))
		if r := slices.Index(requested, l); r >= 0 && r < rank {
			path, lang, rank = file, l, r
		}
	}

	return path, lang
}

// captionNames lists the tracks to ask for, best first. For each wanted language
// the original captions come before the plain track, and a regional language
// such as pt-BR also tries its base language, because YouTube names the
// captions of a Portuguese video "pt-orig" and not "pt-BR-orig".
func captionNames(wanted []string) []string {
	var names []string
	add := func(name string) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	for _, w := range wanted {
		add(w + "-orig")
		add(w)
		if base, _, regional := strings.Cut(w, "-"); regional {
			add(base + "-orig")
			add(base)
		}
	}

	return names
}
