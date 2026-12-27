package ui

import (
	"context"
	"testing"

	"midnight-royale/internal/game"
	"midnight-royale/internal/run"
)

func TestRealMatchStartsWithAnteAndCompletesAPlayableHand(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 44
	m.Config.DisableSave = true
	m.Config.Demo = false
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	if m.Game == nil || m.Game.Phase() != game.BettingBeforeDraw || m.Game.Pot() != 50 || m.Game.Stacks() != [2]int{475, 475} {
		t.Fatalf("real opening state missing: game=%v", m.Game)
	}
	for steps := 0; m.Game.Phase() != game.HandResult && steps < 40; steps++ {
		if m.Game.Actor() == game.Opponent {
			if err := m.applyOpponentDecision(context.Background()); err != nil {
				t.Fatal(err)
			}
			continue
		}
		switch m.Game.Phase() {
		case game.BettingBeforeDraw, game.BettingAfterDraw:
			legal := m.Game.LegalActions(game.Human)
			action := legal[0]
			amount := 0
			for _, c := range legal {
				if c == game.Check || c == game.Call {
					action = c
				}
			}
			if action == game.Bet {
				amount = m.Game.MinBet()
			} else if action == game.Raise {
				amount = m.Game.MinRaiseTo(game.Human)
			}
			if err := m.applyHumanAction(action, amount); err != nil {
				t.Fatal(err)
			}
		case game.Drawing:
			if err := m.applyHumanDraw(nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	if m.Game.Phase() != game.HandResult || !m.Game.Result().Settled || m.Game.TotalChips() != 1000 {
		t.Fatalf("playable hand did not settle: %+v", m.Game.Snapshot(game.Human))
	}
}

func TestUIUsesEngineDrawLimit(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 5
	m.Config.DisableSave = true
	m.Config.Demo = false
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	if err := m.applyHumanAction(game.Check, 0); err != nil {
		t.Fatal(err)
	}
	if err := m.applyOpponentDecision(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m.Game.Phase() != game.Drawing || m.Game.Actor() != game.Human {
		t.Fatalf("expected human draw: %+v", m.Game.Snapshot(game.Human))
	}
	if err := m.applyHumanDraw([]int{0, 1, 2, 3, 4, 0}); err == nil {
		t.Fatal("UI bypassed engine draw limit")
	}
}

func TestLevelAdvanceOnOpponentBust(t *testing.T) {
	m := fixture()
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Stage = 1
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if m.LevelTransition.Kind != run.Advance || m.LevelTransition.NextLevel != 2 {
		t.Fatalf("expected advance to level 2: %+v", m.LevelTransition)
	}
	m.applyLevelTransition()
	if m.Stage != 2 {
		t.Fatalf("stage = %d, want 2", m.Stage)
	}
	if m.Game == nil || m.Game.Phase() != game.BettingBeforeDraw || m.Game.TotalChips() != 1000 {
		t.Fatalf("level reset did not produce a fresh 500-chip level: %+v", m.Game)
	}
}

func TestLevelRetreatOnPlayerBust(t *testing.T) {
	m := fixture()
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Stage = 3
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.Game.ForceBustForFixture(game.Human)
	m.resolveLevelEnd()
	if m.LevelTransition.Kind != run.Retreat || m.LevelTransition.NextLevel != 2 {
		t.Fatalf("expected retreat to level 2: %+v", m.LevelTransition)
	}
}

func TestRetryOnLevelOneBust(t *testing.T) {
	m := fixture()
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Stage = 1
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.Game.ForceBustForFixture(game.Human)
	m.resolveLevelEnd()
	if m.LevelTransition.Kind != run.Retry || m.LevelTransition.NextLevel != 1 {
		t.Fatalf("expected retry on level 1: %+v", m.LevelTransition)
	}
}

func TestVictoryOnLevelFourAndCompletion(t *testing.T) {
	m := fixture()
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.progressEligible = true // explicit seeded real-game progression fixture
	m.Stage = 4
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if m.Stage != 5 || m.Phase != "victory" || m.Modal != "" {
		t.Fatalf("victory state mismatch (expected unobstructed stage 5): stage=%d phase=%s modal=%q", m.Stage, m.Phase, m.Modal)
	}
	if !m.character().Completed {
		t.Fatal("character not marked completed")
	}
	if m.Game.Phase() != game.HandResult || m.Game.Result().MatchOver == false {
		t.Fatalf("game should be settled, not a fresh deal: %+v", m.Game.Snapshot(game.Human))
	}
}

func TestDemoModeRemainsExplicitlySeparate(t *testing.T) {
	m := fixture()
	m.Config.Demo = true
	if err := m.startRealMatch(); err == nil {
		t.Fatal("demo fixture entered real match path")
	}
	if m.Game != nil {
		t.Fatal("demo mode leaked a real game")
	}
}
