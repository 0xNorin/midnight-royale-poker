package ui

import (
	"testing"

	"midnight-royale/internal/game"
)

// TestBustThenContinue guards the "lose the whole match, then Continue" flow:
// a busted player resolves to the level-result modal and Enter starts the next
// attempt. This is the level-loss counterpart to the Next-hand regression test.
func TestBustThenContinue(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 3
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.Stage = 1
	// Simulate the human busting: force the opponent to win all the chips.
	m.Game.ForceBustForFixture(game.Human)
	m.resolveLevelEnd()

	if m.Modal != "levelresult" {
		t.Fatalf("expected levelresult modal after bust, got modal=%q phase=%s", m.Modal, m.Phase)
	}
	if m.LevelTransition.Kind == 0 {
		t.Fatalf("expected a level transition to be resolved")
	}

	before := m.Stage
	m.key("enter") // Continue
	if m.Modal != "" {
		t.Fatalf("modal did not clear after Continue: %q", m.Modal)
	}
	if m.Game == nil || m.Game.Phase() == game.HandResult {
		t.Fatalf("no fresh match after Continue (stage %d->%d, phase=%v)", before, m.Stage, m.Game)
	}
}
