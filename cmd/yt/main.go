package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/later"
	"github.com/geovannewashington/ytwatch/internal/notify"
	"github.com/geovannewashington/ytwatch/internal/player"
	"github.com/geovannewashington/ytwatch/internal/preview"
	"github.com/geovannewashington/ytwatch/internal/resume"
	"github.com/geovannewashington/ytwatch/internal/subs"
	"github.com/geovannewashington/ytwatch/internal/tui"
)

// version is set when a release is built (-ldflags "-X main.version=..."). It
// stays empty for "go install", which records the module version instead; see
// versionString.
var version string

// versionString is the version to show, without a leading "v": the release
// version, else the module version of "go install pkg@v0.1.0", else "dev" for
// a build from a checkout.
func versionString() string {
	if version != "" {
		return version
	}

	if info, ok := debug.ReadBuildInfo(); ok {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return strings.TrimPrefix(v, "v")
		}
	}

	return "dev"
}

func main() {
	args := os.Args[1:]
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		printHelp(versionString())
		return
	}

	if len(args) == 1 && (args[0] == "-v" || args[0] == "--version") {
		fmt.Printf("yt (ytwatch) %s\n", versionString())
		return
	}

	// "yt update" and "yt update --check" only: a search that starts
	// with the word, such as "yt update ubuntu", is still a search.
	if len(args) > 0 && args[0] == "update" && (len(args) == 1 || len(args) == 2 && args[1] == "--check") {
		os.Exit(runUpdate(args[1:], versionString(), os.Stdout, os.Stderr))
	}

	// "yt --captions ID LANG" is run by the controls of mpv.
	if isCaptionsCommand(args) {
		cfg, err := config.Load()
		if err != nil {
			cfg = config.Default()
		}

		os.Exit(runCaptions(args, cfg, os.Stdout, os.Stderr))
	}

	// "yt transcript LINK" prints the text of the video and exits.
	if isTranscriptCommand(args) {
		cfg, err := config.Load()
		if err != nil {
			fmt.Fprintln(os.Stderr, "yt: config error:", err)
			cfg = config.Default()
		}

		os.Exit(runTranscript(args[1:], cfg, os.Stdout, os.Stderr))
	}

	installOnly := len(args) == 2 && args[1] == "--install-command"
	if (len(args) == 1 || installOnly) && (args[0] == "doctor" || args[0] == "--doctor") {
		cfg, err := config.Load()
		if err != nil {
			fmt.Fprintln(os.Stderr, "yt: config error:", err)
			cfg = config.Default()
		}

		// install.sh asks for just the command that installs what is missing.
		if installOnly {
			if command := installCommand(cfg, systemProbe(cfg)); command != "" {
				fmt.Println(command)
			}

			return
		}

		os.Exit(runDoctor(os.Stdout, cfg, systemProbe(cfg)))
	}

	command, err := parseArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		printHelp(versionString())
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "yt:", err)
		os.Exit(2)
	}

	if _, err := exec.LookPath("yt-dlp"); err != nil {
		fmt.Fprintln(os.Stderr, "yt: yt-dlp is required. Install it with your package manager (pacman -S yt-dlp, dnf install yt-dlp, brew install yt-dlp) or pipx install yt-dlp.")
		fmt.Fprintln(os.Stderr, "On Debian and Ubuntu the packaged yt-dlp is often too old for YouTube, so prefer pipx or the release binary.")
		fmt.Fprintln(os.Stderr, "Run 'yt doctor' to check everything ytwatch needs.")
		os.Exit(1)
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "yt: config error:", err)
		os.Exit(1)
	}

	// Pruning reads the whole folder, so it runs in the background. It is here
	// and not in SetConfig so tests do not touch the real cache.
	go preview.Prune(
		time.Duration(cfg.Cache.MaxAgeDays)*24*time.Hour,
		int64(cfg.Cache.MaxSizeMB)<<20,
		time.Now(),
	)

	// The terminal is asked before Bubble Tea starts reading its input.
	detected := preview.WantsKittyQuery(cfg.Preview.Output, os.Getenv) &&
		preview.QueryKitty(os.Stdin, os.Stdout, os.Getenv("TMUX") != "")

	// The program and the kitty images share one locked writer, so an image
	// never lands in the middle of a frame.
	terminal := preview.NewSyncWriter(os.Stdout)

	model := tui.New(command.query)
	model.SetKitty(preview.NewKitty(terminal, os.Getenv("TMUX") != ""), detected)
	model.SetConfig(cfg)
	model.SetLater(later.Path())
	model.SetSubs(subs.Path())
	model.SetNotifier(notify.Send)
	model.SetLaunch(command.launch)

	// mpv may have kept playing after an earlier ytwatch quit, so nobody
	// removed its folder in the temp folder: a day later it is surely over.
	player.SweepStale(24*time.Hour, time.Now())

	// mpv remembers where each video was left, in a folder of ytwatch, and the
	// old positions are deleted when they are older than the history is kept.
	if cfg.History.Resumes() {
		if dir := resume.Dir(); resume.Prepare(dir) == nil {
			resume.Prune(dir, time.Duration(cfg.History.MaxAgeDays)*24*time.Hour, time.Now())
			model.SetResume(dir)
		}
	}
	// The screen is drawn at most fps times a second (60 by default, like Bubble
	// Tea): its timer wakes the program at every frame even when
	// nothing changed, which is most of the CPU an idle ytwatch uses. The
	// collector runs when the heap grew by 30% instead of 100%, which
	// keeps the memory of a search with results about 40% lower, for a tiny
	// amount of CPU.
	debug.SetGCPercent(30)
	fps := cfg.UI.FPS
	if command.launch.FPS > 0 {
		fps = command.launch.FPS
	}
	options := []tea.ProgramOption{tea.WithOutput(terminal), tea.WithAltScreen(), tea.WithReportFocus(), tea.WithFPS(fps)}
	if cfg.UI.Mouse {
		options = append(options, tea.WithMouseCellMotion())
	}
	program := tea.NewProgram(model, options...)
	model.Attach(program.Send)

	// When the terminal is closed, the programs that ytwatch started have to end
	// too, so it quits as usual instead of dying.
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	go func() {
		<-hangup
		program.Quit()
	}()

	if _, err := program.Run(); err != nil {
		model.Close()
		fmt.Fprintln(os.Stderr, "yt:", err)
		os.Exit(1)
	}
	model.Close()
}
