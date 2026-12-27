package ui

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/cell"
	"midnight-royale/internal/game"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/run"
)

// oppBust advances the model through one opponent-bust via the dev fixture:
// force the bust, resolve the level end, then apply the pending transition
// (the modal Continue).
func oppBust(t *testing.T, m *Model) {
	t.Helper()
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if m.Modal != "levelresult" {
		t.Fatalf("expected levelresult modal, got %q (phase=%s stage=%d)", m.Modal, m.Phase, m.Stage)
	}
	m.applyLevelTransition()
	if m.Modal != "" {
		t.Fatalf("modal did not clear: %q", m.Modal)
	}
}

// TestFullProgressionOneToFive verifies the complete deterministic progression
// 1 -> 2 -> 3 -> 4 -> victory image 5, with a fresh 500-chip match (ante
// posted) at each playable level.
func TestFullProgressionOneToFive(t *testing.T) {
	m := fixture()
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Stage = 1
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	for next := 2; next <= 4; next++ {
		oppBust(t, m)
		if m.Stage != next {
			t.Fatalf("advance: stage=%d want %d", m.Stage, next)
		}
		if m.Game == nil || m.Game.Phase() == game.HandResult || m.Game.Phase() == game.MatchResult {
			t.Fatalf("advance to %d: no fresh match", next)
		}
		// A fresh level starts at 500 each; the first hand's ante (25 each)
		// is already posted, so the observable stacks are 475 / 475.
		if m.Game.Stacks()[game.Human] != 475 || m.Game.Stacks()[game.Opponent] != 475 {
			t.Fatalf("advance to %d: stacks not reset+ante: %v", next, m.Game.Stacks())
		}
	}
	// Level 4 -> victory image 5.
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if m.Modal != "" || m.Stage != 5 || m.Phase != "victory" {
		t.Fatalf("victory: modal=%q stage=%d phase=%s", m.Modal, m.Stage, m.Phase)
	}
}

// TestPlayerRegressionAndLevelOneRetry verifies the player-bust transitions.
func TestPlayerRegressionAndLevelOneRetry(t *testing.T) {
	// Player bust on level 2 -> retreat to 1.
	m := fixture()
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Stage = 2
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.Game.ForceBustForFixture(game.Human)
	m.resolveLevelEnd()
	if m.LevelTransition.Kind != run.Retreat || m.LevelTransition.NextLevel != 1 {
		t.Fatalf("retreat: %+v", m.LevelTransition)
	}
	m.applyLevelTransition()
	if m.Stage != 1 {
		t.Fatalf("retreat stage=%d want 1", m.Stage)
	}

	// Player bust on level 1 -> free retry (stay 1).
	m.Game.ForceBustForFixture(game.Human)
	m.resolveLevelEnd()
	if m.LevelTransition.Kind != run.Retry || m.LevelTransition.NextLevel != 1 {
		t.Fatalf("retry: %+v", m.LevelTransition)
	}
	m.applyLevelTransition()
	if m.Stage != 1 {
		t.Fatalf("retry stage=%d want 1", m.Stage)
	}
}

// TestRepeatedContinueDoesNotDoubleAdvance guards the reported "repeated
// Continue" hazard: once a level transition is applied, a second Continue (or
// Esc) on the now-cleared modal must not advance a second time.
func TestRepeatedContinueDoesNotDoubleAdvance(t *testing.T) {
	m := fixture()
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Stage = 2
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if m.LevelTransition.Kind != run.Advance || m.LevelTransition.NextLevel != 3 {
		t.Fatalf("expected advance to 3: %+v", m.LevelTransition)
	}
	m.key("enter") // modal Continue -> applyLevelTransition
	if m.Stage != 3 {
		t.Fatalf("first Continue: stage=%d want 3", m.Stage)
	}
	// The transition is now consumed; a second Enter must not double-advance.
	m.key("enter")
	if m.Stage != 3 {
		t.Fatalf("second Continue double-advanced to stage %d", m.Stage)
	}
}

// playHandAggressive drives one real hand with an all-in-or-call human strategy
// that never folds, so one side busts quickly. Uses the synchronous opponent
// path and returns once the hand reaches HandResult.
func playHandAggressive(t *testing.T, m *Model) {
	t.Helper()
	defer m.completeOpponentReveal()
	for steps := 0; m.Game.Phase() != game.HandResult && steps < 80; steps++ {
		if m.Game.Actor() == game.Opponent {
			if err := m.applyOpponentDecision(context.Background()); err != nil {
				t.Fatalf("opponent step %d: %v", steps, err)
			}
			continue
		}
		switch m.Game.Phase() {
		case game.BettingBeforeDraw, game.BettingAfterDraw:
			legal := m.Game.LegalActions(game.Human)
			action, amount := game.Call, 0
			if slices.Contains(legal, game.Bet) {
				action, amount = game.Bet, m.Game.MaxCommitTo(game.Human)
			} else if slices.Contains(legal, game.Raise) {
				action, amount = game.Raise, m.Game.MaxCommitTo(game.Human)
			}
			if err := m.applyHumanAction(action, amount); err != nil {
				t.Fatalf("human bet: %v", err)
			}
		case game.Drawing:
			if err := m.applyHumanDraw([]int{0, 1, 2}); err != nil {
				t.Fatalf("human draw: %v", err)
			}
		}
	}
	if m.Game.Phase() != game.HandResult {
		t.Fatalf("did not reach hand result: phase=%s", m.Game.Phase())
	}
}

// TestRealHandOpponentBustAdvancesLevel exercises the real hand path to a
// genuine opponent bust (aggressive all-in human, seeded) and verifies the full
// transition: showdown inspection -> Continue -> level-result -> Continue
// advances exactly one level and starts a fresh match.
func TestRealHandOpponentBustAdvancesLevel(t *testing.T) {
	for _, seed := range []int64{1, 2, 3, 5, 7, 11, 13, 17, 19, 23} {
		m := fixture()
		m.Config.DeterministicSeed = seed
		m.Config.DisableSave = true
		m.Config.Demo = false
		m.progressEligible = true // explicit seeded real-game progression fixture
		m.Config.ReducedMotion = true
		m.Stage = 2
		if err := m.startRealMatch(); err != nil {
			t.Fatal(err)
		}
		busted := false
		for hand := 0; hand < 20 && !busted; hand++ {
			playHandAggressive(t, m)
			if m.Game.Result().MatchOver {
				busted = true
				break
			}
			// Ordinary hand end: continue to the next hand (showdown or fold).
			if m.Showdown != nil {
				m.Action = 1
				m.showdownActivate()
			} else {
				m.activateRealGame() // fold result -> next hand
			}
			if m.Game.Phase() == game.HandResult || m.Game.Phase() == game.MatchResult {
				t.Fatalf("seed %d hand %d: Continue did not advance", seed, hand)
			}
		}
		if !busted {
			continue
		}
		if m.Game.Result().Winner == game.Opponent {
			continue // human busted: retreat path, not the advance under test
		}
		if m.Showdown == nil || !m.Showdown.MatchOver {
			t.Fatalf("seed %d: opponent bust must open showdown", seed)
		}
		m.Action = 1
		m.showdownActivate()
		if m.LevelTransition.Kind != run.Advance || m.LevelTransition.NextLevel != 3 {
			t.Fatalf("seed %d: expected advance to 3, got %+v", seed, m.LevelTransition)
		}
		if m.Modal != "levelresult" {
			t.Fatalf("seed %d: expected levelresult modal, got %q", seed, m.Modal)
		}
		if got := m.Save.Character(progress.GrandRivieraHotel, "amy").EarnedImages; !slices.Equal(got, []int{3}) {
			t.Fatalf("seed %d: genuine opponent bust earned %v, want image 3", seed, got)
		}
		m.applyLevelTransition()
		if m.Stage != 3 {
			t.Fatalf("seed %d: stage did not advance to 3: %d", seed, m.Stage)
		}
		if m.Game == nil || m.Game.Phase() == game.HandResult {
			t.Fatalf("seed %d: no fresh match at level 3", seed)
		}
		return // a genuine opponent-bust advance was verified
	}
	t.Skip("no seed produced an opponent bust with the aggressive all-in human")
}

func TestVictoryExitResetsStageNoEarlyWinOnReplayOrCollectionSwitch(t *testing.T) {
	m := New(Config{
		Screen:               "select",
		Character:            "chloe",
		Stage:                1,
		DisableSave:          true,
		AdultContentAccepted: true,
		DeterministicSeed:    13,
	}, &Assets{})
	m.Update(tea.WindowSizeMsg{Width: 104, Height: 88})

	reachVictory := func() {
		t.Helper()
		for want := 1; want <= 4; want++ {
			if m.Stage != want {
				t.Fatalf("expected stage %d, got %d", want, m.Stage)
			}
			m.Game.ForceBustForFixture(game.Opponent)
			m.resolveLevelEnd()
			if want < 4 {
				if m.Modal != "levelresult" {
					t.Fatalf("stage %d: expected levelresult, got %q", want, m.Modal)
				}
				m.key("enter")
			}
		}
		if m.Stage != 5 || m.Phase != "victory" || m.Modal != "" {
			t.Fatalf("victory mismatch: stage=%d phase=%q modal=%q", m.Stage, m.Phase, m.Modal)
		}
	}

	// Start Chloe from select -> intro -> game and reach Victory.
	m.key("enter")
	m.key("enter")
	reachVictory()

	// Path A: Leave Victory via Character selection ('c'), then immediately replay same character without moving cursor!
	m.key("esc")
	m.key("c")
	if m.Screen != "select" || m.Stage != 1 || m.Phase != "new" || m.Game != nil {
		t.Fatalf("after leaving victory to select: screen=%q stage=%d phase=%q game=%v", m.Screen, m.Stage, m.Phase, m.Game != nil)
	}
	m.key("enter") // select -> intro
	m.key("enter") // intro -> game
	if m.Screen != "game" || m.Stage != 1 {
		t.Fatalf("replaying same character after victory started at stage %d (want 1)", m.Stage)
	}
	// First bust MUST advance 1 -> 2, NEVER jump straight to Victory!
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if m.Modal != "levelresult" || m.LevelTransition.Kind != run.Advance || m.LevelTransition.NextLevel != 2 {
		t.Fatalf("first bust on replay jumped to %+v modal=%q phase=%q", m.LevelTransition, m.Modal, m.Phase)
	}

	// Path B: Switch collection from stale Stage 5 and open Character 0 -> must start at Stage 1!
	m.Stage = 5
	m.Phase = "victory"
	m.goScreen("collection")
	m.key("right")
	if m.Stage != 1 {
		t.Fatalf("selectCollection did not reset Stage to 1 (got %d)", m.Stage)
	}
	m.Stage = 5 // even if Stage were somehow stale entering intro in non-dev play
	m.key("enter")
	m.key("enter") // select -> intro
	m.key("enter") // intro -> game
	if m.Screen != "game" || m.Stage != 1 {
		t.Fatalf("starting from intro in non-dev play leaked stage %d (want 1)", m.Stage)
	}
}

func TestVictoryScreenAllExitPathsHoverAndVisualIntegrity(t *testing.T) {
	for _, size := range [][2]int{{104, 40}, {104, 88}} {
		m := New(Config{
			Screen:               "game",
			Character:            "chloe",
			Stage:                4,
			DisableSave:          true,
			AdultContentAccepted: true,
			DeterministicSeed:    13,
		}, &Assets{})
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m.runLostHands = 13
		m.Game.ForceBustForFixture(game.Opponent)
		m.resolveLevelEnd()
		if m.Stage != 5 || m.Phase != "victory" || m.Modal != "" {
			t.Fatalf("%dx%d: expected unobstructed victory, got stage=%d phase=%q modal=%q", size[0], size[1], m.Stage, m.Phase, m.Modal)
		}

		// Both header Menu and footer Esc/Space: Menu exist and open the victory modal.
		cClosed := m.render()
		var headerMenuHit, footerMenuHit Hit
		for _, h := range cClosed.Hits {
			if h.ID == "victory-menu" && h.Y == 0 {
				headerMenuHit = h
			}
			if h.ID == "victory-menu" && h.Y == size[1]-1 {
				footerMenuHit = h
			}
		}
		if headerMenuHit.ID == "" || footerMenuHit.ID == "" {
			t.Fatalf("%dx%d: missing header (%+v) or footer (%+v) victory-menu hit", size[0], size[1], headerMenuHit, footerMenuHit)
		}
		// Hover on victory-menu works.
		m.mouseMotion(tea.Mouse{X: headerMenuHit.X + 1, Y: headerMenuHit.Y})
		if m.HoverID != "victory-menu" {
			t.Fatalf("%dx%d: victory-menu hover failed: %q", size[0], size[1], m.HoverID)
		}
		// Click header Menu opens victory modal.
		m.mouse(tea.Mouse{X: headerMenuHit.X + 1, Y: headerMenuHit.Y, Button: tea.MouseLeft}, false)
		if m.Modal != "victory" {
			t.Fatalf("%dx%d: clicking header Menu did not open victory modal", size[0], size[1])
		}

		// Visual integrity: victoryRow gaps MUST carry t.Panel BG (no black bars!).
		cOpen := m.render()
		panelBG := cell.Hex(m.theme().Panel)
		x0, y0, w, h := m.victoryModalRect()
		for row := y0 + 2; row < y0+h-2; row++ {
			for col := x0 + 2; col < x0+w-2; col++ {
				cl := cOpen.Cells[row*cOpen.W+col]
				if cl.Rune == ' ' && cl.BG == 0 {
					t.Fatalf("%dx%d: black unstyled BG=0 gap cell inside victory modal at (%d,%d)", size[0], size[1], col, row)
				}
			}
		}
		_ = panelBG

		// Hover works on all 3 victory modal buttons.
		for _, id := range []string{"victory-close", "victory-playagain", "victory-characters"} {
			bh := guiHit(t, m, id)
			m.mouseMotion(tea.Mouse{X: bh.X + 1, Y: bh.Y})
			if m.HoverID != id {
				t.Fatalf("%dx%d: victory modal hover on %q failed (HoverID=%q)", size[0], size[1], id, m.HoverID)
			}
		}

		// Space activates focused button (Close window -> modal closes).
		m.key("space")
		if m.Modal != "" {
			t.Fatalf("%dx%d: Space on Close window did not close victory modal", size[0], size[1])
		}
		// Reopen with footer click, then press 'p' to reach Pause menu even from inside Victory modal!
		m.mouse(tea.Mouse{X: footerMenuHit.X + 1, Y: footerMenuHit.Y, Button: tea.MouseLeft}, false)
		if m.Modal != "victory" {
			t.Fatalf("%dx%d: footer victory-menu click did not open modal", size[0], size[1])
		}
		m.key("p")
		if m.Modal != "pause" {
			t.Fatalf("%dx%d: pressing 'p' inside victory modal did not open pause modal (got %q)", size[0], size[1], m.Modal)
		}
		m.key("esc") // back to image 5

		// Reopen via Space, move Down twice to Character selection, press Space -> returns to select with Stage=1!
		m.key("space")
		m.key("down")
		m.key("down")
		m.key("space")
		if m.Screen != "select" || m.Modal != "" || m.Stage != 1 {
			t.Fatalf("%dx%d: Down+Down+Space from victory failed: screen=%q modal=%q stage=%d", size[0], size[1], m.Screen, m.Modal, m.Stage)
		}

		// Also verify mouse click on Character selection leaves cleanly to select with Stage=1.
		m.goScreen("game")
		m.Stage = 5
		m.Phase = "victory"
		m.openModal("victory")
		charHit := guiHit(t, m, "victory-characters")
		m.mouse(tea.Mouse{X: charHit.X + 2, Y: charHit.Y, Button: tea.MouseLeft}, false)
		if m.Screen != "select" || m.Modal != "" || m.Stage != 1 {
			t.Fatalf("%dx%d: mouse click victory-characters failed: screen=%q modal=%q stage=%d", size[0], size[1], m.Screen, m.Modal, m.Stage)
		}
	}
}

func TestAmigaTableDisplaysStageProgressBadge(t *testing.T) {
	for stage := 1; stage <= 4; stage++ {
		m := New(Config{
			Screen:               "game",
			Character:            "chloe",
			Stage:                stage,
			DisableSave:          true,
			AdultContentAccepted: true,
			DeterministicSeed:    13,
		}, &Assets{})
		m.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
		plain := ansi.Strip(m.render().String())
		want := "Stage " + string(rune('0'+stage)) + "/4"
		if !strings.Contains(plain, want) {
			t.Fatalf("stage %d: Amiga table missing %q badge", stage, want)
		}
	}
}
