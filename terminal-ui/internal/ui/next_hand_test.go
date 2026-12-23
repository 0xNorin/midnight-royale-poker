package ui

import (
	"context"
	"testing"

	"midnight-royale/internal/game"
)

// playHandToResult drives one real hand to a settled HandResult using the
// synchronous opponent path. The human checks/calls pre-draw, draws three, and
// checks/calls post-draw, so the hand ends in a showdown (win or loss).
func playHandToResult(t *testing.T, m *Model) {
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
			action := game.Check
			amount := 0
			for _, c := range m.Game.LegalActions(game.Human) {
				if c == game.Check || c == game.Call {
					action = c
				}
			}
			if action == game.Raise {
				amount = m.Game.MinRaiseTo(game.Human)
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

// TestNextHandAdvancesAfterWinAndLoss is a regression guard for the reported
// "New hand does nothing after a hand ends" bug. A showdown now opens a result
// screen first; Continue (the second action) advances to a fresh hand.
func TestNextHandAdvancesAfterWinAndLoss(t *testing.T) {
	seen := map[game.Player]bool{}
	for _, seed := range []int64{1, 2, 5, 7, 13} {
		m := fixture()
		m.Config.DeterministicSeed = seed
		m.Config.DisableSave = true
		m.Config.Demo = false
		m.Config.ReducedMotion = true
		if err := m.startRealMatch(); err != nil {
			t.Fatal(err)
		}
		playHandToResult(t, m)
		winner := m.Game.Result().Winner
		seen[winner] = true
		if m.Game.Result().MatchOver {
			continue // level ended; Continue leads to a level transition, not a next hand
		}
		if m.Showdown == nil {
			t.Fatalf("seed %d: showdown result screen not shown", seed)
		}

		before := m.Game.Phase()
		m.Action = 1 // Continue
		m.key("enter")
		if m.Game.Phase() == before {
			t.Fatalf("seed %d: Continue did not advance (still %s)", seed, before)
		}
		if m.Game.Phase() != game.BettingBeforeDraw && m.Game.Phase() != game.Drawing {
			t.Fatalf("seed %d: unexpected phase after Continue: %s", seed, m.Game.Phase())
		}
	}
	if !seen[game.Human] || !seen[game.Opponent] {
		t.Fatalf("seed set did not cover both win and loss: %v", seen)
	}
}

// TestNextHandViaMouseClick guards the mouse path for the same control.
func TestNextHandViaMouseClick(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 5
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	playHandToResult(t, m)
	if m.Game.Result().MatchOver {
		t.Skip("seed ended the level; not exercising Continue")
	}
	if m.Showdown == nil {
		t.Fatal("showdown result screen not shown")
	}
	click(m, findHit(t, m, "action:1")) // Continue
	if m.Game.Phase() == game.HandResult {
		t.Fatalf("mouse Continue did not advance; model phase=%s", m.Phase)
	}
}
