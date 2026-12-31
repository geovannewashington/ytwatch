package youtube

import (
	"encoding/json"
	"math"

	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/storyboard"
)

// addExtras adds to details what the answer of yt-dlp has and media.Video does
// not read by itself, which the watch page gives otherwise: the small pictures,
// the "most replayed" graph and whether there are captions.
func addExtras(details *media.Video, answer []byte) {
	var video struct {
		Heatmap []struct {
			Value float64 `json:"value"`
		} `json:"heatmap"`
		Subtitles map[string]json.RawMessage `json:"subtitles"`
		Automatic map[string]json.RawMessage `json:"automatic_captions"`
	}
	if err := json.Unmarshal(answer, &video); err != nil {
		return
	}

	for _, point := range video.Heatmap[:min(len(video.Heatmap), maxHeatmap)] {
		details.Heatmap = append(details.Heatmap, min(1, max(0, point.Value)))
	}

	// The chat replay of a past stream is listed as a subtitle.
	delete(video.Subtitles, "live_chat")

	// An empty list may be one that was refused, so it says nothing.
	if len(video.Subtitles) > 0 || len(video.Automatic) > 0 {
		details.CaptionsKnown, details.Captions = true, true
	}

	// The pictures of a live stream cannot be read from this answer.
	if !details.IsLive {
		details.StoryboardSheets = parseStoryboardSheets(answer)
	}
}

// parseStoryboardSheets reads the small pictures of a video from the answer of
// yt-dlp, which lists each size as a "format" with one fragment for every
// sheet. It returns nil when there is none. The addresses are checked when they
// are used, see storyboard.FromSheets.
func parseStoryboardSheets(answer []byte) []storyboard.Sheets {
	var video struct {
		Duration float64 `json:"duration"`
		Formats  []struct {
			Note      string  `json:"format_note"`
			Width     int     `json:"width"`
			Height    int     `json:"height"`
			Columns   int     `json:"columns"`
			Rows      int     `json:"rows"`
			FPS       float64 `json:"fps"`
			Fragments []struct {
				URL string `json:"url"`
			} `json:"fragments"`
		} `json:"formats"`
	}
	if err := json.Unmarshal(answer, &video); err != nil {
		return nil
	}

	var sizes []storyboard.Sheets
	for _, format := range video.Formats {
		if format.Note != "storyboard" {
			continue
		}

		// yt-dlp gives the frames of a second, not the number of frames.
		sheets := storyboard.Sheets{
			Width: format.Width, Height: format.Height,
			Cols: format.Columns, Rows: format.Rows,
			Count: int(math.Round(format.FPS * video.Duration)),
		}
		for _, fragment := range format.Fragments {
			sheets.URLs = append(sheets.URLs, fragment.URL)
		}
		sizes = append(sizes, sheets)
	}

	return sizes
}
