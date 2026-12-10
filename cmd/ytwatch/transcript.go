package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/locale"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/transcript"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

// detailsWait is how long the title of the video is waited for.
const detailsWait = 2 * time.Second

// What "ytwatch transcript" uses, as variables so tests do not use the network.
var (
	transcriptDetails = youtube.FetchDetailsBatch
	transcriptFetch   = youtube.FetchTranscript
	transcriptLookup  = exec.LookPath
)

// isTranscriptCommand tells whether args are "ytwatch transcript ..." for a
// video: a link or ID, with or without --lang. Any other use of the word, such
// as "ytwatch transcript of a movie", stays a search.
func isTranscriptCommand(args []string) bool {
	if len(args) < 2 || args[0] != "transcript" {
		return false
	}

	var rest []string
	hasLang := false
	for i := 1; i < len(args); i++ {
		switch {
		case args[i] == "--lang":
			hasLang = true
			i++ // its value
		case strings.HasPrefix(args[i], "--lang="):
			hasLang = true
		default:
			rest = append(rest, args[i])
		}
	}

	if len(rest) > 1 {
		return false
	}

	if len(rest) == 0 {
		return hasLang // the usage message explains
	}

	_, ok := videoIDOf(rest[0])

	return ok
}

// videoIDOf reads the video of a link or a bare video ID.
func videoIDOf(input string) (string, bool) {
	input = strings.TrimSpace(input)
	if (media.Video{ID: input}).HasVideoID() {
		return input, true
	}

	link, ok := youtube.ParseLink(input)
	if !ok || link.VideoID == "" {
		return "", false
	}

	return link.VideoID, true
}

// runTranscript is "ytwatch transcript [--lang LANG] LINK". The text goes to
// stdout and nothing else does, so that it can be piped to another program;
// the messages go to stderr. It returns the exit code.
func runTranscript(args []string, cfg config.Config, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("transcript", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	lang := fs.String("lang", "", "")

	// The flag may come after the link.
	var positional []string
	for rest := args; ; {
		if err := fs.Parse(rest); err != nil {
			fmt.Fprintln(stderr, "usage: ytwatch transcript [--lang LANG] LINK")
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}

	if len(positional) != 1 {
		fmt.Fprintln(stderr, "usage: ytwatch transcript [--lang LANG] LINK")
		return 2
	}

	id, ok := videoIDOf(positional[0])
	if !ok {
		fmt.Fprintln(stderr, "ytwatch: that is not a link to a YouTube video")
		return 2
	}

	languages := cfg.MPV.Subtitles
	if *lang != "" {
		var err error
		if languages, err = config.ParseSubtitleLanguages(*lang); err != nil {
			fmt.Fprintln(stderr, "ytwatch: --lang:", err)
			return 2
		}
	}

	if _, err := transcriptLookup("yt-dlp"); err != nil {
		fmt.Fprintln(stderr, "ytwatch: yt-dlp is required. Run 'ytwatch doctor' to check everything ytwatch needs.")
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	loc := locale.Locale{Language: cfg.Search.Language, Region: cfg.Search.Region}
	video := media.Video{ID: id, WebpageURL: "https://www.youtube.com/watch?v=" + id}

	// The details give the title for the top of the text, and tell at once when
	// there are no captions. Without them the text is still useful, so they
	// get only a short time.
	detailsCtx, stop := context.WithTimeout(ctx, detailsWait)
	_ = transcriptDetails(detailsCtx, []media.Video{video}, loc, func(found media.Video) {
		video = media.MergeDetails(video, found)
	})
	stop()
	if video.CaptionsKnown && !video.Captions {
		fmt.Fprintln(stderr, "ytwatch: this video has no captions, so it has no transcript")
		return 1
	}

	// The top of the text goes out before the captions are read, which takes
	// seconds. A program at the end of a pipe may give up on a command that
	// sends nothing for a while: "claude -p" does after 3 seconds, and then
	// works without the text.
	header := transcript.Header{
		Title: video.Title, Channel: video.Channel, Duration: video.DurationText(), URL: video.CanonicalURL(),
	}
	// The language is only known once the captions are read.
	fmt.Fprint(stdout, transcript.RenderHeader(header))

	paragraphs, _, err := transcriptFetch(ctx, id, loc, languages)
	if err != nil {
		fmt.Fprintln(stderr, "ytwatch: no transcript:", err)
		return 1
	}

	fmt.Fprint(stdout, transcript.RenderBody(paragraphs))

	return 0
}
