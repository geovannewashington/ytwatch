package youtube

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/geovannewashington/ytwatch/internal/locale"
	"github.com/geovannewashington/ytwatch/internal/media"
)

const (
	EventResult     = "result"
	EventDetails    = "details"
	EventSearchDone = "search-done"
	EventDetailsEnd = "details-done"

	// ResultLimit is how many results a search shows, whatever the filters and
	// [search] hide leave out. The sources together return more; the list keeps
	// the best ranked ones.
	ResultLimit = 50

	videoResultCount = ResultLimit
	liveResultCount  = 20
	playlistCount    = 10
	shortResultCount = 6

	// A filtered search is one query on the results page.
	filteredResultCount   = ResultLimit
	filteredPlaylistCount = ResultLimit
	filteredChannelCount  = ResultLimit
)

type Event struct {
	Kind  string
	Video media.Video
	Count int
	Err   error
	// Rank orders results: a lower rank is shown higher. Queries finish in any
	// order, so the interface places each result by its rank instead of by
	// arrival, which keeps YouTube's own ordering.
	Rank int
	// Hidden is set on EventSearchDone of the last page of a playlist: how many
	// of its videos are unavailable, and so not listed.
	Hidden int
	// More is set on EventSearchDone of a page of a playlist or a channel tab
	// that was full: the next page may have more entries.
	More bool
}

// ranking turns the position of a result in its query into a Event.Rank:
// base + position*step. Queries use different bases so their results mix the
// way a reader expects: the main query first, a playlist every few results,
// and extra live streams after them.
type ranking struct {
	base, step int
	// onlyLive keeps only streams that are on air or upcoming. The query that
	// looks for live streams returns unrelated videos otherwise.
	onlyLive bool
	// channels lets the channels of the query show among its results, at the
	// place YouTube lists them.
	channels bool
}

func (r ranking) at(position int) int { return r.base + position*r.step }

// The main query's results are 10 apart (0, 10, 20 ...), so a playlist lands
// after the 8th result, then after every 4th. The other sources use ranks
// that end in a different digit, so two results never have the same rank and
// the order does not depend on which query finishes first.
var (
	mainRanking = ranking{base: 0, step: 10}
	// mixedRanking is the main query of a search that is not filtered.
	mixedRanking    = ranking{base: 0, step: 10, channels: true}
	playlistRanking = ranking{base: 86, step: 40}
	liveRanking     = ranking{base: 365, step: 10, onlyLive: true}
	// channelLiveRanking is for the streams on the Streams tab of the matched
	// channel. They are boosted, so it only orders them among themselves.
	channelLiveRanking = ranking{base: 3, step: 10, onlyLive: true}
)

var (
	errNoVideos       = errors.New("no videos found in this playlist")
	errBrowseTimedOut = errors.New("loading timed out; showing the videos found so far")
)

// fetchCount is how many results the main query asks for. Streams and
// recordings that are hidden are dropped from it, so it asks for half as many
// again, to still have ResultLimit results to show.
func fetchCount(count int, hidden map[media.Kind]bool) int {
	if hidden[media.KindLive] || hidden[media.KindUpcoming] || hidden[media.KindPastLive] {
		return count * 3 / 2
	}
	return count
}

// hiddenKinds is the set of kinds a search leaves out: those in [search] hide,
// except the kinds that the filter asks for, so a Shorts search still finds
// Shorts when they are hidden. The Videos filter also leaves out streams: on
// YouTube it includes the ones on air, but the Live filter is for those.
func hiddenKinds(hide []media.Kind, f Filters) map[media.Kind]bool {
	if len(hide) == 0 && f.Type != TypeVideos {
		return nil
	}
	hidden := map[media.Kind]bool{}
	for _, kind := range hide {
		hidden[kind] = true
	}
	switch f.Type {
	case TypeVideos:
		hidden[media.KindLive] = true
		hidden[media.KindUpcoming] = true
	case TypeShorts:
		delete(hidden, media.KindShort)
	case TypeLive:
		delete(hidden, media.KindLive)
		delete(hidden, media.KindUpcoming)
	case TypePlaylists:
		delete(hidden, media.KindPlaylist)
	}
	return hidden
}

// channelStreamBoost moves the streams that are on air now from the channel the
// user searched for above every other result. It keeps the order within the
// group, and ranks of different sources still never tie.
const channelStreamBoost = 1_000_000

// boostedRank moves a rank into the group of the streams of the channel the
// user searched for, and puts the ones with more viewers first. The viewers
// count 100 each, so they win over the position (10 per place) and the last
// digit of the rank, which keeps the ranks of the sources apart, is kept.
func boostedRank(rank int, viewers int64) int {
	return rank - channelStreamBoost - int(min(max(viewers, 0), 100_000_000))*100
}

// channelLookahead is how many results the main query reads before it gives up
// on finding a channel among them.
const channelLookahead = 5

// topChannel is the channel that YouTube matched to the query, found by the
// main query. The live query waits for it, because a stream is promoted only
// when it belongs to that channel.
type topChannel struct {
	once  sync.Once
	ready chan struct{}
	id    string // written once before ready is closed
	name  string // the channel name, written with id
	// held are the streams of the channel that the main query and the live page
	// listed. They are not emitted there but by runChannelStreams, which reads
	// their viewers.
	mu        sync.Mutex
	held      []media.Video
	listing   atomic.Int32  // the queries that may still hold a stream
	allListed chan struct{} // closed when they have all ended
	query     string        // the search text, folded by foldName
	pending   atomic.Int32
}

// newTopChannel makes a topChannel that is settled by the first channel found
// or, when none is, after sources calls of finish.
func newTopChannel(query string, sources int) *topChannel {
	c := &topChannel{ready: make(chan struct{}), allListed: make(chan struct{}), query: foldName(query)}
	c.pending.Store(int32(sources))
	c.listing.Store(2)
	return c
}

// finish says that one source has given up looking for the channel.
func (c *topChannel) finish() {
	if c.pending.Add(-1) <= 0 {
		c.settle("", "")
	}
}

// matches reports whether a stream belongs to the channel the user searched
// for. With a channel ID that is exact. Without one (YouTube does not always
// return the channel among the results) the channel name is compared with the
// query instead: typing the name of a channel is the usual way to look for it.
func (c *topChannel) matches(v media.Video, id string) bool {
	if id != "" {
		return v.ChannelID == id
	}
	name := foldName(v.Channel)
	return len([]rune(name)) >= minChannelNameLength && strings.Contains(c.query, name)
}

// minChannelNameLength keeps very short channel names, which are common words
// inside other queries, from matching by name.
const minChannelNameLength = 4

// foldName lowercases s, removes accents and keeps only letters and digits, so
// "CazéTV" and "cazetv" compare equal. A transformer keeps state while it runs
// and is not safe to share, and the searches run in several goroutines, so
// every call makes its own.
func foldName(s string) string {
	folder := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	plain, _, err := transform.String(folder, s)
	if err != nil {
		plain = s
	}
	var b strings.Builder
	for _, r := range strings.ToLower(plain) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// hold keeps a stream of the channel for runChannelStreams.
func (c *topChannel) hold(v media.Video) {
	c.mu.Lock()
	c.held = append(c.held, v)
	c.mu.Unlock()
}

// heldStreams are the streams that were held, once the main query and the live
// page have ended.
func (c *topChannel) heldStreams(ctx context.Context) []media.Video {
	select {
	case <-c.allListed:
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.held)
}

// listed says that the main query or the live page has ended, with or without
// streams held. The channel may be nil.
func (c *topChannel) listed() {
	if c != nil && c.listing.Add(-1) == 0 {
		close(c.allListed)
	}
}

// settle fixes the channel ID and name, or "" for no channel. Only the first
// call counts.
func (c *topChannel) settle(id, name string) {
	c.once.Do(func() {
		c.id, c.name = id, name
		close(c.ready)
	})
}

// wait blocks until the channel is known or the search ends.
func (c *topChannel) wait(ctx context.Context) string {
	select {
	case <-c.ready:
		return c.id
	case <-ctx.Done():
		return ""
	}
}

type queryResult struct {
	rows int
	// listed is how many entries yt-dlp listed, whatever was left out of rows.
	// A page is full when listed reaches its size.
	listed int
	// total is the size of the playlist that was listed, with its unavailable
	// videos, as the entries say it. It is 0 when they do not.
	total int
	// hidden is how many unavailable videos of a playlist are left out.
	hidden int
	err    error
}

// Search runs a normal relevance search alongside a live-oriented search and a
// playlist search. With filters it runs one query on the results page instead,
// because only that page supports them. All of them stream flat results
// immediately. The search itself does no detail lookups, which are the main
// CPU cost; the interface asks for the details of the rows near the selection
// with FetchDetailsBatch.
func Search(
	ctx context.Context,
	query string,
	filters Filters,
	hide []media.Kind,
	loc locale.Locale,
	emit func(Event),
) {
	SearchPage(ctx, query, filters, hide, loc, 1, emit)
}

// SearchPage is Search for one page of the results, counted from 1: each source
// lists the entries after those of the pages before it, and the ranks continue,
// so a later page mixes in after an earlier one. The Shorts page has no pages,
// so Shorts come with the first page only.
func SearchPage(
	ctx context.Context,
	query string,
	filters Filters,
	hide []media.Kind,
	loc locale.Locale,
	page int,
	emit func(Event),
) {
	page = max(page, 1)
	// window is the entries of one source on this page: its start and end,
	// counted from 1, for a page of n of them.
	window := func(n int) (start, end int) { return (page-1)*n + 1, page * n }
	// primary is how many entries the first source asks for, and primaryRows
	// how many it got. A full page may have a next one.
	primary, primaryRows := 0, 0

	hidden := hiddenKinds(hide, filters)
	query = strings.TrimSpace(query)

	if query == "" {
		emit(Event{Kind: EventSearchDone, Err: errors.New("enter a search query")})
		emit(Event{Kind: EventDetailsEnd})
		return
	}

	searchCtx, cancelSearch := context.WithTimeout(ctx, 25*time.Second)
	defer cancelSearch()

	var seen sync.Map
	var uniqueCount atomic.Int64
	var searchWG sync.WaitGroup

	// The live page has nothing to show when live and upcoming are hidden.
	skipLive := hidden[media.KindLive] && hidden[media.KindUpcoming]

	// The main query, the live page and the channel lookup can each return the
	// matched channel. The lookup only runs when the live page does.
	sources := 3
	if skipLive {
		sources = 1
	}
	var channel *topChannel // only the first page boosts the stream of the channel
	if page == 1 {
		channel = newTopChannel(query, sources)
	}

	var queries []func() queryResult
	if filters.Active() {
		if filters.Type == TypeShorts {
			queries = append(queries, func() queryResult {
				if page > 1 {
					return queryResult{} // one results page, no more
				}
				return runShortsQuery(
					searchCtx,
					query,
					filters,
					loc,
					0,
					func(position int, _ string) int { return mainRanking.at(position) },
					&seen,
					&uniqueCount,
					emit,
				)
			})
		} else if filters.Type == TypePlaylists {
			start, end := window(filteredPlaylistCount)
			primary = filteredPlaylistCount
			queries = append(queries, func() queryResult {
				source := resultsURL(query, filters)

				return runEntryQueryFrom(
					searchCtx,
					source,
					start,
					end,
					loc,
					mainRanking,
					media.Video.IsPlaylist,
					&seen,
					&uniqueCount,
					withPageBadges(searchCtx, source, start, loc, parseLockupBadges, emit),
				)
			})
		} else if filters.Type == TypeChannels {
			start, end := window(filteredChannelCount)
			primary = filteredChannelCount
			queries = append(queries, func() queryResult {
				source := resultsURL(query, filters)

				return runEntryQueryFrom(
					searchCtx,
					source,
					start,
					end,
					loc,
					mainRanking,
					media.Video.IsChannel,
					&seen,
					&uniqueCount,
					withPageBadges(searchCtx, source, start, loc, parseChannelBadges, emit),
				)
			})
		} else {
			primary = fetchCount(filteredResultCount, hidden)
			start, end := window(primary)
			queries = append(queries, func() queryResult {
				return runQueryFrom(
					searchCtx,
					resultsURL(query, filters),
					start,
					end,
					loc,
					mainRanking,
					nil,
					hidden,
					&seen,
					&uniqueCount,
					emit,
				)
			})
		}
	} else {
		primary = fetchCount(videoResultCount, hidden)
		mainStart, mainEnd := window(primary)
		if page == 1 {
			mainStart, mainEnd = 0, 0 // the search spec carries the count
		}
		resultsPage := startPage(searchCtx, resultsURL(query, Filters{}), loc)
		queries = append(queries, func() queryResult {
			defer channel.listed()

			return runQueryFrom(
				searchCtx,
				fmt.Sprintf("ytsearch%d:%s", page*primary, query),
				mainStart,
				mainEnd,
				loc,
				mixedRanking,
				channel,
				hidden,
				&seen,
				&uniqueCount,
				withLateBadges(resultsPage, emit),
			)
		})
		if !skipLive {
			liveStart, liveEnd := window(liveResultCount)
			queries = append(queries, func() queryResult {
				defer channel.listed()
				// The results page filtered to live streams, in YouTube's own
				// order. The normal search misses streams that YouTube shows
				// in a "live now" card, and has no viewer-based order.
				return runQueryFrom(
					searchCtx,
					resultsURL(query, Filters{Type: TypeLive}),
					liveStart,
					liveEnd,
					loc,
					liveRanking,
					channel,
					hidden,
					&seen,
					&uniqueCount,
					emit,
				)
			})
		}
		if !skipLive && channel != nil {
			queries = append(queries, func() queryResult {
				return runChannelStreams(searchCtx, query, resultsPage, loc, channel, &seen, &uniqueCount, emit)
			})
		}
		// Hidden kinds are not even requested.
		if !hidden[media.KindPlaylist] {
			playlistStart, playlistEnd := window(playlistCount)
			queries = append(queries, func() queryResult {
				source := playlistSearchURL(query)

				return runEntryQueryFrom(
					searchCtx,
					source,
					playlistStart,
					playlistEnd,
					loc,
					playlistRanking,
					media.Video.IsPlaylist,
					&seen,
					&uniqueCount,
					withPageBadges(searchCtx, source, playlistStart, loc, parseLockupBadges, emit),
				)
			})
		}
		if !hidden[media.KindShort] {
			queries = append(queries, func() queryResult {
				if page > 1 {
					return queryResult{} // one results page, no more
				}
				// yt-dlp's search never returns Shorts, so they come from the
				// Shorts results page.
				return runShortsQuery(
					searchCtx,
					query,
					Filters{Type: TypeShorts},
					loc,
					shortResultCount,
					shortRanking(query),
					&seen,
					&uniqueCount,
					emit,
				)
			})
		}
	}

	// The first query is the main one. The results below come in the order the
	// queries finish, so it tells how many entries it got itself.
	if primary > 0 && len(queries) > 0 {
		main := queries[0]
		queries[0] = func() queryResult {
			result := main()
			primaryRows = result.listed // read after searchWG.Wait

			return result
		}
	}

	queryResults := make(chan queryResult, len(queries))
	for _, run := range queries {
		searchWG.Add(1)
		go func() {
			defer searchWG.Done()
			queryResults <- run()
		}()
	}

	searchWG.Wait()

	results := make([]queryResult, len(queries))
	for i := range results {
		results[i] = <-queryResults
	}

	var searchErr error
	if uniqueCount.Load() == 0 {
		var messages []string
		for _, result := range results {
			if result.err != nil {
				messages = append(messages, result.err.Error())
			}
		}
		// No rows and no failed query is an empty result, not an error. The
		// interface explains it, including which filters are on.
		if len(messages) > 0 {
			searchErr = errors.New(strings.Join(messages, "; "))
		}
	} else if searchCtx.Err() != nil && ctx.Err() == nil {
		// Partial results are useful even if a slow search times out.
		searchErr = fmt.Errorf("search timed out; showing partial results")
	}
	emit(Event{
		Kind:  EventSearchDone,
		Count: int(uniqueCount.Load()),
		Err:   searchErr,
		More:  primary > 0 && primaryRows >= primary,
	})

	// The search does not look up details; the interface asks for those of the
	// rows near the selection (see FetchDetailsBatch).
	emit(Event{Kind: EventDetailsEnd, Count: int(uniqueCount.Load())})
}

// maxMixedChannels is how many channels a search that is not filtered shows
// among its results, as YouTube shows one or two near the top.
const maxMixedChannels = 2

// runQueryFrom runs one yt-dlp search and streams its results. source is a
// "ytsearchN:query" spec or a results-page URL. It reads the entries listStart
// to listEnd, both counted from 1; a listStart of 0 starts at the first one.
// Ranks continue from the entries before listStart, so a later page sorts after
// an earlier one.
func runQueryFrom(
	ctx context.Context,
	source string,
	listStart, listEnd int,
	loc locale.Locale,
	order ranking,
	channel *topChannel,
	hidden map[media.Kind]bool,
	seen *sync.Map,
	uniqueCount *atomic.Int64,
	emit func(Event),
) queryResult {
	offset := max(listStart-1, 0)
	// A query that is done looking for the channel tells so, once; the
	// channel is "none" only when all of them are done.
	channelChecked := false
	checkedChannel := func() {
		if channel != nil && !channelChecked {
			channelChecked = true
			channel.finish()
		}
	}
	defer checkedChannel()

	args := []string{
		"--flat-playlist", "--dump-json", "--no-warnings", "--ignore-errors",
		"--skip-download", "--socket-timeout", "7",
		"--extractor-retries", "1", "--retries", "1",
		"--extractor-args", "youtubetab:approximate_date",
	}
	if strings.Contains(source, "/playlist?list=") {
		// Like YouTube, leave out the videos that were removed or made private.
		args = append(args, "--compat-options", "no-youtube-unavailable-videos")
	}
	if listStart > 1 {
		args = append(args, "--playlist-start", strconv.Itoa(listStart))
	}
	if listEnd > 0 {
		args = append(args, "--playlist-end", strconv.Itoa(listEnd))
	}
	args = append(args, loc.YtDlpArgs()...)
	args = append(args, source)

	cmd := exec.CommandContext(ctx, "yt-dlp", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return queryResult{err: err}
	}

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return queryResult{err: fmt.Errorf("start yt-dlp: %w", err)}
	}
	lowPriority(cmd)

	rows, listed, total, channels := 0, 0, 0, 0
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		if ctx.Err() != nil {
			break
		}
		var video media.Video
		if err := json.Unmarshal(scanner.Bytes(), &video); err != nil || video.ID == "" {
			continue
		}
		listed++
		total = max(total, video.PlaylistCount)
		if video.IsChannel() {
			// Its ID tells which streams belong to the channel the user
			// searched for.
			if channel != nil {
				channel.settle(video.ID, video.Title)
			}
			if !order.channels || hidden[media.KindChannel] || channels >= maxMixedChannels {
				continue
			}
			if _, duplicate := seen.LoadOrStore(video.ID, struct{}{}); !duplicate {
				// Just before the next result, and in order among the channels,
				// so two ranks never tie.
				rank := order.at(offset+rows) - 1 - channels
				channels++
				emit(Event{Kind: EventResult, Video: video, Count: int(uniqueCount.Add(1)), Rank: rank})
			}
			continue
		}
		position := offset + rows
		rows++
		if rows >= channelLookahead {
			checkedChannel() // no channel among the first results
		}

		if unavailable(video.Title) {
			continue
		}
		if order.onlyLive && !video.IsCurrentlyLive() && !video.IsUpcoming() {
			continue
		}
		if hidden[video.Kind()] {
			continue
		}

		if video.Title == "" {
			video.Title = "Untitled video"
		}
		if video.WebpageURL == "" && video.OriginalURL == "" && video.URL == "" {
			video.WebpageURL = video.CanonicalURL()
		}

		// The streams of the channel that the results page gave are left to
		// runChannelStreams, which reads the viewers of each one. The counts
		// of a results page are not reliable, and the first copy of a stream
		// is the one that is kept. This waits for the channel when it is not
		// known yet.
		var channelID string
		onAir := channel != nil && video.IsCurrentlyLive()
		if onAir {
			checkedChannel() // do not wait for ourselves
			if channelID = channel.wait(ctx); channelID != "" && video.ChannelID == channelID {
				channel.hold(video)
				continue
			}
		}

		_, duplicate := seen.LoadOrStore(video.ID, struct{}{})
		if !duplicate {
			count := int(uniqueCount.Add(1))
			rank := order.at(position)
			if onAir && channel.matches(video, channelID) {
				rank = boostedRank(rank, 0)
			}
			emit(Event{Kind: EventResult, Video: video, Count: count, Rank: rank})
		}
	}

	scanErr := scanner.Err()
	waitErr := cmd.Wait()
	if scanErr != nil {
		return queryResult{rows: rows, listed: listed, err: scanErr}
	}
	if rows == 0 && waitErr != nil {
		message := lastUsefulLine(stderr.String())
		if message == "" {
			message = waitErr.Error()
		}
		return queryResult{err: errors.New(message)}
	}

	return queryResult{rows: rows, listed: listed, total: total}
}

// lookUpChannel tells channel which one YouTube matches to the query. The page
// is downloaded for the badges anyway, so it is read first: yt-dlp would
// download the same page again, in a program of its own.
func lookUpChannel(
	ctx context.Context,
	query string,
	resultsPage func() []byte,
	loc locale.Locale,
	channel *topChannel,
) queryResult {
	if id, name, ok := parseTopChannel(resultsPage()); ok {
		if id != "" {
			channel.settle(id, name)
		} else {
			channel.finish()
		}

		return queryResult{}
	}

	// The videos of the page are not used: the search has its own sources. The
	// lookup only tells the channel to channel, so it has its own seen set.
	var lookupSeen sync.Map
	var lookupCount atomic.Int64
	return runQueryFrom(
		ctx,
		resultsURL(query, Filters{}),
		0,
		channelLookahead*2,
		loc,
		mainRanking,
		channel,
		nil,
		&lookupSeen,
		&lookupCount,
		func(Event) {},
	)
}

// channelStreamsCount is how many entries of the Streams tab are read. Streams
// that have not started come first, so it must be more than the live ones.
const channelStreamsCount = 40

// runChannelStreams finds the channel that YouTube matches to the query and
// emits the streams it has on air now, ahead of every other result, the ones
// with more viewers first. The main query and the live page do not return that
// channel when the query is only close to its name ("caz tv futebol" for
// CazéTV), and the live page may not list its streams at all. The normal
// results page does the matching itself: the channel comes first, as it does
// on YouTube.
//
// Three lists are read and joined, because each may miss a stream: the Streams
// tab of the channel, the live page for its name, and the live page of the
// query. The viewers of each stream are then read from its watch page.
func runChannelStreams(
	ctx context.Context,
	query string,
	resultsPage func() []byte,
	loc locale.Locale,
	channel *topChannel,
	seen *sync.Map,
	uniqueCount *atomic.Int64,
	emit func(Event),
) queryResult {
	result := lookUpChannel(ctx, query, resultsPage, loc, channel)
	id := channel.wait(ctx)
	if id == "" {
		return result
	}

	// collect reads a list into a slice. Each list has its own seen set, so
	// the streams found here are still new to the other sources.
	collect := func(source string, end int, order ranking, hidden map[media.Kind]bool) []media.Video {
		var found []media.Video
		var localSeen sync.Map
		var localCount atomic.Int64
		runQueryFrom(ctx, source, 0, end, loc, order, nil, hidden, &localSeen, &localCount, func(e Event) {
			if e.Kind == EventResult && e.Video.IsCurrentlyLive() {
				found = append(found, e.Video)
			}
		})

		return found
	}

	var tab, page, held []media.Video
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		held = channel.heldStreams(ctx)
	}()
	go func() {
		defer wg.Done()
		// Only streams on air are wanted from the tab.
		hidden := map[media.Kind]bool{media.KindUpcoming: true, media.KindPastLive: true}
		tab = collect("https://www.youtube.com/channel/"+id+"/streams", channelStreamsCount, channelLiveRanking, hidden)
	}()
	go func() {
		defer wg.Done()
		if channel.name != "" {
			page = collect(resultsURL(channel.name, Filters{Type: TypeLive}), liveResultCount, liveRanking, nil)
		}
	}()
	wg.Wait()

	// The tab is the list of streams, and the others may know one it misses.
	streams := tab
	known := make(map[string]bool, len(tab))
	for _, v := range tab {
		known[v.ID] = true
	}
	for _, v := range slices.Concat(held, page) {
		if v.ChannelID == id && !known[v.ID] {
			known[v.ID] = true
			streams = append(streams, v)
		}
	}

	// The viewers come from the watch page of each stream. The counts of the
	// lists are not reliable (a stream with 43,000 viewers showed 720), so they
	// are dropped, and a stream whose page cannot be read goes last.
	for i := range streams {
		streams[i].ConcurrentViewers = 0
	}
	fetchWatchDetails(ctx, streams, loc, func(v media.Video) {
		for i := range streams {
			if streams[i].ID == v.ID {
				streams[i] = v
			}
		}
	})
	slices.SortStableFunc(streams, func(a, b media.Video) int { return cmp.Compare(b.ConcurrentViewers, a.ConcurrentViewers) })

	for i, v := range streams {
		if _, duplicate := seen.LoadOrStore(v.ID, struct{}{}); duplicate {
			continue
		}
		v.ChannelID = id
		if v.Channel == "" {
			v.Channel = channel.name
		}
		emit(Event{
			Kind:  EventResult,
			Video: v,
			Count: int(uniqueCount.Add(1)),
			Rank:  boostedRank(channelLiveRanking.at(i), v.ConcurrentViewers),
		})
	}

	return queryResult{rows: len(streams)}
}

// playlistSearchURL is YouTube's results page filtered to playlists. The ytsearch
// prefix cannot return playlists.
func playlistSearchURL(query string) string {
	return resultsURL(query, Filters{Type: TypePlaylists})
}

// runEntryQueryFrom emits the entries start to limit of source (counted from 1,
// a start of 0 is the first one) that want accepts, which are playlists or
// channels: runQueryFrom drops those. The size and first videos of a playlist
// come later, from a detail lookup of the selected playlist.
func runEntryQueryFrom(
	ctx context.Context,
	source string,
	start, limit int,
	loc locale.Locale,
	order ranking,
	want func(media.Video) bool,
	seen *sync.Map,
	uniqueCount *atomic.Int64,
	emit func(Event),
) queryResult {
	offset := max(start-1, 0)
	args := []string{
		"--flat-playlist", "--dump-json", "--no-warnings", "--ignore-errors",
		"--skip-download", "--socket-timeout", "7",
		"--extractor-retries", "1", "--retries", "1",
		"--playlist-end", strconv.Itoa(limit),
	}
	if start > 1 {
		args = append(args, "--playlist-start", strconv.Itoa(start))
	}
	args = append(args, loc.YtDlpArgs()...)

	cmd := exec.CommandContext(ctx, "yt-dlp", append(args, source)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return queryResult{err: err}
	}

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return queryResult{err: fmt.Errorf("start yt-dlp: %w", err)}
	}
	lowPriority(cmd)

	rows, listed := 0, 0
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		if ctx.Err() != nil {
			break
		}
		var entry media.Video
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil || entry.ID == "" {
			continue
		}
		listed++
		if !want(entry) {
			continue
		}

		position := offset + rows
		rows++

		if _, duplicate := seen.LoadOrStore(entry.ID, struct{}{}); !duplicate {
			emit(Event{
				Kind:  EventResult,
				Video: entry,
				Count: int(uniqueCount.Add(1)),
				Rank:  order.at(position),
			})
		}
	}

	scanErr := scanner.Err()
	waitErr := cmd.Wait()
	if scanErr != nil {
		return queryResult{rows: rows, listed: listed, err: scanErr}
	}
	if rows == 0 && waitErr != nil {
		message := lastUsefulLine(stderr.String())
		if message == "" {
			message = waitErr.Error()
		}
		return queryResult{err: errors.New(message)}
	}

	return queryResult{rows: rows, listed: listed}
}

// playlistPreviewVideos is how many videos a playlist lookup lists.
const playlistPreviewVideos = 3

// FetchDetailsBatch looks up the details of videos and calls found for each
// one as soon as it arrives. Videos are read from their watch pages, a few at a
// time, which is quick and uses almost no CPU. Playlists, and videos whose page
// cannot be read, go to yt-dlp, with as few runs as possible. It returns an
// error only when yt-dlp was needed and could not run or gave nothing.
func FetchDetailsBatch(
	parent context.Context,
	videos []media.Video,
	loc locale.Locale,
	found func(media.Video),
) error {
	var singles, playlists []media.Video

	for _, v := range videos {
		switch {
		case v.CanonicalURL() == "", v.IsChannel(): // a channel has no watch page
		case v.IsPlaylist():
			playlists = append(playlists, v)
		default:
			singles = append(singles, v)
		}
	}

	// Videos with an ID that does not look like a video ID are not put in a
	// page address; yt-dlp handles them.
	var readable, unreadable []media.Video
	for _, v := range singles {
		if v.HasVideoID() {
			readable = append(readable, v)
		} else {
			unreadable = append(unreadable, v)
		}
	}
	singles = append(unreadable, fetchWatchDetails(parent, readable, loc, found)...)

	var firstErr error
	for _, group := range [][]media.Video{singles, playlists} {
		if len(group) == 0 {
			continue
		}
		if err := fetchParallel(parent, group, loc, found); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	return firstErr
}

// maxDetailsLine bounds the answer of yt-dlp about one video.
const maxDetailsLine = 32 << 20

// lookupRuns is how many yt-dlp processes look up videos at the same time.
const lookupRuns = 3

// lookupSlots holds the number of yt-dlp lookups of all calls together. Without
// it they pile up while the selection moves, as each one takes long on a
// blocked address.
var lookupSlots = make(chan struct{}, lookupRuns)

// fetchParallel splits videos between a few runs of fetchGroup, as one run
// reads them one after another. Playlists stay in one run. found is never
// called from two goroutines at once. It returns an error only when no run
// could give anything.
func fetchParallel(
	parent context.Context,
	group []media.Video,
	loc locale.Locale,
	found func(media.Video),
) error {
	runs := min(lookupRuns, len(group))
	if group[0].IsPlaylist() || runs < 2 {
		return fetchGroup(parent, group, loc, found)
	}

	// The videos are dealt in turn, so the first ones, which are on screen,
	// are looked up first.
	parts := make([][]media.Video, runs)
	for i, v := range group {
		parts[i%runs] = append(parts[i%runs], v)
	}

	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		failed int
		first  error
	)
	for _, part := range parts {
		wg.Add(1)

		go func() {
			defer wg.Done()

			err := fetchGroup(parent, part, loc, func(v media.Video) {
				mu.Lock()
				defer mu.Unlock()
				found(v)
			})
			if err != nil {
				mu.Lock()
				defer mu.Unlock()
				failed++
				if first == nil {
					first = err
				}
			}
		}()
	}
	wg.Wait()

	if failed < runs {
		return nil
	}

	return first
}

// fetchGroup runs yt-dlp once for videos that are all playlists or all not.
func fetchGroup(
	parent context.Context,
	group []media.Video,
	loc locale.Locale,
	found func(media.Video),
) error {
	// The time of the lookup starts when it has its turn.
	select {
	case lookupSlots <- struct{}{}:
		defer func() { <-lookupSlots }()
	case <-parent.Done():
		return parent.Err()
	}

	ctx, cancel := context.WithTimeout(parent, 15*time.Second+time.Duration(len(group)-1)*9*time.Second)
	defer cancel()

	err := runGroup(ctx, group, loc, found)
	if err != nil && strings.Contains(err.Error(), "no such option: "+noRuntimes) && !oldYtDlp.Swap(true) {
		err = runGroup(ctx, group, loc, found)
	}

	return err
}

// noRuntimes is an option that an older yt-dlp does not know. It then stops
// with an error, and oldYtDlp remembers to leave the option out.
const noRuntimes = "--no-js-runtimes"

var oldYtDlp atomic.Bool

// runGroup is one run of yt-dlp for fetchGroup.
func runGroup(ctx context.Context, group []media.Video, loc locale.Locale, found func(media.Video)) error {
	playlist := group[0].IsPlaylist()
	args := []string{
		"--dump-single-json", "--no-warnings", "--no-progress", "--skip-download",
		"--no-playlist", "--ignore-no-formats-error", "--ignore-errors",
		"--socket-timeout", "6", "--extractor-retries", "1", "--retries", "1",
	}
	if playlist {
		// A flat lookup of the first videos is quick and still reports the
		// playlist's size, update date and description.
		args = []string{
			"--flat-playlist", "--dump-single-json", "--no-warnings", "--no-progress",
			"--ignore-errors",
			"--playlist-end", strconv.Itoa(playlistPreviewVideos),
			"--socket-timeout", "6", "--extractor-retries", "1", "--retries", "1",
		}
	}
	// These videos are mostly those whose watch page was refused, as happens to
	// the address of many VPNs ("confirm you're not a bot"). The default clients
	// of yt-dlp are refused too, but the one of the embedded player often is not,
	// so both are asked and yt-dlp merges the answers. The player script is not
	// skipped: without it there are no storyboards. A playlist lookup does not
	// use the player.
	//
	// "configs" is never skipped, and the "web" client is not asked for: with
	// either, yt-dlp 2026.12.06 fails with "cannot access local variable
	// 'new_player_ytcfg'".
	//
	// No JavaScript runtime is used: solving the challenge of the player script
	// takes longer than the rest together, and only playing needs it. Without it
	// a lookup takes half the time.
	var youtubeArgs []string
	if !playlist {
		// The translations of the automatic captions are not used and make the
		// answer of the embedded client some 11 MB.
		youtubeArgs = []string{"player_client=default,web_embedded", "skip=translated_subs"}
		if !oldYtDlp.Load() {
			args = append(args, noRuntimes)
		}
	}
	args = append(loc.YtDlpArgs(youtubeArgs...), args...)

	byID := make(map[string]media.Video, len(group))
	for _, v := range group {
		byID[v.ID] = v
		args = append(args, v.CanonicalURL())
	}

	cmd := exec.CommandContext(ctx, "yt-dlp", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start yt-dlp: %w", err)
	}
	lowPriority(cmd)

	got := 0
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), maxDetailsLine)
	for scanner.Scan() {
		var details media.Video
		if err := json.Unmarshal(scanner.Bytes(), &details); err != nil {
			continue
		}
		base, ok := byID[details.ID]
		if !ok {
			continue
		}
		got++
		if !playlist {
			addExtras(&details, scanner.Bytes())
		}
		found(media.MergeDetails(base, details))
	}
	waitErr := cmd.Wait()

	if got == 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if message := lastUsefulLine(stderr.String()); message != "" {
			return errors.New(message)
		}
		return waitErr
	}
	return nil
}

// lowPriority makes the yt-dlp process nicer to the rest of the system, so the
// interface and other programs stay smooth during a search.
func lowPriority(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Setpriority(syscall.PRIO_PROCESS, cmd.Process.Pid, 10)
	}
}

func lastUsefulLine(value string) string {
	lines := strings.Split(strings.TrimSpace(value), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" {
			return line
		}
	}
	return ""
}
