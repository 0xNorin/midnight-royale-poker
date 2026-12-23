#!/usr/bin/env python3
"""Run every available verification environment and print an honest status matrix.

Never reports a skipped or unavailable suite as PASS: every entry is strictly
PASS, FAIL, or NOT RUN (reason). Exits non-zero if any executed or mandatory
suite fails.
"""
from __future__ import annotations

import os
import shutil
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def has_windows_interop() -> bool:
    return Path("/mnt/c/Windows/System32/cmd.exe").exists()


def run_step(name: str, cmd: list[str], env: dict[str, str] | None = None) -> tuple[str, float, str]:
    t0 = time.monotonic()
    full_env = os.environ.copy()
    if env:
        full_env.update(env)
    proc = subprocess.run(cmd, cwd=ROOT, env=full_env)
    dt = time.monotonic() - t0
    if proc.returncode == 0:
        return "PASS", dt, ""
    return "FAIL", dt, f"exit code {proc.returncode}"


def main() -> int:
    results: list[tuple[str, str, float, str]] = []

    steps: list[tuple[str, list[str], dict[str, str] | None, str | None]] = [
        ("check (uncached)", ["make", "check"], {"GOFLAGS": "-count=1"}, None),
        ("parity (clean-room + 36 opponents)", ["make", "parity"], None, None),
        ("ssh-test (Go + OpenSSH/tmux/pyte)", ["make", "ssh-test"], None, None),
        ("audio-test (pack + bridge + JS + SSH)", ["make", "audio-test"], None, None),
        (
            "terminal (tmux + pyte)",
            ["make", "terminal"],
            None,
            None if shutil.which("tmux") else "tmux not installed",
        ),
        (
            "conpty (native Windows 11 ConPTY)",
            ["make", "conpty"],
            None,
            None if has_windows_interop() else "requires Windows ConPTY host or WSL2 interop",
        ),
        ("mutations (13 targeted probes)", ["make", "mutations"], None, None),
        ("wire (budget + animated drawer)", ["make", "wire"], None, None),
        ("cross (5 release platforms)", ["make", "cross"], None, None),
    ]

    failed = False
    for name, cmd, extra_env, skip_reason in steps:
        print(f"\n=== verify-all: {name} ===", flush=True)
        if skip_reason is not None:
            print(f"NOT RUN ({skip_reason})", flush=True)
            results.append((name, "NOT RUN", 0.0, skip_reason))
            continue
        status, dt, note = run_step(name, cmd, extra_env)
        results.append((name, status, dt, note))
        if status == "FAIL":
            failed = True

    print("\n================ VERIFY-ALL SUMMARY ================")
    for name, status, dt, note in results:
        suffix = f" ({note})" if note else ""
        tstr = f"{dt:6.1f}s" if status != "NOT RUN" else "   —   "
        print(f"  {status:7s}  {tstr}  {name}{suffix}")
    print("====================================================")
    return 1 if failed else 0


if __name__ == "__main__":
    raise SystemExit(main())
