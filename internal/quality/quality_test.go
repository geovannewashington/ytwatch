package quality

import "testing"

func TestFormat(t *testing.T) {
	for name, want := range map[string]string{
		"best":  "bestvideo+" + OriginalAudio + "/best",
		"":      "bestvideo+" + OriginalAudio + "/best",
		"1080p": "bestvideo[height<=1080]+" + OriginalAudio + "/best[height<=1080]/best",
		"480P":  "bestvideo[height<=480]+" + OriginalAudio + "/best[height<=480]/best",
		"nope":  "bestvideo+" + OriginalAudio + "/best",
	} {
		if got := Format(name, 0); got != want {
			t.Errorf("Format(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestBestIsLimitedToTheScreen(t *testing.T) {
	want := "bestvideo[height<=1440]+" + OriginalAudio + "/best[height<=1440]/best"
	if got := Format(Best, 1440); got != want {
		t.Errorf("Format(best, 1440) = %q, want %q", got, want)
	}
	// A level the user chose is kept, whatever the screen is.
	if got := Format("480p", 1440); got != "bestvideo[height<=480]+"+OriginalAudio+"/best[height<=480]/best" {
		t.Errorf("Format(480p, 1440) = %q", got)
	}
}

func TestValidAndNormalize(t *testing.T) {
	if !Valid("720p") || Valid("720") || Valid("") {
		t.Fatal("Valid is wrong")
	}
	if Normalize("  1080P ") != "1080p" || Normalize("") != Best {
		t.Fatal("Normalize is wrong")
	}
}
