#!/usr/bin/env python3
"""Add captions and quiet typing sounds to a recording, and lower its volume.

Usage: python3 scripts/demo/edit.py FOLDER

FOLDER has ytwatch-demo.mp4 and captions.json, as record.py leaves them.
The result is ytwatch-demo-final.mp4 in the same folder.
"""

import json
import math
import random
import subprocess
import sys
import wave
from array import array
from pathlib import Path

VOLUME = 0.85
CLICK_LEVEL = 0.05

SAMPLE_RATE = 48000
FRAME_RATE = 60

# The captions get their own strip under the picture, so they hide nothing.
STRIP = 48
WIDTH = 2560
HEIGHT = 1392

# The top left of the screen, where text is typed: two lines of the terminal.
TYPING_AREA = "crop=700:74:0:13"
COLUMNS = 350


def probe(video, entry):
    return subprocess.run(
        [
            "ffprobe", "-v", "error", "-select_streams", "v:0",
            "-show_entries", entry, "-of", "csv=p=0", str(video),
        ],
        check=True,
        capture_output=True,
        text=True,
    ).stdout.strip()


def typing_times(video, start):
    """The times at which a letter appears in the typing area."""
    reader = subprocess.Popen(
        [
            "ffmpeg", "-v", "error", "-i", str(video), "-an",
            "-vf", f"fps={FRAME_RATE},{TYPING_AREA},"
                   f"scale={COLUMNS}:2:flags=area,format=gray",
            "-f", "rawvideo", "-",
        ],
        stdout=subprocess.PIPE,
    )

    previous = [0, 0]
    grown = []
    number = 0

    while True:
        frame = reader.stdout.read(COLUMNS * 2)

        if len(frame) < COLUMNS * 2:
            break

        # A bright picture is a video, not a terminal.
        dark = sum(frame) / len(frame) < 25

        for line in range(2):
            pixels = frame[line * COLUMNS:(line + 1) * COLUMNS]
            end = max((x for x, value in enumerate(pixels) if value > 5), default=0)

            # One or two letters longer than the frame before.
            if dark and 3 <= end - previous[line] <= 20 and end < COLUMNS - 10:
                grown.append(start + number / FRAME_RATE)

            previous[line] = end

        number += 1

    reader.wait()

    return only_bursts(sorted(set(grown)))


def only_bursts(times):
    """Keep runs of three or more, which leaves out a blinking cursor."""
    kept = []
    burst = []

    for moment in times + [math.inf]:
        if burst and moment - burst[-1] > 0.45:
            if len(burst) >= 3:
                kept += burst

            burst = []

        burst.append(moment)

    return kept


def click():
    """One soft key press: a short burst of dull noise."""
    samples = []
    smooth = 0.0

    for index in range(int(SAMPLE_RATE * 0.03)):
        smooth += 0.35 * (random.uniform(-1, 1) - smooth)
        fade = math.exp(-index / (SAMPLE_RATE * 0.004))
        samples.append(smooth * fade)

    return samples


def write_clicks(path, times, length):
    random.seed(1)
    sounds = [click() for _ in range(5)]
    track = array("h", bytes(2 * int(length * SAMPLE_RATE)))
    last = -1.0

    for moment in times:
        if moment - last < 0.045:
            continue

        last = moment
        first = int(moment * SAMPLE_RATE)
        level = CLICK_LEVEL * random.uniform(0.7, 1.0) * 32767

        for offset, value in enumerate(random.choice(sounds)):
            if first + offset < len(track):
                track[first + offset] = int(value * level)

    with wave.open(str(path), "wb") as file:
        file.setnchannels(1)
        file.setsampwidth(2)
        file.setframerate(SAMPLE_RATE)
        file.writeframes(track.tobytes())


def timestamp(seconds):
    minutes, seconds = divmod(seconds, 60)

    return f"0:{int(minutes):02}:{seconds:05.2f}"


def write_captions(path, captions, length):
    lines = [
        "[Script Info]",
        "ScriptType: v4.00+",
        f"PlayResX: {WIDTH}",
        f"PlayResY: {HEIGHT + STRIP}",
        "",
        "[V4+ Styles]",
        "Format: Name, Fontname, Fontsize, PrimaryColour, Alignment, MarginV, "
        "BorderStyle, Outline, Shadow",
        "Style: Default,Noto Sans,42,&H00F4D6CD,2,3,1,0,0",
        "",
        "[Events]",
        "Format: Layer, Start, End, Style, Text",
    ]

    ends = [start for start, _ in captions[1:]] + [length]

    for (start, text), end in zip(captions, ends):
        lines.append(
            f"Dialogue: 0,{timestamp(start)},{timestamp(end - 0.15)},Default,"
            f"{{\\fad(200,150)}}{text}"
        )

    path.write_text("\n".join(lines) + "\n")


def main():
    if len(sys.argv) != 2:
        sys.exit(__doc__)

    folder = Path(sys.argv[1]).resolve()
    video = folder / "ytwatch-demo.mp4"
    captions = json.loads((folder / "captions.json").read_text())

    start = float(probe(video, "stream=start_time"))
    length = start + float(probe(video, "stream=duration"))

    times = typing_times(video, start)
    print(f"{len(times)} key presses found")

    write_clicks(folder / "clicks.wav", times, length)
    write_captions(folder / "captions.ass", captions, length)

    graph = (
        f"[0:v]pad=iw:ih+{STRIP}:0:0:black,ass=captions.ass[video];"
        f"[0:a]volume={VOLUME}[sound];"
        "[sound][1:a]amix=inputs=2:duration=first:normalize=0[audio]"
    )

    # Run inside the folder: the filter cannot take any path as it is.
    subprocess.run(
        [
            "ffmpeg", "-v", "error", "-stats", "-y",
            "-i", video.name, "-i", "clicks.wav",
            "-filter_complex", graph,
            "-map", "[video]", "-map", "[audio]",
            "-c:v", "libx264rgb", "-crf", "16", "-preset", "fast",
            "-c:a", "aac", "-b:a", "192k",
            "ytwatch-demo-final.mp4",
        ],
        check=True,
        cwd=folder,
    )

    print(f"video: {folder / 'ytwatch-demo-final.mp4'}")


if __name__ == "__main__":
    main()
