package ui

import (
	"testing"
)

// TestPauseMenuMainMenuLabel verifies the pause menu reads "Quit to Main Menu"
// and its action opens the abandonment confirmation (not character selection).
func TestPauseMenuMainMenuLabel(t *testing.T) {
	items := pauseItems()
	if len(items) != 4 {
		t.Fatalf("pause items = %d", len(items))
	}
	if items[2].id != "characters" || items[2].label != "Quit to Main Menu" {
		t.Fatalf("pause item 2 = %+v", items[2])
	}
	m := fixture()
	m.pauseActivateID("characters")
	if m.Modal != "quittomenu" {
		t.Fatalf("Quit to Main Menu did not open the confirmation: modal=%q", m.Modal)
	}
}

// TestSelectDownFocusesActionsAndUpReturnsToCharacter verifies the two logical
// focus areas: Down moves from the grid to the action row, Left/Right walk its
// actions, and Up returns to the same character without resetting selection.
func TestSelectDownFocusesActionsAndUpReturnsToCharacter(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	m.key("right") // choose a non-Amy character (Chloe)
	sel := m.Selected
	if sel == 0 {
		t.Fatal("right did not move off Amy")
	}
	m.key("down")
	if m.SelectFocus != 1 {
		t.Fatalf("down: SelectFocus=%d want 1", m.SelectFocus)
	}
	if m.Selected != sel {
		t.Fatal("down changed the selected character")
	}
	m.key("right")
	if m.SelectFocus != 2 {
		t.Fatalf("right in action row: SelectFocus=%d want 2", m.SelectFocus)
	}
	m.key("up")
	if m.SelectFocus != 0 {
		t.Fatalf("up: SelectFocus=%d want 0", m.SelectFocus)
	}
	if m.Selected != sel {
		t.Fatal("up did not preserve the selected character")
	}
}

// TestSelectActionRowRemembersFocus verifies repeated Down/Up returns to the
// last focused action rather than always resetting to Continue.
func TestSelectActionRowRemembersFocus(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	m.key("down") // Continue
	m.key("right")
	m.key("right")
	m.key("right")
	m.key("right") // the last of the five actions (Settings)
	if m.SelectFocus != 5 {
		t.Fatalf("SelectFocus=%d want 5", m.SelectFocus)
	}
	m.key("up") // grid
	if m.SelectFocus != 0 {
		t.Fatalf("up: SelectFocus=%d want 0", m.SelectFocus)
	}
	m.key("down") // back to remembered action
	if m.SelectFocus != 5 {
		t.Fatalf("down should remember Settings: SelectFocus=%d", m.SelectFocus)
	}
}

// TestSelectUpDoesNotJumpByThree verifies the old three-character Up/Down jump
// is gone: Up stays on the grid, Down focuses the actions.
func TestSelectUpDoesNotJumpByThree(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	m.Selected = 0
	m.key("up")
	if m.Selected != 0 {
		t.Fatalf("up jumped the character grid: Selected=%d", m.Selected)
	}
	m.key("down")
	if m.SelectFocus != 1 {
		t.Fatalf("down: SelectFocus=%d want 1", m.SelectFocus)
	}
	if m.Selected != 0 {
		t.Fatalf("down moved the character: Selected=%d", m.Selected)
	}
}

// TestSelectActionFocusClampedWhenStale verifies a remembered action index can
// never exceed the available buttons.
func TestSelectActionFocusClampedWhenStale(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	m.SelectActionFocus = 99
	m.key("down")
	want := len(m.selectButtons())
	if m.SelectFocus != want {
		t.Fatalf("stale focus not clamped: SelectFocus=%d want %d", m.SelectFocus, want)
	}
	if m.SelectActionFocus != want {
		t.Fatalf("remembered focus not clamped: %d want %d", m.SelectActionFocus, want)
	}
}

// TestSelectTabAndArrowsShareFocusState verifies Tab/Shift+Tab and the arrow
// keys update the same focus state without conflicting selections.
func TestSelectTabAndArrowsShareFocusState(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	m.key("tab") // grid -> Continue
	if m.SelectFocus != 1 || m.SelectActionFocus != 1 {
		t.Fatalf("tab: focus=%d remembered=%d", m.SelectFocus, m.SelectActionFocus)
	}
	m.key("tab") // Continue -> Gallery
	if m.SelectFocus != 2 {
		t.Fatalf("tab: SelectFocus=%d want 2", m.SelectFocus)
	}
	m.key("tab") // Gallery -> Title screen
	if m.SelectFocus != 3 {
		t.Fatalf("tab: SelectFocus=%d want 3", m.SelectFocus)
	}
	m.key("shift+tab") // Title screen -> Gallery
	if m.SelectFocus != 2 || m.SelectActionFocus != 2 {
		t.Fatalf("shift+tab: focus=%d remembered=%d", m.SelectFocus, m.SelectActionFocus)
	}
	m.key("shift+tab") // Gallery -> Continue
	if m.SelectFocus != 1 || m.SelectActionFocus != 1 {
		t.Fatalf("shift+tab: focus=%d remembered=%d", m.SelectFocus, m.SelectActionFocus)
	}
	m.key("up")   // grid
	m.key("down") // remembered Continue
	if m.SelectFocus != 1 {
		t.Fatalf("down after tab cycle: SelectFocus=%d want 1", m.SelectFocus)
	}
}

// TestSelectEnterActivatesFocusedAction verifies Enter activates the focused
// action and, from the grid, still opens the selected character.
func TestSelectEnterActivatesFocusedAction(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	m.key("down") // focus Continue
	m.key("enter")
	if m.Screen != "intro" { // Amy is free, so Continue opens the intro
		t.Fatalf("Enter on Continue: screen=%s want intro", m.Screen)
	}
}

// TestSelectPagingPreserved verifies Page Up / Page Down still page the grid.
func TestSelectPagingPreserved(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	m.key("pgdown")
	if m.Selected != 3 { // page 1 starts at index 3 (Jenny)
		t.Fatalf("pgdown: Selected=%d want 3", m.Selected)
	}
	if m.SelectFocus != 0 {
		t.Fatalf("pgdown changed focus: %d", m.SelectFocus)
	}
	m.key("pgup")
	if m.Selected != 0 {
		t.Fatalf("pgup: Selected=%d want 0", m.Selected)
	}
}
