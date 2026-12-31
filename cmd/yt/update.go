package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/geovannewashington/ytwatch/internal/update"
)

// What "yt update" uses, as variables so tests do not use the network or
// replace the test program.
var (
	updateLatest     = update.Latest
	updateDownload   = update.Download
	updateExecutable = update.Executable
	updateReplace    = update.Replace
	updateShortName  = update.ShortName
)

// addShortName gives the name "yt" to a program that is current but still has
// only its old name: a release from before that name replaced just the file.
// Where the user may not write, a package manager gives the names.
func addShortName(stderr io.Writer) {
	path, err := updateExecutable()
	if err == nil {
		_, err = updateShortName(path)
	}
	if err != nil && !errors.Is(err, fs.ErrPermission) {
		fmt.Fprintln(stderr, "yt: cannot add the name yt:", err)
	}
}

// runUpdate is "yt update" and "yt update --check". It returns the
// exit code. The check only says whether a newer release exists.
func runUpdate(args []string, current string, stdout, stderr io.Writer) int {
	check := len(args) == 1 && args[0] == "--check"
	if len(args) > 0 && !check {
		fmt.Fprintln(stderr, "usage: yt update [--check]")
		return 2
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	latest, err := updateLatest(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "yt: cannot find the latest release:", err)
		return 1
	}

	installed, err := update.ParseVersion(current)
	if err != nil {
		// A build from a checkout ("dev") has no number to compare.
		fmt.Fprintf(stdout, "ytwatch %s is a build from source. The latest release is %s.\n", current, latest)
		fmt.Fprintln(stdout, "Update it with: git pull && make install")

		return 1
	}

	if !latest.Newer(installed) {
		fmt.Fprintf(stdout, "ytwatch %s is up to date.\n", installed)
		if !check {
			addShortName(stderr)
		}

		return 0
	}

	if check {
		fmt.Fprintf(stdout, "ytwatch %s is available (you have %s). Run: yt update\n", latest, installed)
		return 0
	}

	path, err := updateExecutable()
	if err != nil {
		fmt.Fprintln(stderr, "yt: cannot find this program:", err)
		return 1
	}

	fmt.Fprintf(stdout, "Downloading ytwatch %s...\n", latest)

	program, err := updateDownload(ctx, latest, update.Arch())
	if err != nil {
		fmt.Fprintln(stderr, "yt:", err)
		return 1
	}

	if err := updateReplace(path, program); err != nil {
		fmt.Fprintln(stderr, "yt:", err)
		fmt.Fprintln(stderr, "Run the install command of the README instead: it can write where you can.")

		return 1
	}

	// Before it was "yt", the program was installed as "ytwatch". The update is
	// done at this point, so a name that cannot change is only a warning.
	path, err = updateShortName(path)
	if err != nil {
		fmt.Fprintln(stderr, "yt: cannot add the name yt:", err)
	}

	fmt.Fprintf(stdout, "Updated ytwatch %s to %s in %s. Checksum ok.\n", installed, latest, path)

	return 0
}
