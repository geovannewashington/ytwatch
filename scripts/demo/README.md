# Demo video

These scripts record the ytwatch demo and add captions and sounds. The keys
are pressed by the script, so there is nothing to record by hand.

| File | What it does |
| --- | --- |
| `data.py` | Runs ytwatch with demo lists, apart from your own |
| `record.py` | Plays the tour on sway, records it and takes screenshots |
| `edit.py` | Adds captions and typing sounds, and lowers the volume |

## Needs

sway, alacritty, tmux, wf-recorder, grim, PipeWire with `pactl`, ffmpeg with
libass, Firefox, the Noto Sans font, and ytwatch with `yt-dlp`, `mpv` and
`ueberzugpp`.

## Record

**Everything your speakers play is recorded.** Close calls, music and
notification sounds first.

```sh
python3 scripts/demo/record.py --check   # one screenshot, to check the setup
python3 scripts/demo/record.py           # the full tour, about 5 minutes
```

Do not touch the keyboard or mouse while it runs. If you switch to another
workspace, the run stops and its files are deleted. The tour opens windows on
the workspaces `ytwatch-demo` and `ytwatch-video`, and closes all windows on
`ytwatch-video`.

## Edit

```sh
python3 scripts/demo/edit.py ~/.cache/ytwatch-demo/shots/FOLDER
```

`record.py` prints this command when it is done. It saves the captions and
their times in `captions.json`: change that file and run `edit.py` again to
fix a text or a time.

## Demo data

The followed channels, saved videos, searches and saved positions are made by
`data.py` in `~/.cache/ytwatch-demo`. Your own config and lists are not used.
The chat window uses an empty Firefox profile.

```sh
python3 scripts/demo/data.py             # try ytwatch with the demo data
rm -rf ~/.cache/ytwatch-demo/home        # build the data again next time
```

## When a step fails

The tour depends on real videos. If one is gone or YouTube changes its order,
`record.py` prints a `warning:` line. These are set at the top of the scripts
or in the tour:

- `STREAM`: a past stream with a chat replay
- `NEPTUNE`: a dark, animated video with a long description
- `GIF_AUTHOR`: who wrote a GIF comment on that video
- `"Ben Dicken"`: a result of the first search
- `HANDLES`: the followed channels, in `data.py`

YouTube may refuse requests for a while if you record many times in a row.

## Publishing

The video is stored in RGB, which keeps the colors but does not play in web
browsers. Make a copy for the web first:

```sh
ffmpeg -i ytwatch-demo-final.mp4 -pix_fmt yuv420p -c:v libx264 -crf 20 \
    -c:a copy ytwatch-demo-web.mp4
```

The music and videos in the tour belong to their authors. A published video
with commercial music can be taken down.
