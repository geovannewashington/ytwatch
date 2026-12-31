package youtube

import (
	"context"
	"github.com/geovannewashington/ytwatch/internal/locale"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPickCaptionPrefersTheOriginalOfTheFirstWantedLanguage(t *testing.T) {
	requested := []string{"pt-BR-orig", "pt-BR", "en-orig", "en"}
	for name, tc := range map[string]struct {
		files []string
		want  string
	}{
		"original before translated": {[]string{"/t/id.en.json3", "/t/id.en-orig.json3"}, "en-orig"},
		"first language wins":        {[]string{"/t/id.en-orig.json3", "/t/id.pt-BR.json3"}, "pt-BR"},
		"only a translated one":      {[]string{"/t/id.en.json3"}, "en"},
		"nothing that was asked for": {[]string{"/t/id.fr-orig.json3", "/t/id.nl-orig.json3"}, ""},
		"no files":                   {nil, ""},
	} {
		if _, got := pickCaption(tc.files, "id", requested); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestCaptionNamesTryTheOriginalAndTheBaseLanguage(t *testing.T) {
	got := captionNames([]string{"en", "pt-BR"})
	want := []string{"en-orig", "en", "pt-BR-orig", "pt-BR", "pt-orig", "pt"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

// yt-dlp can exit with success although YouTube refused the captions, which it
// only says in a warning. That is not a video without captions.
func TestARefusalIsNotReportedAsNoCaptions(t *testing.T) {
	dir := t.TempDir()
	fake := "#!/bin/sh\n" +
		"case \" $* \" in *' --no-warnings '*) exit 0 ;; esac\n" +
		"echo 'WARNING: Unable to download video subtitles for en: HTTP Error 429' >&2\n"
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	_, _, err := FetchTranscript(context.Background(), "dQw4w9WgXcQ", locale.Locale{}, "en")
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("err = %v, want that YouTube refused the captions", err)
	}
}

func TestPickCaptionReadsTrackNamesAndVTT(t *testing.T) {
	for file, want := range map[string]string{
		"/t/id.en-nP7-2PuUl7o.json3": "en",
		"/t/id.en.vtt":               "en",
	} {
		if _, got := pickCaption([]string{file}, "id", []string{"en-orig", "en"}); got != want {
			t.Errorf("%s: got %q, want %q", file, got, want)
		}
	}
}
