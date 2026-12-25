package ui

import (
	tea "charm.land/bubbletea/v2"
	"midnight-royale/internal/art"
	"midnight-royale/internal/sfw"
	"testing"
)

func fixture() *Model {
	scene := testArt(96, 72, "▀")
	a := &Assets{
		Art:           map[string]*art.Art{},
		Faces:         map[string]*art.Art{},
		ArtPackSHA256: sfw.DefaultArtPackSHA256,
		SFWPolicy:     sfw.DefaultPolicy(),
	}
	for _, n := range []string{"amy", "chloe", "ruby", "jenny", "sophie", "vanessa", "candy", "roxanne", "tiffany", "scarlett", "victoria", "electra"} {
		for i := 1; i <= 5; i++ {
			a.Art[artKey(n, i)] = scene
		}
	}
	return New(Config{Screen: "game", ReducedMotion: true, Demo: true, DisableSave: true, AdultContentAccepted: true}, a)
}
func press(m *Model, k string) { m.key(k) }

// openingModel builds a Model parked on the opening screen with no real audio
// and no intro artwork (the music wiring is independent of both).
func openingModel() *Model {
	a := &Assets{Art: map[string]*art.Art{}, Faces: map[string]*art.Art{}, Intro: nil}
	return New(Config{Screen: "opening", DisableSave: true, AdultContentAccepted: true}, a)
}
func TestDrawerPreservesPortraitAndTransfersFocus(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.Scroll = 17
	g := m.geometry()
	if !m.DrawerOpen {
		t.Fatal("new hand must expose controls")
	}
	press(m, "space")
	if m.DrawerOpen || m.Focus != "art" {
		t.Fatal("close focus")
	}
	if m.Scroll != 17 || m.geometry().ArtH != g.ArtH {
		t.Fatal("close changed image")
	}
	press(m, "space")
	if !m.DrawerOpen || m.Focus != "cards" || m.Scroll != 17 {
		t.Fatal("open focus or scroll")
	}
	press(m, "enter")
	if m.Held[0] || !m.DrawerOpen {
		t.Fatal("enter must toggle discard, not close")
	}
	_ = tea.KeyEnter
}
