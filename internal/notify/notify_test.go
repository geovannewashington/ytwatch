package notify

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSendNeedsNotifySend(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := Send("a", "b"); !errors.Is(err, ErrNoTool) {
		t.Errorf("err = %v, want ErrNoTool", err)
	}
}

func TestSendGivesTheTextsAsArgumentsAfterTheOptions(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + log + "\n"
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	if err := Send("-t evil", "$(touch x)"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(log)
	want := "--app-name=ytwatch\n--urgency=low\n--\n-t evil\n$(touch x)\n"
	if string(data) != want {
		t.Errorf("args:\n%s\nwant:\n%s", strings.ReplaceAll(string(data), "\n", "|"), strings.ReplaceAll(want, "\n", "|"))
	}
}
