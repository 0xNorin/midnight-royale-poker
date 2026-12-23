package opponent

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"midnight-royale/internal/game"
)

func hand(t *testing.T, s string) [5]game.Card {
	t.Helper()
	h, err := game.ParseHand(s)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestCharacterProfilesFollowFixedDifficultyTiers(t *testing.T) {
	profiles := DefaultProfiles()
	want := []Difficulty{
		Beginner, Beginner, Beginner, Casual, Casual, Casual, Competent, Competent, Competent, Confident, Confident, Confident,
		Beginner, Beginner, Beginner, Casual, Casual, Casual, Competent, Competent, Competent, Confident, Confident, Confident,
		Beginner, Beginner, Beginner, Casual, Casual, Casual, Competent, Competent, Competent, Confident, Confident, Confident,
	}
	if len(profiles) != len(want) {
		t.Fatalf("profiles=%d", len(profiles))
	}
	for i := range want {
		if profiles[i].Difficulty != want[i] {
			t.Fatalf("profile %d %s=%s want %s", i, profiles[i].CharacterID, profiles[i].Difficulty, want[i])
		}
	}
}

func TestDecisionViewCannotCarryHiddenOpponentInformation(t *testing.T) {
	typeOf := reflect.TypeOf(DecisionView{})
	for i := 0; i < typeOf.NumField(); i++ {
		name := strings.ToLower(typeOf.Field(i).Name)
		for _, forbidden := range []string{"opponenthand", "discardcard", "deck", "seed", "future"} {
			if strings.Contains(name, forbidden) {
				t.Fatalf("information boundary exposes %s", typeOf.Field(i).Name)
			}
		}
	}
}

func TestEveryProfileKeepsMadeStraightOrBetter(t *testing.T) {
	for _, profile := range DefaultProfiles() {
		bot := New(profile, game.NewSeededRNG(9))
		for _, cards := range [][5]game.Card{hand(t, "9s 8h 7d 6c 5s"), hand(t, "As Js 8s 4s 2s"), hand(t, "Ks Kh Kd 2c 2s"), hand(t, "9s 9h 9d 9c 2s")} {
			discard, err := bot.ChooseDraw(context.Background(), DecisionView{OwnHand: cards, Phase: game.Drawing})
			if err != nil {
				t.Fatal(err)
			}
			if len(discard) != 0 {
				t.Fatalf("%s broke made %v by discarding %v", profile.CharacterID, cards, discard)
			}
		}
	}
}

func TestPairRetentionAndDrawLimit(t *testing.T) {
	for _, profile := range DefaultProfiles() {
		bot := New(profile, game.NewSeededRNG(3))
		discard, err := bot.ChooseDraw(context.Background(), DecisionView{OwnHand: hand(t, "Qs Qh 9d 5c 2s"), Phase: game.Drawing})
		if err != nil {
			t.Fatal(err)
		}
		if len(discard) > 5 || contains(discard, 0) || contains(discard, 1) {
			t.Fatalf("%s pair policy=%v", profile.CharacterID, discard)
		}
	}
}

func TestStrongProfilesRecognizeFourCardFlushDraw(t *testing.T) {
	var strong []Profile
	for _, profile := range DefaultProfiles() {
		if profile.Difficulty == Competent || profile.Difficulty == Confident {
			strong = append(strong, profile)
		}
	}
	for _, profile := range strong {
		bot := New(profile, game.NewSeededRNG(5))
		discard, err := bot.ChooseDraw(context.Background(), DecisionView{OwnHand: hand(t, "As Js 8s 4s 2h"), Phase: game.Drawing})
		if err != nil {
			t.Fatal(err)
		}
		if len(discard) != 1 || discard[0] != 4 {
			t.Fatalf("%s flush draw=%v", profile.CharacterID, discard)
		}
	}
}

func TestBettingPolicyIsCancelableAndDoesNotFoldStrongHands(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	bot := New(DefaultProfiles()[11], game.NewSeededRNG(1))
	if _, _, err := bot.ChooseBet(ctx, DecisionView{OwnHand: hand(t, "As Ah Ad Ac 2s"), Phase: game.BettingAfterDraw, Legal: []game.Action{game.Call, game.Fold}}); err == nil {
		t.Fatal("cancellation ignored")
	}
	for _, profile := range DefaultProfiles() {
		bot := New(profile, game.NewSeededRNG(2))
		action, _, err := bot.ChooseBet(context.Background(), DecisionView{OwnHand: hand(t, "As Ah Ad Ac 2s"), Phase: game.BettingAfterDraw, ToCall: 50, Pot: 150, Stack: 500, OpponentStack: 500, MinBet: 50, MinRaiseTo: 100, MaxCommitTo: 500, Legal: []game.Action{game.Call, game.Fold, game.Raise}})
		if err != nil {
			t.Fatal(err)
		}
		if action == game.Fold {
			t.Fatalf("%s folded four of a kind", profile.CharacterID)
		}
	}
}

func contains(v []int, want int) bool {
	for _, n := range v {
		if n == want {
			return true
		}
	}
	return false
}
