package player

import (
	"os/exec"
	"testing"
	"time"
)

func TestRemoteFollowsWhatMpvSays(t *testing.T) {
	r := &Remote{state: AudioState{Loading: true}}
	now := time.Unix(1000, 0)

	for _, line := range []string{
		`{"event":"property-change","id":3,"name":"media-title","data":"A song"}`,
		`{"event":"property-change","id":2,"name":"duration","data":61.5}`,
		`{"event":"property-change","id":4,"name":"volume","data":80.0}`,
		`{"event":"property-change","id":5,"name":"playlist-pos-1","data":2}`,
		`{"event":"property-change","id":6,"name":"playlist-count","data":3}`,
		`{"event":"property-change","id":2,"name":"unknown"}`,
		`not json`,
		`{"request_id":100,"error":"property unavailable"}`,
	} {
		r.read([]byte(line), now)
	}
	want := AudioState{Title: "A song", Duration: 61500 * time.Millisecond, Volume: 80, Loading: true, Track: 2, Tracks: 3}
	if r.state != want {
		t.Fatalf("state = %+v, want %+v", r.state, want)
	}

	// The time moves on between two answers, but not far without one.
	r.read([]byte(`{"request_id":100,"error":"success","data":10}`), now)
	if got := r.at(now.Add(time.Second)); got != 11*time.Second || r.state.Loading {
		t.Errorf("a second later = %v", got)
	}
	if got := r.at(now.Add(time.Minute)); got != 12*time.Second {
		t.Errorf("without an answer = %v", got)
	}

	// It stands still in a pause.
	r.read([]byte(`{"event":"property-change","name":"pause","data":true}`), now.Add(time.Second))
	if got := r.at(now.Add(5 * time.Second)); got != 11*time.Second {
		t.Errorf("paused = %v", got)
	}

	// The next one of a queue starts again.
	r.read([]byte(`{"event":"start-file"}`), now)
	if got := r.at(now); got != 0 || !r.state.Loading {
		t.Errorf("the next audio = %v", got)
	}
}

func TestAMissingRemoteIsAnErrorAndNotACrash(t *testing.T) {
	var r *Remote
	if r.Key("SPACE") == nil {
		t.Error("without audio there is nothing to control")
	}
}

// news gets a value when the remote of startSilence says that it changed.
var news = make(chan struct{}, 1)

// startSilence plays silence in a real mpv that is controlled like audio.
func startSilence(t *testing.T) (*Remote, *exec.Cmd) {
	t.Helper()

	path, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv is not installed")
	}

	remote, theirs, err := newRemote()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "--no-config", "--no-terminal", "--ao=null", "--no-video", "--force-window=no",
		"--input-ipc-client="+remoteFD, "av://lavfi:anullsrc=d=60")
	cmd.ExtraFiles = append(cmd.ExtraFiles, theirs)
	err = cmd.Start()
	theirs.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	remote.OnChange(func() {
		select {
		case news <- struct{}{}:
		default:
		}
	})
	go remote.follow()

	return remote, cmd
}

func waitState(t *testing.T, r *Remote, what string, ok func(AudioState) bool) AudioState {
	t.Helper()

	var state AudioState
	for range 100 {
		if state = r.State(); ok(state) {
			return state
		}
		select {
		case <-news: // a change is told at once, without another question
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatalf("%s: %+v", what, state)

	return state
}

func TestRemoteControlsARealMpvThatEndsWithTheConnection(t *testing.T) {
	r, cmd := startSilence(t)

	waitState(t, r, "it plays", func(s AudioState) bool { return !s.Loading && s.Position > 0 })

	for _, step := range []struct {
		key  string
		want func(AudioState) bool
	}{
		{"SPACE", func(s AudioState) bool { return s.Paused }},
		{"p", func(s AudioState) bool { return !s.Paused }},
		{"9", func(s AudioState) bool { return s.Volume == 98 }},
		{"0", func(s AudioState) bool { return s.Volume == 100 }},
		{"m", func(s AudioState) bool { return s.Muted }},
		{"]", func(s AudioState) bool { return s.Speed > 1.05 }},
		{"BS", func(s AudioState) bool { return s.Speed == 1 }},
		{"RIGHT", func(s AudioState) bool { return s.Position >= 5*time.Second }},
	} {
		if err := r.Key(step.key); err != nil {
			t.Fatal(err)
		}
		waitState(t, r, step.key, step.want)
	}

	r.close()

	ended := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("mpv goes on without anything that can stop it")
	}
}
