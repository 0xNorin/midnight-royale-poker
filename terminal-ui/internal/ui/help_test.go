package ui

import "testing"

// TestHelpPreservesGameStateAndRestores guards that opening and closing Help
// never resets or advances an in-progress match, and that input does not leak
// through the overlay.
func TestHelpPreservesGameStateAndRestores(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 3
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	token := m.Game.Token()
	m.key("f1")
	if m.Modal != "help" || m.HelpScroll != 0 {
		t.Fatal("F1 did not open help at the top")
	}
	if m.Game == nil || m.Game.Token() != token {
		t.Fatal("help reset the match")
	}
	// Space must not leak through the overlay to the drawer.
	m.key("space")
	if m.Modal != "help" || !m.DrawerOpen {
		t.Fatal("input leaked through help")
	}
	m.key("esc")
	if m.Modal != "" || m.Game.Token() != token {
		t.Fatal("closing help did not restore the match")
	}
}

// TestHelpScrollClampsToContent guards the scroll model: Home/End and PgUp/PgDn
// stay within the rendered viewport and never panic.
func TestHelpScrollClampsToContent(t *testing.T) {
	m := fixture()
	m.key("f1")
	if m.HelpScroll != 0 {
		t.Fatal("help should start at top")
	}
	m.key("pgdown")
	if m.HelpScroll <= 0 {
		t.Fatal("PgDn did not scroll")
	}
	m.key("end")
	m.render() // helpModal clamps HelpScroll
	const viewH = 13
	maxScroll := max(0, len(m.helpLines())-viewH)
	if m.HelpScroll != maxScroll {
		t.Fatalf("End clamps to %d, got %d", maxScroll, m.HelpScroll)
	}
	m.key("home")
	m.render()
	if m.HelpScroll != 0 {
		t.Fatal("Home did not return to top")
	}
}

// TestOpeningHelpFocusDoesNotContinue guards the title screen: with Help
// focused, Enter opens Help instead of continuing, and closing Help returns to
// the title screen without advancing to character selection.
func TestOpeningHelpFocusDoesNotContinue(t *testing.T) {
	m := fixture()
	m.Assets.Intro = introFixture()
	m.goScreen("opening")
	m.OpeningFocus = 1
	m.key("enter")
	if m.Screen != "opening" || m.Modal != "help" {
		t.Fatal("Enter on Help focus should open help, not continue")
	}
	m.key("esc")
	if m.Screen != "opening" || m.Modal != "" {
		t.Fatal("closing help should return to the title screen")
	}
	m.OpeningFocus = 0
	m.key("enter")
	if m.Screen != "collection" {
		t.Fatal("Enter on primary focus should continue to collection selection")
	}
}
