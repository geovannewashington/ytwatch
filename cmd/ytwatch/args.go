package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/quality"
	"github.com/geovannewashington/ytwatch/internal/tui"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

// The names of the filters on the command line, in the order of the options of
// the filter menu: option 0 is "any" and has no name.
var (
	typeNames     = []string{"", "videos", "shorts", "live", "playlists", "channels"}
	durationNames = []string{"", "short", "medium", "long"}
	dateNames     = []string{"", "today", "week", "month", "year"}
)

// parsed is what the command line asks for.
type parsed struct {
	query  string
	launch tui.Launch
}

// parseArgs reads the arguments after the program name. Options come first and
// the rest is the search, or one of the words history, later, subs and continue alone. "--"
// ends the options, for a search that starts with a hyphen.
func parseArgs(args []string) (parsed, error) {
	var (
		p                         parsed
		kind, duration, date, qlt string
		creative, audio, play, _s bool
		fps                       int
		fpsSet                    bool
	)

	fs := flag.NewFlagSet("ytwatch", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	for _, name := range []string{"t", "type"} {
		fs.StringVar(&kind, name, "", "")
	}
	for _, name := range []string{"d", "duration"} {
		fs.StringVar(&duration, name, "", "")
	}
	for _, name := range []string{"u", "date"} {
		fs.StringVar(&date, name, "", "")
	}
	for _, name := range []string{"q", "quality"} {
		fs.StringVar(&qlt, name, "", "")
	}
	for _, name := range []string{"a", "audio"} {
		fs.BoolVar(&audio, name, false, "")
	}
	for _, name := range []string{"p", "play"} {
		fs.BoolVar(&play, name, false, "")
	}
	fs.IntVar(&fps, "fps", 0, "")
	fs.BoolVar(&creative, "cc", false, "")
	fs.BoolVar(&_s, "s", false, "") // an older way to say "search", still accepted

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return p, err
		}

		return p, fmt.Errorf("%s (see ytwatch --help)", strings.TrimPrefix(err.Error(), "flag provided but not defined: -"))
	}

	words := fs.Args()
	p.query = strings.TrimSpace(strings.Join(words, " "))

	f := &p.launch.Filters
	for _, choice := range []struct {
		option string
		value  string
		names  []string
		row    int
	}{
		{"--type", kind, typeNames, youtube.RowType},
		{"--duration", duration, durationNames, youtube.RowDuration},
		{"--date", date, dateNames, youtube.RowDate},
	} {
		if choice.value == "" {
			continue
		}
		index := indexOf(choice.names, strings.ToLower(choice.value))
		if index <= 0 {
			return p, fmt.Errorf("%s: %q is not one of %s", choice.option, choice.value, strings.Join(choice.names[1:], ", "))
		}
		f.Set(choice.row, index)
	}
	if creative {
		f.Set(youtube.RowLicense, 1)
	}

	if qlt != "" {
		if !quality.Valid(quality.Normalize(qlt)) {
			return p, fmt.Errorf("--quality: %q is not one of %s", qlt, strings.Join(quality.Levels, ", "))
		}
		p.launch.Quality = qlt
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "fps" {
			fpsSet = true
		}
	})
	if fpsSet {
		if fps < config.MinFPS || fps > config.MaxFPS {
			return p, fmt.Errorf("--fps: %d is not a whole number from %d to %d", fps, config.MinFPS, config.MaxFPS)
		}
		p.launch.FPS = fps
	}
	p.launch.Audio, p.launch.Play = audio, play

	switch p.query {
	case "history":
		p.query, p.launch.History = "", true
	case "subs":
		p.query, p.launch.Subs = "", true
	case "later":
		p.query, p.launch.Later = "", true
	case "continue":
		p.query, p.launch.History, p.launch.Play = "", true, true
	}

	return p, nil
}

func indexOf(names []string, name string) int {
	for i, n := range names {
		if n == name {
			return i
		}
	}

	return -1
}
