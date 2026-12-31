package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/locale"
	"github.com/geovannewashington/ytwatch/internal/media"
)

func TestTranscriptWordIsACommandOnlyForAVideo(t *testing.T) {
	tests := []struct {
		args string
		want bool
	}{
		{"transcript https://youtu.be/arj7oStGLkU", true},
		{"transcript arj7oStGLkU", true},
		{"transcript --lang pt-BR arj7oStGLkU", true},
		{"transcript arj7oStGLkU --lang=pt-BR", true},
		{"transcript of a movie", false},
		{"transcript cats", false},
		{"transcript https://www.youtube.com/@someone", false},
		{"transcript", false},
		{"transcript https://youtu.be/arj7oStGLkU extra", false},
	}
	for _, tc := range tests {
		if got := isTranscriptCommand(strings.Fields(tc.args)); got != tc.want {
			t.Errorf("isTranscriptCommand(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func fakeTranscript(t *testing.T, captions bool, err error) *string {
	t.Helper()
	gotLanguages := new(string)
	oldDetails, oldFetch, oldLookup := transcriptDetails, transcriptFetch, transcriptLookup
	t.Cleanup(func() { transcriptDetails, transcriptFetch, transcriptLookup = oldDetails, oldFetch, oldLookup })
	transcriptLookup = func(string) (string, error) { return "yt-dlp", nil } // CI has no yt-dlp
	oldTitle := transcriptTitle
	t.Cleanup(func() { transcriptTitle = oldTitle })
	transcriptTitle = func(context.Context, string) (string, string, error) { return "", "", errors.New("offline") }
	transcriptDetails = func(_ context.Context, v []media.Video, _ locale.Locale, found func(media.Video)) error {
		found(media.Video{ID: v[0].ID, Title: "A talk", Channel: "Chan", Duration: 60, CaptionsKnown: true, Captions: captions})
		return nil
	}
	transcriptFetch = func(_ context.Context, id string, _ locale.Locale, languages string) ([]string, string, error) {
		*gotLanguages = languages
		return []string{"Hello there."}, "en", err
	}

	return gotLanguages
}

func TestTranscriptPrintsOnlyTheTextToStdout(t *testing.T) {
	languages := fakeTranscript(t, true, nil)
	var out, errOut bytes.Buffer

	cfg := config.Default()
	cfg.MPV.Subtitles = "pt-BR"
	code := runTranscript([]string{"arj7oStGLkU", "--lang", "en"}, cfg, &out, &errOut)

	if code != 0 || errOut.Len() != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut.String())
	}
	for _, want := range []string{"A talk\n======", "Chan · 1:00", "watch?v=arj7oStGLkU", "Hello there."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out.String())
		}
	}
	if *languages != "en" {
		t.Errorf("languages = %q, want the --lang value", *languages)
	}
}

func TestTranscriptUsesTheConfigLanguageWithoutTheFlag(t *testing.T) {
	languages := fakeTranscript(t, true, nil)
	cfg := config.Default()
	cfg.MPV.Subtitles = "pt-BR"

	runTranscript([]string{"arj7oStGLkU"}, cfg, &bytes.Buffer{}, &bytes.Buffer{})

	if *languages != "pt-BR" {
		t.Fatalf("languages = %q", *languages)
	}
}

func TestTranscriptFailuresGoToStderrWithAnExitCode(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		captions bool
		err      error
		code     int
	}{
		{"no captions", []string{"arj7oStGLkU"}, false, nil, 1},
		{"read failed", []string{"arj7oStGLkU"}, true, errors.New("could not read the captions"), 1},
		{"not a video", []string{"https://www.youtube.com/@someone"}, true, nil, 2},
		{"two links", []string{"arj7oStGLkU", "jNQXAC9IVRw"}, true, nil, 2},
		{"no link", nil, true, nil, 2},
		{"unknown flag", []string{"--text", "arj7oStGLkU"}, true, nil, 2},
	}
	for _, tc := range tests {
		fakeTranscript(t, tc.captions, tc.err)
		var out, errOut bytes.Buffer
		code := runTranscript(tc.args, config.Default(), &out, &errOut)
		// A failed read comes after the header, which went out early on purpose.
		header := tc.name == "read failed"
		if code != tc.code || (out.Len() != 0) != header || errOut.Len() == 0 {
			t.Errorf("%s: code %d, stdout %q, stderr %q", tc.name, code, out.String(), errOut.String())
		}
	}
}

func TestTranscriptSendsTheHeaderBeforeTheCaptionsAreRead(t *testing.T) {
	fakeTranscript(t, true, nil)
	var out bytes.Buffer
	seen := ""
	transcriptFetch = func(context.Context, string, locale.Locale, string) ([]string, string, error) {
		seen = out.String() // what the pipe has when the slow part starts
		return []string{"Hello there."}, "en", nil
	}

	runTranscript([]string{"arj7oStGLkU"}, config.Default(), &out, &bytes.Buffer{})

	if !strings.Contains(seen, "A talk") || strings.Contains(seen, "Hello there.") {
		t.Fatalf("before the captions: %q", seen)
	}
}

func TestTranscriptPrintsAnEarlyTitleWhenDetailsAreLate(t *testing.T) {
	fakeTranscript(t, true, nil)
	release := make(chan struct{})
	transcriptTitle = func(context.Context, string) (string, string, error) { return "Early title", "Chan", nil }
	transcriptDetails = func(context.Context, []media.Video, locale.Locale, func(media.Video)) error {
		<-release
		return nil
	}

	var out bytes.Buffer
	seen := ""
	transcriptFetch = func(context.Context, string, locale.Locale, string) ([]string, string, error) {
		seen = out.String()
		close(release)
		return []string{"Hello there."}, "en", nil
	}

	runTranscript([]string{"arj7oStGLkU"}, config.Default(), &out, &bytes.Buffer{})

	if !strings.Contains(seen, "Early title") {
		t.Fatalf("before the captions: %q", seen)
	}
}

func TestTranscriptTakesATitleThatCameWithTheCaptions(t *testing.T) {
	fakeTranscript(t, true, nil)
	release, fetched := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	transcriptDetails = func(context.Context, []media.Video, locale.Locale, func(media.Video)) error {
		<-release // longer than anybody waits
		return nil
	}
	transcriptTitle = func(context.Context, string) (string, string, error) {
		<-fetched
		return "Late title", "Chan", nil
	}
	transcriptFetch = func(context.Context, string, locale.Locale, string) ([]string, string, error) {
		close(fetched)
		return []string{"Hello there."}, "en", nil
	}

	var out bytes.Buffer
	runTranscript([]string{"arj7oStGLkU"}, config.Default(), &out, &bytes.Buffer{})
	if !strings.Contains(out.String(), "Late title") || !strings.Contains(out.String(), "Hello there.") {
		t.Errorf("output:\n%s", out.String())
	}
}
