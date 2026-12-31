#!/usr/bin/env python3
"""Record the ytwatch demo on sway: one video with sound, and screenshots.

Do not touch the keyboard or mouse while it runs. Switching to another
workspace stops it and deletes that run.
"""

import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
# Everything that the demo writes goes here, never into the repository.
WORK = Path(
    os.environ.get("XDG_CACHE_HOME") or Path.home() / ".cache"
) / "ytwatch-demo"
DEMO = WORK / "home"
SHOTS = WORK / "shots" / time.strftime("%Y%m%d-%H%M%S")
SOCKET = str(WORK / "tmux.sock")

APP_ID = "ytwatch-demo"
VIDEO = "ytwatch-video"

STREAM = "https://www.youtube.com/watch?v=lFrpa_JSMRE"
NEPTUNE = "https://www.youtube.com/watch?v=or7HNFrK3Lg"
GIF_AUTHOR = "@Knightradiant10416"
QUERY = "how does a kernel work"

# Below 1, every pause and key press is shorter.
PACE = 0.8

# The workspace that should be on screen now, and where the terminal is.
expected = APP_ID
area = {"x": 0, "y": 0, "width": 0, "height": 0}


class LeftWorkspace(Exception):
    pass


recording_since = 0.0
captions = []


def caption(text):
    """Explain what happens from now on. edit.py writes it under the video."""
    captions.append([round(time.time() - recording_since, 2), text])


# Commands ------------------------------------------------------------------

def run(*command):
    return subprocess.run(command, check=True, capture_output=True, text=True).stdout


def tmux(*args):
    return run("tmux", "-S", SOCKET, *args)


def sway(*args):
    return run("swaymsg", *args)


def focused_workspace():
    workspaces = json.loads(sway("-t", "get_workspaces", "--raw"))

    return next(item["name"] for item in workspaces if item["focused"])


def check_workspace():
    if focused_workspace() != expected:
        raise LeftWorkspace


def visit(workspace):
    global expected

    check_workspace()
    sway("workspace", workspace)
    expected = workspace


def pause(seconds):
    watch(seconds * PACE)


def watch(seconds):
    end = time.time() + seconds

    while time.time() < end:
        check_workspace()
        time.sleep(0.2)


# Keyboard and screen --------------------------------------------------------

def keys(*names, wait=0.6, gap=0.2):
    for name in names:
        check_workspace()
        tmux("send-keys", "-t", "demo", name)
        time.sleep(gap * PACE)

    pause(wait)


def type_text(text, delay=0.05):
    for letter in text:
        check_workspace()
        tmux("send-keys", "-t", "demo", "-l", letter)
        time.sleep(delay / 1.4)


def screen():
    return tmux("capture-pane", "-p", "-t", "demo")


def wait_for(pattern, timeout=10, busy=r"Searching\.\.\.|Opening "):
    """Go on as soon as the screen shows the pattern."""
    end = time.time() + timeout

    watch(0.6)

    while time.time() < end:
        text = screen()

        if re.search(pattern, text) and not re.search(busy, text):
            return

        watch(0.2)

    print(f"warning: waited too long for {pattern!r}")


def shell(command, wait=1.0):
    """Type a command at the prompt, as a person would."""
    type_text(command, delay=0.07)
    keys("Enter", wait=wait)


def search(text, ready=r"\d+ results?"):
    keys("i", "C-u", wait=0.1)
    type_text(text, delay=0.01 if text.startswith("http") else 0.05)
    keys("Enter", wait=0)
    wait_for(ready, busy=r"Searching\.\.\.|Loading details")
    pause(0.8)


def result_is_selected(text):
    lines = screen().splitlines()

    for number, line in enumerate(lines):
        if line.startswith("│") and "❯" in line:
            left_pane = [part.split("││")[0] for part in lines[number:number + 2]]

            return any(text in part for part in left_pane)

    return False


def select_result(text):
    """Go to the top, then move down until this result is selected."""
    keys("g", "g", wait=0.3)

    for _ in range(40):
        if result_is_selected(text):
            return

        keys("j", wait=0.15)

    print(f"warning: no result with {text!r}")


def select_comment(author):
    for _ in range(19):
        if any("▌" in line and author in line for line in screen().splitlines()):
            return

        keys("j", wait=0.2)

    print(f"warning: the comment of {author} was not found")


def quit_app():
    keys("q", wait=0.5)
    keys("y", wait=1)


# Mouse -----------------------------------------------------------------------

def move_mouse(x, y):
    """Move the pointer to a place given as parts of the recorded area."""
    check_workspace()
    sway(
        "seat", "-", "cursor", "set",
        str(int(area["x"] + area["width"] * x)),
        str(int(area["y"] + area["height"] * y)),
    )


def glide(start, end, y, seconds):
    steps = int(seconds / 0.05)

    for step in range(steps + 1):
        move_mouse(start + (end - start) * step / steps, y)
        time.sleep(0.05)


def scroll(button, times, delay):
    for _ in range(times):
        check_workspace()
        sway("seat", "-", "cursor", "press", button)
        time.sleep(delay)


def hide_mouse():
    sway("seat", "-", "cursor", "set", "100000", "100000")


# Windows and files -----------------------------------------------------------

def stop_video():
    # Only the windows on the demo's video workspace are closed.
    subprocess.run(
        ["swaymsg", f'[workspace="{VIDEO}"] kill'],
        capture_output=True,
    )


def wait_for_chat(timeout=20):
    end = time.time() + timeout

    while time.time() < end:
        if re.search(r'"app_id": *"[^"]*firefox', sway("-t", "get_tree", "--raw")):
            return

        pause(0.3)

    print("warning: the chat window did not open")


def find_area():
    nodes = [json.loads(sway("-t", "get_tree", "--raw"))]

    while nodes:
        node = nodes.pop()

        if node.get("app_id") == APP_ID:
            return node["rect"]

        nodes += node.get("nodes", []) + node.get("floating_nodes", [])

    raise RuntimeError("the demo window was not found")


def geometry():
    return f"{area['x']},{area['y']} {area['width']}x{area['height']}"


def shot(name):
    check_workspace()
    run("grim", "-g", geometry(), str(SHOTS / f"ytwatch-{name}.png"))


def reset_demo():
    """Put the demo lists back as they were before the last run."""
    state = DEMO / "state"
    saved = DEMO / "state.seed"

    if not saved.exists():
        shutil.copytree(state, saved)

    shutil.rmtree(state)
    shutil.copytree(saved, state)
    shutil.rmtree(DEMO / "downloads", ignore_errors=True)


# The tour --------------------------------------------------------------------

def thumbnails_and_playlist():
    caption("Search YouTube from your terminal: no account, no ads.")
    shell("yt", wait=2)
    search(QUERY)
    caption("See thumbnails and descriptions before you pick a video.")
    select_result("Ben Dicken")
    pause(3)
    shot("main")

    # Open a playlist and look inside.
    caption("Open a playlist and browse it, like a folder.")
    select_result("PLAYLIST")
    pause(1)
    keys("B", wait=0)
    wait_for(r"\d+ results?")
    pause(1.5)

    for _ in range(3):
        keys("j", wait=0.9)

    shot("playlist")
    keys("Escape", wait=1)


def video_and_description():
    caption("Paste any YouTube link to open it.")
    search(NEPTUNE, "DESCRIPTION")
    caption("Videos play in mpv: light, fast, and yours to configure.")
    keys("Enter", wait=1)
    visit(VIDEO)
    watch(9)

    # Hover over the seek bar to show the preview pictures.
    caption("Hover the seek bar for picture previews, like on youtube.com.")
    glide(0.15, 0.85, 0.931, 6)
    shot("player")
    glide(0.85, 0.35, 0.931, 3)
    pause(1)
    hide_mouse()
    watch(4)
    stop_video()
    visit(APP_ID)
    pause(1)

    # Read the whole description with the mouse wheel.
    caption("Read the full description. The mouse works too.")
    move_mouse(0.77, 0.75)
    pause(0.8)
    scroll("button5", 25, 0.35)
    shot("description")
    scroll("button4", 25, 0.05)
    hide_mouse()


def comments():
    caption("Read comments without the web page, in a pane as wide as you like.")
    keys("C", wait=0)
    wait_for(r"\d+ comments", busy="Loading comments")
    pause(0.8)
    keys("Right", "Right", "Right", "Right", wait=1.2, gap=0.15)
    shot("comments-wide")

    for _ in range(2):
        keys("j", wait=1.3)

    keys("Enter", wait=2)

    for _ in range(3):
        keys("j", wait=1)

    shot("replies")
    caption("GIFs and reply threads show right in the terminal.")
    keys("g", "g", wait=0.3)
    select_comment(GIF_AUTHOR)
    watch(4)
    shot("gif")
    keys("Enter", wait=1.2)
    keys("e", wait=1)

    for _ in range(2):
        keys("j", wait=1.1)

    keys("=", wait=0.8)
    keys("Escape", wait=0.8)


def menus_and_tools():
    search(QUERY)

    caption("Filter by type, length, date or license.")
    keys("f", wait=1.2)
    keys("Down", "Down", "Down", wait=1, gap=0.5)
    shot("filters")
    keys("Up", "Up", wait=1, gap=0.5)
    keys("Escape")

    caption("Type to narrow the results you already have.")
    keys("/", wait=0.5)
    type_text("from scratch", delay=0.18)
    pause(2.5)
    shot("find")
    keys("Escape", wait=1)

    caption("Choose the video quality. Best matches your screen.")
    keys("Q", wait=1.5)
    keys("j", "j", "j", wait=1, gap=0.5)
    shot("quality")
    keys("Enter", wait=2)
    keys("Q", wait=1)
    keys("k", "k", "k", wait=0.8, gap=0.4)
    keys("Enter", wait=1)

    # A range, then single marks with gaps between them.
    caption("Select many at once: V for a range as in Vim, Space one by one.")
    select_result("Ben Dicken")
    keys("V", "j", "j", "j", wait=1.5, gap=0.4)
    keys("Escape")
    keys("Space", "j", "Space", "j", "Space", wait=2, gap=0.5)
    shot("select")
    keys("Escape")

    caption("Forgot a key? Press ? to see them all.")
    keys("?", wait=5)
    shot("help")
    keys("Escape")


def watch_later_and_downloads():
    caption("Save videos for later. The list stays on your machine.")
    select_result("Ben Dicken")

    for _ in range(3):
        keys("w", wait=0.9)
        keys("j", wait=0.5)

    keys("g", "l", wait=2.5)

    for _ in range(5):
        keys("j", wait=1.1)

    shot("later")

    # Remove one, then bring it back.
    caption("Removed one by mistake? Press u to undo.")
    keys("w", wait=2)
    keys("u", wait=2)
    keys("Escape", wait=1)

    select_result("Ben Dicken")
    caption("Download video or audio, in the format you want.")
    keys("a", wait=1)
    keys("d", wait=1.5)
    keys("j", "j", wait=1, gap=0.5)
    shot("download")
    keys("k", "k", wait=1, gap=0.5)
    keys("Enter", wait=1.5)
    keys("D", wait=4)
    shot("downloads")
    keys("Escape")
    keys("a")


def channels():
    caption("Jump to a channel: videos, Shorts, live streams and playlists.")
    select_result("Ben Dicken")
    keys("c", wait=0)
    wait_for("subscribers")
    pause(4)
    shot("channel-card")
    keys("Enter", wait=0)
    wait_for("Videos")
    pause(2.5)
    shot("channel")

    for _ in range(2):
        keys("Tab", wait=0)
        wait_for(r"results?")
        pause(2)

    shot("tabs")
    keys("Escape", wait=1)

    caption("Follow channels over RSS: your own feed, no algorithm.")
    keys("g", "f", wait=1)
    keys("R", wait=0)
    wait_for("Feeds refreshed")
    pause(1)

    for _ in range(3):
        keys("j", wait=0.8)

    shot("subs")
    keys("Enter", wait=0)
    wait_for(r"results?")
    pause(2)
    keys("Escape")
    caption("Your history: go back to anything you watched.")
    keys("g", "h", wait=3)
    shot("history")
    keys("Escape")


def chat_replay():
    caption("Past streams start again where you left them.")
    search(STREAM, "DESCRIPTION")
    keys("Enter", wait=1)
    visit(VIDEO)

    wait_for_chat()
    caption("The chat replay follows the video, as it happened live.")

    watch(1.5)
    sway(f'[workspace="{VIDEO}" app_id="(?i)firefox"] resize set width 35 ppt')
    watch(18)
    shot("chat-replay")
    stop_video()
    visit(APP_ID)


def themes():
    caption("Pick a color theme that fits your terminal.")
    for _ in range(8):
        keys("t", wait=0.5)


def seconds(clock):
    total = 0

    for part in clock.split(":"):
        total = total * 60 + int(part)

    return total


def song_position():
    """Where the song is and how long it is, in seconds."""
    for line in screen().splitlines():
        times = re.findall(r"\d+:\d\d(?::\d\d)?", line)

        if "Playing" in line and len(times) >= 2:
            return seconds(times[0]), seconds(times[1])

    return None


def wait_for_song(timeout=40):
    """Wait until a song has just started to play."""
    end = time.time() + timeout

    while time.time() < end:
        position = song_position()

        if position and 1 <= position[0] < 60:
            return

        watch(0.3)

    print("warning: the song did not start")


def skip_to_the_end():
    """Seek close to the end of the song, so that the next one starts."""
    position = song_position()

    if not position:
        print("warning: no song is playing")
        return

    left = max(0, position[1] - position[0] - 8)
    keys("p", wait=0.3)
    keys(*["Up"] * (left // 60), *["Right"] * (left % 60 // 5), gap=0.1)


def music():
    quit_app()
    shell("clear", wait=0.3)
    caption("Only want the music? yt -a plays audio, with no window.")
    shell("yt -a -t videos skrillex", wait=0)
    wait_for(r"\d+ results?")
    pause(1.5)

    keys("Space", "j", "Space", "j", "Space", wait=1.5, gap=0.5)
    keys("Enter", wait=0)
    wait_for_song()
    caption("Queue songs and keep working. No browser tab needed.")
    watch(18)
    shot("audio")
    skip_to_the_end()

    # The next song starts by itself.
    caption("The next song starts by itself. The mpv keys work from here.")
    watch(7)
    wait_for_song()
    watch(18)
    shot("audio-next")
    keys("q", wait=1)


def help_page():
    """End on the command line: what else yt can do."""
    quit_app()
    shell("clear", wait=0.3)
    caption("ytwatch: a calm way to watch YouTube. Start with yt --help.")
    shell("yt --help", wait=0.5)

    tmux("copy-mode", "-t", "demo")
    tmux("send-keys", "-t", "demo", "-X", "history-top")
    pause(2.5)

    for _ in range(40):
        tmux("send-keys", "-t", "demo", "-X", "scroll-down")
        pause(0.12)

    pause(2)
    tmux("send-keys", "-t", "demo", "-X", "cancel")


def check():
    shell("yt", wait=2)
    search(QUERY)
    select_result("Ben Dicken")
    pause(2)
    shot("check")


def tour():
    thumbnails_and_playlist()
    video_and_description()
    comments()
    menus_and_tools()
    watch_later_and_downloads()
    channels()
    chat_replay()
    themes()
    music()
    help_page()


# Start and stop --------------------------------------------------------------

def start_terminal():
    config = WORK / "tmux.conf"
    config.write_text(
        "set -g status off\n"
        "set -g mouse on\n"
        "set -g focus-events on\n"
        "set -g history-limit 2000\n"
        "set -sg escape-time 10\n"
    )

    return subprocess.Popen([
        "alacritty", "--class", APP_ID,
        "-e", "tmux", "-S", SOCKET, "-f", str(config),
        "new-session", "-s", "demo",
        f"python3 '{HERE / 'data.py'}' --shell",
    ])


def start_recorder():
    # The monitor of the speakers: what is heard, not the microphone.
    speakers = run("pactl", "get-default-sink").strip() + ".monitor"

    # RGB keeps the colors, and a low crf keeps the text sharp.
    return subprocess.Popen([
        "wf-recorder",
        "-g", geometry(),
        "--audio=" + speakers,
        "-C", "aac",
        "-c", "libx264rgb",
        "-p", "crf=10",
        "-p", "preset=superfast",
        "-r", "60",
        "-f", str(SHOTS / "ytwatch-demo.mp4"),
    ])


def main():
    global area, recording_since

    # Build the demo data first, so that it is not part of the video.
    subprocess.run(["python3", str(HERE / "data.py"), "--seed-only"], check=True)
    reset_demo()

    SHOTS.mkdir(parents=True)
    os.environ.pop("TMUX", None)
    os.environ.pop("TMUX_PANE", None)

    before = focused_workspace()
    terminal = None
    recorder = None
    left = False

    try:
        sway("workspace", APP_ID)
        terminal = start_terminal()
        time.sleep(2)
        sway(f'[app_id="{APP_ID}"] focus')
        pause(2)
        area = find_area()
        hide_mouse()

        recorder = start_recorder()
        recording_since = time.time() + 0.3
        pause(1.5)

        if "--check" in sys.argv:
            check()
        else:
            tour()
    except LeftWorkspace:
        left = True
    finally:
        if recorder:
            recorder.send_signal(signal.SIGINT)
            recorder.wait()

        stop_video()

        # Only the demo's own tmux server is stopped.
        subprocess.run(["tmux", "-S", SOCKET, "kill-server"], capture_output=True)

        if terminal:
            terminal.wait(timeout=10)

        sway("workspace", before)

    if left:
        shutil.rmtree(SHOTS)
        print("stopped: you left the demo workspace, the recording was deleted")
        return

    (SHOTS / "captions.json").write_text(json.dumps(captions, indent=2))
    print(f"video: {SHOTS / 'ytwatch-demo.mp4'}")
    print(f"edit it: python3 {HERE / 'edit.py'} {SHOTS}")


if __name__ == "__main__":
    main()
