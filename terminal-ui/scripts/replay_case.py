#!/usr/bin/env python3
"""Replay a saved failure bundle (case.json) against the current build.

Supports:
  - go-test cases (re-runs the exact package/filter with MR_RUN_SEED)
  - tmux-pty / ssh-pty cases (replays exact dimensions, profile, ASCII flag,
    seed, input trace, and resizes in an isolated PTY and validates with pyte)
  - raw.vt inspection (replays saved raw.vt through pyte and renders PNG)

Usage:
    python3 scripts/replay_case.py test-artifacts/<case-dir>/case.json
    make replay CASE=test-artifacts/<case-dir>
"""
from __future__ import annotations

import json
import os
import subprocess
import sys
import tempfile
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import vt_verify  # noqa: E402


def resolve_case_json(arg: str) -> Path:
    p = Path(arg)
    if p.is_dir():
        p = p / "case.json"
    if not p.exists():
        raise FileNotFoundError(f"case file not found: {p}")
    return p.resolve()


def replay_go_case(terminal_ui: Path, case: dict) -> int:
    pkg = case["pkg"]
    filt = case["test_filter"]
    seed = int(case.get("seed", 4242))
    print(f"Replaying Go test: pkg={pkg} filter={filt} seed={seed}")
    env = dict(os.environ, MR_RUN_SEED=str(seed))
    res = subprocess.run(
        ["go", "test", "-v", "-count=1", pkg, "-run", filt],
        cwd=terminal_ui,
        env=env,
    )
    return res.returncode


def replay_pty_case(terminal_ui: Path, case_path: Path, case: dict) -> int:
    binary = terminal_ui / "bin" / "midnight-royale"
    if not binary.exists():
        subprocess.run(["make", "build"], cwd=terminal_ui, check=True)
    w = int(case.get("width", 104))
    h = int(case.get("height", 40))
    seed = int(case.get("seed", 13))
    profile = case.get("profile", "truecolor")
    ascii_mode = bool(case.get("ascii", False))
    trace = case.get("input_trace", [])
    resizes = case.get("resizes", [])

    print(f"Replaying PTY case {case.get('test_name')}: {w}x{h} profile={profile} ascii={ascii_mode} seed={seed} steps={len(trace)}")

    with tempfile.TemporaryDirectory() as home:
        socket = home + "/tmux"
        wire = Path(home, "replay.vt")

        def tm(*args, check=True):
            return subprocess.run(
                ["tmux", "-S", socket, "-f", "/dev/null", *args],
                check=check,
                capture_output=True,
                text=True,
                timeout=10,
            ).stdout

        cmd = [str(binary), f"--demo-seed={seed}", "--reduced-motion", "--no-save", f"--colors={profile}"]
        if ascii_mode:
            cmd.append("--ascii")
        tm(
            "new-session", "-d", "-x", str(w), "-y", str(h),
            "env", "-i", f"PATH={os.environ['PATH']}", f"HOME={home}",
            "TERM=tmux-256color", "LANG=C.UTF-8", f"PULSE_SERVER=unix:{home}/none", *cmd,
        )
        tm("pipe-pane", "-O", f"cat > {wire}")
        try:
            last_ms = 0
            for ev in trace:
                at_ms = int(ev.get("at_ms", last_ms))
                delay = max(0.02, min(1.0, (at_ms - last_ms) / 1000.0))
                time.sleep(delay)
                last_ms = at_ms
                kind = ev.get("kind", "key")
                detail = ev.get("detail", "")
                if kind == "resize":
                    rw, rh = int(ev.get("width", w)), int(ev.get("height", h))
                    tm("resize-window", "-x", str(rw), "-y", str(rh))
                elif kind == "raw":
                    tm("send-keys", "-l", detail)
                elif kind == "key":
                    tm("send-keys", detail)
            time.sleep(0.3)
            raw = wire.read_bytes() if wire.exists() else b""
            pyte_resizes = [(int(r.get("raw_offset", 0)), int(r["width"]), int(r["height"])) for r in resizes if "width" in r]
            scr = vt_verify.replay_vt_with_pyte(raw, w, h, pyte_resizes)
            out_dir = case_path.parent / "replay-output"
            out_dir.mkdir(exist_ok=True)
            (out_dir / "replay.vt").write_bytes(raw)
            (out_dir / "replay.txt").write_text("\n".join(scr.display) + "\n", encoding="utf-8")
            vt_verify.render_screen_png(scr, out_dir / "replay.png")
            plain = "\n".join(scr.display)
            if any(bad in plain for bad in ("panic:", "fatal error:", "Artwork unavailable")):
                print("REPLAY REPRODUCED FAILURE:", out_dir)
                return 1
            print(f"REPLAY OK: {len(raw)} bytes -> {out_dir / 'replay.png'}")
            return 0
        finally:
            tm("kill-server", check=False)


def main() -> int:
    if len(sys.argv) < 2 or not sys.argv[1]:
        print("usage: replay_case.py <path/to/case.json or artifact-dir>", file=sys.stderr)
        return 2
    case_path = resolve_case_json(sys.argv[1])
    case = json.loads(case_path.read_text(encoding="utf-8"))
    terminal_ui = Path(__file__).resolve().parent.parent

    term = case.get("terminal", "")
    if term == "go-test":
        return replay_go_case(terminal_ui, case)
    if term in ("tmux", "tmux-pty", "pty"):
        return replay_pty_case(terminal_ui, case_path, case)

    # Fallback: replay saved raw.vt through pyte for visual diff/inspection.
    raw_path = case_path.parent / "raw.vt"
    if raw_path.exists():
        raw = raw_path.read_bytes()
        scr = vt_verify.replay_vt_with_pyte(raw, int(case.get("width", 104)), int(case.get("height", 40)))
        out = case_path.parent / "replay.png"
        vt_verify.render_screen_png(scr, out)
        print(f"Replayed raw.vt ({len(raw)} bytes) via pyte -> {out}")
        return 0
    print(f"Unsupported replay terminal {term!r} and no raw.vt present", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
