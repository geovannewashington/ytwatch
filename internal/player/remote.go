package player

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"sync"
	"syscall"
	"time"
)

// remoteFD is the number of the connection inside mpv: the first file after
// the standard ones, see exec.Cmd.ExtraFiles.
const remoteFD = "fd://3"

// AudioState is what plays in an mpv without a window.
type AudioState struct {
	Title    string
	Position time.Duration
	Duration time.Duration // 0 for a live stream, and until mpv knows it
	Volume   int
	Speed    float64
	Muted    bool
	Paused   bool
	Loading  bool // nothing was heard yet
	// Track and Tracks are the place in a queue, from 1.
	Track, Tracks int
}

// Remote controls an mpv that has no window. It is a private connection and
// not a socket in a folder, so no other program can use it. mpv quits when it
// closes, so the audio can never go on without a ytwatch that can stop it,
// however ytwatch ends.
type Remote struct {
	conn net.Conn

	mu       sync.Mutex
	state    AudioState
	position time.Duration
	heard    time.Time // when position was true
	changed  func()    // called after something changed
}

// The properties that mpv reports when they change, by the number of the
// request. The position changes all the time, so it is asked for instead.
var observed = []string{"pause", "duration", "media-title", "volume", "playlist-pos-1", "playlist-count", "speed", "mute"}

const (
	positionRequest = 100
	// newPositionRequest asks for the position after a jump, which is shown at
	// once.
	newPositionRequest = 101
)

// newRemote makes the connection. The file is mpv's end of it: it is given to
// mpv and closed here after mpv started.
func newRemote() (*Remote, *os.File, error) {
	// Another program that starts between these calls would inherit both ends
	// and keep the audio alive.
	syscall.ForkLock.RLock()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fds[0])
		syscall.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, nil, err
	}

	ours, theirs := os.NewFile(uintptr(fds[0]), "mpv"), os.NewFile(uintptr(fds[1]), "mpv")
	conn, err := net.FileConn(ours) // a copy, so ours is not needed after it
	ours.Close()
	if err != nil {
		theirs.Close()

		return nil, nil, err
	}

	return &Remote{conn: conn, state: AudioState{Loading: true}}, theirs, nil
}

// follow asks mpv for its properties and reads what it says until it ends.
func (r *Remote) follow() {
	for i, name := range observed {
		_ = r.send(0, "observe_property", i+1, name)
	}

	scanner := bufio.NewScanner(r.conn)
	scanner.Buffer(make([]byte, 4096), maxIPCLine)
	for scanner.Scan() {
		if !r.read(scanner.Bytes(), time.Now()) {
			continue
		}

		r.mu.Lock()
		changed := r.changed
		r.mu.Unlock()
		if changed != nil {
			changed()
		}
	}
}

// OnChange sets what is called, from another goroutine, when the audio pauses,
// jumps or changes in another way. The time that passes is not a change.
func (r *Remote) OnChange(changed func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.changed = changed
}

// read takes in one line of mpv: a property that changed, or the position. It
// reports whether there is something new to show.
func (r *Remote) read(line []byte, now time.Time) (news bool) {
	var msg struct {
		Event   string          `json:"event"`
		Name    string          `json:"name"`
		Data    json.RawMessage `json:"data"`
		Request int             `json:"request_id"`
		Error   string          `json:"error"`
	}
	if json.Unmarshal(line, &msg) != nil {
		return false
	}
	if msg.Event == "playback-restart" { // it started, or jumped
		_ = r.send(newPositionRequest, "get_property", "time-pos")
		return false
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	var number float64
	_ = json.Unmarshal(msg.Data, &number) // it stays 0 for anything else

	seconds := time.Duration(number * float64(time.Second))

	switch {
	case msg.Event == "start-file":
		r.state.Loading, r.position = true, 0
	case msg.Event == "" && (msg.Request == positionRequest || msg.Request == newPositionRequest):
		if msg.Error == "success" {
			r.position, r.heard, r.state.Loading = seconds, now, false
		}
	case msg.Event != "property-change":
	case msg.Name == "pause":
		r.position, r.heard = r.at(now), now
		r.state.Paused = string(msg.Data) == "true"
	case msg.Name == "duration":
		r.state.Duration = seconds
	case msg.Name == "media-title":
		_ = json.Unmarshal(msg.Data, &r.state.Title)
	case msg.Name == "volume":
		r.state.Volume = int(number + 0.5)
	case msg.Name == "speed":
		r.position, r.heard = r.at(now), now
		r.state.Speed = number
	case msg.Name == "mute":
		r.state.Muted = string(msg.Data) == "true"
	case msg.Name == "playlist-pos-1":
		r.state.Track = int(number)
	case msg.Name == "playlist-count":
		r.state.Tracks = int(number)
	}

	return msg.Event == "property-change" || msg.Event == "start-file" || msg.Request == newPositionRequest
}

// at is the position now: mpv said it a moment ago, and it moves on by itself.
func (r *Remote) at(now time.Time) time.Duration {
	if r.state.Paused || r.state.Loading {
		return r.position
	}

	// mpv is asked every second. When it does not answer it is waiting for the
	// network, and the time must not run ahead.
	passed := min(max(now.Sub(r.heard), 0), 2*time.Second)
	if r.state.Speed > 0 {
		passed = time.Duration(float64(passed) * r.state.Speed)
	}
	position := r.position + passed
	if r.state.Duration > 0 {
		position = min(position, r.state.Duration)
	}

	return position
}

// State is what plays now. It also asks mpv for the position, for the next
// call.
func (r *Remote) State() AudioState {
	_ = r.send(positionRequest, "get_property", "time-pos")

	r.mu.Lock()
	defer r.mu.Unlock()

	state := r.state
	state.Position = r.at(time.Now())

	return state
}

// send writes a command. It never waits for long: mpv reads its connection all
// the time, and one that does not is stuck.
func (r *Remote) send(request int, command ...any) error {
	if r == nil {
		return errors.New("no audio is playing")
	}

	data, err := json.Marshal(map[string]any{"command": command, "request_id": request})
	if err != nil {
		return err
	}

	_ = r.conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	_, err = r.conn.Write(append(data, '\n'))

	return err
}

// Key presses a key in mpv, by its name there, such as "SPACE" or "Shift+LEFT".
// It does what the key bindings of mpv and of the user's input.conf say.
func (r *Remote) Key(name string) error {
	return r.send(0, "keypress", name)
}

func (r *Remote) close() { _ = r.conn.Close() }
