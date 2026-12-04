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
