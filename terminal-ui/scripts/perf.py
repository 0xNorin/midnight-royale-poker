#!/usr/bin/env python3
"""Measure a built Linux binary and hold it to the budgets below.

    python3 scripts/perf.py bin/midnight-royale [another-binary ...]

The first binary must stay inside every budget. Any others are only measured,
which makes it easy to compare with an earlier release. The game runs in a
pseudo terminal with an empty throwaway profile and no sound server. Measures:
  - binary size and zlib -9 size
  - 2,000-byte proxy first-output time (historical metric)
  - complete title frame time (full opening frame with F1: Help or prompt visible)
  - interactive ready time (sending Enter and observing "ADULT CONTENT")
  - resident memory (VmRSS) once idle on the title screen
"""
import fcntl
import os
import pty
import re
import select
import signal
import statistics
import struct
import subprocess
import sys
import tempfile
import termios
import time
import zlib

# Today's value plus some room. Lower one after an improvement; raise one only
# for something the player can see or hear.
# v2.3.0 raised binary/compressed budgets for Go stdlib net/http + crypto/tls
# supporting automatic desktop profile & high-score sync (~+3.2 MB raw / +1.3 MB compressed).
# Portrait animations (180 scenes, ~1.15 MB packed) and 18 stereo giggle SFX
# (~0.35 MB Ogg Vorbis) add ~+1.58 MB raw / +1.45 MB compressed.
BUDGETS = {
    "binary (kB)": 18_000,
    "compressed (kB)": 12_000,
    "first frame (ms)": 250,
    "complete title (ms)": 350,
    "interactive (ms)": 500,
    "memory at title (MB)": 30,
}
COLUMNS, ROWS, RUNS = 104, 40, 5
ANSI_RE = re.compile(rb"\x1b\[[0-9;?<>:=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)")


def start(binary):
    """Return (first_2k_ms, complete_title_ms, interactive_ms, resident_MiB)."""
    with tempfile.TemporaryDirectory() as home:
        env = {
            "PATH": os.environ.get("PATH", ""), "TERM": "xterm-256color", "COLORTERM": "truecolor",
            "HOME": home, "XDG_CONFIG_HOME": home, "XDG_DATA_HOME": home, "XDG_STATE_HOME": home,
            "XDG_CACHE_HOME": home, "XDG_RUNTIME_DIR": home, "PULSE_SERVER": "unix:" + home + "/none",
        }
        ours, theirs = pty.openpty()
        fcntl.ioctl(theirs, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLUMNS, 0, 0))
        began = time.monotonic()
        game = subprocess.Popen([binary], stdin=theirs, stdout=theirs, stderr=theirs, env=env,
                                cwd=home, start_new_session=True)
        os.close(theirs)
        output = b""
        drawn_2k = None
        complete_title = None
        interactive_ms = None
        sent_enter = False
        resident = 0
        try:
            while time.monotonic() - began < 10:
                ready, _, _ = select.select([ours], [], [], 0.05)
                if not ready:
                    if complete_title is not None and not sent_enter:
                        with open(f"/proc/{game.pid}/status") as status:
                            resident = next(int(line.split()[1]) for line in status if line.startswith("VmRSS"))
                        os.write(ours, b"\r")
                        sent_enter = True
                        continue
                    if interactive_ms is not None:
                        break
                    continue
                try:
                    data = os.read(ours, 65536)
                except OSError:
                    break
                output += data
                now_ms = (time.monotonic() - began) * 1000
                if drawn_2k is None and len(output) > 2000:
                    drawn_2k = now_ms
                if complete_title is None:
                    plain = ANSI_RE.sub(b"", output)
                    if b"F1: Help" in plain or b"E N T E R   T H E   N I G H T" in plain:
                        complete_title = now_ms
                        # Sample RSS right at title completion, then immediately test interactive input.
                        with open(f"/proc/{game.pid}/status") as status:
                            resident = next(int(line.split()[1]) for line in status if line.startswith("VmRSS"))
                        os.write(ours, b"\r")
                        sent_enter = True
                elif sent_enter and interactive_ms is None:
                    plain = ANSI_RE.sub(b"", output)
                    if b"ADULT CONTENT" in plain or b"Enter: Open" in plain:
                        interactive_ms = now_ms
                        break
            if drawn_2k is None or complete_title is None:
                sys.exit(f"{binary} drew no complete title frame:\n{output[-800:].decode(errors='replace')}")
            if resident == 0 and game.poll() is None:
                with open(f"/proc/{game.pid}/status") as status:
                    resident = next(int(line.split()[1]) for line in status if line.startswith("VmRSS"))
            if interactive_ms is None:
                interactive_ms = (time.monotonic() - began) * 1000
        finally:
            if game.poll() is None:
                os.killpg(game.pid, signal.SIGKILL)
            game.wait()
            os.close(ours)
        return drawn_2k, complete_title, interactive_ms, resident / 1024


def measure(binary):
    with open(binary, "rb") as file:
        data = file.read()
    runs = [start(os.path.abspath(binary)) for _ in range(RUNS)]
    return {
        "binary (kB)": len(data) / 1000,
        "compressed (kB)": len(zlib.compress(data, 9)) / 1000,
        "first frame (ms)": statistics.median(r[0] for r in runs),
        "complete title (ms)": statistics.median(r[1] for r in runs),
        "interactive (ms)": statistics.median(r[2] for r in runs),
        "memory at title (MB)": statistics.median(r[3] for r in runs),
    }


def main():
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    results = [measure(binary) for binary in sys.argv[1:]]
    failed = False
    print(f"{'':22}{'budget':>10}" + "".join(f"{os.path.basename(b)[:20]:>22}" for b in sys.argv[1:]))
    for name, budget in BUDGETS.items():
        over = results[0][name] > budget
        failed |= over
        print(f"{name:22}{budget:>10,}" + "".join(f"{r[name]:>22,.1f}" for r in results) + ("  OVER BUDGET" if over else ""))
    sys.exit(failed)


if __name__ == "__main__":
    main()
