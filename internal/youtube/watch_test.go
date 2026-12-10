package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/locale"
	"github.com/geovannewashington/ytwatch/internal/media"
)

// watchPage builds a page like YouTube's: the two JSON values are assigned to
// variables inside scripts, with other code around them.
func watchPage(t *testing.T, player, data map[string]any) []byte {
	t.Helper()

	playerJSON, err := json.Marshal(player)
	if err != nil {
		t.Fatal(err)
	}

	dataJSON, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}

	return []byte("<html><script>var ytInitialPlayerResponse = " + string(playerJSON) +
		";var meta = {};</script><script>var ytInitialData = " + string(dataJSON) +
		";</script></html>")
}

// viewersData is the part of ytInitialData that holds the viewer count.
func viewersData(live bool, count string) map[string]any {
	return map[string]any{"contents": map[string]any{"twoColumnWatchNextResults": map[string]any{
		"results": map[string]any{"results": map[string]any{"contents": []any{
			map[string]any{"videoPrimaryInfoRenderer": map[string]any{"viewCount": map[string]any{
				"videoViewCountRenderer": map[string]any{"isLive": live, "originalViewCount": count},
			}}},
		}}},
	}}}
}

func recordingPlayer(id string) map[string]any {
	return map[string]any{
		"playabilityStatus": map[string]any{"status": "OK"},
		"videoDetails": map[string]any{
			"videoId": id, "title": "A recording", "lengthSeconds": "653",
			"channelId": "UCchannel1", "author": "Some Channel", "viewCount": "1148269",
			"shortDescription": "The description\nof the video.",
		},
		"microformat": map[string]any{"playerMicroformatRenderer": map[string]any{
			"publishDate": "2025-12-04T10:00:30-08:00",
		}},
	}
}

func TestParseWatchPageReadsARecording(t *testing.T) {
	page := watchPage(t, recordingPlayer("abcdefghijk"), viewersData(false, "1148296"))

	video, err := parseWatchPage(page, "abcdefghijk")
	if err != nil {
		t.Fatal(err)
	}

	if video.Title != "A recording" || video.Channel != "Some Channel" || video.ChannelID != "UCchannel1" {
		t.Errorf("title or channel wrong: %+v", video)
	}
	if video.Duration != 653 || video.ViewCount != 1148269 {
		t.Errorf("length %v or views %d wrong", video.Duration, video.ViewCount)
	}
	if video.Description != "The description\nof the video." {
		t.Errorf("description = %q", video.Description)
	}
	if video.UploadDate != "20251204" || video.Timestamp == 0 {
		t.Errorf("date: upload %q timestamp %v", video.UploadDate, video.Timestamp)
	}
	if video.LiveStatus != "not_live" || video.IsLive || video.ConcurrentViewers != 0 {
		t.Errorf("a recording is not live: %+v", video)
	}
}

func TestParseWatchPageReadsALiveStreamWithItsViewers(t *testing.T) {
	player := recordingPlayer("abcdefghijk")
	details := player["videoDetails"].(map[string]any)
	details["isLive"], details["isLiveContent"], details["lengthSeconds"] = true, true, "0"
	player["microformat"] = map[string]any{"playerMicroformatRenderer": map[string]any{
		"publishDate":          "2026-08-19T00:31:51-07:00",
		"liveBroadcastDetails": map[string]any{"isLiveNow": true, "startTimestamp": "2026-08-19T07:43:43+00:00"},
	}}

	video, err := parseWatchPage(watchPage(t, player, viewersData(true, "10585")), "abcdefghijk")
	if err != nil {
		t.Fatal(err)
	}

	if !video.IsCurrentlyLive() || video.LiveStatus != "is_live" {
		t.Errorf("should be live: %+v", video)
	}
	if video.ConcurrentViewers != 10585 {
		t.Errorf("viewers = %d, want 10585", video.ConcurrentViewers)
	}
	if video.ReleaseTimestamp == 0 || video.Duration != 0 {
		t.Errorf("start %v or length %v wrong", video.ReleaseTimestamp, video.Duration)
	}
}

func TestParseWatchPageDoesNotCountPeopleWaitingForAnUpcomingStream(t *testing.T) {
	player := recordingPlayer("abcdefghijk")
	details := player["videoDetails"].(map[string]any)
	details["isUpcoming"], details["isLiveContent"], details["lengthSeconds"] = true, true, "0"

	// An upcoming stream's counter says "23 waiting", and has isLive set.
	video, err := parseWatchPage(watchPage(t, player, viewersData(true, "23")), "abcdefghijk")
	if err != nil {
		t.Fatal(err)
	}

	if !video.IsUpcoming() || video.WasLive {
		t.Errorf("should be upcoming and not a past stream: %+v", video)
	}
	if video.ConcurrentViewers != 0 {
		t.Errorf("waiting people are not viewers, got %d", video.ConcurrentViewers)
	}
}

func TestParseWatchPageKnowsAPastStreamAndAShort(t *testing.T) {
	past := recordingPlayer("abcdefghijk")
	past["videoDetails"].(map[string]any)["isLiveContent"] = true
	video, err := parseWatchPage(watchPage(t, past, nil), "abcdefghijk")
	if err != nil {
		t.Fatal(err)
	}
	if !video.IsPastLive() {
		t.Errorf("a recorded stream should be a past live: %+v", video)
	}

	short := recordingPlayer("abcdefghijk")
	short["videoDetails"].(map[string]any)["lengthSeconds"] = "13"
	short["streamingData"] = map[string]any{"adaptiveFormats": []any{
		map[string]any{"mimeType": "audio/mp4"},
		map[string]any{"width": 720, "height": 1280},
	}}
	video, err = parseWatchPage(watchPage(t, short, nil), "abcdefghijk")
	if err != nil {
		t.Fatal(err)
	}
	if !video.IsShort() {
		t.Errorf("a tall 13 second video should be a Short: %+v", video)
	}
}

func TestParseWatchPageRejectsPagesThatAreNotTheVideo(t *testing.T) {
	for name, page := range map[string][]byte{
		"consent page":    []byte("<html>Before you continue to YouTube</html>"),
		"wrong video":     watchPage(t, recordingPlayer("zzzzzzzzzzz"), nil),
		"no video detail": watchPage(t, map[string]any{"playabilityStatus": map[string]any{"status": "LOGIN_REQUIRED"}}, nil),
		"broken json":     []byte("var ytInitialPlayerResponse = {\"videoDetails\": "),
	} {
		if _, err := parseWatchPage(page, "abcdefghijk"); err == nil {
			t.Errorf("%s should be an error", name)
		}
	}
}

// fakePages makes fetchResultsPage return a page for each video ID in pages,
// and an error for the others. It restores the real one when the test ends.
func fakePages(t *testing.T, pages map[string][]byte) {
	t.Helper()

	old := fetchResultsPage
	t.Cleanup(func() { fetchResultsPage = old })

	fetchResultsPage = func(_ context.Context, pageURL string, _ locale.Locale) ([]byte, error) {
		for id, page := range pages {
			if strings.Contains(pageURL, "v="+id) {
				return page, nil
			}
		}

		return nil, errors.New("offline")
	}
}

// fakeYtDlp installs a yt-dlp that logs its arguments, one run per line, and
// prints one video per ID it is given in the URLs.
func fakeYtDlp(t *testing.T) (log string) {
	t.Helper()

	binDir := t.TempDir()
	log = filepath.Join(binDir, "runs.log")
	fake := "#!/bin/sh\necho \"$*\" >> " + log + "\n" +
		`for arg in "$@"; do case "$arg" in *v=*) id="${arg##*v=}"; ` +
		`printf '{"id":"%s","title":"From yt-dlp","duration":42}\n' "$id" ;; esac; done` + "\n"
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	return log
}

func TestFetchDetailsBatchReadsWatchPagesWithoutRunningYtDlp(t *testing.T) {
	log := fakeYtDlp(t)
	fakePages(t, map[string][]byte{
		"aaaaaaaaaaa": watchPage(t, recordingPlayer("aaaaaaaaaaa"), nil),
		"bbbbbbbbbbb": watchPage(t, recordingPlayer("bbbbbbbbbbb"), nil),
	})

	var mu sync.Mutex
	got := map[string]media.Video{}
	err := FetchDetailsBatch(
		context.Background(),
		[]media.Video{{ID: "aaaaaaaaaaa"}, {ID: "bbbbbbbbbbb"}},
		locale.Locale{},
		func(v media.Video) {
			mu.Lock()
			got[v.ID] = v
			mu.Unlock()
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"aaaaaaaaaaa", "bbbbbbbbbbb"} {
		if v := got[id]; !v.Detailed || v.Duration != 653 || v.Description == "" {
			t.Errorf("%s: details missing: %+v", id, v)
		}
	}
	if data, _ := os.ReadFile(log); len(data) != 0 {
		t.Errorf("yt-dlp must not run when the pages can be read, it ran:\n%s", data)
	}
}

func TestFetchDetailsBatchAsksYtDlpOnlyAboutPagesItCouldNotRead(t *testing.T) {
	log := fakeYtDlp(t)
	fakePages(t, map[string][]byte{
		"aaaaaaaaaaa": watchPage(t, recordingPlayer("aaaaaaaaaaa"), nil),
		// bbbbbbbbbbb has no page: the fetch fails.
	})

	var mu sync.Mutex
	got := map[string]media.Video{}
	err := FetchDetailsBatch(
		context.Background(),
		[]media.Video{{ID: "aaaaaaaaaaa"}, {ID: "bbbbbbbbbbb"}, {ID: "not a video id"}},
		locale.Locale{},
		func(v media.Video) {
			mu.Lock()
			got[v.ID] = v
			mu.Unlock()
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if got["aaaaaaaaaaa"].Description == "" {
		t.Error("the readable page should give its details")
	}
	if got["bbbbbbbbbbb"].Title != "From yt-dlp" {
		t.Errorf("the unreadable page should come from yt-dlp: %+v", got["bbbbbbbbbbb"])
	}

	data, _ := os.ReadFile(log)
	runs := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(runs) != 1 {
		t.Fatalf("yt-dlp should run once, ran %d times:\n%s", len(runs), data)
	}
	if strings.Contains(runs[0], "v=aaaaaaaaaaa") {
		t.Errorf("yt-dlp must not be asked about the video whose page was read: %s", runs[0])
	}
}

func TestFetchDetailsBatchStopsWhenTheContextEnds(t *testing.T) {
	log := fakeYtDlp(t)
	fakePages(t, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	called := false
	_ = FetchDetailsBatch(ctx, []media.Video{{ID: "aaaaaaaaaaa"}}, locale.Locale{}, func(media.Video) { called = true })

	if called {
		t.Error("nothing should be reported after the context ended")
	}
	if data, _ := os.ReadFile(log); len(data) != 0 && strings.Contains(string(data), "aaaaaaaaaaa") {
		t.Errorf("yt-dlp must not be started for videos nobody wants any more:\n%s", data)
	}
}

// chatData is the part of ytInitialData that holds the chat panel.
func chatData(replay bool, token string) map[string]any {
	chat := map[string]any{"isReplay": replay}
	if token != "" {
		chat["continuations"] = []any{map[string]any{
			"reloadContinuationData": map[string]any{"continuation": token},
		}}
	}

	return map[string]any{"contents": map[string]any{"twoColumnWatchNextResults": map[string]any{
		"conversationBar": map[string]any{"liveChatRenderer": chat},
	}}}
}

func TestParseWatchPageReadsTheChatReplayToken(t *testing.T) {
	player := recordingPlayer("abcdefghijk")
	player["videoDetails"].(map[string]any)["isLiveContent"] = true

	for name, tc := range map[string]struct {
		data map[string]any
		want string
	}{
		"replay":           {chatData(true, "op2w0wRyGl5Da-_x%3D"), "op2w0wRyGl5Da-_x%3D"},
		"replay, no token": {chatData(true, ""), ""},
		"live chat":        {chatData(false, "op2w0wRyGl5"), ""},
		"odd token":        {chatData(true, "a&b=c d"), ""},
		"no chat":          {viewersData(false, "10"), ""},
		"empty data":       {nil, ""},
	} {
		video, err := parseWatchPage(watchPage(t, player, tc.data), "abcdefghijk")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if video.ChatReplayToken != tc.want || video.HasChatReplay() != (tc.want != "") {
			t.Errorf("%s: token = %q, HasChatReplay = %v, want token %q",
				name, video.ChatReplayToken, video.HasChatReplay(), tc.want)
		}
	}
}

// ownerData is the part of ytInitialData that holds the marks next to the name
// of the channel.
func ownerData(styles ...string) map[string]any {
	badges := []any{}
	for _, style := range styles {
		badges = append(badges, map[string]any{"metadataBadgeRenderer": map[string]any{"style": style}})
	}

	return map[string]any{"contents": map[string]any{"twoColumnWatchNextResults": map[string]any{
		"results": map[string]any{"results": map[string]any{"contents": []any{
			map[string]any{"videoSecondaryInfoRenderer": map[string]any{"owner": map[string]any{
				"videoOwnerRenderer": map[string]any{"badges": badges},
			}}},
		}}},
	}}}
}

func TestParseWatchPageReadsTheChannelBadges(t *testing.T) {
	for name, tc := range map[string]struct {
		data             map[string]any
		verified, artist bool
	}{
		"verified":     {ownerData("BADGE_STYLE_TYPE_VERIFIED"), true, false},
		"artist":       {ownerData("BADGE_STYLE_TYPE_VERIFIED_ARTIST"), true, true},
		"both":         {ownerData("BADGE_STYLE_TYPE_VERIFIED", "BADGE_STYLE_TYPE_VERIFIED_ARTIST"), true, true},
		"another mark": {ownerData("BADGE_STYLE_TYPE_SOMETHING_NEW"), false, false},
		"no marks":     {ownerData(), false, false},
		"no data":      {nil, false, false},
	} {
		video, err := parseWatchPage(watchPage(t, recordingPlayer("abcdefghijk"), tc.data), "abcdefghijk")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if video.ChannelVerified != tc.verified || video.ChannelArtist != tc.artist {
			t.Errorf("%s: verified = %v, artist = %v", name, video.ChannelVerified, video.ChannelArtist)
		}
	}
}

func TestParseWatchPageReadsTheCreativeCommonsLicense(t *testing.T) {
	row := func(title, text, url string) map[string]any {
		return map[string]any{"metadataRowRenderer": map[string]any{
			"title": map[string]any{"runs": []any{map[string]any{"text": title}}},
			"contents": []any{map[string]any{"runs": []any{map[string]any{
				"text":               text,
				"navigationEndpoint": map[string]any{"commandMetadata": map[string]any{"webCommandMetadata": map[string]any{"url": url}}},
			}}}},
		}}
	}
	data := func(rows ...any) map[string]any {
		return map[string]any{"contents": map[string]any{"twoColumnWatchNextResults": map[string]any{
			"results": map[string]any{"results": map[string]any{"contents": []any{
				map[string]any{"videoSecondaryInfoRenderer": map[string]any{
					"metadataRowContainer": map[string]any{"metadataRowContainerRenderer": map[string]any{"rows": rows}},
				}},
			}}},
		}}}
	}

	for name, tc := range map[string]struct {
		data map[string]any
		want string
	}{
		"creative commons": {data(row("License", "Creative Commons Attribution license (reuse allowed)", "https://www.youtube.com/t/creative_commons")), "Creative Commons Attribution license (reuse allowed)"},
		"another language": {data(row("Licença", "Licença Creative Commons", "https://www.youtube.com/t/creative_commons")), "Licença Creative Commons"},
		"another row":      {data(row("Music", "A song", "https://www.youtube.com/results?search_query=a")), ""},
		"no rows":          {data(), ""},
		"no data":          {nil, ""},
	} {
		video, err := parseWatchPage(watchPage(t, recordingPlayer("abcdefghijk"), tc.data), "abcdefghijk")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if video.License != tc.want {
			t.Errorf("%s: license = %q, want %q", name, video.License, tc.want)
		}
	}
}

// markersData is the part of ytInitialData that holds lists of markers: the
// "most replayed" graph, or the chapters.
func markersData(kind string, scores ...float64) map[string]any {
	markers := []any{}
	for i, score := range scores {
		markers = append(markers, map[string]any{
			"startMillis": strconv.Itoa(i * 2000), "durationMillis": "2000", "intensityScoreNormalized": score,
		})
	}

	return map[string]any{"frameworkUpdates": map[string]any{"entityBatchUpdate": map[string]any{"mutations": []any{
		map[string]any{"payload": map[string]any{"macroMarkersListEntity": map[string]any{
			"markersList": map[string]any{"markerType": kind, "markers": markers},
		}}},
	}}}}
}

func TestParseWatchPageReadsTheMostReplayedGraph(t *testing.T) {
	for name, tc := range map[string]struct {
		data map[string]any
		want []float64
	}{
		"a graph":                  {markersData("MARKER_TYPE_HEATMAP", 1, 0.5, 0.25, 0), []float64{1, 0.5, 0.25, 0}},
		"scores are cut to 0-1":    {markersData("MARKER_TYPE_HEATMAP", 7, -3, 0.5), []float64{1, 0, 0.5}},
		"chapters are not a graph": {markersData("MARKER_TYPE_CHAPTERS", 1, 0.5), nil},
		"one point is no graph":    {markersData("MARKER_TYPE_HEATMAP", 1), nil},
		"no markers":               {nil, nil},
	} {
		video, err := parseWatchPage(watchPage(t, recordingPlayer("abcdefghijk"), tc.data), "abcdefghijk")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(video.Heatmap, tc.want) {
			t.Errorf("%s: Heatmap = %v, want %v", name, video.Heatmap, tc.want)
		}
	}

	many := make([]float64, maxHeatmap+50)
	for i := range many {
		many[i] = 0.5
	}
	video, _ := parseWatchPage(watchPage(t, recordingPlayer("abcdefghijk"), markersData("MARKER_TYPE_HEATMAP", many...)), "abcdefghijk")
	if len(video.Heatmap) != maxHeatmap {
		t.Errorf("a page cannot make the graph grow without limit: %d points", len(video.Heatmap))
	}
}

func TestParseWatchPageReadsTheStoryboardSpecOfALiveStream(t *testing.T) {
	const live = "https://i.ytimg.com/sb/abc/storyboard_live_90_3x3_b1/M$M.jpg?rs=x#159#90#3#3"

	player := recordingPlayer("abcdefghijk")
	details := player["videoDetails"].(map[string]any)
	details["isLive"], details["isLiveContent"], details["lengthSeconds"] = true, true, "0"
	player["storyboards"] = map[string]any{"playerLiveStoryboardSpecRenderer": map[string]any{"spec": live}}

	video, err := parseWatchPage(watchPage(t, player, nil), "abcdefghijk")
	if err != nil || video.StoryboardSpec != live {
		t.Errorf("spec = %q, err = %v", video.StoryboardSpec, err)
	}
}

func TestParseWatchPageReadsTheStoryboardSpec(t *testing.T) {
	player := recordingPlayer("abcdefghijk")
	player["storyboards"] = map[string]any{"playerStoryboardSpecRenderer": map[string]any{"spec": "https://i.ytimg.com/sb/abc/storyboard3_L$L/$N.jpg?sqp=x|48#27#100#10#10#0#default#rs$A"}}

	video, err := parseWatchPage(watchPage(t, player, nil), "abcdefghijk")
	if err != nil || video.StoryboardSpec != "https://i.ytimg.com/sb/abc/storyboard3_L$L/$N.jpg?sqp=x|48#27#100#10#10#0#default#rs$A" {
		t.Errorf("spec = %q, err = %v", video.StoryboardSpec, err)
	}

	plain, _ := parseWatchPage(watchPage(t, recordingPlayer("abcdefghijk"), nil), "abcdefghijk")
	if plain.StoryboardSpec != "" {
		t.Error("a page without storyboards has no spec")
	}
}

func TestCaptionsAreKnownOnlyWhenThePageIsPlayable(t *testing.T) {
	withCaptions := recordingPlayer("abcdefghijk")
	withCaptions["captions"] = map[string]any{"playerCaptionsTracklistRenderer": map[string]any{
		"captionTracks": []any{map[string]any{"languageCode": "en"}},
	}}
	video, err := parseWatchPage(watchPage(t, withCaptions, nil), "abcdefghijk")
	if err != nil || !video.CaptionsKnown || !video.Captions {
		t.Fatalf("captions: %+v, err %v", video, err)
	}

	video, err = parseWatchPage(watchPage(t, recordingPlayer("abcdefghijk"), nil), "abcdefghijk")
	if err != nil || !video.CaptionsKnown || video.Captions {
		t.Fatalf("no captions: %+v, err %v", video, err)
	}

	// An age-restricted page has the video but never the caption list.
	locked := recordingPlayer("abcdefghijk")
	locked["playabilityStatus"] = map[string]any{"status": "LOGIN_REQUIRED"}
	video, err = parseWatchPage(watchPage(t, locked, nil), "abcdefghijk")
	if err != nil || video.CaptionsKnown || video.Captions {
		t.Fatalf("login required: %+v, err %v", video, err)
	}
}
