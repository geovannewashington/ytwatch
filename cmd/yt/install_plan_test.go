package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/geovannewashington/ytwatch/internal/config"
)

func lookPathOf(found ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		for _, f := range found {
			if f == name {
				return "/usr/bin/" + name, nil
			}
		}

		return "", errors.New("not found")
	}
}

func TestPlanInstallForPacmanKeepsTheOrder(t *testing.T) {
	plan := planInstall([]string{"yt-dlp", "mpv", "ffmpeg"}, lookPathOf("pacman"))

	want := "sudo pacman -S --needed yt-dlp mpv ffmpeg"
	if plan.command != want {
		t.Errorf("command = %q\nwant      %q", plan.command, want)
	}
}

func TestPlanInstallForAptUsesPipxForYtDlp(t *testing.T) {
	plan := planInstall([]string{"yt-dlp", "mpv"}, lookPathOf("apt-get"))

	want := "sudo apt install pipx mpv && pipx install yt-dlp"
	if plan.command != want {
		t.Errorf("command = %q, want %q", plan.command, want)
	}

	plan = planInstall([]string{"mpv", "ffmpeg"}, lookPathOf("apt-get"))
	if plan.command != "sudo apt install mpv ffmpeg" {
		t.Errorf("without yt-dlp pipx is not needed, got %q", plan.command)
	}
}

func TestPlanInstallWithoutAKnownPackageManagerOnlyListsTheNames(t *testing.T) {
	plan := planInstall([]string{"mpv", "ffmpeg"}, lookPathOf())

	if plan.command != "" {
		t.Errorf("no command can be right for an unknown system, got %q", plan.command)
	}
	if len(plan.notes) == 0 || !strings.Contains(plan.notes[0], "mpv, ffmpeg") {
		t.Errorf("the missing programs should be listed: %v", plan.notes)
	}

	if got := planInstall(nil, lookPathOf("pacman")); got.command != "" || got.notes != nil {
		t.Errorf("nothing missing needs no plan: %+v", got)
	}
}

func TestDoctorShowsTheInstallCommandOnlyWhenSomethingIsMissing(t *testing.T) {
	var out bytes.Buffer
	code := runDoctor(&out, config.Default(), fakeProbe(nil, "pacman", "yt-dlp", "mpv"))

	if code != 1 || !strings.Contains(out.String(), "sudo pacman -S --needed ffmpeg") {
		t.Errorf("the report should end with the install command, exit code %d:\n%s", code, out.String())
	}

	out.Reset()
	code = runDoctor(&out, config.Default(), fakeProbe(nil, "yt-dlp", "mpv", "ffmpeg"))

	if code != 0 || strings.Contains(out.String(), "Install what is missing") {
		t.Errorf("nothing is missing, exit code %d:\n%s", code, out.String())
	}
}

func TestInstallCommandPrintsNothingElseAndNothingWhenComplete(t *testing.T) {
	got := installCommand(config.Default(), fakeProbe(nil, "pacman", "yt-dlp"))
	if got != "sudo pacman -S --needed mpv ffmpeg" {
		t.Errorf("installCommand = %q", got)
	}

	got = installCommand(config.Default(), fakeProbe(nil, "yt-dlp", "mpv", "ffmpeg"))
	if got != "" {
		t.Errorf("nothing is missing, got %q", got)
	}
}

func TestPlanInstallForHomebrewNeedsNoSudo(t *testing.T) {
	plan := planInstall([]string{"yt-dlp", "mpv", "ffmpeg"}, lookPathOf("brew"))
	if plan.command != "brew install yt-dlp mpv ffmpeg" {
		t.Errorf("command = %q", plan.command)
	}

	// Homebrew also runs on Linux, where the package manager of the system fits
	// better.
	if plan := planInstall([]string{"mpv"}, lookPathOf("brew", "pacman")); !strings.Contains(plan.command, "pacman") {
		t.Errorf("command = %q", plan.command)
	}
}
