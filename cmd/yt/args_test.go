package main

import (
	"errors"
	"flag"
	"strings"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/youtube"
)

func TestParseArgsReadsTheFiltersAndTheQuery(t *testing.T) {
	got, err := parseArgs([]string{"-t", "channels", "--duration=long", "-u", "WEEK", "--cc", "-q", "720p", "-a", "-p", "go", "interfaces"})
	if err != nil {
		t.Fatal(err)
	}
	f := got.launch.Filters
	if got.query != "go interfaces" || f.Type != youtube.TypeChannels || f.Duration != 3 || f.Date != 2 || f.License != 1 {
		t.Errorf("query = %q, filters = %+v", got.query, f)
	}
	if got.launch.Quality != "720p" || !got.launch.Audio || !got.launch.Play || got.launch.History {
		t.Errorf("launch = %+v", got.launch)
	}
}

func TestParseArgsKeepsTheOldWaysOfSearching(t *testing.T) {
	for args, want := range map[string]string{
		"":                    "",
		"update ubuntu":       "update ubuntu",
		"history of rome":     "history of rome",
		"continue reading go": "continue reading go",
		"-s go":               "go",
		"-- -t shirt":         "-t shirt",
	} {
		got, err := parseArgs(strings.Fields(args))
		if err != nil || got.query != want || got.launch.History {
			t.Errorf("%q: query = %q, history = %v, err = %v", args, got.query, got.launch.History, err)
		}
	}
}

func TestParseArgsHistoryAndContinueAreWordsAlone(t *testing.T) {
	got, _ := parseArgs([]string{"history"})
	if got.query != "" || !got.launch.History || got.launch.Play {
		t.Errorf("history = %+v %q", got.launch, got.query)
	}
	got, _ = parseArgs([]string{"-q", "480p", "continue"})
	if got.query != "" || !got.launch.History || !got.launch.Play || got.launch.Quality != "480p" {
		t.Errorf("continue = %+v %q", got.launch, got.query)
	}
}

func TestParseArgsRefusesWhatItDoesNotKnow(t *testing.T) {
	for args, want := range map[string]string{
		"-t movies x":  "one of videos, shorts",
		"-d forever x": "one of short, medium, long",
		"-u decade x":  "one of today, week",
		"-q 999p x":    "one of best, 2160p",
		"--nope x":     "nope",
		"-t":           "needs an argument",
	} {
		_, err := parseArgs(strings.Fields(args))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want it to say %q", args, err, want)
		}
	}
	if _, err := parseArgs([]string{"-h"}); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("-h should ask for the help page, err = %v", err)
	}
}

func TestParseArgsReadsTheFrameRate(t *testing.T) {
	got, err := parseArgs([]string{"--fps", "60", "go"})
	if err != nil || got.launch.FPS != 60 || got.query != "go" {
		t.Errorf("fps = %d, query = %q, err = %v", got.launch.FPS, got.query, err)
	}
	if got, err = parseArgs([]string{"go"}); err != nil || got.launch.FPS != 0 {
		t.Errorf("without the option the config decides: fps = %d, err = %v", got.launch.FPS, err)
	}
	for _, bad := range []string{"0", "-5", "121", "abc"} {
		if _, err := parseArgs([]string{"--fps", bad}); err == nil {
			t.Errorf("--fps %s should be refused", bad)
		}
	}
}

func TestParseArgsLaterIsAWordAlone(t *testing.T) {
	got, _ := parseArgs([]string{"later"})
	if got.query != "" || !got.launch.Later || got.launch.History {
		t.Errorf("later = %+v %q", got.launch, got.query)
	}
	got, _ = parseArgs([]string{"later", "videos"})
	if got.launch.Later || got.query != "later videos" {
		t.Errorf("a search that starts with the word = %+v %q", got.launch, got.query)
	}
}

func TestParseArgsSubsIsAWordAlone(t *testing.T) {
	got, _ := parseArgs([]string{"subs"})
	if got.query != "" || !got.launch.Subs {
		t.Errorf("subs = %+v %q", got.launch, got.query)
	}
	if got, _ = parseArgs([]string{"subs", "tutorial"}); got.launch.Subs {
		t.Error("a search that starts with the word is a search")
	}
}
