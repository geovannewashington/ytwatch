package transcript

import (
	"strings"
	"testing"
)

const sample = `{"events":[
{"tStartMs":0,"dDurationMs":1000,"segs":[{"utf8":"Hello"},{"utf8":" there\n"}]},
{"tStartMs":1000,"dDurationMs":1000,"segs":[{"utf8":"Hello there"}]},
{"tStartMs":1500,"dDurationMs":500,"segs":[{"utf8":"this is\u001b[31m red"}]},
{"tStartMs":9000,"dDurationMs":1000,"segs":[{"utf8":"A new part."}]},
{"tStartMs":9500,"aAppend":1,"segs":[{"utf8":"\n"}]}
]}`

func TestParseJoinsEventsDropsRepeatsAndSplitsAtPauses(t *testing.T) {
	got, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "Hello there this is[31m red" || got[1] != "A new part." {
		t.Fatalf("paragraphs = %q", got)
	}
}

func TestParseRemovesControlCharacters(t *testing.T) {
	got, _ := Parse([]byte(sample))
	if strings.ContainsRune(got[0], 0x1b) {
		t.Fatalf("an escape character is left: %q", got[0])
	}
}

func TestParseRejectsEmptyAndBrokenCaptions(t *testing.T) {
	if _, err := Parse([]byte(`{"events":[]}`)); err != ErrEmpty {
		t.Fatalf("err = %v", err)
	}
	if _, err := Parse([]byte(`not json`)); err == nil {
		t.Fatal("broken data was accepted")
	}
}

func TestParseBreaksLongTextWithoutPunctuation(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"events":[`)
	for i := 0; i < 200; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"tStartMs":` + strings.Repeat("1", 1) + `,"dDurationMs":0,"segs":[{"utf8":"word number ` + string(rune('a'+i%26)) + strings.Repeat("x", i%7) + `"}]}`)
	}
	b.WriteString(`]}`)
	got, err := Parse([]byte(b.String()))
	if err != nil || len(got) < 2 {
		t.Fatalf("%d paragraphs, err %v", len(got), err)
	}
}

func TestRenderWrapsAndShowsTheVideo(t *testing.T) {
	text := Render(Header{Title: "A title", Channel: "Chan", Duration: "1:00", URL: "https://www.youtube.com/watch?v=abcdefghijk", Language: "en"},
		[]string{strings.Repeat("word ", 60)})
	for _, line := range strings.Split(text, "\n") {
		if len([]rune(line)) > Width {
			t.Fatalf("line of %d columns: %q", len([]rune(line)), line)
		}
	}
	for _, want := range []string{"A title\n=======", "Chan · 1:00 · en captions", "watch?v=abcdefghijk"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if !strings.HasSuffix(text, "word\n") {
		t.Errorf("text ends with %q", text[len(text)-10:])
	}
}

func TestFileNameCannotLeaveTheFolder(t *testing.T) {
	for _, title := range []string{"../../etc/passwd", "a/b\\c", "..", "", strings.Repeat("é", 300), "\x1b[2Jevil"} {
		name := FileName(title)
		if strings.ContainsAny(name, "/\\\x00\x1b") || strings.HasPrefix(name, ".") || len([]rune(name)) > 100 {
			t.Errorf("FileName(%q) = %q", title, name)
		}
		if !strings.HasSuffix(name, ".txt") {
			t.Errorf("FileName(%q) = %q", title, name)
		}
	}
}

func TestParseDropsTextDirectionCharacters(t *testing.T) {
	got, err := Parse([]byte(`{"events":[{"tStartMs":0,"segs":[{"utf8":"safe ‮evil⁦ text‏"}]}]}`))
	if err != nil || got[0] != "safe evil text" {
		t.Fatalf("got %q, err %v", got, err)
	}
}

func TestParseReadsWebVTT(t *testing.T) {
	vtt := "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n<c>Salt &amp; pepper</c>\n\n00:00:09.000 --> 00:00:10.000\n\x1b[31mLater.\n"

	got, err := Parse([]byte(vtt))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "Salt & pepper" || got[1] != "[31mLater." {
		t.Errorf("paragraphs = %q", got)
	}
}
