package youtube

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/geovannewashington/ytwatch/internal/locale"
	"github.com/geovannewashington/ytwatch/internal/media"
)

func TestSearchIncludesLiveOrientedResults(t *testing.T) {
	binDir := t.TempDir()
	fake := `#!/bin/sh
args="$*"
case "$args" in
  *LIVEPAGE*)
    printf '%s\n' '{"id":"live12345","title":"Live coding right now","webpage_url":"https://www.youtube.com/watch?v=live12345","live_status":"is_live"}'
    printf '%s\n' '{"id":"video12345","title":"Go interfaces recorded","webpage_url":"https://www.youtube.com/watch?v=video12345"}'
    ;;
  *'ytsearch50:Go interfaces'*)
    printf '%s\n' '{"id":"video12345","title":"Go interfaces recorded","webpage_url":"https://www.youtube.com/watch?v=video12345"}'
    ;;
esac
`
	fakePath := filepath.Join(binDir, "yt-dlp")
	fake = strings.ReplaceAll(fake, "LIVEPAGE", "'"+resultsURL("Go interfaces", Filters{Type: TypeLive})+"'")
	if err := os.WriteFile(fakePath, []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	oldPath := os.Getenv("PATH")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+oldPath)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var mu sync.Mutex
	var events []Event
	Search(ctx, "Go interfaces", Filters{}, nil, locale.Locale{}, func(event Event) {
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
	})

	mu.Lock()
	defer mu.Unlock()
	results := make(map[string]media.Video)
	for _, event := range events {
		if event.Kind == EventResult || event.Kind == EventDetails {
			results[event.Video.ID] = event.Video
		}
	}
	if len(results) != 2 {
		t.Fatalf("got %d unique results, want two: %#v", len(results), results)
	}
	live, ok := results["live12345"]
	if !ok {
		t.Fatal("live-oriented query did not return the current livestream")
	}
	if !live.IsCurrentlyLive() {
		t.Fatalf("live result wasn't classified as live: status=%q is_live=%v", live.LiveStatus, live.IsLive)
	}
	if !strings.Contains(live.Title, "Live") {
		t.Fatalf("unexpected live result title: %q", live.Title)
	}
}

func TestPlaylistSearchURL(t *testing.T) {
	got := playlistSearchURL("go tutorial & more")
	want := "https://www.youtube.com/results?search_query=go+tutorial+%26+more&sp=EgIQAw%253D%253D"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// The main query keeps YouTube's order, a playlist comes after a few results,
// and the live query adds only streams that are on air, after the rest.
func TestSearchRanksResultsAndKeepsOnlyLiveFromTheLiveQuery(t *testing.T) {
	binDir := t.TempDir()
	fake := `#!/bin/sh
args="$*"
case "$args" in
  *--dump-single-json*) exit 1 ;;
  *LIVEPAGE*)
    printf '%s\n' '{"id":"junk000001","title":"Unrelated video"}'
    printf '%s\n' '{"id":"stream00001","title":"A stream","live_status":"is_live"}'
    ;;
  *'ytsearch50:topic'*)
    printf '%s\n' '{"id":"first000001","title":"First"}'
    printf '%s\n' '{"id":"second00001","title":"Second"}'
    printf '%s\n' '{"id":"third000001","title":"Third"}'
    ;;
  *results?search_query=*)
    printf '%s\n' '{"id":"PLplaylist000000000000000000000001","title":"A playlist","_type":"url","url":"https://www.youtube.com/playlist?list=PLplaylist000000000000000000000001"}'
    ;;
esac
`
	fake = strings.ReplaceAll(fake, "LIVEPAGE", "'"+resultsURL("topic", Filters{Type: TypeLive})+"'")
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var mu sync.Mutex
	rank := map[string]int{}
	Search(ctx, "topic", Filters{}, nil, locale.Locale{}, func(event Event) {
		if event.Kind == EventResult {
			mu.Lock()
			rank[event.Video.ID] = event.Rank
			mu.Unlock()
		}
	})
	if _, found := rank["junk000001"]; found {
		t.Error("a video from the live query that is not live must be dropped")
	}
	order := []string{
		"first000001",
		"second00001",
		"third000001",
		"PLplaylist000000000000000000000001",
		"stream00001",
	}
	for i := 1; i < len(order); i++ {
		a, aok := rank[order[i-1]]
		b, bok := rank[order[i]]
		if !aok || !bok || a >= b {
			t.Fatalf("want %s (rank %d) above %s (rank %d); all ranks: %v", order[i-1], a, order[i], b, rank)
		}
	}
}

func TestSearchPassesTheLocaleToYtDlpAndTheShortsPage(t *testing.T) {
	binDir := t.TempDir()
	log := filepath.Join(binDir, "args.log")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\nexit 1\n"
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := fetchResultsPage
	defer func() { fetchResultsPage = old }()
	var (
		mu              sync.Mutex
		pageURL, accept string
	)
	fetchResultsPage = func(_ context.Context, u string, loc locale.Locale) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		pageURL, accept = u, loc.AcceptLanguage()
		return nil, errors.New("offline")
	}

	Search(
		context.Background(),
		"topic",
		Filters{},
		nil,
		locale.Locale{Language: "pt-BR", Region: "BR"},
		func(Event) {},
	)

	data, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 3 {
		t.Fatalf("expected the three searches to run yt-dlp, got %q", lines)
	}
	for _, line := range lines {
		if !strings.Contains(line, "--extractor-args youtube:lang=pt-BR") || !strings.Contains(line, "--xff BR") {
			t.Errorf("yt-dlp was run without the locale: %s", line)
		}
	}
	if !strings.Contains(pageURL, "hl=pt-BR&gl=BR") || accept != "pt-BR,en;q=0.5" {
		t.Errorf("the Shorts page was asked for with %q and Accept-Language %q", pageURL, accept)
	}
}

// Two results from different sources must never share a rank, or the order
// would depend on which query finishes first.
func TestRanksOfDifferentSourcesNeverTie(t *testing.T) {
	seen := map[int]string{}
	add := func(rank int, source string) {
		if other, found := seen[rank]; found {
			t.Errorf("rank %d is used by %s and by %s", rank, other, source)
		}
		seen[rank] = source
	}
	for p := 0; p < fetchCount(videoResultCount, map[media.Kind]bool{media.KindPastLive: true}); p++ {
		add(mainRanking.at(p), "main")
	}
	for p := 0; p < playlistCount; p++ {
		add(playlistRanking.at(p), "playlist")
	}
	for p := 0; p < liveResultCount; p++ {
		add(liveRanking.at(p), "live")
	}
	// A search can have Shorts that match the query and Shorts that do not,
	// so both kinds count.
	matching, other := shortRanking("a"), shortRanking("zzz")
	for p := 0; p < shortResultCount; p++ {
		add(matching(p, "a b"), "matching Short")
	}
	for p := 0; p < shortResultCount; p++ {
		add(other(p, "unrelated"), "other Short")
	}
}

// Several videos share one yt-dlp run, and each result is matched to its video
// by id, whatever the order of the output.
func TestFetchDetailsBatchSharesVideosBetweenRuns(t *testing.T) {
	binDir := t.TempDir()
	log := filepath.Join(binDir, "runs.log")
	fake := "#!/bin/sh\necho run >> " + log + "\n" +
		`printf '%s\n' '{"id":"bbbbbbbbbbb","title":"B","duration":20}'` + "\n" +
		`printf '%s\n' '{"id":"aaaaaaaaaaa","title":"A","duration":10}'` + "\n"
	fake = strings.ReplaceAll(fake, "LIVEPAGE", "'"+resultsURL("topic", Filters{Type: TypeLive})+"'")
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// No watch page can be read, so yt-dlp is asked, in one run for each of the two.
	oldFetch := fetchResultsPage
	defer func() { fetchResultsPage = oldFetch }()
	fetchResultsPage = func(context.Context, string, locale.Locale) ([]byte, error) {
		return nil, errors.New("offline")
	}

	videos := []media.Video{{ID: "aaaaaaaaaaa", Title: "a"}, {ID: "bbbbbbbbbbb", Title: "b"}}
	got := map[string]float64{}
	err := FetchDetailsBatch(context.Background(), videos, locale.Locale{}, func(v media.Video) {
		if !v.Detailed {
			t.Errorf("%s should be marked as detailed", v.ID)
		}
		got[v.ID] = v.Duration
	})
	if err != nil {
		t.Fatal(err)
	}
	if got["aaaaaaaaaaa"] != 10 || got["bbbbbbbbbbb"] != 20 {
		t.Fatalf("details were matched to the wrong videos: %v", got)
	}
	data, _ := os.ReadFile(log)
	if runs := strings.Count(string(data), "run"); runs != 2 {
		t.Fatalf("yt-dlp ran %d times, want 2", runs)
	}
}

func TestSearchPutsTheLiveStreamOfTheMatchedChannelFirst(t *testing.T) {
	binDir := t.TempDir()
	fake := `#!/bin/sh
args="$*"
case "$args" in
  *--dump-single-json*) exit 1 ;;
  *LIVEPAGE*)
    printf '%s\n' '{"id":"stream00001","title":"Own stream","live_status":"is_live","channel_id":"UCchannel1"}'
    printf '%s\n' '{"id":"stream00002","title":"Other stream","live_status":"is_live","channel_id":"UCother"}'
    ;;
  *'ytsearch50:topic'*)
    printf '%s\n' '{"id":"UCchannel1","title":"Topic","url":"https://www.youtube.com/channel/UCchannel1"}'
    printf '%s\n' '{"id":"first000001","title":"First","channel_id":"UCchannel1"}'
    printf '%s\n' '{"id":"second00001","title":"Second"}'
    ;;
esac
`
	fake = strings.ReplaceAll(fake, "LIVEPAGE", "'"+resultsURL("topic", Filters{Type: TypeLive})+"'")
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var mu sync.Mutex
	rank := map[string]int{}
	Search(ctx, "topic", Filters{}, nil, locale.Locale{}, func(event Event) {
		if event.Kind == EventResult {
			mu.Lock()
			rank[event.Video.ID] = event.Rank
			mu.Unlock()
		}
	})
	if rank["UCchannel1"] >= rank["first000001"] {
		t.Errorf("the channel is listed where it was found, ranks: %v", rank)
	}
	if rank["stream00001"] >= rank["first000001"] {
		t.Errorf("the channel's own stream should come first, ranks: %v", rank)
	}
	if rank["stream00002"] <= rank["second00001"] {
		t.Errorf("a stream of another channel keeps its normal place, ranks: %v", rank)
	}
}

func TestFoldNameIgnoresAccentsCaseAndPunctuation(t *testing.T) {
	for in, want := range map[string]string{
		"CazéTV":    "cazetv",
		"Lofi Girl": "lofigirl",
		"Ação! 24h": "acao24h",
	} {
		if got := foldName(in); got != want {
			t.Errorf("foldName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChannelMatchByNameNeedsALongEnoughName(t *testing.T) {
	c := newTopChannel("cazetv ao vivo", 1)
	if !c.matches(media.Video{Channel: "CazéTV"}, "") {
		t.Error("the channel name inside the query should match")
	}
	if c.matches(media.Video{Channel: "Other Channel"}, "") {
		t.Error("a different channel must not match")
	}
	short := newTopChannel("go tutorial", 1)
	if short.matches(media.Video{Channel: "Go"}, "") {
		t.Error("a very short channel name must not match by name")
	}
	if c.matches(media.Video{Channel: "CazéTV", ChannelID: "UCa"}, "UCb") {
		t.Error("with a channel ID, only that channel matches")
	}
}

// runFakeSearch runs Search for "topic" with a fake yt-dlp and returns the rank
// of every result. No watch page can be read.
func runFakeSearch(t *testing.T, fake string) map[string]int {
	t.Helper()

	return runFakeSearchWithPages(t, fake, nil)
}

// runFakeSearchWithPages is runFakeSearch with watch pages, by video ID.
func runFakeSearchWithPages(t *testing.T, fake string, pages map[string][]byte) map[string]int {
	t.Helper()
	fakePages(t, pages)
	binDir := t.TempDir()
	fake = strings.ReplaceAll(fake, "LIVEPAGE", "'"+resultsURL("topic", Filters{Type: TypeLive})+"'")
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var mu sync.Mutex
	rank := map[string]int{}
	Search(ctx, "topic", Filters{}, nil, locale.Locale{}, func(event Event) {
		if event.Kind == EventResult {
			mu.Lock()
			rank[event.Video.ID] = event.Rank
			mu.Unlock()
		}
	})
	return rank
}

func TestSearchFindsTheChannelsStreamsByNameWhenNoChannelIsReturned(t *testing.T) {
	rank := runFakeSearch(t, `#!/bin/sh
case "$*" in
  *--dump-single-json*) exit 1 ;;
  *LIVEPAGE*)
    printf '%s\n' '{"id":"streamname01","title":"Named","live_status":"is_live","channel":"Tópic"}'
    printf '%s\n' '{"id":"streamother01","title":"Other","live_status":"is_live","channel":"Somebody"}'
    ;;
  *'ytsearch50:topic'*)
    printf '%s\n' '{"id":"first000001","title":"First"}'
    printf '%s\n' '{"id":"second00001","title":"Second"}'
    ;;
esac
`)
	if rank["streamname01"] >= rank["first000001"] {
		t.Errorf("a stream of the channel named in the query should come first, ranks: %v", rank)
	}
	if rank["streamother01"] <= rank["second00001"] {
		t.Errorf("a stream of another channel keeps its normal place, ranks: %v", rank)
	}
}

func TestSearchTakesTheChannelFromTheLivePageToo(t *testing.T) {
	rank := runFakeSearch(t, `#!/bin/sh
case "$*" in
  *--dump-single-json*) exit 1 ;;
  *LIVEPAGE*)
    printf '%s\n' '{"id":"UCchannel1","title":"Some name","url":"https://www.youtube.com/channel/UCchannel1"}'
    printf '%s\n' '{"id":"streamown001","title":"Own","live_status":"is_live","channel_id":"UCchannel1","channel":"Unrelated name"}'
    printf '%s\n' '{"id":"streamother01","title":"Other","live_status":"is_live","channel_id":"UCother","channel":"Topic"}'
    ;;
  *'ytsearch50:topic'*)
    printf '%s\n' '{"id":"first000001","title":"First"}'
    ;;
esac
`)
	if _, found := rank["UCchannel1"]; found {
		t.Error("the channel must not be a result")
	}
	if rank["streamown001"] >= rank["first000001"] {
		t.Errorf("the matched channel's stream should come first, ranks: %v", rank)
	}
	if rank["streamother01"] <= rank["first000001"] {
		t.Errorf("with a channel ID, a stream of another channel must not be boosted, ranks: %v", rank)
	}
}

func TestSearchFindsTheStreamsOfAChannelThatMatchesAnInexactQuery(t *testing.T) {
	// The query is not the name of the channel, so the name does not match, and
	// the live page does not list the streams of the channel at all. Only the
	// normal results page gives the channel, and its Streams tab the streams.
	rank := runFakeSearch(t, `#!/bin/sh
case "$*" in
  *--dump-single-json*) exit 1 ;;
  *LIVEPAGE*)
    printf '%s\n' '{"id":"streamother01","title":"Other","live_status":"is_live","channel_id":"UCother","channel":"Somebody"}'
    ;;
  *'/channel/UCchannel1/streams'*)
    printf '%s\n' '{"id":"upcoming0001","title":"Soon","live_status":"is_upcoming"}'
    printf '%s\n' '{"id":"streamown001","title":"Own","live_status":"is_live"}'
    printf '%s\n' '{"id":"streamold001","title":"Old","live_status":"was_live"}'
    ;;
  *'results?search_query=topic')
    printf '%s\n' '{"id":"UCchannel1","title":"A Different Name","url":"https://www.youtube.com/channel/UCchannel1"}'
    printf '%s\n' '{"id":"pagevideo001","title":"Only on the page"}'
    ;;
  *'ytsearch50:topic'*)
    printf '%s\n' '{"id":"first000001","title":"First"}'
    ;;
esac
`)
	if rank["streamown001"] >= rank["first000001"] {
		t.Errorf("the stream of the matched channel should come first, ranks: %v", rank)
	}
	if _, found := rank["UCchannel1"]; found {
		t.Error("the channel must not be a result")
	}
	if _, found := rank["pagevideo001"]; found {
		t.Error("the videos of the lookup page are not results")
	}
	for _, id := range []string{"upcoming0001", "streamold001"} {
		if _, found := rank[id]; found {
			t.Errorf("%s is not on air and must not come from the Streams tab", id)
		}
	}
	if rank["streamother01"] <= rank["first000001"] {
		t.Errorf("a stream of another channel keeps its normal place, ranks: %v", rank)
	}
}

// livePage is a watch page of a stream with its viewers.
func livePage(t *testing.T, id, viewers string) []byte {
	t.Helper()
	player := recordingPlayer(id)
	details := player["videoDetails"].(map[string]any)
	details["isLive"], details["isLiveContent"], details["lengthSeconds"] = true, true, "0"
	details["channelId"] = "UCchannel1"

	return watchPage(t, player, viewersData(true, viewers))
}

func TestChannelStreamsWithMoreViewersComeFirst(t *testing.T) {
	// The counts of the lists are wrong on purpose (the small one claims the
	// most), so the order must come from the watch pages. One stream is only on
	// the live page of the query, one has no readable page.
	rank := runFakeSearchWithPages(t, `#!/bin/sh
case "$*" in
  *--dump-single-json*) exit 1 ;;
  *'search_query=A+Different+Name&sp='*)
    printf '%s\n' '{"id":"streamsmall01","title":"Small","live_status":"is_live","channel_id":"UCchannel1","concurrent_view_count":900000}'
    printf '%s\n' '{"id":"streamother01","title":"Other","live_status":"is_live","channel_id":"UCother","concurrent_view_count":900000}'
    ;;
  *LIVEPAGE*)
    printf '%s\n' '{"id":"streamquery01","title":"Query","live_status":"is_live","channel_id":"UCchannel1","concurrent_view_count":5}'
    ;;
  *'/channel/UCchannel1/streams'*)
    printf '%s\n' '{"id":"streamsmall01","title":"Small","live_status":"is_live"}'
    printf '%s\n' '{"id":"streamnopage01","title":"No page","live_status":"is_live"}'
    printf '%s\n' '{"id":"streambig001","title":"Big","live_status":"is_live"}'
    ;;
  *'results?search_query=topic')
    printf '%s\n' '{"id":"UCchannel1","title":"A Different Name","url":"https://www.youtube.com/channel/UCchannel1"}'
    ;;
  *'ytsearch50:topic'*)
    printf '%s\n' '{"id":"first000001","title":"First"}'
    ;;
esac
`, map[string][]byte{
		"streambig001":  livePage(t, "streambig001", "43000"),
		"streamquery01": livePage(t, "streamquery01", "5000"),
		"streamsmall01": livePage(t, "streamsmall01", "800"),
	})
	order := []string{"streambig001", "streamquery01", "streamsmall01", "streamnopage01"}
	for i := 1; i < len(order); i++ {
		if rank[order[i-1]] >= rank[order[i]] {
			t.Errorf("%s should come before %s, ranks: %v", order[i-1], order[i], rank)
		}
	}
	if rank["streamnopage01"] >= rank["first000001"] {
		t.Errorf("every stream of the channel goes above the other results, ranks: %v", rank)
	}
	if _, found := rank["streamother01"]; found {
		t.Error("a stream of another channel is not one of the channel's")
	}
}

func TestHiddenKindsAreLeftOutUnlessTheFilterAsksForThem(t *testing.T) {
	all := []media.Kind{
		media.KindShort,
		media.KindPlaylist,
		media.KindLive,
		media.KindUpcoming,
		media.KindPastLive,
	}
	got := hiddenKinds(all, Filters{})
	for _, kind := range all {
		if !got[kind] {
			t.Errorf("kind %d should be hidden with no filter", kind)
		}
	}
	if hiddenKinds(all, Filters{Type: TypeShorts})[media.KindShort] {
		t.Error("a Shorts filter must show Shorts")
	}
	live := hiddenKinds(all, Filters{Type: TypeLive})
	if live[media.KindLive] || live[media.KindUpcoming] || !live[media.KindShort] {
		t.Errorf("a live filter shows live and upcoming only, got %v", live)
	}
	if hiddenKinds(nil, Filters{}) != nil {
		t.Error("nothing hidden should give no set")
	}
	videos := hiddenKinds(nil, Filters{Type: TypeVideos})
	if !videos[media.KindLive] || !videos[media.KindUpcoming] || videos[media.KindPastLive] {
		t.Errorf("the Videos filter leaves out streams on air or soon, but keeps recordings, got %v", videos)
	}
}

func TestSearchDropsHiddenKindsAndSkipsTheirQueries(t *testing.T) {
	binDir := t.TempDir()
	log := filepath.Join(binDir, "calls.log")
	fake := `#!/bin/sh
echo "$*" >> ` + log + `
case "$*" in
  *--dump-single-json*) exit 1 ;;
  *LIVEPAGE*)
    printf '%s\n' '{"id":"onair000001","title":"On air","live_status":"is_live"}'
    ;;
  *ytsearch*:topic*)
    printf '%s\n' '{"id":"plain000001","title":"Plain"}'
    printf '%s\n' '{"id":"vod0000001","title":"Recorded","live_status":"was_live"}'
    printf '%s\n' '{"id":"soon0000001","title":"Soon","live_status":"is_upcoming"}'
    ;;
esac
`
	fake = strings.ReplaceAll(fake, "LIVEPAGE", "'"+resultsURL("topic", Filters{Type: TypeLive})+"'")
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var mu sync.Mutex
	found := map[string]bool{}
	hide := []media.Kind{media.KindLive, media.KindUpcoming, media.KindPastLive, media.KindPlaylist}
	Search(ctx, "topic", Filters{}, hide, locale.Locale{}, func(event Event) {
		if event.Kind == EventResult {
			mu.Lock()
			found[event.Video.ID] = true
			mu.Unlock()
		}
	})
	if !found["plain000001"] {
		t.Error("a plain video must stay")
	}
	for _, id := range []string{"onair000001", "vod0000001", "soon0000001"} {
		if found[id] {
			t.Errorf("%s is a hidden kind and must not appear", id)
		}
	}
	calls, _ := os.ReadFile(log)
	if strings.Contains(string(calls), "--dump-single-json") {
		t.Errorf("a search must not look up details, calls:\n%s", calls)
	}
	if strings.Contains(string(calls), "sp=") {
		t.Errorf("the live and playlist pages must not be requested, calls:\n%s", calls)
	}
}

func TestFetchCountAsksForMoreOnlyWhenStreamsOrRecordingsAreHidden(t *testing.T) {
	if got := fetchCount(ResultLimit, nil); got != ResultLimit {
		t.Errorf("nothing hidden: got %d", got)
	}
	if got := fetchCount(
		ResultLimit,
		map[media.Kind]bool{media.KindShort: true, media.KindPlaylist: true},
	); got != ResultLimit {
		t.Errorf("Shorts and playlists come from other queries, so no extra: got %d", got)
	}
	if got := fetchCount(ResultLimit, map[media.Kind]bool{media.KindPastLive: true}); got != ResultLimit*3/2 {
		t.Errorf("hidden recordings need extra results: got %d", got)
	}
}

func TestSearchShowsTheFirstChannelsAmongTheResultsWithTheirMarks(t *testing.T) {
	binDir := t.TempDir()
	fake := `#!/bin/sh
case "$*" in
  *--dump-single-json*) exit 1 ;;
  *'ytsearch50:singer'*)
    printf '%s\n' '{"id":"first000001","title":"First"}'
    printf '%s\n' '{"id":"UCartist0000000000000000","title":"Singer","channel_is_verified":true,"url":"https://www.youtube.com/channel/UCartist0000000000000000"}'
    printf '%s\n' '{"id":"UCverified000000000000000","title":"Maker","channel_is_verified":true,"url":"https://www.youtube.com/channel/UCverified000000000000000"}'
    printf '%s\n' '{"id":"UCplain0000000000000000","title":"Third","url":"https://www.youtube.com/channel/UCplain0000000000000000"}'
    printf '%s\n' '{"id":"second00001","title":"Second"}'
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := fetchResultsPage
	t.Cleanup(func() { fetchResultsPage = old })
	fetchResultsPage = func(context.Context, string, locale.Locale) ([]byte, error) { return []byte(artistPage), nil }

	run := func(hide []media.Kind) (ranks map[string]int, marks map[string]string) {
		ranks, marks = map[string]int{}, map[string]string{}
		var mu sync.Mutex
		Search(context.Background(), "singer", Filters{}, hide, locale.Locale{}, func(e Event) {
			if e.Kind == EventResult {
				mu.Lock()
				ranks[e.Video.ID], marks[e.Video.ID] = e.Rank, e.Video.ChannelBadge()
				mu.Unlock()
			}
		})
		return ranks, marks
	}

	ranks, marks := run(nil)
	if _, found := ranks["UCplain0000000000000000"]; found || len(ranks) != 4 {
		t.Errorf("a search shows two channels at most: %v", ranks)
	}
	if ranks["UCartist0000000000000000"] == ranks["UCverified000000000000000"] ||
		ranks["first000001"] > ranks["UCartist0000000000000000"] || ranks["UCverified000000000000000"] > ranks["second00001"] {
		t.Errorf("the channels come where they were listed, with ranks that do not tie: %v", ranks)
	}
	if marks["UCartist0000000000000000"] == "" || marks["UCartist0000000000000000"] == marks["UCverified000000000000000"] {
		t.Errorf("the artist channel has its own mark: %q", marks)
	}

	ranks, _ = run([]media.Kind{media.KindChannel})
	if len(ranks) != 2 {
		t.Errorf("hidden channels are not shown: %v", ranks)
	}
}

func TestFoldNameCanRunInManyGoroutines(t *testing.T) {
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				if got := foldName("CazéTV - Ñandú!"); got != "cazetvnandu" {
					t.Errorf("foldName = %q", got)
					return
				}
			}
		}()
	}
	wg.Wait()
}
