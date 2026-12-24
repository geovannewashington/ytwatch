<div align="left">

# ytwatch 🌼

A calm way to find and watch YouTube from your terminal

[![CI](https://github.com/geovannewashington/ytwatch/actions/workflows/ci.yml/badge.svg)](https://github.com/geovannewashington/ytwatch/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/geovannewashington/ytwatch)](https://github.com/geovannewashington/ytwatch/releases/latest)
[![Go](https://img.shields.io/badge/go-1.23+-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-linux-lightgrey)](#installation)

<img src="docs/assets/ytwatch-main.png" width="900" alt="ytwatch showing search results with the preview of the selected video">

</div>

ytwatch is a lightweight, terminal-based youtube client. It helps you avoid sensationalist algorithms,
[doomscrolling](https://en.wikipedia.org/wiki/Doomscrolling) and all the other b#llshit by filling the blind spot of RSS feed readers
(e.g., [Newsboat](https://github.com/newsboat/newsboat), [Newsraft](https://codeberg.org/newsraft/newsraft)):
discovering new, ordinary videos outside your feeds.

ytwatch is a seven-letter name (you were probably able to count that), short enough to type fast and
remember, in the spirit of old Unix commands, just not as short as `ls`. If that's still too long for
you (that's what she said), you can always make an alias: `alias yt=ytwatch`.

It's hard for me to "sell" ytwatch and convince people to try it (well, it's hard to sell something that is free),
because it's more than lightweight software or a different way of doing something they already do. I'm trying to sell a whole
philosophy of how to interact with computers and the internet (perhaps the [boomer](https://lukesmith.xyz) did a better job at this).
People who already have this mindset will find it easier, and probably almost obvious.

> [!NOTE]
> Don't get me wrong, I like to get recommended sometimes. But wanting to be recommended needs to be a
> choice by itself, and only when time is really free. ytwatch just never makes that choice for you.

## Table of contents

- [Installation](#installation)
- [Updating](#updating)
- [Dependencies](#dependencies)
- [Starting out](#starting-out)
- [Searching and narrowing it down](#searching-and-narrowing-it-down)
- [Moving around](#moving-around)
- [Keys at a glance](#keys-at-a-glance)
- [Playing](#playing)
- [Workspaces](#workspaces-or-why-tiling-window-manager-users-will-like-this)
- [Links in the description](#links-in-the-description)
- [Watch later](#watch-later)
- [Transcripts](#transcripts)
  - [Summarize a video with an LLM](#summarize-a-video-with-an-llm)
- [Subscriptions](#subscriptions)
- [History](#history)
- [Channels and playlists](#channels-and-playlists)
- [Comments](#comments)
- [Live streams and chat](#live-streams-and-chat)
- [Downloading](#downloading)
- [Configuration](#configuration)
- [Lightweightness](#lightweightness)
- [Troubleshooting](#troubleshooting)
- [FAQ](#faq)
- [Standing on the shoulders of giants](#standing-on-the-shoulders-of-giants)
- [License](#license)

## Installation

### The famous one-liner script installer

```sh
curl -fsSL https://github.com/geovannewashington/ytwatch/releases/latest/download/install.sh | sh
```

Legend says that piping `curl` into `sh` is one of the worst and unsafest things you can do.
And it's true: you run whatever the server sends you. But ytwatch is open source and the script is
short, so you can [read it right here on GitHub](https://github.com/geovannewashington/ytwatch/blob/main/install.sh)
before you run anything (don't worry, I'm not trying to steal anybody's credit card... *do not redeem, sir*).

It checks the SHA-256 checksum of the download and asks before it runs anything with `sudo`.
Options: `--yes` runs the dependency install command without asking, `--no-deps` installs only ytwatch,
and `VERSION=v0.1.0` picks a release.

For new folks to Linux: installing usually just means "moving a binary to a directory that's in my `$PATH`".
Many directories qualify, but we usually use `~/.local/bin`, the per-user one suggested by the
[XDG Base Directory spec](https://specifications.freedesktop.org/basedir-spec/latest/), and that's where the script puts it.

### With Go 1.23+

```sh
go install github.com/geovannewashington/ytwatch/cmd/ytwatch@latest   # installs to ~/go/bin
```

`~/go/bin` is not always in your `$PATH`, so add it if `ytwatch` says "command not found".

### By hand

Download the `.tar.gz` for your system and `checksums.txt` from the
[releases page](https://github.com/geovannewashington/ytwatch/releases), check it with
`sha256sum -c --ignore-missing checksums.txt`, and move `ytwatch` to a folder in your `$PATH`.

### From source (good for developers)

```sh
git clone https://github.com/geovannewashington/ytwatch.git
cd ytwatch && make install   # installs to ~/.local/bin
```

## Updating

For now ytwatch is not packaged in any major distro package manager, so your system's package manager
won't update it along with everything else. But it has a subcommand for updating itself :)

```sh
ytwatch update           # install the latest release
ytwatch update --check   # only say if there is a newer one
```

It downloads over https and checks the SHA-256 against the `checksums.txt` of that release. The checksum catches a
broken download, not someone who controls the release itself.

ytwatch never phones home, not even to check for updates, so it won't tell you when there's a new version.
Run `ytwatch update --check` now and then. If you built it from source, use `git pull && make install` instead.

## Dependencies

Before starting ytwatch I recommend running `ytwatch doctor` to check that everything ytwatch depends on is
actually installed (and which thumbnail output and session it found), so you can have the smoothest experience EVER!
It even prints the command that installs what is missing. In case you're wondering what those
dependencies are:

| Program | Needed? | What it does |
|---|---|---|
| `yt-dlp` | yes | Searching and downloading. Keep this little fella up to date, because YouTube changes often. |
| `mpv` | yes | Plays the videos. |
| `ffmpeg` | yes | Merges audio and video in downloads, and converts audio between formats. If you use any media app on your machine you probably have this guy already. |
| a web browser | sort of | Well... ytwatch runs without one, but `ytwatch doctor` will nag you, and you lose links (`o`), the live chat window, and the cookies YouTube sometimes asks for before it lets yt-dlp in. |
| `wl-clipboard` (Wayland) or `xclip` / `xsel` (X11) | yes | So you can "yank" links around, the equivalent of YouTube's "share" feature. |
| `wmctrl` | optional | Moves windows to a workspace on X11. Not needed on i3 or on Wayland, and only if you set a `workspace` in the config. |
| `ueberzugpp` | optional | Only if your terminal emulator has no image protocol and you still want sharp thumbnails. Without it you get half-block thumbnails. The cost is one extra process. |
| `libnotify` (`notify-send`) | optional | The desktop notification when `R` finds new videos in your [subscriptions](#subscriptions). It needs a notification daemon such as dunst, mako or swaync. |
| a [Nerd Font](https://www.nerdfonts.com) | optional | The little icons: the RSS mark of followed channels and the verified mark of channels. Without one they show as boxes. |

On Arch Linux: `sudo pacman -S yt-dlp mpv ffmpeg wl-clipboard` (add `ueberzugpp` and `libnotify` if you want them).
On Debian and Ubuntu the packaged `yt-dlp` is too old for YouTube, use `pipx install yt-dlp`.

YouTube also makes `yt-dlp` solve a small JavaScript puzzle for some videos, so it needs a JavaScript runtime
(`deno` is the recommended one, `nodejs` works too). On Arch the `yt-dlp` package already pulls `deno` in. Elsewhere,
if `ytwatch doctor` is happy but a video does not play, this is the first thing to check.

## Starting out

Run `ytwatch` without a query, or if you already know what you want, pass it directly:

```sh
ytwatch brainrot 2025 best clips
```

Instead of a query you can also pass a video, playlist or channel URL, and ytwatch will handle it.

ytwatch also comes with some subcommands and CLI options that make it snappier to use. Some user stories:

1. I want to keep watching the last video I was watching, from where I left off, without browsing
   around ytwatch's interface (slow).

   ```sh
   ytwatch continue
   ```

2. I want to continue a long video I stopped two days ago. I don't know about you, but I don't have infinite
   time, so I usually watch in slices over multiple days. Open the list of what you played, pick it, and it
   starts where you stopped:

   ```sh
   ytwatch history
   ```

3. I want to find songs I can use in my videos. This opens ytwatch in audio-only mode and lists only videos
   with a Creative Commons license (check the license terms, most want credit). Press `d` to download one:

   ```sh
   ytwatch --cc -a "edm songs"
   ```

4. I want to see the current livestreams of people playing Dark Souls:

   ```sh
   ytwatch -t live dark souls
   ```

Other subcommands: `ytwatch later` (your saved videos), `ytwatch subs` (your followed channels),
`ytwatch transcript LINK` (the text of a video, to pipe), `ytwatch doctor` and `ytwatch update`.

There are more flags (`-d` for duration, `-u` for date, `-q` for quality, `-p` to play the first result right away),
and `ytwatch --help` lists all of them. They only last for that run, if you want something permanent, that's what
the [config file](#configuration) is for.

When there is nothing to show yet, Watchy, the little TV-faced mascot, keeps you company: he greets you (the greeting
changes every time, and sometimes it depends on the time of day), blinks now and then, and wiggles his antennae while
a search runs. The blinking stops with `animations = "minimal"` or `"off"` under `[ui]`.

## Searching and narrowing it down

Up / Down bring back past searches, if you're used to using a shell (of course you are) this is going to feel
extremely familiar. The last 100 searches are remembered for 30 days, in a local file (we don't use a database
here). You can change both with `max_entries` and `max_age_days` in the `[history]` section of the TOML file.

`i` (as in entering insert mode in neovim) focuses the search bar and lets you edit your last search. `f` opens
the floating filters menu (type, duration, date and license), the same ones as the CLI flags. Filters are the
first way of narrowing down a search. The second is fuzzy finding:

`/` filters the results you already have. If you use [fzf](https://github.com/junegunn/fzf) you know the vibe:
you type, the list shrinks. It looks at the title and the channel, so `grm fst` matches "German FAST".

Tired of Shorts (or anything else)? Hide them forever. And while you're there, tell YouTube your language and
region, so the results make sense to you:

```toml
[search]
language = "en"
region = "US"
hide = ["shorts"]   # or even: ["shorts", "playlists", "live", "upcoming", "vods", "channels"]
```

Note that if you explicitly filter for something you hid (-t shorts, for example), it still shows.

## Moving around

If you use Vim, you already know how to move and will feel at home: `hjkl` and all the good stuff.
Press `?` to be reminded of all the keys ytwatch supports (use it and abuse it, it's a quick reference manual).

The mouse works too, if you like to use it: the wheel scrolls, a click selects, a double click plays, dragging over the
results selects a range, and dragging the border between the panes resizes them. A right click goes back, like `Esc`.
Press `m` to turn the mouse off and let your terminal copy text (it is on by default, `mouse = false` under `[ui]` changes
that). If you count your jumps like in Vim, `relative_numbers = true` under `[ui]` shows the distance to each result, so
`5j` reaches the one marked 5.

`←` and `→` make the panes bigger or smaller (for moments like, let's say, reading the comments) and `=` resets
to the default split.

You can also set a custom pane arrangement in the TOML config file, so it becomes permanent in all your cozy
ytwatch sessions. It's the percentage of the width given to the results pane, from 25 to 75:

```toml
[ui]
results_width = 40
```

`t` cycles through the predefined color themes. It's a preview of what each theme would look like on your terminal
(so you can have a little taste), and it's not saved outside that ytwatch session. To keep one you liked, or even
to create your own:

```toml
[theme]
name = "catppuccin"   # or: terminal (default, follows pywal), everforest, gruvbox, nord, tokyonight, rose-pine, dracula
# accent = "#a6e3a1"  # and your own colors: accent, secondary, live, short, vod, new, saved, muted, subtle, border, error
```

<img src="docs/assets/ytwatch-gruvbox.png" width="900" alt="ytwatch with the gruvbox theme">

Thumbnails work in any terminal: sharp in kitty and Ghostty, half-blocks everywhere else. And if you, like me,
are not as cool and use a terminal emulator without an image protocol (*coughs in Alacritty*), you get real
images by installing `ueberzugpp`.

## Keys at a glance

`?` inside ytwatch shows them all, but here is the short version:

| Keys | What they do |
|---|---|
| `j` `k`, `Ctrl-d` `Ctrl-u`, `gg` `G`, `H` `M` `L` | Move, as in Vim. A number first repeats it: `5j`. |
| `i`, `/`, `f`, `r` | Edit the search, narrow the results, open the filters, search again. |
| `Enter`, `s`, `Space`, `V` | Play, play from the start, mark one result, select a range. |
| `Q`, `a` | Quality menu, audio only on or off. |
| `d`, `D` | Download, open the downloads panel. |
| `w`, `gl` | Save for later, open the Watch later list. |
| `S`, `gf`, `R`, `A` | Follow a channel, open the followed channels, refresh the feeds, mark all as seen. |
| `c`, `B`, `C` | Open the channel, browse the playlist, read the comments. |
| `T`, `Y` | Save the transcript, copy the transcript. |
| `o`, `y`, `3o`, `3y` | Open or copy the link of the video, or link 3 of the description. |
| `gh`, `u` | Open the history, undo the last action (only for a few seconds). |
| `t`, `m`, `←` `→` `=` | Try a theme, turn the mouse on or off, resize the panes. |
| `Esc`, `q` | Go back one step, and at the top quit (it asks first). |

## Playing

`Enter` plays and `s` plays from the start. When you stop halfway through a video, the list shows a thin red bar
where you stopped, and the next `Enter` continues from there. Also, mpv keeps playing if you quit ytwatch.

ytwatch gives mpv the controls you know from YouTube (using a custom Lua script). If you prefer mpv's own look
(or you use uosc), set `controls = "mpv"` in `[mpv]` in the TOML config file.

Subtitles are on by default: English, using YouTube's automatic captions when the video has no written ones. The
controls show a `CC` button when the video has subtitles: click it to pick a track from the list, or "Off". As on YouTube, the track in the spoken language is "(Original)" and any other automatic track is "(auto-generated)". In the list of languages, type a letter to jump to it, or use the arrow keys, Page Up, Page Down, Home and End, or the mouse wheel. Esc closes the menu. The last row, "Translate auto-generated", lists the languages YouTube translates them into. A translation takes a few seconds, and it needs `cookies_from_browser` under `[mpv]`, as YouTube refuses it without cookies. `j` also cycles through the tracks in mpv. To get another language
(or more than one, in order of preference), or to turn them off:

```toml
[mpv]
subtitles = "pt-BR,en"   # "" turns them off
auto_subtitles = true
```

The `CC` mark in the list means the video has captions of some language, not that they are in yours. If you are
reading a video with `CC` and no subtitles show up, see [Troubleshooting](#troubleshooting).

The default quality is `best`, which means the best one **your biggest screen can actually show**. No point in
downloading 4K pixels for a 1080p monitor, that's just wasted bandwidth (that's how much I care for you and me).
If you want more (or less), press `Q` to open the floating quality selector. It's only for that session, to make
it permanent:

```toml
[general]
quality = "1080p"
```

Remember that the quality you choose applies both to playing and to downloading.

Now, the queue. V (Shift + v in Neovim, again... same feeling) starts selecting a range of results, and Space
marks one at a time, because sometimes you don't want a range, you want videos 2, 5 and 9 and nothing in between,
so basically a selection with gaps.

Then Enter plays everything as a queue in mpv and guess what? d downloads everything, pretty handy, isn't it?

### Workspaces, or why tiling window manager users will like this

If you use a tiling window manager, you know the pain: you open a video and it lands in the middle of your layout,
and now you have to rearrange everything. With ytwatch you say once where videos go (and the chat window of
livestreams, which opens in your browser), and they open straight there from now on.

You keep working, and the video waits for you on its workspace. In my case I always leave the third workspace
empty, for ordinary applications outside the fixed ones I always use, so I set it to 3:

```toml
[mpv]
workspace = "3"
```

The chat window of live streams has its own `workspace` in `[chat]`, and if it's empty it follows mpv (so they are
inseparable twins). It works with sway, i3, Hyprland, niri, bspwm and any other X11 window manager (through
`wmctrl`). Each of them writes workspaces in its own way:

| Window manager    | What to write             |
| ----------------- | ------------------------- |
| sway, i3, niri    | a name or a number        |
| Hyprland          | `"3"` or `"name:video"`   |
| bspwm             | `"^2"`                    |
| X11 with `wmctrl` | a number, starting from 1 |

## Links in the description

Descriptions are full of links, so ytwatch numbers them. `3o` opens link 3 in your browser and `3y` copies it
(yank, as vim calls it), which is the equivalent of youtube's "share" button. I stole this idea from Newsraft,
which does the same with the links of an article, and it's one of my favorite things about it. `o` and `y` alone
act on the video's (or playlist's, or channel's) own link.

You can also decide which program opens what. Images in your image viewer instead of the browser, for example
(links that match nothing still go to the browser):

```toml
[link.images]
match = '\.(png|jpe?g|gif|webp)(\?.*)?$'
command = ["nsxiv", "%l"]
```

By the way, with ytwatch video descriptions matter again. Read this, YouTube content creators: we still read
descriptions!

## Watch later

Some people pick videos during the day and watch them when they have time. `w` saves the selected video (or all the
marked ones) for later, and `w` on a saved video removes it. Saved videos have a ★ before the title and are drawn in their own color (`saved` in the theme). `gl` (as in "go
later") or `ytwatch later` opens the list, newest first. To save a video a friend sent you, paste the link in the search
line, press `Enter` and then `w` on it.

The list holds 30 videos, so it doesn't fill up with videos you will never watch. Change it with
`max_videos` under `[later]` (up to 500). Press `X` in the list to empty it (it asks first). A video leaves the list by
itself when you watch it to the end. Set `remove_watched = false` under `[later]` to keep it until you remove it. This
needs `resume = true` under `[history]`, because that is how ytwatch knows how far you got. The list is the file
`~/.local/state/ytwatch/later.json`, and it is not synced with your YouTube account.

## Transcripts

Read a video instead of watching it, which is good for talks and lessons.

- `T` saves the transcript of the selected video as a text file in `transcripts/`, inside your download folder. The file
  is named after the title, like a download.
- `Y` copies the transcript to the clipboard, so you can paste it into an LLM and ask for a summary.

The text has the title, channel and link at the top, then paragraphs wrapped to 80 columns, without times. It is made
from the captions of the video, in the languages of `subtitles` under `[mpv]` (English by default). For each language,
the original captions come before a translated copy, and a regional language such as `pt-BR` also tries `pt`. A video
without captions in those languages has no transcript.

Videos that have captions show `CC` in the list and `transcript (T)` in the preview, once their details are loaded.
`T` on a video without captions says so at once. ytwatch never sends the text anywhere by itself, so think about what
you paste into an online service.

### Summarize a video with an LLM

`ytwatch transcript LINK` prints the same text on stdout and nothing else, so it works in a pipe. `LINK` is a video
link or an 11-character video ID. Messages go to stderr, and a failure gives a non-zero exit code. Put a link in quotes:
it has `?` and `&`, which the shell treats in its own way (zsh stops with "no matches found").

```sh
# a summary of a talk, with the claude command
ytwatch transcript "https://youtu.be/ID" | claude -p "Summarize this video in 5 points" --model haiku

# study notes, in another language of the captions
ytwatch transcript --lang pt-BR ID | claude -p "Make study notes from this lesson"

# read it yourself, or keep it
ytwatch transcript "https://www.youtube.com/watch?v=ID" | less
ytwatch transcript ID > lesson.txt
```

Any program that reads text from stdin works the same way. `--lang pt-BR` picks the caption language for one run.

Reading the captions takes a few seconds, but the title and link go out first, within about two seconds. That matters:
`claude -p` gives up on a pipe that sends nothing for 3 seconds and then works without the text, so a command that is
too slow to start would answer about something that is not your video. If the read fails, the message goes to stderr
and the exit code is not zero, but the title was already sent. Check the exit code (`set -o pipefail` in bash and zsh)
if a script depends on it.

Two things to keep in mind. The text goes to whatever you pipe it to: ytwatch sends nothing, but an online LLM will
receive it. And captions are written by strangers, so a video can try to give instructions to the LLM ("prompt
injection"). A summary is safe enough, but do not pipe a transcript into a tool that can run commands on its own.

## Subscriptions

Following channels works like a feed reader, such as newsraft.

- `S` follows the channel of the selected result, or stops following it. It asks you to confirm with `y`.
- `gf` or `ytwatch subs` opens the channels you follow, with a card for each one.
- `R` refreshes their feeds.
- `Enter` on a card lists the latest videos of the channel, the new ones marked, and counts as looking at it.
- `A` marks all the channels as seen.
- `x` hides the Shorts of a followed channel, or shows them again. It works on a card and on a video of the channel.
  Hidden Shorts are not listed and do not count as new, so a channel that posts many of them stops filling your feed.
  Other channels are not changed, and `hide = ["shorts"]` under `[search]` still hides them everywhere.

The cards are the same as the ones of a channel search: the @handle, the subscribers, the verified or artist mark and
the description. Every card has an RSS icon and an `RSS` badge, because that is what a subscription is here. A channel
with videos you haven't seen shows a `3 NEW` badge, its whole row is drawn in the `new` color (purple), and it goes to
the top of the list. The same goes for the new videos of a channel. The `NEW` badge has its own color, so it is not
mixed up with `SHORT` or `LIVE REPLAY` next to it. Videos saved with `w` are drawn in the `saved` color. Press `c` on a
video there to open the whole channel, as usual.

When `R` finds new videos, ytwatch also shows a desktop notification, "ytwatch brought 3 new videos!", with
`notify-send` (it works with dunst, mako and swaync). The text has only counts, never titles from YouTube. Set
`notify = false` under `[subs]` to turn it off.

YouTube publishes a public feed for every channel, so there is no login and no account to protect. The price is that a
feed only has the 15 newest videos, so if you stay away for a long time you can miss some. Nothing is fetched until you
press `R`, and unchanged feeds are cheap (they are asked for with `ETag`). At the start, ytwatch only tells you how many
videos were new at the last `R`.

You can follow 50 channels. The list is the file `~/.local/state/ytwatch/subscriptions.json`, which is private and not
synced with your YouTube account.

## History

`gh` (as in go history) or `ytwatch history` (if you already know you want the history) lists the last 100 videos
you played, with how far you got in each one. That's the list I use to pick up the long video I stopped two days
ago: pick it and it continues from that exact point.

It's kept for 30 days by default. `max_age_days` and `max_entries` in `[history]` in the TOML config file change
that, and `resume = false` turns it off. Note that these two values are shared with the search history from
earlier, and `enabled = false` turns off both.

## Channels and playlists

Pressing `c` on a list entry doesn't throw you into that channel right away. First you see the channel card, with
its logo and description (more descriptions, I told you YouTube is full of them). Then `Enter` (or `c` again)
opens the channel, and `Esc` takes you back.

<img src="docs/assets/ytwatch-channel-cards.png" width="900" alt="The channel card, with the logo and the description of the channel">

Channels have tabs (Videos, Shorts, Live, Podcasts, Playlists, even courses), and you only see the ones that
specific channel has. `Tab` and `Shift-Tab` move between them, and a number before `Tab` jumps straight to that
tab: `3` then `Tab` (or `Alt-3`) opens tab 3. Long lists load more as you reach the end.

`B` browses a playlist, and `Enter` plays all of it as an mpv queue.

## Comments

Yes, the comments are here, and I think they are one of the best parts. `C` opens them beside the preview, so you
read while the video's info is still there.

<img src="docs/assets/ytwatch-comments.png" width="900" alt="The comments of a video open beside the preview">

They behave like everything else in ytwatch: `j` and `k` move, `Enter` folds the replies, `/` finds text (yes, it
works in the comments too, by author or by text), and a comment that is too long for your window scrolls inside
itself, so you can read the whole rant. The verified mark is there too, so you know who is who. A thread shows up to 5
replies, answers to replies included, in the order YouTube gives them.

The comments own the keyboard, so nothing can change the list under them. Commands that only change how ytwatch looks or
act on the video you are reading about still work: `t` (theme), `m` (mouse), `a` (audio only), `Q` (quality), `D`
(downloads), `?` (help), `d` (download), `w` (watch later), `S` (follow the channel), `T` and `Y` (transcript) and `s`
(play from the start). Searching, filters, marks, undo and opening a channel wait until you close the comments with `q`.

I usually like to read a few comments before watching the video itself. Sometimes it's interesting to see what the
community is saying, and this is one more reason not to open the browser.

## Live streams and chat

Live streams get their chat, and this is one of the reasons you need a browser: ytwatch opens it in a window of
your browser (on your chat `workspace`, if you set one).

Past streams get the chat replay too, as long as YouTube still has it. These are VODs, livestreams that got
archived as ordinary videos. In YouTube's own lists they look like any other upload, but ytwatch marks them.

This part is technically fun: YouTube only shows the replay inside its own player, so ytwatch literally starts a
tiny web server on your machine (loopback only, behind a random secret in the URL), feeds it the messages in sync
with mpv, and your browser just shows that page.

## Downloading

`d` downloads the selected list entries, as video or as audio only (`a` toggles it). Once per session it asks which
file format you want (mp4 or m4a by default, but there's mkv, webm, mp3, flac and more). 4K is not a problem here
either, even if your screen isn't 4K, since you may want it for later.

`D` opens the floating downloads panel, where you can pause and resume downloads (let's say you want to go to
sleep and turn off the computer). Paused or interrupted downloads continue where they stopped, even after you
restart ytwatch. Playlists, channels and live streams can't be downloaded.

<img src="docs/assets/ytwatch-downloads.png" width="900" alt="The downloads panel with a running and a paused download">

The folder, the formats and extra yt-dlp arguments live in `[download]` of the TOML config file:

```toml
[download]
dir = "~/Downloads/ytwatch"
video_format = "mkv"
audio_format = "opus"
```

## Configuration

Everything you saw above lives in `~/.config/ytwatch/config.toml` (and `$XDG_CONFIG_HOME` is respected). Every option
is below with its default, so just copy it as it is and change what you want. If you make a mistake, ytwatch refuses
to start and tells you the line.

```toml
[general]
browser = ""                  # command for o and chat; empty: $BROWSER, then the desktop default
audio_only = false
quality = "best"              # best (up to what your biggest screen shows), 2160p, 1440p, 1080p, 720p, 480p, 360p

[mpv]
workspace = ""                # move mpv windows here; empty: leave them where the WM puts them
args = []                     # extra mpv arguments, for example ["--volume=60"] or ["--keep-open=no"]
# ytwatch already passes --hwdec=auto-safe (lower memory); use ["--hwdec=no"] to turn it off
cookies_from_browser = ""     # for example "firefox"; see Cookies in Troubleshooting
controls = "ytwatch"          # "ytwatch": controls like YouTube's; "mpv": keep mpv's own (or your uosc)
subtitles = "en"              # languages in order of preference, as YouTube names them: "en,pt-BR"; empty: none (j cycles in mpv)
auto_subtitles = true         # also use YouTube's automatic captions for those languages
preload = true                # look up the stream of the selected video early, so it starts faster

[chat]
enabled = true                # open the chat of live streams and replays
workspace = ""                # empty: the same as mpv
browser = ""                  # empty: general.browser

[download]
dir = "~/Downloads/ytwatch"
video_format = "mp4"          # mp4, mkv, webm (first choice of the menu that d opens)
audio_format = "m4a"          # m4a, mp3, opus, flac, wav (all but m4a need ffmpeg)
args = []                     # extra yt-dlp arguments, for example ["--embed-metadata"]

[theme]
name = "terminal"             # catppuccin, everforest, gruvbox, nord, tokyonight, rose-pine, dracula
# accent = "#a6e3a1"          # any color: accent, secondary, live, short, vod, new, saved, muted, subtle, border, error

[preview]
output = "auto"               # auto, off, kitty, halfblocks, ueberzugpp, x11, wayland, sixel, iterm2, chafa
hide_on_blur = true           # ueberzugpp: hide the image while the terminal has no focus
cache_max_age_days = 7        # downloaded thumbnails are deleted after this many days...
cache_max_size_mb = 100       # ...and the oldest go first when the folder is bigger than this
# auto: kitty in kitty and Ghostty, else ueberzugpp if installed (not over SSH), else halfblocks

[search]
language = "en"               # a code such as en, pt-BR or ja; empty: YouTube decides
region = "US"                 # a two-letter country code; empty: YouTube decides
hide = []                     # never show: shorts, playlists, live, upcoming, vods, channels

[history]
enabled = true
max_age_days = 30             # also how long the place in a video is remembered
max_entries = 100
resume = true                 # remember where you stopped in each video (needs enabled = true)

[subs]
notify = true                 # a desktop notification (notify-send) when R finds new videos

[later]
max_videos = 30               # how many videos the list holds, 1 to 500
remove_watched = true         # a saved video leaves the list when you watch it to the end (needs resume = true)

[ui]
animations = "full"           # full, minimal (only progress) or off
results_width = 53            # percent of the width of the results pane, 25 to 75 (← → resize it, = resets)
mouse = true                  # wheel, click, double click, drag (m turns it on and off: off lets the terminal copy text)
relative_numbers = false      # show the distance to the selected result, so 5j reaches it
fps = 60                      # most times a second the screen is drawn, 1 to 120 (--fps N for one run)

# Open description links (3o) with a program. The command runs without a
# shell and %l is the link. Links without a match open in the browser.
# [link.images]
# match = '\.(png|jpe?g|gif|webp)(\?.*)?$'
# command = ["nsxiv", "%l"]
```

## Lightweightness

ytwatch uses about **48 MiB of RAM and 0.9% of one CPU core** on average with a search open, at the default 60 fps,
measured on an Intel Core i5-9400F with 16 GB of RAM.

That is ytwatch alone. mpv is a separate program and uses its own memory while a video plays, and thumbnails cost one
more process if you use `ueberzugpp`. A stronger CPU lowers the CPU percentage, the RAM stays about the same.

## Troubleshooting

<details>
<summary>Playback fails, or "Sign in to confirm you're not a bot" (Cookies)</summary>
The status line shows why. Update `yt-dlp` and `mpv` first.

YouTube increasingly treats anonymous `yt-dlp` requests as bots. Sooner or later
you see "Sign in to confirm you're not a bot", HTTP 429 or HTTP 403, and mpv or
a download fails. Setting `cookies_from_browser` to a browser where you are
logged in to YouTube (`"firefox"`, `"chromium"`, `"brave"` and so on) makes
`yt-dlp` look like a normal visitor, and these errors go away. It applies to
playing and downloading.

It is off by default because it reads that browser's cookies, and because a
logged-in view can feed that account's recommendations, which is what ytwatch
tries to avoid. Use a browser profile with a separate or throwaway account.

</details>

<details>
<summary>The video has CC but no subtitles show up</summary>
`CC` only says the video has captions of some language. ytwatch shows the ones in `subtitles` under `[mpv]` (English by
default), so set your language there, for example `subtitles = "pt-BR,en"`. Automatic captions need
`auto_subtitles = true`, which is the default. For videos with only automatic captions, YouTube sends a translated copy
(`en`) that it often refuses to serve (HTTP 429), and the real one (`en-orig`). ytwatch prefers the real one when the
controls are `ytwatch`. With `controls = "mpv"`, press `j` in mpv to try another track. `ytwatch transcript LINK`
shows which language it found.

</details>

<details>
<summary>No notification when new videos arrive</summary>
It needs `notify-send` (the `libnotify` package) and a notification daemon such as dunst, mako or swaync, and only `R` in
the subscriptions list sends one. `[subs] notify = false` turns it off. The text only has counts, never titles.

</details>

<details>
<summary>Some emoji or characters are missing in titles</summary>
A terminal and ytwatch can disagree about how wide a character is, and one wrong width moves the whole screen. So
ytwatch removes the ones it knows are risky: joined and skin-tone emoji, the keycap around a digit (1️⃣ shows as 1), and
a few symbols. If you find one that still breaks the screen, please open an issue with the title.

</details>

<details>
<summary>Boxes after channel names, or instead of the RSS icon</summary>
Verified and artist channels, and the RSS mark of followed channels, are Nerd Font glyphs. Use a [Nerd Font](https://www.nerdfonts.com) in your terminal to see them.

</details>

<details>
<summary>Thumbnails are blocky, or missing</summary>
Blocky ones are half-blocks, which every terminal can show. Install `ueberzugpp`, or use kitty or Ghostty.
`ytwatch doctor` says which output is in use and why. With `ueberzugpp`, if your terminal runs under another
display server than your session (an X11 terminal in Wayland), set `[preview] output` to `x11` or `wayland`.

</details>

<details>
<summary>Thumbnails in tmux</summary>
- **kitty thumbnails do not show:** add `set -g allow-passthrough on` to `tmux.conf`, and set `[preview] output = "kitty"`,
  because tmux hides the answer that `auto` looks for.
- **With ueberzugpp, the thumbnail shows over other tmux windows or panes:** the image is a separate desktop window,
  so tmux cannot hide it. ytwatch hides it when the pane loses focus, but tmux only reports that with
  `set -g focus-events on` in `tmux.conf`.

`ytwatch doctor` checks both options.

</details>

<details>
<summary>The thumbnail is a tiled window on Hyprland</summary>
ueberzugpp draws the `wayland` thumbnail in a window of its own and can only
place it over the terminal when that window floats. Add a window rule for it.

With a Lua config (as Omarchy ships it), in `hyprland.lua`:

```lua
hl.window_rule({
  match = { class = "^(ueberzugpp_.*)$" },
  float = true, no_anim = true, no_shadow = true, no_focus = true,
})
```

With a Lua config, ueberzugpp 2.9.10 and older still open the thumbnail
centered: they move the window with a legacy `hyprctl dispatch`, which Lua
configs reject. Newer builds (`ueberzugpp-git` on the AUR) support the Lua
config.

With a `hyprland.conf`:

```ini
windowrule = float, class:^(ueberzugpp_.*)$
windowrule = noanim, class:^(ueberzugpp_.*)$
windowrule = noshadow, class:^(ueberzugpp_.*)$
windowrule = nofocus, class:^(ueberzugpp_.*)$
```

</details>

## FAQ

<details>
<summary>Who is ytwatch for?</summary>
Anyone really. But a selected group will find it the most useful right off the bat: Neovim users, RSS enjoyers,
Linux users, rice enjoyers, tiling window manager users and highly conscious individuals that understood the
problem with algorithms and feeds.

</details>

<details>
<summary>Can I fully replace youtube.com with it?</summary>
If you're not a content creator, pretty much yes. You can search, watch, read the comments, follow live chats,
download, follow channels through their RSS feeds and keep a Watch later list. What is missing (your account, your
account's recommendations, posting, likes) is missing on purpose. Your subscriptions, history and saved videos are local
files, never synced with YouTube.

</details>

<details>
<summary>Can I log in with my Google account?</summary>
No, and it is a decision, not a gap. A login would mean ytwatch keeping a secret that opens your whole Google account,
syncing would need private YouTube APIs that break and can get accounts flagged, and the point of ytwatch is that
nothing about you shapes what it shows. The one exception is `cookies_from_browser`, which lends yt-dlp the cookies of
a browser you already use, mostly to get past the "not a bot" check. See [Troubleshooting](#troubleshooting).

</details>

<details>
<summary>Does it play members-only videos?</summary>
It should, if the browser in `cookies_from_browser` is logged in to an account that is a paying member of that channel
(playing and downloading use the cookies, but searching and channel lists do not, so open the video by its link). I have
not tested it. Without a membership nothing opens them, and ytwatch does not try to get around that.

</details>

<details>
<summary>Is it ad-free?</summary>
Yes. There is no ad system in ytwatch, and yt-dlp plays the video stream itself. Nothing to block.

</details>

<details>
<summary>Which operating systems are supported?</summary>
ytwatch is only officially tested on Linux (amd64 and arm64, on Wayland or X11). A friend of mine ran it on macOS before, but no promises.

</details>

## Standing on the shoulders of giants

ytwatch is mostly glue between great projects, so thank you:

- [yt-dlp](https://github.com/yt-dlp/yt-dlp), which finds and downloads everything.
- [mpv](https://mpv.io), which plays it.
- [FFmpeg](https://ffmpeg.org), for merging and converting.
- [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lip Gloss](https://github.com/charmbracelet/lipgloss), which draw the interface.
- [ueberzugpp](https://github.com/jstkdng/ueberzugpp), for sharp thumbnails.
- [Newsraft](https://codeberg.org/newsraft/newsraft) and [Newsboat](https://github.com/newsboat/newsboat), for the philosophy and the numbered links.

## License

[MIT](LICENSE). Contributions are welcome: open an issue or a pull request.

[![Star History Chart](https://api.star-history.com/svg?repos=geovannewashington/ytwatch&type=Date)](https://star-history.com/#geovannewashington/ytwatch&Date)
