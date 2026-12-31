package youtube

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/locale"
	"github.com/geovannewashington/ytwatch/internal/media"
)

// yt-dlp 2026.12.06 fails with "cannot access local variable 'new_player_ytcfg'"
// when the lookup skips "configs" or asks for the web client, and every video
// whose watch page ytwatch cannot read then gets no details. The lookup must not.
func TestTheDetailsLookupOfYtDlpAvoidsTheOptionsThatBreakIt(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	fake := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile +
		"\nprintf '%s\\n' '{\"id\":\"h5LzbfKUomI\",\"title\":\"T\",\"description\":\"About it\"}'\n"
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var got media.Video
	v := media.Video{ID: "h5LzbfKUomI", URL: "https://www.youtube.com/watch?v=h5LzbfKUomI", WebpageURL: "https://www.youtube.com/watch?v=h5LzbfKUomI"}
	if err := fetchGroup(context.Background(), []media.Video{v}, locale.Locale{}, func(d media.Video) { got = d }); err != nil {
		t.Fatal(err)
	}
	if got.Description != "About it" {
		t.Errorf("details = %+v", got)
	}

	data, _ := os.ReadFile(argsFile)
	args := string(data)
	// The embedded client gets through a block, and player_skip=js would lose
	// the storyboards.
	if !strings.Contains(args, "player_client=default,web_embedded") || strings.Contains(args, "player_skip") {
		t.Errorf("args:\n%s", args)
	}
	if !strings.Contains(args, "skip=translated_subs") {
		t.Errorf("the translations of the captions make the answer too big:\n%s", args)
	}
	if !strings.Contains(args, "--no-js-runtimes") {
		t.Errorf("the lookup solves the challenge, which makes it slow:\n%s", args)
	}
	if strings.Contains(args, "configs") || strings.Contains(args, "player_client=web") {
		t.Errorf("the lookup uses an option that breaks yt-dlp:\n%s", args)
	}
}

func TestTheDetailsLookupWorksWithAnOlderYtDlp(t *testing.T) {
	t.Cleanup(func() { oldYtDlp.Store(false) })
	dir := t.TempDir()
	fake := `#!/bin/sh
case "$*" in
  *--no-js-runtimes*) echo "yt-dlp: error: no such option: --no-js-runtimes" >&2; exit 2 ;;
esac
printf '%s\n' '{"id":"h5LzbfKUomI","title":"T","description":"About it"}'
`
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	v := media.Video{ID: "h5LzbfKUomI", WebpageURL: "https://www.youtube.com/watch?v=h5LzbfKUomI"}
	for range 2 {
		var got media.Video
		err := fetchGroup(context.Background(), []media.Video{v}, locale.Locale{}, func(d media.Video) { got = d })
		if err != nil || got.Description != "About it" {
			t.Errorf("details = %+v, %v", got, err)
		}
	}
}
