// Package notify shows a desktop notification: with notify-send, which dunst,
// mako, swaync and the notification daemons of the desktops listen to, or with
// osascript on macOS.
package notify

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"time"
)

// ErrNoTool means that the program that shows notifications is not installed.
var ErrNoTool = errors.New(Tool(runtime.GOOS) + " is not installed")

// Tool is the program that shows notifications on a system.
func Tool(system string) string {
	if system == "darwin" {
		return "osascript"
	}

	return "notify-send"
}

// arguments are what Tool needs to show a notification. The texts come after
// "--" as arguments, and never inside the script of osascript, so nothing in
// them can run or be read as an option.
func arguments(system, title, body string) []string {
	if system == "darwin" {
		return []string{
			"-e", "on run argv",
			"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
			"-e", "end run",
			"--", title, body,
		}
	}

	return []string{"--app-name=ytwatch", "--urgency=low", "--", title, body}
}

// timeout bounds the program: a daemon that does not answer must not leave a
// process behind.
const timeout = 5 * time.Second

// Send shows a notification. It waits for the program to end, so call it from
// a goroutine.
func Send(title, body string) error {
	path, err := exec.LookPath(Tool(runtime.GOOS))
	if err != nil {
		return ErrNoTool
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	return exec.CommandContext(ctx, path, arguments(runtime.GOOS, title, body)...).Run()
}
