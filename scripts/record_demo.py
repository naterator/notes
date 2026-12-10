r"""Record a real Notes TUI walkthrough as an asciicast v2 file.

Usage: python3 scripts/record_demo.py /path/to/notes assets/demo.cast
Render the GIF with asciinema agg 1.9.0:
    agg --renderer resvg --theme nord --text-font-family Menlo --font-size 18 \
        --line-height 1.35 \
        --speed 1.15 --fps-cap 18 --last-frame-duration 2.5 assets/demo.cast assets/demo.gif
Only temporary sample notes/config are used. No terminal output is fabricated.
"""

import argparse
import codecs
import fcntl
import json
import os
import pty
import re
import select
import struct
import subprocess
import tempfile
import termios
import time
from pathlib import Path


ROWS, COLUMNS = 32, 112


class Recording:
    def __init__(self, binary: Path, base: Path):
        self.events = []
        self.output = bytearray()
        self.decoder = codecs.getincrementaldecoder("utf-8")("replace")
        self.started = time.monotonic()
        self.timestamp = int(time.time())
        self.master, slave = pty.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLUMNS, 0, 0))
        (base / "bin").mkdir()
        (base / "bin" / "notes").symlink_to(binary)
        config = base / "config.toml"
        config.write_text('[git]\nauto_sync = false\n[tui]\neditor_mode = "vim"\nautosave_delay = "10m"\n')
        env = os.environ.copy()
        for key in ("NOTES_CONFIG", "NOTES_REPO", "NOTES_THEME", "NOTES_COLOR", "NO_COLOR", "EDITOR", "VISUAL", "PROMPT_COMMAND"):
            env.pop(key, None)
        env.update({
            "NOTES_CONFIG": str(config), "NOTES_REPO": str(base / "repo"),
            "NOTES_COLOR": "always",
            "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
            "TERM": "xterm-256color", "COLORTERM": "truecolor",
            # The cast renders in a text terminal without Kitty graphics.
            "TERM_PROGRAM": "Apple_Terminal",
            "PATH": str(base / "bin") + os.pathsep + env["PATH"],
            "HISTFILE": os.devnull,
            "XDG_STATE_HOME": str(base / "state"),
            "XDG_CACHE_HOME": str(base / "cache"),
            "BASH_SILENCE_DEPRECATION_WARNING": "1",
            "PS1": "\\[\\e[38;2;143;188;187m\\]❯ \\[\\e[0m\\]",
        })

        def controlling_terminal():
            os.setsid()
            fcntl.ioctl(0, termios.TIOCSCTTY, 0)

        self.proc = subprocess.Popen(
            ["/bin/bash", "--noprofile", "--norc", "-i"],
            cwd=base, env=env, stdin=slave, stdout=slave, stderr=slave,
            preexec_fn=controlling_terminal,
        )
        os.close(slave)

    def read(self, seconds=0.04):
        if select.select([self.master], [], [], seconds)[0]:
            try:
                chunk = os.read(self.master, 65536)
            except OSError:
                return
            if chunk:
                self.output.extend(chunk)
                text = self.decoder.decode(chunk)
                if text:
                    self.events.append([round(time.monotonic() - self.started, 4), "o", text])

    def hold(self, seconds):
        until = time.monotonic() + seconds
        while time.monotonic() < until:
            self.read(min(0.04, max(0, until - time.monotonic())))

    def send(self, data):
        self.events.append([round(time.monotonic() - self.started, 4), "i", data.decode("utf-8")])
        os.write(self.master, data)

    def wait(self, marker, start=0):
        until = time.monotonic() + 10
        while time.monotonic() < until:
            self.read()
            text = re.sub(rb"\x1b\[[0-?]*[ -/]*[@-~]", b"", bytes(self.output[start:]))
            if marker.encode() in text:
                self.hold(0.2)
                return
        raise RuntimeError(f"Missing {marker!r}: {self.output[-900:]!r}")

    def key(self, key, expected=None):
        start = len(self.output)
        self.send(key)
        if expected:
            self.wait(expected, start)
        else:
            self.hold(0.2)

    def mark(self, label):
        self.events.append([round(time.monotonic() - self.started, 4), "m", label])

    def type(self, text, delay=0.055):
        for character in text:
            self.send(("\r" if character == "\n" else character).encode())
            self.hold(delay)

    def command(self, text, pause=1.7):
        self.type(text, 0.045)
        self.key(b"\r", "❯ ")
        self.hold(pause)

    def new_note(self, title, tags):
        self.key(b"\x07")
        self.key(b"n", "New note")
        self.hold(0.8)
        self.type(title)
        self.key(b"\r")
        self.key(b"\x15")
        self.type("personal")
        self.key(b"\r")
        self.type(tags)
        self.hold(0.8)
        slug = title.lower().replace(" ", "-")
        self.key(b"\r", slug + ".md")
        self.hold(0.6)

    def append(self, text, ready=False):
        if not ready:
            self.key(b"G")
            self.key(b"o", "INSERT")
        self.type(text, 0.04)
        self.key(b"\x1b", "NORMAL")
        self.key(b"\x07")
        self.key(b"s", "Saved ")
        self.hold(1.7)

    def ex(self, command, expected):
        self.key(b":", "Command palette")
        self.type(command, 0.06)
        self.key(b"\r", expected)

    def markdown_preview(self):
        self.key(b"ggj")
        self.mark("Highlighted Markdown source")
        for mode in ("highlighted", "source", "rendered"):
            self.ex("markdown", "Markdown view: " + mode)
            self.hold(0.9)
        self.mark("Light Markdown palette")
        self.ex("colorscheme default-light", "Color scheme: default-light")
        self.hold(1.5)
        self.mark("Light palette screenshot")
        self.mark("Dark Markdown palette")
        self.ex("colorscheme default-dark", "Color scheme: default-dark")
        self.hold(1.5)
        self.mark("Dark palette screenshot")

    def close(self):
        if self.proc.poll() is None:
            self.proc.kill()
            self.proc.wait(timeout=5)
        os.close(self.master)

    def save(self, path, version):
        header = {
            "version": 2, "width": COLUMNS, "height": ROWS,
            "timestamp": self.timestamp, "title": f"Notes {version} TUI walkthrough",
            "env": {"TERM": "xterm-256color", "SHELL": "/bin/bash"},
        }
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("\n".join(json.dumps(row, ensure_ascii=False) for row in [header, *self.events]) + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    binary = args.binary.resolve(strict=True)
    version = json.loads(subprocess.check_output([binary, "version", "--json"]))["version"]
    with tempfile.TemporaryDirectory(prefix="notes-demo-", dir="/tmp") as temp:
        base = Path(temp)
        session = Recording(binary, base)
        try:
            session.wait("❯ ")
            session.mark("Open Notes")
            session.type("notes tui")
            session.key(b"\r", "[y/N]")
            session.hold(1.8)
            session.key(b"y\r", "Search all notes")
            session.wait("NOTES")
            session.hold(1)
            session.mark("Create and tag notes")
            session.new_note("Weekend plans", "trip/plan ideas")
            session.append(
                "## Route\n\n- **Pick a trail**\n- [ ] Pack lunch\n\n"
                "[Trail map](https://example.test/map)\n\n"
                "Remember the `weather` check.\n\n"
                "```go\nfmt.Println(\"Trail ready\")\n```",
                ready=True,
            )
            session.markdown_preview()
            session.new_note("Gear checklist", "trip/gear")
            session.append("- Water bottle\n- Lightweight jacket", ready=True)
            session.mark("Search and edit")
            session.key(b"\x07")
            session.key(b"a")
            session.type("Weekend")
            session.hold(1)
            session.key(b"\r", "weekend-plans.md")
            session.append("- Invite a friend")
            session.mark("Open the daily journal")
            session.ex("journal", "Activities")
            session.hold(1)
            session.append("- Trail map is ready")
            session.mark("Restore the tag tree")
            session.key(b"\x07")
            session.key(b"b", "TREE")
            session.key(b"G")
            session.key(b"k")
            session.key(b"k")
            session.key(b"\r")
            session.key(b"G")
            session.key(b"\r")
            session.key(b"\x07")
            session.key(b"q", "❯ ")
            session.type("notes tui")
            start = len(session.output)
            session.key(b"\r", "Search all notes")
            session.wait("› ▾   #trip/plan (1)", start)
            session.hold(2)
            session.mark("Find notes from the shell")
            session.key(b"\x07")
            session.key(b"q", "❯ ")
            session.key(b"\x0c")
            session.command("notes find trail --relative")
            session.command("notes tags --tree --counts")
            session.hold(2)
            weekend = list((base / "repo").rglob("*weekend-plans.md"))
            gear = list((base / "repo").rglob("*gear-checklist.md"))
            journal = list((base / "repo/journal").rglob("*.md"))
            assert len(weekend) == len(gear) == len(journal) == 1
            assert "Invite a friend" in weekend[0].read_text()
            assert "#trip/plan" in weekend[0].read_text()
            assert "Lightweight jacket" in gear[0].read_text()
            assert "#trip/gear" in gear[0].read_text()
            assert "Trail map is ready" in journal[0].read_text().partition("## Notes\n")[2]
            session.save(args.output, version)
            print(f"Recorded {session.events[-1][0]:.1f}s of actual terminal output to {args.output}")
        finally:
            session.close()


if __name__ == "__main__":
    main()
