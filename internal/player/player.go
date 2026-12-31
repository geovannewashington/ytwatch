package player

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/geovannewashington/ytwatch/internal/captions"
	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/mpvui"
	"github.com/geovannewashington/ytwatch/internal/quality"
	"github.com/geovannewashington/ytwatch/internal/screen"
	"github.com/geovannewashington/ytwatch/internal/wm"
)

// mpvTitlePrefix identifies windows opened by ytwatch so they can be placed.
const mpvTitlePrefix = "ytwatch | "

// OnWindowPlaced is called after a window ytwatch opened has been moved to
// its workspace, or when the move was given up. The interface uses it to
// redraw the thumbnail, because the terminal is briefly resized while the new
// window is tiled next to it. It may be nil.
var OnWindowPlaced func()

func windowPlaced() {
	if OnWindowPlaced != nil {
		OnWindowPlaced()
	}
}

// Process is a running mpv instance.
type Process struct {
	cmd *exec.Cmd
	out *os.File // mpv's output; a file, not a pipe, so mpv outlives ytwatch

	cancelled atomic.Bool // set by Cancel, read by Wait in another goroutine

	// workDir is a folder only the user can open. It holds mpv's control socket
	// (see Options.ControlSocket) and the files of the controls (see package
	// mpvui). It is removed when mpv ends while ytwatch runs.
	workDir   string
	hasSocket bool // mpv listens on a socket in workDir

	// ended is set when the video played to its end, see Options.WatchEnd.
	ended     atomic.Bool
	stopWatch context.CancelFunc
	watchDone chan struct{} // closed when the watch of the end has read all mpv said

	remote *Remote // only for audio, see Remote

	// stopUI ends the download of the pictures of the seek bar, and uiDone is
	// closed when it is over. Both are nil without the controls of ytwatch.
	stopUI context.CancelFunc
	uiDone <-chan struct{}
}

// Socket is the path of mpv's control socket, or "" when it has none.
func (p *Process) Socket() string {
	if p.workDir == "" || !p.hasSocket {
		return ""
	}

	return filepath.Join(p.workDir, socketName)
}

// Remote controls the playback, or is nil when mpv has a window for that.
func (p *Process) Remote() *Remote { return p.remote }

// Ended reports whether the video played to its end. It is only known when
// Options.WatchEnd was set.
func (p *Process) Ended() bool { return p.ended.Load() }

// cleanUp ends the downloads of the controls, and removes the folder once
// nothing writes to it.
func (p *Process) cleanUp() {
	if p.stopWatch != nil {
		// mpv is gone, so the watch ends by itself when it has read what is left on
		// the socket, such as the end of a Short that was just played. A short wait
		// is the fallback.
		select {
		case <-p.watchDone:
		case <-time.After(time.Second):
		}
		p.stopWatch()
	}
	if p.remote != nil {
		p.remote.close()
	}
	if p.stopUI != nil {
		p.stopUI()
		<-p.uiDone
	}
	if p.workDir != "" {
		_ = os.RemoveAll(p.workDir)
	}
}

// ErrCancelled is returned by Wait after Cancel stopped mpv.
var ErrCancelled = errors.New("playback canceled")

// Cancel stops mpv. mpv runs in its own session (Setsid), so its process
// group id is its pid; the negative pid signals the whole group, which also
// ends the yt-dlp process mpv started.
func (p *Process) Cancel() {
	p.cancelled.Store(true)
	_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
}

// Failure describes an mpv run that ended with an error.
type Failure struct {
	Code   int
	Reason string
}

func (f *Failure) Error() string {
	if f.Reason != "" {
		return fmt.Sprintf("mpv exited with code %d · %s", f.Code, f.Reason)
	}
	return fmt.Sprintf("mpv exited with code %d", f.Code)
}

// Wait blocks until mpv exits. It returns a *Failure when mpv fails.
func (p *Process) Wait() error {
	err := p.cmd.Wait()
	output := tail(p.out)
	p.out.Close()
	p.cleanUp()

	if p.cancelled.Load() {
		return ErrCancelled
	}
	if err == nil {
		return nil
	}

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return err
	}

	return &Failure{Code: exitErr.ExitCode(), Reason: explain(output)}
}

const tailSize = 8 << 10

// tail returns the last bytes of f.
func tail(f *os.File) string {
	info, err := f.Stat()
	if err != nil {
		return ""
	}

	off := max(0, info.Size()-tailSize)
	buf := make([]byte, info.Size()-off)
	n, _ := f.ReadAt(buf, off)

	return string(buf[:n])
}

// explain turns mpv's error output into a short, actionable reason.
func explain(output string) string {
	lower := strings.ToLower(output)
	if strings.Contains(lower, "403 forbidden") {
		return "YouTube refused the video stream (HTTP 403); try again or update yt-dlp"
	}
	if strings.Contains(lower, "sign in to confirm") || strings.Contains(lower, "429") {
		return "YouTube blocked yt-dlp; set cookies_from_browser under [mpv] in config.toml"
	}

	lines := strings.Split(strings.TrimSpace(output), "\n")
	// The generic "Exiting..." line hides the cause, which is an earlier
	// ERROR line from yt-dlp or mpv.
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "ERROR") || strings.Contains(lines[i], "Failed to open") {
			return shorten(strings.TrimSpace(lines[i]))
		}
	}

	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		return shorten(line)
	}

	return ""
}

func shorten(line string) string {
	if len(line) > 160 {
		return line[:160] + "..."
	}
	return line
}

// Options are the choices made in the interface for one playback.
type Options struct {
	// AudioOnly makes mpv play only the audio, with no window. It is controlled
	// with Process.Remote, and it ends when ytwatch does.
	AudioOnly bool
	// Quality is a level of package quality; empty or "best" has no limit.
	Quality string
	// WebSafari adds the web_safari YouTube client. It avoids the HTTP 403
	// errors some videos give with the default client, but costs about 0.8
	// seconds of start time, so it is only used to retry after a 403.
	WebSafari bool
	// ResumeDir is the folder where mpv keeps the position of each video it
	// stops in, so the video starts there next time. Empty turns it off. See
	// package resume.
	ResumeDir string
	// StartOver makes mpv ignore a saved position, to play from the start.
	StartOver bool
	// ControlSocket makes mpv listen on a private socket, so that ytwatch can
	// ask it for the playback time (see PlaybackTime). Only the chat replay
	// needs it.
	ControlSocket bool
	// WatchEnd makes ytwatch learn whether the video played to its end (see
	// Process.Ended). It needs the control socket, which it opens by itself.
	// A Short is not saved by mpv, so this is how its end is known.
	WatchEnd bool
}

// NeedsWebSafari reports whether err is a failure that the web_safari client
// avoids: an HTTP 403 from YouTube, or no format found with the clients that
// are asked first (see lookupSettings).
func NeedsWebSafari(err error) bool {
	var f *Failure
	return errors.As(err, &f) && (strings.Contains(f.Reason, "HTTP 403") || strings.Contains(f.Reason, "format is not available"))
}

// uiInput is what the controls know about the videos that play: for one video
// its title and length, the "most replayed" graph and the pictures of the seek
// bar. Several videos share one mpv, which shows the title of the one that plays.
func uiInput(videos []media.Video) mpvui.Input {
	if len(videos) != 1 {
		return mpvui.Input{}
	}

	v := videos[0]

	// The pictures of a live stream are found by the time from its start.
	var liveStart time.Time
	if v.IsCurrentlyLive() && v.ReleaseTimestamp > 0 {
		liveStart = time.Unix(int64(v.ReleaseTimestamp), 0)
	}

	return mpvui.Input{
		VideoID:          v.ID,
		Title:            v.Title,
		Duration:         time.Duration(v.Duration * float64(time.Second)),
		Heatmap:          v.Heatmap,
		StoryboardSpec:   v.StoryboardSpec,
		StoryboardSheets: v.StoryboardSheets,
		LiveStart:        liveStart,
	}
}

// subtitleArgs are the mpv arguments for the subtitle languages of the config.
// mpv has the subtitles of a video as tracks already, and --slang picks the
// first language that matches. YouTube's automatic captions are only there when
// yt-dlp is asked for them, with write-auto-subs and the languages it may take.
// mpv splits the value of --ytdl-raw-options at commas and has no way to keep
// one, so the languages go to yt-dlp as the alternatives of a regular
// expression (en|pt-BR). The languages are checked by the config, so they hold
// nothing but letters, digits and hyphens, which are not special in it.
//
// For automatic captions YouTube has the speech written down ("en-orig") and a
// translated copy ("en"). The copy is often refused (HTTP 429), and mpv then
// shows nothing, so the written speech comes first.
func subtitleArgs(mpv config.MPV) []string {
	if mpv.Subtitles == "" {
		return nil
	}

	if !mpv.AutoSubtitles {
		return []string{"--slang=" + mpv.Subtitles}
	}

	names := captionLanguages(mpv.Subtitles)

	return []string{
		"--slang=" + strings.Join(names, ","),
		"--ytdl-raw-options-append=write-auto-subs=",
		"--ytdl-raw-options-append=sub-langs=" + strings.Join(captions.TrackPatterns(names), "|"),
	}
}

// captionLanguages lists the tracks that match the languages, best first. For
// each language the original captions come before the plain track, and a
// regional language such as pt-BR also tries pt, because YouTube names the
// captions of a Portuguese video "pt-orig".
func captionLanguages(languages string) []string {
	var names []string
	add := func(name string) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	for _, language := range strings.Split(languages, ",") {
		add(language + "-orig")
		add(language)

		if base, _, regional := strings.Cut(language, "-"); regional {
			add(base + "-orig")
			add(base)
		}
	}

	return names
}

// liveArgs are the mpv arguments for a live stream. mpv keeps everything it has
// played of a stream, to seek back in it without asking the server again, and
// for a live stream that never stops growing: about 14 MB a minute at 1440p, so
// 2.5 GB after two hours. Without that cache the memory stays flat, and seeking
// back still works: mpv asks YouTube for the part again. The args of the config
// come later, so "--demuxer-seekable-cache=auto" there turns it back on.
// hwdecArgs turns on hardware decoding, which keeps mpv's memory much lower.
// "auto-safe" only uses decoders mpv trusts and falls back to software, so it
// is safe without a GPU. cfg.MPV.Args comes later and can override it.
func hwdecArgs() []string { return []string{"--hwdec=auto-safe"} }

func liveArgs(videos []media.Video) []string {
	for _, v := range videos {
		if v.IsCurrentlyLive() {
			return []string{"--demuxer-seekable-cache=no"}
		}
	}

	return nil
}

// resumeArgs are the mpv arguments that save the position of a video and start
// from it. mpv writes a "watch later" file when it quits, deletes it when the
// video ends, and reads it the next time. The address goes in the first line of
// the file, so ytwatch can tell which video it is. Only the position is saved:
// the default also saves the volume and the audio and subtitle tracks, and the
// subtitle language of the config must stay the one that is used.
func resumeArgs(opts Options) []string {
	if opts.ResumeDir == "" {
		return nil
	}

	args := []string{
		"--save-position-on-quit",
		"--watch-later-directory=" + opts.ResumeDir,
		"--write-filename-in-watch-later-config",
	}
	if mpvKnows("--watch-later-options") {
		args = append(args, "--watch-later-options=start")
	}
	if opts.StartOver {
		args = append(args, "--no-resume-playback")
	}

	return args
}

var (
	knownOptionsOnce sync.Once
	knownOptions     string
)

// mpvKnows reports whether the mpv that is installed has an option. An mpv
// stops at an option it does not know, so an option that old versions lack is
// only used when it is there.
var mpvKnows = func(option string) bool {
	knownOptionsOnce.Do(func() {
		path, err := exec.LookPath("mpv")
		if err != nil {
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		out, _ := exec.CommandContext(ctx, path, "--list-options").Output()
		knownOptions = string(out)
	})

	return strings.Contains(knownOptions, option+" ") || strings.Contains(knownOptions, option+"\n")
}

// formatFor is the yt-dlp format of a playback.
func formatFor(opts Options) string {
	if opts.AudioOnly {
		return quality.OriginalAudio + "/best"
	}

	return quality.Format(opts.Quality, screen.Cached())
}

// Start opens videos in one mpv. Several videos make a queue that mpv steps
// through like a playlist.
func Start(videos []media.Video, cfg config.Config, opts Options) (*Process, error) {
	if len(videos) == 0 {
		return nil, fmt.Errorf("nothing to play")
	}

	urls := make([]string, len(videos))
	for i, v := range videos {
		if urls[i] = v.CanonicalURL(); urls[i] == "" {
			return nil, fmt.Errorf("this result has no link to play")
		}
	}

	path, err := exec.LookPath("mpv")
	if err != nil {
		return nil, fmt.Errorf("mpv is not installed (run yt doctor)")
	}

	// mpv expands ${...} in a title, so a literal $ is written as $$.
	title := strings.ReplaceAll(strings.ReplaceAll(videos[0].Title, "\n", " "), "$", "$$")
	if len(videos) > 1 {
		// mpv shows the title of whichever video is playing.
		title = "${media-title}"
	}

	// --quiet drops the status line, so the output file only holds messages.
	// Each YouTube client is another request, so only the ones that are needed
	// are asked, see lookupSettings. --force-window=immediate opens the window at once and shows
	// it while yt-dlp still looks up the stream.
	// With cookies the default client only gives 360p, so web_safari is
	// always needed then. Without them web_embedded is asked too. The player
	// script is never skipped, as web_embedded needs it.
	format, extractor := lookupSettings(cfg, opts)

	args := []string{
		"--quiet", "--title=" + mpvTitlePrefix + title,
		"--ytdl-raw-options-append=extractor-args=" + extractor,
		"--ytdl-format=" + format,
	}
	if !opts.AudioOnly {
		// The window stays on the last frame when the video ends, instead of
		// closing at once. In a queue only the last video stays. The args of the
		// config come later, so "--keep-open=no" there turns it off.
		args = append(args, "--force-window=immediate", "--keep-open=yes")
	}

	// Forcing the Wayland context would break mpv on X11 sessions.
	if os.Getenv("WAYLAND_DISPLAY") != "" && !opts.AudioOnly {
		args = append(args, "--gpu-context=wayland")
	}
	if cfg.MPV.CookiesFromBrowser != "" {
		args = append(args, "--ytdl-raw-options-append=cookies-from-browser="+cfg.MPV.CookiesFromBrowser)
	}
	args = append(args, subtitleArgs(cfg.MPV)...)
	if !cfg.MPV.ShowSubtitles {
		// The tracks are still loaded, for the CC menu, but none is selected.
		args = append(args, "--sid=no")
	}
	args = append(args, resumeArgs(opts)...)
	args = append(args, liveArgs(videos)...)
	args = append(args, hwdecArgs()...)

	// The control socket and the files of the controls are in a folder only the
	// user can open: whoever can write to mpv's socket can make mpv run
	// commands, and the folder has the script that mpv runs.
	var workDir string
	var stopUI context.CancelFunc
	var uiDone <-chan struct{}
	wantUI := cfg.MPV.UI != "mpv" && !opts.AudioOnly

	wantSocket := opts.ControlSocket || opts.WatchEnd

	if wantSocket || wantUI {
		if workDir, err = os.MkdirTemp("", "ytwatch-mpv-"); err != nil {
			return nil, fmt.Errorf("create mpv folder: %w", err)
		}
	}
	if wantSocket {
		socket := filepath.Join(workDir, socketName)
		switch {
		case len(socket) <= maxSocketPath:
			args = append(args, "--input-ipc-server="+socket)
		case opts.ControlSocket:
			_ = os.RemoveAll(workDir)

			return nil, errors.New("the temp folder path is too long for mpv's control socket")
		default:
			// Only the watch of the end of a Short wanted it, and a video must play
			// without that.
			wantSocket, opts.WatchEnd = false, false
		}
	}
	if wantUI {
		ctx, cancel := context.WithCancel(context.Background())
		uiArgs, done, uiErr := mpvui.Prepare(ctx, workDir, uiInput(videos))
		if uiErr != nil {
			cancel() // mpv keeps its own controls
		} else {
			args = append(args, uiArgs...)
			stopUI, uiDone = cancel, done
		}
	}

	args = append(args, cfg.MPV.Args...)
	if opts.AudioOnly {
		// These come after the args of the config, and win over mpv.conf: a window,
		// or an mpv that waits at the end without one, could not be closed.
		args = append(args, "--no-video", "--force-window=no", "--keep-open=no", "--idle=no", "--input-ipc-client="+remoteFD)
	}

	var env []string
	if cfg.MPV.Prefetch {
		var saved []string
		saved, env = useSavedStreams(cfg, opts)
		args = append(args, saved...)
	}

	cmd := exec.Command(path, append(args, append([]string{"--"}, urls...)...)...)
	cmd.Stdin = nil
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}

	// mpv writes its output to an unlinked temp file. A pipe would close when
	// ytwatch exits and kill mpv on its next write; a file lets playback
	// continue after ytwatch quits.
	out, err := os.CreateTemp("", "ytwatch-mpv-*")
	if err != nil {
		if stopUI != nil {
			stopUI()
			<-uiDone
		}
		if workDir != "" {
			_ = os.RemoveAll(workDir)
		}

		return nil, fmt.Errorf("create mpv log: %w", err)
	}
	os.Remove(out.Name())
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	var remote *Remote
	var remoteEnd *os.File
	if opts.AudioOnly {
		if remote, remoteEnd, err = newRemote(); err != nil {
			out.Close()
			if workDir != "" {
				_ = os.RemoveAll(workDir)
			}

			return nil, fmt.Errorf("control mpv: %w", err)
		}
		cmd.ExtraFiles = []*os.File{remoteEnd}
	}

	backend, before := windowsBefore(cfg.MPV.Workspace)
	err = cmd.Start()
	if remoteEnd != nil {
		remoteEnd.Close() // mpv has its own copy
	}
	if err != nil {
		out.Close()
		if remote != nil {
			remote.close()
		}
		if stopUI != nil {
			stopUI()
			<-uiDone
		}
		if workDir != "" {
			_ = os.RemoveAll(workDir)
		}

		return nil, fmt.Errorf("launch mpv: %w", err)
	}

	if remote != nil {
		go remote.follow()
	} else {
		go func() {
			wm.MoveNew(backend, before, func(w wm.Window) bool {
				return strings.HasPrefix(w.Title, mpvTitlePrefix)
			}, cfg.MPV.Workspace)
			windowPlaced()
		}()
	}

	p := &Process{cmd: cmd, out: out, workDir: workDir, hasSocket: wantSocket, remote: remote, stopUI: stopUI, uiDone: uiDone}
	if opts.WatchEnd {
		ctx, stop := context.WithCancel(context.Background())
		p.stopWatch, p.watchDone = stop, make(chan struct{})
		go func() {
			defer close(p.watchDone)
			WatchEnd(ctx, p.Socket(), &p.ended)
		}()
	}

	return p, nil
}

// windowsBefore lists the windows that are open before a program starts, so its
// window can be told apart and moved to workspace. Nothing is asked when there
// is no workspace to move it to.
func windowsBefore(workspace string) (wm.Backend, map[string]wm.Window) {
	if workspace == "" {
		return nil, nil
	}
	backend := wm.Detect()

	return backend, wm.Snapshot(backend)
}

func OpenYouTubeChat(v media.Video, cfg config.Config) error {
	if !v.IsCurrentlyLive() || !cfg.Chat.Enabled {
		return nil
	}
	if !validID(v.ID) {
		return fmt.Errorf("could not tell which live video the chat is for")
	}

	return OpenChatWindow("https://www.youtube.com/live_chat?is_popout=1&v="+v.ID, cfg)
}

// OpenChatWindow opens url in a new window of the chat browser (chat.browser,
// then general.browser, $BROWSER and the desktop's default), and moves the
// window to the chat workspace.
func OpenChatWindow(url string, cfg config.Config) error {
	browser, err := resolveBrowser(
		cmp.Or(cfg.Chat.Browser, cfg.General.Browser),
		os.Getenv("BROWSER"),
		defaultBrowserDesktop(),
		exec.LookPath,
	)
	if err != nil {
		return err
	}

	args := browser.args
	if browser.newWindow {
		args = append(slices.Clone(args), "--new-window")
	}

	cmd := exec.Command(browser.path, append(args, url)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, io.Discard, io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	workspace := cmp.Or(cfg.Chat.Workspace, cfg.MPV.Workspace)
	backend, before := windowsBefore(workspace)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch chat browser: %w", err)
	}
	go func() { _ = cmd.Wait() }()

	// An already-running browser hands the URL to its main process, so match
	// any new window of that browser rather than the pid we started. With
	// xdg-open the browser is unknown, so the window is not moved.
	if browser.name != "" {
		go func() {
			wm.MoveNew(backend, before, func(w wm.Window) bool {
				return strings.Contains(strings.ToLower(w.App), browser.name)
			}, workspace)
			windowPlaced()
		}()
	}

	return nil
}

// OpenURL opens url in the browser (general.browser, $BROWSER, the desktop
// default, then xdg-open), in a new tab where the browser has tabs.
func OpenURL(url string, cfg config.Config) error {
	browser, err := resolveBrowser(
		cfg.General.Browser,
		os.Getenv("BROWSER"),
		defaultBrowserDesktop(),
		exec.LookPath,
	)
	if err != nil {
		return err
	}

	cmd := exec.Command(browser.path, append(slices.Clone(browser.args), url)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, io.Discard, io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch browser: %w", err)
	}
	go func() { _ = cmd.Wait() }()

	return nil
}

// DescribeBrowser names the browser OpenURL would use, for yt doctor.
func DescribeBrowser(cfg config.Config) string {
	b, err := resolveBrowser(cfg.General.Browser, os.Getenv("BROWSER"), defaultBrowserDesktop(), exec.LookPath)
	if err != nil {
		return ""
	}
	return filepath.Base(b.path)
}

func validID(id string) bool {
	if len(id) < 6 || len(id) > 20 {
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
