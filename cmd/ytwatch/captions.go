package main

import (
	"context"
	"fmt"
	"io"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/player"
)

// isCaptionsCommand tells whether args are "ytwatch --captions ID LANG". It is
// not for people: the controls in mpv run it to get a translation of the
// automatic captions, which needs the cookies of the config.
func isCaptionsCommand(args []string) bool {
	return len(args) == 3 && args[0] == "--captions"
}

// runCaptions prints the translated captions on stdout, and what went wrong on
// stderr.
func runCaptions(args []string, cfg config.Config, stdout, stderr io.Writer) int {
	text, err := player.FetchTranslation(context.Background(), cfg, args[1], args[2])
	if err != nil {
		fmt.Fprintln(stderr, "ytwatch:", err)
		return 1
	}

	fmt.Fprint(stdout, text)

	return 0
}
