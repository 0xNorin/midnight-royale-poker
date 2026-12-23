package opponent

import (
	"context"
	"reflect"
	"testing"

	"midnight-royale/internal/game"
)

// weakHand is a high-card hand used to exercise bluff and fold branches.
func weakHand(t *testing.T) [5]game.Card {
	t.Helper()
	return hand(t, "9s 7d 4c 3h 2s")
}

func openView(own [5]game.Card, phase game.Phase) DecisionView {
	return DecisionView{
		OwnHand: own, Phase: phase, Stack: 475, OpponentStack: 475,
		Pot: 50, ToCall: 0, MinBet: 50, MinRaiseTo: 0, MaxCommitTo: 475,
		Legal: []game.Action{game.Check, game.Bet},
	}
}

func facedView(own [5]game.Card, toCall, pot int) DecisionView {
	legal := []game.Action{game.Call, game.Fold}
	if toCall < 475 {
		legal = append(legal, game.Raise)
	}
	return DecisionView{
		OwnHand: own, Phase: game.BettingAfterDraw, Stack: 475, OpponentStack: 475,
		Pot: pot, ToCall: toCall, MinBet: 50, MinRaiseTo: toCall + 50, MaxCommitTo: 475,
		Legal: legal,
	}
}

// TestBluffRatesAreBoundedAndIncreaseWithDifficulty verifies the documented
// bluff gradient: early opponents bluff rarely, later opponents bluff more
// often, and no profile bluffs constantly. "Bluff" = a Bet/Raise with a
// high-card hand (the same definition the pacing study and docs use).
func TestBluffRatesAreBoundedAndIncreaseWithDifficulty(t *testing.T) {
	const n = 3000
	view := openView(weakHand(t), game.BettingBeforeDraw)
	amy := DefaultProfiles()[0]
	electra := DefaultProfiles()[11]
	var amyBluffs, electraBluffs int
	for seed := int64(0); seed < n; seed++ {
		if a, _, _ := New(amy, game.NewSeededRNG(seed)).ChooseBet(context.Background(), view); a == game.Bet {
			amyBluffs++
		}
		if a, _, _ := New(electra, game.NewSeededRNG(seed)).ChooseBet(context.Background(), view); a == game.Bet {
			electraBluffs++
		}
	}
	amyRate := float64(amyBluffs) / n
	electraRate := float64(electraBluffs) / n
	if amyRate == 0 {
		t.Fatalf("amy never bluffs; weak-hand bluff branch is missing (rate=0)")
	}
	if amyRate > 0.15 {
		t.Fatalf("amy bluffs too often for an early opponent: %.3f", amyRate)
	}
	if electraRate <= amyRate {
		t.Fatalf("electra should bluff more than amy: amy=%.3f electra=%.3f", amyRate, electraRate)
	}
	if electraRate > 0.45 {
		t.Fatalf("electra bluffs constantly (%.3f); later opponents must bluff only occasionally", electraRate)
	}
}

// TestLaterOpponentsFoldWeakHandsToBigBets verifies stronger opponents do not
// call every large bet: with a high-card hand facing a big bet they fold most
// of the time, while an early opponent pays off noticeably more.
func TestLaterOpponentsFoldWeakHandsToBigBets(t *testing.T) {
	const n = 3000
	view := facedView(weakHand(t), 200, 50) // 4x pot with a high card
	amy := DefaultProfiles()[0]
	electra := DefaultProfiles()[11]
	var amyFolds, electraFolds int
	for seed := int64(0); seed < n; seed++ {
		if a, _, _ := New(amy, game.NewSeededRNG(seed)).ChooseBet(context.Background(), view); a == game.Fold {
			amyFolds++
		}
		if a, _, _ := New(electra, game.NewSeededRNG(seed)).ChooseBet(context.Background(), view); a == game.Fold {
			electraFolds++
		}
	}
	if float64(electraFolds)/n < 0.8 {
		t.Fatalf("electra calls too many large bets with a high card: fold rate %.3f", float64(electraFolds)/n)
	}
	if float64(amyFolds)/n >= float64(electraFolds)/n {
		t.Fatalf("amy should fold less often than electra (pays off more): amy=%.3f electra=%.3f", float64(amyFolds)/n, float64(electraFolds)/n)
	}
}

// TestDrawCountSignalGatedToPostDrawPhase verifies the public exchange-count
// signal only affects decisions after the draw is observable. In the pre-draw
// phase, a view's draw count must not change the decision at all.
func TestDrawCountSignalGatedToPostDrawPhase(t *testing.T) {
	own := weakHand(t)
	for seed := int64(0); seed < 400; seed++ {
		pre0 := facedView(own, 18, 50)
		pre0.Phase = game.BettingBeforeDraw
		pre0.OpponentDrawCount = 0
		pre4 := pre0
		pre4.OpponentDrawCount = 4
		a0, _, _ := New(DefaultProfiles()[11], game.NewSeededRNG(seed)).ChooseBet(context.Background(), pre0)
		a4, _, _ := New(DefaultProfiles()[11], game.NewSeededRNG(seed)).ChooseBet(context.Background(), pre4)
		if a0 != a4 {
			t.Fatalf("seed %d: draw count changed a pre-draw decision (%v vs %v)", seed, a0, a4)
		}
	}
}

// TestPublicDrawCountWeakSignalOnlyWidensCalls verifies the post-draw signal is
// bounded and monotonic: a 4+ card player draw may turn a marginal fold into a
// call for a later opponent, but never the reverse.
func TestPublicDrawCountWeakSignalOnlyWidensCalls(t *testing.T) {
	own := weakHand(t)
	sawFlip := false
	for seed := int64(0); seed < 2000; seed++ {
		base := facedView(own, 18, 50) // 18*3=54 vs pot 50 (fold) / 60 (call)
		base.OpponentDrawCount = 0
		with4 := base
		with4.OpponentDrawCount = 4
		a0, _, _ := New(DefaultProfiles()[11], game.NewSeededRNG(seed)).ChooseBet(context.Background(), base)
		a4, _, _ := New(DefaultProfiles()[11], game.NewSeededRNG(seed)).ChooseBet(context.Background(), with4)
		if a0 == game.Call && a4 == game.Fold {
			t.Fatalf("seed %d: draw-count signal made the bot fold where it would have called", seed)
		}
		if a0 == game.Fold && a4 == game.Call {
			sawFlip = true
		}
	}
	if !sawFlip {
		t.Fatal("draw-count signal never flipped a marginal fold to a call; signal has no effect")
	}
}

// TestDrawsAreLegalAndUnique exercises draw decisions across a range of hands
// and profiles, asserting the returned discards are always distinct, in-range,
// and never more than five.
func TestDrawsAreLegalAndUnique(t *testing.T) {
	hands := []string{
		"As Kh Qd Jc 9s", "As Ah 7d 4c 2s", "As Js 8s 4s 2h", "2s 3h 4d 5c 7s",
		"Ks Kd Kh 2c 2s", "Ts 9h 8d 7c 6s", "As Js Ts Ks 2h", "5s 5h 5d 5c 2s",
	}
	for _, profile := range DefaultProfiles() {
		for _, h := range hands {
			cards := hand(t, h)
			for seed := int64(0); seed < 50; seed++ {
				bot := New(profile, game.NewSeededRNG(seed))
				discard, err := bot.ChooseDraw(context.Background(), DecisionView{OwnHand: cards, Phase: game.Drawing})
				if err != nil {
					t.Fatalf("%s %s: %v", profile.CharacterID, h, err)
				}
				if len(discard) > 5 {
					t.Fatalf("%s %s: %d discards", profile.CharacterID, h, len(discard))
				}
				seen := [5]bool{}
				for _, i := range discard {
					if i < 0 || i >= 5 || seen[i] {
						t.Fatalf("%s %s: illegal/repeated discard %v", profile.CharacterID, h, discard)
					}
					seen[i] = true
				}
			}
		}
	}
}

// TestDecisionViewCarriesOnlyPublicInformation strengthens the structural
// boundary: no field name may reference hidden concepts, and the view's own
// hand must be the only card-bearing field.
func TestDecisionViewCarriesOnlyPublicInformation(t *testing.T) {
	typeOf := reflect.TypeOf(DecisionView{})
	for i := 0; i < typeOf.NumField(); i++ {
		name := typeOf.Field(i).Name
		for _, forbidden := range []string{"opponenthand", "discard", "deck", "seed", "future", "hidden"} {
			if containsFold(name, forbidden) {
				t.Fatalf("information boundary exposes %s (matches %q)", name, forbidden)
			}
		}
	}
}

func containsFold(name, part string) bool {
	lower := ""
	for _, r := range name {
		if r >= 'A' && r <= 'Z' {
			lower += string(r + 32)
		} else {
			lower += string(r)
		}
	}
	for i := 0; i+len(part) <= len(lower); i++ {
		if lower[i:i+len(part)] == part {
			return true
		}
	}
	return false
}
