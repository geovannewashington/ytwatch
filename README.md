<div align="left">

# ytwatch 🌼

A calm way to find and watch YouTube from your terminal

[![CI](https://github.com/geovannewashington/ytwatch/actions/workflows/ci.yml/badge.svg)](https://github.com/geovannewashington/ytwatch/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/geovannewashington/ytwatch)](https://github.com/geovannewashington/ytwatch/releases/latest)
[![Platforms: Linux, macOS (experimental)](https://img.shields.io/badge/platforms-Linux%20%7C%20macOS%20(experimental)-blue)](#macos)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-green)](LICENSE)

<img src="docs/assets/ytwatch-main.png" width="900" alt="ytwatch showing search results with the preview of the selected video">

</div>

Search, watch, read the comments and follow channels over RSS: ytwatch is its own YouTube feed reader.
No account, no ads, no algorithm deciding that today you need 40 Shorts.
[Watch the demo](https://geovannewashington.github.io/ytwatch/#demo) or
[read the docs](https://geovannewashington.github.io/ytwatch/).

## Install

```sh
curl -fsSL https://github.com/geovannewashington/ytwatch/releases/latest/download/install.sh | sh
```

Don't trust `curl | sh`? Good. [Read the script](install.sh) first.

**Arch Linux (AUR)**, packaged by the community as [`ytwatch-bin`](https://aur.archlinux.org/packages/ytwatch-bin):

```sh
yay -S ytwatch-bin
```

**Go 1.23+:**

```sh
go install github.com/geovannewashington/ytwatch/cmd/yt@latest
```

To update, run `yt update`. On the AUR, use your AUR helper instead.

### macOS

Experimental: the install line above works there too, and every change is tested on macOS automatically, but it is little used on real Macs. Please [report](https://github.com/geovannewashington/ytwatch/issues) what does not work.

## Dependencies

You need `yt-dlp`, `mpv` and `ffmpeg`. Run `yt doctor` to check them and to see the optional ones.

## Start

```sh
yt lofi radio
```

The command is `yt`; `ytwatch` works too. `Enter` plays, `S` follows a channel, `w` saves for later, and `?` shows every other key.

## License

[Apache-2.0](LICENSE). Issues and pull requests are welcome.

## Star history

[![Star History Chart](https://api.star-history.com/svg?repos=geovannewashington/ytwatch&type=Date)](https://star-history.com/#geovannewashington/ytwatch&Date)
