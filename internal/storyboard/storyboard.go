// Package storyboard prepares the small pictures that the seek bar shows under
// the mouse, like YouTube does.
//
// The watch page of a video describes them in one "spec" string. The pictures
// are in sheets: image files with a grid of frames, one frame for every few
// seconds of the video. mpv can draw a raw picture on the screen from a file
// (overlay-add), but not a JPEG or WebP, so each sheet is downloaded and written as raw
// BGRA pixels. The seek bar then shows a frame by its place in the sheet, and
// needs no program to cut it out.
package storyboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // the sheets are JPEG, or WebP with the name of a JPEG
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // YouTube serves the sheets as WebP, whatever their name says
)

const (
	// WantedWidth is the width of a frame that is chosen when there is a choice.
	// Small frames are made this wide, and 320 pixel ones are kept as they are.
	WantedWidth = 320

	// MaxRawBytes is the most raw pixels that are kept for one video. A long
	// video gets smaller frames, because the files are in the temporary folder,
	// which is often in memory.
	MaxRawBytes = 64 << 20

	// Limits for what the page and the sheets may make ytwatch do.
	maxSpec        = 8 << 10
	maxLevels      = 8
	maxSheets      = 120
	maxSheetBytes  = 4 << 20
	maxSheetSide   = 2048
	maxURL         = 1024
	fetchTimeout   = 15 * time.Second
	fetchWorkers   = 4
	maxFrameSide   = 640
	minFrameWidth  = 48 // the smallest frames YouTube has
	maxFrameCount  = 20000
	maxCellsPerRow = 20

	// LiveInterval is the milliseconds of a live stream between two frames. The
	// live spec does not say it. On every stream that was measured, a sheet of
	// 3 by 3 frames covered 45 seconds, so a frame is 5 seconds.
	LiveInterval = 5000

	// LiveOriginShift is how long before the start time of a stream, from its
	// watch page, the pictures begin to count. A picture is the one of a segment of
	// the stream, and the number of the picture is the number of the segment, which
	// counts from before the broadcast starts. It is not on the watch page, so this
	// is measured: 8.6, 10.3, 15 and 19.9 seconds on four streams, which is
	// between one and four pictures. The middle of it is used.
	LiveOriginShift = 12 * time.Second

	// maxLiveSheet bounds the sheet number of a live stream: about a year of
	// stream. The number counts from the start of the stream.
	maxLiveSheet = 700_000

	// liveKeep is how many sheets of a live stream stay in the folder. They are
	// raw pixels in a folder that is often in memory, so about the size of
	// MaxRawBytes, and older ones go. It is 75 minutes of the stream. A stream can
	// be rewound as far as its DVR window (an hour or more), and what is older
	// than the sheets has no picture.
	liveKeep = 100

	// liveRefresh is how many of the newest sheets are fetched again on every
	// round, because they are not whole yet: frames are added as the stream goes.
	liveRefresh = 2

	// liveTries is how many rounds a sheet that is not new any more is asked
	// for again when it cannot be fetched.
	liveTries = 3
)

// Level is one size of frame the page describes.
type Level struct {
	Width, Height int    // of one frame, in pixels
	Count         int    // the number of frames of the video
	Cols, Rows    int    // the frames in one sheet
	Interval      int    // milliseconds of video between two frames; 0: spread over the video
	Name          string // the name of the sheet file, with $M for its number
	Sigh          string // the signature that goes with the address

	// Live marks the level of a live stream. It has no count: sheets are added
	// as the stream goes, and each one is found by its number from the start.
	Live bool
}

// Frames is the number of frames in one full sheet.
func (l Level) Frames() int { return l.Cols * l.Rows }

// Sheets is the number of sheets of the level.
func (l Level) Sheets() int { return (l.Count + l.Frames() - 1) / l.Frames() }

// hasSheet reports whether sheet can be a sheet of the level.
func (l Level) hasSheet(sheet int) bool {
	if l.Live {
		return sheet >= 0 && sheet <= maxLiveSheet
	}

	return sheet >= 0 && sheet < l.Sheets()
}

// LiveSheet is the sheet of a live stream that holds the frame at elapsed from
// its start.
func LiveSheet(elapsed time.Duration, l Level) int {
	if elapsed <= 0 || l.Frames() == 0 {
		return 0
	}

	return int(elapsed / (time.Duration(l.Interval) * time.Millisecond * time.Duration(l.Frames())))
}

// RawBytes is the size of all the frames of the level as raw pixels.
func (l Level) RawBytes() int { return l.Count * l.Width * l.Height * 4 }

// Spec is a parsed storyboard description.
type Spec struct {
	base   string
	Levels []Level
	live   bool
	// sheets are the addresses of the sheets of each level, for a spec that was
	// made by FromSheets and so has no base address.
	sheets [][]string
}

// Sheets is one size of the pictures of a video, given with the address of
// every sheet instead of a spec string. This is what yt-dlp reports.
type Sheets struct {
	Width, Height int // of one frame, in pixels
	Cols, Rows    int // the frames in one sheet
	Count         int // the number of frames of the video
	URLs          []string
}

// FromSheets makes the Spec of a video from its sheets. The frames are spread
// over the video. A size that cannot be used is left out, and an address that is
// not allowed is refused by SheetURL, as one from a watch page is.
func FromSheets(sizes []Sheets) (Spec, error) {
	var result Spec
	for _, size := range sizes {
		if len(result.Levels) == maxLevels {
			break
		}

		level := Level{
			Width: size.Width, Height: size.Height, Cols: size.Cols, Rows: size.Rows,
			Count: size.Count, Name: "sheet",
		}
		if len(size.URLs) == 0 || level.Frames() <= 0 {
			continue
		}

		// The count is computed, so it may be a frame more than the sheets hold.
		level.Count = min(level.Count, len(size.URLs)*level.Frames())
		if !sane(level) {
			continue
		}

		result.Levels = append(result.Levels, level)
		result.sheets = append(result.sheets, size.URLs)
	}

	if len(result.Levels) == 0 {
		return Spec{}, errors.New("no storyboard")
	}

	return result, nil
}

// Parse reads the spec string of the watch page: an address with $L and $N in
// it, then one description for each level, separated by "|". A level is
// width#height#count#columns#rows#interval#name#signature.
//
// A live stream has another spec: an address with $M in it, then
// width#height#columns#rows, and only one size.
func Parse(spec string) (Spec, error) {
	if spec == "" || len(spec) > maxSpec {
		return Spec{}, errors.New("no storyboard")
	}
	if !strings.Contains(spec, "|") {
		return parseLive(spec)
	}

	parts := strings.Split(spec, "|")
	if len(parts) < 2 || len(parts)-1 > maxLevels {
		return Spec{}, errors.New("unexpected storyboard")
	}

	result := Spec{base: parts[0]}
	if !strings.Contains(result.base, "$L") || !strings.Contains(result.base, "$N") {
		return Spec{}, errors.New("unexpected storyboard address")
	}

	for _, part := range parts[1:] {
		fields := strings.Split(part, "#")
		if len(fields) < 8 {
			result.Levels = append(result.Levels, Level{})
			continue
		}

		numbers := make([]int, 6)
		valid := true
		for i := range numbers {
			n, err := strconv.Atoi(fields[i])
			if err != nil || n < 0 {
				valid = false
			}
			numbers[i] = n
		}

		level := Level{
			Width: numbers[0], Height: numbers[1], Count: numbers[2], Cols: numbers[3], Rows: numbers[4], Interval: numbers[5],
			Name: fields[6], Sigh: fields[7],
		}
		if !valid || !sane(level) {
			level = Level{} // an unusable level stays in its place, so the indexes hold
		}
		result.Levels = append(result.Levels, level)
	}

	return result, nil
}

// parseLive reads the spec of a live stream.
func parseLive(spec string) (Spec, error) {
	base, rest, found := strings.Cut(spec, "#")
	if !found || !strings.Contains(base, "$M") {
		return Spec{}, errors.New("unexpected storyboard")
	}

	fields := strings.Split(rest, "#")
	if len(fields) < 4 {
		return Spec{}, errors.New("unexpected storyboard")
	}

	numbers := make([]int, 4)
	for i := range numbers {
		n, err := strconv.Atoi(fields[i])
		if err != nil || n < 0 {
			return Spec{}, errors.New("unexpected storyboard")
		}
		numbers[i] = n
	}

	level := Level{Width: numbers[0], Height: numbers[1], Cols: numbers[2], Rows: numbers[3], Interval: LiveInterval, Live: true}
	if !sane(level) {
		return Spec{}, errors.New("unusable storyboard")
	}

	return Spec{base: base, Levels: []Level{level}, live: true}, nil
}

func sane(l Level) bool {
	frames := l.Width > 0 && l.Width <= maxFrameSide && l.Height > 0 && l.Height <= maxFrameSide &&
		l.Cols > 0 && l.Cols <= maxCellsPerRow && l.Rows > 0 && l.Rows <= maxCellsPerRow &&
		l.Cols*l.Width <= maxSheetSide && l.Rows*l.Height <= maxSheetSide
	if l.Live {
		return frames
	}

	return frames && l.Count > 0 && l.Count <= maxFrameCount &&
		l.Name != "" && len(l.Name) < 64 && l.Sheets() <= maxSheets
}

// Choose picks the level to use: the one whose frames keep the most detail
// when they are made to fit in MaxRawBytes (see FrameSize). Of two that keep as
// much, the smaller one is used, because it is less to download. It returns
// false when no level can be used. A level without an interval is used when the
// length of the video is known.
func (s Spec) Choose(duration time.Duration) (index int, level Level, ok bool) {
	best, bestWidth := -1, 0

	for i, l := range s.Levels {
		if l.Width == 0 || (l.Interval == 0 && duration <= 0) {
			continue
		}

		kept := fitWidth(l)
		if kept < minFrameWidth {
			continue
		}
		if best < 0 || kept > bestWidth || kept == bestWidth && l.Width < s.Levels[best].Width {
			best, bestWidth = i, kept
		}
	}
	if best < 0 {
		return 0, Level{}, false
	}

	return best, s.Levels[best], true
}

// fitWidth is the width of the widest frames of the level that all fit in
// MaxRawBytes, at most the width the level has. A long video has many frames,
// so its frames are made smaller than the sheets have them. They keep more
// detail from the big frames than a small level made bigger would have.
func fitWidth(l Level) int {
	if l.Live || l.Count <= 0 || l.Height <= 0 {
		return l.Width
	}

	room := float64(MaxRawBytes) / float64(4*l.Count) * float64(l.Width) / float64(l.Height)

	return min(l.Width, int(math.Sqrt(room)))
}

// SheetURL is the address of one sheet of a level. It is on YouTube's image
// servers over https, or it is refused: the address comes from a web page.
func (s Spec) SheetURL(index, sheet int) (string, error) {
	if index < 0 || index >= len(s.Levels) || s.Levels[index].Width == 0 {
		return "", errors.New("no such level")
	}

	level := s.Levels[index]
	if !level.hasSheet(sheet) {
		return "", errors.New("no such sheet")
	}

	if s.sheets != nil {
		address := s.sheets[index][sheet]
		if !AddressAllowed(address) {
			return "", errors.New("storyboard address not allowed")
		}

		return address, nil
	}

	if s.live {
		// The signature is part of the address already.
		address := strings.ReplaceAll(s.base, "$M", strconv.Itoa(sheet))
		if !AddressAllowed(address) {
			return "", errors.New("storyboard address not allowed")
		}

		return address, nil
	}

	name := strings.ReplaceAll(level.Name, "$M", strconv.Itoa(sheet))
	address := strings.ReplaceAll(s.base, "$L", strconv.Itoa(index))
	address = strings.ReplaceAll(address, "$N", name)

	sep := "?"
	if strings.Contains(address, "?") {
		sep = "&"
	}
	address += sep + "sigh=" + url.QueryEscape(level.Sigh)

	if !AddressAllowed(address) {
		return "", errors.New("storyboard address not allowed")
	}

	return address, nil
}

// AddressAllowed reports whether address is an https address on YouTube's image
// servers (ytimg.com), with nothing that hides another place in it.
func AddressAllowed(address string) bool {
	if len(address) == 0 || len(address) > maxURL {
		return false
	}
	for _, r := range address {
		if r <= ' ' || r == 0x7f || strings.ContainsRune("\"'<>\\`", r) {
			return false
		}
	}

	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}

	host := strings.ToLower(u.Hostname())

	return strings.HasSuffix(host, ".ytimg.com") && len(host) > len(".ytimg.com")
}

// SheetName is the name of the file of a sheet in the folder of the video.
func SheetName(sheet int) string { return fmt.Sprintf("sheet-%d.bgra", sheet) }

// Raw makes the raw pixels of a sheet from its picture (JPEG or WebP): width by height frames of
// the level's size as BGRA, with a row after row of exactly cols*frame width
// pixels, so that a frame is found by its place. A sheet that is smaller than
// it should be (the last one has fewer rows) or bigger is cut or left black.
func Raw(level Level, sheetImage []byte, sheet int) ([]byte, error) {
	if !sane(level) || !level.hasSheet(sheet) {
		return nil, errors.New("no such sheet")
	}

	config, _, err := image.DecodeConfig(bytes.NewReader(sheetImage))
	if err != nil {
		return nil, err
	}
	// The size is read before the picture is, so a small file that claims to be
	// huge cannot make ytwatch allocate it.
	if config.Width <= 0 || config.Height <= 0 || config.Width > maxSheetSide || config.Height > maxSheetSide {
		return nil, errors.New("storyboard sheet has an unexpected size")
	}

	picture, _, err := image.Decode(bytes.NewReader(sheetImage))
	if err != nil {
		return nil, err
	}

	// The last sheet of a video has fewer rows. A live sheet has all of them,
	// with empty frames where the stream has not got to.
	rows := level.Rows
	if left := level.Count - sheet*level.Frames(); !level.Live && left < level.Frames() {
		rows = (left + level.Cols - 1) / level.Cols
	}

	// Each frame goes from its place in the sheet to its place in the output,
	// bigger when the frames are small.
	frameW, frameH := FrameSize(level)
	width, height := level.Cols*frameW, rows*frameH
	scaled := image.NewRGBA(image.Rect(0, 0, width, height))
	bounds := picture.Bounds()

	for k := 0; k < rows*level.Cols; k++ {
		col, row := k%level.Cols, k/level.Cols
		from := image.Rect(col*level.Width, row*level.Height, (col+1)*level.Width, (row+1)*level.Height).
			Add(bounds.Min).Intersect(bounds)
		to := image.Rect(col*frameW, row*frameH, (col+1)*frameW, (row+1)*frameH)
		if from.Empty() {
			continue
		}

		if frameW == level.Width && frameH == level.Height {
			draw.Draw(scaled, to, picture, from.Min, draw.Src)
		} else {
			draw.BiLinear.Scale(scaled, to, picture, from, draw.Src, nil)
		}
	}

	// The pixels are RGBA in the picture and BGRA for mpv.
	raw := scaled.Pix
	for i := 0; i+3 < len(raw); i += 4 {
		raw[i], raw[i+2], raw[i+3] = raw[i+2], raw[i], 0xff
	}

	return raw, nil
}

// FrameSize is the size of a frame as it is drawn: made smaller when the frames
// of a long video would not fit in MaxRawBytes, and a small frame is made
// bigger, to WantedWidth or else to a smaller step, as long as the pixels still
// fit. A frame that is big enough is not changed, nor is one of a live stream.
func FrameSize(l Level) (width, height int) {
	// The sheets of a live stream are many and grow, so their frames stay small.
	if l.Live || l.Width <= 0 || l.Height <= 0 {
		return l.Width, l.Height
	}
	if fit := fitWidth(l); fit < l.Width {
		return fit, l.Height * fit / l.Width
	}
	if l.Width >= WantedWidth*4/5 {
		return l.Width, l.Height
	}

	for _, wide := range []int{WantedWidth, WantedWidth * 2 / 3} {
		high := (l.Height*wide + l.Width/2) / l.Width
		if wide > l.Width && high <= maxFrameSide && l.Count*wide*high*4 <= MaxRawBytes {
			return wide, high
		}
	}

	return l.Width, l.Height
}

// checkRedirect lets a redirect go on only to YouTube's image servers, like the
// first address, and not for long.
func checkRedirect(next *http.Request, via []*http.Request) error {
	if len(via) >= 3 || !AddressAllowed(next.URL.String()) {
		return errors.New("redirect not allowed")
	}

	return nil
}

// fetch downloads a sheet. It is a variable so that tests do not use the
// network.
var fetch = func(ctx context.Context, address string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:130.0) Gecko/20100101 Firefox/130.0")

	client := &http.Client{CheckRedirect: checkRedirect}

	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("youtube returned %s", response.Status)
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, maxSheetBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSheetBytes {
		return nil, errors.New("storyboard sheet is too large")
	}

	return data, nil
}

// Download fetches the sheets of a level into dir, a few at a time, as raw
// files named SheetName. A file appears when it is whole. It returns when all
// are done or ctx ends, and reports how many sheets are there.
func Download(ctx context.Context, spec Spec, index int, dir string) int {
	level := spec.Levels[index]

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		done int
		next = make(chan int)
	)

	for range fetchWorkers {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for sheet := range next {
				if writeSheet(ctx, spec, index, level, sheet, dir) {
					mu.Lock()
					done++
					mu.Unlock()
				}
			}
		}()
	}

	for sheet := 0; sheet < level.Sheets(); sheet++ {
		select {
		case next <- sheet:
		case <-ctx.Done():
			sheet = level.Sheets()
		}
	}
	close(next)
	wg.Wait()

	return done
}

func writeSheet(ctx context.Context, spec Spec, index int, level Level, sheet int, dir string) bool {
	address, err := spec.SheetURL(index, sheet)
	if err != nil {
		return false
	}

	data, err := fetch(ctx, address)
	if err != nil {
		return false
	}

	raw, err := Raw(level, data, sheet)
	if err != nil {
		return false
	}

	// Written aside and renamed, so a reader sees a whole file or none.
	path := filepath.Join(dir, SheetName(sheet))
	temporary := path + ".part"
	if err := os.WriteFile(temporary, raw, 0o600); err != nil {
		return false
	}

	return os.Rename(temporary, path) == nil
}

// clock is the time of the follower of a live stream. It is a variable so that
// tests do not wait.
var clock = time.Now

// livePoll is the time between two rounds of the follower of a live stream.
var livePoll = 15 * time.Second

// FollowLive keeps the sheets of a live stream in dir, as raw files named
// SheetName, until ctx ends. start is when the stream began, which tells which
// sheet is the newest. It first takes the last liveKeep sheets, which is as far
// back as the stream can be rewound with a picture, and then goes on taking the
// new ones. The newest sheets are taken again each time, because frames are added
// to them. A sheet that is not found, as the stream is ahead of its pictures for
// a while, is asked for again, but not forever. Sheets that are older than
// liveKeep are deleted.
func FollowLive(ctx context.Context, spec Spec, index int, dir string, start time.Time) {
	if !spec.live || index < 0 || index >= len(spec.Levels) {
		return
	}

	level := spec.Levels[index]
	oldest := max(LiveSheet(clock().Sub(start), level)-liveKeep+1, 0) // the oldest sheet that may be in dir
	whole := map[int]bool{}
	tries := map[int]int{}

	for {
		newest := LiveSheet(clock().Sub(start), level)

		var wanted []int
		for sheet := max(newest-liveKeep+1, 0); sheet <= newest; sheet++ {
			if !whole[sheet] {
				wanted = append(wanted, sheet)
			}
		}

		for sheet, ok := range fetchSheets(ctx, spec, index, level, wanted, dir) {
			if sheet > newest-liveRefresh {
				continue // not whole yet: asked for again next time
			}
			if tries[sheet]++; ok || tries[sheet] >= liveTries {
				whole[sheet] = true
			}
		}

		for ; oldest <= newest-liveKeep; oldest++ {
			_ = os.Remove(filepath.Join(dir, SheetName(oldest)))
			delete(whole, oldest)
			delete(tries, oldest)
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(livePoll):
		}
	}
}

// fetchSheets writes the sheets into dir, a few at a time, and tells which of
// them could be fetched.
func fetchSheets(ctx context.Context, spec Spec, index int, level Level, sheets []int, dir string) map[int]bool {
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results = make(map[int]bool, len(sheets))
		next    = make(chan int)
	)

	for range fetchWorkers {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for sheet := range next {
				ok := writeSheet(ctx, spec, index, level, sheet, dir)

				mu.Lock()
				results[sheet] = ok
				mu.Unlock()
			}
		}()
	}

feeding:
	for _, sheet := range sheets {
		select {
		case next <- sheet:
		case <-ctx.Done():
			break feeding
		}
	}
	close(next)
	wg.Wait()

	return results
}
