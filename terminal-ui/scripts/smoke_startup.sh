#!/usr/bin/env bash
# Startup smoke test for the terminal client.
#
# The free 2.1.0 release aborted before its first frame: run() dereferenced a
# commerce runtime that the Open edition never builds. Unit tests missed it
# because every test returned before the terminal program was constructed. This
# runs the real binary with no TTY and fails on a panic, which is exactly how the
# crash surfaced for the player (window opens, closes immediately).
#
# Force a headless session even when called from a terminal. Bubble Tea
# must reach its normal missing-TTY diagnostic. The PTY test in perf.py
# separately requires a live process that actually draws a frame.
set -euo pipefail
python3 - "${1:?expected path to binary}" <<'PYTHON'
import os
import subprocess
import sys
import tempfile

binary = os.path.abspath(sys.argv[1])
with tempfile.TemporaryDirectory() as home, tempfile.TemporaryFile() as output:
    env = dict(os.environ, HOME=home, XDG_CONFIG_HOME=home, XDG_STATE_HOME=home,
               XDG_DATA_HOME=home, PULSE_SERVER="unix:" + home + "/none")
    with subprocess.Popen([binary], stdin=subprocess.DEVNULL, stdout=output,
                          stderr=subprocess.STDOUT, env=env, cwd=home, start_new_session=True) as game:
        try:
            status = game.wait(timeout=2)
        except subprocess.TimeoutExpired:
            game.kill()
            game.wait()
            status = None
    output.seek(0)
    data = output.read()
    expected = b"Midnight Royale: bubbletea: error opening TTY:"
    if status != 1 or not data.startswith(expected) or b"panic:" in data or b"fatal error:" in data:
        sys.exit(f"FAIL: {binary} unexpected headless startup result (status {status})\n{data[-1200:]!r}")
print(f"startup smoke OK: {binary}")
PYTHON
