package youtube

import "testing"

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
