package opponent

import (
	"context"
	"midnight-royale/internal/game"
	"testing"
)

// Uncallable excess changes neither the chips at risk nor the contestable pot.
// Keep all profiles, probabilities and thresholds unchanged between the views.
func TestShortStackCallPriceExcludesUnmatchedExcess(t *testing.T) {
	for _, profile := range DefaultProfiles() {
		t.Run(profile.CharacterID, func(t *testing.T) {
			for _, cards := range []string{"5c 9s Js Th 6c", "5c 5s Js Th 6c"} {
				for _, seed := range []int64{4, 9} {
					view := DecisionView{OwnHand: hand(t, cards), Phase: game.BettingBeforeDraw, Stack: 50, OpponentStack: 850, Pot: 100, ToCall: 50, MinBet: 50, MaxCommitTo: 50, Legal: []game.Action{game.Call, game.Fold}}
					exact, _, err := New(profile, game.NewSeededRNG(seed)).ChooseBet(context.Background(), view)
					if err != nil {
						t.Fatal(err)
					}
					view.ToCall = 200
					view.Pot = 250
					view.OpponentStack = 700
					over, _, err := New(profile, game.NewSeededRNG(seed)).ChooseBet(context.Background(), view)
					if err != nil {
						t.Fatal(err)
					}
					t.Logf("profile=%s seed=%d stack=50 selected=200 raw_pot=250 matched=50 returned=150 contestable_pot=100: exact=%s overbet=%s", profile.CharacterID, seed, exact, over)
					if over != exact {
						t.Errorf("same effective call price changed decision: 50=%s 200=%s", exact, over)
					}
				}
			}
		})
	}
}
