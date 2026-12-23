package ui

import (
	"context"
	"slices"
	"testing"

	"midnight-royale/internal/game"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/run"
)

// oppBust advances the model through one opponent-bust via the dev fixture:
// force the bust, resolve the level end, then apply the pending transition
// (the modal Continue).
func oppBust(t *testing.T, m *Model) {
	t.Helper()
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if m.Modal != "levelresult" {
		t.Fatalf("expected levelresult modal, got %q (phase=%s stage=%d)", m.Modal, m.Phase, m.Stage)
	}
	m.applyLevelTransition()
	if m.Modal != "" {
		t.Fatalf("modal did not clear: %q", m.Modal)
	}
}

// TestFullProgressionOneToFive verifies the complete deterministic progression
// 1 -> 2 -> 3 -> 4 -> victory image 5, with a fresh 500-chip match (ante
// posted) at each playable level.
func TestFullProgressionOneToFive(t *testing.T) {
	m := fixture()
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Stage = 1
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	for next := 2; next <= 4; next++ {
		oppBust(t, m)
		if m.Stage != next {
			t.Fatalf("advance: stage=%d want %d", m.Stage, next)
		}
		if m.Game == nil || m.Game.Phase() == game.HandResult || m.Game.Phase() == game.MatchResult {
			t.Fatalf("advance to %d: no fresh match", next)
		}
		// A fresh level starts at 500 each; the first hand's ante (25 each)
		// is already posted, so the observable stacks are 475 / 475.
		if m.Game.Stacks()[game.Human] != 475 || m.Game.Stacks()[game.Opponent] != 475 {
			t.Fatalf("advance to %d: stacks not reset+ante: %v", next, m.Game.Stacks())
		}
	}
	// Level 4 -> victory image 5.
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if m.Modal != "victory" || m.Stage != 5 || m.Phase != "victory" {
		t.Fatalf("victory: modal=%q stage=%d phase=%s", m.Modal, m.Stage, m.Phase)
	}
}

// TestPlayerRegressionAndLevelOneRetry verifies the player-bust transitions.
func TestPlayerRegressionAndLevelOneRetry(t *testing.T) {
	// Player bust on level 2 -> retreat to 1.
	m := fixture()
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Stage = 2
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.Game.ForceBustForFixture(game.Human)
	m.resolveLevelEnd()
	if m.LevelTransition.Kind != run.Retreat || m.LevelTransition.NextLevel != 1 {
		t.Fatalf("retreat: %+v", m.LevelTransition)
	}
	m.applyLevelTransition()
	if m.Stage != 1 {
		t.Fatalf("retreat stage=%d want 1", m.Stage)
	}

	// Player bust on level 1 -> free retry (stay 1).
	m.Game.ForceBustForFixture(game.Human)
	m.resolveLevelEnd()
	if m.LevelTransition.Kind != run.Retry || m.LevelTransition.NextLevel != 1 {
		t.Fatalf("retry: %+v", m.LevelTransition)
	}
	m.applyLevelTransition()
	if m.Stage != 1 {
		t.Fatalf("retry stage=%d want 1", m.Stage)
	}
}

// TestRepeatedContinueDoesNotDoubleAdvance guards the reported "repeated
// Continue" hazard: once a level transition is applied, a second Continue (or
// Esc) on the now-cleared modal must not advance a second time.
func TestRepeatedContinueDoesNotDoubleAdvance(t *testing.T) {
	m := fixture()
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Stage = 2
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if m.LevelTransition.Kind != run.Advance || m.LevelTransition.NextLevel != 3 {
		t.Fatalf("expected advance to 3: %+v", m.LevelTransition)
	}
	m.key("enter") // modal Continue -> applyLevelTransition
	if m.Stage != 3 {
		t.Fatalf("first Continue: stage=%d want 3", m.Stage)
	}
	// The transition is now consumed; a second Enter must not double-advance.
	m.key("enter")
	if m.Stage != 3 {
		t.Fatalf("second Continue double-advanced to stage %d", m.Stage)
	}
}

// playHandAggressive drives one real hand with an all-in-or-call human strategy
// that never folds, so one side busts quickly. Uses the synchronous opponent
// path and returns once the hand reaches HandResult.
func playHandAggressive(t *testing.T, m *Model) {
	t.Helper()
	defer m.completeOpponentReveal()
	for steps := 0; m.Game.Phase() != game.HandResult && steps < 80; steps++ {
		if m.Game.Actor() == game.Opponent {
			if err := m.applyOpponentDecision(context.Background()); err != nil {
				t.Fatalf("opponent step %d: %v", steps, err)
			}
			continue
		}
		switch m.Game.Phase() {
		case game.BettingBeforeDraw, game.BettingAfterDraw:
			legal := m.Game.LegalActions(game.Human)
			action, amount := game.Call, 0
			if slices.Contains(legal, game.Bet) {
				action, amount = game.Bet, m.Game.MaxCommitTo(game.Human)
			} else if slices.Contains(legal, game.Raise) {
				action, amount = game.Raise, m.Game.MaxCommitTo(game.Human)
			}
			if err := m.applyHumanAction(action, amount); err != nil {
				t.Fatalf("human bet: %v", err)
			}
		case game.Drawing:
			if err := m.applyHumanDraw([]int{0, 1, 2}); err != nil {
				t.Fatalf("human draw: %v", err)
			}
		}
	}
	if m.Game.Phase() != game.HandResult {
		t.Fatalf("did not reach hand result: phase=%s", m.Game.Phase())
	}
}

// TestRealHandOpponentBustAdvancesLevel exercises the real hand path to a
// genuine opponent bust (aggressive all-in human, seeded) and verifies the full
// transition: showdown inspection -> Continue -> level-result -> Continue
// advances exactly one level and starts a fresh match.
func TestRealHandOpponentBustAdvancesLevel(t *testing.T) {
	for _, seed := range []int64{1, 2, 3, 5, 7, 11, 13, 17, 19, 23} {
		m := fixture()
		m.Config.DeterministicSeed = seed
		m.Config.DisableSave = true
		m.Config.Demo = false
		m.progressEligible = true // explicit seeded real-game progression fixture
		m.Config.ReducedMotion = true
		m.Stage = 2
		if err := m.startRealMatch(); err != nil {
			t.Fatal(err)
		}
		busted := false
		for hand := 0; hand < 20 && !busted; hand++ {
			playHandAggressive(t, m)
			if m.Game.Result().MatchOver {
				busted = true
				break
			}
			// Ordinary hand end: continue to the next hand (showdown or fold).
			if m.Showdown != nil {
				m.Action = 1
				m.showdownActivate()
			} else {
				m.activateRealGame() // fold result -> next hand
			}
			if m.Game.Phase() == game.HandResult || m.Game.Phase() == game.MatchResult {
				t.Fatalf("seed %d hand %d: Continue did not advance", seed, hand)
			}
		}
		if !busted {
			continue
		}
		if m.Game.Result().Winner == game.Opponent {
			continue // human busted: retreat path, not the advance under test
		}
		if m.Showdown == nil || !m.Showdown.MatchOver {
			t.Fatalf("seed %d: opponent bust must open showdown", seed)
		}
		m.Action = 1
		m.showdownActivate()
		if m.LevelTransition.Kind != run.Advance || m.LevelTransition.NextLevel != 3 {
			t.Fatalf("seed %d: expected advance to 3, got %+v", seed, m.LevelTransition)
		}
		if m.Modal != "levelresult" {
			t.Fatalf("seed %d: expected levelresult modal, got %q", seed, m.Modal)
		}
		if got := m.Save.Character(progress.GrandRivieraHotel, "amy").EarnedImages; !slices.Equal(got, []int{3}) {
			t.Fatalf("seed %d: genuine opponent bust earned %v, want image 3", seed, got)
		}
		m.applyLevelTransition()
		if m.Stage != 3 {
			t.Fatalf("seed %d: stage did not advance to 3: %d", seed, m.Stage)
		}
		if m.Game == nil || m.Game.Phase() == game.HandResult {
			t.Fatalf("seed %d: no fresh match at level 3", seed)
		}
		return // a genuine opponent-bust advance was verified
	}
	t.Skip("no seed produced an opponent bust with the aggressive all-in human")
}
