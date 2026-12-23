#!/usr/bin/env python3
"""Repeat critical tests N times with unique reproducible seeds and shuffled order.

Never hides intermittent failures: reports the FIRST failure, TOTAL failures,
and saves a replayable artifact bundle under test-artifacts/ for every failure.

Usage:
    python3 scripts/repeat_runner.py --runs 100 --seed 4242 [--include-pty]
"""
from __future__ import annotations

import argparse
import json
import os
import random
import subprocess
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import vt_verify  # noqa: E402

# High-risk critical test cases covering gameplay determinism, live VT wire,
# real timers, mid-animation resize, fragmented escape streams, mouse/scroll,
# color profiles, audio semantics, and synthetic cross-session isolation.
CRITICAL_GO_TESTS = [
    ("./internal/ui", "TestWireBudget"),
    ("./internal/ui", "TestAnimatedDrawerWire"),
    ("./internal/ui", "TestFragmentedVTAndUTF8"),
    ("./internal/ui", "TestLiveRealTimersAndMidAnimationInterrupt"),
    ("./internal/ui", "TestCrossSessionSyntheticIsolation"),
    ("./internal/ui", "TestAudioEventSemanticsAndMute"),
    ("./internal/ui", "TestInputRun"),
    ("./internal/ui", "TestBetRaiseFoldInput"),
    ("./internal/ui", "TestEdgeViewportsAndProfiles"),
    ("./internal/game", "TestRandomMatches"),
    ("./internal/progress", "TestSave"),
]


def run_single_go_test(
    terminal_ui: Path, pkg: str, test_name: str, seed: int
) -> tuple[bool, float, str]:
    t0 = time.monotonic()
    env = dict(os.environ, MR_RUN_SEED=str(seed))
    res = subprocess.run(
        ["go", "test", "-count=1", pkg, "-run", f"^{test_name}"],
        cwd=terminal_ui,
        env=env,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        timeout=60,
    )
    return res.returncode == 0, time.monotonic() - t0, res.stdout


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--runs", type=int, default=100)
    parser.add_argument("--seed", type=int, default=4242)
    parser.add_argument(
        "--quick",
        action="store_true",
        help="run the focused high-risk UI subset per iteration for fast 100x loops",
    )
    parser.add_argument(
        "--include-pty",
        action="store_true",
        help="also run a real tmux PTY check every 25th iteration",
    )
    args = parser.parse_args()

    terminal_ui = Path(__file__).resolve().parent.parent
    artifacts_root = terminal_ui / "test-artifacts" / f"repeat-{args.seed}-{int(time.time())}"

    pool = list(CRITICAL_GO_TESTS)
    if args.quick:
        pool = [
            ("./internal/ui", "TestCrossSessionSyntheticIsolation"),
            ("./internal/ui", "TestAudioEventSemanticsAndMute"),
            ("./internal/ui", "TestBetRaiseFoldInput"),
            ("./internal/ui", "TestResizeContractExplicit"),
            ("./internal/ui", "TestScrollContractExplicit"),
            ("./internal/ui", "TestEdgeViewportsAndProfiles"),
        ]

    # Pre-compile test binaries once so 100 real executions don't pay compile
    # overhead 100 times, while STILL executing fresh processes uncached every
    # single iteration!
    compiled_bins: dict[str, Path] = {}
    build_dir = terminal_ui / "bin" / "repeat-bins"
    build_dir.mkdir(parents=True, exist_ok=True)
    for pkg in sorted({p for p, _ in pool}):
        out = build_dir / (pkg.strip("./").replace("/", "_") + ".test")
        subprocess.run(
            ["go", "test", "-c", "-o", str(out), pkg],
            cwd=terminal_ui,
            check=True,
        )
        compiled_bins[pkg] = out

    first_failure = None
    total_failures = 0
    total_cases = 0
    slowest = (0.0, "")
    started = time.monotonic()

    for run_idx in range(args.runs):
        run_seed = args.seed + run_idx
        rng = random.Random(run_seed)
        order = list(pool)
        rng.shuffle(order)

        for pkg, test_name in order:
            total_cases += 1
            t0 = time.monotonic()
            env = dict(os.environ, MR_RUN_SEED=str(run_seed))
            test_bin = compiled_bins[pkg]
            res = subprocess.run(
                [str(test_bin), f"-test.run=^{test_name}", "-test.count=1"],
                cwd=terminal_ui / pkg,
                env=env,
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                text=True,
                timeout=60,
            )
            dt = time.monotonic() - t0
            if dt > slowest[0]:
                slowest = (dt, f"run={run_idx} seed={run_seed} {pkg}:{test_name}")
            if res.returncode != 0:
                total_failures += 1
                info = {
                    "run": run_idx,
                    "seed": run_seed,
                    "pkg": pkg,
                    "test": test_name,
                    "order": [t for _, t in order],
                    "output": vt_verify.redact_secrets(res.stdout[-4000:]),
                }
                if first_failure is None:
                    first_failure = info
                case_dir = artifacts_root / f"run-{run_idx:04d}-{test_name}"
                case_dir.mkdir(parents=True, exist_ok=True)
                (case_dir / "case.json").write_text(
                    json.dumps(
                        {
                            "schema_version": 1,
                            "commit": vt_verify.git_commit(),
                            "go_version": vt_verify.go_version(),
                            "terminal": "go-test",
                            "test_name": f"{pkg}:{test_name}",
                            "pkg": pkg,
                            "test_filter": f"^{test_name}",
                            "seed": run_seed,
                            "run_index": run_idx,
                            "shuffled_order": [t for _, t in order],
                            "error": info["output"],
                        },
                        indent=2,
                    )
                    + "\n",
                    encoding="utf-8",
                )
                print(f"FAIL run={run_idx} seed={run_seed} {pkg}:{test_name} -> {case_dir}")

        if args.include_pty and (run_idx == 0 or (run_idx + 1) % 25 == 0):
            total_cases += 1
            t0 = time.monotonic()
            res = subprocess.run(
                ["python3", "scripts/terminal_test.py", "bin/midnight-royale", "--seed", str(run_seed), "--profiles", "truecolor"],
                cwd=terminal_ui,
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                text=True,
                timeout=60,
            )
            dt = time.monotonic() - t0
            if dt > slowest[0]:
                slowest = (dt, f"run={run_idx} seed={run_seed} tmux-pty")
            if res.returncode != 0:
                total_failures += 1
                info = {"run": run_idx, "seed": run_seed, "pkg": "pty", "test": "terminal_test", "output": res.stdout[-2000:]}
                if first_failure is None:
                    first_failure = info
                print(f"FAIL run={run_idx} seed={run_seed} tmux-pty")

        if (run_idx + 1) % max(1, args.runs // 10) == 0 or run_idx == args.runs - 1:
            print(
                f"repeat progress: {run_idx + 1}/{args.runs} runs, "
                f"{total_cases} executions, {total_failures} failures ({time.monotonic() - started:.1f}s)"
            )

    elapsed = time.monotonic() - started
    print(f"REPEAT SUMMARY: runs={args.runs} base_seed={args.seed} executions={total_cases} "
          f"failures={total_failures} elapsed={elapsed:.1f}s slowest={slowest[0]:.2f}s ({slowest[1]})")
    if first_failure is not None:
        print(f"FIRST FAILURE: run={first_failure['run']} seed={first_failure['seed']} "
              f"{first_failure['pkg']}:{first_failure['test']}")
        print(f"Artifacts saved under: {artifacts_root}")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
