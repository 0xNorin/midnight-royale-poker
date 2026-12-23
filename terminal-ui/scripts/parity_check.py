#!/usr/bin/env python3
"""Mandatory single-codebase parity check (`make parity`).

Verifies:
  1. Clean-room build: copies ONLY `terminal-ui/` into a fresh isolated temp
     directory (where no legacy Wish folders exist) and builds BOTH desktop
     (`midnight-royale`) and SSH (`mrssh`) from the exact same commit/module.
  2. Build identity parity: compares `--build-info` JSON from both binaries for
     identical `version`, `commit`, and `art_pack_sha256`.
  3. Strict dependency isolation:
       - desktop has ZERO Wish / SSH / sshserver dependencies
       - mrssh has ZERO local audio (`internal/audio`, `oto`, `oggvorbis`, `purego`)
         and ZERO embedded Ogg (`assets/sound`) dependencies
  4. Full gameplay, 36-opponent, 180-scene, gallery-unlock, rendered-cell,
     semantic-audio, and negative-detector Go parity suite.
  5. Negative binary parity check: proves comparing current desktop against an
     intentionally outdated 1.2.1 server identity fails closed.
"""
from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path


def check_build_info_parity(desktop_info: dict, ssh_info: dict) -> list[str]:
    errs = []
    for field in ("version", "commit", "art_pack_sha256"):
        if not desktop_info.get(field) or desktop_info.get(field) != ssh_info.get(field):
            errs.append(f"{field} mismatch: desktop={desktop_info.get(field)!r} ssh={ssh_info.get(field)!r}")
    return errs


def main() -> int:
    terminal_ui = Path(__file__).resolve().parent.parent
    version = (terminal_ui / "VERSION").read_text(encoding="utf-8").strip()
    commit = subprocess.check_output(
        ["git", "-C", str(terminal_ui.parent), "rev-parse", "--short", "HEAD"], text=True
    ).strip()
    built = "parity-check"
    ldflags = (
        f"-s -w "
        f"-X midnight-royale/internal/buildinfo.Version={version} "
        f"-X midnight-royale/internal/buildinfo.Commit={commit} "
        f"-X midnight-royale/internal/buildinfo.Built={built}"
    )

    # 1. Clean-room build without any legacy Wish directories accessible.
    with tempfile.TemporaryDirectory(prefix="mr-clean-parity-") as tmp:
        clean_ui = Path(tmp) / "terminal-ui"
        shutil.copytree(
            terminal_ui,
            clean_ui,
            ignore=shutil.ignore_patterns("bin", "dist", "build", "lab", "test-artifacts", "__pycache__", ".mrssh"),
        )
        desk_bin = clean_ui / "bin" / "midnight-royale"
        ssh_bin = clean_ui / "bin" / "mrssh"
        desk_bin.parent.mkdir(parents=True, exist_ok=True)
        env = dict(os.environ, CGO_ENABLED="0")

        subprocess.run(["go", "build", "-trimpath", "-ldflags", ldflags, "-o", str(desk_bin), "."], cwd=clean_ui, env=env, check=True)
        subprocess.run(["go", "build", "-trimpath", "-ldflags", ldflags, "-o", str(ssh_bin), "./cmd/mrssh"], cwd=clean_ui, env=env, check=True)
        print(f"clean-room build OK: desktop={desk_bin.stat().st_size:,} B, mrssh={ssh_bin.stat().st_size:,} B")

        # 2. Validate assets & compare --build-info on BOTH built binaries.
        subprocess.run([str(desk_bin), "--validate-assets"], check=True, stdout=subprocess.DEVNULL)
        subprocess.run([str(ssh_bin), "--validate-assets"], check=True, stdout=subprocess.DEVNULL)

        desk_info = json.loads(subprocess.check_output([str(desk_bin), "--build-info"], text=True))
        ssh_info = json.loads(subprocess.check_output([str(ssh_bin), "--build-info"], text=True))
        errs = check_build_info_parity(desk_info, ssh_info)
        if errs:
            raise AssertionError("build-info parity failed: " + "; ".join(errs))
        print(f"build-info parity OK: version={desk_info['version']} commit={desk_info['commit']} art={desk_info['art_pack_sha256'][:12]}")

        # Negative binary parity check: an intentionally old server (e.g. 1.2.1) MUST fail!
        old_ssh_info = dict(ssh_info, version="1.2.1", commit="15e9f7d")
        neg_errs = check_build_info_parity(desk_info, old_ssh_info)
        if len(neg_errs) < 2:
            raise AssertionError("negative parity check failed to reject outdated 1.2.1 server")
        print("negative build-info parity detector OK (rejected simulated 1.2.1/15e9f7d server)")

        # 3. Dependency isolation checks.
        desk_deps = subprocess.check_output(["go", "list", "-deps", "."], cwd=clean_ui, text=True).splitlines()
        for bad in ("charm.land/wish", "charm.land/ssh", "midnight-royale/internal/sshserver", "midnight-royale/internal/profile/sqlite", "midnight-royale/internal/profileapi", "modernc.org/sqlite"):
            if any(bad in d for d in desk_deps):
                raise AssertionError(f"desktop binary illegally depends on {bad}")
        ssh_deps = subprocess.check_output(["go", "list", "-deps", "./cmd/mrssh"], cwd=clean_ui, text=True).splitlines()
        for bad in ("midnight-royale/internal/audio", "midnight-royale/assets/sound", "ebitengine/oto", "oggvorbis", "purego"):
            if any(bad in d for d in ssh_deps):
                raise AssertionError(f"mrssh binary illegally depends on {bad}")
        print(f"dependency isolation OK: desktop_pkgs={len(desk_deps)} mrssh_pkgs={len(ssh_deps)}")

    # 4. Run Go parity suite (all 36 opponents, 180 scenes, seeded gameplay,
    #    gallery unlocks, semantic audio, and negative detectors).
    subprocess.run(
        ["go", "test", "-count=1", "-v", "./internal/sshserver", "-run", "^TestParity"],
        cwd=terminal_ui,
        check=True,
    )
    print("PARITY OK: desktop and SSH share one verified current codebase")
    return 0


if __name__ == "__main__":
    sys.exit(main())
