package youtube

import (
	"context"
	"errors"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/geovannewashington/ytwatch/internal/locale"
	"github.com/geovannewashington/ytwatch/internal/media"
)

// BrowsePageSize is how many entries of a playlist or a channel tab one request
// lists. The next page is asked for when the list is scrolled near its end.
const BrowsePageSize = 100

// Browse lists the videos of the playlist at url, in the playlist's order. It
// sends the same events as Search: a result for each video, then the search and
// details end events.
func Browse(ctx context.Context, url string, loc locale.Locale, emit func(Event)) {
	BrowseFrom(ctx, url, 1, loc, emit)
}

// BrowseFrom lists one page of the playlist at url, starting at the entry
// start, counted from 1. The ranks continue from the entries before start.
func BrowseFrom(ctx context.Context, url string, start int, loc locale.Locale, emit func(Event)) {
	browseList(ctx, errNoVideos, emit, func(
		ctx context.Context,
		seen *sync.Map,
		count *atomic.Int64,
		emit func(Event),
	) queryResult {
		emit = withPageBadges(ctx, url, start, loc, parseLockupBadges, emit)

		result := runQueryFrom(ctx, url, start, start+BrowsePageSize-1, loc, mainRanking, nil, nil, seen, count, emit)
		if shown := start - 1 + result.listed; result.listed < BrowsePageSize && result.total > shown {
			result.hidden = result.total - shown // this was the last page
		}

		return result
	})
}

// Tabs of a channel, in the order the interface shows them.
const (
	ChannelVideos = iota
	ChannelShorts
	ChannelLive
	ChannelPodcasts
	ChannelPlaylists
)

// ChannelTabs are the names of the channel tabs, indexed by the constants above.
var ChannelTabs = [...]string{"Videos", "Shorts", "Live", "Podcasts", "Playlists"}

// channelTabPaths are the page of each tab under the address of the channel.
var channelTabPaths = [...]string{"/videos", "/shorts", "/streams", "/podcasts", "/playlists"}

// listsPlaylists reports whether a tab lists playlists instead of videos.
func listsPlaylists(tab int) bool { return tab == ChannelPodcasts || tab == ChannelPlaylists }

// BrowseChannel lists a tab of the channel at base. It sends the same events as
// Search. The entries do not say their channel, so it is filled in: from the
// page when it says so, otherwise with name.
func BrowseChannel(ctx context.Context, base string, tab int, name string, loc locale.Locale, emit func(Event)) {
	BrowseChannelFrom(ctx, base, tab, 1, name, loc, emit)
}

// BrowseChannelFrom lists one page of a tab of the channel at base, starting at
// the entry start, counted from 1. The ranks continue from the entries before
// start.
func BrowseChannelFrom(ctx context.Context, base string, tab, start int, name string, loc locale.Locale, emit func(Event)) {
	end := start + BrowsePageSize - 1
	source := strings.TrimRight(base, "/") + channelTabPaths[tab]
	empty := errors.New("no " + strings.ToLower(ChannelTabs[tab]) + " found in this channel")

	browseList(ctx, empty, func(e Event) {
		if e.Kind == EventResult {
			if e.Video.PlaylistUploader != "" {
				name = e.Video.PlaylistUploader
			}
			e.Video.Channel = name
			if tab == ChannelPodcasts && e.Video.IsPlaylist() {
				e.Video.PlaylistType = media.PlaylistPodcast
			}
			if e.Video.ChannelURL == "" {
				e.Video.ChannelURL = base
			}
			if e.Video.ChannelID == "" {
				e.Video.ChannelID = e.Video.PlaylistChannelID
			}
		}
		emit(e)
	}, func(ctx context.Context, seen *sync.Map, count *atomic.Int64, emit func(Event)) queryResult {
		var result queryResult
		if listsPlaylists(tab) {
			// yt-dlp skips the courses of a channel, so the page tells them. It
			// is read while yt-dlp lists, and the courses come after the
			// playlists, above them in the list.
			var courses chan []media.Video
			if tab == ChannelPlaylists && start <= 1 {
				courses = make(chan []media.Video, 1)
				go func() { courses <- fetchCourses(ctx, source, loc) }()
			}
			result = runEntryQueryFrom(ctx, source, start, end, loc, mainRanking, media.Video.IsPlaylist, seen, count, emit)
			if courses != nil {
				emitCourses(<-courses, seen, count, emit)
			}
		} else {
			result = runQueryFrom(ctx, source, start, end, loc, mainRanking, nil, nil, seen, count, emit)
		}
		// A channel without Shorts has no Shorts tab, and yt-dlp says so as an
		// error. It is an empty tab.
		if result.err != nil && strings.Contains(result.err.Error(), "does not have a") {
			result.err = nil
		}
		return result
	})
}

// ChannelInfo is what the page of a channel says about it.
type ChannelInfo struct {
	ID   string
	Name string
	// Handle is the @handle of the channel, "" when it has none.
	Handle string
	// Description is the whole description of the channel, which a search
	// result only has the start of.
	Description string
	// Avatar is the URL of the logo of the channel, "" when the page has none.
	Avatar string
	// Subscribers is the number of subscribers as the page shows it, so it is
	// rounded ("46.8M"). It is 0 when the page does not say, or says it in a form
	// that is not read.
	Subscribers int64
	// Verified is set for a verified channel, and Artist for an official artist
	// channel (the music note). The page tells them by the icon after the name.
	Verified, Artist bool
	// Tabs are the tabs the channel has, in the order of ChannelTabs.
	Tabs []int
}

// channelData is the part of ytInitialData of a channel page that ytwatch uses.
type channelData struct {
	Header struct {
		Page struct {
			Content struct {
				View struct {
					Title struct {
						Dynamic struct {
							Text struct {
								Runs []struct {
									Element struct {
										Type struct {
											ImageType struct {
												Image struct {
													Sources []struct {
														Resource struct {
															Name string `json:"imageName"`
														} `json:"clientResource"`
													} `json:"sources"`
												} `json:"image"`
											} `json:"imageType"`
										} `json:"type"`
									} `json:"element"`
								} `json:"attachmentRuns"`
							} `json:"text"`
						} `json:"dynamicTextViewModel"`
					} `json:"title"`
					Metadata struct {
						Content struct {
							Rows []struct {
								Parts []struct {
									Label string `json:"accessibilityLabel"`
									Text  struct {
										Content string `json:"content"`
										Runs    []struct {
											Start int `json:"startIndex"`
										} `json:"attachmentRuns"`
									} `json:"text"`
								} `json:"metadataParts"`
							} `json:"metadataRows"`
						} `json:"contentMetadataViewModel"`
					} `json:"metadata"`
				} `json:"pageHeaderViewModel"`
			} `json:"content"`
		} `json:"pageHeaderRenderer"`
	} `json:"header"`
	Metadata struct {
		Channel struct {
			Title      string `json:"title"`
			ExternalID string `json:"externalId"`
			VanityURL  string `json:"vanityChannelUrl"`
			Desc       string `json:"description"`
			Avatar     struct {
				Thumbnails []struct {
					URL string `json:"url"`
				} `json:"thumbnails"`
			} `json:"avatar"`
		} `json:"channelMetadataRenderer"`
	} `json:"metadata"`
	Contents struct {
		Browse struct {
			Tabs []struct {
				Tab struct {
					Endpoint struct {
						CommandMetadata struct {
							Web struct {
								URL string `json:"url"`
							} `json:"webCommandMetadata"`
						} `json:"commandMetadata"`
					} `json:"endpoint"`
				} `json:"tabRenderer"`
			} `json:"tabs"`
		} `json:"twoColumnBrowseResultsRenderer"`
	} `json:"contents"`
}

var errNoChannelPage = errors.New("not a channel page")

// FetchChannelInfo reads the page of the channel at base, to know which tabs
// it has before they are asked for.
func FetchChannelInfo(ctx context.Context, base string, loc locale.Locale) (ChannelInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, watchTimeout)
	defer cancel()

	pageURL := base
	if params := loc.PageParams(); params != "" {
		pageURL += "?" + params
	}
	page, err := fetchResultsPage(ctx, pageURL, loc)
	if err != nil {
		return ChannelInfo{}, err
	}
	return parseChannelPage(page)
}

// parseChannelPage reads a channel page. A page that is not one, such as a
// consent page, is an error.
func parseChannelPage(page []byte) (ChannelInfo, error) {
	var data channelData
	found, err := decodeAfter(page, initialDataMarker, &data)
	if err != nil {
		return ChannelInfo{}, err
	}
	if !found || data.Metadata.Channel.ExternalID == "" {
		return ChannelInfo{}, errNoChannelPage
	}

	has := map[string]bool{}
	for _, t := range data.Contents.Browse.Tabs {
		u := t.Tab.Endpoint.CommandMetadata.Web.URL
		if i := strings.LastIndex(u, "/"); i >= 0 {
			has[u[i:]] = true
		}
	}
	info := ChannelInfo{
		ID:     data.Metadata.Channel.ExternalID,
		Name:   data.Metadata.Channel.Title,
		Handle: HandleOf(data.Metadata.Channel.VanityURL),

		Description: data.Metadata.Channel.Desc,
	}
	info.Subscribers = subscribersOf(data)
	info.Verified, info.Artist = badgeOf(data)
	if logos := data.Metadata.Channel.Avatar.Thumbnails; len(logos) > 0 {
		info.Avatar = logos[0].URL
	}
	for tab, p := range channelTabPaths {
		if has[p] {
			info.Tabs = append(info.Tabs, tab)
		}
	}
	return info, nil
}

// badgeOf reads the icon after the name of the channel in the header: a check
// mark for a verified channel and a music note for an official artist channel.
func badgeOf(data channelData) (verified, artist bool) {
	for _, run := range data.Header.Page.Content.View.Title.Dynamic.Text.Runs {
		for _, source := range run.Element.Type.ImageType.Image.Sources {
			switch source.Resource.Name {
			case "CHECK_CIRCLE_FILLED":
				verified = true
			case "AUDIO_BADGE":
				artist = true
			}
		}
	}

	return verified, artist
}

// subscribersOf reads the number of subscribers from the header of the page.
// It has two forms. One part can say "16.9M subscribers", with the number of
// videos in a part of its own. Or one part joins them with an icon between:
// "46.8M1.7K" with the icon at 5. Only a part that talks about subscribers is
// read, so the number of videos is never taken for it, and only a plain number
// is read, so a form of another language gives 0 and the count is left out. It
// is not guessed.
func subscribersOf(data channelData) int64 {
	for _, row := range data.Header.Page.Content.View.Metadata.Content.Rows {
		for _, part := range row.Parts {
			content := part.Text.Content
			if len(part.Text.Runs) > 0 {
				runes := []rune(content)
				if start := part.Text.Runs[0].Start; start > 0 && start <= len(runes) {
					content = string(runes[:start])
				} else {
					continue
				}
			}
			if !strings.Contains(strings.ToLower(part.Label+" "+part.Text.Content), "subscriber") {
				continue
			}
			if fields := strings.Fields(content); len(fields) > 0 {
				if n := parseCompactCount(fields[0]); n > 0 {
					return n
				}
			}
		}
	}

	return 0
}

var compactCount = regexp.MustCompile(`^(\d{1,3}(?:\.\d{1,2})?)([KMB]?)$`)

// parseCompactCount reads "1.7K", "46.8M" or "950". It gives 0 for anything else.
func parseCompactCount(s string) int64 {
	m := compactCount.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	scale := map[string]float64{"": 1, "K": 1e3, "M": 1e6, "B": 1e9}[m[2]]

	return int64(math.Round(n * scale))
}

// browseList runs a listing and ends it with the events Search ends with. empty
// is the error when it finds nothing.
func browseList(
	ctx context.Context,
	empty error,
	emit func(Event),
	run func(ctx context.Context, seen *sync.Map, count *atomic.Int64, emit func(Event)) queryResult,
) {
	listCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()

	var seen sync.Map
	var count atomic.Int64
	result := run(listCtx, &seen, &count, emit)

	var err error
	switch {
	case result.err != nil && count.Load() == 0:
		err = result.err
	case count.Load() == 0:
		err = empty
	case listCtx.Err() != nil && ctx.Err() == nil:
		err = errBrowseTimedOut
	}
	emit(Event{Kind: EventSearchDone, Count: int(count.Load()), Err: err, More: result.listed >= BrowsePageSize, Hidden: result.hidden})
	emit(Event{Kind: EventDetailsEnd, Count: int(count.Load())})
}

// unavailable reports whether a playlist entry is a video that was removed or
// made private, which cannot be played.
func unavailable(title string) bool {
	switch strings.ToLower(strings.TrimSpace(title)) {
	case "[private video]", "[deleted video]", "[unavailable video]":
		return true
	}
	return false
}

// HandleOf is the @handle at the end of a channel address, or "". A handle with
// letters outside ASCII comes percent-encoded in an address.
func HandleOf(address string) string {
	if i := strings.LastIndex(address, "/"); i >= 0 {
		address = address[i+1:]
	}
	if unescaped, err := url.PathUnescape(address); err == nil {
		address = unescaped
	}
	if shownHandle.MatchString(address) {
		return address
	}

	return ""
}

// shownHandle is the form of a handle to show. It is looser than a link's
// handle, which is checked before it goes into an address.
var shownHandle = regexp.MustCompile(`^@[\p{L}\p{N}._-]{1,100}$`)

// fetchCourses reads the courses of the channel page at source. It is nil when
// the page cannot be read: the playlists are still listed.
func fetchCourses(ctx context.Context, source string, loc locale.Locale) []media.Video {
	ctx, cancel := context.WithTimeout(ctx, watchTimeout)
	defer cancel()

	pageURL := source
	if params := loc.PageParams(); params != "" {
		pageURL += "?" + params
	}
	page, err := fetchResultsPage(ctx, pageURL, loc)
	if err != nil {
		return nil
	}

	return parseCourses(page)
}

// emitCourses sends courses as playlists, ranked before the first playlist, as
// on YouTube.
func emitCourses(
	courses []media.Video,
	seen *sync.Map,
	count *atomic.Int64,
	emit func(Event),
) {
	for i, course := range courses {
		if _, duplicate := seen.LoadOrStore(course.ID, struct{}{}); duplicate {
			continue
		}
		emit(Event{
			Kind:  EventResult,
			Video: course,
			Count: int(count.Add(1)),
			Rank:  i - len(courses), // the first playlist has rank 0
		})
	}
}

// courseID is the form of a playlist ID, which is safe to put in an address.
var courseID = regexp.MustCompile(`^[A-Za-z0-9_-]{2,64}$`)

// parseCourses reads the courses of a channel page. A course is a playlist, but
// yt-dlp does not know its kind of entry.
func parseCourses(page []byte) []media.Video {
	var data any
	if found, err := decodeAfter(page, initialDataMarker, &data); err != nil || !found {
		return nil
	}

	var courses []media.Video
	walkObjects(data, func(object map[string]any) {
		if lockup, ok := object["lockupViewModel"].(map[string]any); ok {
			if course, ok := courseOf(lockup); ok {
				courses = append(courses, course)
			}
		}
	})

	return courses
}

// courseOf reads a lockupViewModel that is a course.
func courseOf(lockup map[string]any) (media.Video, bool) {
	if kind, _ := lockup["contentType"].(string); kind != "LOCKUP_CONTENT_TYPE_COURSE" {
		return media.Video{}, false
	}
	id, _ := lockup["contentId"].(string)
	if !courseID.MatchString(id) {
		return media.Video{}, false
	}

	title := "Untitled course"
	if meta, ok := lockup["metadata"].(map[string]any); ok {
		if view, ok := meta["lockupMetadataViewModel"].(map[string]any); ok {
			if t, ok := view["title"].(map[string]any); ok {
				if content, _ := t["content"].(string); content != "" {
					title = content
				}
			}
		}
	}

	address := "https://www.youtube.com/playlist?list=" + id
	course := media.Video{
		ID: id, Title: title, URL: address, WebpageURL: address,
		PlaylistType: media.PlaylistCourse,
	}

	// The picture and the "10 lessons" badge are in the thumbnail view model.
	thumbnail := dig(lockup, "contentImage", "collectionThumbnailViewModel", "primaryThumbnail", "thumbnailViewModel")
	if sources, ok := dig(thumbnail, "image", "sources").([]any); ok && len(sources) > 0 {
		if first, ok := sources[0].(map[string]any); ok {
			if raw, _ := first["url"].(string); isSafeImage(raw) {
				course.Thumbnail = raw
			}
		}
	}
	if overlays, ok := dig(thumbnail, "overlays").([]any); ok {
		for _, overlay := range overlays {
			badges, _ := dig(overlay, "thumbnailOverlayBadgeViewModel", "thumbnailBadges").([]any)
			for _, badge := range badges {
				text, _ := dig(badge, "thumbnailBadgeViewModel", "text").(string)
				if words := strings.Fields(text); len(words) > 0 {
					if n, err := strconv.Atoi(words[0]); err == nil && n > 0 {
						course.PlaylistCount = n
					}
				}
			}
		}
	}

	return course, true
}

// maxJSONDepth stops walkObjects in a page nested far deeper than YouTube's.
const maxJSONDepth = 100

// walkObjects calls visit for every object in decoded JSON, an object before
// the objects inside it, and the entries of an array in order.
func walkObjects(node any, visit func(map[string]any)) {
	walkObjectsAt(node, 0, visit)
}

func walkObjectsAt(node any, depth int, visit func(map[string]any)) {
	if depth > maxJSONDepth {
		return
	}

	switch n := node.(type) {
	case map[string]any:
		visit(n)
		for _, child := range n {
			walkObjectsAt(child, depth+1, visit)
		}
	case []any:
		for _, child := range n {
			walkObjectsAt(child, depth+1, visit)
		}
	}
}

// dig reads the value at the path of keys in decoded JSON, nil when a step is
// missing.
func dig(node any, keys ...string) any {
	for _, key := range keys {
		object, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		node = object[key]
	}

	return node
}

// isSafeImage reports whether raw is an https address on YouTube's image hosts.
func isSafeImage(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := u.Hostname()

	return host == "i.ytimg.com" || strings.HasSuffix(host, ".ytimg.com") ||
		strings.HasSuffix(host, ".ggpht.com") || strings.HasSuffix(host, ".googleusercontent.com")
}

// pageBadge is what a results page says about the channel of a result: yt-dlp
// does not tell the official artist marks, and for playlists not the verified
// ones either.
type pageBadge struct{ verified, artist bool }

// withPageBadges wraps emit so the results get the badges that the results
// page at source tells. The page is read at the same time as yt-dlp lists, and
// it is the first page only: start > 1 reads none.
func withPageBadges(
	ctx context.Context,
	source string,
	start int,
	loc locale.Locale,
	parse func([]byte) map[string]pageBadge,
	emit func(Event),
) func(Event) {
	pages := make(chan map[string]pageBadge, 1)
	fetch := fetchResultsPage // read here, not in the goroutine, which can outlive a test
	go func() {
		if start > 1 {
			pages <- nil
			return
		}
		pages <- fetchPageBadges(ctx, source, loc, fetch, parse)
	}()

	var badges map[string]pageBadge
	waited := false

	return func(e Event) {
		if e.Kind == EventResult {
			if !waited {
				badges, waited = <-pages, true
			}
			mark(&e.Video, badges)
		}
		emit(e)
	}
}

// mark gives v the badge that badges has for its ID or its channel.
func mark(v *media.Video, badges map[string]pageBadge) {
	b, ok := badges[v.ID]
	if !ok {
		b, ok = badges[v.ChannelID]
	}
	if ok {
		v.ChannelVerified = v.ChannelVerified || b.verified || b.artist
		v.ChannelArtist = v.ChannelArtist || b.artist
	}
}

// withLateBadges is withPageBadges for a query that mostly has no badges to
// give: the results page (see startPage) is only read when a channel comes,
// which most of the results are not.
func withLateBadges(page func() []byte, emit func(Event)) func(Event) {
	var badges map[string]pageBadge
	read := false

	return func(e Event) {
		if e.Kind == EventResult && e.Video.IsChannel() {
			if !read {
				badges, read = parseChannelBadges(page()), true
			}
			mark(&e.Video, badges)
		}
		emit(e)
	}
}

// startPage downloads the results page at source in the background. The function
// it returns waits for the page, which is nil when it cannot be read. It can be
// called from several goroutines.
func startPage(ctx context.Context, source string, loc locale.Locale) func() []byte {
	fetch := fetchResultsPage // read here, not in the goroutine, which can outlive a test
	var page []byte
	done := make(chan struct{})

	go func() {
		defer close(done)
		page = fetchPage(ctx, source, loc, fetch)
	}()

	return func() []byte {
		<-done
		return page
	}
}

// parseTopChannel finds the channel among the first results of a results page,
// the way runQueryFrom finds it in what yt-dlp lists. An empty id means that
// there is none, and ok is false when the page is not one with results.
func parseTopChannel(page []byte) (id, name string, ok bool) {
	var data any
	if found, err := decodeAfter(page, initialDataMarker, &data); err != nil || !found {
		return "", "", false
	}

	sections, _ := dig(data, "contents", "twoColumnSearchResultsRenderer", "primaryContents",
		"sectionListRenderer", "contents").([]any)
	rows := 0
	for _, section := range sections {
		items, _ := dig(section, "itemSectionRenderer", "contents").([]any)
		for _, item := range items {
			if channel := dig(item, "channelRenderer"); channel != nil {
				id, _ = dig(channel, "channelId").(string)
				name, _ = dig(channel, "title", "simpleText").(string)

				return id, name, id != "" && name != ""
			}

			// A shelf has several videos in one item.
			walkObjects(item, func(object map[string]any) {
				if object["videoRenderer"] != nil || object["lockupViewModel"] != nil {
					rows++
				}
			})
			if rows >= channelLookahead {
				return "", "", true
			}
		}
	}

	return "", "", rows > 0
}

// fetchPageBadges reads the results page at source and parses its badges. It
// is nil when the page cannot be read.
func fetchPageBadges(
	ctx context.Context,
	source string,
	loc locale.Locale,
	fetch func(context.Context, string, locale.Locale) ([]byte, error),
	parse func([]byte) map[string]pageBadge,
) map[string]pageBadge {
	return parse(fetchPage(ctx, source, loc, fetch))
}

// fetchPage downloads the results page at source, nil when it cannot be read.
func fetchPage(
	ctx context.Context,
	source string,
	loc locale.Locale,
	fetch func(context.Context, string, locale.Locale) ([]byte, error),
) []byte {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second) // it holds back the first result
	defer cancel()

	pageURL := source
	if params := loc.PageParams(); params != "" {
		pageURL += "&" + params
	}
	page, err := fetch(ctx, pageURL, loc)
	if err != nil {
		return nil
	}

	return page
}

// parseChannelBadges reads the IDs of the channels a results page marks with
// the official artist badge.
func parseChannelBadges(page []byte) map[string]pageBadge {
	return parseBadges(page, func(object map[string]any, add func(string, pageBadge)) {
		renderer, ok := object["channelRenderer"].(map[string]any)
		if !ok {
			return
		}
		id, _ := renderer["channelId"].(string)
		badges, _ := renderer["ownerBadges"].([]any)
		for _, badge := range badges {
			if style, _ := dig(badge, "metadataBadgeRenderer", "style").(string); style == "BADGE_STYLE_TYPE_VERIFIED_ARTIST" {
				add(id, pageBadge{artist: true})
			}
		}
	})
}

// parseLockupBadges reads the badge of the channel of each playlist or video
// of a results page or a playlist page, by ID.
func parseLockupBadges(page []byte) map[string]pageBadge {
	return parseBadges(page, func(object map[string]any, add func(string, pageBadge)) {
		lockup, ok := object["lockupViewModel"].(map[string]any)
		if !ok {
			return
		}
		id, _ := lockup["contentId"].(string)
		var badge pageBadge
		channel := ""
		walkObjects(lockup, func(node map[string]any) {
			switch node["name"] {
			case "AUDIO_BADGE":
				badge.artist = true
			case "CHECK_CIRCLE_FILLED":
				badge.verified = true
			}
			if browse, _ := node["browseId"].(string); strings.HasPrefix(browse, "UC") {
				channel = browse
			}
		})
		if badge != (pageBadge{}) {
			add(id, badge)
			add(channel, badge) // yt-dlp may list other playlists of that channel
		}
	})
}

// parseBadges collects what visit adds from the objects of a results page. It
// is nil when the page is not one.
func parseBadges(page []byte, visit func(map[string]any, func(string, pageBadge))) map[string]pageBadge {
	var data any
	if found, err := decodeAfter(page, initialDataMarker, &data); err != nil || !found {
		return nil
	}

	badges := map[string]pageBadge{}
	add := func(id string, b pageBadge) {
		if id != "" {
			badges[id] = b
		}
	}
	walkObjects(data, func(object map[string]any) { visit(object, add) })

	return badges
}
