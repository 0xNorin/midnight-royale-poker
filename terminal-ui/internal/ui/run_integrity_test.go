package ui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"midnight-royale/internal/game"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/run"
)

func TestDeveloperInspectorBlockedInNormalAndHostedPlay(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{
			name: "normal_desktop",
			cfg:  Config{Screen: "select", Character: "amy", DisableSave: true, AdultContentAccepted: true},
		},
		{
			name: "hosted_default",
			cfg:  Config{Screen: "select", Character: "amy", DisableSave: true, Hosted: true, AdultContentAccepted: true},
		},
		{
			name: "hosted_overrides_dev",
			cfg:  Config{Screen: "select", Character: "amy", DisableSave: true, Dev: true, Hosted: true, AdultContentAccepted: true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := New(tc.cfg, fixture().Assets)
			m.resize(104, 40)
			m.beginRun()
			if err := m.startRealMatch(); err != nil {
				t.Fatal(err)
			}
			m.goScreen("game")

			// F12 must not open the developer inspector.
			press(m, "f12")
			if m.Modal != "" {
				t.Fatalf("F12 opened modal %q outside developer mode", m.Modal)
			}
			// Direct openModal("developer") must also be rejected.
			m.openModal("developer")
			if m.Modal != "" {
				t.Fatalf("openModal(developer) opened modal %q outside developer mode", m.Modal)
			}
			// Direct dev shortcuts must be ignored and must not alter game/stage/screen.
			for _, k := range []string{"f3", "f4", "f5", "f6", "f7", "f8", "f9"} {
				press(m, k)
			}
			if m.Screen != "game" || m.Stage != 1 || m.character().ID != "amy" {
				t.Fatalf("dev shortcuts mutated state: screen=%q stage=%d char=%q", m.Screen, m.Stage, m.character().ID)
			}
			// Even if Modal were forcibly corrupted to "developer", dispatch and render fail closed.
			m.Modal = "developer"
			if view := m.View().Content; strings.Contains(view, "DEVELOPMENT INSPECTOR") {
				t.Fatal("developer inspector rendered outside developer mode")
			}
			press(m, "f7")
			if m.Modal != "" {
				t.Fatalf("forced developer modal was not cleared on key dispatch: %q", m.Modal)
			}
			if m.Stage != 1 || m.Game.Result().MatchOver {
				t.Fatalf("forced developer modal dispatched fixture bust: stage=%d matchOver=%v", m.Stage, m.Game.Result().MatchOver)
			}
			// Mouse paths cannot trigger developer inspector or fixture controls.
			for _, h := range m.render().Hits {
				if strings.Contains(h.ID, "dev") {
					t.Fatalf("unexpected dev mouse hit %q outside developer mode", h.ID)
				}
			}
		})
	}
}

func TestDeveloperModeAllowsInspectorButEmitsZeroOnlineMilestones(t *testing.T) {
	m := New(Config{
		Screen:                    "select",
		Character:                 "amy",
		DisableSave:               true,
		Dev:                       true,
		DeterministicSeed:         41,
		AllowSeededProfileForTest: true,
		AdultContentAccepted:      true,
	}, fixture().Assets)
	m.resize(104, 40)
	var got []SettledMilestone
	m.milestoneHook = func(ms SettledMilestone) { got = append(got, ms) }

	m.beginRun()
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.goScreen("game")

	press(m, "f12")
	if m.Modal != "developer" {
		t.Fatalf("Dev mode F12 modal = %q, want developer", m.Modal)
	}
	if view := m.View().Content; !strings.Contains(view, "DEVELOPMENT INSPECTOR") {
		t.Fatal("Dev mode failed to render developer inspector")
	}
	press(m, "f9")
	press(m, "f7")
	if len(got) != 0 {
		t.Fatalf("developer fixtures emitted online milestones: %+v", got)
	}
}

func TestSettledWinAndAdvanceEmitBeforeContinueWithoutDoubleCounting(t *testing.T) {
	m := New(Config{
		Screen:                    "intro",
		Character:                 "amy",
		Collection:                string(CollectionGrandRivieraHotel),
		DisableSave:               true,
		ReducedMotion:             true,
		DeterministicSeed:         41,
		AllowSeededProfileForTest: true,
		AdultContentAccepted:      true,
	}, fixture().Assets)
	m.resize(104, 40)

	var milestones []SettledMilestone
	m.milestoneHook = func(ms SettledMilestone) { milestones = append(milestones, ms) }

	// Enter the run through the real intro Start game path.
	m.activate()
	if m.Screen != "game" || !m.run.active || m.run.id == "" {
		t.Fatalf("run not bound at start: screen=%q run=%+v", m.Screen, m.run)
	}
	firstRunID := m.run.id

	var observedAdvanceBeforeContinue bool
	var observedVictoryBeforeContinue bool
	var sawRetreatOrRetry bool

	for step := 0; step < 100000; step++ {
		if m.Game == nil {
			t.Fatal("game nil mid-run")
		}
		if m.Game.Phase() == game.HandResult {
			res := m.Game.Result()
			if res.MatchOver {
				// Before Continue (and before opponent reveal finishes):
				// m.LevelTransition MUST still be zero so resolveLevelEnd works cleanly.
				if m.LevelTransition.Kind != 0 {
					t.Fatalf("LevelTransition set prematurely before Continue: %+v", m.LevelTransition)
				}
				playerBusted := m.Game.Stacks()[game.Human] == 0
				tr := run.ResolveBust(m.Stage, playerBusted)
				if tr.Kind == run.Retreat || tr.Kind == run.Retry {
					sawRetreatOrRetry = true
				}
				if tr.Kind == run.Advance && len(milestones) > 0 && milestones[len(milestones)-1].Kind == MilestoneAdvance {
					if !observedAdvanceBeforeContinue && tr.NextLevel == 2 {
						// On the very first stage-2 advance, m.Save shouldn't be prematurely mutated before Continue.
						if slices.Contains(m.Save.Character(progress.GrandRivieraHotel, "amy").EarnedImages, 2) {
							t.Fatalf("local m.Save mutated before Continue on first advance")
						}
					}
					observedAdvanceBeforeContinue = true
				}
				if tr.Kind == run.Victory {
					if len(milestones) == 0 || milestones[len(milestones)-1].Kind != MilestoneVictory {
						t.Fatalf("victory milestone was NOT emitted before Continue: milestones=%+v", milestones)
					}
					observedVictoryBeforeContinue = true
					// Pre-victory best in m.Save must still be absent before Continue so
					// victoryModal computes NEW HIGH SCORE accurately!
					if _, hasBest := m.Save.Best(progress.GrandRivieraHotel, "amy"); hasBest {
						t.Fatal("m.Save already had best score before Continue")
					}
					// Calling syncEnginePresentation again for the same settled hand must NOT double-emit or double-charge!
					lostBefore := m.runLostHands
					stagesBefore := m.runLostStages
					countBefore := len(milestones)
					m.syncEnginePresentation()
					if m.runLostHands != lostBefore || m.runLostStages != stagesBefore || len(milestones) != countBefore {
						t.Fatalf("duplicate syncEnginePresentation mutated accounting or milestones")
					}
				}

				// Now complete the presentation Continue flow.
				stagesBeforeResolve := m.runLostStages
				if m.opponentRevealPending {
					m.completeOpponentReveal()
				}
				if m.Showdown != nil {
					m.Action = 1
					m.showdownActivate()
				} else {
					m.activateRealGame()
				}
				// Lost stage must NOT be charged a second time in resolveLevelEnd!
				if m.runLostStages != stagesBeforeResolve {
					t.Fatalf("resolveLevelEnd double-charged lost stage: before=%d after=%d", stagesBeforeResolve, m.runLostStages)
				}

				if m.Stage == 5 {
					if !m.runNewBest {
						t.Fatal("victory Continue did not flag NEW HIGH SCORE on first clear")
					}
					break
				}
				m.Config.DeterministicSeed++
				m.applyLevelTransition()
				continue
			}
			// Ordinary non-bust hand end -> next hand.
			if m.opponentRevealPending {
				m.completeOpponentReveal()
			}
			if m.Showdown != nil {
				m.Action = 1
				m.showdownActivate()
			} else {
				m.activateRealGame()
			}
			continue
		}
		if m.Game.Actor() == game.Opponent {
			if err := m.applyOpponentDecision(context.Background()); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if m.Game.Phase() == game.Drawing {
			if err := m.applyHumanDraw(nil); err != nil {
				t.Fatal(err)
			}
			continue
		}
		legal := m.Game.Snapshot(game.Human).Legal
		action, amount := game.Check, 0
		if slices.Contains(legal, game.Raise) {
			action, amount = game.Raise, m.Game.MaxCommitTo(game.Human)
		} else if slices.Contains(legal, game.Bet) {
			action, amount = game.Bet, m.Game.MaxCommitTo(game.Human)
		} else if slices.Contains(legal, game.Call) {
			action = game.Call
		}
		if err := m.applyHumanAction(action, amount); err != nil {
			t.Fatal(err)
		}
	}

	if !observedAdvanceBeforeContinue {
		t.Fatal("did not observe advance milestone before Continue")
	}
	if !observedVictoryBeforeContinue {
		t.Fatal("did not observe victory milestone before Continue")
	}
	_ = sawRetreatOrRetry

	var victories []SettledMilestone
	for _, ms := range milestones {
		if ms.RunID != firstRunID {
			t.Fatalf("milestone runID %q != bound runID %q", ms.RunID, firstRunID)
		}
		if ms.CollectionID != progress.GrandRivieraHotel || ms.CharacterID != "amy" {
			t.Fatalf("milestone identity mismatch: %+v", ms)
		}
		if ms.Kind == MilestoneVictory {
			victories = append(victories, ms)
		}
	}
	if len(victories) != 1 {
		t.Fatalf("victory milestone count = %d, want 1", len(victories))
	}
	wantScore := run.RoyalScore(m.runLostHands, m.runLostStages)
	if victories[0].Score != wantScore || victories[0].LostHands != m.runLostHands || victories[0].LostStages != m.runLostStages {
		t.Fatalf("victory milestone score=%d (%d/%d), want %d (%d/%d)",
			victories[0].Score, victories[0].LostHands, victories[0].LostStages,
			wantScore, m.runLostHands, m.runLostStages)
	}
	if m.thisRunScore != wantScore {
		t.Fatalf("UI thisRunScore=%d != milestone score=%d", m.thisRunScore, wantScore)
	}
}

func TestOnlineMilestoneRejectsForcedSeededAndIdentityTampering(t *testing.T) {
	t.Run("forced_bust_rejected", func(t *testing.T) {
		m := New(Config{
			Screen:                    "intro",
			Character:                 "amy",
			DisableSave:               true,
			AllowSeededProfileForTest: true,
			AdultContentAccepted:      true,
		}, fixture().Assets)
		var got []SettledMilestone
		m.milestoneHook = func(ms SettledMilestone) { got = append(got, ms) }
		m.activate()
		m.Game.ForceBustForFixture(game.Opponent)
		m.syncEnginePresentation()
		if len(got) != 0 {
			t.Fatalf("ForceBustForFixture emitted online milestone: %+v", got)
		}
	})

	t.Run("seeded_play_excluded_without_test_flag", func(t *testing.T) {
		m := New(Config{
			Screen:               "intro",
			Character:            "amy",
			DisableSave:          true,
			DeterministicSeed:    41,
			AdultContentAccepted: true,
		}, fixture().Assets)
		var got []SettledMilestone
		m.milestoneHook = func(ms SettledMilestone) { got = append(got, ms) }
		m.activate()
		// Even a synthetic check of eligibility with a genuine result must fail when seeded.
		res := game.HandResultState{Settled: true, Reason: "showdown", MatchOver: true, Winner: game.Human}
		if m.isOnlineMilestoneEligible(res) {
			t.Fatal("production seeded play was treated as eligible for online milestones")
		}
		if len(got) != 0 {
			t.Fatalf("seeded play emitted milestones: %+v", got)
		}
	})

	t.Run("changed_identity_or_stage_jump_rejected", func(t *testing.T) {
		m := New(Config{
			Screen:                    "intro",
			Character:                 "amy",
			DisableSave:               true,
			AllowSeededProfileForTest: true,
			AdultContentAccepted:      true,
		}, fixture().Assets)
		m.activate()
		res := game.HandResultState{Settled: true, Reason: "showdown", MatchOver: true, Winner: game.Human}
		if !m.isOnlineMilestoneEligible(res) {
			t.Fatal("valid bound run should be eligible before tampering")
		}
		// Synthetic stage jump rejected.
		m.Stage = 4
		if m.isOnlineMilestoneEligible(res) {
			t.Fatal("synthetic stage jump accepted as eligible")
		}
		m.Stage = 1
		// Changed character identity rejected.
		m.Selected = 1
		if m.isOnlineMilestoneEligible(res) {
			t.Fatal("changed character identity accepted as eligible")
		}
		m.Selected = 0
		// Changed collection identity rejected.
		m.SelectedCollection = CollectionAzurePalmsResort
		if m.isOnlineMilestoneEligible(res) {
			t.Fatal("changed collection identity accepted as eligible")
		}
	})
}
