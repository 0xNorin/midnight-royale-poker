package ui

import "testing"

func TestFreshCharacterStartsWithCleanHand(t *testing.T) {
	m := fixture()
	m.Held[2] = false
	m.Hand = 4
	m.Bet = 180
	m.selectCharacter(1)
	m.goScreen("intro")
	m.activate()
	if m.Held != [5]bool{true, true, true, true, true} || m.Hand != 0 || m.Bet != 40 || m.SelectedCard != 0 {
		t.Fatal("previous character leaked into new hand")
	}
}
func TestSettingsReturnToPausedGameWithoutOpeningDrawer(t *testing.T) {
	m := fixture()
	m.Scroll = 9
	m.toggle()
	m.Modal = "pause"
	press(m, "s")
	if m.Screen != "settings" {
		t.Fatal("settings")
	}
	press(m, "space")
	press(m, "esc")
	if m.Screen != "game" || m.DrawerOpen || m.Scroll != 9 {
		t.Fatal("settings lost the game context")
	}
}
