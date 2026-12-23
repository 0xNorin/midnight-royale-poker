package ui

import (
	"context"
	"testing"

	"midnight-royale/internal/game"
)

// driveToPendingReveal drives one real hand to a settled HandResult and leaves
// the model in the pending-reveal state (opponent's cards still hidden). It
// fails if the hand ends in a fold or never reaches a genuine showdown.
func driveToPendingReveal(t *testing.T, m *Model) {
	t.Helper()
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
	if m.Game.Result().Folded {
		t.Fatalf("hand ended in a fold; expected a genuine showdown")
	}
	if !m.opponentRevealPending {
		t.Fatalf("hand result did not enter the pending-reveal state")
	}
}

// revealModel starts a real, non-demo match suitable for reveal-delay tests.
func revealModel(t *testing.T, seed int64) *Model {
	t.Helper()
	m := fixture()
	m.Config.DeterministicSeed = seed
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	m.Stage = 1
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestContinueAbsentDuringReveal: the reveal pause must not render or enable
// any advance action.
func TestContinueAbsentDuringReveal(t *testing.T) {
	m := revealModel(t, 5)
	driveToPendingReveal(t, m)

	if got := m.actions(); len(got) != 0 {
		t.Fatalf("actions rendered during reveal = %v, want none", got)
	}
	for _, h := range m.render().Hits {
		if h.ID == "action:0" || h.ID == "action:1" {
			t.Fatalf("continue hit %q rendered during reveal", h.ID)
		}
	}
}

// TestAdvanceInputIgnoredDuringReveal: Enter, Space and a Continue click must
// all be no-ops while the reveal is pending.
func TestAdvanceInputIgnoredDuringReveal(t *testing.T) {
	m := revealModel(t, 5)
	driveToPendingReveal(t, m)

	hand := m.Hand
	phase := m.Game.Phase()

	m.key("enter")
	m.key("space")
	m.hit("action:0") // simulate the Continue click handler directly

	if !m.opponentRevealPending {
		t.Fatal("advance input cleared the pending reveal")
	}
	if m.Showdown != nil {
		t.Fatal("advance input revealed the opponent early")
	}
	if m.Hand != hand {
		t.Fatalf("advance input moved to a new hand (%d -> %d)", hand, m.Hand)
	}
	if m.Game.Phase() != phase {
		t.Fatalf("advance input changed the game phase (%s -> %s)", phase, m.Game.Phase())
	}
	if m.LevelTransition.Kind != 0 {
		t.Fatal("advance input started a level transition")
	}
}

// TestEarlyInputNotBufferedAfterReveal: an input pressed during the pause must
// be discarded, not replayed once the reveal timer fires.
func TestEarlyInputNotBufferedAfterReveal(t *testing.T) {
	m := revealModel(t, 5)
	driveToPendingReveal(t, m)
	token := m.opponentRevealToken
	hand := m.Hand

	m.key("enter") // pressed during the pause

	m.Update(opponentRevealMsg{Token: token}) // the timer fires

	if m.Showdown == nil {
		t.Fatal("reveal did not open the showdown")
	}
	if m.Showdown.ShowMine {
		t.Fatal("early Enter was buffered and toggled the result view after the reveal")
	}
	if m.Hand != hand {
		t.Fatalf("early input advanced the hand (%d -> %d)", hand, m.Hand)
	}
	if m.LevelTransition.Kind != 0 {
		t.Fatal("early input started a level transition")
	}
}

// TestResultVisibleBeforeContinueAfterReveal: the settled result must appear
// before Continue becomes available.
func TestResultVisibleBeforeContinueAfterReveal(t *testing.T) {
	m := revealModel(t, 5)
	driveToPendingReveal(t, m)

	if _, _, ok := m.settledOutcome(m.theme()); ok {
		t.Fatal("result shown before the reveal completed")
	}
	if got := m.actions(); len(got) != 0 {
		t.Fatalf("Continue rendered before the reveal completed: %v", got)
	}

	m.Update(opponentRevealMsg{Token: m.opponentRevealToken})

	if _, _, ok := m.settledOutcome(m.theme()); !ok {
		t.Fatal("result not visible after the reveal completed")
	}
	found := false
	for _, a := range m.actions() {
		if a == "Continue" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Continue not available after the reveal completed: %v", m.actions())
	}
}

// TestSingleInputAdvancesOnceAfterReveal: one valid input after the reveal
// advances exactly one hand.
func TestSingleInputAdvancesOnceAfterReveal(t *testing.T) {
	m := revealModel(t, 5)
	driveToPendingReveal(t, m)
	if m.Game.Result().MatchOver {
		t.Skip("seed ended the level; not exercising next-hand advance")
	}
	m.Update(opponentRevealMsg{Token: m.opponentRevealToken})
	if m.Showdown == nil {
		t.Fatal("reveal did not open the showdown")
	}

	beforeHand := m.Hand
	m.Action = 1 // Continue
	m.key("enter")

	if m.Showdown != nil {
		t.Fatal("showdown not cleared after Continue")
	}
	if m.Game.Phase() == game.HandResult {
		t.Fatal("Continue did not leave the hand result")
	}
	if m.Hand != beforeHand+1 {
		t.Fatalf("hand advanced %d times, want exactly 1", m.Hand-beforeHand)
	}
	if m.Game.Phase() != game.BettingBeforeDraw && m.Game.Phase() != game.Drawing {
		t.Fatalf("unexpected phase after Continue: %s", m.Game.Phase())
	}
}
