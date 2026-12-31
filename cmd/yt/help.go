package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/geovannewashington/ytwatch/internal/config"
	"github.com/geovannewashington/ytwatch/internal/theme"
)

// helpStyles color the help page with the same roles as the interface, so
// the page follows the theme in config.toml. On a terminal without colors, or
// when the output is piped or NO_COLOR is set, the renderer leaves the text
// plain.
type helpStyles struct {
	title   lipgloss.Style // the program name
	heading lipgloss.Style // USAGE, EXAMPLES, ...
	name    lipgloss.Style // commands and program names
	text    lipgloss.Style // what they do
}

func newHelpStyles(r *lipgloss.Renderer, t theme.Theme) helpStyles {
	color := func(role string) lipgloss.Color { return lipgloss.Color(t.Color(role)) }

	return helpStyles{
		title:   r.NewStyle().Bold(true).Foreground(color("accent")),
		heading: r.NewStyle().Bold(true).Foreground(color("accent")),
		name:    r.NewStyle().Foreground(color("secondary")),
		text:    r.NewStyle().Foreground(color("muted")),
	}
}

// helpRow is a name and what it is for.
type helpRow struct{ name, text string }

// helpSection is a heading with rows under it. A row without a name is a plain
// line of text.
type helpSection struct {
	heading string
	rows    []helpRow
}

// requirements are the programs ytwatch cannot do without: yt-dlp to find
// videos, mpv to play them and ffmpeg to merge what is downloaded.
var requirements = []helpRow{
	{"yt-dlp", "finds the videos and downloads them"},
	{"mpv", "plays them"},
	{"ffmpeg", "merges video and audio, converts audio"},
}

// optional are the programs that each add one thing. ytwatch runs without them.
var optional = []helpRow{
	{"a web browser", "opens links and the live chat"},
	{"wl-clipboard", "copies links on Wayland (X11: xclip or xsel)"},
	{"ueberzugpp", "sharper thumbnails outside kitty and Ghostty"},
	{"libnotify", "tells you when R finds new videos"},
	{"wmctrl", "moves windows to a workspace on X11 (not needed on i3)"},
}

// usageText is the help page: yt --help.
func usageText(version string, r *lipgloss.Renderer, t theme.Theme) string {
	s := newHelpStyles(r, t)

	sections := []helpSection{
		{"USAGE", []helpRow{
			{"yt [OPTIONS] [QUERY|LINK]", ""},
			{"yt COMMAND [OPTIONS]", ""},
			{"", "Without a query it opens with the search line active. A link to a video,"},
			{"", "playlist or channel opens that page."},
		}},
		{"COMMANDS", []helpRow{
			{"history", "open the list of what you played"},
			{"later", "open the videos you saved to watch later (w saves one)"},
			{"subs", "open the channels you follow (S follows one)"},
			{"transcript LINK", "print the captions of a video as text (--lang CODE)"},
			{"continue", "play the last video you played, where you left it"},
			{"doctor", "check the programs and the session ytwatch uses"},
			{"update [--check]", "install the latest release, or only look for it"},
			{"help", "show this page"},
		}},
		{"OPTIONS", []helpRow{
			{"[-t|--type TYPE]", "videos, shorts, live, playlists or channels"},
			{"[-d|--duration LENGTH]", "short (<4 min), medium (4-20 min) or long (>20 min)"},
			{"[-u|--date WHEN]", "today, week, month or year"},
			{"[--cc]", "only Creative Commons videos"},
			{"[-q|--quality LEVEL]", "best, 2160p, 1440p, 1080p, 720p, 480p or 360p"},
			{"[-a|--audio]", "audio only, with no window (p: mpv keys)"},
			{"[--fps N]", "draw the screen at most N times a second (1 to 120)"},
			{"[-p|--play]", "play the first result when the search is done"},
			{"[--]", "end the options, for a query that starts with -"},
			{"[-h|--help]", "show this page"},
			{"[-v|--version]", "print the version"},
			{"", "Options only last for that run. Defaults are in the config file."},
		}},
		{"EXAMPLES", []helpRow{
			{"yt Go interfaces", "search"},
			{"yt -t channels xqc", "find channels"},
			{"yt -t live -d long speedrun", "long live streams"},
			{"yt -p -q 720p lofi radio", "play the first result in 720p"},
			{"yt https://youtu.be/ID", "open a link"},
			{"yt continue", "keep watching"},
		}},
		{"KEYS", []helpRow{
			{"i", "search (edits the last one, Ctrl+U clears it)"},
			{"/", "find in the results or the comments (Esc clears)"},
			{"f", "search filters: type, duration, date, license"},
			{"Enter", "play (on a channel: open it)"},
			{"d  D", "download (pick the format) / downloads panel"},
			{"← → =", "resize the panes / reset the size"},
			{"C", "read the comments"},
			{"p", "use the keys of mpv on the audio, Esc goes back"},
			{"T  Y", "save / copy the transcript (to read it or give it to an LLM)"},
			{"gh  gl  gf", "history / watch later (w saves) / followed channels (S follows)"},
			{"?", "all the keys"},
		}},
		{"REQUIRES", requirements},
		{"OPTIONAL", optional},
		{"CONFIG", []helpRow{
			{"~/.config/ytwatch/config.toml", ""},
			{"", "theme, workspaces, mpv args, downloads, link handlers, thumbnails"},
		}},
	}

	var b strings.Builder

	b.WriteString(s.title.Render("yt (ytwatch) "+version) + s.text.Render(" 🌼 a calm way to find and watch YouTube from your terminal") + "\n")

	for _, section := range sections {
		b.WriteString("\n" + s.heading.Render(section.heading) + "\n")

		width := 0
		for _, row := range section.rows {
			width = max(width, len(row.name))
		}

		for _, row := range section.rows {
			if row.name == "" {
				b.WriteString("  " + s.text.Render(row.text) + "\n")
				continue
			}

			// Pad only when something follows, so lines have no trailing spaces.
			if row.text == "" {
				b.WriteString("  " + s.name.Render(row.name) + "\n")
				continue
			}

			b.WriteString("  " + s.name.Render(fmt.Sprintf("%-*s", width, row.name)))
			b.WriteString("  " + s.text.Render(row.text) + "\n")
		}
	}

	b.WriteString("\n" + s.text.Render("Run ") + s.name.Render("yt doctor") +
		s.text.Render(" to see which programs are installed.") + "\n")
	b.WriteString(s.text.Render("Inside ytwatch, press ") + s.name.Render("?") +
		s.text.Render(" for the keyboard help."))

	return b.String()
}

// printHelp prints the help page in the colors of the configured theme.
func printHelp(version string) {
	cfg, err := config.Load()
	if err != nil {
		cfg = config.Default()
	}

	t, err := theme.Resolve(cfg.Theme.Name, cfg.Theme.Colors)
	if err != nil {
		t, _ = theme.Lookup(theme.Default)
	}

	fmt.Println(usageText(version, lipgloss.DefaultRenderer(), t))
}
