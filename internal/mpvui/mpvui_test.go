package mpvui

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geovannewashington/ytwatch/internal/storyboard"
)

func privateDir(t *testing.T) string {
	t.Helper()

	dir, err := os.MkdirTemp("", "ytwatch-ui-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	return dir
}

func TestPrepareWritesTheScriptAndTheDataAndGivesTheArguments(t *testing.T) {
	dir := privateDir(t)
	in := Input{Title: "A  video\x07 title", Duration: 213 * time.Second, Heatmap: []float64{1, 0.5, 0}}

	args, done, err := Prepare(context.Background(), dir, in)
	if err != nil {
		t.Fatal(err)
	}
	<-done

	want := []string{
		"--osc=no", "--osd-bar=no",
		"--script=" + filepath.Join(dir, "ytwatch-ui.lua"),
		"--script-opts-append=ytwatch-ui-data=" + filepath.Join(dir, "ytwatch-ui.json"),
	}
	if strings.Join(args, "\n") != strings.Join(want, "\n") {
		t.Errorf("args = %q, want %q", args, want)
	}

	for _, name := range []string{"ytwatch-ui.lua", "ytwatch-ui.json"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v", name, info, err)
		}
	}

	var got fileData
	raw, _ := os.ReadFile(filepath.Join(dir, "ytwatch-ui.json"))
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Title != "A  video  title" || got.Duration != 213 || len(got.Heatmap) != 3 || got.Storyboard != nil {
		t.Errorf("data = %+v", got)
	}

	script, _ := os.ReadFile(filepath.Join(dir, "ytwatch-ui.lua"))
	if !bytes.Equal(script, scriptSource()) || !strings.Contains(string(script), "ytwatch-ui") {
		t.Error("the script of the binary must be the one that is written")
	}
}

func scriptSource() []byte { return script }

func TestPrepareWithNothingKnownStillWorks(t *testing.T) {
	dir := privateDir(t)

	args, done, err := Prepare(context.Background(), dir, Input{})
	if err != nil || len(args) != 4 {
		t.Fatalf("args = %q, err = %v", args, err)
	}
	<-done

	raw, _ := os.ReadFile(filepath.Join(dir, "ytwatch-ui.json"))
	if string(raw) != "{}" {
		t.Errorf("no title, graph or pictures: %s", raw)
	}
}

func TestPrepareDescribesThePicturesAndFetchesThemOnlyFromYouTube(t *testing.T) {
	dir := privateDir(t)
	// A spec that points outside YouTube: it is described, and nothing is fetched.
	spec := "https://evil.example/sb/x/s_L$L/$N.jpg?a=b|160#90#108#5#5#2000#M$M#sigh"

	_, done, err := Prepare(context.Background(), dir, Input{Duration: 213 * time.Second, StoryboardSpec: spec})
	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the download must end")
	}

	var got fileData
	raw, _ := os.ReadFile(filepath.Join(dir, "ytwatch-ui.json"))
	_ = json.Unmarshal(raw, &got)
	if b := got.Storyboard; b == nil || b.Width != 320 || b.Height != 180 || b.Cols != 5 || b.Rows != 5 || b.Interval != 2000 || b.Count != 108 || b.Dir != dir {
		t.Errorf("storyboard = %+v", got.Storyboard)
	}

	if files, _ := filepath.Glob(filepath.Join(dir, "sheet-*")); len(files) != 0 {
		t.Errorf("nothing may be fetched from outside YouTube: %v", files)
	}

	// A broken spec is no pictures, not an error.
	_, done, err = Prepare(context.Background(), privateDir(t), Input{StoryboardSpec: "nonsense"})
	if err != nil {
		t.Errorf("a broken spec must not stop the controls: %v", err)
	}
	<-done
}

func TestPrepareStopsDownloadingWhenTheContextEnds(t *testing.T) {
	dir := privateDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	spec := "https://i.ytimg.com/sb/x/s_L$L/$N.jpg?a=b|160#90#108#5#5#2000#M$M#sigh"
	_, done, err := Prepare(ctx, dir, Input{Duration: time.Minute, StoryboardSpec: spec})
	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the download must stop when the context ends")
	}
}

func TestPrepareRefusesAFolderMpvCannotHoldInAnOption(t *testing.T) {
	for _, dir := range []string{"", "/tmp/a,b", "/tmp/a=b", "/tmp/a b", "/tmp/a%b", "/tmp/a\"b", "/tmp/a\nb"} {
		if _, _, err := Prepare(context.Background(), dir, Input{}); err == nil {
			t.Errorf("%q should be refused", dir)
		}
	}
}

func TestCleanTitle(t *testing.T) {
	if got := cleanTitle("  a\nb\x1b[31m\u0085c  "); got != "a b [31m c" {
		t.Errorf("cleanTitle = %q", got)
	}
	if got := cleanTitle(strings.Repeat("é", 500)); len([]rune(got)) != maxTitle {
		t.Errorf("the title must be cut, got %d characters", len([]rune(got)))
	}
}

// The script runs in a real mpv, with data of every kind. It must load, draw
// and say nothing: mpv writes a script's errors to its log.
func TestTheScriptRunsInMpvWithoutErrors(t *testing.T) {
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv is not installed")
	}

	for name, data := range map[string]string{
		"full":    `{"title":"A title","duration":60,"heatmap":[0,0.5,1,0.5,0],"storyboard":{"width":160,"height":90,"cols":5,"rows":5,"interval":2000,"count":30,"dir":"/nonexistent"}}`,
		"empty":   `{}`,
		"broken":  `not json {{{`,
		"strange": `{"title":123,"duration":"x","heatmap":"nope","storyboard":{"width":"a","cols":-1}}`,
		"hostile": `{"title":"{\\fs300}\\N{\\p1}","heatmap":[1,"a",null,{},[1],2,-9,1e999],"storyboard":{"width":99999999}}`,
	} {
		dir := privateDir(t)
		if err := os.WriteFile(filepath.Join(dir, "ytwatch-ui.lua"), script, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "ytwatch-ui.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 1800*time.Millisecond)
		cmd := exec.CommandContext(ctx, mpv, "--no-config", "--no-audio", "--vo=null", "--osc=no", "--pause", "--msg-level=all=error",
			"--script="+filepath.Join(dir, "ytwatch-ui.lua"),
			"--script-opts=ytwatch-ui-data="+filepath.Join(dir, "ytwatch-ui.json")+",ytwatch-ui-size=1280x720,ytwatch-ui-dump="+filepath.Join(dir, "frame.ass"),
			"av://lavfi:color=c=black:s=64x64:r=5:d=60")
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		_ = cmd.Run() // it is stopped by the timeout
		cancel()

		if strings.Contains(output.String(), "rror") {
			t.Errorf("%s: mpv reported an error:\n%s", name, output.String())
		}
		if _, err := os.Stat(filepath.Join(dir, "frame.ass")); err != nil {
			t.Errorf("%s: the script drew nothing: %v\n%s", name, err, output.String())
		}
	}
}

func TestSafeOptionRefusesWhatSplitsAnOption(t *testing.T) {
	for _, path := range []string{"/tmp/a,b", "/tmp/a=b", "/tmp/a:b", "/tmp/a b", "", "/tmp/a'b"} {
		if safeOption(path) {
			t.Errorf("%q must be refused", path)
		}
	}
	if !safeOption("/tmp/ytwatch-mpv-123") {
		t.Error("a plain path is fine")
	}
}

func TestTheScriptSavesThePositionNowAndThenWhenAskedTo(t *testing.T) {
	src := string(script)
	for _, want := range []string{"write-watch-later-config", "save-position-on-quit", "add_periodic_timer(30"} {
		if !strings.Contains(src, want) {
			t.Errorf("the script should contain %q", want)
		}
	}
}

func TestPrepareDescribesALiveStreamAndFollowsItOnlyWithItsStartTime(t *testing.T) {
	// The address is outside YouTube, so nothing is fetched.
	spec := "https://evil.example/sb/x/M$M.jpg?rs=a#159#90#3#3"
	start := time.Unix(1_700_000_000, 0)

	dir := privateDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	_, done, err := Prepare(ctx, dir, Input{StoryboardSpec: spec, LiveStart: start})
	if err != nil {
		t.Fatal(err)
	}

	var got fileData
	raw, _ := os.ReadFile(filepath.Join(dir, "ytwatch-ui.json"))
	_ = json.Unmarshal(raw, &got)
	// The pictures count from a little before the start of the stream. A live
	// frame keeps its own size, and there is no count.
	if b := got.Storyboard; b == nil || !b.Live || b.Start != 1_700_000_000-float64(storyboard.LiveOriginShift/time.Second) || b.Width != 159 || b.Height != 90 ||
		b.Cols != 3 || b.Rows != 3 || b.Interval != 5000 || b.Count != 0 {
		t.Errorf("storyboard = %+v", got.Storyboard)
	}

	// The follower runs until the context ends.
	select {
	case <-done:
		t.Fatal("a live stream is followed until the context ends")
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the follower must stop when the context ends")
	}

	// Without the start of the stream the pictures cannot be found.
	dir = privateDir(t)
	_, done, err = Prepare(context.Background(), dir, Input{StoryboardSpec: spec})
	if err != nil {
		t.Fatal(err)
	}
	<-done
	got = fileData{}
	raw, _ = os.ReadFile(filepath.Join(dir, "ytwatch-ui.json"))
	_ = json.Unmarshal(raw, &got)
	if got.Storyboard != nil {
		t.Errorf("no start, no pictures: %+v", got.Storyboard)
	}
}

// silence is a WAV file of the given seconds, so that mpv knows its length.
func silence(seconds int) []byte {
	const rate = 8000
	samples := bytes.Repeat([]byte{0x80}, seconds*rate)

	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(36+len(samples)))
	out.WriteString("WAVEfmt ")
	for _, field := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate), uint16(1), uint16(8)} {
		_ = binary.Write(&out, binary.LittleEndian, field)
	}
	out.WriteString("data")
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(samples)))
	out.Write(samples)

	return out.Bytes()
}

// liveSheet is a raw sheet of 2 by 2 frames of 16 by 16 pixels where every
// pixel of the frame number n is (n mod 256, n / 256, 0) as BGRA.
func liveSheet(sheet int) []byte {
	var out []byte
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			n := sheet*4 + (y/16)*2 + x/16
			out = append(out, byte(n%256), byte(n/256), 0, 255)
		}
	}

	return out
}

func TestTheScriptFindsTheLivePictureByTheTimeBehindTheLiveEdge(t *testing.T) {
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv is not installed")
	}

	// The stream began 10 minutes ago, with a frame every 5 seconds.
	dir := privateDir(t)
	began := time.Now().Add(-10 * time.Minute)
	frame := int(time.Since(began) / (5 * time.Second)) // about 120
	for sheet := (frame - 20) / 4; sheet <= (frame+3)/4; sheet++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("sheet-%d.bgra", sheet)), liveSheet(sheet), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data := fmt.Sprintf(`{"duration":60,"storyboard":{"width":16,"height":16,"cols":2,"rows":2,"interval":5000,`+
		`"count":0,"dir":%q,"live":true,"start":%d}}`, dir, began.Unix())
	if err := os.WriteFile(filepath.Join(dir, "ytwatch-ui.lua"), script, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ytwatch-ui.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	socket := filepath.Join(dir, "s.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// A file of 60 seconds stands for the part of the stream mpv has.
	media := filepath.Join(dir, "sixty.wav")
	if err := os.WriteFile(media, silence(60), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, mpv, "--no-config", "--ao=null", "--vo=null", "--osc=no", "--pause", "--msg-level=all=error",
		"--input-ipc-server="+socket,
		"--script="+filepath.Join(dir, "ytwatch-ui.lua"),
		"--script-opts=ytwatch-ui-data="+filepath.Join(dir, "ytwatch-ui.json")+",ytwatch-ui-size=1280x720,ytwatch-ui-dump="+filepath.Join(dir, "frame.ass"),
		media)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()

	var conn net.Conn
	for deadline := time.Now().Add(5 * time.Second); conn == nil; time.Sleep(20 * time.Millisecond) {
		if conn, _ = net.Dial("unix", socket); conn == nil && time.Now().After(deadline) {
			t.Fatal("mpv did not open its socket")
		}
	}
	defer conn.Close()

	// The script is ready when it has drawn the controls with the length of the
	// file ("0:00 / 1:00"). A mouse that moves before that is not heard.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if drawn, _ := os.ReadFile(filepath.Join(dir, "frame.ass")); strings.Contains(string(drawn), "/ 1:00") {
			break
		} else if time.Now().After(deadline) {
			t.Fatal("the script did not draw the controls")
		}
	}

	// hover moves the mouse over the bar and reads the number of the frame the
	// script draws.
	hover := func(x int) int {
		t.Helper()
		thumb := filepath.Join(dir, "frame.ass.thumb")
		_ = os.Remove(thumb)
		line, _ := json.Marshal(map[string]any{"command": []any{"mouse", x, 670}})
		if _, err := conn.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}

		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			var command struct {
				File string `json:"file"`
			}
			raw, _ := os.ReadFile(thumb)
			if json.Unmarshal(raw, &command) != nil || command.File == "" {
				continue
			}
			if pixel, err := os.ReadFile(command.File); err == nil && len(pixel) >= 4 {
				return int(pixel[0]) + 256*int(pixel[1])
			}
		}
		t.Fatalf("no picture for the mouse at %d", x)

		return -1
	}

	// The right end of the bar is the end of what mpv has, about 5 seconds behind
	// the clock. The left end is 60 seconds, 12 frames, before it.
	right := hover(1270)
	if right < frame-2 || right > frame {
		t.Errorf("right end: frame %d, want about %d", right, frame-1)
	}
	left := hover(60)
	if left < frame-14 || left > frame-10 {
		t.Errorf("left end: frame %d, want about %d", left, frame-13)
	}
}
