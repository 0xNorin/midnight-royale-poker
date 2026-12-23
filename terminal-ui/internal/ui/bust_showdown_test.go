package ui

import (
	"testing"

	"midnight-royale/internal/game"
	"midnight-royale/internal/run"
	"midnight-royale/internal/sfx"
)

// TestShowdownContinueOnBustWaitsForInspection verifies that a busting hand
// still shows the showdown result screen first, and Continue then resolves the
// level transition (rather than auto-dismissing).
func TestShowdownContinueOnBustWaitsForInspection(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 21
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	m.Stage = 1
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	// Force a bust, then drive the same presentation path a real showdown takes.
	m.Game.ForceBustForFixture(game.Opponent)
	m.syncEnginePresentation()
	m.completeOpponentReveal()
	if m.Showdown == nil || !m.Showdown.MatchOver {
		t.Fatal("bust must still open a showdown result screen for inspection")
	}
	if m.LevelTransition.Kind != 0 {
		t.Fatal("level transition resolved before Continue")
	}
	// Continue resolves the level end exactly once.
	m.Action = 1
	m.showdownActivate()
	if m.LevelTransition.Kind != run.Advance || m.LevelTransition.NextLevel != 2 {
		t.Fatalf("expected advance to level 2, got %+v", m.LevelTransition)
	}
	if m.Modal != "levelresult" {
		t.Fatalf("expected levelresult modal, got %q", m.Modal)
	}
	// A second Continue on the now-modal path must not double-advance the game.
	before := m.Stage
	m.showdownActivate()
	if m.Stage != before {
		t.Fatal("second Continue advanced twice")
	}
}

// TestShuffleSkippedOnBust verifies the showdown shuffle is suppressed when the
// result leads to a level transition.
func TestShuffleSkippedOnBust(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 22
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	m.Stage = 1
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	log := recordSfx(m)
	m.Game.ForceBustForFixture(game.Opponent)
	m.syncEnginePresentation()
	m.completeOpponentReveal()
	if m.Showdown == nil || !m.Showdown.MatchOver {
		t.Fatal("bust must open a showdown screen")
	}
	// The shuffle tick must not fire because MatchOver suppresses it.
	m.shuffleTick(m.Showdown.Token)
	for _, n := range *log {
		if n == sfx.CardShuffle {
			t.Fatal("shuffle fired on a level-ending result")
		}
	}
}
