package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/subs"
	"github.com/geovannewashington/ytwatch/internal/youtube"
)

// Subscriptions follow channels the way a feed reader does. S follows the
// channel of the selected result, gf opens the list of the channels, each with
// how many videos are new, and Enter on a channel lists its latest videos, the
// new ones marked. R refreshes the feeds. YouTube publishes a feed for every channel
// (the 15 newest videos), so no account is needed, and nothing is fetched until R.

// subsTitle is the name of the list of channels.
const subsTitle = "Subscriptions (RSS)"

// maxFeedRefreshes is how many feeds are refreshed at the same time.
const maxFeedRefreshes = 4

// feedRefreshMsg is the answer of a refresh of feeds.
type feedRefreshMsg struct {
	results []feedResult
	// quiet is set for the refresh that follows a new subscription: it only fills
	// the feed of that channel, so it says nothing about what is new.
	quiet bool
}

// feedResult is the answer for one channel.
type feedResult struct {
	id     string
	result subs.Result
	err    error
}

// SetNotifier sets the function that shows a desktop notification when a
// refresh finds new videos ([subs] notify). Without it there are none.
func (m *Model) SetNotifier(send func(title, body string) error) { m.notifier = send }

// notifyNew tells the desktop how many videos a refresh found.
func (m *Model) notifyNew(added, channels int) {
	if added <= 0 || !m.cfg.Subs.Notify || m.notifier == nil {
		return
	}

	send := m.notifier
	body := "Channels with new videos: " + strconv.Itoa(channels)
	go func() { _ = send("ytwatch brought "+plural(added, "new video")+"!", body) }()
}

// SetSubs turns the subscriptions on, with the channels in the file at path.
// Call it after SetConfig.
func (m *Model) SetSubs(path string) {
	m.followsPath = path
	m.follows = subs.Load(path)
	m.followsSaved = slices.Clone(m.follows)
}

// newVideos counts the videos that are new, and the channels that have them.
func (m *Model) newVideos() (videos, channels int) {
	for _, s := range m.follows {
		if n := s.NewCount(); n > 0 {
			videos, channels = videos+n, channels+1
		}
	}

	return videos, channels
}

// newVideosText says how many videos are new, or "" when none is.
func (m *Model) newVideosText() string {
	videos, channels := m.newVideos()
	if videos == 0 {
		return ""
	}

	return fmt.Sprintf("%s in %s", plural(videos, "new video"), plural(channels, "channel"))
}

// viewingSubs reports whether the list on screen is the list of channels.
func (m *Model) viewingSubs() bool {
	return len(m.items) > 0 && m.items[0].FeedCard
}

// saveSubs writes the changes of the channels to the file, and takes over what
// another window changed there.
func (m *Model) saveSubs() bool {
	merged, err := subs.Sync(m.followsPath, m.followsSaved, m.follows)
	if err != nil {
		m.status = "Could not save the subscriptions" + noteMark + clean(err.Error())
		return false
	}
	m.follows, m.followsSaved = merged, slices.Clone(merged)

	return true
}

func channelAddress(id string) string { return "https://www.youtube.com/channel/" + id }

// subCards are the followed channels as results: the ones with new videos
// first, then by the newest video.
func (m *Model) subCards() []media.Video {
	cards := make([]media.Video, 0, len(m.follows))
	for _, s := range m.follows {
		name := clean(s.Name)
		if name == "" {
			name = s.ID
		}
		cards = append(cards, media.Video{
			ID: s.ID, Title: name, WebpageURL: channelAddress(s.ID), URL: channelAddress(s.ID),
			FeedCard: true, FeedNew: s.NewCount(), FeedLast: s.Latest(), FeedNoShorts: s.HideShorts,
			UploaderID: s.Handle, SubscriberCount: s.Subscribers,
			ChannelVerified: s.Verified || s.Artist, ChannelArtist: s.Artist,
			Thumbnail: s.Avatar, Description: s.Description,
		})
	}

	slices.SortStableFunc(cards, func(a, b media.Video) int {
		switch {
		case (a.FeedNew > 0) != (b.FeedNew > 0):
			if a.FeedNew > 0 {
				return -1
			}

			return 1
		case a.FeedLast != b.FeedLast:
			if a.FeedLast > b.FeedLast {
				return -1
			}

			return 1
		}

		return 0
	})

	return cards
}

// feedVideos are the videos of the feed of a channel, the newest first. The ones
// that came after the channel was last looked at are marked new.
func feedVideos(s subs.Sub) []media.Video {
	entries := s.Shown()
	videos := make([]media.Video, len(entries))
	for i, e := range entries {
		address := "https://www.youtube.com/watch?v=" + e.ID
		if e.Short {
			address = "https://www.youtube.com/shorts/" + e.ID
		}

		videos[i] = media.Video{
			ID: e.ID, Title: e.Title, Channel: s.Name, ChannelID: s.ID, ChannelURL: channelAddress(s.ID),
			Timestamp: float64(e.Published), ViewCount: e.Views, Short: e.Short,
			URL: address, WebpageURL: address,
		}
		if e.Published > s.SeenAt {
			videos[i].FeedNew = 1
		}
	}

	return videos
}

// showList replaces the list on screen with videos, the way the history does.
func (m *Model) showList(title string, videos []media.Video) tea.Cmd {
	m.clearNarrow()
	m.pushResults()
	m.channel = nil
	m.listTitle = title

	return m.startStream("Opening "+title+"...", func(_ context.Context, emit func(youtube.Event)) {
		for i, v := range videos {
			emit(youtube.Event{Kind: youtube.EventResult, Video: v, Count: i + 1, Rank: i * 10})
		}
		emit(youtube.Event{Kind: youtube.EventSearchDone, Count: len(videos)})
		emit(youtube.Event{Kind: youtube.EventDetailsEnd, Count: len(videos)})
	})
}

// openSubs lists the channels that are followed. Esc returns to what was on
// screen.
func (m *Model) openSubs() tea.Cmd {
	if m.followsPath == "" {
		m.status = "Subscriptions are off" + noteMark + "ytwatch has no folder to save them in"
		return nil
	}
	if len(m.follows) == 0 {
		m.status = "You follow no channels yet" + noteMark + "press S on a video to follow its channel"
		return nil
	}

	return m.showList(subsTitle, m.subCards())
}

// openFeed lists the latest videos of a followed channel, the new ones marked.
// Opening it counts as looking at it: they are not new the next time.
func (m *Model) openFeed(card media.Video) tea.Cmd {
	at := subs.Find(m.follows, card.ID)
	if at < 0 {
		return nil
	}

	s := &m.follows[at]
	videos := feedVideos(*s)
	if len(videos) == 0 {
		m.status = "No videos known for this channel yet" + noteMark + "R refreshes the feeds"
		return nil
	}

	s.MarkSeen()
	m.saveSubs()

	cmd := m.showList(clean(s.Name), videos)

	// The list that Esc comes back to must not say "new" any more either.
	if last := len(m.parents) - 1; last >= 0 {
		for i := range m.parents[last].items {
			if m.parents[last].items[i].ID == card.ID && m.parents[last].items[i].FeedCard {
				m.parents[last].items[i].FeedNew = 0
			}
		}
	}

	return cmd
}

// toggleSubscribe follows the channel of the selected result, or stops
// following it when it is followed.
func (m *Model) toggleSubscribe() tea.Cmd {
	if m.followsPath == "" {
		m.status = "Subscriptions are off" + noteMark + "ytwatch has no folder to save them in"
		return nil
	}

	v, ok := m.selectedVideo()
	if !ok {
		m.status = "No result selected"
		return nil
	}

	id, name := v.FeedChannelID(), v.Channel
	if v.IsChannel() {
		name = v.Title
	}
	if id == "" && m.channel != nil && m.channel.owns(v) {
		id, name = m.channel.id, m.channel.name
	}
	if !subs.ValidChannelID(id) {
		m.status = "This channel is not known yet" + noteMark + "wait a moment and try again"
		return nil
	}

	shown := truncate(clean(name), 40)
	if shown == "" {
		shown = id
	}

	// Following and unfollowing ask first: y does it, any other key cancels.
	if subs.Find(m.follows, id) >= 0 {
		m.ask("Unfollow "+shown+"?", func() tea.Cmd { return m.unfollow(id, shown) })
		return nil
	}
	if len(m.follows) >= subs.Limit {
		m.status = "You follow as many channels as allowed" + noteMark + fmt.Sprintf("%d at most, S in the list (gf) unfollows one", subs.Limit)
		return nil
	}

	// What the result already knows about the channel is kept, so the card has
	// it at once.
	sub := subs.Sub{ID: id, Name: clean(name), Verified: v.ChannelVerified, Artist: v.ChannelArtist}
	if v.IsChannel() {
		if strings.HasPrefix(v.UploaderID, "@") {
			sub.Handle = v.UploaderID
		}
		sub.Subscribers = v.SubscriberCount
	}
	m.ask("Follow "+shown+"?", func() tea.Cmd { return m.follow(sub, shown) })

	return nil
}

// follow adds the channel, saves the list and reads its feed.
func (m *Model) follow(sub subs.Sub, shown string) tea.Cmd {
	var added bool
	m.follows, added = subs.Add(m.follows, sub)
	if !added {
		m.status = "You follow as many channels as allowed" + noteMark + fmt.Sprintf("%d at most", subs.Limit)
		return nil
	}
	if m.saveSubs() {
		m.status = "Following " + shown + noteMark + fmt.Sprintf("%d of %d, gf opens the list", len(m.follows), subs.Limit)
	}

	return m.refreshFeeds([]string{sub.ID}, true)
}

// unfollow removes the channel and saves the list.
func (m *Model) unfollow(id, shown string) tea.Cmd {
	m.follows = subs.Remove(m.follows, id)
	if m.saveSubs() {
		m.status = "Unfollowed " + shown + noteMark + fmt.Sprintf("%d of %d followed", len(m.follows), subs.Limit)
	}
	if m.viewingSubs() {
		m.rebuildSubCards()
	}

	return nil
}

// confirmation is a question in the footer that waits for y.
type confirmation struct {
	prompt string
	run    func() tea.Cmd
}

// ask puts the question in the footer. y runs the action; any other key
// cancels.
func (m *Model) ask(prompt string, run func() tea.Cmd) {
	m.confirm = &confirmation{prompt: prompt, run: run}
}

// refreshFeeds refreshes the feeds of the channels in ids, a few at a time. The
// answers come back as one message.
func (m *Model) refreshFeeds(ids []string, quiet bool) tea.Cmd {
	type target struct{ id, etag, modified string }

	var targets []target
	for _, id := range ids {
		if at := subs.Find(m.follows, id); at >= 0 {
			s := m.follows[at]
			targets = append(targets, target{s.ID, s.ETag, s.LastModified})
		}
	}
	if len(targets) == 0 {
		return nil
	}

	m.refreshing++
	ctx, fetcher := m.ctx, m.feeds

	return func() tea.Msg {
		results := make([]feedResult, len(targets))
		slots := make(chan struct{}, maxFeedRefreshes)

		var wg sync.WaitGroup
		for i, t := range targets {
			wg.Add(1)
			slots <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-slots }()

				result, err := fetcher.Fetch(ctx, t.id, t.etag, t.modified)
				results[i] = feedResult{id: t.id, result: result, err: err}
			}()
		}
		wg.Wait()

		return feedRefreshMsg{results: results, quiet: quiet}
	}
}

// refreshSubs is R: it refreshes the feed of every channel.
func (m *Model) refreshSubs() tea.Cmd {
	if m.followsPath == "" {
		m.status = "Subscriptions are off" + noteMark + "ytwatch has no folder to save them in"
		return nil
	}
	if len(m.follows) == 0 {
		m.status = "You follow no channels yet" + noteMark + "press S on a video to follow its channel"
		return nil
	}
	if m.refreshing > 0 {
		m.status = "Already refreshing the feeds"
		return nil
	}

	ids := make([]string, len(m.follows))
	for i, s := range m.follows {
		ids[i] = s.ID
	}
	m.status = "Refreshing " + plural(len(ids), "feed") + "..."

	return m.refreshFeeds(ids, false)
}

// applyFeeds puts what the feeds said in the channels.
func (m *Model) applyFeeds(msg feedRefreshMsg) {
	m.refreshing = max(0, m.refreshing-1)

	before, _ := m.newVideos()
	failed, firstErr := 0, error(nil)
	for _, r := range msg.results {
		at := subs.Find(m.follows, r.id)
		if at < 0 {
			continue // it was unsubscribed while the feed was refreshed
		}
		if r.err != nil {
			failed++
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}

		m.follows[at].Apply(r.result, m.now().Unix())
	}
	m.saveSubs()

	if m.viewingSubs() {
		m.rebuildSubCards()
	}

	after, channels := m.newVideos()
	if !msg.quiet && failed < len(msg.results) {
		m.notifyNew(after-before, channels)
	}

	switch {
	case msg.quiet && failed > 0:
		m.status = "Could not refresh the feed" + noteMark + clean(firstErr.Error())
	case msg.quiet:
		return
	case failed == len(msg.results) && failed > 0:
		m.status = "Could not refresh the feeds" + noteMark + clean(firstErr.Error())
	case failed > 0:
		m.status = fmt.Sprintf("%d failed", failed) + noteMark + clean(firstErr.Error())
	default:
		m.status = m.feedsSummary(after, before, channels)
	}
}

// feedsSummary is the line that tells what a refresh of the feeds found.
func (m *Model) feedsSummary(now, before, channels int) string {
	switch {
	case now == 0:
		return "Feeds refreshed" + noteMark + "nothing new"
	case now > before:
		return fmt.Sprintf("Feeds refreshed"+noteMark+"%s in %s", plural(now-before, "new video"), plural(channels, "channel"))
	}

	return "Feeds refreshed" + noteMark + m.newVideosText()
}

// rebuildSubCards redraws the list of channels in place, keeping the selected
// channel selected.
func (m *Model) rebuildSubCards() {
	selected := m.selectedID()
	m.items = m.subCards()
	m.ranks = make([]int, len(m.items))
	for i := range m.ranks {
		m.ranks[i] = i * 10
	}

	m.selected = 0
	for i, v := range m.items {
		if v.ID == selected {
			m.selected = i
		}
	}
	m.keepSelectionVisible()
}

// markAllSeen is A in the list of channels: no video is new any more.
func (m *Model) markAllSeen() {
	if !m.viewingSubs() {
		m.status = "A works in the list of followed channels" + noteMark + "gf opens it"
		return
	}

	for i := range m.follows {
		m.follows[i].MarkSeen()
	}
	if m.saveSubs() {
		m.status = "All channels marked as seen" + noteMark + "their NEW marks are gone"
	}
	m.rebuildSubCards()
}

// rememberChannelPage keeps what the page of a followed channel said, once it is
// loaded for the card: the handle, the subscribers and the badge.
func (m *Model) rememberChannelPage(id string, msg channelDescMsg) {
	at := subs.Find(m.follows, id)
	if at < 0 || msg.err != nil {
		return
	}

	s := &m.follows[at]
	before := *s
	if strings.HasPrefix(msg.handle, "@") {
		s.Handle = msg.handle
	}
	if msg.subs > 0 {
		s.Subscribers = msg.subs
	}
	s.Verified, s.Artist = msg.verified, msg.artist
	if avatar := subs.CleanAvatar(msg.avatar); avatar != "" {
		s.Avatar = avatar
	}
	if text := strings.TrimSpace(msg.text); text != "" {
		s.Description = subs.ClipDescription(text)
	}

	if s.Handle != before.Handle || s.Subscribers != before.Subscribers || s.Verified != before.Verified || s.Artist != before.Artist ||
		s.Avatar != before.Avatar || s.Description != before.Description {
		m.saveSubs()
	}
}

// feedFacts is what a followed channel shows under its name, after the facts
// every channel result has: when its newest video came out.
func feedFacts(v media.Video, now time.Time) []string {
	if v.FeedLast <= 0 {
		facts := []string{"no videos loaded yet · R refreshes"}
		if v.FeedNoShorts {
			facts = append(facts, "Shorts off")
		}

		return facts
	}

	age := media.Video{Timestamp: float64(v.FeedLast)}.AgeText(now)
	facts := []string{"last video " + age}
	if v.FeedNoShorts {
		facts = append(facts, "Shorts off")
	}

	return facts
}

// toggleHideShorts is x on a followed channel: its Shorts leave the list of its
// videos and stop counting as new, or come back. It works on a card, and on a
// video in the list of the channel. A Short that is saved in Watch later stays
// there.
func (m *Model) toggleHideShorts() tea.Cmd {
	v, ok := m.selectedVideo()
	if !ok {
		m.status = "No result selected"
		return nil
	}

	id := v.ID
	if !v.FeedCard {
		id = v.ChannelID
	}
	at := subs.Find(m.follows, id)
	if at < 0 {
		m.status = "x works on followed channels" + noteMark + "S follows the channel of a video"
		return nil
	}

	s := &m.follows[at]
	s.HideShorts = !s.HideShorts
	if !m.saveSubs() {
		s.HideShorts = !s.HideShorts
		return nil
	}

	name := truncate(clean(s.Name), 40)
	switch {
	case m.viewingSubs():
		m.rebuildSubCards()
	case s.HideShorts:
		m.dropShortsFromList(id)
	}

	if s.HideShorts {
		m.status = "Shorts hidden" + noteMark + name + " · x shows them again"
	} else {
		m.status = "Shorts shown" + noteMark + name + " · open the channel again to list them"
	}

	return nil
}

// dropShortsFromList takes the Shorts of channel id out of the list on screen,
// the way the list of its videos is built without them.
func (m *Model) dropShortsFromList(id string) {
	selected := m.selectedID()
	var items []media.Video
	for _, v := range m.items {
		if !(v.IsShort() && v.ChannelID == id) {
			items = append(items, v)
		}
	}
	if len(items) == len(m.items) || len(items) == 0 {
		return // a list of only Shorts keeps them until it is opened again
	}

	m.items = items
	m.ranks = make([]int, len(items))
	for i := range m.ranks {
		m.ranks[i] = i * 10
	}
	m.selected = min(m.selected, len(items)-1)
	for i, v := range items {
		if v.ID == selected {
			m.selected = i
		}
	}
	m.keepSelectionVisible()
}

// channelPagesMsg is what the pages of followed channels said.
type channelPagesMsg struct{ pages []channelDescMsg }

// needsPage tells whether the card of a followed channel lacks something that a
// channel result has: the @handle, the subscribers, the logo or the about text.
//
// A page is read again only a week after it was, since a channel that hides its
// subscribers (or has no about text) would be asked for at every refresh.
func needsPage(s subs.Sub, now int64) bool {
	incomplete := s.Handle == "" || s.Subscribers <= 0 || s.Avatar == "" || s.Description == ""

	return incomplete && now-s.PageAt > pageRetry
}

// pageRetry is how long, in seconds, a page that said little is left alone.
const pageRetry = 7 * 24 * 3600

// fillChannelPages reads the pages of the followed channels whose card is not
// complete, after R. Without it a card only fills when it is selected, so most
// of them show no subscribers. A page that says nothing is not asked for again
// until the next R, and the reads run a few at a time.
func (m *Model) fillChannelPages() tea.Cmd {
	type target struct{ id, address string }

	now := m.now().Unix()
	var targets []target
	for _, s := range m.follows {
		if needsPage(s, now) {
			targets = append(targets, target{s.ID, channelAddress(s.ID)})
		}
	}
	if len(targets) == 0 {
		return nil
	}

	ctx, loc := m.ctx, m.locale()

	return func() tea.Msg {
		pages := make([]channelDescMsg, len(targets))
		slots := make(chan struct{}, maxFeedRefreshes)

		var wg sync.WaitGroup
		for i, t := range targets {
			wg.Add(1)
			slots <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-slots }()

				info, err := youtube.FetchChannelInfo(ctx, t.address, loc)
				pages[i] = channelDescMsg{
					id: t.id, text: info.Description, avatar: info.Avatar, handle: info.Handle,
					subs: info.Subscribers, verified: info.Verified, artist: info.Artist, err: err,
				}
			}()
		}
		wg.Wait()

		return channelPagesMsg{pages: pages}
	}
}

// applyChannelPages keeps what the pages said and redraws the cards.
func (m *Model) applyChannelPages(msg channelPagesMsg) {
	now := m.now().Unix()
	for _, page := range msg.pages {
		m.rememberChannelPage(page.id, page)
		if at := subs.Find(m.follows, page.id); at >= 0 && page.err == nil {
			m.follows[at].PageAt = now
		}
	}
	m.saveSubs()
	if m.viewingSubs() {
		m.rebuildSubCards()
	}
}
