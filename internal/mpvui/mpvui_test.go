package mpvui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

func TestTheCCButtonOpensAMenuOfTheSubtitleTracks(t *testing.T) {
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv is not installed")
	}

	dir := privateDir(t)
	if err := os.WriteFile(filepath.Join(dir, "ytwatch-ui.lua"), script, 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--no-config", "--ao=null", "--vo=null", "--osc=no", "--pause", "--msg-level=all=error"}
	for _, name := range []string{"english.srt", "portuguese.srt"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("1\n00:00:01,000 --> 00:00:02,000\nHi\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--sub-file="+path)
	}
	media := filepath.Join(dir, "sixty.wav")
	if err := os.WriteFile(media, silence(60), 0o600); err != nil {
		t.Fatal(err)
	}

	socket := filepath.Join(dir, "s.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, mpv, append(args,
		"--input-ipc-server="+socket,
		"--script="+filepath.Join(dir, "ytwatch-ui.lua"),
		"--script-opts=ytwatch-ui-size=1280x720,ytwatch-ui-dump="+filepath.Join(dir, "frame.ass"),
		media)...)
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
	reader := bufio.NewReader(conn)

	send := func(command ...any) {
		t.Helper()
		line, _ := json.Marshal(map[string]any{"command": command})
		if _, err := conn.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	// click moves the mouse and waits a little, as a real mouse does, so that the
	// script knows where the mouse is when the button goes down.
	click := func(x, y int) {
		t.Helper()
		send("mouse", x, y)
		time.Sleep(200 * time.Millisecond)
		send("mouse", x, y, 0, "single")
	}
	waitFor := func(what, want string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if drawn, _ := os.ReadFile(filepath.Join(dir, "frame.ass")); strings.Contains(string(drawn), want) {
				return
			} else if time.Now().After(deadline) {
				t.Fatalf("%s: %q was not drawn:\n%s", what, want, drawn)
			}
		}
	}
	property := func(name string) string {
		t.Helper()
		send("get_property", name)
		for range 50 {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			var reply struct {
				Data  any    `json:"data"`
				Error string `json:"error"`
				Event string `json:"event"`
			}
			if json.Unmarshal([]byte(line), &reply) == nil && reply.Event == "" && reply.Error != "" {
				return fmt.Sprint(reply.Data)
			}
		}
		t.Fatal("no answer for " + name)

		return ""
	}
	sid := func() string { return property("sid") }

	waitFor("controls", "/ 1:00")
	click(1208, 696) // the CC button
	waitFor("menu", "portuguese.srt")
	waitFor("menu", "Off")

	// The keys of mpv work with the list of tracks open: m still mutes.
	send("keypress", "m")
	for deadline := time.Now().Add(3 * time.Second); property("mute") != "true"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("m did not mute while the menu was open")
		}
	}

	// The menu has Off, then the tracks, 30 pixels each, ending at 644.
	click(1180, 620) // the third row: the second track
	for deadline := time.Now().Add(3 * time.Second); sid() != "2"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("sid = %s, want 2", sid())
		}
	}

	click(1208, 696)
	waitFor("menu again", "portuguese.srt")
	click(1180, 560) // the first row: Off
	for deadline := time.Now().Add(3 * time.Second); sid() != "false"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("sid = %s, want off", sid())
		}
	}
}

func TestTheMenuTranslatesTheAutomaticCaptionsWhenALanguageIsPicked(t *testing.T) {
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv is not installed")
	}

	dir := privateDir(t)
	if err := os.WriteFile(filepath.Join(dir, "ytwatch-ui.lua"), script, 0o600); err != nil {
		t.Fatal(err)
	}
	// A stand-in for "ytwatch --captions ID LANG", in a folder with a space in its
	// name, as the path of a real one may have.
	exeDir := filepath.Join(dir, "my bin")
	if err := os.Mkdir(exeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(exeDir, "fake-ytwatch")
	// More languages than fit, so that there is a list to scroll.
	languages := [][2]string{{"aa", "Afar"}}
	for i := range 20 {
		languages = append(languages, [2]string{"xx", fmt.Sprintf("Lang %02d", i)})
	}
	languages = append(languages, [2]string{"pt", "Portuguese"})
	data, _ := json.Marshal(map[string]any{"id": "abcdefghijk", "exe": exe, "translations": languages})
	if err := os.WriteFile(filepath.Join(dir, "ytwatch-ui.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	fake := "#!/bin/sh\n[ \"$1 $2 $3\" = \"--captions abcdefghijk pt\" ] || exit 3\nprintf '1\\n00:00:01,000 --> 00:00:02,000\\nOla\\n'\n"
	if err := os.WriteFile(exe, []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}

	args := []string{"--no-config", "--ao=null", "--vo=null", "--osc=no", "--pause", "--msg-level=all=error"}
	for _, name := range []string{"german.srt", "portuguese.srt"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("1\n00:00:01,000 --> 00:00:02,000\nHi\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--sub-file="+path)
	}
	media := filepath.Join(dir, "sixty.wav")
	if err := os.WriteFile(media, silence(60), 0o600); err != nil {
		t.Fatal(err)
	}

	socket := filepath.Join(dir, "s.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, mpv, append(args,
		"--input-ipc-server="+socket,
		"--script="+filepath.Join(dir, "ytwatch-ui.lua"),
		"--script-opts=ytwatch-ui-data="+filepath.Join(dir, "ytwatch-ui.json")+
			",ytwatch-ui-size=1280x720,ytwatch-ui-dump="+filepath.Join(dir, "frame.ass"),
		media)...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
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
	reader := bufio.NewReader(conn)

	send := func(command ...any) {
		t.Helper()
		line, _ := json.Marshal(map[string]any{"command": command})
		if _, err := conn.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	click := func(x, y int) {
		t.Helper()
		send("mouse", x, y)
		time.Sleep(200 * time.Millisecond)
		send("mouse", x, y, 0, "single")
	}
	waitFor := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if drawn, _ := os.ReadFile(filepath.Join(dir, "frame.ass")); strings.Contains(string(drawn), want) {
				return
			} else if time.Now().After(deadline) {
				t.Fatalf("%q was not drawn:\n%s", want, drawn)
			}
		}
	}
	titles := func() string {
		t.Helper()
		send("get_property", "track-list")
		for range 50 {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			var reply struct {
				Data  []map[string]any `json:"data"`
				Error string           `json:"error"`
				Event string           `json:"event"`
			}
			if json.Unmarshal([]byte(line), &reply) == nil && reply.Event == "" && reply.Error != "" {
				var names []string
				for _, track := range reply.Data {
					if track["type"] == "sub" {
						names = append(names, fmt.Sprint(track["title"]))
					}
				}
				return strings.Join(names, "|")
			}
		}
		t.Fatal("no answer for track-list")

		return ""
	}

	waitFor("/ 1:00")
	// The track of a cleaned lookup has no address that says it is automatic, only
	// the words of its name: "(Original)" for the speech (see package player,
	// cleanLookup).
	send("sub-add", filepath.Join(dir, "german.srt"), "auto", "German (Original)", "de")
	time.Sleep(300 * time.Millisecond)
	click(1208, 696) // CC
	waitFor("German (auto-generated)")
	waitFor("Auto-translate")
	click(1180, 620) // the row that opens the languages
	waitFor("type to search")
	// Typing searches, and Esc clears the search. The other keys must not fail.
	send("keypress", "z")
	waitFor("No language matches")
	for _, key := range []string{"ESC", "DOWN", "UP", "PGDWN", "END", "HOME", "p", "o", "r"} {
		send("keypress", key)
	}
	waitFor("Search: por_")

	// The wheel and the scroll bar move the list of all languages.
	send("keypress", "ESC")
	waitFor("Afar")
	scrolledAway := func(how string) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			drawn, _ := os.ReadFile(filepath.Join(dir, "frame.ass"))
			if !strings.Contains(string(drawn), "Afar") {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s did not scroll the list", how)
			}
		}
	}
	send("keypress", "WHEEL_DOWN")
	scrolledAway("the wheel")
	send("keypress", "HOME")
	waitFor("Afar")
	// The bar is at the right edge of the list. A press below its thumb brings
	// the thumb there. Holding and moving cannot be sent to mpv without a window.
	click(1225, 600)
	scrolledAway("a press on the scroll bar")
	send("keypress", "p")
	send("keypress", "o")
	send("keypress", "r")
	waitFor("Search: por_")
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(output.String(), "Lua error") {
		t.Fatalf("a key of the list failed:\n%s", output.String())
	}
	send("keypress", "ENTER")
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(titles(), "Portuguese (translated)"); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			drawn, _ := os.ReadFile(filepath.Join(dir, "frame.ass"))
			t.Fatalf("the translation was not added: %s\n%s\n%s", titles(), output.String(), regexp.MustCompile(`(?m)^.*(Could|Translat).*$`).FindAllString(string(drawn), -1))
		}
	}
}

func TestTheMenuListsTheSpeechOfAutomaticCaptionsOnce(t *testing.T) {
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv is not installed")
	}

	dir := privateDir(t)
	if err := os.WriteFile(filepath.Join(dir, "ytwatch-ui.lua"), script, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a-kind=asr.srt", "b-kind=asr.srt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("1\n00:00:01,000 --> 00:00:02,000\nHi\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	media := filepath.Join(dir, "sixty.wav")
	if err := os.WriteFile(media, silence(60), 0o600); err != nil {
		t.Fatal(err)
	}

	socket := filepath.Join(dir, "s.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, mpv, "--no-config", "--ao=null", "--vo=null", "--osc=no", "--pause", "--msg-level=all=error",
		"--input-ipc-server="+socket, "--script="+filepath.Join(dir, "ytwatch-ui.lua"),
		"--script-opts=ytwatch-ui-size=1280x720,ytwatch-ui-dump="+filepath.Join(dir, "frame.ass"), media)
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

	send := func(command ...any) {
		line, _ := json.Marshal(map[string]any{"command": command})
		if _, err := conn.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(500 * time.Millisecond)
	// YouTube lists the speech twice: "fr-orig" and a copy named "fr".
	send("sub-add", filepath.Join(dir, "a-kind=asr.srt"), "auto", "French (Original)", "fr-orig")
	send("sub-add", filepath.Join(dir, "b-kind=asr.srt"), "auto", "French (auto-generated)", "fr")
	time.Sleep(300 * time.Millisecond)
	send("mouse", 1208, 696)
	time.Sleep(200 * time.Millisecond)
	send("mouse", 1208, 696, 0, "single")
	time.Sleep(1500 * time.Millisecond)

	drawn, _ := os.ReadFile(filepath.Join(dir, "frame.ass"))
	if got := strings.Count(string(drawn), "French (auto-generated)"); got != 1 {
		t.Errorf("the speech is listed %d times, want once:\n%s", got, drawn)
	}
	if strings.Contains(string(drawn), "French (Original)") {
		t.Error("the name of yt-dlp is shown, not the one of YouTube")
	}
}
