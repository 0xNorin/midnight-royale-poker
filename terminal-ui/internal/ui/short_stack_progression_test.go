package ui

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"fmt"
	"midnight-royale/internal/game"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/run"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func shortTrace(t *testing.T, m *Model, event string) {
	t.Helper()
	g := m.Game
	r := g.Result()
	winner := "unsettled"
	if r.Settled {
		winner = r.Winner.String()
		if r.Tie {
			winner = "tie"
		}
	}
	t.Logf("stage=%d hand=%d token=%d event=%s phase=%s stacks=%v round_contributions=%v pot=%d total=%d winner=%s tie=%t folded=%t settled=%t match_over=%t transition=%s/%d", m.Stage, m.Hand, g.Token(), event, g.Phase(), g.Stacks(), g.RoundContributions(), g.Pot(), g.TotalChips(), winner, r.Tie, r.Folded, r.Settled, r.MatchOver, m.LevelTransition.Kind, m.LevelTransition.NextLevel)
	if g.TotalChips() != 1000 {
		t.Fatalf("chip conservation failed: %d", g.TotalChips())
	}
}
func shortAct(t *testing.T, m *Model, p game.Player, a game.Action, n int) {
	t.Helper()
	if err := m.Game.Act(p, a, n, m.Game.Token()); err != nil {
		t.Fatal(err)
	}
	m.syncEnginePresentation()
}
func shortStandPat(t *testing.T, m *Model) {
	t.Helper()
	defer m.completeOpponentReveal()
	for m.Game.Phase() == game.Drawing {
		if err := m.Game.Draw(m.Game.Actor(), nil, m.Game.Token()); err != nil {
			t.Fatal(err)
		}
		m.syncEnginePresentation()
	}
	for m.Game.Phase() == game.BettingAfterDraw {
		shortAct(t, m, m.Game.Actor(), game.Check, 0)
	}
}
func shortModel(t *testing.T) *Model {
	t.Helper()
	m := fixture()
	m.Config.Demo = false
	m.Config.DisableSave = true
	m.Config.ReducedMotion = true
	m.Config.DeterministicSeed = 3
	m.progressEligible = true
	m.Screen = "game"
	m.DrawerOpen = true
	m.Stage = 1
	m.Store = progress.NewStore(filepath.Join(t.TempDir(), "save.json"))
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	return m
}

// Seed 3, two stand-pat hands. The first legal 400/call/check hand leaves
// 925/75. Continue posts exactly one 25 ante each, yielding 900/50, pot 50.
// No forced bust, balance injection or hand substitution is used.
func shortPrepare(t *testing.T, m *Model) {
	t.Helper()
	shortTrace(t, m, "fresh-stage-after-antes")
	shortAct(t, m, game.Human, game.Bet, 400)
	shortAct(t, m, game.Opponent, game.Call, 0)
	shortStandPat(t, m)
	if m.Game.Stacks() != [2]int{925, 75} || m.Game.Result().MatchOver {
		t.Fatalf("seed setup: %+v", m.Game.Snapshot(game.Human))
	}
	shortTrace(t, m, "setup-win-before-next-ante")
	m.showdownContinue()
	if m.Game.Stacks() != [2]int{900, 50} || m.Game.Pot() != 50 || m.Game.RoundContributions() != [2]int{} || m.Game.Token() != 2 {
		t.Fatal("stale/reset/ante accounting")
	}
	shortAct(t, m, game.Opponent, game.Check, 0)
	shortTrace(t, m, "before-selected-bet-200")
	if err := m.applyHumanAction(game.Bet, 200); err != nil {
		t.Fatal(err)
	}
	if m.Game.Stacks() != [2]int{700, 50} || m.Game.Pot() != 250 {
		t.Fatal("selected bet was not committed")
	}
	shortTrace(t, m, "selected-200-committed")
}
func TestShortStackStageTransitionsFromRealSettlement(t *testing.T) {
	m := shortModel(t)
	for stage := 1; stage <= 4; stage++ {
		t.Run(fmt.Sprintf("stage-%d-to-%d", stage, stage+1), func(t *testing.T) {
			if m.Stage != stage {
				t.Fatalf("stage=%d", m.Stage)
			}
			shortPrepare(t, m)
			action, amount, err := m.Bot.ChooseBet(context.Background(), m.decisionView())
			if err != nil {
				t.Fatal(err)
			}
			if action != game.Call {
				t.Fatalf("seed 4 effective-price call: %s", action)
			}
			msg := opponentMsg{Epoch: m.opponentEpoch, Token: m.Game.Token(), Action: action, Amount: amount}
			m.applyOpponentMessage(msg)
			if m.Game.Stacks() != [2]int{850, 0} || m.Game.Pot() != 150 || m.Game.RoundContributions() != [2]int{50, 50} {
				t.Fatal("short call/refund: expected 50 matched, 150 returned")
			}
			shortTrace(t, m, "called-50-refunded-150-not-yet-settled")
			m.resolveLevelEnd()
			if m.Stage != stage || m.LevelTransition.Kind != run.None {
				t.Fatal("all-in mistaken for settled bust")
			}
			// Replay must not refund again, apply another action, or reset the hand.
			m.applyOpponentMessage(msg)
			if m.Game.Stacks() != [2]int{850, 0} || m.Game.Pot() != 150 {
				t.Fatal("stale opponent event applied twice")
			}
			shortStandPat(t, m)
			if m.Game.Stacks() != [2]int{1000, 0} || m.Game.Pot() != 0 || !m.Game.Result().MatchOver || m.Showdown == nil {
				t.Fatal("genuine depletion not settled")
			}
			shortTrace(t, m, "human-wins-showdown-150-paid")
			token := m.Game.Token()
			hand := m.Hand
			// Preserve approved result inspection; Continue resolves the level, never
			// deals another hand on the depleted level.
			m.Action = 1
			m.key("enter")
			shortTrace(t, m, "result-continue-transition-decision")
			if m.Game.Token() != token || m.Hand != hand {
				t.Fatal("next hand/ante ran before transition")
			}
			saved, err := m.Store.Load()
			if err != nil {
				t.Fatal(err)
			}
			cp := saved.Character(progress.GrandRivieraHotel, "amy")
			if !slices.Contains(cp.EarnedImages, stage+1) {
				t.Fatalf("unlock not persisted: %+v", cp)
			}
			m.resolveLevelEnd() // repeated completion event must be idempotent
			if stage < 4 {
				if m.LevelTransition.Kind != run.Advance || m.LevelTransition.NextLevel != stage+1 {
					t.Fatal("missed advance")
				}
				m.applyLevelTransition()
				fresh := m.Game
				m.applyLevelTransition()
				if m.Stage != stage+1 || m.Game != fresh || m.Game.Stacks() != [2]int{475, 475} || m.Game.Pot() != 50 || m.Hand != 1 || m.Game.RoundContributions() != [2]int{} || m.Showdown != nil {
					t.Fatal("stage not reset exactly once")
				}
				shortTrace(t, m, "next-stage-500-each-minus-one-ante")
			} else {
				if m.Stage != 5 || m.Phase != "victory" || m.Modal != "" || !m.character().Completed || !cp.Completed || !slices.Equal(cp.EarnedImages, []int{2, 3, 4, 5}) {
					t.Fatalf("final unlock/completion missing: stage=%d phase=%s modal=%q %+v", m.Stage, m.Phase, m.Modal, cp)
				}
				m.applyLevelTransition()
				m.applyOpponentMessage(msg)
				if m.Game.Token() != token || m.Hand != hand || m.Game.Stacks() != [2]int{1000, 0} {
					t.Fatal("extra hand after victory")
				}
				m.goScreen("select")
				if !strings.Contains(plainView(m), "COMPLETED") {
					t.Fatal("COMPLETED marker missing")
				}
			}
		})
	}
}
func TestShortStackFoldDoesNotInventStageWin(t *testing.T) {
	for stage := 1; stage <= 4; stage++ {
		t.Run(fmt.Sprint(stage), func(t *testing.T) {
			m := shortModel(t)
			m.Stage = stage
			shortPrepare(t, m)
			shortAct(t, m, game.Opponent, game.Fold, 0)
			shortTrace(t, m, "fold-refunds-200-awards-ante-pot-50")
			if m.Game.Stacks() != [2]int{950, 50} || m.Game.Pot() != 0 || m.Game.Result().MatchOver {
				t.Fatal("fold confiscated uncommitted stack")
			}
			m.resolveLevelEnd()
			if m.Stage != stage || m.LevelTransition.Kind != run.None {
				t.Fatal("false progression")
			}
			m.activateRealGame()
			if m.Game.Stacks() != [2]int{925, 25} || m.Game.Pot() != 50 || m.Game.Token() != 3 {
				t.Fatal("wrong next-hand ante or stale refund")
			}
			shortTrace(t, m, "ordinary-next-hand-only-25-ante-lost")
		})
	}
}
func TestShortStackCallLabelUsesActualContribution(t *testing.T) {
	m := shortModel(t)
	cfg := game.DefaultConfig()
	cfg.StartingDealer = game.Human
	g, err := game.New(cfg, game.NewSeededRNG(3))
	if err != nil {
		t.Fatal(err)
	}
	m.Game = g
	if err := g.StartHand(); err != nil {
		t.Fatal(err)
	}
	shortAct(t, m, game.Opponent, game.Bet, 400)
	shortAct(t, m, game.Human, game.Call, 0)
	shortStandPat(t, m)
	if g.Stacks() != [2]int{75, 925} {
		t.Fatal("mirrored seed setup")
	}
	m.showdownContinue()
	shortAct(t, m, game.Human, game.Check, 0)
	shortAct(t, m, game.Opponent, game.Bet, 200)
	if g.Stacks() != [2]int{50, 700} {
		t.Fatal("mirrored short call setup")
	}
	if !slices.Contains(m.betActionLabels(), "Call 50 (all-in)") {
		t.Fatalf("misleading call label: %v (actual cost=50, unmatched=150)", m.betActionLabels())
	}
	h := guiHit(t, m, "action:0")
	m.Update(tea.MouseClickMsg{X: h.X + h.W/2, Y: h.Y, Button: tea.MouseLeft})
	if g.Stacks() != [2]int{0, 850} || g.Pot() != 150 || g.Phase() != game.Drawing {
		t.Fatalf("short all-in via click: %+v", g.Snapshot(game.Human))
	}
}
