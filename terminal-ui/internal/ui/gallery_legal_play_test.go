package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"midnight-royale/internal/game"
	"midnight-royale/internal/progress"
)

// This acceptance test uses only legal engine actions and the actual opponent
// policy. It never forces a bust, sets a level, fabricates a victory, or grants
// ownership. Optional snapshots are QA artifacts, not a production save-sync.
func TestGalleryLegalRoundsPersistAndProduceNativeEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save.json")
	m := New(Config{Screen: "select", Character: "amy", SavePath: path, DeterministicSeed: 41, AdultContentAccepted: true}, fixture().Assets)
	m.Config.ReducedMotion = true
	m.SoundEffects = false
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	rounds, transitions := 0, 0
	partial := false
	snapshots := map[string][]byte{}
	for decision := 0; decision < 100000; decision++ {
		var err error
		switch m.Game.Phase() {
		case game.HandResult, game.MatchResult:
			rounds++
			if m.Game.Result().MatchOver {
				m.resolveLevelEnd()
				transitions++
				data, loadErr := progress.NewStore(path).Load()
				if loadErr != nil {
					t.Fatal(loadErr)
				}
				earned := data.Character(progress.GrandRivieraHotel, "amy")
				if !partial && reflect.DeepEqual(earned.EarnedImages, []int{2}) {
					snapshots["earned-amy-partial.json"], err = os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					partial = true
				}
				if m.Stage == 5 {
					if !earned.Completed || !reflect.DeepEqual(earned.EarnedImages, []int{2, 3, 4, 5}) {
						t.Fatalf("victory not immediately persisted: %+v", earned)
					}
					snapshots["earned-amy-complete.json"], err = os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					goto completed
				}
				// Fresh reproducible randomness for each new real level attempt.
				m.Config.DeterministicSeed++
				m.applyLevelTransition()
			} else {
				err = m.Game.NextHand()
				m.syncEnginePresentation()
			}
		case game.BettingBeforeDraw, game.BettingAfterDraw, game.Drawing:
			if m.Game.Actor() == game.Opponent {
				err = m.applyOpponentDecision(context.Background())
			} else if m.Game.Phase() == game.Drawing {
				err = m.applyHumanDraw(nil)
			} else {
				legal := m.Game.Snapshot(game.Human).Legal
				action, amount := game.Check, 0
				if slices.Contains(legal, game.Raise) {
					action, amount = game.Raise, m.Game.MaxCommitTo(game.Human)
				} else if slices.Contains(legal, game.Bet) {
					action, amount = game.Bet, m.Game.MaxCommitTo(game.Human)
				} else if slices.Contains(legal, game.Call) {
					action = game.Call
				}
				err = m.applyHumanAction(action, amount)
			}
		default:
			t.Fatalf("unexpected real engine phase: %v", m.Game.Phase())
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("bounded legal-play test did not reach final victory")
completed:
	if !partial {
		t.Fatal("did not observe and persist the first individual unlock")
	}
	t.Logf("legal poker acceptance: %d settled hands, %d level outcomes; first image and completion reloaded from disk", rounds, transitions)
	if out := os.Getenv("MR_GALLERY_QA_EVIDENCE"); out != "" {
		if !filepath.IsAbs(out) {
			t.Fatal("QA evidence path must be absolute")
		}
		if err := os.MkdirAll(out, 0700); err != nil {
			t.Fatal(err)
		}
		for name, b := range snapshots {
			f, err := os.OpenFile(filepath.Join(out, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.Write(b)
			closeErr := f.Close()
			if err != nil {
				t.Fatal(err)
			}
			if closeErr != nil {
				t.Fatal(closeErr)
			}
		}
		b, err := json.MarshalIndent(map[string]any{"source": "actual game engine and opponent policy; legal actions; no ForceBustForFixture", "settled_hands": rounds, "level_outcomes": transitions, "character": "amy", "partial_unlocks": []int{2}, "completed_unlocks": []int{2, 3, 4, 5}}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "provenance.json"), append(b, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
