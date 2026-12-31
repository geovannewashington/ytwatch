#!/usr/bin/env python3
"""Run ytwatch with demo data. Your real lists are never read or written.

Usage: python3 scripts/demo/data.py [--seed-only] [yt arguments]
"""

import hashlib
import json
import os
import subprocess
import sys
import time
from pathlib import Path

HANDLES = [
    "Fireship",
    "Computerphile",
    "3blue1brown",
    "TsodingDaily",
    "ThePrimeTimeagen",
    "LofiGirl",
    "kurzgesagt",
]

SEARCHES = [
    "rust in 100 seconds",
    "how does a kernel work",
    "neovim from scratch",
    "lofi radio",
]

# Everything that the demo writes goes here, never into the repository.
WORK = Path(
    os.environ.get("XDG_CACHE_HOME") or Path.home() / ".cache"
) / "ytwatch-demo"
ROOT = WORK / "home"


def lookup(handle):
    """Ask yt-dlp for a channel and its three newest videos."""
    result = subprocess.run(
        [
            "yt-dlp",
            "--ignore-config",
            "--flat-playlist",
            "--playlist-items",
            "1:3",
            "-J",
            f"https://www.youtube.com/@{handle}/videos",
        ],
        capture_output=True,
        text=True,
        check=True,
    )

    return json.loads(result.stdout)


def seed():
    state = ROOT / "state" / "ytwatch"
    config = ROOT / "config" / "ytwatch"
    state.mkdir(parents=True, exist_ok=True)
    config.mkdir(parents=True, exist_ok=True)

    now = int(time.time())
    subs = []
    later = []

    for handle in HANDLES:
        try:
            channel = lookup(handle)
        except subprocess.CalledProcessError as error:
            print(f"skipped {handle}: {error.stderr.strip()}", file=sys.stderr)
            continue

        subs.append({
            "id": channel["channel_id"],
            "name": channel["channel"],
            "handle": f"@{handle}",
            "subscribers": channel.get("channel_follower_count") or 0,
            # Videos of the last week show as new.
            "seen_at": now - 7 * 24 * 3600,
            "hide_shorts": True,
        })

        videos = channel.get("entries") or []

        if videos and len(later) < 4:
            later.append({
                "id": videos[0]["id"],
                "title": videos[0]["title"],
                "channel": channel["channel"],
                "duration": videos[0].get("duration") or 0,
                "added": now - len(later) * 3600,
            })

        print(f"followed {channel['channel']}")

    if not subs:
        sys.exit("no channel could be read, nothing was saved")

    (state / "subscriptions.json").write_text(json.dumps(subs))
    (state / "later.json").write_text(json.dumps(later))

    history = "".join(
        f"{now - (len(SEARCHES) - i) * 5000}\t{query}\n"
        for i, query in enumerate(SEARCHES)
    )
    (state / "history").write_text(history)

    # Neptune starts after the sponsor.
    neptune = "https://www.youtube.com/watch?v=or7HNFrK3Lg"
    skipped = state / "watch_later"
    skipped.mkdir(exist_ok=True)
    name = hashlib.md5(neptune.encode()).hexdigest().upper()
    (skipped / name).write_text(f"# {neptune}\nstart=95\n")

    # mpv names a saved position after the MD5 of the address.
    address = "https://www.youtube.com/watch?v=lFrpa_JSMRE"
    positions = state / "watch_later"
    positions.mkdir(exist_ok=True)
    name = hashlib.md5(address.encode()).hexdigest().upper()
    (positions / name).write_text(f"# {address}\nstart=600\n")

    firefox = ROOT / "firefox"
    firefox.mkdir(exist_ok=True)
    (firefox / "user.js").write_text(
        'user_pref("browser.sessionstore.resume_from_crash", false);\n'
        'user_pref("browser.startup.couldRestoreSession.count", -1);\n'
        'user_pref("ui.systemUsesDarkTheme", 1);\n'
        'user_pref("extensions.activeThemeID", "firefox-compact-dark@mozilla.org");\n'
        'user_pref("layout.css.devPixelsPerPx", "1.7");\n'
        'user_pref("browser.aboutwelcome.enabled", false);\n'
        'user_pref("browser.shell.checkDefaultBrowser", false);\n'
        'user_pref("browser.startup.homepage_override.mstone", "ignore");\n'
        'user_pref("datareporting.policy.dataSubmissionEnabled", false);\n'
        'user_pref("toolkit.telemetry.reportingpolicy.firstRun", false);\n'
    )

    (config / "config.toml").write_text(
        f'[download]\ndir = "{ROOT / "downloads"}"\n\n'
        "[subs]\nnotify = false\n\n"
        '[search]\nhide = ["shorts"]\n\n'
        '[theme]\nname = "catppuccin"\n\n'
        '[mpv]\nworkspace = "ytwatch-video"\n\n'
        f'[chat]\nbrowser = "firefox --no-remote --profile {firefox}"\n'
    )


def main():
    args = sys.argv[1:]
    seed_only = args[:1] == ["--seed-only"]

    if not (ROOT / "state" / "ytwatch" / "subscriptions.json").exists():
        seed()

    if seed_only:
        print(f"demo data is in {ROOT}")
        return

    env = dict(
        os.environ,
        XDG_CONFIG_HOME=str(ROOT / "config"),
        XDG_STATE_HOME=str(ROOT / "state"),
        XDG_CACHE_HOME=str(ROOT / "cache"),
    )

    if args[:1] == ["--shell"]:
        env.update(PS1="$ ", HISTFILE="/dev/null")
        os.execvpe("bash", ["bash", "--norc", "--noprofile"], env)

    os.execvpe("yt", ["yt", *args], env)


if __name__ == "__main__":
    main()
