package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/game"
)

func TestSuitInkMapsByIdentityNotPosition(t *testing.T) {
	theme := Theme{Ink: "#101010"}
	for _, suit := range []game.Suit{game.Hearts, game.Diamonds} {
		if got := suitInk(suit, theme); got != "#B33755" {
			t.Fatalf("suit %d ink=%q, want red", suit, got)
		}
	}
	for _, suit := range []game.Suit{game.Clubs, game.Spades} {
		if got := suitInk(suit, theme); got != "#101010" {
			t.Fatalf("suit %d ink=%q, want dark ink", suit, got)
		}
	}
}

// TestCardRendersSingleCenterSuitSymbolByIdentity renders the demo hand
// (spades, hearts, clubs, diamonds, spades) and asserts each card keeps its
// 13x7 geometry, colours by suit identity, and draws exactly one suit
// character in the centre (no 3x3 block-art glyph).
func TestCardRendersSingleCenterSuitSymbolByIdentity(t *testing.T) {
	m := fixture()
	m.Config.ASCII = false
	theme := m.theme()
	// #B33755 rendered as TrueColor foreground (R=179 G=55 B=85).
	red := "38;2;179;55;85"
	slotSuit := []game.Suit{game.Spades, game.Hearts, game.Clubs, game.Diamonds, game.Spades}
	suitChar := map[game.Suit]string{game.Spades: "♠", game.Hearts: "♥", game.Clubs: "♣", game.Diamonds: "♦"}
	blockArt := "▗▖▝▘▀▄█▛▜"
	for slot := 0; slot < 5; slot++ {
		suit := slotSuit[slot]
		card := m.card(slot, 13, theme)
		isRed := suit == game.Hearts || suit == game.Diamonds
		if got := strings.Contains(card, red); got != isRed {
			t.Fatalf("slot %d suit %d red=%v, want %v", slot, suit, got, isRed)
		}
		plain := ansi.Strip(card)
		if strings.ContainsAny(plain, blockArt) {
			t.Fatalf("slot %d still renders a 3x3 block-art glyph", slot)
		}
		lines := strings.Split(plain, "\n")
		if len(lines) != 7 {
			t.Fatalf("slot %d card height %d, want 7", slot, len(lines))
		}
		for _, ln := range lines {
			if got := ansi.StringWidth(ln); got != 13 {
				t.Fatalf("slot %d card width %d, want 13", slot, got)
			}
		}
		// Centre row (index 3) holds exactly one suit character.
		if center := strings.Trim(lines[3], "│ "); center != suitChar[suit] {
			t.Fatalf("slot %d centre = %q, want single suit %q", slot, center, suitChar[suit])
		}
		// The interior rows around the centre must be blank.
		if strings.Trim(lines[2], "│ ") != "" || strings.Trim(lines[4], "│ ") != "" {
			t.Fatalf("slot %d has non-blank interior rows around the centre", slot)
		}
	}
}
