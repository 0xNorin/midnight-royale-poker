package ui

// Playthrough tests walk the real terminal model from the title screen into live
// matches and play hands to settlement, several times over. They exist because
// the 2.1.0 Windows release aborted before drawing its first frame while every
// test in the tree stayed green: the existing tests either built a prepared
// fixture or returned before the terminal program existed. Anything that only
// fails on the shipped path — startup wiring, screen flow, hand loop, level and
// victory transitions — has to be exercised here.

import (
	"context"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	"midnight-royale/internal/art"
	"midnight-royale/internal/game"
	"midnight-royale/internal/run"
)

const (
	playthroughHandStepLimit = 600
	playthroughStartingChips = 1000
)

// playthroughAssets builds art for every shipped character so a playthrough can
// walk any collection without the embedded bundle.
func playthroughAssets() *Assets {
	scene, face := testArt(96, 72, "▀"), testArt(28, 14, "▀")
	a := &Assets{Art: map[string]*art.Art{}, Faces: map[string]*art.Art{}}
	for _, c := range ShippedCharacters() {
		for stage := 1; stage <= 5; stage++ {
			a.Art[artKey(c.ID, stage)] = scene
		}
		a.Faces[c.ID] = face
	}
	return a
}

// playthroughModel starts where the shipped binary starts: the title screen, no
// save file.
func playthroughModel(t *testing.T, seed int64) *Model {
	t.Helper()
	m := New(Config{
		Screen:               "opening",
		ReducedMotion:        true,
		DisableSave:          true,
		DeterministicSeed:    seed,
		AdultContentAccepted: true,
	}, playthroughAssets())
	m.resize(104, 40)
	return m
}

// enterGame walks title → collection → character → intro → live match the way a
// player does, delivering real key events for every confirm.
func enterGame(t *testing.T, m *Model, collection CollectionID, character string) bool {
	t.Helper()
	if m.Screen != "opening" {
		t.Fatalf("playthrough starts on %q, want opening", m.Screen)
	}
	pressNamed(m, tea.KeyEnter)
	if m.Screen != "collection" {
		t.Fatalf("title did not open the collection screen: %q", m.Screen)
	}
	for guard := 0; m.SelectedCollection != collection && guard < len(Collections()); guard++ {
		m.collectionKey("right")
	}
	if m.SelectedCollection != collection {
		t.Fatalf("could not reach collection %q (on %q)", collection, m.SelectedCollection)
	}
	pressNamed(m, tea.KeyEnter)
	if m.Screen != "select" {
		t.Fatalf("collection did not open the roster: %q", m.Screen)
	}
	m.SelectFocus = 0
	character, ok := accessibleCharacter(m, character)
	if !ok {
		return false // this edition has no playable opponent in this collection
	}
	m.selectCharacter(m.rosterPos(character))
	if got := m.character().ID; got != character {
		t.Fatalf("roster selection = %q, want %q", got, character)
	}
	pressNamed(m, tea.KeyEnter)
	if m.Screen != "intro" {
		t.Fatalf("select did not open the intro: %q", m.Screen)
	}
	pressNamed(m, tea.KeyEnter)
	if m.Screen != "game" || m.Game == nil {
		t.Fatalf("intro did not start a live match: screen=%q game=%v notice=%q", m.Screen, m.Game, m.Notice)
	}
	if m.Notice != "" {
		t.Fatalf("startup notice during playthrough: %q", m.Notice)
	}
	assertMatchSane(t, m)
	return true
}

// accessibleCharacter returns the requested opponent when it belongs to the
// current collection, otherwise the first character in it. Every character ships
// with the game, so the only question is membership.
func accessibleCharacter(m *Model, want string) (string, bool) {
	for _, c := range m.roster() {
		if c.ID == want {
			return want, true
		}
	}
	if len(m.roster()) > 0 {
		return m.roster()[0].ID, true
	}
	return "", false
}

// playthroughAction picks the cheapest legal action, the way a cautious player
// checks or calls instead of raising.
func playthroughAction(m *Model) (game.Action, int) {
	legal := m.Game.LegalActions(game.Human)
	for _, candidate := range []game.Action{game.Check, game.Call, game.Fold} {
		if slices.Contains(legal, candidate) {
			return candidate, 0
		}
	}
	if slices.Contains(legal, game.Bet) {
		return game.Bet, m.Game.MinBet()
	}
	if slices.Contains(legal, game.Raise) {
		return game.Raise, m.Game.MinRaiseTo(game.Human)
	}
	return legal[0], 0
}

func discardSelection(n int) []int {
	var out []int
	for i := 0; i < n && i < 5; i++ {
		out = append(out, i)
	}
	return out
}

// assertMatchSane checks the invariants every settled or in-flight hand must
// hold: no chips are created or destroyed, no negative stack, no blank screen.
func assertMatchSane(t *testing.T, m *Model) {
	t.Helper()
	if m.Game == nil {
		t.Fatal("playthrough lost its match")
	}
	stacks := m.Game.Stacks()
	if stacks[game.Human] < 0 || stacks[game.Opponent] < 0 {
		t.Fatalf("negative stack: %v", stacks)
	}
	if got := m.Game.TotalChips(); got != playthroughStartingChips {
		t.Fatalf("chips leaked through the hand loop: %d, want %d", got, playthroughStartingChips)
	}
	if m.Game.Pot() < 0 {
		t.Fatalf("negative pot: %d", m.Game.Pot())
	}
	if m.Screen == "" {
		t.Fatal("screen cleared mid-playthrough")
	}
}

// playHand settles exactly one hand through the handlers a key press reaches,
// then either deals the next hand or leaves the level-result / victory modal on
// screen for the caller.
func playHand(t *testing.T, m *Model, discards int) {
	t.Helper()
	if m.Game == nil {
		t.Fatal("playHand: no live match")
	}
	for step := 0; step < playthroughHandStepLimit; step++ {
		if m.Modal != "" {
			return
		}
		if m.opponentRevealPending {
			m.completeOpponentReveal()
			continue
		}
		if m.dealReveal {
			m.skipDealReveal()
			continue
		}
		// Phase decides first: a settled hand also reports the opponent as actor,
		// so asking for an opponent decision before this switch would request one
		// in a non-decision phase.
		switch m.Game.Phase() {
		case game.HandResult:
			if m.Game.Result().MatchOver {
				m.resolveLevelEnd()
				return
			}
			before := m.Hand
			if err := m.nextRealHand(); err != nil {
				t.Fatalf("next hand failed: %v", err)
			}
			if m.Hand != before+1 {
				t.Fatalf("hand counter did not advance: %d -> %d", before, m.Hand)
			}
			return
		case game.BettingBeforeDraw, game.BettingAfterDraw, game.Drawing:
			if m.Game.Actor() == game.Opponent {
				if err := m.applyOpponentDecision(context.Background()); err != nil {
					t.Fatalf("opponent decision failed: %v", err)
				}
				assertMatchSane(t, m)
				continue
			}
			if m.Game.Phase() == game.Drawing {
				if err := m.applyHumanDraw(discardSelection(discards)); err != nil {
					t.Fatalf("human draw failed: %v", err)
				}
				break
			}
			action, amount := playthroughAction(m)
			if err := m.applyHumanAction(action, amount); err != nil {
				t.Fatalf("human %v failed: %v", action, err)
			}
		}
		assertMatchSane(t, m)
	}
	t.Fatalf("hand did not settle in %d steps (phase=%v)", playthroughHandStepLimit, m.Game.Phase())
}

// TestPlaythroughTitleToSettledHand is the regression test for the release
// crash: a cold model goes from the title screen into a live match and settles a
// hand.
func TestPlaythroughTitleToSettledHand(t *testing.T) {
	m := playthroughModel(t, 11)
	if !enterGame(t, m, DefaultCollectionID, "amy") {
		t.Skip("no accessible opponent in this edition")
	}
	playHand(t, m, 2)
	assertMatchSane(t, m)
	if m.Hand < 2 && m.Modal == "" {
		t.Fatalf("first hand settled but no next hand was dealt (hand=%d modal=%q)", m.Hand, m.Modal)
	}
}

// TestPlaythroughEveryCollection plays two hands for a character in every
// shipped collection, so a collection-specific data error cannot hide behind the
// default one.
func TestPlaythroughEveryCollection(t *testing.T) {
	played, playableCollections := 0, 0
	for i, col := range Collections() {
		m := playthroughModel(t, int64(30+i))
		if len(m.roster()) == 0 {
			t.Fatalf("collection %q has an empty roster", col.ID)
		}
		if !enterGame(t, m, col.ID, "") {
			continue // edition does not unlock an opponent in this collection
		}
		playableCollections++
		for hand := 0; hand < 2; hand++ {
			if m.Modal != "" {
				break
			}
			playHand(t, m, hand)
			assertMatchSane(t, m)
			played++
		}
	}
	if playableCollections == 0 {
		t.Fatal("no collection had a playable opponent")
	}
	if played < 2*playableCollections {
		t.Fatalf("played %d hands across %d collections", played, playableCollections)
	}
}

// TestPlaythroughLevelResultAdvances plays a level out, takes the level-result
// modal with Enter and confirms the next level deals a fresh match.
func TestPlaythroughLevelResultAdvances(t *testing.T) {
	m := playthroughModel(t, 7)
	if !enterGame(t, m, DefaultCollectionID, "amy") {
		t.Skip("no accessible opponent in this edition")
	}
	stage := m.Stage
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if m.Modal != "levelresult" {
		t.Fatalf("level win did not open the level-result modal: %q", m.Modal)
	}
	pressNamed(m, tea.KeyEnter)
	if m.Modal != "" {
		t.Fatalf("Continue left the modal open: %q", m.Modal)
	}
	if m.Stage != stage+1 {
		t.Fatalf("level did not advance: %d -> %d", stage, m.Stage)
	}
	if m.Game == nil {
		t.Fatal("no fresh match after the level transition")
	}
	assertMatchSane(t, m)
	playHand(t, m, 0)
	assertMatchSane(t, m)
}

// TestPlaythroughVictoryThenRematch wins the final level, then asks for a rematch
// and confirms a clean level-1 run.
func TestPlaythroughVictoryThenRematch(t *testing.T) {
	m := playthroughModel(t, 3)
	if !enterGame(t, m, DefaultCollectionID, "chloe") {
		t.Skip("no accessible opponent in this edition")
	}
	m.Stage = run.MaxLevel
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	if m.Phase != "victory" || m.Stage != 5 || m.Modal != "" {
		t.Fatalf("final level win should land on unobstructed image 5: stage=%d phase=%q modal=%q", m.Stage, m.Phase, m.Modal)
	}
	pressNamed(m, tea.KeyEscape) // Esc opens victory menu
	if m.Modal != "victory" {
		t.Fatalf("Esc did not open the victory modal: %q", m.Modal)
	}
	pressRune(m, 'r') // "r" rematches straight away
	if m.Modal != "" {
		t.Fatalf("rematch left the victory modal open: %q", m.Modal)
	}
	if m.Stage != run.MinLevel {
		t.Fatalf("rematch starts at level %d, want %d", m.Stage, run.MinLevel)
	}
	if m.Game == nil {
		t.Fatal("rematch did not deal a match")
	}
	assertMatchSane(t, m)
	playHand(t, m, 1)
	assertMatchSane(t, m)
}

// TestPlaythroughSoakPlaysSeveralRuns plays four hands in each of three runs
// with different deterministic seeds. It is the "walk the game a few times"
// safety net: any panic or broken invariant in the shipped loop fails here.
func TestPlaythroughSoakPlaysSeveralRuns(t *testing.T) {
	total := 0
	for runIndex := 0; runIndex < 3; runIndex++ {
		m := playthroughModel(t, int64(50+runIndex))
		if !enterGame(t, m, DefaultCollectionID, "") {
			continue
		}
		for hand := 0; hand < 4; hand++ {
			if m.Modal != "" {
				pressNamed(m, tea.KeyEnter)
				if m.Game == nil {
					break
				}
			}
			playHand(t, m, hand%3)
			assertMatchSane(t, m)
			total++
		}
	}
	if total < 12 {
		t.Fatalf("soak played %d hands, want at least 12", total)
	}
}
