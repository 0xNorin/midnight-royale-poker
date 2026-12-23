#!/usr/bin/env python3
"""Build and run the real Windows binary inside a real Windows ConPTY.

Invokes the standalone Windows ConPTY host (tools/conptytest) natively on
Windows (including via WSL2 interop), verifies the captured raw VT stream with
the independent pyte emulator, confirms SGR mouse input reached the model,
checks terminal restoration on exit, and renders PNG captures under
test-artifacts/conpty-latest/.

Exits with code 77 (NOT RUN) if no Windows execution environment is available
when --allow-skip is passed; otherwise exits non-zero so missing mandatory tests
are never reported as passed.
"""
from __future__ import annotations

import argparse
import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import vt_verify  # noqa: E402


def windows_host_available() -> bool:
    if sys.platform == "win32":
        return True
    return shutil.which("cmd.exe") is not None and shutil.which("wslpath") is not None


def to_windows_path(p: Path) -> str:
    if sys.platform == "win32":
        return str(p)
    return subprocess.check_output(["wslpath", "-w", str(p)], text=True).strip()


def windows_temp_root() -> Path:
    if sys.platform == "win32":
        return Path(tempfile.gettempdir())
    # Stage binaries in Windows %TEMP% so CreateProcess never hits UNC quirks.
    win_tmp = subprocess.check_output(
        ["powershell.exe", "-NoProfile", "-Command", "[System.IO.Path]::GetTempPath()"],
        text=True,
    ).strip()
    linux_tmp = subprocess.check_output(["wslpath", "-u", win_tmp], text=True).strip()
    return Path(linux_tmp)


def build_windows_binaries(terminal_ui: Path) -> tuple[Path, Path]:
    bin_dir = terminal_ui / "bin"
    bin_dir.mkdir(parents=True, exist_ok=True)
    game_exe = bin_dir / "midnight-royale.exe"
    host_exe = bin_dir / "conptytest.exe"

    env = dict(os.environ, GOOS="windows", GOARCH="amd64", CGO_ENABLED="0")
    subprocess.run(
        ["go", "build", "-trimpath", "-ldflags", "-s -w", "-o", str(game_exe), "."],
        cwd=terminal_ui, env=env, check=True,
    )
    subprocess.run(
        ["go", "build", "-trimpath", "-ldflags", "-s -w", "-o", str(host_exe), "./tools/conptytest"],
        cwd=terminal_ui, env=env, check=True,
    )
    # Prove the test host is NOT bundled into the game binary.
    if b"conptytest" in game_exe.read_bytes():
        raise AssertionError("conptytest symbols leaked into midnight-royale.exe!")
    return game_exe, host_exe


def verify_conpty_output(
    out_dir: Path,
    profile: str,
    ascii_mode: bool,
    artifact_dir: Path,
) -> None:
    report_path = out_dir / "report.json"
    raw_path = out_dir / "raw.vt"
    report = json.loads(report_path.read_text(encoding="utf-8"))
    raw = raw_path.read_bytes()

    if report.get("error"):
        raise AssertionError(f"conptytest error: {report['error']}")
    if report.get("exit_code") != 0:
        raise AssertionError(f"unexpected exit_code: {report.get('exit_code')}")
    if not report.get("alt_exit_seen"):
        raise AssertionError("alt-screen exit sequence missing on exit")
    if not report.get("mouse_on_seen"):
        raise AssertionError("mouse mode enable sequence never seen")
    if profile == "truecolor" and not report.get("rgb_seen"):
        raise AssertionError("truecolor SGR (38;2;/48;2;) missing in ConPTY output")

    # Independent pyte replay of every event slice!
    events = report.get("events", [])
    resizes = [
        (ev["raw_offset"], ev["width"], ev["height"])
        for ev in events
        if ev.get("kind") == "resize" and ev.get("width") and ev.get("height")
    ]

    # Check key milestones in pyte right before the next input event.
    checks = {
        ("start", "104x40"): "E N T E R   T H E   N I G H T",
        ("key", "Enter(game)"): "Hide cards",
        ("mouse", "click-drawer(80,40)"): "Show cards",
        ("key", "p(pause)"): "Resume",
        ("mouse", "click-help(97,40)"): "Close",
        ("resize", "80x24"): "Minimum",
        ("resize", "99x34"): "Minimum",
        ("resize", "104x40"): "Show cards",
        ("key", "q(exit-screen)"): "Return to terminal",
    }
    artifact_dir.mkdir(parents=True, exist_ok=True)
    shutil.copy2(raw_path, artifact_dir / f"conpty-{profile}.vt")
    shutil.copy2(report_path, artifact_dir / f"conpty-{profile}-report.json")

    saved_screens = {}
    for idx, ev in enumerate(events):
        key = (ev.get("kind", ""), ev.get("detail", ""))
        if key not in checks:
            continue
        detail = ev.get("detail", "")
        next_off = events[idx + 1]["raw_offset"] if idx + 1 < len(events) else len(raw)
        slice_resizes = [(o, w, h) for (o, w, h) in resizes if o <= next_off]
        scr = vt_verify.replay_vt_with_pyte(raw[:next_off], 104, 40, slice_resizes)
        plain = "\n".join(scr.display)
        expected = checks[key]
        if expected not in plain:
            raise AssertionError(
                f"pyte replay for ConPTY ({profile}) step {key!r} missing {expected!r}\n{plain[:1000]}"
            )
        saved_screens[key] = scr
        safe = f"{ev.get('kind', '')}-{detail}".replace("(", "_").replace(")", "").replace(",", "_")
        vt_verify.render_screen_png(scr, artifact_dir / f"conpty-{profile}-{safe}.png")

    # Verify zero residue across pause, help, and 5 resizes back to 104x40.
    before_scr = saved_screens.get(("mouse", "click-drawer(80,40)"))
    after_scr = saved_screens.get(("resize", "104x40"))
    if before_scr is not None and after_scr is not None:
        diff = vt_verify.diff_screens(before_scr, after_scr, artifact_dir / f"diff-{profile}")
        if diff is not None:
            raise AssertionError(f"ConPTY ({profile}) left residue after pause/help/resize: {diff}")

    # Verify full stream also finishes without any panic/replacement glyph in final screen.
    final_scr = vt_verify.replay_vt_with_pyte(raw, 104, 40, resizes)
    final_plain = "\n".join(final_scr.display)
    for bad in ("panic:", "fatal error:", "Artwork unavailable"):
        if bad in final_plain:
            raise AssertionError(f"ConPTY final screen contained {bad!r}")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--allow-skip", action="store_true", help="exit 77 if no Windows host")
    parser.add_argument("--seed", type=int, default=13)
    args = parser.parse_args()

    if not windows_host_available():
        print("CONPTY NOT RUN: no Windows host available in this environment")
        return 77 if args.allow_skip else 1

    terminal_ui = Path(__file__).resolve().parent.parent
    game_exe, host_exe = build_windows_binaries(terminal_ui)
    artifact_dir = terminal_ui / "test-artifacts" / "conpty-latest"

    win_tmp_root = windows_temp_root()
    stage = Path(tempfile.mkdtemp(prefix="mr-conpty-", dir=win_tmp_root))
    try:
        staged_game = stage / "midnight-royale.exe"
        staged_host = stage / "conptytest.exe"
        shutil.copy2(game_exe, staged_game)
        shutil.copy2(host_exe, staged_host)

        for profile, ascii_mode in (("truecolor", False), ("256", False), ("16", True)):
            run_out = stage / f"out-{profile}"
            run_out.mkdir()
            cmd = [
                str(staged_host),
                "-bin", to_windows_path(staged_game),
                "-out", to_windows_path(run_out),
                "-seed", str(args.seed),
                "-colors", profile,
            ]
            if ascii_mode:
                cmd.append("-ascii")
            res = subprocess.run(cmd, capture_output=True, text=True, timeout=50)
            if res.stdout:
                print(f"[{profile}] {res.stdout.strip()}")
            if res.stderr:
                print(f"[{profile} stderr] {res.stderr.strip()}", file=sys.stderr)
            if res.returncode != 0:
                # Save failure bundle into test-artifacts
                raw = (run_out / "raw.vt").read_bytes() if (run_out / "raw.vt").exists() else b""
                vt_verify.save_failure_bundle(
                    terminal_ui / "test-artifacts",
                    test_name=f"conpty-{profile}",
                    env_name="windows-conpty",
                    seed=args.seed,
                    width=104,
                    height=40,
                    profile=profile,
                    ascii_mode=ascii_mode,
                    input_trace=[],
                    resizes=[],
                    raw_vt=raw,
                    error=res.stderr or f"exit {res.returncode}",
                )
                return 1
            verify_conpty_output(run_out, profile, ascii_mode, artifact_dir)
            print(f"[{profile}] pyte verification + PNG capture OK -> {artifact_dir}")
    finally:
        shutil.rmtree(stage, ignore_errors=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
