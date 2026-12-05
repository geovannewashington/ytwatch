<div align="center">

<img src="docs/assets/wordmark.svg" width="380" alt="ytwatch">

A terminal YouTube search that opens videos in mpv, and leaves the feed out 🌊

[![CI](https://github.com/geovannewashington/ytwatch/actions/workflows/ci.yml/badge.svg)](https://github.com/geovannewashington/ytwatch/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/geovannewashington/ytwatch)](https://github.com/geovannewashington/ytwatch/releases/latest)
[![Go](https://img.shields.io/badge/go-1.23+-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-linux-lightgrey)](#install)

https://github.com/user-attachments/assets/f9ed9f1b-6697-43c1-9a8e-53046f06a808

</div>

## Why

Even logged out, youtube.com gives you a home feed, suggestions, autoplay and
Shorts. ytwatch has none of that: you search for what you want, watch it, and
leave. Accounts, comments and likes are left out. Want the comments? `o`
opens the video in your browser.

It is also light. [yt-dlp](https://github.com/yt-dlp/yt-dlp) searches,
[mpv](https://mpv.io) plays, and no browser window stays open while you watch.
A browser is still needed for the chat, for links, and for the cookies that
YouTube soon asks for (see [Cookies](docs/troubleshooting.md#cookies)). On a
tiling window manager the video opens on a workspace you choose, away from
your work.

ytwatch does not manage subscriptions: an RSS reader such as
[Newsraft](https://codeberg.org/newsraft/newsraft) does that well. ytwatch is
for finding new, ordinary content on purpose.

## Features

- **One search for everything:** videos, Shorts, live streams and playlists,
  with filters. Paste a YouTube link to open it directly.
- **Channels:** find one with the Channels filter, or press `c` on a video to
  open its channel. It has tabs for Videos, Shorts, Live, Podcasts and
  Playlists (courses too), and only the tabs it has are shown. A pasted channel
  link opens it too. Long lists load more as you reach the end.
- **Thumbnails** in any terminal: sharp in kitty and Ghostty, half-blocks
  elsewhere, real images with the optional `ueberzugpp`.
- **Live chat**, also the chat replay of past streams, with pictures, badges,
  emoji and Super Chats.
- **Player controls like YouTube's:** red progress bar, "most replayed" graph,
  hover thumbnails, speed, volume and subtitles (`[mpv] subtitles = "en"`).
- **Pick up where you left off:** a thin red bar in the list, and the video
  starts from there. `s` plays it from the start.
- **Links in the description:** `3o` opens link 3, `1y` copies link 1. The idea
  comes from [Newsraft](https://codeberg.org/newsraft/newsraft).
- **Queue and download:** select several results with `V`, then play or
  download them, as video or audio only. Pick the file type (mp4 by default),
  and pause a download: it continues after you restart ytwatch.
- **Made for Vim users, and rice-friendly:** `hjkl`, counts like `5j`, 8 color
  themes (`terminal` by default, which follows pywal) and 7 others.

## Install

```sh
curl -fsSL https://github.com/geovannewashington/ytwatch/releases/latest/download/install.sh | sh
```

It checks the SHA-256 checksum of the download and asks before it installs
anything else. To update later, run `ytwatch update` (`--check` only looks).
Other ways (Go, by hand, from source)
and the other programs are in [docs/install.md](docs/install.md).

ytwatch needs `yt-dlp`, `mpv`, `ffmpeg` and a browser. Run `ytwatch doctor` to
check them: it prints the command that installs what is missing.

## Usage

```sh
ytwatch                  # opens with the search line active
ytwatch "Go interfaces"  # opens with a search
ytwatch -t channels xqc  # with filters: videos, shorts, live, playlists, channels
ytwatch -p -q 720p lofi  # plays the first result right away, in 720p
ytwatch history          # opens the list of what you played
ytwatch continue         # plays the last video you played, where you left it
```

Options: `[-t|--type]` (`videos`, `shorts`, `live`, `playlists`, `channels`),
`[-d|--duration]` (`short`, `medium`, `long`), `[-u|--date]` (`today`, `week`,
`month`, `year`), `[--cc]` Creative Commons, `[-q|--quality]`, `[-a|--audio]`
audio only, `[-p|--play]` play the first result. `ytwatch --help` lists them. Use `--` before
a search that starts with a hyphen.

| Key | Action |
|---|---|
| `i` | Search (it edits the last one; `r` repeats it, `f` sets search filters) |
| `/` | Find in the results you have, or in the comments (`Esc` clears) |
| `j` `k` `h` `l` | Move / switch between results and preview |
| `←` `→` `=` | Resize the panes / reset the size |
| `Enter` `s` | Play / play from the start (on a channel: open it) |
| `gh` | History: the videos you played, the last one first, with how far you got |
| `c` `Tab` | Open the channel of the video / next channel tab (`Shift-Tab` previous, `3` `Tab` or `Alt-3` opens tab 3) |
| `V` | Select several results, then `Enter` plays and `d` downloads them |
| `d` `D` `a` `Q` | Download (pick the format) / downloads panel: progress, pause, resume / audio only / quality |
| `o` `y` | Open / copy the link (`3o`: description link 3) |
| `?` `q` | Help with all keys / quit |

mpv keeps playing if you quit ytwatch.

## Privacy

No account, no telemetry. ytwatch talks only to YouTube's servers:
`youtube.com`, `i.ytimg.com` and `googlevideo.com` (directly and through
`yt-dlp` and `mpv`), `yt3.ggpht.com` and `yt3.googleusercontent.com` for
channel pictures, and `ggpht.com` and `fonts.gstatic.com` for the pictures of
the chat page. The one other place is GitHub, and only when you run
`ytwatch update`: it never checks by itself.

It keeps your search history, the videos you played (title, channel and where
you stopped) for 30 days, and thumbnails for 7. Both can be turned off. See
[Cookies](docs/troubleshooting.md#cookies) for the one setting that reads
browser data.

Found a security problem? Please report it privately: the **Security** tab of
the repository, then **Report a vulnerability**.

## More

- [Configuration](docs/configuration.md): every option with its default.
- [Install](docs/install.md): other ways to install, and the programs needed.
- [Troubleshooting](docs/troubleshooting.md): playback errors, cookies,
  thumbnails, tmux and Hyprland.

## License

[MIT](LICENSE). Contributions are welcome: open an issue or a pull request.
