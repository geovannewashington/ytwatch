package player

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/media"
)

// A fake mpv writes its arguments to a file, one per line.
func fakeMPV(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	out := filepath.Join(dir, "args.txt")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(dir, "mpv"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return out
}

func TestStartPlaysSeveralVideosAsAQueue(t *testing.T) {
	out := fakeMPV(t)
	videos := []media.Video{
		{ID: "video0001", Title: "One"},
		{ID: "video0002", Title: "Two"},
		{ID: "video0003", Title: "Three"},
	}
	p, err := Start(videos, config.Default(), Options{Quality: "720p"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	args := strings.Split(strings.TrimSpace(string(data)), "\n")
	dash := -1
	for i, a := range args {
		if a == "--" {
			dash = i
		}
	}
	if dash < 0 || len(args)-dash-1 != 3 {
		t.Fatalf("want three URLs after --, args = %q", args)
	}
	for i, id := range []string{"video0001", "video0002", "video0003"} {
		if !strings.Contains(args[dash+1+i], id) {
			t.Errorf("URL %d = %q, want it to have %s", i, args[dash+1+i], id)
		}
	}
	joined := strings.Join(args, "\n")
	if !strings.Contains(joined, "--title=ytwatch | ${media-title}") {
		t.Errorf("a queue should show the title of the video playing:\n%s", joined)
	}
	if !strings.Contains(joined, "--ytdl-format=bestvideo[height<=720]") {
		t.Errorf("quality missing:\n%s", joined)
	}
}

func TestStartSingleVideoKeepsItsTitle(t *testing.T) {
	out := fakeMPV(t)
	p, err := Start([]media.Video{{ID: "video0001", Title: "Only one"}}, config.Default(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	_ = p.Wait()
	data, _ := os.ReadFile(out)
	if !strings.Contains(string(data), "--title=ytwatch | Only one") {
		t.Fatalf("args:\n%s", data)
	}
}

func TestStartNeedsAVideo(t *testing.T) {
	if _, err := Start(nil, config.Default(), Options{}); err == nil {
		t.Fatal("want an error")
	}
}

func TestStartEscapesDollarInTheTitle(t *testing.T) {
	out := fakeMPV(t)
	p, err := Start(
		[]media.Video{{ID: "video0001", Title: "Cost: ${media-title} $5"}},
		config.Default(),
		Options{},
	)
	if err != nil {
		t.Fatal(err)
	}
	_ = p.Wait()
	data, _ := os.ReadFile(out)
	if !strings.Contains(string(data), "--title=ytwatch | Cost: $${media-title} $$5") {
		t.Fatalf("mpv would expand the title:\n%s", data)
	}
}

func TestSubtitleArgs(t *testing.T) {
	for name, tc := range map[string]struct {
		mpv  config.MPV
		want []string
	}{
		"off":            {config.MPV{}, nil},
		"auto only":      {config.MPV{AutoSubtitles: true}, nil},
		"manual":         {config.MPV{Subtitles: "en,pt-BR"}, []string{"--slang=en,pt-BR"}},
		"with automatic": {config.MPV{Subtitles: "en", AutoSubtitles: true}, []string{"--slang=en-orig,en", "--ytdl-raw-options-append=write-auto-subs=", "--ytdl-raw-options-append=sub-langs=en-orig|en|en-[A-Za-z0-9_-]{11}"}},
		"several languages": {config.MPV{Subtitles: "en,pt-BR", AutoSubtitles: true},
			[]string{"--slang=en-orig,en,pt-BR-orig,pt-BR,pt-orig,pt", "--ytdl-raw-options-append=write-auto-subs=", "--ytdl-raw-options-append=sub-langs=en-orig|en|en-[A-Za-z0-9_-]{11}|pt-BR-orig|pt-BR|pt-BR-[A-Za-z0-9_-]{11}|pt-orig|pt|pt-[A-Za-z0-9_-]{11}"}},
	} {
		got := subtitleArgs(tc.mpv)
		if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestStartPassesTheSubtitleLanguages(t *testing.T) {
	out := fakeMPV(t)
	cfg := config.Default()
	cfg.MPV.Subtitles, cfg.MPV.AutoSubtitles = "pt-BR,en", true

	p, err := Start([]media.Video{{ID: "video0001", Title: "A"}}, cfg, Options{})
	if err != nil {
		t.Fatal(err)
	}
	_ = p.Wait()

	data, _ := os.ReadFile(out)
	for _, want := range []string{"--slang=pt-BR-orig,pt-BR,pt-orig,pt,en-orig,en", "--ytdl-raw-options-append=write-auto-subs=", "--ytdl-raw-options-append=sub-langs=pt-BR-orig|pt-BR|pt-BR-[A-Za-z0-9_-]{11}|pt-orig|pt|pt-[A-Za-z0-9_-]{11}|en-orig|en|en-[A-Za-z0-9_-]{11}"} {
		if !strings.Contains(string(data), want+"\n") {
			t.Errorf("mpv must get %q as one argument:\n%s", want, data)
		}
	}
}

func TestResumeArgs(t *testing.T) {
	old := mpvKnows
	t.Cleanup(func() { mpvKnows = old })

	mpvKnows = func(string) bool { return true }
	if got := resumeArgs(Options{}); got != nil {
		t.Errorf("off by default: %q", got)
	}

	got := strings.Join(resumeArgs(Options{ResumeDir: "/state/watch_later"}), "\n")
	for _, want := range []string{"--save-position-on-quit", "--watch-later-directory=/state/watch_later",
		"--write-filename-in-watch-later-config", "--watch-later-options=start"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "resume-playback") {
		t.Errorf("a normal play resumes:\n%s", got)
	}

	if got := resumeArgs(Options{ResumeDir: "/d", StartOver: true}); !slices.Contains(got, "--no-resume-playback") {
		t.Errorf("starting over must not resume: %q", got)
	}

	// An mpv that does not know the option must not be given it: it would stop.
	mpvKnows = func(string) bool { return false }
	if got := resumeArgs(Options{ResumeDir: "/d"}); slices.Contains(got, "--watch-later-options=start") {
		t.Errorf("an old mpv does not know --watch-later-options: %q", got)
	}
}

func TestStartPassesTheResumeArguments(t *testing.T) {
	old := mpvKnows
	t.Cleanup(func() { mpvKnows = old })
	mpvKnows = func(string) bool { return true }

	out := fakeMPV(t)
	p, err := Start([]media.Video{{ID: "video0001", Title: "A"}}, config.Default(), Options{ResumeDir: "/state/wl"})
	if err != nil {
		t.Fatal(err)
	}
	_ = p.Wait()

	data, _ := os.ReadFile(out)
	if !strings.Contains(string(data), "--watch-later-directory=/state/wl\n") || !strings.Contains(string(data), "--save-position-on-quit\n") {
		t.Errorf("args:\n%s", data)
	}
}

func TestMpvKnowsReadsTheOptionList(t *testing.T) {
	dir := t.TempDir()
	list := "#!/bin/sh\nprintf ' --watch-later-options            String list (default: start)\\n --save-position-on-quit          Flag\\n'\n"
	if err := os.WriteFile(filepath.Join(dir, "mpv"), []byte(list), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	knownOptionsOnce, knownOptions = sync.Once{}, ""
	t.Cleanup(func() { knownOptionsOnce, knownOptions = sync.Once{}, "" })

	if !mpvKnows("--watch-later-options") || !mpvKnows("--save-position-on-quit") || mpvKnows("--watch-later") || mpvKnows("--nothing") {
		t.Error("an option is known only when it is a whole name in the list")
	}
}

func TestStartGivesMpvTheControlsOfYtwatch(t *testing.T) {
	out := fakeMPV(t)
	v := media.Video{ID: "video0001", Title: "A title", Duration: 120, Heatmap: []float64{1, 0.5, 0}}

	p, err := Start([]media.Video{v}, config.Default(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	folder := p.workDir
	if folder == "" {
		t.Fatal("the files of the controls need a folder")
	}
	if p.Socket() != "" {
		t.Error("without ControlSocket there is no socket")
	}
	_ = p.Wait()

	data, _ := os.ReadFile(out)
	args := string(data)

	for _, want := range []string{"--osc=no\n", "--osd-bar=no\n", "--script=", "/ytwatch-ui.lua\n", "--script-opts-append=ytwatch-ui-data=", "/ytwatch-ui.json\n"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in:\n%s", want, args)
		}
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("the folder must be removed when mpv ends: %v", err)
	}
}

func TestStartKeepsTheControlsOfMpvWhenAsked(t *testing.T) {
	out := fakeMPV(t)
	cfg := config.Default()
	cfg.MPV.UI = "mpv"

	p, err := Start([]media.Video{{ID: "video0001", Title: "A"}}, cfg, Options{})
	if err != nil {
		t.Fatal(err)
	}
	_ = p.Wait()

	data, _ := os.ReadFile(out)
	for _, bad := range []string{"--osc=no", "ytwatch-ui", "--osd-bar=no"} {
		if strings.Contains(string(data), bad) {
			t.Errorf("ui = mpv must leave the controls alone, found %q:\n%s", bad, data)
		}
	}
	if p.workDir != "" {
		t.Error("no controls and no socket need no folder")
	}
}

func TestStartSharesOneFolderForTheSocketAndTheControls(t *testing.T) {
	fakeMPV(t)

	p, err := Start([]media.Video{{ID: "video0001", Title: "A"}}, config.Default(), Options{ControlSocket: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Wait()

	if filepath.Dir(p.Socket()) != p.workDir || !strings.HasPrefix(filepath.Base(p.workDir), "ytwatch-mpv-") {
		t.Errorf("socket = %q, folder = %q", p.Socket(), p.workDir)
	}
	info, err := os.Stat(p.workDir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the folder must be for the user only: %v, %v", info, err)
	}
}

func TestStartPlaysWithMpvsOwnControlsWhenTheFolderCannotBeUsed(t *testing.T) {
	out := fakeMPV(t)
	t.Setenv("TMPDIR", t.TempDir()+"/with,comma") // mpv options are split at commas
	if err := os.MkdirAll(os.Getenv("TMPDIR"), 0o700); err != nil {
		t.Fatal(err)
	}

	p, err := Start([]media.Video{{ID: "video0001", Title: "A"}}, config.Default(), Options{})
	if err != nil {
		t.Fatalf("the video must play even then: %v", err)
	}
	_ = p.Wait()

	data, _ := os.ReadFile(out)
	if strings.Contains(string(data), "--osc=no") || strings.Contains(string(data), "ytwatch-ui") {
		t.Errorf("with a folder mpv cannot be told about, mpv keeps its controls:\n%s", data)
	}
}

func TestUIInputOfOneVideoAndOfAQueue(t *testing.T) {
	v := media.Video{ID: "a", Title: "T", Duration: 90, Heatmap: []float64{1, 0}, StoryboardSpec: "spec"}

	got := uiInput([]media.Video{v})
	if got.Title != "T" || got.Duration != 90*time.Second || len(got.Heatmap) != 2 || got.StoryboardSpec != "spec" {
		t.Errorf("one video: %+v", got)
	}

	if got := uiInput([]media.Video{v, v}); got.Title != "" || got.Heatmap != nil || got.StoryboardSpec != "" {
		t.Errorf("a queue has no data of its own: %+v", got)
	}
}

func TestUIInputGivesTheStartOfALiveStreamOnly(t *testing.T) {
	began := time.Date(2026, 11, 29, 17, 30, 11, 0, time.UTC)
	live := media.Video{ID: "a", LiveStatus: "is_live", IsLive: true, ReleaseTimestamp: float64(began.Unix())}

	if got := uiInput([]media.Video{live}); !got.LiveStart.Equal(began) {
		t.Errorf("live stream: LiveStart = %v, want %v", got.LiveStart, began)
	}

	// A recording that was a stream, an upcoming one and one with no start have no live start.
	past := live
	past.LiveStatus, past.IsLive = "was_live", false
	unknown := live
	unknown.ReleaseTimestamp = 0
	for name, v := range map[string]media.Video{"past": past, "unknown": unknown} {
		if got := uiInput([]media.Video{v}); !got.LiveStart.IsZero() {
			t.Errorf("%s: LiveStart = %v, want none", name, got.LiveStart)
		}
	}
}

func TestStartSkipsTheJavaScriptPlayerUnlessWebSafariIsAsked(t *testing.T) {
	video := []media.Video{{ID: "video0001", Title: "One"}}
	for _, tc := range []struct {
		name       string
		opts       Options
		cfg        func(*config.Config)
		wantClient string
		wantSkip   string
	}{
		{"default", Options{}, nil, "player_client=default,web_embedded;", "skip=translated_subs\n"},
		{"retry", Options{WebSafari: true}, nil, "player_client=default,web_safari,web_embedded;", "skip=translated_subs\n"},
		{"cookies", Options{}, func(c *config.Config) { c.MPV.CookiesFromBrowser = "firefox" }, "player_client=default,web_safari;", "skip=translated_subs\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := fakeMPV(t)
			cfg := config.Default()
			if tc.cfg != nil {
				tc.cfg(&cfg)
			}
			p, err := Start(video, cfg, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			_ = p.Wait()
			data, _ := os.ReadFile(out)
			if strings.Contains(string(data), "configs") {
				t.Errorf("configs must not be skipped (it breaks yt-dlp):\n%s", data)
			}
			if !strings.Contains(string(data), tc.wantClient) || !strings.Contains(string(data), tc.wantSkip) {
				t.Errorf("want %q and %q in:\n%s", tc.wantClient, tc.wantSkip, data)
			}
		})
	}
}

func TestNeedsWebSafariForAForbiddenOrMissingStream(t *testing.T) {
	for reason, want := range map[string]bool{
		"YouTube refused the video stream (HTTP 403); try again": true,
		"ERROR: [youtube] x: Requested format is not available.": true,
		"YouTube blocked yt-dlp; set cookies_from_browser":       false,
	} {
		if got := NeedsWebSafari(&Failure{Code: 2, Reason: reason}); got != want {
			t.Errorf("%q = %v, want %v", reason, got, want)
		}
	}
	if NeedsWebSafari(nil) {
		t.Error("no error needs nothing")
	}
}

func fakeYtDlp(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func TestLookupKeyChangesWithWhatIsAskedFor(t *testing.T) {
	cfg := config.Default()
	cfg.MPV.Subtitles, cfg.MPV.AutoSubtitles = "", false
	base := lookupKey(cfg, Options{Quality: "best"})
	if lookupKey(cfg, Options{Quality: "best", StartOver: true}) != base {
		t.Error("starting over does not change the lookup")
	}
	for name, key := range map[string]string{
		"quality":  lookupKey(cfg, Options{Quality: "720p"}),
		"audio":    lookupKey(cfg, Options{Quality: "best", AudioOnly: true}),
		"client":   lookupKey(cfg, Options{Quality: "best", WebSafari: true}),
		"subtitle": lookupKey(config.Config{MPV: config.MPV{Subtitles: "en", AutoSubtitles: true}}, Options{Quality: "best"}),
	} {
		if key == base {
			t.Errorf("%s should change the key", name)
		}
	}
}

func TestPrefetchSavesTheLookupAndTheScriptGivesItToMpv(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	ran := filepath.Join(t.TempDir(), "ran")
	fakeYtDlp(t, `echo run >> `+ran+`; echo '{"id":"saved"}'`)

	cfg, opts := config.Default(), Options{Quality: "720p"}
	v := media.Video{ID: "abcdefghijk"}
	if err := Prefetch(context.Background(), v, cfg, opts); err != nil {
		t.Fatal(err)
	}
	if err := Prefetch(context.Background(), v, cfg, opts); err != nil { // fresh: no new run
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(ran); strings.Count(string(data), "run") != 1 {
		t.Errorf("yt-dlp ran %q, want once", data)
	}

	args, env := useSavedStreams(cfg, opts)
	if len(args) != 1 || !strings.HasPrefix(args[0], "--script-opts-append=ytdl_hook-ytdl_path=") || len(env) != 2 {
		t.Fatalf("args = %v, env = %v", args, env)
	}
	script := strings.TrimPrefix(args[0], "--script-opts-append=ytdl_hook-ytdl_path=")
	if info, err := os.Stat(script); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the script must be closed to others: %v, %v", info, err)
	}

	run := func(url string, env []string) string {
		cmd := exec.Command(script, "-J", "--", url)
		cmd.Env = append(os.Environ(), env...)
		out, _ := cmd.Output()

		return strings.TrimSpace(string(out))
	}
	if got := run("https://www.youtube.com/watch?v=abcdefghijk", env); got != `{"id":"saved"}` {
		t.Errorf("a saved lookup is given as it is: %q", got)
	}
	// Nothing saved, another quality, or an address that is not an ID: yt-dlp runs.
	fakeYtDlp(t, `echo live`)
	other, otherEnv := useSavedStreams(cfg, Options{Quality: "480p"})
	_ = other
	for name, got := range map[string]string{
		"another video":   run("https://www.youtube.com/watch?v=zzzzzzzzzzz", env),
		"another quality": run("https://www.youtube.com/watch?v=abcdefghijk", otherEnv),
		"a path":          run("https://www.youtube.com/watch?v=../../x", env),
	} {
		if got != "live" {
			t.Errorf("%s: want yt-dlp to run, got %q", name, got)
		}
	}
}

func TestStartUsesTheSavedStreamsUnlessTurnedOff(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, on := range []bool{true, false} {
		out := fakeMPV(t)
		cfg := config.Default()
		cfg.MPV.Prefetch = on
		p, err := Start([]media.Video{{ID: "video0001", Title: "One"}}, cfg, Options{})
		if err != nil {
			t.Fatal(err)
		}
		_ = p.Wait()
		data, _ := os.ReadFile(out)
		if got := strings.Contains(string(data), "ytdl_hook-ytdl_path="); got != on {
			t.Errorf("prefetch = %v but the script is used = %v", on, got)
		}
	}
}

func TestTheScriptWaitsForALookupThatIsBeingMade(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	cfg, opts := config.Default(), Options{Quality: "720p"}
	args, env := useSavedStreams(cfg, opts)
	script := strings.TrimPrefix(args[0], "--script-opts-append=ytdl_hook-ytdl_path=")
	fakeYtDlp(t, `echo live`)

	dir, _ := streamDir()
	file := filepath.Join(dir, "abcdefghijk-"+lookupKey(cfg, opts)+".json")
	if err := os.WriteFile(file+".part", []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(400 * time.Millisecond)
		_ = os.WriteFile(file+".part", []byte(`{"id":"done"}`), 0o600)
		_ = os.Rename(file+".part", file)
	}()

	cmd := exec.Command(script, "-J", "--", "https://www.youtube.com/watch?v=abcdefghijk")
	cmd.Env = append(os.Environ(), env...)
	out, _ := cmd.Output()
	if strings.TrimSpace(string(out)) != `{"id":"done"}` {
		t.Errorf("the script should wait and give the finished lookup, got %q", out)
	}
}
