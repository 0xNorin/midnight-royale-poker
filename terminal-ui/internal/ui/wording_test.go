package ui

// The retired commercial surface must not leave any wording behind. Every
// screen the free game can show is rendered here and scanned for the words a
// shop, a licence or a price tag would need.

import (
	"regexp"
	"strings"
	"testing"
)

var ansiRE = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

// commerceWords is the vocabulary the retired product used. A screen that still
// contains any of these is showing the player a buying decision that no longer
// exists.
var commerceWords = []string{
	"free", "owned", "locked", "unlock", "buy", "purchase", "shop",
	"licence", "license", "price", "€", "entitle", "pack",
}

func renderedText(t *testing.T, m *Model) string {
	t.Helper()
	return ansiRE.ReplaceAllString(m.View().Content, "")
}

func TestNoCommerceWordingInRenderedScreens(t *testing.T) {
	screens := []string{"opening", "collection", "select", "gallery", "intro", "game", "settings"}
	for _, screen := range screens {
		m := fixture()
		m.resize(104, 40)
		m.goScreen(screen)
		assertNoCommerceWording(t, screen, renderedText(t, m))
	}

	// The help overlay restates the keymap, so it needs the same check.
	m := fixture()
	m.resize(104, 40)
	m.goScreen("game")
	m.openModal("help")
	assertNoCommerceWording(t, "help", renderedText(t, m))

	// The pause menu is where a shop row would appear.
	m = fixture()
	m.resize(104, 40)
	m.goScreen("game")
	m.openModal("pause")
	assertNoCommerceWording(t, "pause", renderedText(t, m))
}

func assertNoCommerceWording(t *testing.T, screen, frame string) {
	t.Helper()
	lower := strings.ToLower(frame)
	for _, word := range commerceWords {
		if strings.Contains(lower, word) {
			t.Fatalf("screen %q still shows %q:\n%s", screen, word, frame)
		}
	}
}

// TestRosterTileShowsTheTagNotAnAvailabilityBadge pins the specific report: a
// player must not see FREE next to every character.
func TestRosterTileShowsTheTagNotAnAvailabilityBadge(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("select")
	frame := renderedText(t, m)
	for _, gone := range []string{"FREE", "OWNED", "LOCKED"} {
		if strings.Contains(frame, gone) {
			t.Fatalf("roster still shows %s:\n%s", gone, frame)
		}
	}
	if !strings.Contains(frame, "THE ARRIVAL") {
		t.Fatalf("roster tile no longer shows the character tag:\n%s", frame)
	}
}
