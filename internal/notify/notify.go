// Package notify shows a desktop notification with notify-send, which dunst,
// mako, swaync and the notification daemons of the desktops listen to.
package notify

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

// ErrNoTool means that notify-send is not installed.
var ErrNoTool = errors.New("notify-send is not installed")

// timeout bounds the program: a daemon that does not answer must not leave a
// process behind.
const timeout = 5 * time.Second

// Send shows a notification. It waits for notify-send to end, so call it from
// a goroutine. The texts are arguments of the program, never a shell command,
// and "--" keeps one that starts with a dash from being read as an option.
func Send(title, body string) error {
	path, err := exec.LookPath("notify-send")
	if err != nil {
		return ErrNoTool
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	return exec.CommandContext(ctx, path, "--app-name=ytwatch", "--urgency=low", "--", title, body).Run()
}
