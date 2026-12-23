"""Play the shipped binary in a private tmux PTY with independent pyte VT verification.

No user's profile or audio server is ever touched. On failure, writes a
replayable failure artifact bundle under test-artifacts/.
"""
from __future__ import annotations

import argparse
import os
import re
import shlex
import subprocess
import sys
import tempfile
import time
import zlib
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import vt_verify  # noqa: E402


def play(binary: str, palette: str, home: str, seed: int = 13) -> None:
    socket = home + "/tmux"
    started = time.monotonic()
    trace: list[dict] = []
    resizes: list[dict] = []
    full_wire = Path(home, "full.vt")

    def tm(*args, check=True):
        return subprocess.run(
            ["tmux", "-S", socket, "-f", "/dev/null", *args],
            check=check,
            capture_output=True,
            text=True,
            timeout=8,
        ).stdout

    def record(kind: str, detail: str, width: int = 0, height: int = 0):
        ev = {"at_ms": int((time.monotonic() - started) * 1000), "kind": kind, "detail": detail}
        if width and height:
            ev["width"] = width
            ev["height"] = height
        trace.append(ev)

    def frame(marker, *keys, changed=None, width=None, raw_bytes=None):
        if raw_bytes is not None:
            record("raw", raw_bytes)
            tm("send-keys", "-l", raw_bytes)
        elif keys:
            for k in keys:
                record("key", k)
            tm("send-keys", *keys)
        deadline = time.monotonic() + 5
        last = None
        plain = ""
        while time.monotonic() < deadline:
            raw = tm("capture-pane", "-p", "-e", "-N")
            plain = re.sub(r"\033\[[0-9;:]*m", "", raw)
            if any(word in plain for word in ("panic:", "audio disabled:", "Artwork unavailable", "\ufffd")):
                raise AssertionError(plain)
            rows = plain.splitlines()
            sized = (
                width is None
                or width < 100
                or (len(rows) > 1 and rows[1].rstrip() in ("─" * width, "-" * width))
            )
            if sized and marker in plain and raw == last and raw != changed:
                if out := os.getenv("MR_CAPTURE"):
                    name = re.sub(r"\W+", "_", marker).strip("_")
                    Path(out, f"{palette}-{name}.ans").write_text(raw)
                return raw
            last = raw
            time.sleep(0.04)
        raise AssertionError(f"{palette}: waiting for {marker!r} after {keys or raw_bytes}:\n{plain}")

    args = [binary, f"--demo-seed={seed}", "--reduced-motion", "--colors=" + palette]
    if palette == "16":
        args.append("--ascii")
    tm(
        "new-session", "-d", "-x", "104", "-y", "40",
        "env", "-i", "PATH=" + os.environ["PATH"], "HOME=" + home,
        "TERM=tmux-256color", "LANG=C.UTF-8", "PULSE_SERVER=unix:" + home + "/none", *args,
    )
    tm("pipe-pane", "-O", "cat > " + shlex.quote(str(full_wire)))
    try:
        frame("E N T E R   T H E   N I G H T")
        frame("ADULT CONTENT", "Enter")
        time.sleep(0.35)

        # Measure collection transition wire bytes separately (preserving baseline metric).
        # Plain Enter (without Right/Left arrows) must accept the 18+ screen on legacy terminals.
        wire = Path(home, "wire")
        tm("pipe-pane", "-O", "cat >> " + shlex.quote(str(wire)))
        frame("Enter: Open", "Enter")
        payload = wire.read_bytes()
        if not payload:
            raise AssertionError("empty PTY recording")
        print(palette, "collection", len(payload), "bytes, zlib", len(zlib.compress(payload)))

        # Resume recording full stream into full_wire.
        tm("pipe-pane", "-O", "cat >> " + shlex.quote(str(full_wire)))

        frame("Choose your opponent", "Enter")
        frame("Start game", "Enter")
        cards = frame("Space: Hide cards", "Enter")

        # Independent pyte verification of the collection transition payload!
        pyte_col = vt_verify.replay_vt_with_pyte(payload, 104, 40)
        if "Enter: Open" not in "\n".join(pyte_col.display):
            raise AssertionError("independent pyte emulator did not observe 'Enter: Open' on collection frame")

        # Real SGR mouse click on "Space: Hide cards" button (col 80, row 40) -> hides drawer!
        portrait = frame("Space: Show cards", raw_bytes="\x1b[<0;80;40M\x1b[<0;80;40m")
        rgb = bool(re.search(r"[34]8;2;", portrait))
        indexed = bool(re.search(r"[34]8;5;", portrait))
        if rgb != (palette == "truecolor") or indexed != (palette == "256"):
            raise AssertionError(f"wrong palette {palette}: {rgb=} {indexed=}")
        if palette == "16" and "♣" in cards:
            raise AssertionError("ASCII flag ignored")

        # Keyboard scroll + wheel scroll + exact zero-residue restoration.
        moved = frame("Space: Show cards", "Down", changed=portrait)
        if frame("Space: Show cards", "Up", changed=moved) != portrait:
            raise AssertionError("scroll left residue")
        wheel_moved = frame("Space: Show cards", raw_bytes="\x1b[<65;52;15M", changed=portrait)
        if frame("Space: Show cards", raw_bytes="\x1b[<64;52;15M", changed=wheel_moved) != portrait:
            raise AssertionError("mouse wheel scroll left residue")

        # Pause modal & resume without residue.
        paused = frame("Resume", "p")
        if frame("Space: Show cards", "Escape", changed=paused) != portrait:
            raise AssertionError("pause left residue")

        # Resize sweep including 80x24, 99x34, 100x35, 141x52, back to 104x40.
        for w, h, marker in [
            (80, 24, "Minimum"),
            (99, 34, "Minimum"),
            (100, 35, "Show cards"),
            (141, 52, "Show cards"),
            (104, 40, "Show cards"),
        ]:
            before = tm("capture-pane", "-p", "-e", "-N")
            record("resize", f"{w}x{h}", width=w, height=h)
            resizes.append({"raw_offset": full_wire.stat().st_size if full_wire.exists() else 0, "width": w, "height": h})
            tm("resize-window", "-x", str(w), "-y", str(h))
            restored = frame(marker, changed=before, width=w)
        if restored != portrait or frame("Space: Hide cards", "Space") != cards:
            raise AssertionError("resize or drawer left residue")

        frame("Return to terminal", "q")
        record("key", "Enter")
        tm("send-keys", "Enter")
        for _ in range(100):
            if not tm("list-panes", check=False):
                raw_all = full_wire.read_bytes() if full_wire.exists() else b""
                if b"\x1b[?1049l" not in raw_all:
                    raise AssertionError("terminal alt-screen was not restored on exit")
                print(palette, "PTY OK (tmux + pyte + mouse + restore)")
                return
            time.sleep(0.03)
        raise AssertionError("game did not exit")
    except Exception as exc:
        terminal_ui = Path(__file__).resolve().parent.parent
        raw_all = full_wire.read_bytes() if full_wire.exists() else b""
        scr = vt_verify.replay_vt_with_pyte(raw_all, 104, 40) if raw_all else None
        bundle = vt_verify.save_failure_bundle(
            terminal_ui / "test-artifacts",
            test_name=f"tmux-{palette}",
            env_name="tmux-pty",
            seed=seed,
            width=104,
            height=40,
            profile=palette,
            ascii_mode=(palette == "16"),
            input_trace=trace,
            resizes=resizes,
            raw_vt=raw_all,
            error=str(exc),
            actual_screen=scr,
        )
        print(f"Saved failure bundle: {bundle}", file=sys.stderr)
        raise
    finally:
        tm("kill-server", check=False)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("binary")
    parser.add_argument("--seed", type=int, default=13)
    parser.add_argument("--profiles", default="truecolor,256,16")
    args = parser.parse_args()

    for profile in [p.strip() for p in args.profiles.split(",") if p.strip()]:
        with tempfile.TemporaryDirectory() as root:
            play(os.path.abspath(args.binary), profile, root, seed=args.seed)
    return 0


if __name__ == "__main__":
    sys.exit(main())
