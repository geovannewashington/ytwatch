package notify

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
	if err := os.WriteFile(filepath.Join(dir, Tool(runtime.GOOS)), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	if err := Send("-t evil", "$(touch x)"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(log)
	want := strings.Join(arguments(runtime.GOOS, "-t evil", "$(touch x)"), "\n") + "\n"
	if string(data) != want {
		t.Errorf("args:\n%s\nwant:\n%s", strings.ReplaceAll(string(data), "\n", "|"), strings.ReplaceAll(want, "\n", "|"))
	}
}

func TestTheTextsAreNeverPartOfAScript(t *testing.T) {
	for _, system := range []string{"linux", "darwin"} {
		args := arguments(system, "-t evil", `" & quit`)
		if n := len(args); args[n-3] != "--" || args[n-2] != "-t evil" || args[n-1] != `" & quit` {
			t.Errorf("%s: %q", system, args)
		}
		for _, arg := range args[:len(args)-3] {
			if strings.Contains(arg, "evil") || strings.Contains(arg, "quit") {
				t.Errorf("%s: a text is in %q", system, arg)
			}
		}
	}
}
