"""Confirm targeted regressions fail the expected test without editing the checkout."""
import json
from pathlib import Path
import subprocess
import tempfile


def probe(source, original, broken, test, pkg=None):
    path = Path(source).resolve()
    text = path.read_text()
    if text.count(original) != 1:
        raise RuntimeError(f"update mutation for {source} (count={text.count(original)})")
    target_pkg = pkg or ("./" + str(Path(source).parent))
    with tempfile.TemporaryDirectory() as root:
        mutant = Path(root, "mutant.go")
        mutant.write_text(text.replace(original, broken))
        overlay = Path(root, "overlay.json")
        overlay.write_text(json.dumps({"Replace": {str(path): str(mutant)}}))
        result = subprocess.run(
            ["go", "test", "-count=1", "-overlay", str(overlay), target_pkg, "-run", "^" + test + "$"],
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            timeout=90,
        )
        if result.returncode != 1 or f"--- FAIL: {test}" not in result.stdout:
            raise RuntimeError(f"mutation not detected by {test}\n{result.stdout}")
        print(f"OK  {test:40s} detected: {broken!r}")


if __name__ == "__main__":
    # Original four core regressions
    probe("internal/game/eval.go", "straightHigh = 5", "straightHigh = 14", "TestReferenceBoundaries")
    probe("internal/game/game.go", "g.pot += amount", "g.pot += amount + 1", "TestRandomMatches")
    probe("internal/ui/render.go", "g.ArtY, a, scroll, g.ArtH", "g.ArtY, a, scroll+1, g.ArtH", "TestGoldenFrames")
    probe("internal/progress/progress.go", "return ErrUnsafeOverwrite", "return nil", "FuzzSave")

    # New harness regression probes: broken scroll, missing resize, wrong color
    # profile, duplicate sound event, and synthetic cross-session leakage.
    probe("internal/ui/interaction.go", "m.Scroll += delta", "m.Scroll += 0 * delta", "TestScrollContractExplicit")
    probe("internal/ui/model.go", "m.W = max(1, w)\n\tm.H = max(1, h)", "m.W = 104\n\tm.H = 40", "TestResizeContractExplicit")
    probe("internal/ui/harness_test.go", "tea.WithColorProfile(tc.profile)", "tea.WithColorProfile(colorprofile.ANSI)", "TestEdgeViewportsAndProfiles")
    probe("internal/ui/presentation.go", "m.Audio.Play(name)", "m.Audio.Play(name); m.Audio.Play(name)", "TestAudioEventSemanticsAndMute")
    probe("internal/ui/model.go", "c := &Assets{Intro: a.Intro}", "return a; c := &Assets{Intro: a.Intro}", "TestAssetsCloneIsIndependent")
    probe("internal/ui/harness_test.go", "accB := &adultContentAccessFixture{}", "accB := accA", "TestCrossSessionSyntheticIsolation")

    # SSH server & optional local-audio regression probes: color profile downgrade,
    # single-use pair code reuse, and duplicate audio sequence deduplication.
    probe("internal/sshserver/server.go", "tea.WithColorProfile(s.profile)", "tea.WithColorProfile(colorprofile.ANSI)", "TestMenuAndRealSSHPlaythrough")
    probe("internal/sshaudio/bridge.go", "if matched.closed || matched.paired || matched.pairLocked || now.After(matched.pairExpires) {", "if matched.closed && !now.IsZero() {", "TestPairingSecurityAndRevocation")
    probe("internal/sshaudio/client.go", "if ev.Seq > 0 && ev.Seq <= r.lastSeq && ev.Type != \"sync\" && ev.Type != \"revoke\" {", "if false {", "TestTwoSimultaneousPlayersIsolationMusicSyncMuteAndDedup")
