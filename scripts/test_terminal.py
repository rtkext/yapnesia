"""Headless POSIX terminal smoke test for the built yapnesia executable."""

import fcntl
import json
import os
from pathlib import Path
import pty
import re
import select
import signal
import struct
import subprocess
import sys
import tempfile
import termios
import time
import unittest


TITLE = "Привет 界"
PREVIEW = "Unicode: café 界 👩‍💻"
SGR = re.compile(rb"\x1b\[([0-9;:]*)m")
COLOR = re.compile(rb"(?:^|;)(?:[34][0-7]|9[0-7]|10[0-7])(?:;|$)")
EXT_COLOR = re.compile(rb"(?:^|;)[34]8[;:]([25])[;:]")
DEC_MODE = re.compile(rb"\x1b\[\?([0-9;]+)([hl])")


def seed_history(home):
    journal = home / ".codex" / "sessions" / "rollout-pty.jsonl"
    journal.parent.mkdir(parents=True)
    records = [{"type": "session_meta", "payload": {"id": "pty", "cwd": str(home)}}]
    for role, kind, text in (("user", "input_text", TITLE), ("assistant", "output_text", PREVIEW)):
        records.append({
            "type": "response_item",
            "timestamp": "2026-01-15T12:00:00Z",
            "payload": {"type": "message", "role": role, "content": [{"type": kind, "text": text}]},
        })
    journal.write_text("".join(json.dumps(record) + "\n" for record in records), encoding="utf-8")


def terminal_attributes(fd):
    attributes = termios.tcgetattr(fd)
    # The kernel can set PENDIN when canonical mode is restored.
    attributes[3] &= ~getattr(termios, "PENDIN", 0)
    return attributes


class TerminalTest(unittest.TestCase):
    def test_terminal_profiles(self):
        for profile, term_env in (
            ("no_color", {"NO_COLOR": "1"}),
            ("ansi256", {}),
            ("truecolor", {"COLORTERM": "truecolor"}),
        ):
            with self.subTest(profile=profile), tempfile.TemporaryDirectory(prefix="yapnesia-terminal-") as directory:
                self.exercise(Path(directory), profile, term_env)

    def exercise(self, home, profile, term_env):
        seed_history(home)
        config = home / ".config/yapnesia/config.toml"
        config.parent.mkdir(parents=True, exist_ok=True)
        config.write_text("[widget]\nenabled = false\n", encoding="utf-8")
        cache = home / "cache"
        cache.mkdir()
        # Do not inherit provider paths, credentials, or terminal capabilities.
        env = {
            "PATH": os.defpath, "HOME": str(home), "XDG_CACHE_HOME": str(cache),
            "LANG": "C.UTF-8", "TERM": "xterm-256color", **term_env,
        }
        master, slave = pty.openpty()
        process = None
        capture = bytearray()

        def size(columns, rows):
            fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", rows, columns, 0, 0))

        def read(timeout):
            if select.select([master], [], [], timeout)[0]:
                capture.extend(os.read(master, 8192))
                return True
            return False

        def expect(text, offset=0):
            needle = text.encode("utf-8")
            deadline = time.monotonic() + 10
            while needle not in capture[offset:]:
                timeout = deadline - time.monotonic()
                if timeout <= 0 or (not read(min(timeout, 0.1)) and process.poll() is not None):
                    self.fail(f"missing {text!r}; exit={process.poll()}, tail={bytes(capture[-1500:])!r}")

        try:
            size(110, 27)
            original = terminal_attributes(slave)
            process = subprocess.Popen(
                [BINARY], stdin=slave, stdout=slave, stderr=slave, cwd=home, env=env, start_new_session=True,
            )
            expect(TITLE)
            modes = (b"1049", b"1002", b"1006", b"2004")  # alternate screen, mouse, paste
            if profile == "truecolor":
                # This profile also models a terminal that supports Unicode core mode.
                expect("\x1b[?2027$p")
                os.write(master, b"\x1b[?2027;2$y")
                modes += (b"2027",)

            offset = len(capture)
            os.write(master, b":p\r")
            expect(PREVIEW, offset)

            offset = len(capture)
            size(20, 8)
            process.send_signal(signal.SIGWINCH)
            expect("Resize terminal", offset)

            offset = len(capture)
            size(110, 27)
            process.send_signal(signal.SIGWINCH)
            expect(PREVIEW, offset)

            if profile == "no_color":
                offset = len(capture)
                os.write(master, b":search\r")
                expect("Episode search", offset)
                offset = len(capture)
                os.write(master, b"Unicode\r")
                deadline = time.monotonic() + 10
                while PREVIEW.encode("utf-8") not in capture[offset:]:
                    self.assertLess(time.monotonic(), deadline, "indexed episode preview did not open")
                    if not read(0.2):
                        os.write(master, b"\x12")  # Refresh if provider/episode backfill was still in progress.
                offset = len(capture)
                os.write(master, b"\t\r")
                expect("SESSION ·", offset)
                offset = len(capture)
                os.write(master, b"\x1b")
                expect("Episode search", offset)
                offset = len(capture)
                os.write(master, b"\x1b")
                expect("PREVIEW", offset)

            os.write(master, b":q\r")
            deadline = time.monotonic() + 10
            while process.poll() is None:
                timeout = deadline - time.monotonic()
                self.assertGreater(timeout, 0, "CLI did not exit after :q")
                read(min(timeout, 0.1))
            self.assertEqual(process.returncode, 0)
            while read(0):
                pass
            styles = SGR.findall(capture)
            extended = {mode for style in styles for mode in EXT_COLOR.findall(style)}
            if profile == "no_color":
                self.assertFalse(extended or any(COLOR.search(style) for style in styles), styles)
            elif profile == "ansi256":
                self.assertEqual(extended, {b"5"}, styles)
            else:
                self.assertIn(b"2", extended, styles)
            self.assertEqual(terminal_attributes(slave), original, "terminal attributes leaked after :q")
            for mode in modes:
                states = [state for params, state in DEC_MODE.findall(capture) if mode in params.split(b";")]
                self.assertEqual((states[:1], states[-1:]), ([b"h"], [b"l"]), f"mode {mode!r}: {states!r}")
        finally:
            if process is not None and process.poll() is None:
                process.kill()
                process.wait(timeout=5)
            os.close(slave)
            os.close(master)


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(f"usage: {sys.argv[0]} path/to/yapnesia")
    BINARY = Path(sys.argv.pop()).resolve(strict=True)
    unittest.main(verbosity=2)
