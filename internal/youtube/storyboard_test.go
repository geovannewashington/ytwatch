package youtube

import (
	"testing"

	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/storyboard"
)

func TestParseStoryboardSheets(t *testing.T) {
	answer := `{"duration":100,"formats":[
		{"format_note":"360p","width":640,"height":360},
		{"format_note":"storyboard","width":160,"height":90,"columns":5,"rows":5,"fps":0.5,
		 "fragments":[{"url":"https://i.ytimg.com/a"},{"url":"https://i.ytimg.com/b"}]}]}`

	sizes := parseStoryboardSheets([]byte(answer))
	if len(sizes) != 1 || sizes[0].Count != 50 || len(sizes[0].URLs) != 2 {
		t.Fatalf("sizes = %+v", sizes)
	}

	spec, err := storyboard.FromSheets(sizes)
	if err != nil {
		t.Fatal(err)
	}
	if address, err := spec.SheetURL(0, 1); err != nil || address != "https://i.ytimg.com/b" {
		t.Errorf("SheetURL = %q, %v", address, err)
	}

	if got := parseStoryboardSheets([]byte("not json")); got != nil {
		t.Errorf("broken answer gave %+v", got)
	}
}

func TestAddExtrasReadsTheGraphAndCaptions(t *testing.T) {
	var details media.Video
	addExtras(&details, []byte(`{"heatmap":[{"value":0.5},{"value":7}],"automatic_captions":{"en":[]}}`))
	if len(details.Heatmap) != 2 || details.Heatmap[1] != 1 || !details.CaptionsKnown || !details.Captions {
		t.Errorf("details = %+v", details)
	}

	var none media.Video
	addExtras(&none, []byte(`{"subtitles":{}}`))
	if none.CaptionsKnown {
		t.Error("an empty list said that there are no captions")
	}
}

func TestAChatReplayIsNotCaptions(t *testing.T) {
	var details media.Video
	addExtras(&details, []byte(`{"subtitles":{"live_chat":[]}}`))
	if details.CaptionsKnown || details.Captions {
		t.Errorf("details = %+v", details)
	}
}
