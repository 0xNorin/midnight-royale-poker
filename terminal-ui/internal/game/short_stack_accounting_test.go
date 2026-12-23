package game

import (
	"fmt"
	"testing"
)

func TestShortStackSettlementBeforeAndAfterDraw(t *testing.T) {
	for _, beforeAnte := range []int{50, 75} {
		for _, afterDraw := range []bool{false, true} {
			for _, outcome := range []string{"human", "opponent", "tie"} {
				t.Run(fmt.Sprintf("opponent-before-ante-%d/after-draw-%t/%s", beforeAnte, afterDraw, outcome), func(t *testing.T) {
					g, err := New(DefaultConfig(), NewSeededRNG(3))
					if err != nil {
						t.Fatal(err)
					}
					// Accounting fixture only; the UI regression reaches 925/75 via legal play.
					g.stacks = [2]int{1000 - beforeAnte, beforeAnte}
					if err := g.StartHand(); err != nil {
						t.Fatal(err)
					}
					token := g.Token()
					before := g.Stacks()
					matched := before[Opponent]
					human := mustHand(t, "As Ah Kd Qc Js")
					other := mustHand(t, "9s 7h 5d 4c 2s")
					if outcome == "opponent" {
						human, other = other, human
					}
					if outcome == "tie" {
						other = mustHand(t, "Ac Ad Kh Qd Jc")
					}
					g.hands[Human] = human
					g.hands[Opponent] = other
					if afterDraw {
						mustAct(t, g, Human, Check, 0, token)
						mustAct(t, g, Opponent, Check, 0, token)
						for g.Phase() == Drawing {
							mustDraw(t, g, g.Actor(), nil, token)
						}
					}
					t.Logf("before_ante=[%d %d] before_bet=%v pot=%d selected=200 matched=%d refund=%d", 1000-beforeAnte, beforeAnte, before, g.Pot(), matched, 200-matched)
					mustAct(t, g, Human, Bet, 200, token)
					mustAct(t, g, Opponent, Call, 0, token)
					if !afterDraw {
						if g.Stacks() != [2]int{before[Human] - matched, 0} || g.Pot() != 50+2*matched || g.RoundContributions() != [2]int{matched, matched} || g.Result().MatchOver {
							t.Fatal("bad interim refund or premature match end")
						}
						for g.Phase() == Drawing {
							mustDraw(t, g, g.Actor(), nil, token)
						}
					}
					want := [2]int{1000, 0}
					switch outcome {
					case "opponent":
						want = [2]int{before[Human] - matched, 50 + 2*matched}
					case "tie":
						want = [2]int{before[Human] + 25, matched + 25}
					}
					t.Logf("settlement=%+v final=%v pot=%d total=%d", g.Result(), g.Stacks(), g.Pot(), g.TotalChips())
					if g.Stacks() != want || g.Pot() != 0 || g.TotalChips() != 1000 || !g.Result().Settled || g.Result().MatchOver != (outcome == "human") || g.Result().Tie != (outcome == "tie") {
						t.Fatalf("settlement want=%v", want)
					}
					g.settleShowdown()
					if g.Stacks() != want || g.Pot() != 0 {
						t.Fatal("double settlement")
					}
					if outcome == "human" {
						if err := g.NextHand(); err != nil || g.Phase() != MatchResult || g.Token() != token || g.Stacks() != want {
							t.Fatal("depleted match dealt another hand")
						}
					}
				})
			}
		}
	}
}
