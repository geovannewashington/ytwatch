package storyboard

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// realSpec is the spec of a real video (the signatures are shortened).
const realSpec = "https://i.ytimg.com/sb/dQw4w9WgXcQ/storyboard3_L$L/$N.jpg?sqp=-oaymwENSDfyq4qpAwVwAcABBqLzl_8DBgjXxPfBBg==" +
	"|48#27#100#10#10#0#default#rs$AOn4CLDgtW" +
	"|80#45#108#10#10#2000#M$M#rs$AOn4CLBf8G" +
	"|160#90#108#5#5#2000#M$M#rs$AOn4CLClA1" +
	"|320#180#108#3#3#2000#M$M#rs$AOn4CLCHZ"

func TestParseReadsTheLevels(t *testing.T) {
	spec, err := Parse(realSpec)
	if err != nil || len(spec.Levels) != 4 {
		t.Fatalf("levels = %d, err = %v", len(spec.Levels), err)
	}

	want := Level{Width: 160, Height: 90, Count: 108, Cols: 5, Rows: 5, Interval: 2000, Name: "M$M", Sigh: "rs$AOn4CLClA1"}
	if spec.Levels[2] != want {
		t.Errorf("level 2 = %+v, want %+v", spec.Levels[2], want)
	}
	if want.Frames() != 25 || want.Sheets() != 5 || want.RawBytes() != 108*160*90*4 {
		t.Errorf("Frames = %d, Sheets = %d, RawBytes = %d", want.Frames(), want.Sheets(), want.RawBytes())
	}
}

func TestParseRefusesWhatItCannotUse(t *testing.T) {
	for name, spec := range map[string]string{
		"empty":           "",
		"no levels":       "https://i.ytimg.com/sb/x/storyboard3_L$L/$N.jpg",
		"no placeholders": "https://i.ytimg.com/sb/x/a.jpg|160#90#10#5#5#1000#M$M#s",
		"too long":        strings.Repeat("a", maxSpec+1),
		"too many levels": "https://x/$L/$N" + strings.Repeat("|160#90#10#5#5#1000#M$M#s", maxLevels+1),
	} {
		if _, err := Parse(spec); err == nil {
			t.Errorf("%s: should be refused", name)
		}
	}
}

func TestParseKeepsAnUnusableLevelInItsPlace(t *testing.T) {
	spec, err := Parse("https://i.ytimg.com/sb/x/s_L$L/$N.jpg" +
		"|banana" + // not a level
		"|160#90#10#5#5#1000#M$M#s" + // fine
		"|99999#90#10#5#5#1000#M$M#s" + // too wide
		"|160#90#10#0#5#1000#M$M#s" + // no columns
		"|160#90#-5#5#5#1000#M$M#s" + // negative
		"|160#90#9999999#5#5#1000#M$M#s" + // too many frames
		"|160#90#10#5#5#1000##s" + // no name
		"|160#90#10#25#25#1000#M$M#s") // a sheet bigger than the limit
	if err != nil {
		t.Fatal(err)
	}

	usable := 0
	for i, level := range spec.Levels {
		if level.Width != 0 {
			usable++
			if i != 1 {
				t.Errorf("level %d should be unusable: %+v", i, level)
			}
		}
	}
	if usable != 1 {
		t.Errorf("only the good level can be used, %d are", usable)
	}
}

func TestChoosePicksTheFramesThatKeepTheMostDetail(t *testing.T) {
	spec, _ := Parse(realSpec)

	index, level, ok := spec.Choose(213 * time.Second)
	if !ok || index != 3 || level.Width != 320 {
		t.Errorf("Choose = %d, %+v, %v; want the 320 wide frames", index, level, ok)
	}

	// A long video has many frames: the pixels of the big ones do not fit, so
	// they are made smaller, which is still sharper than the 80 wide ones. Of
	// the two that keep the same, the smaller level is used.
	long, _ := Parse("https://i.ytimg.com/sb/x/s_L$L/$N.jpg|80#45#1500#10#10#10000#M$M#a|160#90#1500#5#5#10000#M$M#b|320#180#1500#3#3#10000#M$M#c")
	index, level, ok = long.Choose(3 * time.Hour)
	width, height := FrameSize(level)
	if !ok || level.Width != 160 || index != 1 || width <= 80 || level.Count*width*height*4 > MaxRawBytes {
		t.Errorf("a long video gets frames that fit: %d, %+v, %d x %d", index, level, width, height)
	}

	// Nothing fits.
	huge, _ := Parse("https://i.ytimg.com/sb/x/s_L$L/$N.jpg|320#180#20000#3#3#1000#M$M#a")
	if _, _, ok := huge.Choose(time.Hour); ok {
		t.Error("frames that cannot fit are not used")
	}

	// A level spread over the video needs its length.
	spread, _ := Parse("https://i.ytimg.com/sb/x/s_L$L/$N.jpg|160#90#100#10#10#0#default#a")
	if _, _, ok := spread.Choose(0); ok {
		t.Error("without the length of the video, a level without an interval cannot be used")
	}
	if _, _, ok := spread.Choose(time.Minute); !ok {
		t.Error("with the length, it can")
	}
}

func TestSheetURL(t *testing.T) {
	spec, _ := Parse(realSpec)

	got, err := spec.SheetURL(2, 3)
	want := "https://i.ytimg.com/sb/dQw4w9WgXcQ/storyboard3_L2/M3.jpg?sqp=-oaymwENSDfyq4qpAwVwAcABBqLzl_8DBgjXxPfBBg==&sigh=rs%24AOn4CLClA1"
	if err != nil || got != want {
		t.Errorf("SheetURL = %q, %v\nwant %q", got, err, want)
	}
	if u, _ := url.Parse(got); u.Query().Get("sigh") != "rs$AOn4CLClA1" {
		t.Errorf("the signature must survive the escaping: %v", u.Query())
	}

	for _, tc := range [][2]int{{-1, 0}, {9, 0}, {2, -1}, {2, 5}, {0, 1}} {
		if _, err := spec.SheetURL(tc[0], tc[1]); err == nil && !(tc == [2]int{0, 1}) {
			t.Errorf("SheetURL(%d, %d) should be refused", tc[0], tc[1])
		}
	}
}

func TestAddressAllowedOnlyForYouTubesImageServers(t *testing.T) {
	for _, good := range []string{
		"https://i.ytimg.com/sb/x/M0.jpg?sqp=a&sigh=b",
		"https://i9.ytimg.com/sb/x/M0.jpg",
		"https://I.YTIMG.COM/sb/x",
		"https://i.ytimg.com:443/sb",
	} {
		if !AddressAllowed(good) {
			t.Errorf("%q should be allowed", good)
		}
	}

	for _, bad := range []string{
		"", "http://i.ytimg.com/sb/x", "https://ytimg.com/x", "https://evil.example/x",
		"https://i.ytimg.com.evil.example/x", "https://evilytimg.com/x", "https://i.ytimg.com@evil.example/x",
		"https://user:pw@i.ytimg.com/x", "https://i.ytimg.com:8443/x", "file:///etc/passwd", "javascript:alert(1)",
		"https://i.ytimg.com/ x", "https://i.ytimg.com/\"x", "//i.ytimg.com/x", "https://i.ytimg.com/" + strings.Repeat("a", maxURL),
		"https://169.254.169.254/latest/meta-data", "https://localhost/x",
	} {
		if AddressAllowed(bad) {
			t.Errorf("%q must not be allowed", bad)
		}
	}
}

func TestARedirectMustStayOnYouTubesImageServers(t *testing.T) {
	next := func(raw string) *http.Request {
		u, _ := url.Parse(raw)
		return &http.Request{URL: u}
	}

	if err := checkRedirect(next("https://i.ytimg.com/sb/y"), nil); err != nil {
		t.Errorf("a redirect inside is fine: %v", err)
	}
	if checkRedirect(next("https://evil.example/y"), nil) == nil || checkRedirect(next("http://i.ytimg.com/y"), nil) == nil {
		t.Error("a redirect to another place must stop")
	}
	if checkRedirect(next("https://i.ytimg.com/y"), make([]*http.Request, 3)) == nil {
		t.Error("a long chain of redirects must stop")
	}
}

// sheetImage makes a sheet with a solid color in each frame.
func sheetImage(t *testing.T, level Level, rows int, colors []color.RGBA) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, level.Cols*level.Width, rows*level.Height))
	for i, c := range colors {
		x0, y0 := (i%level.Cols)*level.Width, (i/level.Cols)*level.Height
		for y := y0; y < y0+level.Height; y++ {
			for x := x0; x < x0+level.Width; x++ {
				img.SetRGBA(x, y, c)
			}
		}
	}

	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}

	return out.Bytes()
}

func near(got, want byte) bool { return int(got)-int(want) < 8 && int(want)-int(got) < 8 }

func TestRawKeepsEachFrameWhereItIs(t *testing.T) {
	level := Level{Width: 320, Height: 8, Count: 4, Cols: 2, Rows: 2, Interval: 1000, Name: "M$M"}
	red, green, blue, white := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}, color.RGBA{0, 0, 255, 255}, color.RGBA{255, 255, 255, 255}

	raw, err := Raw(level, sheetImage(t, level, 2, []color.RGBA{red, green, blue, white}), 0)
	if err != nil {
		t.Fatal(err)
	}
	stride := level.Cols * level.Width * 4
	if len(raw) != stride*2*level.Height {
		t.Fatalf("size = %d, want %d", len(raw), stride*2*level.Height)
	}

	// The pixel in the middle of each frame, as BGRA.
	for i, want := range [][3]byte{{0, 0, 255}, {0, 255, 0}, {255, 0, 0}, {255, 255, 255}} { // B, G, R of red, green, blue, white
		x, y := (i%2)*320+160, (i/2)*8+4
		p := raw[y*stride+x*4 : y*stride+x*4+4]
		if !near(p[0], want[0]) || !near(p[1], want[1]) || !near(p[2], want[2]) || p[3] != 0xff {
			t.Errorf("frame %d: BGRA = %v, want %v and opaque", i, p, want)
		}
	}
}

func TestRawOfALastSheetWithFewerRows(t *testing.T) {
	level := Level{Width: 320, Height: 8, Count: 7, Cols: 2, Rows: 2, Interval: 1000, Name: "M$M"} // sheet 1 has 3 frames: 2 rows
	raw, err := Raw(level, sheetImage(t, level, 2, []color.RGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}}), 1)
	if err != nil || len(raw) != 2*320*4*2*8 {
		t.Fatalf("len = %d, err = %v", len(raw), err)
	}

	short := Level{Width: 320, Height: 8, Count: 5, Cols: 2, Rows: 2, Interval: 1000, Name: "M$M"} // sheet 1 has 1 frame: 1 row
	raw, err = Raw(short, sheetImage(t, short, 1, []color.RGBA{{255, 0, 0, 255}}), 1)
	if err != nil || len(raw) != 2*320*4*8 {
		t.Errorf("a sheet with one row: len = %d, err = %v", len(raw), err)
	}

	// A picture smaller than it should be leaves the rest black, not a crash.
	small := image.NewRGBA(image.Rect(0, 0, 10, 10))
	var out bytes.Buffer
	if err := jpeg.Encode(&out, small, nil); err != nil {
		t.Fatal(err)
	}
	if raw, err := Raw(level, out.Bytes(), 0); err != nil || len(raw) != 2*320*4*2*8 {
		t.Errorf("a small picture: len = %d, err = %v", len(raw), err)
	}
}

func TestRawMakesSmallFramesBigger(t *testing.T) {
	level := Level{Width: 160, Height: 90, Count: 4, Cols: 2, Rows: 2, Interval: 1000, Name: "M$M"}
	if w, h := FrameSize(level); w != WantedWidth || h != 180 {
		t.Fatalf("FrameSize = %d x %d, want %d x 180", w, h, WantedWidth)
	}

	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	raw, err := Raw(level, sheetImage(t, level, 2, []color.RGBA{red, blue, blue, red}), 0)
	if err != nil {
		t.Fatal(err)
	}

	stride := 2 * WantedWidth * 4
	if len(raw) != stride*2*180 {
		t.Fatalf("size = %d, want %d", len(raw), stride*2*180)
	}
	for i, want := range [][3]byte{{0, 0, 255}, {255, 0, 0}} { // BGR of red, then blue
		x, y := (i%2)*WantedWidth+WantedWidth/2, 90
		p := raw[y*stride+x*4 : y*stride+x*4+4]
		if !near(p[0], want[0]) || !near(p[1], want[1]) || !near(p[2], want[2]) || p[3] != 0xff {
			t.Errorf("frame %d: BGRA = %v, want %v and opaque", i, p, want)
		}
	}

	// Frames that are big enough stay as they are, and so do frames whose
	// bigger pixels would not fit.
	if w, h := FrameSize(Level{Width: 320, Height: 180, Count: 10}); w != 320 || h != 180 {
		t.Errorf("a big frame is not changed: %d x %d", w, h)
	}
	if w, h := FrameSize(Level{Width: 160, Height: 90, Count: 300}); w != 213 || h != 120 {
		t.Errorf("a long video gets a smaller step: %d x %d", w, h)
	}
	if w, h := FrameSize(Level{Width: 160, Height: 90, Count: 2000}); w != 122 || h != 68 {
		t.Errorf("frames that would not fit are made smaller: %d x %d", w, h)
	}
	if w, h := FrameSize(Level{Width: 320, Height: 180, Count: 629}); w != 217 || h != 122 {
		t.Errorf("a video of 1h45 keeps its big frames, made to fit: %d x %d", w, h)
	}
}

func TestRawRefusesASheetThatIsNotThere(t *testing.T) {
	level := Level{Width: 16, Height: 16, Count: 5, Cols: 2, Rows: 2, Interval: 1000, Name: "M$M"} // sheets 0 and 1
	data := sheetImage(t, level, 2, []color.RGBA{{255, 0, 0, 255}})

	for _, sheet := range []int{-1, 2, 99} {
		if _, err := Raw(level, data, sheet); err == nil {
			t.Errorf("sheet %d does not exist", sheet)
		}
	}
	if _, err := Raw(Level{}, data, 0); err == nil {
		t.Error("an unusable level cannot make a sheet")
	}
}

func TestRawRefusesWhatIsNotAPictureOrIsHuge(t *testing.T) {
	level := Level{Width: 16, Height: 16, Count: 4, Cols: 2, Rows: 2, Interval: 1000, Name: "M$M"}

	for name, data := range map[string][]byte{"empty": nil, "text": []byte("not a picture"), "html": []byte("<html>403</html>")} {
		if _, err := Raw(level, data, 0); err == nil {
			t.Errorf("%s: should be refused", name)
		}
	}

	big := image.NewGray(image.Rect(0, 0, maxSheetSide+1, 8)) // tiny as a file, huge as pixels
	var out bytes.Buffer
	if err := jpeg.Encode(&out, big, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := Raw(level, out.Bytes(), 0); err == nil {
		t.Error("a picture that claims to be huge must be refused before it is decoded")
	}
}

func fakeFetch(t *testing.T, fn func(ctx context.Context, address string) ([]byte, error)) {
	t.Helper()

	old := fetch
	t.Cleanup(func() { fetch = old })
	fetch = fn
}

func TestDownloadWritesWholeSheetsAndSkipsFailures(t *testing.T) {
	level := Level{Width: 16, Height: 16, Count: 10, Cols: 2, Rows: 2, Interval: 1000, Name: "M$M", Sigh: "s"} // 3 sheets
	spec := Spec{base: "https://i.ytimg.com/sb/x/s_L$L/$N.jpg?a=b", Levels: []Level{level}}
	sheet := sheetImage(t, level, 2, []color.RGBA{{255, 0, 0, 255}})

	var calls atomic.Int32
	fakeFetch(t, func(_ context.Context, address string) ([]byte, error) {
		calls.Add(1)
		if strings.Contains(address, "/M1.jpg") {
			return nil, errors.New("offline")
		}
		return sheet, nil
	})

	dir := t.TempDir()
	if done := Download(context.Background(), spec, 0, dir); done != 2 {
		t.Errorf("done = %d, want the two sheets that could be fetched", done)
	}
	if calls.Load() != 3 {
		t.Errorf("calls = %d", calls.Load())
	}

	for sheet, want := range map[int]bool{0: true, 1: false, 2: true} {
		_, err := os.Stat(filepath.Join(dir, SheetName(sheet)))
		if (err == nil) != want {
			t.Errorf("sheet %d: exists = %v, want %v", sheet, err == nil, want)
		}
	}
	if parts, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(parts) != 0 {
		t.Errorf("no half-written file may stay: %v", parts)
	}
}

func TestDownloadStopsWhenTheContextEnds(t *testing.T) {
	level := Level{Width: 16, Height: 16, Count: 100, Cols: 2, Rows: 2, Interval: 1000, Name: "M$M", Sigh: "s"} // 25 sheets
	spec := Spec{base: "https://i.ytimg.com/sb/x/s_L$L/$N.jpg?a=b", Levels: []Level{level}}

	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	fakeFetch(t, func(ctx context.Context, _ string) ([]byte, error) {
		if calls.Add(1) == 3 {
			cancel()
		}
		<-ctx.Done()
		return nil, ctx.Err()
	})

	done := make(chan struct{})
	go func() { Download(ctx, spec, 0, t.TempDir()); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Download must stop when the context ends")
	}
	if calls.Load() >= 25 {
		t.Errorf("it kept on asking after the end: %d calls", calls.Load())
	}
}

func TestDownloadNeverAsksForAnAddressOutsideYouTube(t *testing.T) {
	level := Level{Width: 16, Height: 16, Count: 4, Cols: 2, Rows: 2, Interval: 1000, Name: "M$M", Sigh: "s"}
	spec := Spec{base: "https://evil.example/sb/s_L$L/$N.jpg", Levels: []Level{level}}
	fakeFetch(t, func(context.Context, string) ([]byte, error) {
		t.Error("an address outside YouTube must not be fetched")
		return nil, errors.New("no")
	})

	if done := Download(context.Background(), spec, 0, t.TempDir()); done != 0 {
		t.Errorf("done = %d", done)
	}
}

// liveSpec is the spec of a real live stream (the signature is shortened).
const liveSpec = "https://i.ytimg.com/sb/sa_p_JplCXg/storyboard_live_90_3x3_b1/M$M.jpg?rs=AOn4CLA6#159#90#3#3"

func TestParseReadsTheSpecOfALiveStream(t *testing.T) {
	spec, err := Parse(liveSpec)
	if err != nil || len(spec.Levels) != 1 {
		t.Fatalf("levels = %d, err = %v", len(spec.Levels), err)
	}

	want := Level{Width: 159, Height: 90, Cols: 3, Rows: 3, Interval: LiveInterval, Live: true}
	if spec.Levels[0] != want {
		t.Errorf("level = %+v, want %+v", spec.Levels[0], want)
	}

	// A live level has no count, but the interval makes it usable without the
	// length of the video, which a stream does not have.
	if _, level, ok := spec.Choose(0); !ok || level != want {
		t.Errorf("Choose = %+v, %v", level, ok)
	}

	for _, bad := range []string{
		"https://i.ytimg.com/sb/x/M.jpg?rs=a#159#90#3#3",     // no $M
		"https://i.ytimg.com/sb/x/M$M.jpg?rs=a#159#90#3",     // a number is missing
		"https://i.ytimg.com/sb/x/M$M.jpg?rs=a#159#90#3#x",   // not a number
		"https://i.ytimg.com/sb/x/M$M.jpg?rs=a#159#90#0#3",   // no columns
		"https://i.ytimg.com/sb/x/M$M.jpg?rs=a#9000#90#3#3",  // a huge frame
		"https://i.ytimg.com/sb/x/M$M.jpg?rs=a#159#90#99#99", // a huge sheet
		"https://i.ytimg.com/sb/x/M$M.jpg?rs=a",
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) should fail", bad)
		}
	}
}

func TestLiveSheetURLCountsFromTheStartAndStaysOnYouTube(t *testing.T) {
	spec, err := Parse(liveSpec)
	if err != nil {
		t.Fatal(err)
	}

	got, err := spec.SheetURL(0, 88)
	if want := "https://i.ytimg.com/sb/sa_p_JplCXg/storyboard_live_90_3x3_b1/M88.jpg?rs=AOn4CLA6"; err != nil || got != want {
		t.Errorf("SheetURL = %q, %v, want %q", got, err, want)
	}
	for _, sheet := range []int{-1, maxLiveSheet + 1} {
		if _, err := spec.SheetURL(0, sheet); err == nil {
			t.Errorf("sheet %d should not exist", sheet)
		}
	}
	if _, err := spec.SheetURL(1, 0); err == nil {
		t.Error("a live stream has one level")
	}

	outside, err := Parse("https://evil.example/sb/x/M$M.jpg?rs=a#159#90#3#3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := outside.SheetURL(0, 0); err == nil {
		t.Error("an address outside YouTube must be refused")
	}
}

func TestLiveSheetIsFoundByTheTimeFromTheStart(t *testing.T) {
	level := Level{Width: 159, Height: 90, Cols: 3, Rows: 3, Interval: LiveInterval, Live: true}
	// 9 frames of 5 seconds: 45 seconds a sheet.
	for elapsed, want := range map[time.Duration]int{
		-time.Second: 0, 0: 0, 44 * time.Second: 0, 45 * time.Second: 1, 4057 * time.Second: 90,
	} {
		if got := LiveSheet(elapsed, level); got != want {
			t.Errorf("LiveSheet(%v) = %d, want %d", elapsed, got, want)
		}
	}
}

func TestRawOfALiveSheetKeepsAllRowsAndTheNativeSize(t *testing.T) {
	level := Level{Width: 16, Height: 16, Cols: 3, Rows: 3, Interval: LiveInterval, Live: true}
	if w, h := FrameSize(level); w != 16 || h != 16 {
		t.Errorf("a live frame is not made bigger: %dx%d", w, h)
	}

	// Only two frames have a picture yet, and the rest of the sheet is black.
	colors := []color.RGBA{{255, 0, 0, 255}, {0, 255, 0, 255}}
	raw, err := Raw(level, sheetImage(t, level, 3, colors), 4000)
	if err != nil {
		t.Fatal(err)
	}
	if want := 3 * 16 * 3 * 16 * 4; len(raw) != want {
		t.Errorf("len = %d, want %d: a live sheet is always whole", len(raw), want)
	}
	if px := raw[2]; !near(px, 255) { // the first pixel is red, as BGRA
		t.Errorf("first pixel R = %d", px)
	}
}

func TestFollowLiveFetchesTheRecentSheetsThenTheNewOnesAndDeletesTheOld(t *testing.T) {
	spec, err := Parse("https://i.ytimg.com/sb/x/M$M.jpg?rs=a#16#16#2#2")
	if err != nil {
		t.Fatal(err)
	}
	level := spec.Levels[0] // 4 frames of 5 seconds: 20 seconds a sheet

	var (
		now     atomic.Int64 // seconds since the start of the stream
		missing atomic.Bool
	)
	now.Store(1000) // sheet 50 is the newest
	oldClock, oldPoll := clock, livePoll
	t.Cleanup(func() { clock, livePoll = oldClock, oldPoll })
	start := time.Unix(1_000_000, 0)
	clock = func() time.Time { return start.Add(time.Duration(now.Load()) * time.Second) }
	livePoll = time.Millisecond

	sheet := sheetImage(t, level, 2, []color.RGBA{{255, 0, 0, 255}})
	fakeFetch(t, func(_ context.Context, address string) ([]byte, error) {
		if missing.Load() && strings.Contains(address, "/M56.jpg") {
			return nil, errors.New("not there yet")
		}
		return sheet, nil
	})

	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		FollowLive(ctx, spec, 0, dir, start)
		close(done)
	}()

	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timeout: %s", what)
			}
			time.Sleep(time.Millisecond)
		}
	}
	exists := func(n int) bool {
		_, err := os.Stat(filepath.Join(dir, SheetName(n)))
		return err == nil
	}

	// At the start: all the sheets there are (0 to 50), as far as liveKeep goes.
	waitFor("the first sheets", func() bool { return exists(0) && exists(50) })

	// The stream goes on, and a new sheet is not there yet at first.
	missing.Store(true)
	now.Store(1120) // sheet 56 is the newest now
	waitFor("the new sheets", func() bool { return exists(55) })
	if exists(56) {
		t.Error("a sheet that cannot be fetched must not be written")
	}
	missing.Store(false)
	waitFor("the sheet that came late", func() bool { return exists(56) })

	// Sheets older than liveKeep are deleted, to keep the folder small.
	now.Store(20 * (liveKeep + 20)) // sheet liveKeep+20 is the newest
	waitFor("old sheets to go", func() bool { return !exists(0) && !exists(20) && exists(21) && exists(liveKeep+20) })

	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("FollowLive must stop when the context ends")
	}
	if parts, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(parts) != 0 {
		t.Errorf("no half-written file may stay: %v", parts)
	}
}

func TestFromSheetsRefusesOtherHosts(t *testing.T) {
	for _, address := range []string{
		"http://i.ytimg.com/a", "https://127.0.0.1/a", "https://ytimg.com.example.org/a", "file:///etc/passwd",
	} {
		spec, err := FromSheets([]Sheets{{Width: 160, Height: 90, Cols: 5, Rows: 5, Count: 20, URLs: []string{address}}})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := spec.SheetURL(0, 0); err == nil {
			t.Errorf("%q was allowed as %q", address, got)
		}
	}
}

func TestFromSheetsLimitsTheFrames(t *testing.T) {
	spec, err := FromSheets([]Sheets{{Width: 160, Height: 90, Cols: 5, Rows: 5, Count: 1000, URLs: []string{"https://i.ytimg.com/a"}}})
	if err != nil {
		t.Fatal(err)
	}
	if spec.Levels[0].Count != 25 {
		t.Errorf("Count = %d, want 25", spec.Levels[0].Count)
	}

	if _, err := FromSheets([]Sheets{{Width: 9000, Height: 90, Cols: 5, Rows: 5, Count: 20, URLs: []string{"https://i.ytimg.com/a"}}}); err == nil {
		t.Error("a huge frame was accepted")
	}
}
