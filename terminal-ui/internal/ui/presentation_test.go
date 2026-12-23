package ui

import (
	"context"
	"strings"
	"testing"

	"midnight-royale/internal/game"
	"midnight-royale/internal/sfx"
)

// recordSfx installs a hook that captures sound-event names for assertion.
func recordSfx(m *Model) *[]string {
	var log []string
	m.sfxHook = func(name string) { log = append(log, name) }
	return &log
}

// driveToHumanDraw completes the first betting round so the human reaches the
// draw phase. It mirrors playHandToResult's synchronous engine driving.
func driveToHumanDraw(t *testing.T, m *Model) {
	t.Helper()
	for steps := 0; steps < 40 && !(m.Game.Phase() == game.Drawing && m.Game.Actor() == game.Human); steps++ {
		if m.Game.Actor() == game.Opponent {
			if err := m.applyOpponentDecision(context.Background()); err != nil {
				t.Fatalf("opponent step %d: %v", steps, err)
			}
			continue
		}
		action := game.Check
		for _, c := range m.Game.LegalActions(game.Human) {
			if c == game.Check || c == game.Call {
				action = c
			}
		}
		if err := m.applyHumanAction(action, 0); err != nil {
			t.Fatalf("human step %d: %v", steps, err)
		}
	}
	if m.Game.Phase() != game.Drawing || m.Game.Actor() != game.Human {
		t.Fatalf("did not reach human draw: phase=%s actor=%v", m.Game.Phase(), m.Game.Actor())
	}
}

// TestInitialDealRevealsLeftToRight verifies the 5 card backs reveal in order.
func TestInitialDealRevealsLeftToRight(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 1
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = false
	log := recordSfx(m)
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	if !m.dealReveal || m.dealRevealed != 0 {
		t.Fatalf("deal reveal not started: pending=%v revealed=%d", m.dealReveal, m.dealRevealed)
	}
	// All five cards face-down at the start.
	for i := 0; i < 5; i++ {
		if !m.cardFaceDown(i) {
			t.Fatalf("card %d should start face-down", i)
		}
	}
	// Five ticks reveal one card each, left to right.
	for step := 1; step <= 5; step++ {
		m.dealTick()
		if m.dealRevealed != step {
			t.Fatalf("after tick %d: revealed=%d", step, m.dealRevealed)
		}
		for i := 0; i < 5; i++ {
			if m.cardFaceDown(i) != (i >= m.dealRevealed) {
				t.Fatalf("step %d card %d facedown=%v", step, i, m.cardFaceDown(i))
			}
		}
	}
	if m.dealReveal {
		t.Fatal("deal reveal did not complete")
	}
	// One slide sound per revealed card.
	if n := len(*log); n != 5 {
		t.Fatalf("expected 5 slide sounds, got %d: %v", n, *log)
	}
	for _, name := range *log {
		if name != sfx.CardSlide {
			t.Fatalf("expected only slide sounds, got %s", name)
		}
	}
}

// TestEnterSkipsDealRevealWithoutConfirmingBet verifies Enter reveals all
// remaining cards immediately and cannot also confirm a bet.
func TestEnterSkipsDealRevealWithoutConfirmingBet(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 2
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = false
	log := recordSfx(m)
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	if m.Game.Phase() != game.BettingBeforeDraw {
		t.Fatalf("unexpected phase before skip: %s", m.Game.Phase())
	}
	before := m.Game.Token()
	potBefore := m.Game.Pot()
	m.key("enter") // reveal-all skip, not a bet
	if m.dealReveal || m.dealRevealed != 5 {
		t.Fatalf("skip did not reveal all: pending=%v revealed=%d", m.dealReveal, m.dealRevealed)
	}
	if m.Game.Phase() != game.BettingBeforeDraw || m.Game.Token() != before || m.Game.Pot() != potBefore {
		t.Fatal("Enter leaked through to a bet/action")
	}
	for _, name := range *log {
		if name == sfx.CardSlide {
			t.Fatalf("skip produced a slide burst: %v", *log)
		}
	}
}

// TestReducedMotionDealsImmediately verifies reduced motion shows cards at once.
func TestReducedMotionDealsImmediately(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 3
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	log := recordSfx(m)
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	if m.dealReveal || m.dealRevealed != 5 {
		t.Fatalf("reduced motion still revealing: pending=%v revealed=%d", m.dealReveal, m.dealRevealed)
	}
	for i := 0; i < 5; i++ {
		if m.cardFaceDown(i) {
			t.Fatalf("reduced motion card %d still face-down", i)
		}
	}
	if len(*log) != 1 || (*log)[0] != sfx.CardSlide {
		t.Fatalf("reduced motion should play exactly one slide, got %v", *log)
	}
}

// TestExchangeRevealsOnlyReplacementsInOrder drives a draw and asserts retained
// cards stay visible while replacements flip left to right.
func TestExchangeRevealsOnlyReplacementsInOrder(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 4
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = false
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.dealReveal = false // clear the initial deal so it doesn't mask the exchange
	driveToHumanDraw(t, m)
	log := recordSfx(m)
	if err := m.applyHumanDraw([]int{3, 1}); err != nil { // exchanged slots 1 and 3
		t.Fatal(err)
	}
	if !m.revealPending || len(m.revealOrder) != 2 || m.revealOrder[0] != 1 || m.revealOrder[1] != 3 {
		t.Fatalf("bad reveal setup: pending=%v order=%v", m.revealPending, m.revealOrder)
	}
	// Retained cards (0,2,4) are never face-down.
	for _, i := range []int{0, 2, 4} {
		if m.cardFaceDown(i) {
			t.Fatalf("retained card %d should stay face-up", i)
		}
	}
	if !m.cardFaceDown(1) || !m.cardFaceDown(3) {
		t.Fatal("replacements should start face-down")
	}
	m.Update(revealMsg{})
	if m.cardFaceDown(1) {
		t.Fatal("slot 1 should reveal first")
	}
	if !m.cardFaceDown(3) {
		t.Fatal("slot 3 should still be face-down after first tick")
	}
	m.Update(revealMsg{})
	if m.cardFaceDown(1) || m.cardFaceDown(3) || m.revealPending {
		t.Fatal("all replacements should be revealed after second tick")
	}
	if len(*log) != 2 {
		t.Fatalf("expected 2 slide sounds, got %d: %v", len(*log), *log)
	}
}

// TestZeroCardExchangeHasNoAnimationOrSound verifies "keep all" is silent.
func TestZeroCardExchangeHasNoAnimationOrSound(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 5
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = false
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.dealReveal = false
	driveToHumanDraw(t, m)
	log := recordSfx(m)
	if err := m.applyHumanDraw(nil); err != nil {
		t.Fatal(err)
	}
	if m.revealPending {
		t.Fatal("zero-card exchange should not animate")
	}
	if len(*log) != 0 {
		t.Fatalf("zero-card exchange produced sound: %v", *log)
	}
}

// TestReducedMotionExchangeImmediate verifies reduced-motion exchange is
// immediate with at most one slide sound.
func TestReducedMotionExchangeImmediate(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 6
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	driveToHumanDraw(t, m)
	log := recordSfx(m)
	if err := m.applyHumanDraw([]int{0, 1}); err != nil {
		t.Fatal(err)
	}
	if m.revealPending {
		t.Fatal("reduced-motion exchange should not animate")
	}
	if len(*log) != 1 || (*log)[0] != sfx.CardSlide {
		t.Fatalf("reduced-motion exchange should play one slide, got %v", *log)
	}
}

// TestShowdownShowsOpponentHandAndToggles drives a full hand and asserts the
// result screen shows the opponent's hand, toggles to the player's, and plays
// card-place exactly once.
func TestShowdownShowsOpponentHandAndToggles(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 7
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	log := recordSfx(m)
	playHandToResult(t, m)
	if m.Showdown == nil {
		t.Fatal("showdown screen not shown")
	}
	if m.Showdown.ShowMine {
		t.Fatal("showdown should default to the opponent's hand")
	}
	if m.Showdown.OppHand != m.Game.Hand(game.Opponent) || m.Showdown.HumanHand != m.Game.Hand(game.Human) {
		t.Fatal("showdown snapshot diverged from engine hands")
	}
	// card-place fires once when the opponent hand appears.
	n := 0
	for _, name := range *log {
		if name == sfx.CardPlace {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("expected one card-place, got %d in %v", n, *log)
	}
	// Toggle to player's hand and back: no new sound, no progression.
	m.Action = 0
	m.showdownActivate()
	if !m.Showdown.ShowMine {
		t.Fatal("toggle did not switch to player's hand")
	}
	m.showdownActivate()
	if m.Showdown.ShowMine {
		t.Fatal("toggle did not switch back")
	}
	// Continue advances exactly once.
	before := m.Game.Token()
	m.Action = 1
	m.showdownActivate()
	if m.Showdown != nil {
		t.Fatal("Continue did not clear the showdown screen")
	}
	if m.Game.Token() == before || m.Game.Phase() == game.HandResult {
		t.Fatal("Continue did not advance to a fresh hand")
	}
}

// TestShowdownWinLossCoverage exercises win and loss with dynamic names.
func TestShowdownWinLossCoverage(t *testing.T) {
	outcomes := map[string]bool{}
	for _, seed := range []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10} {
		m := fixture()
		m.Config.DeterministicSeed = seed
		m.Config.DisableSave = true
		m.Config.Demo = false
		m.Config.ReducedMotion = true
		if err := m.startRealMatch(); err != nil {
			t.Fatal(err)
		}
		playHandToResult(t, m)
		if m.Showdown == nil {
			t.Fatalf("seed %d: no showdown", seed)
		}
		if m.Showdown.Tie {
			outcomes["tie"] = true
		} else if m.Showdown.Winner == game.Human {
			outcomes["win"] = true
		} else {
			outcomes["loss"] = true
		}
		if m.Showdown.OppHand == [5]game.Card{} {
			t.Fatalf("seed %d: opponent hand empty", seed)
		}
	}
	if !outcomes["win"] || !outcomes["loss"] {
		t.Fatalf("did not cover win and loss: %v", outcomes)
	}
}

// TestFoldDoesNotRevealOpponentHand verifies a fold keeps hidden cards hidden.
func TestFoldDoesNotRevealOpponentHand(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 11
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	// Human is non-dealer (acts first). Force the opponent to bet, then the
	// human folds, via direct engine calls to reach a fold deterministically.
	tok := m.Game.Token()
	if err := m.Game.Act(game.Human, game.Check, 0, tok); err != nil {
		t.Fatal(err)
	}
	if err := m.Game.Act(game.Opponent, game.Bet, m.Game.MinBet(), tok); err != nil {
		t.Fatal(err)
	}
	if err := m.Game.Act(game.Human, game.Fold, 0, tok); err != nil {
		t.Fatal(err)
	}
	if m.Game.Phase() != game.HandResult || !m.Game.Result().Folded {
		t.Fatalf("expected settled fold, got %+v", m.Game.Result())
	}
	m.syncEnginePresentation()
	if m.Showdown != nil {
		t.Fatal("fold must not open a showdown screen")
	}
	// The fold result view must not render a showdown heading or opponent hand.
	view := m.View().Content
	if containsAny(view, "'S HAND", "YOUR HAND") {
		t.Fatal("fold result rendered a showdown hand heading")
	}
}

// TestShuffleAfterShowdownThenCancelOnContinue verifies the post-showdown
// shuffle fires once and is canceled/not-replayed on early Continue.
func TestShuffleAfterShowdownThenCancelOnContinue(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 12
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	log := recordSfx(m)
	playHandToResult(t, m)
	if m.Showdown == nil {
		t.Fatal("no showdown")
	}
	if m.Game.Result().MatchOver {
		t.Skip("seed busted; not exercising shuffle")
	}
	tok := m.Showdown.Token
	m.shuffleTick(tok)
	if !m.Showdown.ShufflePlayed {
		t.Fatal("shuffle tick did not mark played")
	}
	m.Action = 0
	m.showdownActivate()
	m.shuffleTick(tok)
	names := 0
	for _, n := range *log {
		if n == sfx.CardShuffle {
			names++
		}
	}
	if names != 1 {
		t.Fatalf("shuffle should fire exactly once, got %d", names)
	}
	m.Action = 1
	m.showdownActivate()
	if m.Showdown != nil {
		t.Fatal("Continue did not clear showdown")
	}
}

// TestStaleShuffleTickIgnoredAfterContinue verifies a delayed shuffle cannot
// start after Continue advanced the hand.
func TestStaleShuffleTickIgnoredAfterContinue(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 13
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	log := recordSfx(m)
	playHandToResult(t, m)
	if m.Game.Result().MatchOver {
		t.Skip("seed busted")
	}
	oldToken := m.Showdown.Token
	m.Action = 1
	m.showdownActivate() // Continue before shuffle fires
	m.shuffleTick(oldToken)
	for _, n := range *log {
		if n == sfx.CardShuffle {
			t.Fatal("stale shuffle tick fired after Continue")
		}
	}
}

// TestDescribeScoreIsFormatterNotEvaluator sanity-checks readable descriptions.
func TestDescribeScoreIsFormatterNotEvaluator(t *testing.T) {
	twoPair := game.Score{Category: game.TwoPair, Tiebreak: [5]int{14, 10}}
	if got := describeScore(twoPair); got != "Two pair — Aces and Tens" {
		t.Fatalf("two pair description = %q", got)
	}
	three := game.Score{Category: game.ThreeOfAKind, Tiebreak: [5]int{12}}
	if got := describeScore(three); got != "Three of a kind — Queens" {
		t.Fatalf("trips description = %q", got)
	}
}

// containsAny reports whether s contains any of the given substrings.
func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if len(sub) > 0 && strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
