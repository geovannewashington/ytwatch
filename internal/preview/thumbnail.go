package preview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/geovannewashington/ytwatch/internal/media"
)

var cacheDir = filepath.Join(userCacheDir(), "ytwatch", "thumbnails")

func userCacheDir() string {
	if value := os.Getenv("XDG_CACHE_HOME"); value != "" {
		return value
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}

	return filepath.Join(home, ".cache")
}

// Prune deletes thumbnails older than maxAge, then the oldest ones until the
// folder is no larger than maxBytes. Errors are ignored: a file that cannot be
// deleted now is tried again at the next start.
func Prune(maxAge time.Duration, maxBytes int64, now time.Time) {
	prune(cacheDir, maxAge, maxBytes, now)
}

func prune(dir string, maxAge time.Duration, maxBytes int64, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	type cached struct {
		path string
		size int64
		when time.Time
	}

	var kept []cached
	var total int64

	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		path := filepath.Join(dir, entry.Name())
		if now.Sub(info.ModTime()) > maxAge {
			_ = os.Remove(path)
			continue
		}

		kept = append(kept, cached{path, info.Size(), info.ModTime()})
		total += info.Size()
	}

	sort.Slice(kept, func(i, j int) bool { return kept[i].when.Before(kept[j].when) })
	for _, f := range kept {
		if total <= maxBytes {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

// validFileID reports whether id is safe to use as a cache file name. The limit
// is high enough for playlist ids, which are about 34 characters.
func validFileID(id string) bool {
	if len(id) < 6 || len(id) > 64 {
		return false
	}

	for _, r := range id {
		if !((r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '_' || r == '-') {
			return false
		}
	}

	return true
}

// cacheVersion is part of the cache file name. Raise it when the choice of
// thumbnails improves, so old low-resolution files are not reused.
const cacheVersion = "q3"

// errUnusable marks a candidate that is missing or in a format the overlay may
// not read, so the next candidate is tried. Network errors are not wrapped in
// it: they fail the download so a bad moment does not cache a worse image.
var errUnusable = errors.New("thumbnail not usable")

// LiveTTL is how long the thumbnail of a stream on air, or one that is about
// to start, counts as current. YouTube changes these while the video stays the
// same, so they must not be cached for days like the thumbnail of a recording.
const LiveTTL = 2 * time.Minute

// cacheCurrent reports whether a cached thumbnail file can still be used.
func cacheCurrent(live bool, modTime, now time.Time) bool {
	return !live || now.Sub(modTime) < LiveTTL
}

// Download saves the best usable thumbnail of v and returns its path.
func Download(ctx context.Context, v media.Video) (string, error) {
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return "", err
	}
	if !validFileID(v.ID) {
		return "", errors.New("invalid video ID")
	}

	candidates := v.ThumbnailCandidates()
	if len(candidates) == 0 {
		return "", errors.New("no valid HTTPS thumbnail URL")
	}

	destination := filepath.Join(cacheDir, v.ID+"-"+cacheVersion+".jpg")
	live := v.IsCurrentlyLive() || v.IsUpcoming()
	stale := "" // an outdated file, used only if the download fails
	if info, err := os.Stat(destination); err == nil && info.Size() > 0 {
		now := time.Now()
		if cacheCurrent(live, info.ModTime(), now) {
			if !live {
				// A file in use stays young, so Prune removes unused files
				// first. A live one keeps its age: it is what tells when the
				// thumbnail must be fetched again.
				_ = os.Chtimes(destination, now, now)
			}
			return destination, nil
		}
		stale = destination
	}

	var data []byte
	for _, candidate := range candidates {
		image, err := fetchImage(ctx, candidate)
		if errors.Is(err, errUnusable) {
			continue
		}
		if err != nil {
			if stale != "" {
				return stale, nil // an old thumbnail is better than none
			}
			return "", err
		}
		data = image
		break
	}

	if data == nil {
		if stale != "" {
			return stale, nil
		}
		return "", errors.New("no usable thumbnail")
	}

	// The file name is unique: a prefetch and a normal load of the same
	// thumbnail can run at the same time, and must not write the same file.
	file, err := os.CreateTemp(cacheDir, v.ID+"-*.tmp")
	if err != nil {
		return "", err
	}

	temp := file.Name()
	_, writeErr := file.Write(data)
	if closeErr := file.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(temp)
		return "", writeErr
	}

	if err := os.Rename(temp, destination); err != nil {
		_ = os.Remove(temp)
		return "", err
	}

	return destination, nil
}

// fetchImage downloads one candidate. WebP is rejected because it is often
// served under a .jpg name and not every ueberzugpp build can read it.
func fetchImage(ctx context.Context, thumbURL string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, thumbURL, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) ytwatch/1.0")

	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusForbidden, http.StatusGone:
		return nil, errUnusable
	default:
		return nil, fmt.Errorf("thumbnail server returned %s", response.Status)
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, 5*1024*1024+1))
	if err != nil {
		return nil, err
	}

	if len(data) == 0 || len(data) > 5*1024*1024 {
		return nil, errUnusable
	}
	if http.DetectContentType(data) == "image/webp" {
		return nil, errUnusable
	}

	return data, nil
}

// Overlay draws images over the terminal with one ueberzugpp: the thumbnail, and
// the GIF of the selected comment. There is one process because its tmux hooks,
// which hide the images when the window changes, know only the last one started.
type Overlay struct {
	output string // ueberzugpp --output value; empty lets ueberzugpp choose

	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	done   chan error
	active bool

	thumbnail, gif layer

	size termSize      // of the terminal when ueberzugpp started
	desk desktop       // keeps the windows in their places, or nil
	stop chan struct{} // closed when the overlay ends
	wake chan struct{} // asks for a look at the places of the windows

	terminal string    // the id of its window, see grid.find
	typedAt  time.Time // the last key, see Typed

	started time.Time
	crashes int       // one after the other
	retryAt time.Time // ueberzugpp is not started before it
}

// layer is one of the images.
type layer struct {
	visible bool       // an image was added and not removed since
	shown   placement  // what was added last; valid while visible
	pending *placement // newest request not sent yet
	timer   *time.Timer
	lastAdd time.Time
	waits   bool // pending waits, see mustWait and crashedLocked
}

type placement struct {
	path       string
	x, y, w, h int

	imageW, imageH int // in pixels, 0 when unknown
}

// addGap is the shortest time between two add commands. ueberzugpp makes a
// new window for every add, so adds sent at key repeat speed (30 a second)
// pile up in its queue and the image lags, flickers or ends misplaced.
// Requests in between are dropped; the newest one is always sent.
const addGap = 150 * time.Millisecond

// ShowsGIFs reports whether an --output value of ueberzugpp gives a window that
// moves a GIF. The others write to the terminal, where text scrolls over them.
func ShowsGIFs(output string) bool { return output == "wayland" || output == "x11" }

// Configure sets the ueberzugpp --output value, see Output.Ueberzug.
func (o *Overlay) Configure(output string) {
	o.output, o.desk = output, nil
	if output == "wayland" {
		o.desk = detectDesktop(os.Getenv)
	}
}

func Available() bool {
	_, err := exec.LookPath("ueberzugpp")
	return err == nil
}

// startLocked starts ueberzugpp when it does not run. It measures the terminal
// only when it starts, so after the size of the font or the window changed it is
// started again: the images would have the wrong size and place.
func (o *Overlay) startLocked() bool {
	size := terminalSize()
	if o.active && o.cmd != nil && o.cmd.Process != nil {
		select {
		case <-o.done:
			o.crashedLocked()
		default:
			if size == o.size {
				return true
			}
			o.killLocked()
		}
	}
	if time.Now().Before(o.retryAt) {
		return false
	}

	path, err := exec.LookPath("ueberzugpp")
	if err != nil {
		return false
	}

	// ueberzugpp moves a GIF only when libvips reads it.
	args := []string{"layer", "--no-opencv"}
	if o.output != "" {
		args = append(args, "--output", o.output)
	}

	if h, ok := o.desk.(hyprland); ok {
		h.addRules()
	}

	cmd := exec.Command(path, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return false
	}

	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return false
	}

	done := make(chan error, 1)
	o.cmd, o.stdin, o.done, o.active, o.size, o.started = cmd, stdin, done, true, size, time.Now()
	go func() {
		done <- cmd.Wait()

		o.mu.Lock()
		defer o.mu.Unlock()
		if o.cmd == cmd { // nobody ended it
			o.crashedLocked()
		}
	}()

	if o.desk != nil && o.stop == nil {
		o.stop, o.wake = make(chan struct{}), make(chan struct{}, 1)
		go o.desk.watch(o.stop, o.look)
		go o.keepPlaces(o.stop, o.wake)
	}

	return true
}

const (
	firstRetry = 200 * time.Millisecond
	lastRetry  = 10 * time.Second
	livesWell  = 5 * time.Second // an end after it is not one more crash in a row
)

// crashedLocked makes the images come back after ueberzugpp ended by itself. It
// does so on Hyprland and niri when no window has the focus.
func (o *Overlay) crashedLocked() {
	if time.Since(o.started) > livesWell {
		o.crashes = 0
	}
	wait := min(firstRetry<<max(0, min(o.crashes, 10)-3), lastRetry)
	o.crashes++
	o.retryAt = time.Now().Add(wait)

	for _, l := range []*layer{&o.thumbnail, &o.gif} {
		if l.visible && l.shown.path != "" && l.pending == nil {
			shown := l.shown
			l.pending = &shown
		}
		l.waits = l.pending != nil
	}
	o.forgetLocked()

	time.AfterFunc(wait, func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.flushWaitingLocked()
	})
}

// flushWaitingLocked sends the images that waited, if they can be shown now.
func (o *Overlay) flushWaitingLocked() {
	for _, l := range []*layer{&o.thumbnail, &o.gif} {
		if l.waits {
			l.waits = false
			o.flushLocked(l)
		}
	}
}

// forgetLocked drops an ueberzugpp that ended.
func (o *Overlay) forgetLocked() {
	if o.stdin != nil {
		_ = o.stdin.Close()
	}

	o.cmd, o.stdin, o.done, o.active = nil, nil, nil, false
	o.thumbnail.visible, o.gif.visible = false, false
}

// killLocked ends ueberzugpp at once. When it ends by itself it takes away the
// tmux hooks, also those of the next one, so it gets no time for that.
func (o *Overlay) killLocked() {
	if o.cmd != nil && o.cmd.Process != nil {
		_ = o.cmd.Process.Kill()
		_ = os.Remove(filepath.Join(os.TempDir(), fmt.Sprintf("ueberzugpp-%d.socket", o.cmd.Process.Pid)))
	}
	o.forgetLocked()
}

// focusReturns is how long the focus can be away after a new image on niri.
const focusReturns = time.Second

// TakesFocus reports whether a change of focus now comes from an image that was
// just added. On niri every new window gets the focus, and ueberzugpp gives it
// back to the terminal.
func (o *Overlay) TakesFocus() bool {
	o.mu.Lock()
	defer o.mu.Unlock()

	return o.stealsFocus() && (time.Since(o.thumbnail.lastAdd) < focusReturns || time.Since(o.gif.lastAdd) < focusReturns)
}

func (o *Overlay) stealsFocus() bool {
	_, ok := o.desk.(niri)
	return ok
}

// SettleTimes are the times after a change of the layout at which the image is
// sent again, for a tmux hook that hid it. On niri each time takes the focus, so
// there is one, when the first image has settled.
func (o *Overlay) SettleTimes() []time.Duration {
	if o.stealsFocus() {
		return []time.Duration{focusReturns + 2*addGap}
	}

	return []time.Duration{250 * time.Millisecond, 900 * time.Millisecond}
}

// GIFShown reports whether the window of the GIF is there, and does not wait or
// end again and again.
func (o *Overlay) GIFShown() bool {
	o.mu.Lock()
	defer o.mu.Unlock()

	return o.active && o.gif.visible && !o.gif.waits &&
		time.Since(o.gif.lastAdd) >= gifOpens && (o.crashes == 0 || time.Since(o.started) > time.Second)
}

// gifOpens is how long the window of an image can take to open.
const gifOpens = 200 * time.Millisecond

// look asks keepPlaces to check the windows. It never waits.
func (o *Overlay) look() {
	o.mu.Lock()
	wake := o.wake
	o.mu.Unlock()

	select {
	case wake <- struct{}{}:
	default: // it is about to look already
	}
}

// deskLooks are the times after a change at which the windows are checked: the
// window of a new image takes a moment, and ueberzugpp then moves it itself.
var deskLooks = []time.Duration{0, 4, 8, 16, 30, 60, 120, 250}

// keepPlaces keeps the windows of ueberzugpp in their places.
func (o *Overlay) keepPlaces(stop, wake <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case <-wake:
		}

		g, ok := terminalGrid()
		for i := 0; ok && i < len(deskLooks); i++ {
			select {
			case <-stop:
				return
			case <-wake: // something changed again
				g, ok = terminalGrid()
				i = 0
			case <-time.After(deskLooks[i] * time.Millisecond):
			}

			if ok {
				o.fixPlaces(g)
			}
		}
	}
}

func (o *Overlay) fixPlaces(g grid) {
	windows, err := o.desk.windows()
	if err != nil {
		return
	}

	o.mu.Lock()
	terminal, ok := g.find(windows, parentPID, o.terminal, o.typed())
	if !ok {
		o.flushWaitingLocked() // it is not known what they wait for
		o.mu.Unlock()
		return
	}
	o.terminal = terminal.id
	if takesImages(windows, terminal) {
		o.flushWaitingLocked()
	}

	pid := -1
	if o.cmd != nil && o.cmd.Process != nil {
		pid = o.cmd.Process.Pid
	}
	var images []placement
	for _, l := range []*layer{&o.thumbnail, &o.gif} {
		if l.visible && l.shown.path != "" {
			images = append(images, l.shown)
		}
	}
	o.mu.Unlock()

	for _, f := range findFixes(windows, terminal, g, pid, images) {
		_ = o.desk.apply(f, terminal)
	}
}

// Typed tells the overlay that a key came: the window with the focus is then the
// terminal, also when its program has others.
func (o *Overlay) Typed() {
	o.mu.Lock()
	defer o.mu.Unlock()

	o.typedAt = time.Now()
}

// typed reports whether the focus is still where the last key was typed.
func (o *Overlay) typed() bool {
	return time.Since(o.typedAt) < 100*time.Millisecond
}

// mustWait reports whether an image cannot be added now, see takesImages.
func (o *Overlay) mustWait() bool {
	if o.desk == nil {
		return false
	}

	windows, err := o.desk.windows()
	if err != nil {
		return false
	}
	g, ok := terminalGrid()
	if !ok {
		return false
	}
	// The first image comes when ytwatch starts, mostly in the window in use.
	terminal, ok := g.find(windows, parentPID, o.terminal, o.typed() || o.terminal == "")
	if !ok {
		return false
	}
	o.terminal = terminal.id

	return !takesImages(windows, terminal)
}

// sendLocked writes payload to ueberzugpp, and starts it when it does not run.
func (o *Overlay) sendLocked(payload map[string]any) bool {
	return o.startLocked() && o.stdin != nil && o.writeLocked(payload)
}

func (o *Overlay) writeLocked(payload map[string]any) bool {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return false
	}

	encoded = append(encoded, '\n')
	if _, err := o.stdin.Write(encoded); err != nil { // it died
		_ = o.cmd.Process.Kill()
		o.crashedLocked()

		return false
	}

	return true
}

// Show queues the thumbnail; see addGap. It returns false when ueberzugpp cannot
// be started.
func (o *Overlay) Show(path string, x, y, width, height int) bool {
	if path == "" || width < 8 || height < 3 {
		o.Remove()
		return false
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	return o.showLocked(&o.thumbnail, newPlacement(path, x, y, width, height))
}

// ShowGIF queues a GIF, that moves by itself, in width by height cells. It covers text that scrolls, so one that moves away is removed first:
// the wait for the new one would leave it over the wrong comment.
func (o *Overlay) ShowGIF(path string, x, y, width, height int) bool {
	o.mu.Lock()
	defer o.mu.Unlock()

	// This is asked for all the time, so an unchanged one is not read again.
	shown := o.gif.shown
	if o.gif.visible && o.gif.pending == nil && o.size == terminalSize() &&
		shown.path == path && shown.x == x && shown.y == y && shown.w == width && shown.h == height {
		return true
	}

	next := newPlacement(path, x, y, width, height)
	if o.gif.visible && o.gif.shown != next && o.gif.shown != (placement{}) {
		o.removeLocked(&o.gif)
	}

	return o.showLocked(&o.gif, next)
}

func (o *Overlay) showLocked(l *layer, next placement) bool {
	if !o.startLocked() && !time.Now().Before(o.retryAt) {
		return false
	}

	l.pending = &next
	if l.timer != nil {
		return true // the timer will send the newest request
	}
	if wait := addGap - time.Since(l.lastAdd); wait > 0 {
		l.timer = time.AfterFunc(wait, func() { o.flush(l) })
		return true
	}

	o.flushLocked(l)

	return true
}

func (o *Overlay) flush(l *layer) {
	o.mu.Lock()
	defer o.mu.Unlock()
	l.timer = nil
	o.flushLocked(l)
}

// identify gives the name of an image for ueberzugpp.
func (o *Overlay) identify(l *layer) string {
	if l == &o.gif {
		return "ytwatch-gif"
	}

	return "ytwatch-preview"
}

func (o *Overlay) flushLocked(l *layer) {
	p := l.pending
	l.pending = nil
	if p == nil || (l.visible && l.shown == *p) {
		return
	}

	l.waits = time.Now().Before(o.retryAt) || o.mustWait()
	if l.waits {
		l.pending = p // crashedLocked or keepPlaces sends it
		return
	}

	name := o.identify(l)
	l.lastAdd = time.Now()
	// Adding the same identifier replaces the image without a remove.
	l.visible = o.sendLocked(map[string]any{
		"action": "add", "identifier": name, "path": p.path,
		"x": p.x, "y": p.y, "max_width": p.w, "max_height": p.h,
		"scaler": "fit_contain",
	})
	if !l.visible {
		if time.Now().Before(o.retryAt) {
			l.pending, l.waits = p, true
		}
		return
	}

	l.shown = *p
	if o.desk != nil {
		select {
		case o.wake <- struct{}{}:
		default:
		}
	}
}

// Invalidate makes the next Show send the thumbnail again even when it is
// unchanged. The new add replaces the old window, so there is no gap.
func (o *Overlay) Invalidate() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.thumbnail.shown = placement{}
}

// InvalidateGIF does the same for the next ShowGIF.
func (o *Overlay) InvalidateGIF() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.gif.shown = placement{}
}

// Remove takes the thumbnail away.
func (o *Overlay) Remove() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.removeLocked(&o.thumbnail)
}

// RemoveGIF takes the GIF away.
func (o *Overlay) RemoveGIF() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.removeLocked(&o.gif)
}

func (o *Overlay) removeLocked(l *layer) {
	l.pending, l.waits = nil, false
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}

	if !o.active || o.stdin == nil || !l.visible {
		return
	}

	l.visible = false
	_ = o.writeLocked(o.removeCommand(l))
	o.removeAgainLocked(l)
}

func (o *Overlay) removeCommand(l *layer) map[string]any {
	return map[string]any{"action": "remove", "identifier": o.identify(l)}
}

// lateRemoveWindow is how long after an add a remove is sent again.
const lateRemoveWindow = 3 * time.Second

// removeAgainLocked repeats a remove that follows an add closely. ueberzugpp
// makes the window of an add in the background, so a remove that comes before
// the window exists finds nothing, and the window then stays on screen, over
// whatever the user switched to. A remove for an image that is not there does
// nothing.
func (o *Overlay) removeAgainLocked(l *layer) {
	added := l.lastAdd
	if time.Since(added) > lateRemoveWindow {
		return
	}

	for _, wait := range []time.Duration{300 * time.Millisecond, time.Second} {
		time.AfterFunc(wait, func() {
			o.mu.Lock()
			defer o.mu.Unlock()
			// A newer add means the image is wanted again.
			if o.active && o.stdin != nil && !l.visible && l.lastAdd.Equal(added) {
				_ = o.writeLocked(o.removeCommand(l))
			}
		})
	}
}

func (o *Overlay) Close() {
	o.Remove()
	o.RemoveGIF()

	o.mu.Lock()
	defer o.mu.Unlock()

	if o.cmd != nil && o.cmd.Process != nil && o.active {
		_ = o.stdin.Close()
		_ = o.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-o.done:
		case <-time.After(400 * time.Millisecond):
			_ = o.cmd.Process.Kill()
		}
	}
	o.forgetLocked()

	if o.stop != nil {
		close(o.stop)
		o.stop = nil
	}
}

// newPlacement also reads the size of the image, to know its window by.
func newPlacement(path string, x, y, w, h int) placement {
	p := placement{path: path, x: x, y: y, w: w, h: h}
	p.imageW, p.imageH = imageSize(path)

	return p
}

func DescriptionSnippet(value string, maxRunes int) string {
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)

	if len(runes) <= maxRunes {
		return value
	}
	if maxRunes < 2 {
		return string(runes[:maxRunes])
	}

	return string(runes[:maxRunes-1]) + "…"
}
