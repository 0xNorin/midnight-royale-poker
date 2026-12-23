package ui

import (
	"testing"

	"midnight-royale/internal/game"
	"midnight-royale/internal/sfx"
)

// sceneSFXModel starts a fresh non-demo match at scene 1, ready for sound
// recording, so tests can drive level transitions deterministically without
// audio hardware.
func sceneSFXModel(t *testing.T) *Model {
	t.Helper()
	m := fixture()
	m.Config.Demo = false
	m.Config.DeterministicSeed = 42
	m.progressEligible = true
	m.goScreen("intro")
	m.key("enter") // take your seat -> start the match at scene 1
	if m.Game == nil {
		t.Fatal("match did not start")
	}
	return m
}

func countSfx(log *[]string, name string) int {
	n := 0
	for _, s := range *log {
		if s == name {
			n++
		}
	}
	return n
}

// TestSceneAdvanceStinger covers scene 1->2, 2->3, 3->4 (turn-win fires exactly
// once each) and 4->5 victory (turn-win must NOT fire; the dedicated victory
// fanfare is unchanged).
func TestSceneAdvanceStinger(t *testing.T) {
	m := sceneSFXModel(t)
	log := recordSfx(m)

	steps := []struct{ stage, wantTurn int }{{1, 1}, {2, 2}, {3, 3}}
	for _, st := range steps {
		if m.Stage != st.stage {
			t.Fatalf("pre-step stage=%d want %d", m.Stage, st.stage)
		}
		m.Game.ForceBustForFixture(game.Opponent)
		m.resolveLevelEnd()
		if countSfx(log, sfx.TurnWin) != st.wantTurn {
			t.Fatalf("advance from %d: turn-win=%d want %d (log=%v)", st.stage, countSfx(log, sfx.TurnWin), st.wantTurn, *log)
		}
		if countSfx(log, sfx.Win) != 0 {
			t.Fatalf("advance from %d played victory music", st.stage)
		}
		m.applyLevelTransition()
	}

	// 4 -> 5 is victory, not a scene advance.
	if m.Stage != 4 {
		t.Fatalf("pre-victory stage=%d want 4", m.Stage)
	}
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if countSfx(log, sfx.TurnWin) != 3 {
		t.Fatalf("victory played turn-win (log=%v)", *log)
	}
	if countSfx(log, sfx.Win) != 1 {
		t.Fatalf("victory fanfare count=%d want 1", countSfx(log, sfx.Win))
	}
}

// TestSceneRegressionSound covers scene 4->3, 3->2, 2->1 (new lost fires once
// per committed backward move) and scene-1 retry (no backward move -> no lost).
func TestSceneRegressionSound(t *testing.T) {
	m := sceneSFXModel(t)
	log := recordSfx(m)
	m.Stage = 4

	steps := []struct{ stage, wantLost int }{{4, 1}, {3, 2}, {2, 3}}
	for _, st := range steps {
		m.Game.ForceBustForFixture(game.Human)
		m.resolveLevelEnd()
		if countSfx(log, sfx.Lost) != st.wantLost {
			t.Fatalf("retreat from %d: lost=%d want %d (log=%v)", st.stage, countSfx(log, sfx.Lost), st.wantLost, *log)
		}
		if countSfx(log, sfx.TurnWin) != 0 {
			t.Fatal("regression played turn-win")
		}
		m.applyLevelTransition()
	}

	// Scene 1 loss = retry with no backward transition: no lost.
	m.Game.ForceBustForFixture(game.Human)
	m.resolveLevelEnd()
	if countSfx(log, sfx.Lost) != 3 {
		t.Fatalf("scene-1 retry played lost (log=%v)", *log)
	}
}

// TestSceneSFXNoReplayOnRenderResize verifies the stinger is bound to the
// committed transition, not to rendering: repeated render/resize never replays.
func TestSceneSFXNoReplayOnRenderResize(t *testing.T) {
	m := sceneSFXModel(t)
	log := recordSfx(m)
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if countSfx(log, sfx.TurnWin) != 1 {
		t.Fatalf("turn-win=%d want 1", countSfx(log, sfx.TurnWin))
	}
	for i := 0; i < 5; i++ {
		_ = m.render()
		m.resize(104, 40)
	}
	if countSfx(log, sfx.TurnWin) != 1 {
		t.Fatalf("re-render/resize replayed turn-win (log=%v)", *log)
	}
}

// TestSceneSFXMuted verifies disabling SFX suppresses the stinger while the
// progression state still changes correctly.
func TestSceneSFXMuted(t *testing.T) {
	m := sceneSFXModel(t)
	log := recordSfx(m)
	m.SoundEffects = false
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if countSfx(log, sfx.TurnWin) != 0 {
		t.Fatalf("muted turn-win fired (log=%v)", *log)
	}
	if m.LevelTransition.Kind == 0 {
		t.Fatal("mute suppressed the level transition")
	}
	m.applyLevelTransition()
	if m.Stage != 2 {
		t.Fatalf("muted progression did not advance: stage=%d want 2", m.Stage)
	}
}
