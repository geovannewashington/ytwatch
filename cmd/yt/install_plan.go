package main

import "strings"

// installPlan is how to install missing programs with the package manager of
// the system.
type installPlan struct {
	command string   // one shell command, or "" when there is none
	notes   []string // what the command cannot cover
}

// planInstall turns the names of the missing programs (the names diagnose
// uses) into an installPlan. Only pacman, apt and Homebrew are known: they cover
// the systems ytwatch is used on, and a wrong package name would be worse than
// none. For other systems the plan only lists what to install.
func planInstall(missing []string, lookPath func(string) (string, error)) installPlan {
	if len(missing) == 0 {
		return installPlan{}
	}

	has := func(name string) bool {
		_, err := lookPath(name)

		return err == nil
	}

	switch {
	case has("pacman"):
		return planPacman(missing)
	case has("apt-get"):
		return planApt(missing)
	case has("brew"):
		return installPlan{command: "brew install " + strings.Join(missing, " ")}
	}

	return installPlan{notes: []string{
		"Install with your package manager: " + strings.Join(missing, ", "),
		"(ytwatch knows pacman, apt and Homebrew; see the docs for other systems.)",
	}}
}

// planPacman installs with pacman, where yt-dlp, mpv and ffmpeg have their own
// names.
func planPacman(missing []string) installPlan {
	return installPlan{command: "sudo pacman -S --needed " + strings.Join(missing, " ")}
}

// planApt installs yt-dlp with pipx, because the version in apt is often too
// old for YouTube.
func planApt(missing []string) installPlan {
	var packages []string
	pipx := false

	for _, name := range missing {
		if name == "yt-dlp" {
			pipx = true
			packages = append(packages, "pipx")

			continue
		}

		packages = append(packages, name)
	}

	plan := installPlan{command: "sudo apt install " + strings.Join(packages, " ")}
	if pipx {
		plan.command += " && pipx install yt-dlp"
	}

	return plan
}
