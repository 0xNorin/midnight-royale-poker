package game

import (
	"errors"
	"testing"
)

func testGame(t *testing.T) *Game {
	t.Helper()
	g, err := New(DefaultConfig(), NewSeededRNG(7))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.StartHand(); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestSeededShuffleIsDeterministicAndDealsUniqueCards(t *testing.T) {
	one, err := ShuffledDeck(NewSeededRNG(42))
	if err != nil {
		t.Fatal(err)
	}
	two, _ := ShuffledDeck(NewSeededRNG(42))
	if len(one) != 52 || len(two) != 52 {
		t.Fatal("not a standard deck")
	}
	seen := map[Card]bool{}
	for i, card := range one {
		if seen[card] {
			t.Fatalf("duplicate %s", card)
		}
		seen[card] = true
		if card != two[i] {
			t.Fatal("seeded shuffle is not deterministic")
		}
	}
}

func TestHandMovesThroughBetDrawBetShowdown(t *testing.T) {
	g := testGame(t)
	token := g.Token()
	if g.Phase() != BettingBeforeDraw || g.Actor() != Human || g.Pot() != 50 {
		t.Fatalf("bad opening snapshot: %+v", g.Snapshot(Human))
	}
	mustAct(t, g, Human, Check, 0, token)
	mustAct(t, g, Opponent, Check, 0, token)
	if g.Phase() != Drawing || g.Actor() != Human {
		t.Fatalf("did not enter draw: %+v", g.Snapshot(Human))
	}
	mustDraw(t, g, Human, []int{0, 1, 2, 3, 4}, token)
	mustDraw(t, g, Opponent, []int{0, 1, 2, 3, 4}, token)
	if g.Phase() != BettingAfterDraw || g.Actor() != Human {
		t.Fatalf("did not enter second betting: %+v", g.Snapshot(Human))
	}
	mustAct(t, g, Human, Check, 0, token)
	mustAct(t, g, Opponent, Check, 0, token)
	if g.Phase() != HandResult || !g.Result().Settled {
		t.Fatalf("showdown not settled: %+v", g.Result())
	}
	if g.TotalChips() != 1000 {
		t.Fatalf("chips not conserved: %d", g.TotalChips())
	}
}

func TestDrawRejectsMoreThanFiveCards(t *testing.T) {
	g := testGame(t)
	token := g.Token()
	mustAct(t, g, Human, Check, 0, token)
	mustAct(t, g, Opponent, Check, 0, token)
	if err := g.Draw(Human, []int{0, 1, 2, 3, 4, 0}, token); !errors.Is(err, ErrDrawLimit) {
		t.Fatalf("six-card draw = %v", err)
	}
}

func TestFoldSettlesOnceAndStaleTokenCannotAct(t *testing.T) {
	g := testGame(t)
	token := g.Token()
	mustAct(t, g, g.Actor(), Bet, 50, token)
	folder := g.Actor()
	mustAct(t, g, folder, Fold, 0, token)
	before := g.Stacks()
	if g.Phase() != HandResult || g.Result().Winner != Other(folder) {
		t.Fatalf("fold result %+v", g.Result())
	}
	if err := g.Act(folder, Fold, 0, token); !errors.Is(err, ErrPhase) {
		t.Fatalf("repeat settlement action = %v", err)
	}
	if g.Stacks() != before || g.TotalChips() != 1000 {
		t.Fatal("fold settled twice or lost chips")
	}
	if err := g.NextHand(); err != nil {
		t.Fatal(err)
	}
	if err := g.Act(g.Actor(), Check, 0, token); !errors.Is(err, ErrStaleAction) {
		t.Fatalf("stale token = %v", err)
	}
}

func TestNoLimitBetMinRaiseAndCall(t *testing.T) {
	g := testGame(t)
	token := g.Token()
	mustAct(t, g, Human, Bet, 50, token)
	mustAct(t, g, Opponent, Raise, 150, token)
	mustAct(t, g, Human, Raise, 300, token)
	mustAct(t, g, Opponent, Call, 0, token)
	if g.Phase() != Drawing {
		t.Fatal("round did not finish after call")
	}
	if g.Pot() != 650 {
		t.Fatalf("pot = %d, want 650", g.Pot())
	}
	if g.TotalChips() != 1000 {
		t.Fatalf("chips not conserved: %d", g.TotalChips())
	}
}

func TestBetBelowMinimumIsRejected(t *testing.T) {
	g := testGame(t)
	token := g.Token()
	if err := g.Act(Human, Bet, 25, token); !errors.Is(err, ErrBelowMinBet) {
		t.Fatalf("below-min bet = %v", err)
	}
	if err := g.Act(Human, Bet, 1000, token); !errors.Is(err, ErrBetRange) {
		t.Fatalf("over-stack bet = %v", err)
	}
}

func TestRaiseBelowMinimumIsRejected(t *testing.T) {
	g := testGame(t)
	token := g.Token()
	mustAct(t, g, Human, Bet, 100, token)
	if err := g.Act(Opponent, Raise, 120, token); !errors.Is(err, ErrBelowMinRaise) {
		t.Fatalf("short raise (not all-in) = %v", err)
	}
}

func TestShortAllInCallReturnsUnmatchedExcess(t *testing.T) {
	cfg := DefaultConfig()
	cfg.StartingStack = 120
	g, err := New(cfg, NewSeededRNG(2))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.StartHand(); err != nil {
		t.Fatal(err)
	}
	token := g.Token()
	// Human opens big; opponent (short stack) raises all-in; human calls.
	mustAct(t, g, Human, Bet, 50, token)
	mustAct(t, g, Opponent, Raise, g.MaxCommitTo(Opponent), token)
	mustAct(t, g, Human, Call, 0, token)
	for _, stack := range g.Stacks() {
		if stack < 0 {
			t.Fatal("negative stack")
		}
	}
	if g.RoundContributions()[0] != g.RoundContributions()[1] {
		t.Fatalf("unmatched excess not returned: stacks=%v pot=%d round=%v", g.Stacks(), g.Pot(), g.RoundContributions())
	}
	if g.TotalChips() != 240 {
		t.Fatalf("chips not conserved: %d", g.TotalChips())
	}
}

func TestSplitPotOddChipGoesToNonDealer(t *testing.T) {
	g := testGame(t)
	g.forceForTest(mustHand(t, "As Kh Qd Jc 9s"), mustHand(t, "Ah Ks Qc Jd 9h"), 11)
	before := g.Stacks()
	g.settleShowdown()
	if !g.Result().Tie {
		t.Fatal("equal ranks did not split")
	}
	odd := NonDealer(g.Dealer())
	got := g.Stacks()
	if got[odd] != before[odd]+6 || got[Other(odd)] != before[Other(odd)]+5 || g.TotalChips() != 1000 {
		t.Fatalf("odd chip rule failed: before=%v after=%v dealer=%v", before, got, g.Dealer())
	}
}

func TestDrawNeverReusesDiscardAndRejectsRepeatedIndex(t *testing.T) {
	g := testGame(t)
	token := g.Token()
	mustAct(t, g, Human, Check, 0, token)
	mustAct(t, g, Opponent, Check, 0, token)
	player := g.Actor()
	old := g.Hand(player)
	if err := g.Draw(player, []int{1, 1}, token); !errors.Is(err, ErrDrawIndex) {
		t.Fatalf("repeated index = %v", err)
	}
	mustDraw(t, g, player, []int{0, 1, 2}, token)
	newHand := g.Hand(player)
	for _, discard := range old[:3] {
		for _, replacement := range newHand {
			if discard == replacement {
				t.Fatalf("discard %s returned during same hand", discard)
			}
		}
	}
	if !g.CardsUnique() {
		t.Fatal("duplicate card across live hands/deck/discards")
	}
}

func TestSecondExchangeInSameHandIsRejected(t *testing.T) {
	g := testGame(t)
	token := g.Token()
	mustAct(t, g, Human, Check, 0, token)
	mustAct(t, g, Opponent, Check, 0, token)
	mustDraw(t, g, Human, []int{0, 1}, token)
	// Human already drew; a second draw must fail even if the other player acts first.
	if err := g.Draw(Human, []int{2}, token); !errors.Is(err, ErrTurn) {
		t.Fatalf("second exchange = %v (want ErrTurn or ErrPhase)", err)
	}
}

func mustAct(t *testing.T, g *Game, p Player, action Action, amount int, token uint64) {
	t.Helper()
	if err := g.Act(p, action, amount, token); err != nil {
		t.Fatalf("%v %v(%d): %v; legal=%v state=%+v", p, action, amount, err, g.LegalActions(p), g.Snapshot(p))
	}
}

func mustDraw(t *testing.T, g *Game, p Player, indexes []int, token uint64) {
	t.Helper()
	if err := g.Draw(p, indexes, token); err != nil {
		t.Fatalf("draw %v %v: %v", p, indexes, err)
	}
}

func (g *Game) forceForTest(human, opponent [5]Card, pot int) {
	delta := pot - g.pot
	g.stacks[g.dealer] -= delta
	g.pot = pot
	g.hands[Human] = human
	g.hands[Opponent] = opponent
	g.phase = Showdown
	g.settled = false
}
