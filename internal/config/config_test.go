package config

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/media"
)

func TestParse(t *testing.T) {
	cfg, err := Parse(`
# comment
[mpv]
workspace = 3
args = ["--ao=pipewire", "--volume=60"] # trailing

[chat]
enabled = false
workspace = "4:chat"
browser = "firefox"
`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MPV.Workspace != "3" || cfg.Chat.Workspace != "4:chat" || cfg.Chat.Enabled {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if want := []string{"--ao=pipewire", "--volume=60"}; !reflect.DeepEqual(cfg.MPV.Args, want) {
		t.Fatalf("args = %v", cfg.MPV.Args)
	}
}

func TestParseErrors(t *testing.T) {
	for _, text := range []string{"[mpv]\nbogus = 1", "[mpv]\nworkspace", "[chat]\nenabled = maybe"} {
		if _, err := Parse(text); err == nil {
			t.Errorf("expected error for %q", text)
		}
	}
}

func TestDefaults(t *testing.T) {
	cfg, _ := Parse("")
	if !cfg.Chat.Enabled || cfg.Chat.Browser != "" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestParseCookiesFromBrowser(t *testing.T) {
	cfg, err := Parse("[mpv]\ncookies_from_browser = \"firefox\"")
	if err != nil || cfg.MPV.CookiesFromBrowser != "firefox" {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestParseDownloadAndGeneral(t *testing.T) {
	cfg, err := Parse(`
[general]
audio_only = true

[download]
dir = "~/Music/ytwatch"
args = ["--embed-metadata"]
`)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.General.AudioOnly || cfg.Download.Dir != "~/Music/ytwatch" ||
		!reflect.DeepEqual(cfg.Download.Args, []string{"--embed-metadata"}) {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if def, _ := Parse(""); def.Download.Dir != "~/Downloads/ytwatch" || def.General.AudioOnly {
		t.Fatalf("unexpected defaults: %+v", def)
	}
}

func TestParseDownloadFormats(t *testing.T) {
	cfg, err := Parse("[download]\nvideo_format = \"MKV\"\naudio_format = \"mp3\"\n")
	if err != nil || cfg.Download.VideoFormat != "mkv" || cfg.Download.AudioFormat != "mp3" {
		t.Fatalf("got %+v, %v", cfg.Download, err)
	}
	def, _ := Parse("")
	if def.Download.VideoFormat != "mp4" || def.Download.AudioFormat != "m4a" {
		t.Fatalf("unexpected defaults: %+v", def.Download)
	}
	// A value like an option must never reach yt-dlp.
	for _, bad := range []string{"video_format = \"avi\"", "video_format = \"--exec\"", "audio_format = \"\""} {
		if _, err := Parse("[download]\n" + bad + "\n"); err == nil {
			t.Errorf("%s should be rejected", bad)
		}
	}
}

func TestParseTheme(t *testing.T) {
	cfg, err := Parse(`
[theme]
name = "Nord"
accent = "#112233"   # a single colour
live = 9
`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme.Name != "nord" || cfg.Theme.Colors["accent"] != "#112233" || cfg.Theme.Colors["live"] != "9" {
		t.Fatalf("unexpected theme: %+v", cfg.Theme)
	}
	if def, _ := Parse(""); def.Theme.Name != "" || len(def.Theme.Colors) != 0 {
		t.Fatalf("default theme should be empty (the built-in default): %+v", def.Theme)
	}
}

func TestParseThemeErrors(t *testing.T) {
	for _, text := range []string{
		"[theme]\nname = \"nope\"",
		"[theme]\naccent = \"green\"",
		"[theme]\naccent = \"#12345\"",
		"[theme]\nbogus = \"#112233\"",
		"[theme]\nname = nord",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("expected error for %q", text)
		}
	}
}

func TestParseLinkHandlersKeepFileOrderAndLiteralStrings(t *testing.T) {
	cfg, err := Parse(`
[general]
browser = "firefox --private-window"

[link.images]
match = '\.(png|jpe?g)(\?.*)?$'   # literal string: no escapes needed
command = ["nsxiv", "%l"]

[link.music]
match = "spotify\\.com"
command = ["mpv", "--no-video", "%l"]
`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.General.Browser != "firefox --private-window" {
		t.Fatalf("browser = %q", cfg.General.Browser)
	}
	if len(cfg.Links) != 2 || cfg.Links[0].Name != "images" || cfg.Links[1].Name != "music" {
		t.Fatalf("links = %+v", cfg.Links)
	}
	if !cfg.Links[0].Match.MatchString("https://x.com/a.jpg?w=1") ||
		cfg.Links[0].Match.MatchString("https://x.com/a.html") {
		t.Fatal("images pattern does not match as expected")
	}
	if !cfg.Links[1].Match.MatchString("https://open.spotify.com/track/1") {
		t.Fatal("music pattern should match spotify links")
	}
	if want := []string{"mpv", "--no-video", "%l"}; !reflect.DeepEqual(cfg.Links[1].Command, want) {
		t.Fatalf("command = %v", cfg.Links[1].Command)
	}
}

func TestParseLinkHandlerErrors(t *testing.T) {
	for _, text := range []string{
		"[link.a]\nmatch = \"(\"\ncommand = [\"x\"]",   // bad regexp
		"[link.a]\nmatch = \"x\"",                      // no command
		"[link.a]\ncommand = [\"x\"]",                  // no pattern
		"[link.a]\nmatch = \"x\"\ncommand = []",        // empty command
		"[link.a]\nmatch = \"x\"\ncommand = \"nsxiv\"", // not an array
		"[link.a]\nbogus = 1",                          // unknown key
		"[link.]\nmatch = \"x\"\ncommand = [\"x\"]",    // no name
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("expected error for %q", text)
		}
	}
}

func TestCommentsInsideSingleQuotesAreKept(t *testing.T) {
	if got := stripComment(`match = 'a#b' # note`); got != `match = 'a#b' ` {
		t.Fatalf("got %q", got)
	}
	if got := stripComment(`x = "it's" # note`); got != `x = "it's" ` {
		t.Fatalf("got %q", got)
	}
}

func TestParsePreviewOutput(t *testing.T) {
	cfg, err := Parse("[preview]\noutput = \"X11\"\n")
	if err != nil || cfg.Preview.Output != "x11" {
		t.Fatalf("got %+v, %v", cfg.Preview, err)
	}
	for _, ok := range []string{"auto", "off", "wayland", "sixel", "kitty", "halfblocks", "ueberzugpp", "iterm2", "chafa"} {
		if _, err := Parse("[preview]\noutput = \"" + ok + "\"\n"); err != nil {
			t.Errorf("%s should be accepted: %v", ok, err)
		}
	}
	if _, err := Parse("[preview]\noutput = \"fbdev\"\n"); err == nil {
		t.Fatal("unknown output should fail")
	}
}

func TestParseHistory(t *testing.T) {
	if d := Default().History; !d.Enabled || d.MaxAgeDays != 30 || d.MaxEntries != 100 {
		t.Fatalf("defaults: %+v", d)
	}
	cfg, err := Parse("[history]\nenabled = false\nmax_age_days = 7\nmax_entries = 20\n")
	if err != nil {
		t.Fatal(err)
	}
	if h := cfg.History; h.Enabled || h.MaxAgeDays != 7 || h.MaxEntries != 20 {
		t.Fatalf("history: %+v", h)
	}
	if _, err := Parse("[history]\nmax_entries = 0\n"); err == nil {
		t.Fatal("0 entries should be rejected")
	}
}

func TestParseCache(t *testing.T) {
	if c := Default().Cache; c.MaxAgeDays != 7 || c.MaxSizeMB != 100 {
		t.Fatalf("defaults: %+v", c)
	}
	cfg, err := Parse("[preview]\ncache_max_age_days = 3\ncache_max_size_mb = 20\n")
	if err != nil {
		t.Fatal(err)
	}
	if c := cfg.Cache; c.MaxAgeDays != 3 || c.MaxSizeMB != 20 {
		t.Fatalf("cache: %+v", c)
	}
	for _, bad := range []string{"cache_max_age_days = 0", "cache_max_size_mb = 0", "cache_max_size_mb = 1000000"} {
		if _, err := Parse("[preview]\n" + bad + "\n"); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestParseQuality(t *testing.T) {
	if Default().General.Quality != "best" {
		t.Fatalf("default quality = %q", Default().General.Quality)
	}
	cfg, err := Parse("[general]\nquality = \"720P\"\n")
	if err != nil || cfg.General.Quality != "720p" {
		t.Fatalf("quality = %q, err = %v", cfg.General.Quality, err)
	}
	if _, err := Parse("[general]\nquality = \"4k\"\n"); err == nil {
		t.Fatal("4k should be rejected")
	}
}

func TestParseSearchLocale(t *testing.T) {
	if d := Default().Search; d.Language != "" || d.Region != "" {
		t.Fatalf("defaults: %+v", d)
	}
	cfg, err := Parse("[search]\nlanguage = \"pt-br\"\nregion = \"br\"\n")
	if err != nil || cfg.Search.Language != "pt-BR" || cfg.Search.Region != "BR" {
		t.Fatalf("search: %+v, err %v", cfg.Search, err)
	}
	for _, bad := range []string{"language = \"portuguese\"", "region = \"BRA\""} {
		if _, err := Parse("[search]\n" + bad + "\n"); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestHistoryLimitsHaveAnUpperBound(t *testing.T) {
	for _, bad := range []string{"max_age_days = 999999", "max_age_days = 0", "max_entries = 1000000"} {
		if _, err := Parse("[history]\n" + bad + "\n"); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	if _, err := Parse("[history]\nmax_age_days = 36500\nmax_entries = 100000\n"); err != nil {
		t.Errorf("the largest allowed values were rejected: %v", err)
	}
}

func TestParseUIAnimations(t *testing.T) {
	if Default().UI.Animations != "full" {
		t.Fatalf("default = %q", Default().UI.Animations)
	}
	for _, value := range []string{"full", "minimal", "off"} {
		cfg, err := Parse("[ui]\nanimations = \"" + value + "\"\n")
		if err != nil || cfg.UI.Animations != value {
			t.Errorf("%s: %v %q", value, err, cfg.UI.Animations)
		}
	}
	if _, err := Parse("[ui]\nanimations = \"lots\"\n"); err == nil {
		t.Error("an unknown level should be rejected")
	}
}

// The config of the docs website is meant to be copied as it is, so it must
// parse and must equal the defaults (except [search], which shows an example).
func TestDocumentedConfigParsesAndMatchesTheDefaults(t *testing.T) {
	block, err := os.ReadFile("../../website/src/config.toml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(string(block))
	if err != nil {
		t.Fatalf("the documented config does not parse: %v", err)
	}
	want := Default()
	if cfg.General != want.General || cfg.Chat != want.Chat || cfg.Download.Dir != want.Download.Dir ||
		cfg.Download.VideoFormat != want.Download.VideoFormat || cfg.Download.AudioFormat != want.Download.AudioFormat ||
		cfg.History != want.History || cfg.Later != want.Later || cfg.Cache != want.Cache || cfg.UI != want.UI {
		t.Errorf("the documented config differs from the defaults:\n got %+v\nwant %+v", cfg, want)
	}
	if cfg.MPV.Workspace != "" || cfg.MPV.CookiesFromBrowser != "" || len(cfg.MPV.Args) != 0 {
		t.Errorf("mpv should be empty by default: %+v", cfg.MPV)
	}
	if cfg.Theme.Name != "terminal" || cfg.Preview.Output != "auto" {
		t.Errorf("theme or preview: %+v %+v", cfg.Theme, cfg.Preview)
	}
}

func TestParseSearchHide(t *testing.T) {
	cfg, err := Parse(`[search]
hide = ["Shorts", "live", "shorts"]`)
	if err != nil {
		t.Fatal(err)
	}
	want := []media.Kind{media.KindShort, media.KindLive}
	if !slices.Equal(cfg.Search.Hide, want) {
		t.Errorf("hide = %v, want %v (names ignore case, repeats are dropped)", cfg.Search.Hide, want)
	}
	if _, err := Parse(`[search]
hide = ["videos"]`); err == nil || !strings.Contains(err.Error(), "shorts, playlists") {
		t.Errorf("an unknown kind should list the valid ones, got %v", err)
	}
}

func TestParseSubtitles(t *testing.T) {
	cfg, err := Parse("[mpv]\nsubtitles = \"en, pt-BR,en,es-419\"\nauto_subtitles = true")
	if err != nil || cfg.MPV.Subtitles != "en,pt-BR,es-419" || !cfg.MPV.AutoSubtitles {
		t.Fatalf("spaces and repeats go away: cfg=%+v err=%v", cfg.MPV, err)
	}

	def, _ := Parse("")
	if def.MPV.Subtitles != "en" || !def.MPV.AutoSubtitles {
		t.Errorf("English subtitles, automatic ones too, are on by default: %+v", def.MPV)
	}

	off, err := Parse("[mpv]\nsubtitles = \"\"")
	if err != nil || off.MPV.Subtitles != "" {
		t.Errorf("an empty subtitles turns them off: cfg=%+v err=%v", off.MPV, err)
	}
}

func TestParseSubtitlesErrors(t *testing.T) {
	for _, value := range []string{
		`"en;rm -rf"`, `"en pt"`, `"--sid=1"`, `"en,%5%x"`, `"e"`, `"english"`, `"en,,,x"`, `"pt-BR-"`,
		`"a1,b2,c3,d4,e5,f6,g7,h8,i9"`, `"en=1"`, `"en\npt"`,
	} {
		if _, err := Parse("[mpv]\nsubtitles = " + value); err == nil {
			t.Errorf("subtitles = %s should be refused", value)
		}
	}
	if _, err := Parse("[mpv]\nauto_subtitles = maybe"); err == nil {
		t.Error("a boolean is expected")
	}
}

func TestParseHistoryResume(t *testing.T) {
	def, _ := Parse("")
	if !def.History.Resume || !def.History.Resumes() {
		t.Errorf("positions are remembered by default: %+v", def.History)
	}

	off, err := Parse("[history]\nresume = false")
	if err != nil || off.History.Resumes() {
		t.Errorf("resume = false: %+v, %v", off.History, err)
	}

	// The history off means that nothing about what was watched is kept.
	noHistory, _ := Parse("[history]\nenabled = false")
	if noHistory.History.Resumes() {
		t.Error("with the history off, no position is remembered")
	}

	if _, err := Parse("[history]\nresume = maybe"); err == nil {
		t.Error("a boolean is expected")
	}
}

func TestParseMpvUI(t *testing.T) {
	def, _ := Parse("")
	if def.MPV.UI != "ytwatch" {
		t.Errorf("the controls of ytwatch are the default: %q", def.MPV.UI)
	}

	for value, want := range map[string]string{`"mpv"`: "mpv", `"ytwatch"`: "ytwatch", `"MPV"`: "mpv", `" ytwatch "`: "ytwatch"} {
		cfg, err := Parse("[mpv]\ncontrols = " + value)
		if err != nil || cfg.MPV.UI != want {
			t.Errorf("controls = %s: %q, %v", value, cfg.MPV.UI, err)
		}
	}

	for _, value := range []string{`"yt"`, `""`, `"mpv;rm"`} {
		if _, err := Parse("[mpv]\ncontrols = " + value); err == nil {
			t.Errorf("controls = %s should be refused", value)
		}
	}
}

func TestResultsWidthIsAPercentWithinLimits(t *testing.T) {
	if got := Default().UI.ResultsWidth; got != 53 {
		t.Errorf("default = %d", got)
	}
	cfg, err := Parse("[ui]\nresults_width = 40\n")
	if err != nil || cfg.UI.ResultsWidth != 40 {
		t.Fatalf("width = %d, err = %v", cfg.UI.ResultsWidth, err)
	}
	for _, bad := range []string{"10", "24", "76", "100", "\"wide\""} {
		if _, err := Parse("[ui]\nresults_width = " + bad + "\n"); err == nil {
			t.Errorf("results_width = %s should be refused", bad)
		}
	}
}

func TestHideOnBlurIsOnByDefaultAndCanBeTurnedOff(t *testing.T) {
	if !Default().Preview.HideOnBlur {
		t.Error("the thumbnail is hidden on blur by default")
	}
	cfg, err := Parse("[preview]\nhide_on_blur = false\n")
	if err != nil || cfg.Preview.HideOnBlur {
		t.Errorf("hide_on_blur = false: %v, %v", cfg.Preview.HideOnBlur, err)
	}
}

func TestRenamedOptionsStillWorkUnderTheirOldName(t *testing.T) {
	cfg, err := Parse("[mpv]\nui = \"mpv\"\nprefetch = false\n[cache]\nmax_age_days = 3\nmax_size_mb = 20\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MPV.UI != "mpv" || cfg.MPV.Prefetch || cfg.Cache.MaxAgeDays != 3 || cfg.Cache.MaxSizeMB != 20 {
		t.Errorf("old names: %+v %+v", cfg.MPV, cfg.Cache)
	}

	if _, err := Parse("[mpv]\ncontrols = \"mpv\"\npreload = false\n"); err != nil {
		t.Errorf("new names: %v", err)
	}
	// The old name keeps the checks of the new one.
	if _, err := Parse("[cache]\nmax_size_mb = 0\n"); err == nil {
		t.Error("a bad value under the old name is still an error")
	}
}

func TestFPSHasADefaultAndLimits(t *testing.T) {
	if got := Default().UI.FPS; got != 60 {
		t.Errorf("default = %d", got)
	}
	cfg, err := Parse("[ui]\nfps = 144\n")
	if err == nil {
		t.Errorf("fps = 144 should be refused, got %d", cfg.UI.FPS)
	}
	cfg, err = Parse("[ui]\nfps = 90\n")
	if err != nil || cfg.UI.FPS != 90 {
		t.Fatalf("fps = %d, err = %v", cfg.UI.FPS, err)
	}
	for _, bad := range []string{"0", "-1", "121", "\"fast\"", "30.5"} {
		if _, err := Parse("[ui]\nfps = " + bad + "\n"); err == nil {
			t.Errorf("fps = %s should be refused", bad)
		}
	}
}

func TestRelativeNumbersAreOffByDefaultAndCheckedWhenSet(t *testing.T) {
	if Default().UI.RelativeNumbers {
		t.Error("relative numbers should be off by default")
	}
	cfg, err := Parse("[ui]\nrelative_numbers = true\n")
	if err != nil || !cfg.UI.RelativeNumbers {
		t.Fatalf("relative_numbers = %v, err = %v", cfg.UI.RelativeNumbers, err)
	}
	if _, err := Parse("[ui]\nrelative_numbers = \"yes\"\n"); err == nil {
		t.Error("a string should be refused")
	}
}

func TestRemoveWatchedIsOnByDefaultAndCheckedWhenSet(t *testing.T) {
	if !Default().Later.RemoveWatched {
		t.Fatal("remove_watched should be on by default")
	}
	cfg, err := Parse("[later]\nremove_watched = false\n")
	if err != nil || cfg.Later.RemoveWatched {
		t.Fatalf("remove_watched = %v, err = %v", cfg.Later.RemoveWatched, err)
	}
	if _, err := Parse("[later]\nremove_watched = \"yes\"\n"); err == nil {
		t.Fatal("a text value was accepted")
	}
}

func TestMaxWidthIsTheWholeTerminalUnlessSet(t *testing.T) {
	if got := Default().UI.MaxWidth; got != 0 {
		t.Errorf("default max_width = %d, want 0", got)
	}

	for raw, want := range map[string]int{"0": 0, "100": 100, "160": 160} {
		cfg, err := Parse("[ui]\nmax_width = " + raw + "\n")
		if err != nil || cfg.UI.MaxWidth != want {
			t.Errorf("max_width = %s: %d, %v", raw, cfg.UI.MaxWidth, err)
		}
	}

	for _, bad := range []string{"-1", "99", "1001", "wide"} {
		if _, err := Parse("[ui]\nmax_width = " + bad + "\n"); err == nil {
			t.Errorf("max_width = %s should be refused", bad)
		}
	}
}
