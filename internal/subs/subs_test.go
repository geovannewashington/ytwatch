package subs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const channel = "UCBJycsmduvYEL83R_U4JriQ"

const sampleFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015" xmlns:media="http://search.yahoo.com/mrss/" xmlns="http://www.w3.org/2005/Atom">
 <yt:channelId>BJycsmduvYEL83R_U4JriQ</yt:channelId>
 <title>Marques Brownlee</title>
 <entry>
  <yt:videoId>m4sSThxGQL4</yt:videoId>
  <title>Is Motorola... Back?</title>
  <link rel="alternate" href="https://www.youtube.com/watch?v=m4sSThxGQL4"/>
  <published>2026-12-06T20:48:09+00:00</published>
  <media:group><media:title>x</media:title><media:community><media:statistics views="1226173"/></media:community></media:group>
 </entry>
 <entry>
  <yt:videoId>E-LHnS-93Do</yt:videoId>
  <title>10Gbps!</title>
  <link rel="alternate" href="https://www.youtube.com/shorts/E-LHnS-93Do"/>
  <published>2026-12-09T19:40:07+00:00</published>
 </entry>
 <entry>
  <yt:videoId>../../etc</yt:videoId>
  <title>bad id</title>
  <published>2026-12-09T19:40:07+00:00</published>
 </entry>
 <entry>
  <yt:videoId>abcdefghijk</yt:videoId>
  <title>bad date</title>
  <published>yesterday</published>
 </entry>
</feed>`

func TestParseReadsTheFeedAndSkipsWhatIsNotSafe(t *testing.T) {
	r, err := Parse(strings.NewReader(sampleFeed), channel)
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "Marques Brownlee" || len(r.Entries) != 2 {
		t.Fatalf("result = %+v", r)
	}
	if first := r.Entries[0]; first.ID != "E-LHnS-93Do" || !first.Short {
		t.Errorf("the newest is first, and a Short is known by its link: %+v", first)
	}
	if second := r.Entries[1]; second.Short || second.Views != 1226173 || second.Title != "Is Motorola... Back?" {
		t.Errorf("second = %+v", second)
	}
}

func TestParseRefusesTheFeedOfAnotherChannelAndBrokenXML(t *testing.T) {
	if _, err := Parse(strings.NewReader(sampleFeed), "UCaaaaaaaaaaaaaaaaaaaaaa"); err == nil {
		t.Error("a feed of another channel must be refused")
	}
	if _, err := Parse(strings.NewReader("<feed><entry>"), channel); err == nil {
		t.Error("broken XML must be an error")
	}
}

func TestFetchSendsTheETagAndUnderstandsNotModified(t *testing.T) {
	var gotTag, gotQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTag, gotQuery = r.Header.Get("If-None-Match"), r.URL.Query().Get("channel_id")
		if gotTag == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(sampleFeed))
	}))
	defer server.Close()

	f := Fetcher{Base: server.URL}
	r, err := f.Fetch(context.Background(), channel, "", "")
	if err != nil || r.ETag != `"v1"` || len(r.Entries) != 2 || gotQuery != channel {
		t.Fatalf("first read: %+v %v (query %q)", r, err, gotQuery)
	}

	r, err = f.Fetch(context.Background(), channel, r.ETag, "")
	if err != nil || !r.NotModified || gotTag != `"v1"` {
		t.Errorf("second read: %+v %v", r, err)
	}

	if _, err := f.Fetch(context.Background(), "../etc/passwd", "", ""); err == nil {
		t.Error("a bad channel ID must not be put in an address")
	}
}

func TestFetchReportsHTTPErrorsAndStopsAtTheSizeLimit(t *testing.T) {
	status := http.StatusNotFound
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_, _ = w.Write([]byte(`<feed xmlns:yt="y"><yt:channelId>` + channel[2:] + `</yt:channelId><title>`))
		_, _ = w.Write([]byte(strings.Repeat("a", 2<<20)))
	}))
	defer server.Close()

	f := Fetcher{Base: server.URL}
	if _, err := f.Fetch(context.Background(), channel, "", ""); err == nil || !strings.Contains(err.Error(), "no feed") {
		t.Errorf("404 = %v", err)
	}
	status = http.StatusOK
	if _, err := f.Fetch(context.Background(), channel, "", ""); err == nil {
		t.Error("a feed bigger than the limit must not be accepted")
	}
}

func TestAFirstReadIsNotNewButWhatComesLaterIs(t *testing.T) {
	first, _ := Parse(strings.NewReader(sampleFeed), channel)
	s := Sub{ID: channel, Name: "x"}

	s.Apply(first, 100)
	if s.NewCount() != 0 || s.Checked != 100 {
		t.Fatalf("the first read has %d new", s.NewCount())
	}

	later := first
	later.Entries = append([]Entry{{ID: "newvideo001", Title: "New", Published: first.Entries[0].Published + 3600}}, first.Entries...)
	s.Apply(later, 200)
	if s.NewCount() != 1 || s.Latest() != later.Entries[0].Published {
		t.Errorf("new = %d", s.NewCount())
	}

	s.Apply(Result{NotModified: true}, 300)
	if s.NewCount() != 1 || len(s.Entries) != 3 || s.Checked != 300 {
		t.Error("a feed that did not change keeps what was read")
	}

	s.MarkSeen()
	if s.NewCount() != 0 {
		t.Error("MarkSeen should clear the new ones")
	}
}

func TestAddStopsAtTheLimitAndRemoveForgets(t *testing.T) {
	var list []Sub
	for i := 0; i < Limit; i++ {
		var ok bool
		list, ok = Add(list, Sub{ID: "UC" + strings.Repeat(string(rune('a'+i%26)), 21) + string(rune('A'+i/26))})
		if !ok {
			t.Fatalf("channel %d was refused", i)
		}
	}
	if _, ok := Add(list, Sub{ID: channel}); ok {
		t.Error("the 51st channel must be refused")
	}
	if got := Remove(list, list[0].ID); len(got) != Limit-1 || Find(got, list[0].ID) >= 0 {
		t.Error("Remove did not remove it")
	}
}

func TestSaveAndLoadRoundTripPrivatelyAndLoadChecksTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "subscriptions.json")
	want := []Sub{{ID: channel, Name: "MKBHD", SeenAt: 5, Checked: 6, ETag: `"a"`, Entries: []Entry{{ID: "m4sSThxGQL4", Title: "t", Published: 7}}}}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file must be private: %v %v", info, err)
	}
	if got := Load(path); len(got) != 1 || got[0].Name != "MKBHD" || got[0].Entries[0].ID != "m4sSThxGQL4" {
		t.Errorf("Load = %+v", got)
	}

	bad := `[{"id":"../x"},{"id":"` + channel + `","etag":"a\r\nX-Evil: 1","entries":[{"id":"../../x"},{"id":"abcdefghijk","published":-5}]},{"id":"` + channel + `"}]`
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	got := Load(path)
	if len(got) != 1 || got[0].ETag != "" || len(got[0].Entries) != 1 || got[0].Entries[0].Published != 0 {
		t.Errorf("Load of a bad file = %+v", got)
	}
	if Load("") != nil {
		t.Error("no path, no list")
	}
}

func TestSanitizeKeepsOnlyAPlainHTTPSAvatar(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subs.json")
	if err := Save(path, []Sub{
		{ID: "UCabcdefghijklmnopqrstuv", Avatar: "https://yt3.ggpht.com/a"},
		{ID: "UCabcdefghijklmnopqrstuw", Avatar: "http://yt3.ggpht.com/a"},
		{ID: "UCabcdefghijklmnopqrstux", Avatar: "file:///etc/passwd"},
	}); err != nil {
		t.Fatal(err)
	}

	list := Load(path)
	if len(list) != 3 || list[0].Avatar == "" || list[1].Avatar != "" || list[2].Avatar != "" {
		t.Errorf("only the https avatar stays: %+v", list)
	}
}

func TestHiddenShortsAreNotListedNorNew(t *testing.T) {
	s := Sub{ID: "UCabcdefghijklmnopqrstuv", SeenAt: 100, Entries: []Entry{
		{ID: "short000001", Published: 300, Short: true},
		{ID: "video000001", Published: 200},
		{ID: "video000002", Published: 50},
	}}
	if s.NewCount() != 2 || s.Latest() != 300 {
		t.Fatalf("shown: new %d, latest %d", s.NewCount(), s.Latest())
	}

	s.HideShorts = true
	if got := s.Shown(); len(got) != 2 || got[0].ID != "video000001" {
		t.Fatalf("Shown = %+v", got)
	}
	if s.NewCount() != 1 || s.Latest() != 200 {
		t.Fatalf("hidden: new %d, latest %d", s.NewCount(), s.Latest())
	}

	s.MarkSeen()
	if s.SeenAt != 300 {
		t.Fatalf("SeenAt = %d, a hidden Short counts as seen", s.SeenAt)
	}
}

func TestAnOldWindowKeepsTheFeedThatAnotherOneRefreshed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subs.json")
	id := "UC" + strings.Repeat("a", 22)
	old := Sub{ID: id, Name: "A", Checked: 100, ETag: "old", Entries: []Entry{{ID: "video001", Published: 10}}}
	fresh := old
	fresh.Checked, fresh.ETag, fresh.Handle = 200, "new", "@a"
	fresh.Entries = []Entry{{ID: "video002", Published: 20}, {ID: "video001", Published: 10}}
	if err := Save(path, []Sub{fresh}); err != nil {
		t.Fatal(err)
	}

	seen := old
	seen.MarkSeen()
	got, err := Sync(path, []Sub{old}, []Sub{seen})
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
	if s := got[0]; s.ETag != "new" || s.Handle != "@a" || s.SeenAt != 10 || s.NewCount() != 1 {
		t.Errorf("the refresh of the other window was lost: %+v", s)
	}
}

func TestABrokenFileIsRepairedAndAnUnreadableOneIsLeftAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subs.json")
	first := Sub{ID: "UC" + strings.Repeat("a", 22), Name: "A"}
	second := Sub{ID: "UC" + strings.Repeat("b", 22), Name: "B"}
	if err := os.WriteFile(path, []byte("[{"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := Sync(path, []Sub{first}, []Sub{second, first})
	if err != nil || len(got) != 2 || len(Load(path)) != 2 {
		t.Errorf("the list was lost: %+v, %v", got, err)
	}

	if _, err := Sync(t.TempDir(), []Sub{first}, []Sub{second, first}); err == nil {
		t.Error("a file that cannot be read was replaced")
	}
}
