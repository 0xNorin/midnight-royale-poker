package ui

import (
	"testing"

	"midnight-royale/internal/game"
	"midnight-royale/internal/run"
)

// quitToMenuRealMatch builds a non-demo model with a live deterministic match
// and no save persistence, mirroring the existing real-game lifecycle tests.
func quitToMenuRealMatch(t *testing.T) *Model {
	t.Helper()
	m := fixture()
	m.Config.DeterministicSeed = 1
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestQuitToMenuNoPreservesRun verifies the "No" branch closes the
// confirmation, returns to the pause menu, and leaves the active run intact.
func TestQuitToMenuNoPreservesRun(t *testing.T) {
	m := quitToMenuRealMatch(t)
	active := m.Game
	stage := m.Stage

	if err := m.applyHumanAction(game.Bet, 50); err != nil {
		t.Fatal(err)
	}
	stacks := m.Game.Stacks()
	phase := m.Game.Phase()

	m.openModal("pause")
	m.pauseActivateID("characters")
	if m.Modal != "quittomenu" {
		t.Fatalf("Quit to Main Menu did not open confirmation: %q", m.Modal)
	}
	m.quitToMenuChoice(false) // No
	if m.Modal != "pause" {
		t.Fatalf("No did not return to pause: %q", m.Modal)
	}
	if m.Game != active {
		t.Fatal("No discarded the active session")
	}
	if m.Game.Stacks() != stacks {
		t.Fatalf("stacks changed: got %v want %v", m.Game.Stacks(), stacks)
	}
	if m.Game.Phase() != phase {
		t.Fatalf("phase changed: %v != %v", m.Game.Phase(), phase)
	}
	if m.Stage != stage {
		t.Fatalf("stage changed: %d != %d", m.Stage, stage)
	}
	// Gameplay still works: Resume closes the pause menu and the session lives on.
	m.pauseActivateID("resume")
	if m.Modal != "" {
		t.Fatalf("resume did not close pause: %q", m.Modal)
	}
	if m.Game != active {
		t.Fatal("resume lost the active session")
	}
}

// TestQuitToMenuYesAbandonsRun verifies the "Yes" branch discards the active
// run and returns to character selection with no hidden resumable session.
func TestQuitToMenuYesAbandonsRun(t *testing.T) {
	m := quitToMenuRealMatch(t)
	selected := m.Selected
	collection := m.SelectedCollection

	m.openModal("pause")
	m.pauseActivateID("characters")
	m.quitToMenuChoice(true) // Yes

	if m.Screen != "select" {
		t.Fatalf("Yes did not reach character selection: %s", m.Screen)
	}
	if m.Game != nil {
		t.Fatal("Yes left a resumable m.Game")
	}
	if m.Bot != nil {
		t.Fatal("Yes left m.Bot set")
	}
	if m.Stage != run.MinLevel {
		t.Fatalf("stage not reset: %d", m.Stage)
	}
	if m.Showdown != nil {
		t.Fatal("showdown state not cleared")
	}
	if m.opponentRevealPending || m.opponentRevealScheduled {
		t.Fatal("opponent reveal state not cleared")
	}
	if m.dealReveal {
		t.Fatal("deal reveal state not cleared")
	}
	// Persistent selection is preserved.
	if m.Selected != selected || m.SelectedCollection != collection {
		t.Fatalf("selection changed: %d/%s != %d/%s", m.Selected, m.SelectedCollection, selected, collection)
	}
}

// TestFreshStartAfterAbandon verifies that starting a character after
// abandonment creates a completely fresh run with no leaked hand/chips/state.
func TestFreshStartAfterAbandon(t *testing.T) {
	m := quitToMenuRealMatch(t)
	if err := m.applyHumanAction(game.Bet, 50); err != nil {
		t.Fatal(err)
	}

	m.openModal("pause")
	m.pauseActivateID("characters")
	m.quitToMenuChoice(true) // Yes
	if m.Screen != "select" {
		t.Fatalf("expected select, got %s", m.Screen)
	}

	// Start the selected character through the normal flow.
	m.activate() // select -> intro
	if m.Screen != "intro" {
		t.Fatalf("expected intro, got %s", m.Screen)
	}
	m.activate() // intro -> startRealMatch -> game
	if m.Screen != "game" || m.Game == nil {
		t.Fatalf("fresh run not started: screen=%s game=%v", m.Screen, m.Game)
	}
	if m.Game.Stacks() != [2]int{475, 475} {
		t.Fatalf("fresh run stacks wrong: %v", m.Game.Stacks())
	}
	if m.Stage != run.MinLevel {
		t.Fatalf("fresh run stage wrong: %d", m.Stage)
	}
	if m.Hand != 1 {
		t.Fatalf("fresh run hand wrong: %d", m.Hand)
	}
}

// TestPauseResumeUnchanged guards the existing pause Resume behavior.
func TestPauseResumeUnchanged(t *testing.T) {
	m := quitToMenuRealMatch(t)
	active := m.Game

	m.openModal("pause")
	m.pauseActivateID("resume")
	if m.Modal != "" {
		t.Fatalf("resume did not close pause: %q", m.Modal)
	}
	if m.Game != active {
		t.Fatal("resume recreated the session")
	}
}
