package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/geovannewashington/ytwatch/internal/chat"
	"github.com/geovannewashington/ytwatch/internal/clipboard"
	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/download"
	"github.com/geovannewashington/ytwatch/internal/history"
	"github.com/geovannewashington/ytwatch/internal/later"
	"github.com/geovannewashington/ytwatch/internal/links"
	"github.com/geovannewashington/ytwatch/internal/locale"
	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/player"
	"github.com/geovannewashington/ytwatch/internal/preview"
	"github.com/geovannewashington/ytwatch/internal/quality"
	"github.com/geovannewashington/ytwatch/internal/resume"
	"github.com/geovannewashington/ytwatch/internal/subs"
	"github.com/geovannewashington/ytwatch/internal/theme"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

const (
	thumbDebounce     = 140 * time.Millisecond
	animationInterval = 180 * time.Millisecond

	minWidth  = 80
	minHeight = 18
	wideWidth = 100 // below this the preview pane is hidden

	// minPreviewWidth is the narrowest preview pane. While it opens it stays
	// hidden until it can have this width: renderPreview draws at 8 columns at
	// least, and a pane narrower than its text would wrap the lines, making the
	// frame taller than the terminal.
	minPreviewWidth = 12
)

type searchStartedMsg struct {
	generation int
	events     <-chan youtube.Event
}

type searchEventMsg struct {
	generation int
	event      youtube.Event
}

type searchClosedMsg struct{ generation int }

// channelInfoMsg is what the page of the channel at url says about it.
type channelInfoMsg struct {
	url  string
	info youtube.ChannelInfo
	err  error
}

// channelDescMsg is the whole description of channel id, read from its page.
type channelDescMsg struct {
	id     string
	text   string
	avatar string
	handle string
	subs   int64
	err    error
	// verified and artist are the badge after the name of the channel.
	verified, artist bool
}

// States of the lookup of the description of a channel result.
const (
	descAsked = iota + 1
	descDone
)

// prefetchDelayMsg fires when a row has stayed selected for a moment; the
// thumbnails of its neighbors are then downloaded ahead of time.
type prefetchDelayMsg struct {
	id  string
	seq int
}

// prefetchedMsg is the result of one background thumbnail download.
type prefetchedMsg struct {
	id   string
	path string
	err  error
}

type thumbnailDelayMsg struct {
	id       string
	sequence int
}

// windowPlacedMsg means a window opened by ytwatch was moved away, so the
// terminal has its old size back. refreshThumbMsg redraws the thumbnail a
// moment later, after the window manager has finished the layout.
type windowPlacedMsg struct{}
type refreshThumbMsg struct{ seq int }

type thumbnailLoadedMsg struct {
	id       string
	sequence int
	path     string
	err      error
}

type playerExitedMsg struct {
	process *player.Process

	ids    []string // everything that was in this mpv: one video, or a queue
	videos []media.Video
	opts   player.Options
	err    error
	ended  bool // the video played to its end, only known for a saved Short
}

type downloadDoneMsg struct {
	id    string
	title string
	path  string
	err   error
}

type animationMsg struct{}

// playerStartedMsg is the answer of player.Start.
type playerStartedMsg struct {
	process *player.Process
	ids     []string
	videos  []media.Video
	opts    player.Options
	undo    *undoAction // what u does for this playback
	start   *launch
	err     error
}

// linkOpenedMsg tells how opening a link in the browser went.
type linkOpenedMsg struct{ status string }

// detailsFailedMsg means a detail lookup gave nothing for these videos, so the
// preview stops saying that their details are loading.
type detailsFailedMsg struct {
	ids []string
}

// detailsDelayMsg fires when a row has stayed selected for a moment.
type detailsDelayMsg struct {
	id         string
	generation int
}

// detailsLoadedMsg carries the details of one result looked up on its own.
type detailsLoadedMsg struct {
	video media.Video
}

// playFirstMsg is the first result (-p, continue) with its details, or without
// them when they could not be read. Then it is played.
type playFirstMsg struct {
	generation int
	video      media.Video
	found      bool
}

// noteMark splits a status message from its note. The footer shows the note
// dimmed after the message. sanitize removes control characters from titles,
// so text from the network cannot contain it.
const noteMark = "\x1f"

// undoNote is the note that follows a play or download status.
const undoNote = noteMark + "u to undo"

// undoWindow is how long u can still cancel the last play or download.
const undoWindow = 10 * time.Second

// tryUndo cancels the last play or download if it is still inside the undo
// window. It reports whether it cancelled anything.
func (m *Model) tryUndo() bool {
	if m.undo == nil || time.Now().After(m.undo.until) {
		return false
	}
	m.undo.cancel()
	m.undo = nil
	return true
}

// undoAction is the last play or download, which u cancels until it expires.
type undoAction struct {
	label  string
	until  time.Time
	cancel func()
}

type paneFocus int

const (
	resultsPane paneFocus = iota
	previewPane
)

type Model struct {
	ctx    context.Context
	cancel context.CancelFunc

	query        string
	searchInput  string
	searchCursor int  // position in searchInput, in runes
	searchMode   bool // the search line at the top is active
	history      *history.Store
	historyPos   int    // index in the history while browsing it with Up/Down
	historyDraft string // what was typed before browsing
	showHelp     bool
	sockets      map[string]string        // mpv control sockets of the past streams that play, by video id
	chats        map[string]*chat.Session // the chat replays that follow them, by video id
	resumeDir    string                   // where mpv keeps the position of each video, see resume.go
	transcribing bool                     // a transcript is being read
	progress     map[string]time.Duration // the position of each video that was left, by video id
	metaPath     string                   // the file of what is known of the videos played, see resume.Entry
	meta         map[string]resume.Entry  // the history: what is known of each video played, by video id
	metaSaved    map[string]resume.Entry  // the history as this window last read or wrote it
	animations   int                      // animOff, animMinimal or animFull, see fx.go
	fx           fxState
	clock        func() time.Time // replaces time.Now in tests
	click        lastClick        // the last click on a result, for the double click
	drag         dragState        // what the held mouse button is doing
	mouseOn      bool             // the terminal sends the mouse to ytwatch (m turns it on and off)
	margin       int              // empty columns left of the layout when the terminal is wider than [ui] max_width
	confirmQuit  bool             // waiting for y/n after q or Ctrl+C
	gifs         commentGIFs      // the pictures of the comments that are open
	audio        audioPlayback    // the audio that plays without a window
	confirm      *confirmation    // a question in the footer, waiting for y
	undo         *undoAction

	filters     youtube.Filters // applied to every search
	showFilters bool
	quality     string // see package quality
	showQuality bool
	// card is the ID of the channel card that c shows before the channel.
	card string
	// The format menu (before a download) and the downloads panel (D).
	showFormats   bool
	showDownloads bool
	formatDraft   int
	menuAudio     bool          // audio-only when the format menu opened, for Esc
	formatSet     map[bool]bool // by audio-only: the user chose a format
	pendingVideos []media.Video
	videoFormat   string
	audioFormat   string
	showComments  bool
	comments      commentsView
	visual        bool            // a line selection is active (V)
	parents       []resultsState  // the results to go back to from an open playlist
	listTitle     string          // title of the open playlist, empty for search results
	listOwner     string          // @handle of its owner, when a pasted link opened it
	laterList     bool            // the list on screen is Watch later, not a playlist with its name
	listLink      bool            // a pasted link opened the playlist, so there is no search to show
	hiddenVideos  int             // unavailable videos the open playlist leaves out
	channel       *channelView    // the open channel, nil outside a channel
	pager         *pager          // the next page of an open playlist or channel tab
	narrowBase    *narrowBase     // the whole list while the results are filtered with /
	narrowText    string          // what the filter looks for
	narrowTyping  bool            // the line at the top edits the filter, not the search
	resultCap     int             // how many results a paged search keeps, 0 for no limit
	channelDescs  map[string]int  // channel results: descAsked or descDone
	descTick      string          // the channel whose description waits for the delay
	visualAnchor  int             // where the selection started
	marked        map[string]bool // results marked with Space, by ID, apart from the range
	qualityDraft  int
	filterDraft   youtube.Filters // edited in the menu, applied with Enter
	filterCol     int
	searching     bool
	searchDone    bool
	searchError   string
	status        string

	generation    int
	searchCancel  context.CancelFunc
	detailsAsked  map[string]bool // results whose details were already requested
	detailsFailed map[string]bool // results whose detail lookup gave nothing
	searchEvents  <-chan youtube.Event

	items         []media.Video
	ranks         []int // ranks[i] is the sort rank of items[i], see youtube.Event.Rank
	selected      int
	top           int
	width         int
	height        int
	focus         paneFocus
	previewScroll int
	// leftShare is the percent of the width the results pane takes. The arrow
	// keys change it; [ui] results_width sets it at the start.
	leftShare int

	// hideOnBlur hides the thumbnail while the terminal has no focus ([preview]
	// hide_on_blur). The image is a separate desktop window, so the terminal or
	// tmux cannot hide it when you change workspace, window or pane.
	hideOnBlur bool
	blurred    bool

	output        preview.Output // how thumbnails are drawn, see SetConfig
	kitty         *preview.Kitty // draws in ModeKitty; set by SetKitty
	kittyDetected bool           // the terminal answered the kitty graphics query
	native        nativeThumbs   // the thumbnails of the native modes

	countPrefix string
	pendingG    bool

	followsPath  string       // the file of the subscriptions, empty when there is none
	follows      []subs.Sub   // the channels that are followed
	followsSaved []subs.Sub   // the channels as this window last read or wrote them
	feeds        subs.Fetcher // fetches the feeds
	refreshing   int          // how many refreshes of feeds are running

	laterPath  string                         // the file of Watch later, empty when there is none
	later      []later.Entry                  // the saved videos, the newest first
	laterSaved []later.Entry                  // the list as this window last read or wrote it
	notifier   func(title, body string) error // shows a desktop notification, nil for none

	metadataDone   bool
	thumbnailPaths map[string]string
	thumbLoadedAt  map[string]time.Time // when each thumbnail was downloaded
	settleSeq      int
	thumbSequence  int
	thumbCancel    context.CancelFunc

	// Thumbnails of the rows around the selection are downloaded in the
	// background, so moving to them finds the file in the cache.
	send           func(tea.Msg) // sends a message to the program; set by Attach
	prefetchCtx    context.Context
	prefetchCancel context.CancelFunc
	prefetchSeq    int
	streamCancel   context.CancelFunc
	launchHistory  bool            // Init opens the history
	launchLater    bool            // Init opens Watch later
	launchSubs     bool            // Init opens the subscriptions
	playFirst      bool            // play the first result when the list is complete
	streamAsked    string          // the video and mode the lookup was started for
	prefetchTried  map[string]bool // asked once: in flight, done or failed
	thumbLoadingID string
	thumbFailures  map[string]time.Time
	thumbAttempts  map[string]int
	overlay        *preview.Overlay

	cfg config.Config

	playing     map[string]string
	downloading map[string]string
	// dlProgress is the percent of the file each download is saving.
	dlProgress map[string]*atomic.Int32
	// unfinished are the downloads in the queue file: running, paused, or
	// left by an earlier run. queuePath is empty when there is no file.
	unfinished []download.Entry
	queuePath  string
	// dlCtx covers every running download, so D can pause them all.
	dlCtx  context.Context
	dlStop context.CancelFunc
	dlWG   sync.WaitGroup
	// dlTotal and dlDone count the downloads of the current run, for "2 of 5".
	dlTotal, dlDone int
	audioOnly       bool
	chatOpened      map[string]bool
	wrapped         wrappedText
	spinnerFrame    int
	animating       bool
	unfocused       bool // the terminal said that it lost the focus

	marqueeID   string
	marqueeStep int
	blink       bool   // Watchy has his eyes closed for a moment
	greeting    string // what Watchy says when ytwatch opens
	ticking     bool   // a marquee tick is waiting, see needsTick

	themeName string

	// openURL and runCommand open links; tests replace them.
	openURL    func(string, config.Config) error
	runCommand func([]string) error
}

func New(initialQuery string) *Model {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Model{
		ctx: ctx, cancel: cancel,
		themeName:      theme.Default,
		openURL:        player.OpenURL,
		runCommand:     links.Run,
		query:          strings.TrimSpace(stripControls(initialQuery)),
		status:         "",
		greeting:       pickGreeting(time.Now()),
		thumbnailPaths: make(map[string]string),
		thumbLoadedAt:  make(map[string]time.Time),
		thumbFailures:  make(map[string]time.Time),
		thumbAttempts:  make(map[string]int),
		playing:        make(map[string]string),
		downloading:    make(map[string]string),
		dlProgress:     make(map[string]*atomic.Int32),
		formatSet:      make(map[bool]bool),
		chatOpened:     make(map[string]bool),
		sockets:        make(map[string]string),
		chats:          make(map[string]*chat.Session),
		overlay:        &preview.Overlay{},
		output:         preview.Output{Mode: preview.ModeUeberzug}, // until SetConfig
		cfg:            config.Default(),
		width:          100, height: 30,
		historyPos: -1,
		animations: animFull,
	}

	if m.query == "" {
		m.searchMode = true
		m.setInput("")
		m.status = ""
	}

	return m
}

// SetConfig applies the user configuration; call it before running the program.
func (m *Model) SetConfig(cfg config.Config) {
	m.cfg = cfg
	m.mouseOn = cfg.UI.Mouse
	m.audioOnly = cfg.General.AudioOnly
	m.quality = quality.Normalize(cfg.General.Quality)
	m.leftShare = cfg.UI.ResultsWidth
	m.hideOnBlur = cfg.Preview.HideOnBlur
	m.animations = animationLevel(cfg.UI.Animations)
	m.output = preview.ResolveOutput(cfg.Preview.Output, os.Getenv, m.kittyDetected, preview.Available())
	m.overlay.Configure(m.output.Ueberzug)
	m.native.reset()

	m.videoFormat, m.audioFormat = cfg.Download.VideoFormat, cfg.Download.AudioFormat
	if m.queuePath == "" {
		m.queuePath = download.QueuePath()
		m.unfinished = download.LoadQueue(m.queuePath)
	}

	m.history = nil
	if cfg.History.Enabled {
		maxAge := time.Duration(cfg.History.MaxAgeDays) * 24 * time.Hour
		m.history = history.Load(history.Path(), maxAge, cfg.History.MaxEntries, time.Now())
	}

	// The config parser already checked the theme, so this only fails for a
	// config built in code; the built-in theme stays then.
	if t, err := theme.Resolve(cfg.Theme.Name, cfg.Theme.Colors); err == nil {
		ApplyTheme(t)
		m.themeName = t.Name
	}
}

// SetKitty gives the model what it draws kitty thumbnails with, and whether the
// terminal answered the graphics query. Call it before SetConfig.
func (m *Model) SetKitty(k *preview.Kitty, detected bool) {
	m.kitty, m.kittyDetected = k, detected
}

func (m *Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if n := len(m.unfinished); n > 0 {
		m.status = fmt.Sprintf("%s paused%spress D, then p to resume", plural(n, "download"), noteMark)
	} else if text := m.newVideosText(); text != "" {
		m.status = text + noteMark + "gf opens the subscriptions"
	}
	if m.launchSubs {
		if cmd := m.openSubs(); cmd != nil {
			m.searchMode = false
			cmds = append(cmds, cmd)
		}
	}
	if m.launchLater {
		if cmd := m.openLater(); cmd != nil {
			m.searchMode = false
			cmds = append(cmds, cmd)
		}
	}
	if m.launchHistory {
		if cmd := m.openHistory(); cmd != nil {
			m.searchMode = false // the list is there to move in, not the search line
			cmds = append(cmds, cmd)
		}
	}
	if m.query != "" {
		cmds = append(cmds, m.beginSearch(m.query))
	}
	if m.animations == animFull {
		cmds = append(cmds, scheduleBlink())
	}

	return tea.Batch(cmds...)
}

func (m *Model) Close() {
	m.cancel()
	m.stopAudio()
	// Let yt-dlp stop on its own, so it keeps the partial files.
	m.dlWG.Wait()

	if m.searchCancel != nil {
		m.searchCancel()
	}

	if m.thumbCancel != nil {
		m.thumbCancel()
	}

	if m.prefetchCancel != nil {
		m.prefetchCancel()
	}

	if m.overlay != nil {
		m.overlay.Close()
	}

	if m.kitty != nil {
		m.kitty.DeleteGIFs()
		m.kitty.Delete()
	}
}

func (m *Model) beginSearch(query string) tea.Cmd {
	// A leading / is the key that opens the search, typed again by habit. It
	// would change what YouTube finds, so it is not part of the query.
	query = strings.TrimSpace(strings.TrimLeft(query, "/"))
	if query == "" {
		m.searchMode = true
		m.setInput(m.query)
		m.status = ""
		return nil
	}

	filters := m.filters
	hide := m.cfg.Search.Hide
	loc := m.locale()

	m.query = query
	m.setInput(query)
	m.searchMode = false
	m.parents, m.listTitle, m.channel = nil, "", nil
	m.laterList = false
	m.listOwner, m.listLink = "", false

	// A pasted link shows that video, playlist or channel. It is not a search,
	// so it stays out of the history and the filters do not apply.
	if link, ok := youtube.ParseLink(query); ok {
		if link.VideoID != "" {
			return m.startStream("Opening video...", func(ctx context.Context, emit func(youtube.Event)) {
				youtube.Lookup(ctx, link.VideoID, loc, emit)
			})
		}
		if link.Channel != "" {
			// The channel itself comes first, with its picture and description.
			// Enter opens its videos.
			address := link.ChannelURL()
			return m.startStream("Opening channel...", func(ctx context.Context, emit func(youtube.Event)) {
				youtube.LookupChannel(ctx, address, loc, emit)
			})
		}
		url := link.PlaylistURL()
		m.listTitle, m.listLink = "Playlist", true // the first entry tells the title
		return m.startListing("Opening playlist...", youtube.BrowsePageSize, func(ctx context.Context, start int, emit func(youtube.Event)) {
			youtube.BrowseFrom(ctx, url, start, loc, emit)
		})
	}

	if m.history != nil {
		m.history.Add(query, time.Now())
	}

	// The videos left halfway that the search is about come first, under a stream
	// that is on air, so a video that is easy to continue is not lost among
	// results that are not about what the user watched.
	left := m.leftForSearch(query, filters)
	cmd := m.startListing("Searching...", youtube.ResultLimit, func(ctx context.Context, start int, emit func(youtube.Event)) {
		page := (start-1)/youtube.ResultLimit + 1
		if page == 1 {
			for i, v := range left {
				emit(youtube.Event{Kind: youtube.EventResult, Video: v, Rank: i - len(left) - 2*resumeBoost})
			}
		}
		youtube.SearchPage(ctx, query, filters, hide, loc, page, emit)
	})
	m.resultCap = youtube.ResultLimit

	return cmd
}

// cap is how many results the list keeps: a search shows its best results, a
// page more at a time. A playlist or a channel tab is the whole list.
func (m *Model) cap() int {
	switch {
	case m.pager != nil:
		return m.resultCap
	case len(m.parents) == 0 && m.channel == nil:
		return youtube.ResultLimit
	}

	return 0
}

// locale is the search language and region from the config.
func (m *Model) locale() locale.Locale {
	return locale.Locale{Language: m.cfg.Search.Language, Region: m.cfg.Search.Region}
}

// startStream clears the list and starts run, which sends its results to the
// list as events. It stops the stream that was running before.
func (m *Model) startStream(
	status string,
	run func(ctx context.Context, emit func(youtube.Event)),
) tea.Cmd {
	if m.searchCancel != nil {
		m.searchCancel()
	}

	if m.thumbCancel != nil {
		m.thumbCancel()
		m.thumbCancel = nil
	}

	m.thumbLoadingID = ""
	m.overlay.Remove()

	if m.prefetchCancel != nil {
		m.prefetchCancel() // the old results are gone
		m.prefetchCtx, m.prefetchCancel = nil, nil
		m.prefetchTried = nil
	}

	ctx, cancel := context.WithCancel(m.ctx)
	m.searchCancel = cancel
	m.detailsAsked = map[string]bool{}
	m.detailsFailed = map[string]bool{}
	m.resetArrivals()
	m.generation++
	generation := m.generation

	m.endVisual()
	m.searching = true
	m.searchDone = false
	m.metadataDone = false
	m.searchError = ""
	m.hiddenVideos = 0
	m.items, m.ranks = nil, nil
	m.selected = 0
	m.top = 0
	m.countPrefix = ""
	m.pendingG = false
	m.thumbSequence++
	m.status = status
	m.pager = nil
	m.resultCap = 0
	m.narrowBase, m.narrowText, m.narrowTyping = nil, "", false

	return streamCmd(ctx, generation, run)
}

// streamCmd runs run in the background and sends its events to the list.
func streamCmd(
	ctx context.Context,
	generation int,
	run func(ctx context.Context, emit func(youtube.Event)),
) tea.Cmd {
	return func() tea.Msg {
		events := make(chan youtube.Event, 256)
		go func() {
			defer close(events)
			run(ctx, func(event youtube.Event) {
				select {
				case events <- event:
				case <-ctx.Done():
				}
			})
		}()
		return searchStartedMsg{generation: generation, events: events}
	}
}

// pager loads a playlist or a channel tab one page at a time: the next page is
// asked for when the selection comes near the end of the list.
type pager struct {
	// load lists the page that starts at the entry start, counted from 1.
	load func(ctx context.Context, start int, emit func(youtube.Event))
	next int  // the first entry of the next page
	step int  // how many entries a page adds
	busy bool // a page is being loaded
	done bool // the last page was loaded, or it failed twice
	// failures counts the pages that failed in a row. A failed page is asked for
	// again, twice at most.
	failures int
}

// pagerMargin is how close to the end of the list the selection must come to
// load the next page.
const pagerMargin = 10

// startListing is startStream for a list that comes in pages.
func (m *Model) startListing(
	status string,
	step int,
	load func(ctx context.Context, start int, emit func(youtube.Event)),
) tea.Cmd {
	cmd := m.startStream(status, func(ctx context.Context, emit func(youtube.Event)) {
		load(ctx, 1, emit)
	})
	m.pager = &pager{load: load, next: 1, step: step, busy: true}

	return cmd
}

// loadMore asks for the next page when the selection is near the end of the
// list and no other page or search is running.
func (m *Model) loadMore() tea.Cmd {
	p := m.pager
	if p == nil || p.busy || p.done || m.searching || len(m.items) == 0 || m.narrowBase != nil ||
		m.selected < len(m.items)-pagerMargin {
		return nil
	}

	if m.searchCancel != nil {
		m.searchCancel()
	}

	ctx, cancel := context.WithCancel(m.ctx)
	m.searchCancel = cancel
	m.generation++
	p.busy = true
	m.searching = true
	m.searchDone = false
	m.metadataDone = false
	m.status = "Loading more..."
	start, load := p.next, p.load
	if m.resultCap > 0 {
		m.resultCap += p.step // a search keeps one more page of its best results
	}

	return streamCmd(ctx, m.generation, func(ctx context.Context, emit func(youtube.Event)) {
		load(ctx, start, emit)
	})
}

// resultsStatus counts what the list shows.
func (m *Model) resultsStatus() string {
	if m.narrowBase != nil {
		return m.narrowStatus()
	}

	status := plural(len(m.items), "result")
	if m.hiddenVideos > 0 {
		// YouTube's own words for it.
		status += " · " + unavailableNote(m.hiddenVideos)
	}

	return status
}

// unavailableNote tells how many videos of a playlist are left out because they
// were removed or made private.
func unavailableNote(n int) string {
	if n == 1 {
		return "1 unavailable video is hidden"
	}

	return fmt.Sprintf("%d unavailable videos are hidden", n)
}

// resultsState is a list of results that can be returned to.
type resultsState struct {
	items         []media.Video
	ranks         []int
	selected, top int
	title         string
	laterList     bool // see Model.laterList
	// partial is set when the results were still arriving when the playlist
	// was opened, which stops them.
	partial bool
	// channel is the channel the results were listing, when they were a tab.
	channel *channelView
	// pager is how to load more of the list, nil when it is whole or came in
	// early.
	pager *pager
	// resultCap is how many results the list keeps, see Model.cap.
	resultCap int
}

// channelView is an open channel: the address of its page, its name and ID
// (empty until the page tells them) and the tab being listed, a
// youtube.Channel* value.
type channelView struct {
	url  string
	name string
	// handle is the @handle of the channel, "" until it is known or when it has
	// none.
	handle string
	id     string
	tab    int
	// tabOpened is set once a tab was chosen on a channel that is already
	// open, so that the wait says which tab opens, not the channel.
	tabOpened bool
	// tabs are the tabs the channel has, nil until its page tells.
	tabs []int
}

// available lists the tabs that can be opened: all of them until the page of
// the channel tells which ones it has.
func (c *channelView) available() []int {
	if c.tabs != nil {
		return c.tabs
	}
	all := make([]int, len(youtube.ChannelTabs))
	for i := range all {
		all[i] = i
	}
	return all
}

// owns reports whether v is this channel or belongs to it.
func (c *channelView) owns(v media.Video) bool {
	id := v.ChannelID
	if v.IsChannel() {
		id = v.ID
	}
	return c.id != "" && id == c.id || v.ChannelPage() == c.url
}

// fetchChannelInfo reads the page of the open channel, for its tabs.
func (m *Model) fetchChannelInfo() tea.Cmd {
	ctx, url, loc := m.ctx, m.channel.url, m.locale()
	return func() tea.Msg {
		info, err := youtube.FetchChannelInfo(ctx, url, loc)
		return channelInfoMsg{url: url, info: info, err: err}
	}
}

// applyChannelInfo keeps what the page of the channel says. When the channel
// does not have the tab on screen, it opens its first tab instead.
func (m *Model) applyChannelInfo(msg channelInfoMsg) tea.Cmd {
	if msg.err != nil || m.channel == nil || m.channel.url != msg.url {
		return nil // without the page every tab is offered
	}
	c := m.channel
	c.id = msg.info.ID
	if c.name == "" {
		c.name = clean(msg.info.Name)
	}
	if msg.info.Handle != "" {
		c.handle = msg.info.Handle
	}
	if len(msg.info.Tabs) == 0 {
		return nil
	}
	c.tabs = msg.info.Tabs
	if slices.Contains(c.tabs, c.tab) {
		return nil
	}
	c.tab, c.tabOpened = c.tabs[0], true
	return m.startChannelTab()
}

// channelDescDelay is how long a channel stays selected before its description
// is asked for, so moving across a list does not read a page for every row.
const channelDescDelay = 400 * time.Millisecond

// channelDescDelayMsg fires when channel id has stayed selected for a moment.
type channelDescDelayMsg struct{ id string }

// loadChannelDescription waits for the selected channel result to stay
// selected, then asks for its whole description, once. The search only gives
// the start of it.
func (m *Model) loadChannelDescription() tea.Cmd {
	v, ok := m.selectedVideo()
	if !ok || !v.IsChannel() || m.channelDescs[v.ID] != 0 || m.descTick == v.ID || v.ChannelPage() == "" {
		return nil
	}

	m.descTick = v.ID
	id := v.ID

	return tea.Tick(channelDescDelay, func(time.Time) tea.Msg { return channelDescDelayMsg{id: id} })
}

// fetchChannelDescription reads the page of channel id, if it is still the
// selected one and was not asked for.
func (m *Model) fetchChannelDescription(id string) tea.Cmd {
	if m.descTick == id {
		m.descTick = ""
	}
	v, ok := m.selectedVideo()
	if !ok || v.ID != id || m.channelDescs[id] != 0 {
		return nil
	}
	address := v.ChannelPage()

	if m.channelDescs == nil {
		m.channelDescs = map[string]int{}
	}
	m.channelDescs[v.ID] = descAsked
	ctx, loc := m.ctx, m.locale()

	return func() tea.Msg {
		info, err := youtube.FetchChannelInfo(ctx, address, loc)
		return channelDescMsg{
			id: id, text: info.Description, avatar: info.Avatar, handle: info.Handle, subs: info.Subscribers, err: err,
			verified: info.Verified, artist: info.Artist,
		}
	}
}

// applyChannelDescription puts the whole description in the result.
func (m *Model) applyChannelDescription(msg channelDescMsg) tea.Cmd {
	if m.channelDescs[msg.id] != descAsked {
		return nil
	}
	m.channelDescs[msg.id] = descDone
	if msg.err != nil {
		return nil
	}

	m.eachCopy(msg.id, func(v *media.Video) {
		if text := strings.TrimSpace(msg.text); text != "" {
			v.Description = msg.text
		}
		// The card of a channel opened with c has no logo until its page is read.
		if v.Thumbnail == "" && len(v.Thumbnails) == 0 {
			v.Thumbnail = msg.avatar
		}
		// The card has no handle or subscribers either: it is made from a video.
		if v.UploaderID == "" && strings.HasPrefix(msg.handle, "@") {
			v.UploaderID = msg.handle
		}
		if v.SubscriberCount <= 0 && msg.subs > 0 {
			v.SubscriberCount = msg.subs
		}
		if msg.verified || msg.artist {
			v.ChannelVerified = true
		}
		if msg.artist {
			v.ChannelArtist = true
		}
	})
	m.rememberChannelPage(msg.id, msg)

	if v, ok := m.selectedVideo(); ok && v.ID == msg.id {
		return m.scheduleThumbnail()
	}

	return nil
}

// pushResults remembers the list on screen, to return to it with Esc.
func (m *Model) pushResults() {
	saved := resultsState{
		items:    m.items,
		ranks:    m.ranks,
		selected: m.selected,
		top:      m.top,
		title:    m.listTitle,
		partial:  m.searching,
	}
	if m.channel != nil {
		c := *m.channel
		saved.channel = &c
	}
	// A list that is paged keeps loading when it is back. A page that was
	// still loading is stopped: it is asked for again, and the rows that came
	// are skipped as duplicates. The first page is the list itself, which
	// "partial" covers.
	if p := m.pager; p != nil && (!p.busy || p.next > 1) {
		again := *p
		saved.pager, saved.resultCap = &again, m.resultCap
		if p.busy {
			again.busy = false
			if saved.resultCap > 0 {
				saved.resultCap -= p.step
			}
		}
	}
	saved.laterList, m.laterList = m.laterList, false // the next list is another one
	m.parents = append(m.parents, saved)
}

// openChannel lists the videos of the channel at url, on its first tab. Esc
// returns to the results. name and id are empty when they are not known.
func (m *Model) openChannel(url, name, id string) tea.Cmd {
	m.clearNarrow() // the list that Esc comes back to is the whole one
	m.pushResults()
	m.listTitle = ""
	m.channel = &channelView{url: url, name: clean(name), id: id, handle: youtube.HandleOf(url)}

	return tea.Batch(m.startChannelTab(), m.fetchChannelInfo())
}

// startChannelTab lists the current tab of the open channel in place of the
// list on screen.
func (m *Model) startChannelTab() tea.Cmd {
	c, loc := *m.channel, m.locale()
	tab := youtube.ChannelTabs[c.tab]

	return m.startListing("Opening "+strings.ToLower(tab)+"...", youtube.BrowsePageSize, func(ctx context.Context, start int, emit func(youtube.Event)) {
		youtube.BrowseChannelFrom(ctx, c.url, c.tab, start, c.name, loc, emit)
	})
}

// switchChannelTab moves step tabs, wrapping around, through the tabs the open
// channel has.
func (m *Model) switchChannelTab(step int) tea.Cmd {
	if m.channel == nil {
		m.status = "No channel is open" + noteMark + "press c on a video to open its channel"
		return nil
	}
	tabs := m.channel.available()
	if len(tabs) == 1 && tabs[0] == m.channel.tab {
		m.status = "This channel has only the " + youtube.ChannelTabs[m.channel.tab] + " tab"
		return nil
	}
	n := len(tabs)
	at := max(slices.Index(tabs, m.channel.tab), 0)
	m.channel.tab, m.channel.tabOpened = tabs[(at+step+n)%n], true

	return m.startChannelTab()
}

// jumpChannelTab opens the tab at position index of the tab bar.
func (m *Model) jumpChannelTab(index int) tea.Cmd {
	if m.channel == nil {
		return nil
	}

	tabs := m.channel.available()
	if index >= len(tabs) {
		m.status = "This channel has only " + plural(len(tabs), "tab")
		return nil
	}
	if tabs[index] == m.channel.tab {
		return nil
	}
	m.channel.tab, m.channel.tabOpened = tabs[index], true

	return m.startChannelTab()
}

// openSelectedChannel opens the channel of the selected result: the result
// itself when it is a channel.
func (m *Model) openSelectedChannel() tea.Cmd {
	v, ok := m.selectedVideo()
	if !ok {
		m.status = "No result selected"
		return nil
	}

	url := v.ChannelPage()
	if url == "" {
		m.status = "This video has no channel link"
		return nil
	}

	if m.channel != nil && m.channel.owns(v) {
		m.status = "You are already in this channel" + noteMark + "Tab switches tabs"
		return nil
	}

	if !v.IsChannel() {
		return m.showChannelCard(v, url)
	}

	if m.card == v.ID && len(m.parents) > 0 {
		m.closePlaylist() // the card is replaced by the channel, so Esc skips it
	}

	name, id := v.Title, v.ID

	cmd := m.openChannel(url, name, id)
	if v.IsChannel() && strings.HasPrefix(v.UploaderID, "@") {
		m.channel.handle = clean(v.UploaderID)
	}

	return cmd
}

// showChannelCard shows the channel of video v as a result of its own, with its
// logo and description in the preview, before its videos. Enter opens them,
// and Esc goes back to the results.
func (m *Model) showChannelCard(v media.Video, url string) tea.Cmd {
	m.clearNarrow()
	m.pushResults()
	if m.searchCancel != nil {
		m.searchCancel()
	}
	m.generation++ // late events of the old list are ignored

	id := v.ChannelID
	if id == "" {
		id = url
	}
	m.card = id
	delete(m.channelDescs, id) // read the page again: this card has nothing yet
	card := media.Video{ID: id, Title: v.Channel, WebpageURL: url, ChannelVerified: v.ChannelVerified}
	m.items, m.ranks, m.selected, m.top, m.listTitle = []media.Video{card}, nil, 0, 0, ""
	m.channel, m.pager, m.resultCap = nil, nil, 0
	m.searching, m.searchDone, m.metadataDone, m.searchError = false, true, true, ""
	m.hiddenVideos = 0
	m.endVisual()
	m.status = "Channel" + noteMark + "Enter opens its videos, Esc goes back"

	return tea.Batch(m.fetchChannelDescription(id), m.scheduleThumbnail())
}

// openPlaylist lists the videos of playlist v. Esc returns to the results.
func (m *Model) openPlaylist(v media.Video) tea.Cmd {
	url := v.CanonicalURL()
	if url == "" {
		m.status = "No link for this playlist"
		return nil
	}
	m.clearNarrow() // the list that Esc comes back to is the whole one
	m.pushResults()
	m.channel = nil
	m.listTitle = displayTitle(v)
	loc := m.locale()

	return m.startListing("Opening playlist...", youtube.BrowsePageSize, func(ctx context.Context, start int, emit func(youtube.Event)) {
		youtube.BrowseFrom(ctx, url, start, loc, emit)
	})
}

// closePlaylist goes back to the results the playlist or channel was opened
// from.
func (m *Model) closePlaylist() tea.Cmd {
	if len(m.parents) == 0 {
		return nil
	}

	m.clearNarrow() // a filter belongs to the list that is left

	if m.searchCancel != nil {
		m.searchCancel()
	}

	m.generation++ // late events of the playlist are ignored

	last := m.parents[len(m.parents)-1]
	m.parents = m.parents[:len(m.parents)-1]
	m.card = ""
	m.items, m.ranks, m.selected, m.top, m.listTitle = last.items, last.ranks, last.selected, last.top, last.title
	m.channel, m.laterList = last.channel, last.laterList
	m.pager, m.resultCap = last.pager, last.resultCap
	m.searching, m.searchDone, m.metadataDone, m.searchError = false, true, true, ""
	m.hiddenVideos = 0
	m.endVisual()
	m.status = m.resultsStatus()

	if last.partial {
		m.status += noteMark + "stopped early" + noteMark + "r to retry"
	}

	return m.scheduleThumbnail()
}

func waitSearchEvent(generation int, events <-chan youtube.Event) tea.Cmd {
	return func() tea.Msg {
		event, ok := <-events
		if !ok {
			return searchClosedMsg{generation: generation}
		}
		return searchEventMsg{generation: generation, event: event}
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.fxWake(msg)
	model, cmd := m.update(msg)
	m.syncMarquee()
	m.fxObserve()

	if !m.ticking && m.needsTick() {
		m.ticking = true
		cmd = tea.Batch(cmd, tickMarquee())
	}

	if tick := m.fxSchedule(); tick != nil {
		cmd = tea.Batch(cmd, tick)
	}

	if tick := m.tickAudio(); tick != nil {
		cmd = tea.Batch(cmd, tick)
	}

	if gifs := m.syncGIFs(); gifs != nil {
		cmd = tea.Batch(cmd, gifs)
	}
	if cover := m.placeGIF(); cover != nil {
		cmd = tea.Batch(cmd, cover)
	}

	if draw := m.drawNative(); draw != nil {
		cmd = tea.Batch(cmd, draw)
	}

	return model, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case undoExpiredMsg:
		return m, nil // the redraw is all that is needed
	case fxMsg:
		m.fx.ticking = false // Update starts the next tick if an effect still runs
		m.fxExpire()
		return m, nil
	case blinkMsg:
		if m.animations != animFull {
			return m, nil
		}

		return m, m.closeEyes()
	case blinkOpenMsg:
		return m, m.openEyes()
	case marqueeMsg:
		m.marqueeStep++
		m.ticking = false // Update starts the next tick if it is still needed
		return m, nil
	case nativeRenderedMsg:
		m.nativeRendered(msg)
		return m, nil
	case windowPlacedMsg:
		return m, m.settleThumbnail()
	case refreshThumbMsg:
		if msg.seq == m.settleSeq {
			m.redrawThumbnail()
		}
		return m, nil
	case tea.BlurMsg:
		m.unfocused = true
		if m.hideOnBlur && m.output.Mode == preview.ModeUeberzug && !m.overlay.TakesFocus() {
			m.blurred = true
			m.settleSeq++ // queued redraws must not bring the image back
			m.overlay.Remove()
		}
		return m, nil
	case tea.FocusMsg:
		// A workspace switch or a floating window can leave the image
		// misplaced; coming back to the terminal draws it again.
		m.blurred, m.unfocused = false, false
		if m.overlay.TakesFocus() {
			return m, m.animatePlaying() // to draw again would never end
		}

		return m, tea.Batch(m.settleThumbnail(), m.animatePlaying())

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if limit := m.cfg.UI.MaxWidth; limit > 0 {
			m.width = min(m.width, limit)
		}
		m.margin = (msg.Width - m.width) / 2
		if m.width < wideWidth {
			m.focus = resultsPane
		}

		m.keepSelectionVisible()
		m.scrollPreview(0)

		if m.width < wideWidth || m.height < minHeight || m.menuOpen() {
			m.overlay.Remove()
			return m, nil
		}

		m.showSelectedThumbnail()
		return m, m.settleThumbnail()

	case searchStartedMsg:
		if msg.generation != m.generation {
			return m, nil
		}
		m.searchEvents = msg.events
		return m, waitSearchEvent(msg.generation, msg.events)

	case searchEventMsg:
		if msg.generation != m.generation {
			return m, nil
		}
		cmds := m.handleSearchEvent(msg.event)
		cmds = append(cmds, waitSearchEvent(msg.generation, m.searchEvents))
		if msg.event.Kind == youtube.EventSearchDone {
			cmds = append(cmds, m.loadMore())
			if m.playFirst {
				first := len(m.items) > 0 // an empty or failed search plays nothing
				m.playFirst = false
				if first {
					m.selected = 0
					cmds = append(cmds, m.playFirstResult())
				}
			}
		}
		cmds = append(cmds, m.loadChannelDescription())
		return m, tea.Batch(cmds...)

	case commentsMsg:
		return m, m.applyComments(msg)

	case repliesMsg:
		return m, m.applyReplies(msg)

	case gifStillMsg:
		m.gifStillRead(msg)
		return m, nil

	case gifFramesMsg:
		m.gifFramesRead(msg)
		return m, nil

	case audioChangedMsg:
		m.readAudio()
		return m, m.animatePlaying()

	case audioTickMsg:
		m.audio.ticking = false // Update starts the next tick if audio still plays
		return m, nil

	case gifCoveredMsg:
		return m, m.coverGIF(msg.key)

	case gifTickMsg:
		m.gifTick()
		return m, nil

	case channelInfoMsg:
		return m, m.applyChannelInfo(msg)

	case channelDescDelayMsg:
		return m, m.fetchChannelDescription(msg.id)

	case channelDescMsg:
		return m, m.applyChannelDescription(msg)

	case searchClosedMsg:
		if msg.generation == m.generation {
			m.searchEvents = nil
			if !m.searchDone {
				m.searching = false
				m.status = "Search stopped"
			}

			if !m.metadataDone {
				m.metadataDone = true
			}
		}

		return m, nil

	case thumbnailDelayMsg:
		if msg.sequence != m.thumbSequence || m.selectedID() != msg.id {
			return m, nil
		}
		v, ok := m.selectedVideo()
		if !ok {
			return m, nil
		}

		// A channel card has no logo until its page is read, which asks for the
		// thumbnail again. Trying now would only say "Thumbnail unavailable".
		if v.FeedCard && len(v.ThumbnailCandidates()) == 0 {
			return m, nil
		}

		ctx, cancel := context.WithTimeout(m.ctx, 8*time.Second)
		m.thumbCancel = cancel
		m.thumbLoadingID = msg.id
		return m, loadThumbnail(ctx, v, msg.sequence)

	case prefetchDelayMsg:
		if msg.seq != m.prefetchSeq || m.selectedID() != msg.id {
			return m, nil
		}
		// The lookup of the streams does not wait for the thumbnail: it takes
		// the longest, and mpv waits for it when the video is played.
		streams := m.prefetchStreams()
		if m.thumbLoadingID != "" {
			// The selected thumbnail comes first; ask again shortly.
			return m, tea.Batch(streams, tea.Tick(prefetchDelay, func(time.Time) tea.Msg { return msg }))
		}

		return m, tea.Batch(m.prefetchNeighbors(), streams)

	case prefetchedMsg:
		switch {
		case msg.err == nil && msg.path != "":
			m.setThumbnail(msg.id, msg.path)
			if m.selectedID() == msg.id {
				m.showSelectedThumbnail()
			}
		case errors.Is(msg.err, context.Canceled):
			delete(m.prefetchTried, msg.id) // not a failure: ask again later
		}
		return m, nil

	case detailsDelayMsg:
		if msg.generation != m.generation || m.selectedID() != msg.id {
			return m, nil
		}
		return m, m.lookUpDetails()

	case detailsFailedMsg:
		if m.detailsFailed == nil {
			m.detailsFailed = map[string]bool{}
		}

		for _, id := range msg.ids {
			m.detailsFailed[id] = true
		}

		return m, nil

	case playFirstMsg:
		if msg.generation != m.generation {
			return m, nil
		}
		if msg.found {
			m.eachCopy(msg.video.ID, func(v *media.Video) { *v = media.MergeDetails(*v, msg.video) })
			m.noteDetails(msg.video.ID)
		}
		return m, m.playSelected()

	case detailsLoadedMsg:
		// The generation does not matter: it also changes when a page is added or
		// a list is opened over this one, and the videos are not asked for again.
		// What is known of a video is true in any list that has it.
		m.fillLater(msg.video)
		return m, tea.Batch(m.handleSearchEvent(youtube.Event{
			Kind:  youtube.EventDetails,
			Video: msg.video,
		})...)

	case thumbnailLoadedMsg:
		if msg.sequence != m.thumbSequence {
			return m, nil
		}
		m.thumbLoadingID = ""

		if m.thumbCancel != nil {
			m.thumbCancel()
			m.thumbCancel = nil
		}

		if msg.err == nil && msg.path != "" {
			m.setThumbnail(msg.id, msg.path)
			delete(m.thumbFailures, msg.id)
			m.thumbAttempts[msg.id] = 0

			if m.selectedID() == msg.id {
				m.showSelectedThumbnail()
			}
		} else if msg.err != nil && m.selectedID() == msg.id && m.ctx.Err() == nil {
			// Rapid navigation often cancels the previous fetch. Don't treat stale
			// cancellation as a failure, but retry the final selected item briefly.
			m.thumbAttempts[msg.id]++

			if m.thumbAttempts[msg.id] <= 2 {
				id, sequence := msg.id, m.thumbSequence
				delay := time.Duration(m.thumbAttempts[msg.id]) * 350 * time.Millisecond
				m.status = "Loading thumbnail..."

				return m, tea.Tick(delay, func(time.Time) tea.Msg {
					return thumbnailDelayMsg{id: id, sequence: sequence}
				})
			}

			m.thumbFailures[msg.id] = time.Now()
			m.status = "Thumbnail unavailable"
		}

		return m, nil

	case transcriptMsg:
		m.onTranscript(msg)
		return m, nil

	case playerStartedMsg:
		return m, m.playerStarted(msg)

	case chatWindowMsg:
		m.chatWindowOpened(msg)
		return m, nil

	case linkOpenedMsg:
		m.status = msg.status
		return m, nil

	case playerExitedMsg:
		m.refreshProgress() // mpv wrote the position when it quit
		if m.audio.process == msg.process {
			m.audio = audioPlayback{ticking: m.audio.ticking}
		}

		for _, id := range msg.ids {
			delete(m.playing, id)
			delete(m.sockets, id)
			delete(m.chatOpened, id)

			// The chat page is told now, instead of finding out later from
			// the socket.
			if session := m.chats[id]; session != nil {
				session.End()
				delete(m.chats, id)
			}
		}

		m.dropWatchedLater(msg.videos, msg.ended)

		if player.NeedsWebSafari(msg.err) && !msg.opts.WebSafari {
			// The faster way was refused or found no stream; web_safari is
			// slower but works for these videos.
			msg.opts.WebSafari = true

			if cmd := m.startPlayerWith(msg.videos, msg.opts); cmd != nil {
				m.status = "YouTube refused the video" + noteMark + "trying another way"
				return m, cmd
			}
		}

		if len(m.playing) == 0 {
			m.status = "Playback ended"
		} else {
			m.status = "Playing " + plural(len(m.playing), "video")
		}

		if errors.Is(msg.err, player.ErrCancelled) {
			m.status = "Playback canceled"
		} else if msg.err != nil {
			m.status = msg.err.Error()
		}
		// The running animation tick keeps itself alive; do not start another.
		return m, nil

	case downloadDoneMsg:
		delete(m.downloading, msg.id)
		delete(m.dlProgress, msg.id)
		if errors.Is(msg.err, context.Canceled) {
			m.dlTotal-- // paused: it is not part of the "N of M" any more
		} else {
			m.dlDone++
		}
		if len(m.downloading) == 0 {
			m.dlTotal, m.dlDone = 0, 0
		}
		switch {
		case errors.Is(msg.err, context.Canceled):
			// Paused: the entry stays in the queue, and yt-dlp resumes the
			// partial file when D starts it again.
			if m.ctx.Err() == nil {
				m.status = "Download paused" + noteMark + "press D, then p to resume"
			}
		case msg.err != nil:
			// It stays in the queue: the files are kept, and p tries again.
			m.status = "Download failed" + noteMark + clean(msg.err.Error())
		default:
			m.forget(msg.id)
			m.status = "Download saved" + noteMark + msg.path
		}
		return m, nil

	case animationMsg:
		m.animating = false
		if m.playbackMoves() {
			m.spinnerFrame = (m.spinnerFrame + 1) % len(eqFrames)
		}
		return m, m.animatePlaying()

	case feedRefreshMsg:
		m.applyFeeds(msg)
		if msg.quiet {
			return m, nil
		}
		return m, m.fillChannelPages()

	case channelPagesMsg:
		m.applyChannelPages(msg)
		return m, nil

	case tea.MouseMsg:
		cmd := m.handleMouse(msg)
		return m, tea.Batch(cmd, m.loadMore(), m.loadChannelDescription())

	case tea.KeyMsg:
		m.overlay.Typed()
		m.playFirst = false // the user took over, so a later search does not play by itself
		if question := m.confirm; question != nil {
			m.confirm = nil
			if key := msg.String(); key == "y" || key == "Y" {
				return m, question.run()
			}

			m.status = "Canceled"

			return m, nil
		}

		if m.confirmQuit {
			if key := msg.String(); key == "y" || key == "Y" {
				m.cancel()
				return m, tea.Quit
			}

			m.confirmQuit = false

			return m, nil
		}

		if msg.String() == "ctrl+c" {
			// Inside the undo window, Ctrl+C cancels the last action first.
			if !m.tryUndo() {
				m.confirmQuit = true
			}

			return m, nil
		}

		if m.audio.focused {
			return m, m.handlePlayerKey(msg)
		}

		if m.searchMode {
			return m, m.handleSearchInput(msg)
		}

		if m.showHelp {
			if msg.String() == "?" || msg.String() == "esc" || msg.String() == "q" || msg.String() == "enter" {
				m.showHelp = false
				m.showSelectedThumbnail()
			}

			return m, nil
		}

		if m.showFilters {
			return m, m.handleFilterKey(msg)
		}

		if m.showFormats {
			return m, m.handleFormatKey(msg)
		}

		if m.showDownloads {
			return m, m.handleDownloadsKey(msg)
		}

		if m.showQuality {
			m.handleQualityKey(msg)
			return m, m.prefetchStreams() // the lookup depends on the quality
		}

		// The comments own the keyboard until they are closed, so no other
		// command can change the list under them.
		if m.showComments {
			return m, m.handleCommentsKey(msg)
		}

		cmd := m.handleKey(msg)
		return m, tea.Batch(cmd, m.loadMore(), m.loadChannelDescription())
	}

	return m, nil
}

// insertResult adds a result at the place its rank gives, after results of the
// same rank. When it lands above the selection, the selection moves down with
// the result it was on, so the list does not jump under the user.
func (m *Model) insertResult(v media.Video, rank int) []tea.Cmd {
	for len(m.ranks) < len(m.items) {
		m.ranks = append(m.ranks, 1<<30) // items set without a rank go last
	}

	at := len(m.items)
	for i, r := range m.ranks {
		if r > rank {
			at = i
			break
		}
	}

	// A search shows its best ResultLimit results. Inside a playlist the list
	// is the playlist, whatever its size.
	limit := m.cap()
	capped := limit > 0
	if capped && at >= limit {
		return nil
	}

	if capped {
		defer m.trimResults()
	}

	m.items = slices.Insert(m.items, at, v)
	m.ranks = slices.Insert(m.ranks, at, rank)
	m.markArrived(v.ID)

	if len(m.items) == 1 {
		if m.animations == animFull && m.width >= wideWidth && len(m.parents) == 0 {
			m.fx.splitAt = m.now() // the preview pane opens
		}

		m.selected, m.top = 0, 0

		return []tea.Cmd{m.scheduleThumbnail()}
	}

	// The result came in above the anchor of a selection: the rows the
	// selection covers moved down with it.
	if m.visual && at <= m.visualAnchor {
		m.visualAnchor++
	}

	if at <= m.selected && m.selected > 0 {
		m.selected++

		if at < m.top {
			m.top++ // the rows in view moved down, keep showing the same ones
		}

		m.keepSelectionVisible()
	} else if at == 0 {
		// A better first result arrived while the cursor was on the first row.
		return []tea.Cmd{m.scheduleThumbnail()}
	}

	return nil
}

// trimResults drops the worst ranked results beyond ResultLimit, which are the
// last ones, and keeps the selection and the view valid.
func (m *Model) trimResults() {
	limit := m.cap()
	if limit == 0 || len(m.items) <= limit {
		return
	}
	m.items = m.items[:limit]
	m.ranks = m.ranks[:limit]

	last := len(m.items) - 1
	m.selected = min(m.selected, last)
	m.visualAnchor = min(m.visualAnchor, last)
	m.keepSelectionVisible()
}

func (m *Model) handleSearchEvent(event youtube.Event) []tea.Cmd {
	switch event.Kind {
	case youtube.EventResult:
		if m.listLink && event.Video.PlaylistTitle != "" {
			m.listTitle, m.listOwner = clean(event.Video.PlaylistTitle), clean(event.Video.PlaylistOwnerID)
		}
		if c := m.channel; c != nil {
			if c.name == "" {
				c.name = clean(event.Video.Channel)
			}
			if c.id == "" {
				c.id = event.Video.ChannelID
			}
		}
		rank := m.boostedRank(event.Video, event.Rank)
		if base := m.narrowBase; base != nil {
			// A filter is on: the result joins the whole list, and the one on
			// screen when it matches.
			if slices.ContainsFunc(base.items, func(v media.Video) bool { return v.ID == event.Video.ID }) {
				return nil
			}
			m.insertIntoNarrowBase(event.Video, rank)
			if !fuzzyMatch(matchText(event.Video), m.narrowText) {
				return nil
			}

			return m.insertResult(event.Video, rank)
		}
		for _, existing := range m.items {
			if existing.ID == event.Video.ID {
				return nil
			}
		}
		return m.insertResult(event.Video, rank)

	case youtube.EventDetails:
		var cmds []tea.Cmd
		m.eachCopy(event.Video.ID, func(v *media.Video) { *v = media.MergeDetails(*v, event.Video) })
		m.noteDetails(event.Video.ID)

		if _, isPlaying := m.playing[event.Video.ID]; isPlaying &&
			event.Video.IsCurrentlyLive() {
			cmds = append(cmds, m.openLiveChat(event.Video))
		}

		if _, isPlaying := m.playing[event.Video.ID]; isPlaying && event.Video.HasChatReplay() {
			cmds = append(cmds, m.openChatReplay(event.Video, m.sockets[event.Video.ID]))
		}

		if m.selectedID() == event.Video.ID &&
			m.thumbnailPaths[event.Video.ID] == "" &&
			m.thumbLoadingID != event.Video.ID {
			cmds = append(cmds, m.scheduleThumbnail())
		}

		return cmds

	case youtube.EventSearchDone:
		m.hiddenVideos = event.Hidden
		m.searchDone = true
		m.searching = false
		if p := m.pager; p != nil && p.busy {
			p.busy = false
			if event.Err != nil && p.next > 1 {
				// A page that failed or timed out is not the last one: the next
				// key asks for it again, and its rows are skipped as duplicates.
				p.failures++
				p.done = p.failures >= 2
				if m.resultCap > 0 {
					m.resultCap -= p.step
					m.trimResults()
				}
			} else {
				p.done = !event.More
				p.next += p.step
				p.failures = 0
			}
		}
		if event.Err != nil && len(m.items) == 0 {
			m.searchError = clean(event.Err.Error())
			m.status = "Search failed"
		} else if len(m.items) == 0 && m.filters.Active() {
			m.status = "No results"
		} else if len(m.items) == 0 {
			m.status = "No results"
		} else {
			m.status = m.resultsStatus()
		}
	case youtube.EventDetailsEnd:
		m.metadataDone = true
		if len(m.items) > 0 && len(m.playing) == 0 {
			m.status = m.resultsStatus()
		}
		return []tea.Cmd{m.lookUpDetails()}
	}
	return nil
}

// browseHistory moves through the past searches in the search line: -1 goes to
// an older one, +1 to a newer one, and past the newest it brings back what was
// being typed. Editing the text ends the browsing.
func (m *Model) browseHistory(step int) {
	if m.history == nil {
		return
	}

	queries := m.history.Queries()
	if m.historyPos < 0 || m.historyPos > len(queries) {
		m.historyPos = len(queries)
	}

	if m.historyPos == len(queries) {
		m.historyDraft = m.searchInput
	}

	pos := min(max(m.historyPos+step, 0), len(queries))
	if pos == m.historyPos {
		return
	}

	m.historyPos = pos
	if pos == len(queries) {
		m.setInput(m.historyDraft)
	} else {
		m.setInput(queries[pos])
	}
}

// setInput replaces the text of the search line and puts the cursor at its end.
// stripControls removes control characters (escape, bell, ...) from text that
// is typed, pasted, or read from the command line or the history file. They
// would reach the terminal as commands when the text is drawn: a pasted
// escape sequence can set the window title or clear the screen. Line breaks
// and tabs become spaces.
func stripControls(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			return -1
		}

		return r
	}, s)
}

// drawable is text that was typed or pasted, ready to be drawn on the screen:
// without controls, and without the characters that terminals measure
// differently (see width.go). The text itself is kept as it was typed.
func drawable(s string) string {
	return strings.Map(func(r rune) rune {
		if widthIsUnsafe(r) {
			return -1
		}

		return r
	}, stripControls(s))
}

func (m *Model) setInput(text string) {
	text = stripControls(text)
	m.searchInput = text
	m.searchCursor = len([]rune(text))
}

// handleSearchInput handles a key while the line at the top is open: it edits
// the search, or the filter of the results.
func (m *Model) handleSearchInput(msg tea.KeyMsg) tea.Cmd {
	if m.narrowTyping {
		return m.handleNarrowInput(msg)
	}

	return m.handleSearchEdit(msg)
}

// handleSearchEdit edits the search line. The cursor moves with the arrows,
// Home and End, like in a shell.
func (m *Model) handleSearchEdit(msg tea.KeyMsg) tea.Cmd {
	runes := []rune(m.searchInput)
	cursor := min(max(m.searchCursor, 0), len(runes))

	edit := func(from, to int, insert string) {
		insert = stripControls(insert)
		out := append(append(append([]rune{}, runes[:from]...), []rune(insert)...), runes[to:]...)
		m.searchInput = string(out)
		m.searchCursor = from + len([]rune(insert))
	}

	if key := msg.String(); key != "up" && key != "down" && key != "ctrl+p" && key != "ctrl+n" {
		m.historyPos = -1 // any other key ends the browsing
	}

	if msg.Paste {
		edit(cursor, cursor, strings.Join(strings.Fields(string(msg.Runes)), " "))
		return nil
	}

	switch msg.String() {
	case "enter":
		query := strings.TrimSpace(m.searchInput)
		if query == "" {
			m.status = "Type something to search for"
			return nil
		}

		// Like on YouTube, a new search starts without filters. Applying
		// filters and repeating a search with r keep them.
		m.filters = youtube.Filters{}

		return m.beginSearch(query)

	case "esc":
		m.searchMode = false
		m.status = "Search canceled"
	case "up", "ctrl+p":
		m.browseHistory(-1)
		return nil
	case "down", "ctrl+n":
		m.browseHistory(+1)
		return nil
	case "left", "ctrl+b":
		m.searchCursor = max(cursor-1, 0)
	case "right", "ctrl+f":
		m.searchCursor = min(cursor+1, len(runes))
	case "home", "ctrl+a":
		m.searchCursor = 0
	case "end", "ctrl+e":
		m.searchCursor = len(runes)
	case "backspace", "ctrl+h":
		if cursor > 0 {
			edit(cursor-1, cursor, "")
		}
	case "delete", "ctrl+d":
		if cursor < len(runes) {
			edit(cursor, cursor+1, "")
		}
	case "ctrl+u":
		edit(0, cursor, "")
	case "ctrl+k":
		edit(cursor, len(runes), "")
	case "ctrl+w":
		start := cursor
		for start > 0 && unicode.IsSpace(runes[start-1]) {
			start--
		}

		for start > 0 && !unicode.IsSpace(runes[start-1]) {
			start--
		}

		edit(start, cursor, "")

	case " ":
		edit(cursor, cursor, " ")

	default:
		if msg.Type == tea.KeyRunes {
			if len(runes) == 0 && string(msg.Runes) == "/" {
				break // the search is already open, so this / is a habit
			}

			edit(cursor, cursor, string(msg.Runes))
		}
	}

	return nil
}

// openFilters shows the filter menu.
func (m *Model) openFilters() {
	m.showFilters = true
	m.filterDraft = m.filters
	m.filterCol = 0
	m.overlay.Remove()
}

func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	if msg.Paste {
		return nil
	}

	if m.pendingG {
		m.pendingG = false
		if key == "h" {
			return m.openHistory() // gh: go to the history
		}
		if key == "l" {
			return m.openLater() // gl: go to the videos saved for later
		}
		if key == "f" {
			return m.openSubs() // gf: go to the followed channels
		}
		if key == "g" {
			if m.focus == previewPane {
				m.previewScroll = 0
			} else {
				m.jumpTo(0)
				return m.scheduleThumbnail()
			}

			return nil
		}
	}

	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		if key == "0" && m.countPrefix == "" {
			if m.focus == previewPane {
				m.previewScroll = 0
			} else {
				m.jumpTo(0)
				return m.scheduleThumbnail()
			}
		} else if len(m.countPrefix) < 4 {
			m.countPrefix += key
		}

		return nil
	}

	count := 1
	hasCount := m.countPrefix != ""
	if hasCount {
		if parsed, err := strconv.Atoi(m.countPrefix); err == nil && parsed > 0 {
			count = parsed
		}
	}
	m.countPrefix = ""

	switch key {
	case "p":
		m.focusPlayer()
		return nil

	case "q":
		// q first closes the layer the user is in, like Esc does.
		if m.selecting() {
			m.endVisual()
			m.status = ""
			return nil
		}

		if len(m.parents) > 0 {
			return m.closePlaylist()
		}

		m.confirmQuit = true

		return nil

	case "ctrl+c":
		m.confirmQuit = true
		return nil

	case "/":
		return m.startNarrow()

	case "i":
		// The current query is there to edit; Ctrl+U clears it.
		m.editSearch()

		return nil

	case "?":
		m.showHelp = true
		m.overlay.Remove()

		return nil

	case "f":
		m.openFilters()
		return nil

	case "C", "shift+c":
		return m.openComments()

	case "Q", "shift+q":
		m.showQuality = true
		m.qualityDraft = max(slices.Index(quality.Levels, m.quality), 0)
		m.overlay.Remove()

		return nil

	case "V", "shift+v":
		if m.visual {
			m.endVisual()
			m.status = ""
		} else {
			m.startVisual()
		}

		return nil

	case " ":
		m.toggleMark()

		return m.scheduleThumbnail()

	case "esc":
		if m.tryUndo() {
			return nil
		}

		if m.selecting() {
			m.endVisual()
			m.status = ""
			return nil
		}

		if m.narrowBase != nil {
			m.clearNarrow()
			m.status = m.resultsStatus()

			return m.scheduleThumbnail()
		}

		if len(m.parents) > 0 {
			return m.closePlaylist()
		}

		m.confirmQuit = true

		return nil

	case "enter":
		return m.playSelected()

	case "s":
		return m.playSelectedFrom(true)

	case "left":
		return m.resizePanes(-shareStep)

	case "right":
		return m.resizePanes(shareStep)

	case "=":
		return m.resetPanes()

	case "h":
		m.focus = resultsPane
		return nil

	case "l":
		if m.width >= wideWidth {
			m.focus = previewPane
		} else {
			m.status = "The terminal is too narrow for the preview" + noteMark + "make it wider"
		}

		return nil

	case "tab":
		if m.channel != nil && hasCount {
			return m.jumpChannelTab(count - 1) // 3 Tab: the tab numbered 3 in the bar
		}
		if m.channel != nil {
			return m.switchChannelTab(1)
		}

		if m.width >= wideWidth {
			if m.focus == resultsPane {
				m.focus = previewPane
			} else {
				m.focus = resultsPane
			}
		} else {
			m.focus = resultsPane
		}

		return nil

	case "up", "k", "ctrl+p":
		if m.focus == previewPane {
			m.scrollPreview(-count)
			return nil
		}

		m.moveSelection(-count)

		return m.scheduleThumbnail()

	case "down", "j", "ctrl+n":
		if m.focus == previewPane {
			m.scrollPreview(count)
			return nil
		}

		m.moveSelection(count)

		return m.scheduleThumbnail()

	case "e", "n":
		m.moveSelection(count)
		m.focus = resultsPane

		return m.scheduleThumbnail()

	case "b", "N":
		m.moveSelection(-count)
		m.focus = resultsPane

		return m.scheduleThumbnail()

	case "pgup", "pageup", "ctrl+b":
		if m.focus == previewPane {
			m.scrollPreview(-m.pageSize() * count)
			return nil
		}

		m.moveSelection(-m.pageSize() * count)

		return m.scheduleThumbnail()

	case "ctrl+u":
		if m.focus == previewPane {
			m.scrollPreview(-max(1, m.pageSize()/2) * count)
			return nil
		}

		m.moveSelection(-max(1, m.pageSize()/2) * count)

		return m.scheduleThumbnail()

	case "pgdown", "pagedown", "ctrl+f":
		if m.focus == previewPane {
			m.scrollPreview(m.pageSize() * count)
			return nil
		}

		m.moveSelection(m.pageSize() * count)

		return m.scheduleThumbnail()

	case "ctrl+d":
		if m.focus == previewPane {
			m.scrollPreview(max(1, m.pageSize()/2) * count)
			return nil
		}

		m.moveSelection(max(1, m.pageSize()/2) * count)

		return m.scheduleThumbnail()

	case "g":
		m.pendingG = true
		return nil

	case "G", "shift+g", "end", "$":
		if m.focus == previewPane {
			m.previewScroll = m.previewMaxScroll()
			return nil
		}

		m.jumpTo(len(m.items) - 1)

		return m.scheduleThumbnail()

	case "home":
		m.jumpTo(0)
		return m.scheduleThumbnail()

	case "H", "shift+h":
		if m.focus == previewPane {
			m.previewScroll = 0
			return nil
		}

		m.jumpTo(m.top)

		return m.scheduleThumbnail()

	case "M", "shift+m":
		if m.focus == previewPane {
			m.previewScroll = m.previewMaxScroll() / 2
			return nil
		}

		m.jumpTo(m.top + m.pageSize()/2)

		return m.scheduleThumbnail()

	case "L", "shift+l":
		if m.focus == previewPane {
			m.previewScroll = m.previewMaxScroll()
			return nil
		}

		m.jumpTo(m.top + m.pageSize() - 1)

		return m.scheduleThumbnail()

	case "r":
		return m.beginSearch(m.query)

	case "S":
		return m.toggleSubscribe()

	case "R":
		return m.refreshSubs()

	case "x":
		return m.toggleHideShorts()

	case "A":
		m.markAllSeen()

		return nil

	case "w":
		m.toggleLater()

		return nil

	case "X":
		m.askClearLater()

		return nil

	case "m":
		// With the mouse on, the terminal cannot select text. Turning it off
		// gives the mouse back to the terminal, so text can be copied.
		m.mouseOn = !m.mouseOn
		m.drag = dragState{}
		if m.mouseOn {
			m.status = "Mouse on" + noteMark + "press m to turn it off and copy text"
			return tea.EnableMouseCellMotion
		}

		m.status = "Mouse off" + noteMark + "you can select and copy text now, m turns it on"

		return tea.DisableMouse

	case "t":
		next := theme.Next(m.themeName)
		ApplyTheme(next)
		m.themeName = next.Name
		m.status = "Theme " + next.Name + noteMark + "only for now, set it under [theme] in the config file"

		return nil

	case "a":
		m.audioOnly = !m.audioOnly
		if m.audioOnly {
			m.status = "Audio only on" + noteMark + "for playing and downloading"
		} else {
			m.status = "Audio only off"
		}

		return m.prefetchStreams() // the lookup depends on the mode

	case "B":
		v, ok := m.selectedVideo()
		switch {
		case ok && v.IsChannel():
			return m.openSelectedChannel()
		case !ok || !v.IsPlaylist():
			m.status = "B opens a playlist or a channel" + noteMark + "select one first"
			return nil
		}

		return m.openPlaylist(v)

	case "c":
		return m.openSelectedChannel()

	case "shift+tab":
		return m.switchChannelTab(-1)

	case "alt+1", "alt+2", "alt+3", "alt+4", "alt+5", "alt+6", "alt+7", "alt+8", "alt+9":
		return m.jumpChannelTab(int(msg.String()[len("alt+")] - '1'))

	case "d":
		return m.downloadSelected()

	case "D", "shift+d":
		m.showDownloads = true
		m.overlay.Remove()

		return nil

	case "u":
		if !m.tryUndo() {
			m.status = "Nothing to undo"
		}

		return nil

	case "o":
		return m.openLink(hasCount, count)

	case "y":
		return m.copyLink(hasCount, count)

	case "T":
		return m.readTranscript(false)

	case "Y":
		return m.readTranscript(true)
	}

	return nil
}

// linkTarget is what o and y act on: the selected video's URL, or link n of
// its description when a count was typed (3o). ok is false when there is
// nothing to act on, with the reason in the status line.
func (m *Model) linkTarget(hasCount bool, n int) (url string, ok bool) {
	v, found := m.selectedVideo()
	if !found {
		return "", false
	}

	if !hasCount {
		if url = v.CanonicalURL(); url == "" {
			m.status = "No link for this result"
			return "", false
		}

		return url, true
	}

	_, urls := links.Annotate(strings.TrimSpace(v.Description))

	switch {
	case n <= len(urls):
		return urls[n-1], true
	case len(urls) == 0:
		m.status = fmt.Sprintf("No link %d"+noteMark+"the description has no links", n)
	default:
		m.status = fmt.Sprintf("No link %d"+noteMark+"the description has %s", n, plural(len(urls), "link"))
	}

	return "", false
}

// openLink opens the video in the browser, or description link n with the
// program configured for its kind (3o), falling back to the browser.
func (m *Model) openLink(hasCount bool, n int) tea.Cmd {
	url, ok := m.linkTarget(hasCount, n)
	if !ok {
		return nil
	}

	if hasCount {
		if argv, name, matched := links.Command(url, m.cfg.Links); matched {
			if err := m.runCommand(argv); err != nil {
				m.status = fmt.Sprintf("Could not open link %d"+noteMark+"%v", n, err)
				return nil
			}

			m.status = fmt.Sprintf("Opened link %d"+noteMark+"%s", n, name)

			return nil
		}
	}

	status := "Opened " + m.linkNoun()
	if hasCount {
		status = fmt.Sprintf("Opened link %d", n)
	}

	// Finding the default browser asks another program, which may be slow.
	open, cfg := m.openURL, m.cfg

	return func() tea.Msg {
		if err := open(url, cfg); err != nil {
			return linkOpenedMsg{status: err.Error()}
		}

		return linkOpenedMsg{status: status}
	}
}

// linkNoun names what the selected result is, for the messages of o and y: a
// channel, a playlist, a course, a podcast or a video.
func (m *Model) linkNoun() string {
	v, ok := m.selectedVideo()
	switch {
	case !ok:
		return "video"
	case v.IsChannel():
		return "channel"
	case v.IsPlaylist():
		return strings.ToLower(playlistLabelOf(v))
	}

	return "video"
}

// copyLink copies the video URL, or description link n (3y).
func (m *Model) copyLink(hasCount bool, n int) tea.Cmd {
	url, ok := m.linkTarget(hasCount, n)
	if !ok {
		return nil
	}

	if err := clipboard.Copy(url); err != nil {
		m.status = clean(err.Error())
		return nil
	}

	if hasCount {
		m.status = fmt.Sprintf("Copied link %d", n)
	} else {
		m.status = "Copied " + m.linkNoun() + " link"
	}

	return nil
}

func (m *Model) moveSelection(delta int) {
	if len(m.items) == 0 {
		return
	}
	m.selected += delta
	if m.selected < 0 {
		m.selected = 0
	}

	if m.selected >= len(m.items) {
		m.selected = len(m.items) - 1
	}

	m.previewScroll = 0
	m.keepSelectionVisible()
}

func (m *Model) jumpTo(index int) {
	if len(m.items) == 0 {
		m.selected, m.top = 0, 0
		return
	}
	if index < 0 {
		index = 0
	}

	if index >= len(m.items) {
		index = len(m.items) - 1
	}

	m.selected = index
	m.previewScroll = 0
	m.keepSelectionVisible()
}

func (m *Model) keepSelectionVisible() {
	visible := m.pageSize()
	if visible < 1 {
		visible = 1
	}

	if m.selected < m.top {
		m.top = m.selected
	}

	if m.selected >= m.top+visible {
		m.top = m.selected - visible + 1
	}

	maxTop := len(m.items) - visible
	if maxTop < 0 {
		maxTop = 0
	}

	if m.top > maxTop {
		m.top = maxTop
	}
}

func (m *Model) pageSize() int {
	// The list uses two terminal rows per result and reserves one row for
	// the remaining-results hint, matching renderResultLines exactly.
	return max(1, (m.height-7-m.channelBarLines())/2)
}

func (m *Model) selectedVideo() (media.Video, bool) {
	if m.selected < 0 || m.selected >= len(m.items) {
		return media.Video{}, false
	}

	return m.items[m.selected], true
}

func (m *Model) selectedID() string {
	v, ok := m.selectedVideo()
	if !ok {
		return ""
	}

	return v.ID
}

// detailsDelay is how long a row stays selected before the details of the rows
// around it are looked up, so scrolling past rows does not start a lookup for
// each.
const detailsDelay = 400 * time.Millisecond

// scheduleThumbnail is called whenever the selection may have changed. It
// schedules the thumbnail and, once the row stays selected, the detail lookups
// of the rows around it.
func (m *Model) scheduleThumbnail() tea.Cmd {
	cmds := []tea.Cmd{m.scheduleThumbnailLoad()}

	if v, ok := m.selectedVideo(); ok {
		m.prefetchSeq++
		id, seq := v.ID, m.prefetchSeq
		cmds = append(cmds, tea.Tick(prefetchDelay, func(time.Time) tea.Msg {
			return prefetchDelayMsg{id: id, seq: seq}
		}))
	}

	if v, ok := m.selectedVideo(); ok {
		id, generation := v.ID, m.generation
		cmds = append(cmds, tea.Tick(detailsDelay, func(time.Time) tea.Msg {
			return detailsDelayMsg{id: id, generation: generation}
		}))
	}

	return tea.Batch(cmds...)
}

// prefetchStreams looks up the streams of the selected video in the background,
// so mpv does not have to when it is played. Only one lookup runs: moving to
// another video ends it. Playlists, channels and streams that are not on air
// have nothing to look up.
func (m *Model) prefetchStreams() tea.Cmd {
	v, ok := m.selectedVideo()
	asked := lookupName(v.ID, player.Options{Quality: m.quality, AudioOnly: m.audioOnly})
	if ok && asked == m.streamAsked {
		return nil // this lookup is running or done
	}
	m.streamAsked = asked
	if m.streamCancel != nil {
		m.streamCancel()
		m.streamCancel = nil
	}
	if !ok || !m.cfg.MPV.Prefetch || v.IsPlaylist() || v.IsChannel() || !v.HasVideoID() || v.IsUpcoming() || v.IsCurrentlyLive() {
		return nil
	}

	ctx, cancel := context.WithTimeout(m.ctx, 40*time.Second)
	m.streamCancel = cancel
	cfg, opts := m.cfg, player.Options{AudioOnly: m.audioOnly, Quality: m.quality}

	return func() tea.Msg {
		_ = player.Prefetch(ctx, v, cfg, opts) // a failed lookup is made again by mpv

		return nil
	}
}

// keepLookup lets the lookup of a video that is about to play run to its end,
// also when another row is selected: mpv waits for it instead of making its own.
func (m *Model) keepLookup(videos []media.Video, opts player.Options) {
	for _, v := range videos {
		if m.streamAsked == lookupName(v.ID, opts) {
			m.streamCancel = nil // its time limit still ends it
		}
	}
}

// lookupName names the lookup of a video with the options that change it.
func lookupName(id string, opts player.Options) string {
	return fmt.Sprintf("%s|%s|%v", id, opts.Quality, opts.AudioOnly)
}

// detailTargets lists the rows that need a detail lookup: the selected row,
// then the rows around it, below first. Rows that have details or were asked
// for already are left out.
func (m *Model) detailTargets() []media.Video {
	var targets []media.Video

	add := func(offset int) {
		index := m.selected + offset
		if index < 0 || index >= len(m.items) {
			return
		}

		v := m.items[index]
		if v.Detailed || m.detailsAsked[v.ID] || v.IsChannel() {
			return
		}

		targets = append(targets, v)
	}

	add(0)

	for offset := 1; offset <= prefetchAhead; offset++ {
		add(offset)

		if offset <= prefetchBehind {
			add(-offset)
		}
	}

	return targets
}

// lookUpDetails fetches the details of the selected row and of the rows around
// it. The search does not look them up itself, because that is its main CPU
// cost; this way only the rows you are likely to see are looked up. It waits
// until the search has finished, so the two do not compete. The details come
// back as messages, one at a time, as soon as each is ready.
func (m *Model) lookUpDetails() tea.Cmd {
	if m.send == nil || !m.metadataDone {
		return nil
	}

	targets := m.detailTargets()
	if len(targets) == 0 {
		return nil
	}

	if m.detailsAsked == nil {
		m.detailsAsked = map[string]bool{}
	}

	for _, v := range targets {
		m.detailsAsked[v.ID] = true
	}

	ctx, loc, send := m.backgroundContext(), m.locale(), m.send

	return func() tea.Msg {
		got := map[string]bool{}

		_ = youtube.FetchDetailsBatch(ctx, targets, loc, func(d media.Video) {
			got[d.ID] = true
			send(detailsLoadedMsg{video: d})
		})

		if ctx.Err() != nil {
			return nil // a new search started; these videos are not wanted
		}

		var failed []string
		for _, v := range targets {
			if !got[v.ID] {
				failed = append(failed, v.ID)
			}
		}

		if len(failed) > 0 {
			send(detailsFailedMsg{ids: failed})
		}

		return nil
	}
}

// backgroundContext is the context of the downloads that run in the
// background: thumbnail prefetch and detail lookups. A new search or quitting
// cancels it.
func (m *Model) backgroundContext() context.Context {
	if m.prefetchCtx == nil {
		m.prefetchCtx, m.prefetchCancel = context.WithCancel(m.ctx)
	}

	return m.prefetchCtx
}

// setThumbnail remembers the file of a downloaded thumbnail. A refreshed one
// has the same file name as before, so the overlay is told to send it again.
func (m *Model) setThumbnail(id, path string) {
	if _, had := m.thumbnailPaths[id]; had {
		m.overlay.Invalidate()
		m.native.changed(path)
		if m.kitty != nil {
			m.kitty.Reset()
		}
	}

	m.thumbnailPaths[id] = path
	m.thumbLoadedAt[id] = time.Now()
}

// thumbStale reports whether the thumbnail in memory is too old: only streams
// on air or about to start change theirs.
func (m *Model) thumbStale(v media.Video) bool {
	return (v.IsCurrentlyLive() || v.IsUpcoming()) && time.Since(m.thumbLoadedAt[v.ID]) > preview.LiveTTL
}

func (m *Model) scheduleThumbnailLoad() tea.Cmd {
	v, ok := m.selectedVideo()
	if ok && m.thumbLoadingID == v.ID && m.thumbCancel != nil {
		return nil
	}

	m.thumbSequence++
	sequence := m.thumbSequence

	if m.thumbCancel != nil {
		m.thumbCancel()
		m.thumbCancel = nil
	}
	m.thumbLoadingID = ""

	if !ok || m.width < wideWidth || !m.thumbnailsOn() {
		m.overlay.Remove()
		return nil
	}

	if path := m.thumbnailPaths[v.ID]; path != "" {
		m.showSelectedThumbnail()

		if !m.thumbStale(v) {
			return nil
		}

		// The thumbnail of a stream changes while it is on air: the old one
		// stays until the new one is downloaded.
		id := v.ID

		return tea.Tick(thumbDebounce, func(time.Time) tea.Msg {
			return thumbnailDelayMsg{id: id, sequence: sequence}
		})
	}

	if failedAt, failed := m.thumbFailures[v.ID]; failed {
		if time.Since(failedAt) < 2*time.Second {
			return nil
		}

		delete(m.thumbFailures, v.ID)
		m.thumbAttempts[v.ID] = 0
	}

	// Clear an unrelated image while the newly selected thumbnail loads.
	m.overlay.Remove()
	id := v.ID

	return tea.Tick(thumbDebounce, func(time.Time) tea.Msg {
		return thumbnailDelayMsg{id: id, sequence: sequence}
	})
}

func (m *Model) scrollPreview(delta int) {
	m.previewScroll += delta
	if m.previewScroll < 0 {
		m.previewScroll = 0
	}

	if limit := m.previewMaxScroll(); m.previewScroll > limit {
		m.previewScroll = limit
	}
}

func (m *Model) previewMaxScroll() int {
	v, ok := m.selectedVideo()
	if !ok {
		return 0
	}

	description := descriptionText(v)
	if description == "" {
		return 0
	}

	_, width := m.paneWidths()

	// PREVIEW, thumbnail rows, blank, title, channel, stats, blank, DESCRIPTION.
	baseLines := m.thumbRows() + 7
	if v.IsChannel() {
		baseLines-- // a channel has no line of stats
	}
	if section, _ := m.streamSection(v, width); len(section) > 0 {
		baseLines += 1 + len(section) // blank separator + section lines
	}

	visible := max(1, m.bodyHeight()-baseLines)
	return max(0, len(m.descriptionLines(description, width))-visible)
}

// bodyHeight is the content height of the panes: the terminal minus the
// 3-line header, the pane borders and the 1-line footer.
func (m *Model) bodyHeight() int {
	return max(4, m.height-6)
}

// paneWidths returns the content width (inside border and padding) of the
// results pane and the preview pane. In narrow terminals the results pane
// uses the full width and the preview width is 0.
func (m *Model) paneWidths() (results, preview int) {
	if m.width < wideWidth {
		return max(12, m.width-4), 0
	}

	// Two panes, each with a 1-column border and 1-column padding per side.
	content := m.width - 8
	results = max(25, content*m.paneShare()/100)
	preview = max(minPreviewWidth, content-results)

	return results, preview
}

// shareStep is how many percent an arrow key moves the border.
const shareStep = 4

func (m *Model) paneShare() int {
	if m.leftShare == 0 {
		return config.Default().UI.ResultsWidth
	}

	return m.leftShare
}

// resizePanes moves the border between the results and the preview by step
// percent. The thumbnail is drawn again at the new place, as for a resize of
// the terminal.
func (m *Model) resizePanes(step int) tea.Cmd {
	if m.width < wideWidth || len(m.items) == 0 {
		return nil
	}

	m.leftShare = min(max(m.paneShare()+step, config.MinResultsWidth), config.MaxResultsWidth)
	m.status = fmt.Sprintf("List is %d%% wide", m.leftShare) + noteMark + "= resets" + noteMark + "only for now, set results_width under [ui] in the config file"

	return m.redrawPanes()
}

// setShare puts the border of the panes so that the results have share percent.
func (m *Model) setShare(share int) tea.Cmd {
	if m.width < wideWidth || len(m.items) == 0 {
		return nil
	}

	share = min(max(share, config.MinResultsWidth), config.MaxResultsWidth)
	if share == m.leftShare {
		return nil
	}

	m.leftShare = share
	m.status = fmt.Sprintf("List is %d%% wide", m.leftShare) + noteMark + "= resets" + noteMark + "only for now, set results_width under [ui] in the config file"

	return m.redrawPanes()
}

// resetPanes puts the border back where the config has it (results_width).
func (m *Model) resetPanes() tea.Cmd {
	if m.width < wideWidth || len(m.items) == 0 {
		return nil
	}

	m.leftShare = m.cfg.UI.ResultsWidth
	m.status = fmt.Sprintf("List is back to %d%% wide", m.paneShare())

	return m.redrawPanes()
}

// redrawPanes lays out the panes again after the border moved.
func (m *Model) redrawPanes() tea.Cmd {
	m.keepSelectionVisible()
	m.scrollPreview(0)
	m.showSelectedThumbnail()

	return m.settleThumbnail()
}

// thumbnailsOn reports whether thumbnails can be drawn: they are not switched
// off in the config, and ueberzugpp is installed if it draws them.
func (m *Model) thumbnailsOn() bool {
	return m.output.Mode != preview.ModeOff && (m.output.Mode.Native() || preview.Available())
}

// thumbRows is the height reserved for the thumbnail. It is zero when
// thumbnails are switched off, so the preview text uses the space.
func (m *Model) thumbRows() int {
	if m.output.Mode == preview.ModeOff {
		return 0
	}
	limit := 8
	if m.width > 160 { // a small font: the room is there, and 8 rows are tiny
		limit = min(16, max(limit, m.bodyHeight()/4))
	}
	rows := max(0, min(limit, m.bodyHeight()-10))
	if v, ok := m.selectedVideo(); ok && v.IsChannel() {
		return channelPictureRows(rows)
	}

	return rows
}

// channelPictureRows is the height of a channel picture when a video thumbnail
// has rows: a little more than half, so the picture is smaller than the
// thumbnails, as on YouTube. It is never below 3 rows, the least that is drawn.
func channelPictureRows(rows int) int {
	if rows < 3 {
		return rows
	}

	return max(3, (rows*6+5)/10)
}

const (
	prefetchDelay   = 200 * time.Millisecond // the selection must rest this long
	prefetchAhead   = 5                      // rows after the selection
	prefetchBehind  = 2                      // rows before it
	prefetchWorkers = 2                      // downloads at the same time
)

// prefetchTargets lists the videos around the selection whose thumbnail is
// not in memory and was not asked for yet, nearest first, rows below first.
func (m *Model) prefetchTargets() []media.Video {
	var targets []media.Video
	add := func(offset int) {
		index := m.selected + offset
		if index < 0 || index >= len(m.items) {
			return
		}

		v := m.items[index]
		if m.thumbnailPaths[v.ID] != "" || m.prefetchTried[v.ID] {
			return
		}

		if _, failed := m.thumbFailures[v.ID]; failed {
			return
		}

		targets = append(targets, v)
	}

	for offset := 1; offset <= prefetchAhead; offset++ {
		add(offset)

		if offset <= prefetchBehind {
			add(-offset)
		}
	}

	return targets
}

// prefetchNeighbors starts downloading the thumbnails that prefetchTargets
// lists. The downloads end with the search that made them or with the program.
func (m *Model) prefetchNeighbors() tea.Cmd {
	if m.send == nil || !m.thumbnailsOn() || m.width < wideWidth {
		return nil
	}

	targets := m.prefetchTargets()
	if len(targets) == 0 {
		return nil
	}

	ctx := m.backgroundContext()

	if m.prefetchTried == nil {
		m.prefetchTried = map[string]bool{}
	}

	for _, v := range targets {
		m.prefetchTried[v.ID] = true
	}

	return prefetchThumbnails(ctx, targets, m.send)
}

// prefetchThumbnails downloads the thumbnails in order with a few workers and
// sends one prefetchedMsg for each. The workers only use their own copies of
// the videos; the model is changed only when the messages arrive.
func prefetchThumbnails(ctx context.Context, videos []media.Video, send func(tea.Msg)) tea.Cmd {
	return func() tea.Msg {
		jobs := make(chan media.Video)
		var workers sync.WaitGroup

		for range prefetchWorkers {
			workers.Add(1)

			go func() {
				defer workers.Done()

				for v := range jobs {
					download, cancel := context.WithTimeout(ctx, 8*time.Second)
					path, err := preview.Download(download, v)
					cancel()
					send(prefetchedMsg{id: v.ID, path: path, err: err})
				}
			}()
		}

	feed:
		for _, v := range videos {
			select {
			case jobs <- v:
			case <-ctx.Done():
				break feed
			}
		}

		close(jobs)
		workers.Wait()

		return nil
	}
}

func loadThumbnail(ctx context.Context, v media.Video, sequence int) tea.Cmd {
	return func() tea.Msg {
		path, err := preview.Download(ctx, v)
		return thumbnailLoadedMsg{id: v.ID, sequence: sequence, path: path, err: err}
	}
}

// settleThumbnail redraws the image twice after the layout changed (a resize,
// a focus change, a window moved away). Inside tmux, ueberzugpp hides the image
// from a tmux hook that can run after our first redraw and nothing shows it
// again; the second redraw covers a slow hook. Only the newest call counts.
func (m *Model) settleThumbnail() tea.Cmd {
	if m.output.Mode != preview.ModeUeberzug {
		return nil
	}

	m.settleSeq++
	seq := m.settleSeq

	var ticks []tea.Cmd
	for _, d := range m.overlay.SettleTimes() {
		ticks = append(ticks, tea.Tick(d, func(time.Time) tea.Msg { return refreshThumbMsg{seq: seq} }))
	}

	return tea.Batch(ticks...)
}

// redrawThumbnail sends the image again, which makes ueberzugpp
// read the position of the terminal again.
func (m *Model) redrawThumbnail() {
	if m.output.Mode != preview.ModeUeberzug || m.overlay.TakesFocus() {
		return
	}
	m.overlay.InvalidateGIF() // Update places it again
	if m.width < wideWidth || m.height < minHeight || m.menuOpen() {
		return
	}
	m.overlay.Invalidate()
	m.showSelectedThumbnail()
}

// Attach connects the model to the running program, so background work can
// send it messages. Call it after tea.NewProgram.
func (m *Model) Attach(send func(tea.Msg)) {
	m.send = send
	player.OnWindowPlaced = func() { send(windowPlacedMsg{}) }
}

func (m *Model) showSelectedThumbnail() {
	if m.output.Mode.Native() {
		m.showNative()
		return
	}

	// A menu can open while a thumbnail is still on its way: it must not be
	// drawn over the menu then.
	if m.blurred || m.width < wideWidth || m.splitAnimating() || m.menuOpen() {
		m.overlay.Remove()
		return
	}

	v, ok := m.selectedVideo()
	if !ok {
		m.overlay.Remove()
		return
	}

	path := m.thumbnailPaths[v.ID]
	if path == "" {
		m.overlay.Remove()
		return
	}

	leftWidth, rightWidth, thumbRows, y := m.previewGeometry()
	if thumbRows < 3 || rightWidth < 8 {
		m.overlay.Remove()
		return
	}

	if !m.overlay.Show(path, m.margin+leftWidth+2, y, rightWidth, thumbRows) {
		m.status = "Thumbnails are off" + noteMark + "run yt doctor to see why"
	}
}

func (m *Model) previewGeometry() (leftOuterWidth, rightInnerWidth, thumbRows, y int) {
	results, preview := m.paneWidths()
	leftOuterWidth = results + 4 // border + horizontal padding
	rightInnerWidth = preview    // overlay occupies the preview's content area
	thumbRows = m.thumbRows()
	if v, ok := m.selectedVideo(); ok && v.IsChannel() {
		// A channel picture is square, and a terminal cell is about twice as
		// tall as wide.
		rightInnerWidth = min(preview, thumbRows*2)
	}
	y = 5 // 3-line header, pane border, then PREVIEW title
	return
}

// playFirstResult plays the selected result. A result without details has no
// pictures for the seek bar yet (a video from the history never has them), so
// they are read first. When they cannot be read, the video plays without them.
func (m *Model) playFirstResult() tea.Cmd {
	v, ok := m.selectedVideo()
	if !ok || v.Detailed || v.IsChannel() || v.IsPlaylist() || !v.HasVideoID() {
		return m.playSelected()
	}

	ctx, generation, loc := m.backgroundContext(), m.generation, m.locale()

	return func() tea.Msg {
		msg := playFirstMsg{generation: generation}
		_ = youtube.FetchDetailsBatch(ctx, []media.Video{v}, loc, func(d media.Video) {
			msg.video, msg.found = d, true
		})

		return msg
	}
}

// playSelected plays the current result in mpv, or all of a visual selection
// as one queue.
func (m *Model) playSelected() tea.Cmd { return m.playSelectedFrom(false) }

// playSelectedFrom is playSelected, and with startOver it plays from the start
// a video that was left halfway.
func (m *Model) playSelectedFrom(startOver bool) tea.Cmd {
	if m.selecting() {
		return m.playQueue()
	}

	v, ok := m.selectedVideo()
	if !ok {
		m.status = "No result selected"
		return nil
	}

	if v.FeedCard {
		return m.openFeed(v) // Enter on a followed channel lists its latest videos
	}

	if v.IsChannel() {
		return m.openSelectedChannel()
	}

	if v.CanonicalURL() == "" {
		m.status = "No link for this result"
		return nil
	}

	if _, exists := m.playing[v.ID]; exists {
		m.status = "Already playing" + noteMark + displayTitle(v)
		return nil
	}

	return m.startPlayerWith([]media.Video{v}, player.Options{AudioOnly: m.audioOnly, Quality: m.quality, StartOver: startOver})
}

// playQueue plays the visual selection in one mpv, which steps through it
// like a playlist (< and > in mpv).
func (m *Model) playQueue() tea.Cmd {
	videos, skip := m.selectedVideos(false)
	m.endVisual()

	var fresh []media.Video
	for _, v := range videos {
		if _, exists := m.playing[v.ID]; !exists {
			fresh = append(fresh, v)
		}
	}

	if len(fresh) == 0 {
		m.status = "Nothing to play"
		if text := skip.text(); text != "" {
			m.status += noteMark + text
		}

		return nil
	}

	cmd := m.startPlayer(fresh)
	if text := skip.text(); text != "" && cmd != nil {
		m.status += noteMark + text
	}

	return cmd
}

// chatStatus is the status line after the chat of v opened.
func chatStatus(v media.Video) string {
	if v.IsCurrentlyLive() {
		return "Live" + noteMark + "chat opened in the browser"
	}

	return "Playing" + noteMark + "chat replay opened in the browser"
}

// startPlayer opens videos in one mpv. A single live stream also opens its
// chat, and so does a single past stream that has a chat replay.
func (m *Model) startPlayer(videos []media.Video) tea.Cmd {
	return m.startPlayerWith(videos, player.Options{AudioOnly: m.audioOnly, Quality: m.quality})
}

func (m *Model) startPlayerWith(videos []media.Video, opts player.Options) tea.Cmd {
	// The chat replay follows mpv, so mpv needs a socket to tell its time. A
	// result without details may turn out to be a past stream, and its chat is
	// opened when the details arrive, so it gets a socket too.
	opts.ControlSocket = len(videos) == 1 && m.cfg.Chat.Enabled && !videos[0].IsCurrentlyLive() &&
		(videos[0].IsPastLive() || !videos[0].Detailed && !videos[0].IsShort() && !videos[0].IsPlaylist())
	opts = m.resumeOptions(videos, opts)
	opts.WatchEnd = m.wantsEnd(videos)

	if opts.AudioOnly {
		m.stopAudio() // there is one at a time
	}

	ids := make([]string, len(videos))
	for i, v := range videos {
		ids[i] = v.ID
		m.playing[v.ID] = v.Title
	}
	m.keepLookup(videos, opts)

	if len(videos) > 1 {
		m.status = fmt.Sprintf("Playing %d videos"+noteMark+"< and > skip", len(videos))
	} else {
		m.status = "Playing" + noteMark + displayTitle(videos[0])
		if text := m.resumeStatus(videos, opts); text != "" {
			m.status = text + noteMark + displayTitle(videos[0])
		}
	}

	start := &launch{}
	if opts.AudioOnly {
		m.audio.start, m.audio.ids = start, ids
	}
	undo := &undoAction{label: "playback", until: time.Now().Add(undoWindow), cancel: start.cancel}
	m.undo = undo
	if !videos[0].IsCurrentlyLive() || len(videos) > 1 {
		m.status += undoNote
	}

	// Starting mpv waits for other programs (the window manager, mpv itself for
	// its options), so it does not run here, where it would hold the keys.
	cfg := m.cfg
	cmds := []tea.Cmd{undoExpiry(), func() tea.Msg {
		process, err := player.Start(videos, cfg, opts)
		if err == nil {
			start.started(process)
		}

		return playerStartedMsg{process: process, ids: ids, videos: videos, opts: opts, undo: undo, start: start, err: err}
	}}
	cmds = append(cmds, m.animatePlaying())

	return tea.Batch(cmds...)
}

// playerStarted follows an mpv that startPlayerWith started, and opens the chat
// of a single stream.
func (m *Model) playerStarted(msg playerStartedMsg) tea.Cmd {
	if msg.err != nil {
		for _, id := range msg.ids {
			delete(m.playing, id)
			delete(m.chatOpened, id)
		}
		if m.undo == msg.undo { // not that of a later action
			m.undo = nil
		}
		if m.audio.start == msg.start {
			m.audio = audioPlayback{ticking: m.audio.ticking}
		}
		m.status = msg.err.Error()

		return nil
	}

	if m.audio.start == msg.start {
		m.audio.process, m.audio.remote = msg.process, msg.process.Remote()
		if send := m.send; send != nil {
			m.audio.remote.OnChange(func() { send(audioChangedMsg{}) })
		}
	}

	cmds := []tea.Cmd{waitForPlayer(msg.process, msg.ids, msg.videos, msg.opts)}
	if len(msg.videos) == 1 && !msg.start.isCancelled() {
		v := msg.videos[0]
		m.eachCopy(v.ID, func(known *media.Video) { v = *known }) // details may have come meanwhile

		if socket := msg.process.Socket(); socket != "" && msg.opts.ControlSocket {
			m.sockets[v.ID] = socket
			cmds = append(cmds, m.openChatReplay(v, socket))
		}
		cmds = append(cmds, m.openLiveChat(v))
	}

	return tea.Batch(cmds...)
}

// launch is an mpv that may not have started yet, so that u works at once.
type launch struct {
	mu        sync.Mutex
	process   *player.Process
	cancelled bool
}

func (l *launch) cancel() {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.cancelled = true
	if l.process != nil {
		l.process.Cancel()
	}
}

func (l *launch) isCancelled() bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.cancelled
}

func (l *launch) started(process *player.Process) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.process = process
	if l.cancelled {
		process.Cancel()
	}
}

// downloadSelected downloads the current result, or all of a visual selection
// one after the other.
func (m *Model) downloadSelected() tea.Cmd {
	if !m.selecting() {
		v, ok := m.selectedVideo()
		if !ok {
			m.status = "No result selected"
			return nil
		}

		if v.IsPlaylist() {
			m.status = "Playlists can't be downloaded" + noteMark + "press B to open it, then download its videos"
			return nil
		}

		if v.IsChannel() {
			m.status = "Channels can't be downloaded" + noteMark + "press Enter to open it, then pick videos"
			return nil
		}

		if v.IsCurrentlyLive() || v.IsUpcoming() {
			m.status = "Live and upcoming streams can't be downloaded yet"
			return nil
		}

		return m.downloadOrAsk([]media.Video{v})
	}

	videos, skip := m.selectedVideos(true)
	m.endVisual()

	cmd := m.downloadOrAsk(videos)
	if len(videos) == 0 {
		m.status = "Nothing to download"
	}

	if text := skip.text(); text != "" {
		m.status += noteMark + text
	}

	return cmd
}

// downloadJob is one video to download and the choices for it.
type downloadJob struct {
	video media.Video
	opts  download.Options
}

// startDownloads downloads videos one after the other, so a long selection
// does not open many connections at once.
func (m *Model) startDownloads(videos []media.Video) tea.Cmd {
	jobs := make([]downloadJob, len(videos))
	for i, v := range videos {
		jobs[i] = downloadJob{v, download.Options{AudioOnly: m.audioOnly, Quality: m.quality, Format: m.format()}}
	}

	return m.runDownloads(jobs)
}

// runDownloads queues jobs in the queue file and runs them one after the other.
func (m *Model) runDownloads(jobs []downloadJob) tea.Cmd {
	var cmds []tea.Cmd
	var last media.Video

	if m.dlCtx == nil {
		m.dlCtx, m.dlStop = context.WithCancel(m.ctx)
	}
	// One context for the batch, so u cancels all of it.
	ctx, stop := context.WithCancel(m.dlCtx)
	cfg := m.cfg

	for _, job := range jobs {
		v, opts := job.video, job.opts
		if _, exists := m.downloading[v.ID]; exists {
			m.status = "Already downloading" + noteMark + displayTitle(v)
			continue
		}

		progress := new(atomic.Int32)
		progress.Store(-1) // waiting for its turn
		opts.Progress = progress
		m.downloading[v.ID] = v.Title
		m.dlProgress[v.ID] = progress
		m.remember(unfinishedEntry(v, opts))
		last = v
		m.dlWG.Add(1)
		cmds = append(cmds, func() tea.Msg {
			defer m.dlWG.Done()
			path, err := download.Run(ctx, v, cfg, opts)
			return downloadDoneMsg{id: v.ID, title: v.Title, path: path, err: err}
		})
	}

	if len(cmds) == 0 {
		stop()
		return nil
	}

	m.dlTotal += len(cmds)
	m.undo = &undoAction{label: "download", until: time.Now().Add(undoWindow), cancel: stop}
	if len(cmds) == 1 {
		m.status = "Downloading" + noteMark + clean(last.Title)
	} else {
		m.status = fmt.Sprintf("Downloading %d videos", len(cmds))
	}
	m.status += undoNote

	return tea.Batch(tea.Sequence(cmds...), undoExpiry())
}

// toggleDownloads pauses the running downloads, or resumes the unfinished ones.
func (m *Model) toggleDownloads() tea.Cmd {
	if len(m.downloading) > 0 {
		m.dlStop()
		m.dlCtx = nil
		m.status = "Pausing downloads"

		return nil
	}

	var jobs []downloadJob
	for _, e := range m.unfinished {
		jobs = append(jobs, downloadJob{
			media.Video{ID: e.ID, Title: e.Title, WebpageURL: e.URL},
			download.Options{AudioOnly: e.AudioOnly, Quality: e.Quality, Format: e.Format},
		})
	}

	if cmd := m.runDownloads(jobs); cmd != nil {
		return cmd
	}

	m.status = "No paused downloads"

	return nil
}

// remember adds e to the queue file. A failed write only costs the resume.
func (m *Model) remember(e download.Entry) {
	m.unfinished = append(slices.DeleteFunc(m.unfinished, func(o download.Entry) bool { return o.ID == e.ID }), e)
	_ = download.Enqueue(m.queuePath, e)
}

// forget removes the video from the queue file.
func (m *Model) forget(id string) {
	m.unfinished = slices.DeleteFunc(m.unfinished, func(o download.Entry) bool { return o.ID == id })
	_ = download.Dequeue(m.queuePath, id)
}

func waitForPlayer(
	cmd *player.Process,
	ids []string,
	videos []media.Video,
	opts player.Options,
) tea.Cmd {
	return func() tea.Msg {
		err := cmd.Wait()

		return playerExitedMsg{process: cmd, ids: ids, videos: videos, opts: opts, err: err, ended: cmd.Ended()}
	}
}

// animatePlaying moves the equalizer while a video plays. Each step draws the
// screen again, so it stops while nobody looks at the terminal, and [ui]
// animations turns it off.
func (m *Model) animatePlaying() tea.Cmd {
	if m.animating || m.unfocused || !m.playbackMoves() || m.animations != animFull {
		return nil
	}
	m.animating = true

	return tickAnimation()
}

// playbackMoves reports whether something plays that is not a paused audio.
func (m *Model) playbackMoves() bool {
	if !m.audioPlays() {
		return len(m.playing) > 0
	}

	return m.audioMoves() || len(m.playing) > len(m.audio.ids)
}

func tickAnimation() tea.Cmd {
	return tea.Tick(animationInterval, func(time.Time) tea.Msg { return animationMsg{} })
}

// View draws the interface, centered when the terminal is wider than [ui]
// max_width.
func (m *Model) View() string {
	view := m.layout()
	if m.margin > 0 {
		view = lipgloss.NewStyle().PaddingLeft(m.margin).Render(view)
	}

	return view
}

func (m *Model) layout() string {
	if m.width < 1 || m.height < 1 {
		return "ytwatch | starting..."
	}

	if m.width < minWidth || m.height < minHeight {
		if question := m.question(); question != "" {
			return question
		}

		return fmt.Sprintf(
			"ytwatch needs a terminal at least %dx%d\nResize the terminal or press q to quit.",
			minWidth,
			minHeight,
		)
	}

	if m.showHelp {
		return m.withQuestion(m.renderHelp())
	}

	if m.showFilters {
		return m.withQuestion(m.renderFilters())
	}

	if m.showQuality {
		return m.withQuestion(m.renderQuality())
	}

	if m.showFormats {
		return m.withQuestion(m.renderFormats())
	}

	if m.showDownloads {
		return m.withQuestion(m.renderDownloads())
	}

	return lipgloss.JoinVertical(lipgloss.Left, m.renderHeader(), m.renderBody(), m.renderFooter())
}

// question is what waits for y or n, or "".
func (m *Model) question() string {
	switch {
	case m.confirm != nil:
		return m.confirm.prompt + " y/n"
	case m.confirmQuit && m.audioPlays():
		return "Quit and stop the audio? y/n"
	case m.confirmQuit:
		return "Quit? y/n"
	}

	return ""
}

// withQuestion puts the question on the last line of a screen without a footer.
// The next key answers it, so it must be seen there too.
func (m *Model) withQuestion(screen string) string {
	question := m.question()
	if question == "" {
		return screen
	}

	lines := strings.Split(screen, "\n")
	if len(lines) >= m.height {
		lines = lines[:m.height-1]
	}

	return strings.Join(append(lines, shortBadgeStyle.Render(truncate(question, m.width))), "\n")
}

// keyHints is the line of keys under the search line. Every list has the same
// line: the keys to move and to act on the selected result first, then the keys
// that fit what it is, most important first, and always the same ones at the
// end: find, search, how to go back, and help. The extra keys that do not fit
// the width of the terminal are left out, the least important first. The help
// screen (?) has all the keys.
func (m *Model) keyHints() string {
	switch {
	case m.audio.focused:
		return "Audio has the mpv keys: Space pause · Left/Right seek · 9/0 volume · [ ] speed · q stop · Esc back"
	case m.searchMode && m.query == "" && len(m.items) == 0:
		return "Enter search · Up/Down earlier searches · Esc, then ? for help"
	case m.searchMode && m.narrowTyping:
		return "Enter keep matches · Esc clear · Up/Down move · Ctrl+U clear text"
	case m.searchMode:
		return "Enter search · Esc cancel · Up/Down earlier searches · Ctrl+U clear"
	case m.visual:
		return "j/k extend · Space mark · Enter play · d download · w later · Esc cancel"
	case len(m.marked) > 0:
		return "j/k move · Space mark · Enter play · d download · w later · Esc cancel"
	}

	v, hasSelection := m.selectedVideo()

	var head, extras []string
	if hasSelection {
		head = []string{"j/k move", "Enter " + m.enterHint(v)}
	}

	back := "q quit"
	switch {
	case m.narrowBase != nil:
		back = "Esc show all"
	case m.channel != nil || len(m.parents) > 0:
		back = "Esc back"
	}

	switch {
	case !hasSelection:
		extras = []string{"f filters", "gh history", "gl later", "gf follows"}
	case v.FeedCard:
		shorts := "x hide shorts"
		if v.FeedNoShorts {
			shorts = "x show shorts"
		}
		extras = []string{"S unfollow", "R refresh", shorts, "A mark seen"}
	case v.IsChannel():
		extras = []string{"S follow", "c channel"}
	case v.IsPlaylist():
		extras = []string{"B browse", "V select", "gh history"}
	default:
		later := "w later"
		if m.isLater(v.ID) {
			later = "w unsave"
		}
		extras = []string{"d download", later, "c channel", "V select", "S follow", "f filters", "gh history"}
		if m.laterList {
			extras = []string{"d download", later, "X empty list", "c channel", "V select", "S follow", "gh history"}
		}
	}
	if m.channel != nil {
		extras = append([]string{"Tab tabs"}, extras...)
	}
	if m.audioPlays() {
		extras = append([]string{"p player keys"}, extras...)
	}

	// Every key has a priority, 1 is the most important. When the line is too
	// wide, the keys with the biggest number go first. The order on the line does
	// not change.
	type hint struct {
		text     string
		priority int
	}

	var line []hint
	for _, h := range head {
		line = append(line, hint{h, 1})
	}
	for i, e := range extras {
		line = append(line, hint{e, 3 + i})
	}
	if hasSelection {
		line = append(line, hint{"/ find", 5})
	}
	line = append(line, hint{"i search", 2}, hint{back, 2}, hint{"? help", 1})

	text := func() string {
		parts := make([]string, len(line))
		for i, h := range line {
			parts[i] = h.text
		}

		return strings.Join(parts, " · ")
	}

	for m.width > 0 && lipgloss.Width(text()) > m.width && len(line) > 1 {
		drop := 0
		for i, h := range line {
			if h.priority >= line[drop].priority {
				drop = i
			}
		}
		line = slices.Delete(line, drop, drop+1)
	}

	return text()
}

// enterHint says what Enter does with v.
func (m *Model) enterHint(v media.Video) string {
	switch {
	case v.FeedCard:
		return "open"
	case v.IsChannel():
		return "browse channel"
	case v.IsPlaylist():
		return "play all"
	}

	return "play"
}

func (m *Model) renderHeader() string {
	brand := titleStyle.Render("ytwatch") +
		searchStyle.Render(" 🌼 ") +
		taglineStyle.Render("a calm way to find and watch YouTube from your terminal")
	searchLine := searchStyle.Render("❯ ")
	shownQuery := drawable(m.query) // whatever put it there, it is drawn safe
	if m.narrowTyping {
		searchLine = searchStyle.Render("/ ") // the line filters the results
	}

	switch {
	case m.searchMode:
		searchLine += renderInput(m.searchInput, m.searchCursor, max(10, m.width-8))
	case m.listLink:
		room := max(10, m.width-8)
		if m.listOwner != "" {
			searchLine += truncate(m.listOwner, room/3) + metaStyle.Render(" › ")
			room -= room / 3
		}
		searchLine += playlistBadgeStyle.Render(playlistMark+" ") + truncate(m.listTitle, room-2)
	case m.query == "" && m.listTitle != "":
		searchLine += playlistBadgeStyle.Render(playlistMark+" ") + truncate(m.listTitle, max(10, m.width-10))
	case m.query == "":
		searchLine += helpStyle.Render("press i to search")
	case m.channel != nil:
		searchLine += m.channelLine(max(10, m.width-8))
	case m.listTitle != "":
		room := max(10, m.width-8)
		searchLine += truncate(shownQuery, room/3) + metaStyle.Render(" › ") +
			playlistBadgeStyle.Render(playlistMark+" ") + truncate(m.listTitle, room*2/3-6)
	default:
		searchLine += truncate(shownQuery, max(10, m.width-8))
	}

	if m.narrowBase != nil && !m.searchMode {
		if room := m.width - lipgloss.Width(searchLine) - 6; room >= 4 {
			searchLine += metaStyle.Render("  / " + truncate(drawable(m.narrowText), room))
		}
	}

	if m.searching && !m.searchMode && m.animations != animOff {
		searchLine += " " + searchStyle.Render(spinnerFrame(m.now()))
	}

	keys := m.keyHints()
	center := func(s string) string {
		return lipgloss.PlaceHorizontal(m.width, lipgloss.Center, s)
	}

	return lipgloss.JoinVertical(lipgloss.Left,
		center(brand),
		lipgloss.NewStyle().Width(m.width).Render(searchLine),
		center(helpStyle.Render(truncate(keys, m.width))),
	)
}

// channelLine is the search line in a channel: the search the channel was found
// with and the @handle of the channel, or its name when it has no handle.
func (m *Model) channelLine(room int) string {
	label := m.channel.handle
	if label == "" {
		label = m.channel.name
	}
	if label == "" {
		label = strings.TrimPrefix(m.channel.url, "https://www.youtube.com/")
	}

	query := drawable(m.query)
	queryRoom := min(lipgloss.Width(query), max(1, room/3))
	labelRoom := max(1, room-queryRoom-3)

	return truncate(query, queryRoom) + metaStyle.Render(" › ") +
		playlistBadgeStyle.Render(truncate(label, labelRoom))
}

// channelBarLines is the height of the tab bar at the top of the results pane:
// the tabs and a rule under them inside a channel, nothing outside.
func (m *Model) channelBarLines() int {
	if m.channel != nil {
		return 2
	}

	return 0
}

// channelTabBar is the line of tabs at the top of the results pane. Each tab shows the
// number that Alt jumps to it with, and the open one is in brackets. When the
// bar does not fit, it shows the open tab and its place among the tabs.
func (m *Model) channelTabBar(room int) string {
	available := m.channel.available()
	var parts []string
	for position, tab := range available {
		label := strconv.Itoa(position+1) + " " + youtube.ChannelTabs[tab]
		if tab == m.channel.tab {
			parts = append(parts, selectedTitleStyle.Render("["+label+"]"))
		} else {
			parts = append(parts, helpStyle.Render(label))
		}
	}

	bar := strings.Join(parts, "  ")
	if lipgloss.Width(bar) <= room {
		return bar
	}

	at := max(slices.Index(available, m.channel.tab), 0)

	return selectedTitleStyle.Render(truncate(
		"["+youtube.ChannelTabs[m.channel.tab]+"] "+strconv.Itoa(at+1)+"/"+strconv.Itoa(len(available)),
		room,
	))
}

func (m *Model) renderBody() string {
	height := m.bodyHeight()

	// lipgloss Width includes padding but not the border, so add the 2
	// padding columns to get the requested content width.
	const padding = 2
	resultsWidth, previewWidth := m.paneWidths()

	if m.width < wideWidth {
		content := m.renderResultLines(resultsWidth, height)
		if m.showComments {
			content = m.renderComments(resultsWidth, height)
		}

		return activePanelStyle.Width(resultsWidth + padding).Height(height).Render(content)
	}

	// Without results there is nothing to preview, so one pane uses the width.
	if len(m.items) == 0 && len(m.parents) == 0 {
		full := m.width - 4
		return activePanelStyle.Width(full + padding).Height(height).Render(m.renderResultLines(full, height))
	}

	if m.splitAnimating() {
		// The preview opens from the right: its share grows from nothing.
		opening := int(m.splitProgress() * float64(previewWidth))
		if opening < minPreviewWidth {
			full := m.width - 4
			return activePanelStyle.Width(full + padding).Height(height).Render(m.renderResultLines(full, height))
		}

		resultsWidth, previewWidth = m.width-8-opening, opening
	}

	leftStyle, rightStyle := panelStyle, panelStyle
	if m.focus == resultsPane {
		leftStyle = activePanelStyle
	} else {
		rightStyle = activePanelStyle
	}

	left := m.renderResultLines(resultsWidth, height)
	if m.showComments {
		left = m.renderComments(resultsWidth, height)
	}
	leftPane := leftStyle.
		Width(resultsWidth + padding).
		Height(height).
		Render(left)
	rightPane := rightStyle.
		Width(previewWidth + padding).
		Height(height).
		Render(m.renderPreview(previewWidth, height))

	return lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane)
}

// renderResultLines is the results pane: the list, under the tab bar when a
// channel is open.
func (m *Model) renderResultLines(width, height int) string {
	if m.channel == nil {
		return m.renderResultRows(width, height)
	}

	width = max(width, 8)
	bar := m.channelTabBar(width)
	rule := metaStyle.Render(strings.Repeat("─", width))

	return bar + "\n" + rule + "\n" + m.renderResultRows(width, height-m.channelBarLines())
}

func (m *Model) renderResultRows(width, height int) string {
	if width < 8 {
		width = 8
	}

	lines := make([]string, 0, height)
	visible := max(1, (height-1)/2) // Reserve a row for the remaining-results hint.
	top := min(max(0, m.top), len(m.items))
	end := min(len(m.items), top+visible)

	// With relative numbers each row has a column with its distance from the
	// selected row. No visible row is farther than visible-1, so that sets the
	// width, and it does not change while the list scrolls.
	gutter := 0
	if m.cfg.UI.RelativeNumbers {
		gutter = len(strconv.Itoa(max(visible-1, 1))) + 1
		width = max(width-gutter, 8)
	}

	for i := top; i < end; i++ {
		firstLine := len(lines)
		v := m.items[i]
		selected := i == m.selected
		cursor := "  "
		if selected {
			cursor = "❯ "
		}

		badge := ""
		if label, style := badgeInfo(v); label != "" {
			if label == "LIVE" && m.liveDim() {
				style = metaStyle
			}
			badge = style.Render(label)
		}
		// A channel whose Shorts are hidden says so in the row: the Short badge,
		// crossed out.
		if v.FeedCard && v.FeedNoShorts {
			badge = shortBadgeStyle.Strikethrough(true).Render("⚡ SHORT") + " " + badge
		}
		if mark := newBadge(v); mark != "" {
			badge = strings.TrimSpace(newStyle.Bold(true).Render(mark) + " " + badge)
		}

		leftWidth := width
		if badge != "" {
			leftWidth = max(2, width-lipgloss.Width(badge)-1)
		}

		titleStyle := normalTitleStyle
		if selected {
			titleStyle = selectedTitleStyle
		}

		if m.inSelection(i) {
			titleStyle = selectedTitleStyle
			if !selected {
				cursor = "┃ "
			}
		}

		if !selected && !m.inSelection(i) {
			// A whole row of something unseen is coloured, and so is a saved
			// video. The unseen colour wins when both are true.
			switch {
			case v.FeedNew > 0:
				titleStyle = newStyle
			case m.isLater(v.ID):
				titleStyle = savedStyle
			}
			if phase, fading := m.rowFade(v.ID); fading {
				titleStyle = fadeStyles()[phase+1]
			}
		}

		marker := titleStyle.Render(cursor)
		if _, isPlaying := m.playing[v.ID]; isPlaying {
			marker = equalizer(m.spinnerFrame, 1) + " "
		}

		titleWidth := leftWidth - 2
		prefix := ""
		if v.IsPlaylist() {
			prefix = playlistBadgeStyle.Render(playlistMarkOf(v) + " ")
			titleWidth -= 2
		} else if v.FeedCard {
			prefix = rssStyle.Render(rssMark + " ")
			titleWidth -= 2
		} else if m.isLater(v.ID) {
			prefix = savedStyle.Render(laterMark)
			titleWidth -= 2
		}

		rowTitle := displayTitle(v)
		if v.IsChannel() {
			rowTitle = channelTitle(v)
		}
		if selected {
			rowTitle = m.marqueeText(rowTitle, max(1, titleWidth))
		} else {
			rowTitle = truncate(rowTitle, max(1, titleWidth))
		}

		title := padToWidth(rowTitle, titleWidth)
		line := marker + prefix + titleStyle.Render(title)
		if badge != "" {
			line += " " + badge
		}
		lines = append(lines, line)

		meta := channelText(v)
		if text, ok := durationPart(v); ok {
			meta += " · " + text
		}
		if v.Captions && !v.IsChannel() && !v.IsPlaylist() {
			meta += " · CC"
		}
		if v.IsChannel() {
			meta = strings.Join(channelFacts(v), " · ")
		} else if v.IsPlaylist() {
			meta = strings.Join(
				append([]string{channelText(v), "playlist"}, playlistFacts(v)...),
				" · ",
			)
		} else if v.IsCurrentlyLive() {
			meta = channelText(v) + " · streaming now"
			if v.ConcurrentViewers > 0 {
				meta = channelText(v) + " · " + v.ViewsText() // "watching now"
			}
		} else if v.ViewCount > 0 {
			meta += " · " + v.ViewsText()
		}

		age := v.AgeText(time.Now())
		if age != "date n/a" && !v.IsPlaylist() {
			meta += " · " + age
		}

		bar := m.listBar(v)
		room := width
		if bar != "" {
			room = width - listBarWidth - 1
		}

		meta = truncate(meta, room-2)
		if selected {
			lines = append(lines, selectedMetaStyle.Render(padToWidth("  "+meta, room)))
		} else if bar != "" {
			lines = append(lines, metaStyle.Render(padToWidth("  "+meta, room)))
		} else {
			lines = append(lines, metaStyle.Render("  "+meta))
		}

		if bar != "" {
			lines[len(lines)-1] += " " + bar
		}

		if gutter > 0 {
			distance := strconv.Itoa(max(i-m.selected, m.selected-i))
			lines[firstLine] = metaStyle.Render(strings.Repeat(" ", gutter-1-len(distance))+distance+" ") + lines[firstLine]
			lines[firstLine+1] = strings.Repeat(" ", gutter) + lines[firstLine+1]
		}
	}

	if len(m.items) == 0 {
		lines = append(lines, m.renderEmptyList(width, height)...)
	} else if end < len(m.items) {
		lines = append(lines, metaStyle.Render(truncate(
			fmt.Sprintf("  v %d more results", len(m.items)-end),
			width,
		)))
	}

	for len(lines) < height {
		lines = append(lines, "")
	}

	if len(lines) > height {
		lines = lines[:height]
	}

	return strings.Join(lines, "\n")
}

// renderEmptyList is what the results pane shows without results: Watchy and a
// line that says what is going on. In a pane too small for him it is just the
// line.
func (m *Model) renderEmptyList(width, height int) []string {
	message, mood := "Press i to search", moodIdle
	switch {
	case m.narrowBase != nil:
		message = "Nothing matches what you typed" + " · Esc shows all"
	case m.searchMode:
		message = "Type your search and press Enter"
	case m.searchError != "":
		message, mood = "Search failed: "+m.searchError, moodSad
	case m.searching && m.channel != nil && m.channel.tabOpened:
		message, mood = "Opening the "+strings.ToLower(youtube.ChannelTabs[m.channel.tab])+" tab...", moodSearching
	case m.searching && m.channel != nil:
		message, mood = "Opening the channel...", moodSearching
	case m.searching && len(m.parents) > 0 && m.listTitle != "":
		message, mood = "Opening "+m.listTitle+"...", moodSearching
	case m.searching && len(m.parents) > 0:
		message, mood = "Opening the list...", moodSearching
	case m.searching:
		message, mood = "Searching...", moodSearching
	case m.searchDone:
		message, mood = "No results · i to search again, f to change filters", moodSad
		if m.filters.Active() {
			// Say which filters hide the results, or the search looks broken.
			names := m.filters.Names()
			label := "filter"
			if len(names) > 1 {
				label = "filters"
			}

			message = "No results with " + label + ": " + strings.Join(names, ", ") + " · f to change"
		}
	}

	// Before the first search Watchy greets, and what to do goes under it.
	// The greeting only takes the place of the message when there is room for
	// both, or the user would not be told what to do.
	hint := ""
	roomForHint := height >= mascotHeight+6 && width >= mascotWidth+2
	if m.greeting != "" && roomForHint && mood == moodIdle && m.narrowBase == nil && !m.searching && !m.searchDone {
		message, hint = m.greeting, message
	}

	caption := subtitleStyle.Render(truncate(message, width))
	if height < mascotHeight+4 || width < mascotWidth+2 {
		return []string{caption}
	}

	var lines []string
	for i := 0; i < (height-mascotHeight-3)/3; i++ {
		lines = append(lines, "")
	}

	lines = append(lines, renderMascot(width, mood, m.marqueeStep, m.blink)...)
	lines = append(lines, "", lipgloss.PlaceHorizontal(width, lipgloss.Center, caption))
	if hint != "" {
		lines = append(lines, lipgloss.PlaceHorizontal(width, lipgloss.Center, helpStyle.Render(truncate(hint, width))))
	}

	return lines
}

// streamSection describes the stream state of a video in the preview. The
// first line uses the returned style, the rest are secondary text. Ordinary
// videos and Shorts have no section.
func (m *Model) streamSection(v media.Video, width int) ([]string, lipgloss.Style) {
	switch v.Kind() {
	case media.KindLive:
		head := "LIVE NOW"
		if v.ConcurrentViewers > 0 {
			head = "LIVE · " + v.ViewsText() // it already says "now"
		}

		hint := "Enter plays"
		if m.cfg.Chat.Enabled {
			hint += " and opens the chat in the browser"
		}

		return []string{head, hint}, liveBadgeStyle

	case media.KindUpcoming:
		return []string{
			"⏳ UPCOMING · " + v.StartText(time.Now()),
			"Not live yet · Enter plays it once it starts",
		}, upcomingBadgeStyle

	case media.KindPastLive:
		return []string{"📼 LIVE REPLAY", "Recording of a past live stream"}, pastLiveBadgeStyle

	case media.KindPlaylist:
		lines := []string{playlistMarkOf(v) + " " + playlistLabelOf(v)}
		for _, entry := range v.Entries[:min(len(v.Entries), 3)] {
			lines = append(lines, entryLine(entry, width))
		}

		if len(v.Entries) == 0 && !v.Detailed && !m.detailsFailed[v.ID] {
			lines = append(lines, "Loading videos...")
		}

		return append(lines, "Enter plays them all · B opens the list"), playlistBadgeStyle
	}

	return nil, metaStyle
}

// channelFacts is the line of a channel in the list and the preview, as on
// YouTube: its @handle and its number of subscribers, with a dot between them.
func channelFacts(v media.Video) []string {
	var facts []string
	if strings.HasPrefix(v.UploaderID, "@") {
		facts = append(facts, clean(v.UploaderID))
	}
	if subs := v.SubscribersText(); subs != "" {
		facts = append(facts, subs)
	}
	if v.FeedCard {
		return append(facts, feedFacts(v, time.Now())...)
	}
	if len(facts) == 0 {
		facts = []string{"channel"}
	}

	return facts
}

// channelTitle is the name of a channel result with its verified or artist
// mark, which is how video rows show the channel too.
func channelTitle(v media.Video) string {
	title := clean(v.Title)
	if badge := v.ChannelBadge(); badge != "" {
		title += " " + badge
	}

	return title
}

// playlistFacts lists what is known about a playlist: its size and when it
// last changed. Both are empty until the detail lookup finishes.
func playlistFacts(v media.Video) []string {
	var facts []string
	if count := v.PlaylistCountText(); count != "" {
		facts = append(facts, count)
	}

	if updated := v.UpdatedText(time.Now()); updated != "" {
		facts = append(facts, updated)
	}

	return facts
}

// entryLine is one video of a playlist as "title · 3:06", cutting the title
// so the duration stays visible.
func entryLine(e media.PlaylistEntry, width int) string {
	title := clean(e.Title)
	duration := e.DurationText()
	if duration == "" {
		return truncate(title, width)
	}

	suffix := " · " + duration

	return truncate(title, max(1, width-lipgloss.Width(suffix))) + suffix
}

func (m *Model) renderPreview(width, height int) string {
	width = max(8, width)
	v, ok := m.selectedVideo()
	lines := []string{panelTitleStyle.Render("PREVIEW")}
	thumbRows := m.thumbRows()
	var thumb []string
	_, thumbWidth, _, _ := m.previewGeometry()
	if n := m.native.shown; ok && n.key.path == m.thumbnailPaths[v.ID] && n.key.width == thumbWidth && n.key.rows == thumbRows {
		thumb = n.lines
	}

	for i := 0; i < thumbRows; i++ {
		line := ""
		if i < len(thumb) {
			line = thumb[i]
		}
		lines = append(lines, line)
	}

	if m.output.Mode == preview.ModeUeberzug && !preview.Available() && thumbRows > 0 {
		lines[1] = metaStyle.Render(truncate("No thumbnails · install ueberzugpp", width))
	}

	if !ok {
		lines = append(lines, "", subtitleStyle.Render("Select a result to see its details."))
	} else {
		lines = append(lines, "")
		if v.IsChannel() {
			lines = append(lines, m.marqueeText(channelTitle(v), width))
			lines = append(lines, metaStyle.Render(truncate(strings.Join(channelFacts(v), " · "), width)))
		} else {
			lines = append(lines, m.marqueeText(displayTitle(v), width))
			lines = append(lines, metaStyle.Render(truncate(channelText(v), width)))
		}

		var stats []string
		// A stream on air is announced by the section below, so only the
		// others show a length here.
		if !v.IsCurrentlyLive() {
			if text, ok := durationPart(v); ok {
				stats = append(stats, text)
			}
		}

		if v.ViewCount > 0 && !v.IsCurrentlyLive() {
			stats = append(stats, v.ViewsText())
		}

		if v.Captions {
			stats = append(stats, "transcript (T)")
		}

		if age := v.AgeText(time.Now()); age != "date n/a" && !v.IsUpcoming() {
			stats = append(stats, age)
		}

		if v.IsShort() {
			stats = append(stats, "⚡ YouTube Short")
		}

		if v.IsPlaylist() {
			stats = playlistFacts(v)
			if len(stats) == 0 {
				stats = []string{"playlist"}
			}
		}

		if !v.IsChannel() {
			lines = append(lines, metaStyle.Render(truncate(strings.Join(stats, " · "), width)))
		}

		if bar := m.previewProgress(v, width); bar != "" && !v.IsPlaylist() {
			lines = append(lines, bar)
		}

		if section, style := m.streamSection(v, width); len(section) > 0 {
			lines = append(lines, "")
			for i, line := range section {
				if i == 0 {
					lines = append(lines, style.Render(truncate(line, width)))
				} else {
					lines = append(lines, metaStyle.Render(truncate(line, width)))
				}
			}
		}

		description := descriptionText(v)
		if description == "" {
			if v.IsChannel() && m.channelDescs[v.ID] == descAsked ||
				!v.IsChannel() && !v.Detailed && !m.detailsFailed[v.ID] {
				description = "Loading details..."
			} else {
				description = "No description"
			}
		}
		lines = append(lines, "", panelTitleStyle.Render("DESCRIPTION"))

		descLines := m.descriptionLines(description, width)
		available := max(0, height-len(lines))
		maxScroll := max(0, len(descLines)-available)
		scroll := min(max(0, m.previewScroll), maxScroll)

		licenseFrom := len(descLines)
		if v.License != "" {
			licenseFrom -= len(wrapDescription("License: "+v.License, width)) // it ends the text
		}

		for i := scroll; i < min(len(descLines), scroll+available); i++ {
			line := truncate(descLines[i], width)
			if i >= licenseFrom {
				lines = append(lines, searchStyle.Render(line))
			} else {
				lines = append(lines, descriptionStyle.Render(highlightLinkMarkers(highlightHashtags(line))))
			}
		}
	}

	if len(lines) > height {
		lines = lines[:height]
	}

	for len(lines) < height {
		lines = append(lines, "")
	}

	return strings.Join(lines, "\n")
}

// footerMargin puts the ends of the footer below the text of the panes, which
// have a border and a space at each side.
const footerMargin = 2

func (m *Model) renderFooter() string {
	width := m.width - 2*footerMargin
	status := m.dressUndo(m.status)
	prefix := ""
	if len(m.playing) > 0 {
		prefix = equalizer(m.spinnerFrame, 3) + " "
		status = "Playing " + plural(len(m.playing), "video")
		if len(m.playing) == 1 {
			for _, title := range m.playing {
				status = "Playing" + noteMark + clean(title)
			}
		}
	}
	showAudio := m.audioPlays()

	if len(m.downloading) > 0 && len(m.playing) == 0 && m.animations != animOff {
		prefix = searchStyle.Render(spinnerFrame(m.now())) + " "
	}

	if m.selecting() {
		showAudio = false
		status = m.visualStatus()
	}

	style := statusStyle
	if phase := m.flashPhase(); phase < 2 {
		style = fadeStyles()[phase+1]
	}

	if m.searchError != "" && len(m.items) == 0 {
		showAudio = false
		status = "Search failed" // the pane has the reason
		style = errorStyle
		prefix = ""
	}

	if question := m.question(); question != "" {
		showAudio = false
		status = question
		style = shortBadgeStyle // yellow in every theme
		prefix = ""
	}

	suffix := ""
	if !m.confirmQuit && m.confirm == nil && len(m.playing) == 0 && !m.selecting() && (m.searchError == "" || len(m.items) > 0) {
		if text, bar, ok := m.downloadStatus(status); ok {
			status, suffix = text, bar
		}
	}

	// Without a message, the left side tells about the selected result, so the
	// bar is never an empty line, and it is useful where the preview is hidden.
	if status == "" && suffix == "" && !m.confirmQuit && m.confirm == nil && !m.selecting() {
		if summary := m.selectionSummary(); summary != "" {
			status, style = summary, metaStyle
		}
	}

	// The right side is the same on every screen: where you are in the list,
	// then what changes the results or runs in the background. When the line is
	// short, the segments with the biggest number go first.
	type segment struct {
		text     string
		priority int
	}

	segments := []segment{{fmt.Sprintf("%d/%d", min(m.selected+1, len(m.items)), len(m.items)), 1}}
	if m.refreshing > 0 {
		segments = append([]segment{{"⟳ refreshing", 2}}, segments...)
	}
	if text := m.newVideosText(); text != "" {
		segments = append([]segment{{"● " + strings.SplitN(text, " ", 2)[0] + " new", 3}}, segments...)
	}
	if len(m.later) > 0 {
		segments = append([]segment{{fmt.Sprintf("★ %d/%d saved", len(m.later), m.cfg.Later.MaxVideos), 5}}, segments...)
	}
	if !m.mouseOn {
		segments = append([]segment{{"mouse off", 4}}, segments...)
	}
	if m.audio.focused {
		segments = append([]segment{{"mpv keys", 1}}, segments...)
	} else if m.audioOnly {
		segments = append([]segment{{"♪ audio", 3}}, segments...)
	}
	if m.quality != "" && m.quality != quality.Best {
		segments = append([]segment{{m.quality, 4}}, segments...)
	}
	if summary := m.filters.Summary(); summary != "" {
		segments = append([]segment{{truncate(strings.ReplaceAll(summary, ", ", " · "), max(10, width/3)), 3}}, segments...)
	}

	// The message keeps at least this much room.
	const minMessage = 24
	join := func() string {
		parts := make([]string, len(segments))
		for i, sg := range segments {
			parts[i] = sg.text
		}

		return strings.Join(parts, " · ")
	}
	for len(segments) > 1 && width-lipgloss.Width(join())-2-lipgloss.Width(prefix)-lipgloss.Width(suffix) < minMessage {
		drop := 0
		for i, sg := range segments {
			if sg.priority >= segments[drop].priority {
				drop = i
			}
		}
		segments = slices.Delete(segments, drop, drop+1)
	}

	right := footerStyle.Render(join())
	leftWidth := max(10, width-lipgloss.Width(right)-2-lipgloss.Width(prefix)-lipgloss.Width(suffix))
	left := prefix + renderStatus(status, style, leftWidth) + suffix
	if showAudio {
		left = m.renderAudio(width - lipgloss.Width(right) - 2)
	}

	margin := strings.Repeat(" ", footerMargin)

	return margin + left + "  " + right
}

// selectionSummary is what the footer says about the selected result when
// there is no message: its title, and after it what is known about it.
func (m *Model) selectionSummary() string {
	v, ok := m.selectedVideo()
	if !ok {
		return ""
	}

	var facts []string
	switch {
	case v.IsChannel():
		facts = channelFacts(v)
	case v.IsPlaylist():
		facts = append([]string{channelText(v)}, playlistFacts(v)...)
	default:
		facts = []string{channelText(v)}
		if text, ok := durationPart(v); ok {
			facts = append(facts, text)
		}
		if v.IsCurrentlyLive() {
			facts = append(facts, "streaming now")
		} else if v.ViewCount > 0 {
			facts = append(facts, v.ViewsText())
		}
		if age := v.AgeText(m.now()); age != "date n/a" {
			facts = append(facts, age)
		}
	}

	title := displayTitle(v)
	if v.IsChannel() {
		title = channelTitle(v)
	}

	return title + noteMark + strings.Join(facts, " · ")
}

// handleFilterKey edits the filter draft. The menu has one column per filter:
// h/l change the column and j/k pick its option. Enter applies the draft and
// searches again.
func (m *Model) handleFilterKey(msg tea.KeyMsg) tea.Cmd {
	columns := len(youtube.Rows)

	switch msg.String() {
	case "l", "right", "tab":
		m.filterCol = (m.filterCol + 1) % columns
	case "h", "left", "shift+tab":
		m.filterCol = (m.filterCol + columns - 1) % columns
	case "j", "down", "ctrl+n", " ":
		m.filterDraft.Set(m.filterCol, m.filterDraft.Get(m.filterCol)+1)
	case "k", "up", "ctrl+p":
		m.filterDraft.Set(m.filterCol, m.filterDraft.Get(m.filterCol)-1)
	case "x":
		m.filterDraft = youtube.Filters{}

	case "enter":
		m.showFilters = false
		m.filters = m.filterDraft
		if m.query == "" {
			m.status = "Filters set" + noteMark + "they apply to your next search"
			return nil
		}

		return m.beginSearch(m.query)

	case "esc", "q", "f":
		m.showFilters = false
		m.showSelectedThumbnail()
	}

	return nil
}

// handleQualityKey moves in the quality menu. Enter picks the level for playing
// and downloading until ytwatch is closed.
func (m *Model) handleQualityKey(msg tea.KeyMsg) {
	n := len(quality.Levels)

	switch msg.String() {
	case "j", "down", "tab", "ctrl+n":
		m.qualityDraft = (m.qualityDraft + 1) % n
	case "k", "up", "shift+tab", "ctrl+p":
		m.qualityDraft = (m.qualityDraft + n - 1) % n

	case "enter":
		m.showQuality = false
		m.quality = quality.Levels[m.qualityDraft]
		m.status = "Quality " + m.quality + noteMark + "only for now, set it under [general] in the config file"
		m.showSelectedThumbnail()

	case "esc", "q", "Q":
		m.showQuality = false
		m.showSelectedThumbnail()
	}
}

// renderQuality draws the quality menu.
func (m *Model) renderQuality() string {
	var b strings.Builder
	b.WriteString(panelTitleStyle.Render("VIDEO QUALITY") + "\n\n")

	for i, level := range quality.Levels {
		label := level
		if level == quality.Best {
			label = "Best for your screen"
		}

		switch {
		case i == m.qualityDraft:
			b.WriteString(selectedTitleStyle.Render("● "+label) + "\n")
		default:
			b.WriteString(helpStyle.Render("○ "+label) + "\n")
		}
	}
	b.WriteString("\n" + metaStyle.Render("Best for your screen: the highest quality that\nyour biggest screen can show, never more.") + "\n")
	b.WriteString("\n" + metaStyle.Render("Applies to playing and downloading.") + "\n\n")
	b.WriteString(helpStyle.Render("[j/k] option · [Enter] choose · [Esc] cancel"))

	box := helpBoxStyle.Render(b.String())

	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

// filterColumnWidth is the width of one column of the filter menu.
const filterColumnWidth = 18

// renderFilters draws the filter menu as one column per filter, like the
// filter menu of youtube.com. The chosen option of each column is marked.
func (m *Model) renderFilters() string {
	height := 0
	for _, def := range youtube.Rows {
		height = max(height, len(def.Options))
	}

	columns := make([]string, len(youtube.Rows))
	for col, def := range youtube.Rows {
		focused := col == m.filterCol
		head, rule := helpStyle, helpStyle
		if focused {
			head, rule = panelTitleStyle, searchStyle
		}

		lines := []string{
			head.Render(strings.ToUpper(def.Name)),
			rule.Render(strings.Repeat("─", filterColumnWidth-3)),
		}

		for i := 0; i < height; i++ {
			switch {
			case i >= len(def.Options):
				lines = append(lines, "")
			case i == m.filterDraft.Get(col) && focused:
				lines = append(lines, selectedTitleStyle.Render("● "+def.Options[i]))
			case i == m.filterDraft.Get(col):
				lines = append(lines, "● "+def.Options[i])
			default:
				lines = append(lines, helpStyle.Render("○ "+def.Options[i]))
			}
		}
		columns[col] = lipgloss.NewStyle().Width(filterColumnWidth).Render(strings.Join(lines, "\n"))
	}

	var b strings.Builder
	b.WriteString(panelTitleStyle.Render("SEARCH FILTERS") + "\n\n")
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, columns...) + "\n\n")

	// The help is always one line, so the box keeps its size between columns.
	help := youtube.Rows[m.filterCol].Help
	switch {
	case m.filterCol == youtube.RowDate && m.filterDraft.Type == youtube.TypeChannels,
		m.filterCol == youtube.RowDuration && m.filterDraft.DurationIgnored():
		help = "Channels have no length or date, so this is ignored."
	case m.filterCol == youtube.RowDate && m.filterDraft.DateIgnored():
		help = "YouTube has no date filter for Shorts, so it is ignored."
	case m.filterCol == youtube.RowLicense && m.filterDraft.LicenseIgnored():
		help = "Only videos have a license, so this is ignored."
	}

	b.WriteString(metaStyle.Render(truncate(help, filterColumnWidth*len(columns))) + "\n")
	b.WriteString(helpStyle.Render("[j/k] option · [h/l] column · [Enter] search · [x] reset · [Esc] cancel"))

	box := helpBoxStyle.Render(b.String())

	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

// helpRow is a line of the help: the keys, what they do, and how important the
// line is, 1 being the most. Only the main key for each action is listed: the
// other ways that exist (w/b, PageUp and so on) are left out on purpose.
type helpRow struct {
	group, keys, text string
	priority          int
}

// helpRows are the keys of the help, in the order of the screen. The groups
// follow the key hints under the search line: moving, playing, finding, and the
// lists you keep.
func helpRows() []helpRow {
	return []helpRow{
		{"MOVE", "j k", "Move through the results", 1},
		{"MOVE", "h l", "Switch between the panes", 3},
		{"MOVE", "← → =", "Resize the panes / reset", 4},
		{"MOVE", "Tab", "Switch the tabs of a channel", 4},
		{"PLAY", "Enter", "Play / open / play a list", 1},
		{"PLAY", "s", "Play from the start", 3},
		{"PLAY", "d  D", "Download / downloads panel", 2},
		{"PLAY", "a  Q", "Audio only / quality", 4},
		{"PLAY", "p  Esc", "Audio: mpv keys / back", 4},
		{"PLAY", "u", "Undo a play, pause a download", 5},
		{"PLAY", "B", "Browse a playlist", 3},
		{"PLAY", "C", "Read the comments", 3},
		{"PLAY", "o  y", "Open / copy a link (3o)", 4},
		{"FIND", "i", "Edit the search", 1},
		{"FIND", "/", "Find in the results", 2},
		{"FIND", "f", "Search filters", 3},
		{"FIND", "r", "Repeat the search", 5},
		{"KEEP", "w", "Save for later / remove", 2},
		{"KEEP", "T  Y", "Save / copy the transcript", 3},
		{"KEEP", "S", "Follow a channel / unfollow", 2},
		{"KEEP", "x", "Hide Shorts of a channel", 3},
		{"KEEP", "c", "Open the channel of a video", 2},
		{"KEEP", "V  Space", "Select a range / mark one", 3},
		{"KEEP", "gh", "History", 3},
		{"KEEP", "gl", "Watch later list", 3},
		{"KEEP", "X", "Empty Watch later (in the list)", 4},
		{"KEEP", "gf", "Followed channels", 3},
		{"KEEP", "R  A", "Refresh feeds / mark all seen", 4},
		{"OTHER", "t", "Next color theme", 5},
		{"OTHER", "m", "Mouse on/off (to copy text)", 4},
		{"OTHER", "Esc", "Back (quits on the main page)", 1},
		{"OTHER", "q  ?", "Quit / close this help", 1},
	}
}

// helpKeyWidth is the width of the column of keys in the help.
const helpKeyWidth = 10

// helpColumn draws the rows of the help that are in rows, width wide, under a
// heading for each group.
func helpColumn(rows []helpRow, width int, headings bool) []string {
	var lines []string
	group := ""
	for _, row := range rows {
		if headings && row.group != group {
			if group != "" {
				lines = append(lines, "")
			}
			group = row.group
			lines = append(lines, panelTitleStyle.Render(group))
		}

		lines = append(lines, "  "+searchStyle.Render(padToWidth(row.keys, helpKeyWidth))+
			helpStyle.Render(truncate(row.text, max(8, width-helpKeyWidth-2))))
	}

	return lines
}

func (m *Model) renderHelp() string {
	all := helpRows()
	note := "Vim motions work too: gg G 5j Ctrl+d"

	// Two columns when the terminal is wide, one when it is not.
	columns := 1
	if m.width >= 104 {
		columns = 2
	}
	boxWidth := min(columns*46+8, m.width-4)
	inner := boxWidth - 4 // the padding at the sides
	columnWidth := inner
	if columns == 2 {
		columnWidth = (inner - 4) / 2
	}

	build := func(rows []helpRow, withNote, titleGap bool, pad int, headings bool) string {
		var left, right []string
		if columns == 1 {
			left = helpColumn(rows, columnWidth, headings)
		} else {
			// The groups are split where the left column is about half.
			split, tallest := len(rows), len(helpColumn(rows, columnWidth, headings))
			for i := 1; i < len(rows); i++ {
				if rows[i].group == rows[i-1].group {
					continue
				}
				first, second := len(helpColumn(rows[:i], columnWidth, headings)), len(helpColumn(rows[i:], columnWidth, headings))
				if height := max(first, second); height < tallest {
					split, tallest = i, height
				}
			}
			left, right = helpColumn(rows[:split], columnWidth, headings), helpColumn(rows[split:], columnWidth, headings)
		}

		var b strings.Builder
		b.WriteString(panelTitleStyle.Render("KEYS") + "\n")
		if titleGap {
			b.WriteString("\n")
		}

		body := strings.Join(left, "\n")
		if columns == 2 {
			body = lipgloss.JoinHorizontal(lipgloss.Top,
				lipgloss.NewStyle().Width(columnWidth+4).Render(strings.Join(left, "\n")),
				strings.Join(right, "\n"))
		}
		b.WriteString(body)

		if withNote {
			b.WriteString("\n\n" + helpStyle.Render("  "+note))
		}

		return helpBoxStyle.Padding(pad, 2).Width(boxWidth).Render(b.String())
	}

	// The roomiest layout that fits the height is used. When none does, the
	// least important line goes, and the layouts are tried again. The note is
	// kept as long as the terminal is tall enough and at least 10 lines are left;
	// after that it is the note that goes.
	layouts := []struct {
		titleGap bool
		pad      int
		headings bool
	}{{true, 1, true}, {true, 0, true}, {false, 0, true}, {false, 0, false}}

	var box string
	for _, withNote := range []bool{m.height >= 20, false} {
		rows := slices.Clone(all)
		for len(rows) >= 4 && (!withNote || len(rows) >= 10) {
			for _, layout := range layouts {
				box = build(rows, withNote, layout.titleGap, layout.pad, layout.headings)
				if lipgloss.Height(box) <= m.height {
					return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
				}
			}

			drop := 0
			for i, row := range rows {
				if row.priority >= rows[drop].priority {
					drop = i
				}
			}
			rows = slices.Delete(rows, drop, drop+1)
		}
	}

	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

// badgeInfo is the badge of a result by what it is. The mark of new videos is
// not part of it: newBadge has its own colour, so it does not blend with the
// badge of a Short or a replay next to it.
func badgeInfo(v media.Video) (string, lipgloss.Style) {
	if v.FeedCard {
		return "RSS", rssStyle
	}

	return feedBadge(v)
}

// newBadge is the mark of what the user has not seen: "NEW" on a video and
// "3 NEW" on a followed channel. It is empty when there is nothing new.
func newBadge(v media.Video) string {
	switch {
	case v.FeedNew <= 0:
		return ""
	case v.FeedCard:
		return fmt.Sprintf("%d NEW", v.FeedNew)
	}

	return "NEW"
}

// feedBadge is the badge of a result by what it is.
func feedBadge(v media.Video) (string, lipgloss.Style) {
	switch v.Kind() {
	case media.KindLive:
		return "LIVE", liveBadgeStyle
	case media.KindUpcoming:
		return "⏳ UPCOMING", upcomingBadgeStyle
	case media.KindPastLive:
		return "📼 LIVE REPLAY", pastLiveBadgeStyle
	case media.KindShort:
		return "⚡ SHORT", shortBadgeStyle
	case media.KindPlaylist:
		return playlistLabelOf(v), playlistBadgeStyle
	case media.KindChannel:
		return "CHANNEL", playlistBadgeStyle
	default:
		return "", metaStyle
	}
}

var linkMarker = regexp.MustCompile(`\[\d+\] https?://`)

// highlightLinkMarkers colours the "[n]" in front of each numbered link.
func highlightLinkMarkers(line string) string {
	return linkMarker.ReplaceAllStringFunc(line, func(found string) string {
		end := strings.IndexByte(found, ']') + 1
		return keyStyle.Render(found[:end]) + found[end:]
	})
}

// hashtag is a # and a word with a letter in it, as YouTube reads one: "#1" is
// not a hashtag. It starts a line or follows a space, so the # of a link
// address is not one.
var hashtag = regexp.MustCompile(`(^|\s)(#[\p{L}\p{N}_]*\p{L}[\p{L}\p{N}_]*)`)

// highlightHashtags colours the hashtags of a line of a description.
func highlightHashtags(line string) string {
	return hashtag.ReplaceAllStringFunc(line, func(found string) string {
		at := strings.IndexByte(found, '#')
		return found[:at] + hashtagStyle.Render(found[at:])
	})
}

var bareMarker = regexp.MustCompile(`^\[\d+\]$`)

// joinLinkMarkers keeps a "[n]" marker and the link after it as one word, so
// a line never breaks between them.
func joinLinkMarkers(words []string) []string {
	out := make([]string, 0, len(words))
	for i := 0; i < len(words); i++ {
		if bareMarker.MatchString(words[i]) && i+1 < len(words) && strings.HasPrefix(words[i+1], "http") {
			out = append(out, words[i]+" "+words[i+1])
			i++

			continue
		}

		out = append(out, words[i])
	}

	return out
}

// descriptionText is the description of v, and its license at the end when it
// is not the standard one, as youtube.com shows it.
func descriptionText(v media.Video) string {
	text := strings.TrimSpace(v.Description)
	if v.License == "" {
		return text
	}
	if text != "" {
		text += "\n\n"
	}

	return text + "License: " + v.License
}

// wrappedText is the description that was wrapped last.
type wrappedText struct {
	text  string
	width int
	lines []string
}

// descriptionLines is the description with its links numbered, wrapped to
// width. The last one is kept, because every frame draws the same one. The
// lines must not be changed.
func (m *Model) descriptionLines(text string, width int) []string {
	if m.wrapped.lines == nil || m.wrapped.width != width || m.wrapped.text != text {
		annotated, _ := links.Annotate(text)
		m.wrapped = wrappedText{text: text, width: width, lines: wrapDescription(annotated, width)}
	}

	return m.wrapped.lines
}

// wrapDescription wraps a description to width, keeping the line breaks and
// blank lines the author wrote, like YouTube does. Several blank lines in a
// row show as one, and blank lines at the start and end are dropped.
func wrapDescription(text string, width int) []string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)

	var lines []string
	for _, line := range strings.Split(text, "\n") {
		wrapped := wrapLines(line, width, 1000)
		if len(wrapped) == 0 {
			if len(lines) > 0 && lines[len(lines)-1] != "" {
				lines = append(lines, "")
			}

			continue
		}

		lines = append(lines, wrapped...)
	}

	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	return lines
}

func wrapLines(s string, width, maxLines int) []string {
	if width < 1 || maxLines < 1 {
		return nil
	}

	words := joinLinkMarkers(strings.Fields(sanitize(strings.NewReplacer("\r", " ", "\n", " ").Replace(s))))
	if len(words) == 0 {
		return nil
	}

	var lines []string
	current := ""

	for _, word := range words {
		candidate := word
		if current != "" {
			candidate = current + " " + word
		}

		if lipgloss.Width(candidate) <= width {
			current = candidate
			continue
		}

		if current != "" {
			lines = append(lines, current)
		}

		current = truncate(word, width)
		if len(lines) >= maxLines {
			break
		}
	}

	if len(lines) < maxLines && current != "" {
		lines = append(lines, current)
	}

	if len(lines) == maxLines && len(lines) > 0 && len(words) > 0 {
		joined := strings.Join(lines, " ")
		if len(strings.Fields(joined)) < len(words) {
			lines[len(lines)-1] = truncate(lines[len(lines)-1], max(1, width-1)) + "~"
		}
	}

	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}

	return lines
}

// sanitize removes characters whose terminal width is unreliable (emoji,
// joiners, variation selectors, combining marks such as the vowel signs of
// Bengali or Hindi) or that would break the layout (control characters). Such
// characters make borders drift while scrolling.
func clean(s string) string { return sanitize(s) }

// displayTitle is the title of v as the lists show it. A title can be empty once
// what the terminal cannot draw is removed, such as one made of emoji only, and
// an empty line looks like a gap in the list.
func displayTitle(v media.Video) string {
	title := clean(v.Title)
	invisible := func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) }
	if strings.TrimFunc(title, invisible) != "" {
		return title
	}

	switch {
	case v.IsShort():
		return "Untitled Short"
	case v.IsPlaylist():
		return "Untitled playlist"
	case v.IsChannel():
		return "Untitled channel"
	}

	return "Untitled video"
}

// channelText is the name of the channel of v, with its mark when it has one.
func channelText(v media.Video) string {
	name := clean(v.ChannelName())
	if badge := v.ChannelBadge(); badge != "" {
		name += " " + badge
	}

	return name
}

// durationPart is the length of v for a row or the preview. A result whose
// details have not arrived yet has no length to show, which is not the same as
// a result with an unknown length.
func durationPart(v media.Video) (string, bool) {
	if v.DurationKnown() || v.Detailed {
		return v.DurationText(), true
	}
	return "", false
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			return -1
		case r == 0x2764:
			return '♥' // the red heart is a text symbol that terminals draw with 1 or 2 cells
		case isWideEmoji(r):
			return r
		case r == 0x200d || (r >= 0xfe00 && r <= 0xfe0f) || (r >= 0x2190 && r <= 0x2bff) || r >= 0x1f000:
			return -1
		case unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || unicode.Is(unicode.Me, r):
			// lipgloss and terminals count these differently. The enclosing
			// keycap (U+20E3) is one: 1️⃣ is a digit, an invisible selector and
			// the keycap, and the terminal draws the keycap over a cell of its
			// own while the width library counts it as nothing. What is left
			// is the plain digit.
			return -1
		case widthIsUnsafe(r):
			return -1
		}

		return r
	}, s)
}

func truncate(s string, width int) string {
	if width < 1 {
		return ""
	}

	if lipgloss.Width(s) <= width {
		return s
	}

	if width == 1 {
		return "~"
	}

	runes := []rune(s)
	for len(runes) > 0 && lipgloss.Width(string(runes))+1 > width {
		runes = runes[:len(runes)-1]
	}

	return string(runes) + "~"
}

func padToWidth(s string, width int) string {
	if width <= lipgloss.Width(s) {
		return s
	}
	return s + strings.Repeat(" ", width-lipgloss.Width(s))
}

var _ tea.Model = (*Model)(nil)

// renderInput draws the input line with a block cursor, scrolled sideways so
// that the cursor stays inside width columns. The text is made safe to print
// in parts, so characters that are removed do not move the cursor.
func renderInput(text string, cursor, width int) string {
	before, under, after := inputParts(text, cursor)
	for len(before) > 0 && lipgloss.Width(string(before))+1 > width {
		before = before[1:]
	}

	room := width - lipgloss.Width(string(before)) - 1
	for len(after) > 0 && lipgloss.Width(string(after)) > room {
		after = after[:len(after)-1]
	}

	cell := " "
	if len(under) > 0 {
		cell = string(under)
	}

	return string(before) + lipgloss.NewStyle().Reverse(true).Render(cell) + string(after)
}

// inputParts splits the input at the cursor into the text before it, the
// character under it and the text after it. Each part is made safe to print
// on its own, so characters that are removed do not move the cursor.
func inputParts(text string, cursor int) (before, under, after []rune) {
	all := []rune(text)
	cursor = min(max(cursor, 0), len(all))
	before = []rune(sanitize(string(all[:cursor])))
	if cursor < len(all) {
		under = []rune(sanitize(string(all[cursor])))
		after = []rune(sanitize(string(all[cursor+1:])))
	}

	return before, under, after
}

// renderStatus draws a status message in style, followed by its note (the text
// after noteMark) dimmed, and pads the result to width.
func renderStatus(status string, style lipgloss.Style, width int) string {
	message, note, hasNote := strings.Cut(status, noteMark)
	// More notes, such as the undo hint after a title, are joined by dots.
	note = strings.ReplaceAll(note, noteMark, " · ")
	message = truncate(message, width)
	used := lipgloss.Width(message)
	out := style.Render(message)

	if hasNote && note != "" {
		if room := width - used - 3; room > 0 {
			note = " · " + truncate(note, room)
			out += metaStyle.Render(note)
			used += lipgloss.Width(note)
		}
	}

	return out + strings.Repeat(" ", max(0, width-used))
}

// downloadPrefixes start the messages that the download line may replace.
var downloadPrefixes = []string{"Downloading", "Pausing", "Already downloading", "Download paused", "Saved"}

// downloadStatus is the left side of the status bar while downloads run or wait
// paused: the title, and the percent with a bar as the suffix. It does not
// replace another message, or the undo hint.
func (m *Model) downloadStatus(status string) (text, suffix string, ok bool) {
	if len(m.downloading) == 0 {
		if len(m.unfinished) == 0 || status != "" {
			return "", "", false
		}

		noun := "downloads"
		if len(m.unfinished) == 1 {
			noun = "download"
		}

		return fmt.Sprintf("Paused %d %s%sD, then p to resume", len(m.unfinished), noun, noteMark), "", true
	}

	if status != "" && (strings.Contains(status, undoNote) || !hasAnyPrefix(status, downloadPrefixes)) {
		return "", "", false
	}

	title, percent := "", int32(0)
	for _, e := range m.unfinished {
		if p, running := m.dlProgress[e.ID]; running {
			title, percent = e.Title, max(p.Load(), 0)
			break
		}
	}

	text = "Downloading"
	if m.dlTotal > 1 {
		text += fmt.Sprintf(" %d of %d", min(m.dlDone+1, m.dlTotal), m.dlTotal)
	}

	return text + noteMark + clean(title), fmt.Sprintf("  %d%%  ", percent) + progressBar(float64(percent)/100, 8), true
}

func hasAnyPrefix(s string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(s, p) })
}
