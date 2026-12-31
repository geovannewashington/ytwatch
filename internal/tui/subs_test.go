package tui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/geovannewashington/ytwatch/internal/media"
	"github.com/geovannewashington/ytwatch/internal/subs"
)

const testChannel = "UCBJycsmduvYEL83R_U4JriQ"

// feedServer answers with a feed that has the videos in *ids, the first one the
// newest. The day of a video is 10 plus the last digit of its id.
func feedServer(t *testing.T, ids *[]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b strings.Builder
		b.WriteString(`<feed xmlns:yt="y"><yt:channelId>` + testChannel[2:] + `</yt:channelId><title>MKBHD</title>`)
		for _, id := range *ids {
			b.WriteString(fmt.Sprintf(`<entry><yt:videoId>%s</yt:videoId><title>Video %s</title><published>2026-12-%02dT10:00:00+00:00</published></entry>`, id, id, 10+int(id[len(id)-1]-'0')))
		}
		b.WriteString(`</feed>`)
		_, _ = w.Write([]byte(b.String()))
	}))
	t.Cleanup(server.Close)

	return server
}

func subsModel(t *testing.T, ids *[]string) *Model {
	t.Helper()
	m := New("")
	m.width, m.height = 120, 40
	m.searchMode = false
	m.SetSubs(filepath.Join(t.TempDir(), "subscriptions.json"))
	m.feeds = subs.Fetcher{Base: feedServer(t, ids).URL}
	m.items = []media.Video{{ID: "video000001", Title: "A video", Channel: "MKBHD", ChannelID: testChannel, URL: "https://www.youtube.com/watch?v=video000001"}}

	return m
}

// run does what Bubble Tea does with a command: it runs it and gives the message
// back to the model.
func run(m *Model, cmd tea.Cmd) {
	for _, msg := range drain(cmd) {
		if started, ok := msg.(searchStartedMsg); ok {
			// A list that is streamed: its results arrive as events.
			for event := range started.events {
				m.Update(searchEventMsg{generation: started.generation, event: event})
			}

			continue
		}
		m.Update(msg)
	}
}

func TestSubscribingReadsTheFeedAndTheFirstReadIsNotNew(t *testing.T) {
	ids := []string{"vid00000003", "vid00000002", "vid00000001"}
	m := subsModel(t, &ids)

	// Following asks first, and any key but y cancels.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'S'}})
	if m.confirm == nil || !strings.Contains(m.confirm.prompt, "Follow MKBHD?") || len(m.follows) != 0 {
		t.Fatalf("no question: %+v, follows %+v", m.confirm, m.follows)
	}
	if footer := ansi.Strip(m.renderFooter()); !strings.Contains(footer, "Follow MKBHD? y/n") {
		t.Errorf("the question is not in the footer: %q", footer)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if m.confirm != nil || len(m.follows) != 0 || m.status != "Canceled" {
		t.Fatalf("n should cancel: follows %+v, status %q", m.follows, m.status)
	}

	cmd := follow(m)
	if len(m.follows) != 1 || !strings.Contains(m.status, "Following MKBHD") || !strings.Contains(m.status, "1 of 50") {
		t.Fatalf("follows = %+v, status %q", m.follows, m.status)
	}
	run(m, cmd)

	s := m.follows[0]
	if len(s.Entries) != 3 || s.NewCount() != 0 || s.Name != "MKBHD" {
		t.Errorf("after the first read: %+v", s)
	}
	if got := subs.Load(m.followsPath); len(got) != 1 || len(got[0].Entries) != 3 {
		t.Error("the list was not saved")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'S'}})
	if m.confirm == nil || !strings.Contains(m.confirm.prompt, "Unfollow MKBHD?") || len(m.follows) != 1 {
		t.Fatalf("unfollowing asks first: %+v", m.confirm)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if len(m.follows) != 0 || !strings.Contains(m.status, "Unfollowed MKBHD") {
		t.Errorf("y unfollows it: %+v, %q", m.follows, m.status)
	}
}

func TestRReadsTheFeedsAndGFListsTheChannelsWithTheirNewVideos(t *testing.T) {
	ids := []string{"vid00000002", "vid00000001"}
	m := subsModel(t, &ids)
	run(m, follow(m))

	ids = []string{"vid00000004", "vid00000003", "vid00000002", "vid00000001"}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	if !strings.Contains(m.status, "Refreshing 1 feed") {
		t.Errorf("status = %q", m.status)
	}
	run(m, cmd)
	if !strings.Contains(m.status, "2 new videos in 1 channel") {
		t.Errorf("status = %q", m.status)
	}

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	run(m, cmd)
	if !m.viewingSubs() || len(m.items) != 1 || m.items[0].FeedNew != 2 {
		t.Fatalf("the list of channels: %+v", m.items)
	}
	screen := ansi.Strip(m.renderResultRows(70, 12))
	if !strings.Contains(screen, "MKBHD") || !strings.Contains(screen, "2 NEW") || !strings.Contains(screen, "last video") {
		t.Errorf("the card:\n%s", screen)
	}

	// Enter lists the videos of the feed, the new ones marked.
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	run(m, cmd)
	if len(m.items) != 4 || m.items[0].FeedNew != 1 || m.items[1].FeedNew != 1 || m.items[2].FeedNew != 0 {
		t.Fatalf("the feed: %+v", m.items)
	}
	if screen := ansi.Strip(m.renderResultRows(70, 12)); !strings.Contains(screen, "NEW") || !strings.Contains(screen, "Video vid00000004") {
		t.Errorf("the feed on screen:\n%s", screen)
	}
	if m.follows[0].NewCount() != 0 {
		t.Error("opening the channel counts as looking at it")
	}

	// Esc comes back to the channels, and they do not say new any more.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !m.viewingSubs() || m.items[0].FeedNew != 0 {
		t.Errorf("back in the channels: %+v", m.items)
	}
}

// follow presses S and answers y to the question.
func follow(m *Model) tea.Cmd {
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'S'}})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})

	return cmd
}

// drain runs a command, and the commands inside a batch.
func drain(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}

	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, drain(c)...)
		}

		return out
	}
	if msg == nil {
		return nil
	}

	return []tea.Msg{msg}
}

func TestAMarksEveryChannelAsSeenAndTheLimitIsKept(t *testing.T) {
	ids := []string{"vid00000001"}
	m := subsModel(t, &ids)
	for i := 0; i < subs.Limit; i++ {
		id := fmt.Sprintf("UC%022d", i)
		m.follows, _ = subs.Add(m.follows, subs.Sub{ID: id, Name: id, Entries: []subs.Entry{{ID: "vid00000001", Published: 50}}})
	}

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'S'}})
	if m.confirm != nil || len(m.follows) != subs.Limit || !strings.Contains(m.status, "as many channels as allowed") {
		t.Errorf("follows = %d, status %q", len(m.follows), m.status)
	}

	m.items = m.subCards()
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	if videos, _ := m.newVideos(); videos != 0 || m.items[0].FeedNew != 0 {
		t.Errorf("new = %d, first card %+v", videos, m.items[0])
	}
}

func TestTheStartSaysHowManyVideosAreNewAndASentinelFeedFailureIsReported(t *testing.T) {
	ids := []string{"vid00000001"}
	m := subsModel(t, &ids)
	m.follows = []subs.Sub{{ID: testChannel, Name: "MKBHD", SeenAt: 1, Entries: []subs.Entry{{ID: "vid00000001", Published: 5}}}}
	m.Init()
	if !strings.Contains(m.status, "1 new video in 1 channel") {
		t.Errorf("status = %q", m.status)
	}

	m.applyFeeds(feedRefreshMsg{results: []feedResult{{id: testChannel, err: fmt.Errorf("YouTube answered HTTP 500")}}})
	if !strings.Contains(m.status, "Could not refresh the feeds") || !strings.Contains(m.status, "HTTP 500") {
		t.Errorf("status = %q", m.status)
	}
	if len(m.follows[0].Entries) != 1 {
		t.Error("a failed read must keep what was read before")
	}
}

func TestWithoutAFileTheSubscriptionKeysSayTheyAreNotAvailable(t *testing.T) {
	m := New("")
	m.width, m.height = 120, 40
	m.searchMode = false
	m.items = []media.Video{{ID: "video000001", Title: "x", ChannelID: testChannel}}
	for _, key := range []rune{'S', 'R'} {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
		if !strings.Contains(m.status, "are off") {
			t.Errorf("%c: status = %q", key, m.status)
		}
	}
}

func TestACardShowsWhatEveryChannelResultShowsAndKeepsWhatThePageSaid(t *testing.T) {
	ids := []string{"vid00000001"}
	m := subsModel(t, &ids)
	m.follows = []subs.Sub{{ID: testChannel, Name: "MKBHD", SeenAt: 1, Entries: []subs.Entry{{ID: "vid00000001", Published: 5}}}}
	m.items = m.subCards()
	m.selected = 0

	// The page of the channel is read when its card is selected.
	m.channelDescs = map[string]int{testChannel: descAsked}
	m.applyChannelDescription(channelDescMsg{id: testChannel, text: "Reviews.", handle: "@mkbhd", subs: 20_000_000, verified: true})

	if len(m.items) != 1 || m.items[0].Description != "Reviews." || !m.items[0].ChannelVerified {
		t.Fatalf("the card = %+v", m.items[0])
	}
	screen := ansi.Strip(m.renderResultRows(90, 12))
	for _, want := range []string{"MKBHD", "@mkbhd", "20.0M subscribers", "last video", "1 NEW"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the card lacks %q:\n%s", want, screen)
		}
	}
	if !strings.Contains(channelTitle(m.items[0]), media.Video{ChannelVerified: true}.ChannelBadge()) {
		t.Error("the card has the verified mark")
	}

	saved := subs.Load(m.followsPath)
	if len(saved) != 1 || saved[0].Handle != "@mkbhd" || saved[0].Subscribers != 20_000_000 || !saved[0].Verified {
		t.Errorf("the page was not kept: %+v", saved)
	}
	if card := m.subCards()[0]; card.UploaderID != "@mkbhd" || card.SubscriberCount != 20_000_000 || !card.ChannelVerified {
		t.Errorf("a new card has what was kept: %+v", card)
	}
}

func TestSubscribingFromAChannelResultKeepsItsHandleAndBadge(t *testing.T) {
	ids := []string{"vid00000001"}
	m := subsModel(t, &ids)
	m.items = []media.Video{{
		ID: testChannel, Title: "MKBHD", WebpageURL: channelAddress(testChannel),
		UploaderID: "@mkbhd", SubscriberCount: 20_000_000, ChannelVerified: true, ChannelArtist: true,
	}}

	follow(m)
	if len(m.follows) != 1 || m.follows[0].Handle != "@mkbhd" || m.follows[0].Subscribers != 20_000_000 || !m.follows[0].Verified || !m.follows[0].Artist {
		t.Errorf("follows = %+v", m.follows)
	}
}

func TestSubCardsHaveTheSavedLogoAndDescription(t *testing.T) {
	m := &Model{follows: []subs.Sub{{
		ID: "UCabcdefghijklmnopqrstuv", Name: "A", Avatar: "https://yt3.ggpht.com/a", Description: "About A",
	}}}

	cards := m.subCards()
	if len(cards) != 1 || cards[0].Thumbnail != "https://yt3.ggpht.com/a" || cards[0].Description != "About A" {
		t.Errorf("the card should have the saved logo and text: %+v", cards)
	}
	if len(cards[0].ThumbnailCandidates()) == 0 {
		t.Error("the saved logo should be a thumbnail to download")
	}
}

func notifyingModel(t *testing.T) (*Model, chan string) {
	t.Helper()
	ids := []string{"vid00000001"}
	m := subsModel(t, &ids)
	m.cfg.Subs.Notify = true
	sent := make(chan string, 4)
	m.SetNotifier(func(title, body string) error {
		sent <- title + "|" + body
		return nil
	})
	m.follows = []subs.Sub{{ID: testChannel, Name: "MKBHD", SeenAt: 100, Checked: 1}}

	return m, sent
}

func newEntryResult() subs.Result {
	return subs.Result{Entries: []subs.Entry{{ID: "vid00000001", Title: "New", Published: 500}}}
}

func TestARefreshThatFindsNewVideosNotifiesTheDesktop(t *testing.T) {
	m, sent := notifyingModel(t)
	m.applyFeeds(feedRefreshMsg{results: []feedResult{{id: testChannel, result: newEntryResult()}}})

	select {
	case got := <-sent:
		if got != "ytwatch brought 1 new video!|Channels with new videos: 1" {
			t.Errorf("notification = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no notification was sent")
	}
}

func TestNoNotificationWhenQuietOffOrNothingNew(t *testing.T) {
	m, sent := notifyingModel(t)
	m.applyFeeds(feedRefreshMsg{quiet: true, results: []feedResult{{id: testChannel, result: newEntryResult()}}})

	m, off := notifyingModel(t)
	m.cfg.Subs.Notify = false
	m.applyFeeds(feedRefreshMsg{results: []feedResult{{id: testChannel, result: newEntryResult()}}})

	m, none := notifyingModel(t)
	m.applyFeeds(feedRefreshMsg{results: []feedResult{{id: testChannel, result: subs.Result{NotModified: true}}}})

	time.Sleep(100 * time.Millisecond)
	for name, ch := range map[string]chan string{"quiet": sent, "off": off, "nothing new": none} {
		select {
		case got := <-ch:
			t.Errorf("%s: unexpected notification %q", name, got)
		default:
		}
	}
}

func TestNewVideosHaveTheirOwnBadgeBesideTheKindBadge(t *testing.T) {
	short := media.Video{ID: "short000001", Short: true, FeedNew: 1}
	if got := newBadge(short); got != "NEW" {
		t.Errorf("new badge = %q", got)
	}
	if label, _ := badgeInfo(short); label != "⚡ SHORT" {
		t.Errorf("the kind badge stays on its own: %q", label)
	}

	card := media.Video{ID: testChannel, FeedCard: true, FeedNew: 3}
	if newBadge(card) != "3 NEW" {
		t.Errorf("card new badge = %q", newBadge(card))
	}
	if label, _ := badgeInfo(card); label != "RSS" {
		t.Errorf("a followed channel says RSS: %q", label)
	}
	if newBadge(media.Video{}) != "" {
		t.Error("nothing new, no badge")
	}
}

func TestXHidesTheShortsOfAFollowedChannelOnItsCard(t *testing.T) {
	m := New("")
	m.width, m.height = 120, 40
	m.followsPath = filepath.Join(t.TempDir(), "subs.json")
	m.follows = []subs.Sub{{ID: "UCabcdefghijklmnopqrstuv", Name: "A", Entries: []subs.Entry{
		{ID: "short000001", Published: 300, Short: true},
		{ID: "video000001", Published: 200},
	}}}
	m.items = m.subCards()
	m.searchMode = false

	typeKey(m, "x")
	if !m.follows[0].HideShorts || !m.items[0].FeedNoShorts || m.items[0].FeedLast != 200 {
		t.Fatalf("hidden: %+v, card %+v", m.follows[0], m.items[0])
	}
	if got := feedVideos(m.follows[0]); len(got) != 1 || got[0].IsShort() {
		t.Fatalf("feed = %+v", got)
	}

	typeKey(m, "x")
	if m.follows[0].HideShorts || len(feedVideos(m.follows[0])) != 2 {
		t.Fatal("x did not show the Shorts again")
	}
}

func TestChannelPagesFillTheCardsAfterARefresh(t *testing.T) {
	m := New("")
	m.width, m.height = 120, 40
	m.followsPath = filepath.Join(t.TempDir(), "subs.json")
	full := subs.Sub{ID: "UCzzzzzzzzzzzzzzzzzzzzzz", Name: "B", Handle: "@b", Subscribers: 5, Avatar: "https://yt3.ggpht.com/b", Description: "About B"}
	m.follows = []subs.Sub{{ID: "UCabcdefghijklmnopqrstuv", Name: "A"}, full}

	if !needsPage(m.follows[0], 1000000) || needsPage(full, 1000000) {
		t.Fatal("only the incomplete card needs its page")
	}

	m.items = m.subCards()
	// A page that was read lately is not read again, even when it said little.
	asked := m.follows[0]
	asked.PageAt = 1000000 - 60
	if needsPage(asked, 1000000) {
		t.Fatal("a page read a minute ago is asked for again")
	}
	m.applyChannelPages(channelPagesMsg{pages: []channelDescMsg{
		{id: "UCabcdefghijklmnopqrstuv", handle: "@a", subs: 1200, text: "About A"},
		{id: "UCnotfollowednotfollow", handle: "@x", subs: 9},
	}})

	if got := m.follows[0]; got.Handle != "@a" || got.Subscribers != 1200 || got.Description != "About A" {
		t.Fatalf("follow = %+v", got)
	}
	for _, v := range m.items {
		if v.ID == "UCabcdefghijklmnopqrstuv" && v.SubscriberCount != 1200 {
			t.Fatalf("card = %+v", v)
		}
	}
}

func TestAFilterStaysOnWhenTheListOfChannelsChanges(t *testing.T) {
	ids := []string{"vid00000001"}
	m := subsModel(t, &ids)
	other := "UC" + strings.Repeat("b", 22)
	m.follows = []subs.Sub{{ID: testChannel, Name: "MKBHD"}, {ID: other, Name: "Other"}}
	m.items = m.subCards()
	m.ranks = []int{0, 10}

	m.startNarrow()
	m.applyNarrow("mkb")
	m.unfollow(testChannel, "MKBHD")
	if len(m.items) != 0 {
		t.Errorf("the filter was lost: %d channels shown", len(m.items))
	}

	m.clearNarrow()
	if len(m.items) != 1 || m.items[0].ID != other {
		t.Errorf("the channel that is not followed came back: %+v", m.items)
	}
}
