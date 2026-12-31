// Package captions cleans the automatic captions of YouTube.
//
// The automatic captions are "rolling": each cue has two lines, the line that
// was already on screen on top and the new words below, and a cue of a few
// milliseconds sits between two of them. A player that shows every cue draws
// the old line again while the new one appears, so a stale line stays at the
// bottom. Unroll gives every line one cue of its own.
package captions

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// transition is the longest cue that only moves the lines: it is dropped.
const transition = 0.1

var (
	timing = regexp.MustCompile(`^(?:(\d+):)?(\d{1,2}):(\d{2})[.,](\d{3}) --> (?:(\d+):)?(\d{1,2}):(\d{2})[.,](\d{3})`)
	tags   = regexp.MustCompile(`<[^>]*>`)
)

type cue struct {
	start, end float64
	lines      []string
}

// Unroll turns rolling captions, in the WebVTT or the SubRip format, into plain
// ones. It returns false when the text has no cue, or is not rolling at all, so
// the caller keeps the original.
func Unroll(text string) (string, bool) {
	if strings.HasPrefix(strings.TrimPrefix(text, "\ufeff"), "WEBVTT") {
		return unrollVTT(text)
	}

	return unrollSRT(text)
}

// unrollSRT cuts each cue where the next one starts. YouTube keeps a line of
// the automatic captions on screen until two lines later, so the old line stays
// under the new one; here a line is shown until the next arrives.
func unrollSRT(text string) (string, bool) {
	cues := parse(text)
	if len(cues) == 0 {
		return "", false
	}

	sort.SliceStable(cues, func(i, j int) bool { return cues[i].start < cues[j].start })

	overlap := false
	var out []cue
	for i, c := range cues {
		if i+1 < len(cues) && cues[i+1].start > c.start && cues[i+1].start < c.end {
			c.end, overlap = cues[i+1].start, true
		}
		if c.end-c.start >= transition && len(c.lines) > 0 {
			out = append(out, c)
		}
	}
	if !overlap || len(out) == 0 {
		return "", false
	}

	var b strings.Builder
	for i, c := range out {
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1,
			strings.Replace(stamp(c.start), ".", ",", 1), strings.Replace(stamp(c.end), ".", ",", 1),
			strings.Join(c.lines, "\n"))
	}

	return b.String(), true
}

// unrollVTT is Unroll for WebVTT, where each cue has the old line on top and
// the new one below.
func unrollVTT(vtt string) (string, bool) {
	cues := parse(vtt)
	if len(cues) == 0 {
		return "", false
	}

	var out []cue
	var previous []string // the lines of the cue before, even one that is dropped
	rolling := false

	for _, c := range cues {
		lines := c.lines
		if len(lines) > 1 && len(previous) > 0 && lines[0] == previous[len(previous)-1] {
			lines = lines[1:] // the line that was on screen already
			rolling = true
		}
		previous = c.lines

		if c.end-c.start < transition || len(lines) == 0 {
			continue
		}
		out = append(out, cue{c.start, c.end, lines})
	}
	if !rolling || len(out) == 0 {
		return "", false
	}

	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for _, c := range out {
		fmt.Fprintf(&b, "%s --> %s\n%s\n\n", stamp(c.start), stamp(c.end), strings.Join(c.lines, "\n"))
	}

	return b.String(), true
}

// parse reads the cues. A line of text loses its tags and extra spaces, and a
// line with nothing left is dropped.
func parse(vtt string) []cue {
	var cues []cue
	current := -1 // index of the cue being read

	for _, line := range strings.Split(strings.ReplaceAll(vtt, "\r\n", "\n"), "\n") {
		if m := timing.FindStringSubmatch(line); m != nil {
			cues = append(cues, cue{start: seconds(m[1:5]), end: seconds(m[5:9])})
			current = len(cues) - 1
			continue
		}
		if line == "" { // a line of spaces is text, not the end of the cue
			current = -1
			continue
		}
		if current < 0 {
			continue // the header, or the id of a cue
		}

		text := strings.Join(strings.Fields(tags.ReplaceAllString(line, "")), " ")
		if text != "" {
			cues[current].lines = append(cues[current].lines, text)
		}
	}

	return cues
}

func seconds(m []string) float64 {
	number := func(s string) float64 {
		n, _ := strconv.Atoi(s)
		return float64(n)
	}

	return number(m[0])*3600 + number(m[1])*60 + number(m[2]) + number(m[3])/1000
}

func stamp(s float64) string {
	ms := int(s*1000 + 0.5)

	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// Line is one cue of captions: its times in milliseconds and its text.
type Line struct {
	Start, End int64
	Text       string
}

// Lines reads captions in the WebVTT or SubRip format, unrolled when they are
// rolling.
func Lines(text string) []Line {
	if plain, ok := Unroll(text); ok {
		text = plain
	}

	var lines []Line
	for _, c := range parse(text) {
		if len(c.lines) == 0 || c.end-c.start < transition {
			continue
		}
		lines = append(lines, Line{int64(c.start*1000 + 0.5), int64(c.end*1000 + 0.5), strings.Join(c.lines, " ")})
	}

	return lines
}

// trackSuffix is the pattern of the ID that ends the name of some captions that
// people wrote, as in "en-nP7-2PuUl7o".
const trackSuffix = "-[A-Za-z0-9_-]{11}"

var trackID = regexp.MustCompile(trackSuffix + "$")

// TrackPatterns adds to each name the pattern of the captions with a track ID,
// for the --sub-langs option of yt-dlp.
func TrackPatterns(names []string) []string {
	var patterns []string
	for _, name := range names {
		patterns = append(patterns, name)
		if !strings.HasSuffix(name, "-orig") {
			patterns = append(patterns, name+trackSuffix)
		}
	}

	return patterns
}

// TrackLanguage is the name of a track without its ID.
func TrackLanguage(name string) string { return trackID.ReplaceAllString(name, "") }
