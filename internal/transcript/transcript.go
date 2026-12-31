// Package transcript turns the captions of a video into text that is good to
// read: paragraphs, wrapped lines, no times.
package transcript

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/geovannewashington/ytwatch/internal/captions"
)

const (
	// MaxFileSize is the most bytes read from a caption file. A caption file
	// comes from the network, so it is never read without a limit.
	MaxFileSize = 8 << 20

	// pause is the silence, in milliseconds, that starts a new paragraph.
	pause = 2000
	// softLimit is the length after which a paragraph ends at the next full
	// stop or short pause; automatic captions have no punctuation, so
	// hardLimit ends it even without either.
	shortPause = 600
	softLimit  = 450
	hardLimit  = 1200

	// Width is the width of the lines of the text.
	Width = 80
)

// ErrEmpty means that the captions have no words.
var ErrEmpty = errors.New("the captions are empty")

type file struct {
	Events []event `json:"events"`
}

type event struct {
	Start    int64     `json:"tStartMs"`
	Duration int64     `json:"dDurationMs"`
	Segs     []segment `json:"segs"`
}

type segment struct {
	Text string `json:"utf8"`
}

// Parse reads captions in the json3 format of YouTube, or in WebVTT, and
// returns the paragraphs of the text.
func Parse(data []byte) ([]string, error) {
	events, err := read(data)
	if err != nil {
		return nil, fmt.Errorf("could not read the captions: %w", err)
	}

	var (
		paragraphs []string
		current    strings.Builder
		length     int
		lastEnd    int64
		previous   string
	)
	flush := func() {
		if text := strings.TrimSpace(current.String()); text != "" {
			paragraphs = append(paragraphs, text)
		}
		current.Reset()
		length = 0
	}

	for _, event := range events {
		var line strings.Builder
		for _, seg := range event.Segs {
			line.WriteString(seg.Text)
		}

		text := clean(line.String())
		if text == "" || text == previous {
			continue
		}
		previous = text

		breaks := length > 0 && event.Start-lastEnd > pause
		breaks = breaks || length >= hardLimit
		breaks = breaks || length >= softLimit && (endsSentence(current.String()) || event.Start-lastEnd > shortPause)
		if breaks {
			flush()
		}

		if length > 0 {
			current.WriteByte(' ')
			length++
		}
		current.WriteString(text)
		length += len([]rune(text))
		lastEnd = event.Start + event.Duration
	}
	flush()

	if len(paragraphs) == 0 {
		return nil, ErrEmpty
	}

	return paragraphs, nil
}

// read returns the cues of the captions in either format.
func read(data []byte) ([]event, error) {
	if text := strings.TrimPrefix(string(data), "\ufeff"); strings.HasPrefix(text, "WEBVTT") {
		var events []event
		for _, line := range captions.Lines(text) {
			events = append(events, event{
				Start: line.Start, Duration: line.End - line.Start,
				Segs: []segment{{Text: html.UnescapeString(line.Text)}},
			})
		}

		return events, nil
	}

	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, err
	}

	return f.Events, nil
}

// clean drops control characters and runs of spaces. The captions are written
// by strangers, and an escape sequence in them could drive the terminal of the
// person who reads the file with cat.
func clean(text string) string {
	var b strings.Builder
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		case unicode.IsControl(r), r == '\u200b', r == '\ufeff', isBidiControl(r):
		default:
			b.WriteRune(r)
		}
	}

	return strings.Join(strings.Fields(b.String()), " ")
}

func endsSentence(text string) bool {
	text = strings.TrimRight(text, " \"')”’]")
	return strings.HasSuffix(text, ".") || strings.HasSuffix(text, "?") ||
		strings.HasSuffix(text, "!") || strings.HasSuffix(text, "。")
}

// Header is what the text says about the video.
type Header struct {
	Title, Channel, Duration, URL, Language string
}

// Render writes the text of the file: the video, a rule and the paragraphs
// wrapped to Width columns.
func Render(h Header, paragraphs []string) string {
	return RenderHeader(h) + RenderBody(paragraphs)
}

// RenderHeader writes the top of the text, which ends with an empty line. The
// command prints it before the captions are read, see runTranscript.
func RenderHeader(h Header) string {
	var b strings.Builder
	title := clean(h.Title)
	b.WriteString(ansi.Wrap(title, Width, "") + "\n")
	b.WriteString(strings.Repeat("=", min(Width, max(3, ansi.StringWidth(title)))) + "\n")

	var facts []string
	for _, fact := range []string{clean(h.Channel), clean(h.Duration)} {
		if fact != "" {
			facts = append(facts, fact)
		}
	}
	if language := clean(h.Language); language != "" {
		facts = append(facts, language+" captions")
	}
	if len(facts) > 0 {
		b.WriteString(strings.Join(facts, " · ") + "\n")
	}
	if url := clean(h.URL); url != "" {
		b.WriteString(url + "\n")
	}
	b.WriteString("\n")

	return b.String()
}

// RenderBody writes the paragraphs wrapped to Width columns, each followed by
// an empty line except the last.
func RenderBody(paragraphs []string) string {
	var b strings.Builder
	for _, p := range paragraphs {
		for _, line := range strings.Split(ansi.Wrap(p, Width, ""), "\n") {
			b.WriteString(strings.TrimRight(line, " ") + "\n")
		}
		b.WriteString("\n")
	}

	return strings.TrimRight(b.String(), "\n") + "\n"
}

// FileName is a safe name for the file of a video: the title with only letters,
// digits, spaces and a few marks (a title may hold "../" or a slash). Like the
// name of a download, it is the title and nothing else.
func FileName(title string) string {
	var b strings.Builder
	for _, r := range title {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '-', r == '_':
			b.WriteRune(r)
		case unicode.IsSpace(r) || r == '/' || r == ':' || r == '|':
			b.WriteRune(' ')
		}
	}

	name := strings.Join(strings.Fields(b.String()), " ")
	if runes := []rune(name); len(runes) > 80 {
		name = strings.TrimSpace(string(runes[:80]))
	}
	if name == "" {
		name = "transcript"
	}

	return name + ".txt"
}

// Words counts the words of paragraphs.
func Words(paragraphs []string) int {
	n := 0
	for _, p := range paragraphs {
		n += len(strings.Fields(p))
	}

	return n
}

// isBidiControl reports whether r changes the direction of the text around it.
// Such a character can make the words of a line appear in another order, so it
// is dropped like a control character.
func isBidiControl(r rune) bool {
	return r == '\u061c' || r == '\u200e' || r == '\u200f' ||
		r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069'
}
