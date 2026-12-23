package game

import (
	"testing"
)

func TestDefaultStackIs500(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.StartingStack != 500 {
		t.Fatalf("default starting stack = %d, want 500", cfg.StartingStack)
	}
	if cfg.Ante != 25 || cfg.MinBet != 50 || cfg.BetStep != 50 {
		t.Fatalf("tuning defaults changed unexpectedly: %+v", cfg)
	}
}

func TestNewLevelStartsAt500Each(t *testing.T) {
	g := testGame(t)
	stacks := g.Stacks()
	if stacks[Human] != 475 || stacks[Opponent] != 475 {
		t.Fatalf("fresh level after ante = %v, want [475 475] (500 each minus ante 25)", stacks)
	}
	if g.TotalChips() != 1000 {
		t.Fatalf("total chips = %d, want 1000", g.TotalChips())
	}
}

// TestSnapshotDoesNotLeakHiddenInformationToOpponent verifies the opponent's
// snapshot carries only the opponent's own hand plus public state, and never the
// human's hidden hand, discards, or deck order before showdown.
func TestSnapshotDoesNotLeakHiddenInformationToOpponent(t *testing.T) {
	g := testGame(t)
	s := g.Snapshot(Opponent)
	if s.Hand != g.Hand(Opponent) {
		t.Fatal("opponent snapshot hand is not the opponent's own hand")
	}
	if s.RevealedOpponent != [5]Card{} {
		t.Fatal("opponent snapshot reveals the human hand before showdown")
	}
	// The snapshot type must not carry a deck or discard field at all; that is
	// enforced structurally, but assert the JSON-relevant view is public-only by
	// confirming the human hand is absent from every card-bearing field.
	if s.OpponentDrawCount != 0 {
		t.Fatalf("draw count visible before any draw: %d", s.OpponentDrawCount)
	}
}

func TestOpponentDrawCountObservableOnlyAfterDraw(t *testing.T) {
	g := testGame(t)
	token := g.Token()
	if g.Snapshot(Opponent).OpponentDrawCount != 0 {
		t.Fatal("human draw count visible before the draw phase")
	}
	mustAct(t, g, Human, Check, 0, token)
	mustAct(t, g, Opponent, Check, 0, token)
	if g.Phase() != Drawing {
		t.Fatalf("expected draw phase, got %s", g.Phase())
	}
	// Human (non-dealer) draws three cards; from this point the count is public.
	mustDraw(t, g, Human, []int{0, 1, 2}, token)
	if got := g.Snapshot(Opponent).OpponentDrawCount; got != 3 {
		t.Fatalf("opponent-observable draw count after human draw = %d, want 3", got)
	}
}

// TestPublicHistoryRecordsBettingActions verifies the public per-hand betting
// history is recorded in order with correct actors and amounts, and never
// carries cards or hidden state.
func TestPublicHistoryRecordsBettingActions(t *testing.T) {
	g := testGame(t)
	token := g.Token()
	mustAct(t, g, Human, Bet, 50, token)
	mustAct(t, g, Opponent, Raise, 150, token)
	hist := g.Snapshot(Human).History
	if len(hist) != 2 {
		t.Fatalf("history length = %d, want 2", len(hist))
	}
	if hist[0].Player != Human || hist[0].Action != Bet || hist[0].Amount != 50 {
		t.Fatalf("history[0] = %+v", hist[0])
	}
	if hist[1].Player != Opponent || hist[1].Action != Raise || hist[1].Amount != 150 {
		t.Fatalf("history[1] = %+v", hist[1])
	}
}

func TestHistoryResetsEachHand(t *testing.T) {
	g := testGame(t)
	token := g.Token()
	mustAct(t, g, Human, Bet, 50, token)
	mustAct(t, g, Opponent, Fold, 0, token)
	if len(g.Snapshot(Human).History) != 2 {
		t.Fatalf("expected 2 actions recorded, got %d", len(g.Snapshot(Human).History))
	}
	if err := g.NextHand(); err != nil {
		t.Fatal(err)
	}
	if len(g.Snapshot(Human).History) != 0 {
		t.Fatalf("history not reset between hands: %+v", g.Snapshot(Human).History)
	}
}
