package preview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A fake ueberzugpp writes every command it receives to a file.
func fakeUeberzugpp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "commands.log")
	script := "#!/bin/sh\ncat >> " + log + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ueberzugpp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	return log
}

func countRemoves(log string) int {
	data, _ := os.ReadFile(log)

	return strings.Count(string(data), `"action":"remove"`)
}

func TestARemoveSoonAfterAnAddIsSentAgain(t *testing.T) {
	log := fakeUeberzugpp(t)
	o := &Overlay{}
	t.Cleanup(o.Close)

	if !o.Show("/tmp/a.jpg", 1, 1, 20, 5) {
		t.Fatal("show failed")
	}
	o.Remove()

	deadline := time.Now().Add(3 * time.Second)
	for countRemoves(log) < 3 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if got := countRemoves(log); got != 3 {
		t.Errorf("the remove should be sent at once and twice more, got %d", got)
	}
}

func TestARemoveIsNotSentAgainWhenTheImageIsShownAgain(t *testing.T) {
	log := fakeUeberzugpp(t)
	o := &Overlay{}
	t.Cleanup(o.Close)

	o.Show("/tmp/a.jpg", 1, 1, 20, 5)
	o.Remove()
	time.Sleep(addGap + 20*time.Millisecond)
	o.Show("/tmp/b.jpg", 1, 1, 20, 5) // wanted again before the repeats

	time.Sleep(1300 * time.Millisecond)
	if got := countRemoves(log); got != 1 {
		t.Errorf("a repeated remove would hide the new image, removes = %d", got)
	}
}

func TestAGIFAndTheThumbnailDoNotTouchEachOther(t *testing.T) {
	log := fakeUeberzugpp(t)
	o := &Overlay{}
	t.Cleanup(o.Close)

	o.Show("/tmp/a.jpg", 60, 5, 40, 12)
	o.ShowGIF("/tmp/a.webp", 4, 9, 20, 10)
	o.ShowGIF("/tmp/a.webp", 4, 5, 20, 10) // the text scrolled
	time.Sleep(addGap + 100*time.Millisecond)

	data, _ := os.ReadFile(log)
	sent := string(data)
	if countRemoves(log) != 1 || !strings.Contains(sent, `"action":"remove","identifier":"ytwatch-gif"`) {
		t.Errorf("the old place should be cleared at once, and only there:\n%s", sent)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.thumbnail.visible || !o.gif.visible || o.gif.shown.y != 5 {
		t.Errorf("thumbnail = %+v, gif = %+v", o.thumbnail, o.gif)
	}
}

func TestTheImagesComeBackAfterACrash(t *testing.T) {
	log := fakeUeberzugpp(t)
	bin, _, _ := strings.Cut(os.Getenv("PATH"), ":")
	crashOnce := "#!/bin/sh\nif [ ! -e " + log + " ]; then read -r a; read -r b; echo \"$a$b\" > " + log + "; exit 1; fi\ncat >> " + log + "\n"
	if err := os.WriteFile(filepath.Join(bin, "ueberzugpp"), []byte(crashOnce), 0o755); err != nil {
		t.Fatal(err)
	}

	o := &Overlay{}
	t.Cleanup(o.Close)
	o.Show("/tmp/a.jpg", 1, 1, 20, 5)
	o.ShowGIF("/tmp/b.gif", 1, 10, 20, 5)

	adds := func() int {
		data, _ := os.ReadFile(log)
		return strings.Count(string(data), `"action":"add"`)
	}
	deadline := time.Now().Add(3 * time.Second)
	for adds() < 4 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := adds(); got != 4 {
		t.Errorf("adds = %d, want both images twice", got)
	}
}
