package ui

import (
	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/game"
	"strings"
	"testing"
)

func TestPlayableMockJourneyAndCellBudget(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	press(m, "enter")
	if m.Screen != "intro" {
		t.Fatal("character intro missing")
	}
	press(m, "enter")
	if m.Screen != "game" || !m.DrawerOpen {
		t.Fatal("start")
	}
	press(m, "enter") // toggle card 0 to discard
	press(m, "tab")   // focus actions
	press(m, "enter") // exchange -> bet
	if m.Phase != "bet" {
		t.Fatal("exchange")
	}
	press(m, "tab")
	press(m, "enter")
	if m.Phase != "opponent" {
		t.Fatal("bet")
	}
	m.finishOpponent()
	if m.Phase != "win" {
		t.Fatal("deterministic first win")
	}
	press(m, "enter") // next hand
	if m.Phase != "new" || m.Stage != 1 {
		t.Fatalf("next hand: phase=%s stage=%d", m.Phase, m.Stage)
	}
	for _, size := range [][2]int{{100, 35}, {104, 40}, {104, 50}, {120, 40}, {160, 50}, {180, 55}} {
		m.resize(size[0], size[1])
		m.Reveal = m.geometry().DrawerH
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) != size[1] {
			t.Fatalf("height %v: %d", size, len(lines))
		}
		for y, line := range lines {
			if ansi.StringWidth(line) != size[0] {
				t.Fatalf("width %v row%d =%d", size, y, ansi.StringWidth(line))
			}
		}
	}
}

func TestVictoryScreenShowsYouWonHeadingAndImageFive(t *testing.T) {
	m := fixture()
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Stage = 4
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	view := m.View().Content
	if !strings.Contains(view, "You won!") {
		t.Fatal("victory screen missing 'You won!' heading")
	}
	// Closing the overlay keeps image 5 inspectable; the run never deals again.
	m.Modal = ""
	if m.Stage != 5 {
		t.Fatal("victory screen should show image 5")
	}
	press(m, "space")
	if m.Modal != "victory" {
		t.Fatal("space did not reopen victory actions")
	}
}
