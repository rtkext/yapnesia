#!/usr/bin/env python3
"""Exercise the native widget's CLI and process lifecycle in an Aqua session."""

import fcntl
import os
import pty
import select
import struct
import subprocess
import sys
import tempfile
import termios
import time
from pathlib import Path


binary = str(Path(sys.argv[1]).resolve())
if sys.platform != "darwin":
    raise SystemExit("The widget smoke test requires an interactive macOS session.")

with tempfile.TemporaryDirectory(prefix="yw-test-", dir="/tmp") as directory:
    home = Path(directory)
    home /= "long-home-path-to-exercise-the-unix-socket-length-limit"
    home.mkdir()
    env = {"HOME": str(home), "PATH": os.defpath, "TERM": "xterm-256color"}
    state = home / "Library/Caches/yapnesia/widget"
    pid_path = state / "widget.pid"
    config = home / ".config/yapnesia/config.toml"

    def daemon(command, *, check=True):
        return subprocess.run([binary, "daemon", command], env=env, capture_output=True,
                              text=True, timeout=15, check=check)

    def status():
        return daemon("status").stdout.strip()

    def open_tui_and_quit():
        master, slave = pty.openpty()
        try:
            fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 27, 110, 0, 0))
            with subprocess.Popen([binary], stdin=slave, stdout=slave, stderr=slave,
                                  cwd=home, env=env, start_new_session=True) as tui:
                try:
                    capture = bytearray()
                    deadline = time.monotonic() + 10
                    while b"No sessions" not in capture or not status().startswith("running"):
                        assert time.monotonic() < deadline and tui.poll() is None, bytes(capture[-1500:])
                        if select.select([master], [], [], 0.1)[0]:
                            capture.extend(os.read(master, 8192))
                    os.write(master, b":q\r")
                    assert tui.wait(timeout=10) == 0
                finally:
                    if tui.poll() is None:
                        tui.kill()
        finally:
            os.close(slave)
            os.close(master)

    try:
        assert status() == "stopped"
        state.mkdir(mode=0o700, parents=True, exist_ok=True)
        pid_path.write_text(f"{os.getpid()}\n")  # unrelated PID, no control endpoint
        daemon("stop")
        open_tui_and_quit()
        assert status().startswith("running"), "TUI shutdown stopped the widget"
        daemon("stop")
        with subprocess.Popen([binary, "daemon", "start"], env=env, stdout=subprocess.PIPE,
                              stderr=subprocess.PIPE, text=True) as concurrent:
            first = daemon("start").stdout.strip()
            second, stderr = concurrent.communicate(timeout=15)
            assert concurrent.returncode == 0, stderr
        pid = int(pid_path.read_text())
        assert first == second.strip() == status() == f"running (pid {pid})"
        assert os.getsid(pid) == pid, "widget is not detached"
        daemon("stop")
        assert not pid_path.exists() and status() == "stopped"
        daemon("start")
        config.parent.mkdir(parents=True, exist_ok=True)
        config.write_text("[widget]\nenabled = false\n", encoding="utf-8")
        deadline = time.monotonic() + 8
        while status() != "stopped":
            assert time.monotonic() < deadline, "worker did not observe the file opt-out"
            time.sleep(0.1)
        assert not pid_path.exists()
        config.write_text("[widget]\nenabled = true\n", encoding="utf-8")
        daemon("start")
        daemon("disable")
        assert not pid_path.exists() and status() == "stopped"
        assert "enabled = false" in config.read_text()
        refused = daemon("start", check=False)
        assert refused.returncode != 0 and "disabled" in refused.stderr
    finally:
        daemon("stop", check=False)

print("Aqua widget lifecycle passed")
