package player

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const rollingCaption = "WEBVTT\n\n00:00:01.000 --> 00:00:03.000\nHello\n\n" +
	"00:00:03.000 --> 00:00:05.000\nHello\n100% sure\n"

func TestAutomaticCaptionsAreCleanedInTheLookup(t *testing.T) {
	answer := `{"id":"x","requested_subtitles":{
		"en-orig":{"ext":"vtt","name":"English (Original)","url":"https://www.youtube.com/api/timedtext?kind=asr&lang=en"},
		"pt":{"ext":"vtt","url":"https://www.youtube.com/api/timedtext?lang=pt"}}}`

	var asked []string
	fetch := func(_ context.Context, address string) (string, error) {
		asked = append(asked, address)
		return rollingCaption, nil
	}

	out, changed := fixLookup(context.Background(), []byte(answer), fetch)
	if !changed || len(asked) != 1 || !strings.Contains(asked[0], "kind=asr") {
		t.Fatalf("changed %v, asked %v", changed, asked)
	}

	var got struct {
		Subs map[string]map[string]string `json:"requested_subtitles"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	auto, manual := got.Subs["en-orig"], got.Subs["pt"]
	if auto["name"] != "English (Original)" {
		t.Errorf("name = %q", auto["name"])
	}
	if auto["url"] != "" || !strings.Contains(auto["data"], "100%25 sure") || strings.Count(auto["data"], "Hello") != 1 {
		t.Errorf("automatic track: %+v", auto)
	}
	if manual["url"] == "" || manual["data"] != "" {
		t.Errorf("a track a person wrote must stay: %+v", manual)
	}
}

func TestALookupStaysWhenACaptionCannotBeRead(t *testing.T) {
	answer := `{"requested_subtitles":{"en":{"ext":"vtt","url":"https://www.youtube.com/t?kind=asr"}}}`
	fetch := func(context.Context, string) (string, error) { return "", errors.New("429") }

	if out, changed := fixLookup(context.Background(), []byte(answer), fetch); changed || string(out) != answer {
		t.Error("the lookup changed")
	}
}

func TestOnlyYouTubeCaptionAddressesAreFetched(t *testing.T) {
	for _, address := range []string{"http://www.youtube.com/t", "https://evil.example/youtube.com", "https://notyoutube.com/t", "file:///etc/passwd"} {
		if _, err := downloadCaption(context.Background(), address); err == nil {
			t.Errorf("%s was fetched", address)
		}
	}
}

func TestTranslationsAndDuplicatesLeaveTheLookup(t *testing.T) {
	answer := `{"requested_subtitles":{
		"en":{"ext":"srt","url":"https://www.youtube.com/t?kind=asr&lang=pt&tlang=en"},
		"pt":{"ext":"srt","url":"https://www.youtube.com/t?kind=asr&lang=pt"},
		"pt-orig":{"ext":"srt","url":"https://www.youtube.com/t?kind=asr&lang=pt&v=1"}}}`
	fetch := func(_ context.Context, address string) (string, error) {
		if strings.Contains(address, "tlang=") {
			t.Error("a translation was fetched")
		}
		return "1\n00:00:01,000 --> 00:00:05,000\nOla\n\n2\n00:00:03,000 --> 00:00:06,000\nmundo\n", nil
	}

	out, changed := fixLookup(context.Background(), []byte(answer), fetch)
	var got struct {
		Subs map[string]json.RawMessage `json:"requested_subtitles"`
	}
	if err := json.Unmarshal(out, &got); err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if _, ok := got.Subs["pt-orig"]; !ok || len(got.Subs) != 1 {
		t.Errorf("tracks left: %v", got.Subs)
	}
}
