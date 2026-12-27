package ui

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
	"midnight-royale/internal/game"
	"midnight-royale/internal/sfx"
)

// Drive the user side through real key events or the centre of a rendered
// button. Only the opponent clock and reveal timers run synchronously.
func TestInputRun(t *testing.T) {
	for _, mouse := range []bool{false, true} {
		// Check/call and keep all five. Each new level restarts the seeded deck.
		for _, seed := range []int64{1, 13, 836} {
			t.Run(fmt.Sprintf("mouse=%t/seed=%d", mouse, seed), func(t *testing.T) {
				playInputRun(t, mouse, seed)

			})
		}
	}
}

func playInputRun(t *testing.T, mouse bool, seed int64) {
	access := &adultContentAccessFixture{}
	m := goldenModel(t, "opening", 100, 35, func(c *Config) {
		c.AdultContentAccepted = false
		c.AdultContent = access
		c.ReducedMotion = true
		c.DeterministicSeed = seed
	})
	sounds := recordSfx(m)
	clickButton := func(id string) {
		t.Helper()
		h := guiHit(t, m, id)
		m.Update(tea.MouseClickMsg{X: h.X + h.W/2, Y: h.Y + h.H/2, Button: tea.MouseLeft})
	}
	confirm := func(id string) {
		t.Helper()
		if mouse {
			clickButton(id)
		} else {
			pressNamed(m, tea.KeyEnter)
		}
	}
	confirm("activate")
	if m.Screen != adultContentScreen {
		t.Fatal(m.Screen)
	}
	if !mouse {
		pressNamed(m, tea.KeyEnter)
		if access.accepted {
			t.Fatal("buffered Enter")
		}
		pressNamed(m, tea.KeyRight)
		pressNamed(m, tea.KeyLeft)
	}
	confirm("adult-content-primary")
	if !access.accepted || m.Screen != "collection" {
		t.Fatal(m.Screen)
	}
	confirm("collection-open")
	if m.Screen != "select" {
		t.Fatal(m.Screen)
	}
	confirm("activate")
	if m.Screen != "intro" {
		t.Fatal(m.Screen)
	}
	confirm("activate")
	if m.Screen != "game" || m.Game == nil || countSfx(sounds, sfx.NewGameStart) != 1 {
		t.Fatal(m.Screen)
	}
	if mouse {
		clickButton("menu")
	} else {
		pressRune(m, 'p')
	}
	if m.Modal != "pause" || countSfx(sounds, sfx.Pause) != 1 {
		t.Fatal(m.Modal)
	}
	confirm("resume")
	pressNamed(m, tea.KeyF1)
	if m.Modal != "help" {
		t.Fatal(m.Modal)
	}
	pressNamed(m, tea.KeyEscape)
	for step := 0; m.Phase != "victory"; step++ {
		assertMatchSane(t, m)
		if step > 300 || m.Notice != "" {
			t.Fatalf("step %d level %d hand %d %s %s %s", step, m.Stage, m.Hand, m.Phase, m.Modal, m.Notice)
		}
		switch {
		case m.Modal == "levelresult":
			if seed == 1 {
				if m.Game.Stacks()[0] != 0 || m.Hand != 4 {
					t.Fatal("expected bust", m.Hand)
				}
				confirm("level-continue")
				if m.Stage != 1 || m.Hand != 1 || m.Modal != "" {
					t.Fatal("retry failed")
				}
				return
			}
			if m.Game.Stacks()[0] == 0 {
				t.Fatalf("lost level %d hand %d", m.Stage, m.Hand)
			}
			confirm("level-continue")
		case m.opponentRevealPending:
			m.Update(opponentRevealMsg{Token: m.Game.Token()})
		case m.Game.Phase() == game.HandResult:
			if seed == 836 && m.Hand == 3 {
				if m.Showdown == nil || !m.Showdown.Tie || m.Phase != "tie" || m.Game.Pot() != 0 {
					t.Fatal("expected tie")
				}
				return
			}
			if m.Showdown != nil {
				if !mouse {
					pressNamed(m, tea.KeyRight)
				}
				confirm("action:1")
			} else {
				confirm("action:0")
			}
		case m.Game.Actor() == game.Opponent:
			if err := m.applyOpponentDecision(t.Context()); err != nil {
				t.Fatal(err)
			}
		case m.Game.Phase() == game.Drawing:
			if !mouse && m.Focus == "cards" {
				pressNamed(m, tea.KeyTab)
			}
			confirm("action:0")
		default:
			confirm("action:0")
		}
	}
	if seed != 13 || m.Stage != 5 || m.Modal != "" || countSfx(sounds, sfx.TurnWin) != 3 || countSfx(sounds, sfx.Win) != 1 {
		t.Fatal(m.Stage, m.Modal, *sounds)
	}
	if mouse {
		clickButton("victory-menu")
		clickButton("victory-characters")
	} else {
		pressNamed(m, tea.KeyEscape)
		pressRune(m, 'c')
	}
	if m.Screen != "select" {
		t.Fatal(m.Screen)
	}
	clickButton("gallery")
	if m.Screen != "gallery" || len(m.galleryEntries()) != 4 {
		t.Fatal(m.Screen, len(m.galleryEntries()))
	}
	pressNamed(m, tea.KeyEnter)
	if !m.GalleryDetail {
		t.Fatal("missing earned artwork")
	}
	pressNamed(m, tea.KeyEscape)
	pressNamed(m, tea.KeyEscape)
	clickButton("settings")
	if m.Screen != "settings" {
		t.Fatal(m.Screen)
	}
	clickButton("setting:3")
	if m.SoundEffects {
		t.Fatal("sound still on")
	}
	clickButton("setting:3")
	if !m.SoundEffects {
		t.Fatal("sound still off")
	}
	pressRune(m, 'q')
	if m.Screen != exitScreen {
		t.Fatal(m.Screen)
	}
}

func TestDisplayFlagsSurviveEmptySave(t *testing.T) {
	m := New(Config{Screen: "opening", SavePath: t.TempDir() + "/absent.json", ASCII: true, ReducedMotion: true}, playthroughAssets())
	if !m.Config.ASCII || !m.Config.ReducedMotion {
		t.Fatal("defaults overrode explicit command line flags")
	}
}

func TestBetRaiseFoldInput(t *testing.T) {
	for _, mouse := range []bool{false, true} {
		for _, fold := range []bool{false, true} {
			m := goldenModel(t, "game", 100, 35, func(c *Config) { c.ReducedMotion = true })
			choose := func(index int) {
				t.Helper()
				if mouse {
					h := guiHit(t, m, fmt.Sprintf("action:%d", index))
					m.Update(tea.MouseClickMsg{X: h.X + h.W/2, Y: h.Y, Button: tea.MouseLeft})
				} else {
					for range index {
						pressNamed(m, tea.KeyRight)
					}
					pressNamed(m, tea.KeyEnter)
				}
			}
			choose(1) // Bet 50
			if m.Game.Pot() != 100 || m.Game.Actor() != game.Opponent {
				t.Fatal(m.Game.Snapshot(game.Human))
			}
			shortAct(t, m, game.Opponent, game.Raise, 100)
			if fold {
				choose(1)
				if !m.Game.Result().Folded || m.Game.Stacks() != [2]int{425, 575} {
					t.Fatal(m.Game.Snapshot(game.Human))
				}
			} else {
				choose(2)
				if m.Game.RoundContributions() != [2]int{150, 100} {
					t.Fatal(m.Game.Snapshot(game.Human))
				}
				shortAct(t, m, game.Opponent, game.Raise, 475)
				choose(0)
				if m.Game.Pot() != 1000 || m.Game.Phase() != game.Drawing {
					t.Fatal(m.Game.Snapshot(game.Human))
				}
			}
		}
	}
}
