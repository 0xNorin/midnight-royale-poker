package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/game"
)

// TestOutcomeForMapping verifies the settled-result wording and colour mapping.
func TestOutcomeForMapping(t *testing.T) {
	m := fixture()
	th := m.theme()
	if text, color := m.outcomeFor(true, game.Opponent, th); text != "Split pot" || color != th.Accent {
		t.Fatalf("tie: %q %q", text, color)
	}
	if text, color := m.outcomeFor(false, game.Human, th); text != "You win" || color != th.Good {
		t.Fatalf("human: %q %q", text, color)
	}
	m.Selected = 3 // Jenny
	if text, color := m.outcomeFor(false, game.Opponent, th); text != "Jenny wins" || color != th.Bad {
		t.Fatalf("opponent: %q %q", text, color)
	}
}

// TestSettledOutcomeShowdown verifies the showdown snapshot maps to a banner.
func TestSettledOutcomeShowdown(t *testing.T) {
	m := fixture()
	th := m.theme()
	m.Showdown = &showdownState{Tie: false, Winner: game.Human}
	if text, color, ok := m.settledOutcome(th); !ok || text != "You win" || color != th.Good {
		t.Fatalf("showdown human: %q %q %v", text, color, ok)
	}
	m.Showdown = &showdownState{Tie: true}
	if text, color, ok := m.settledOutcome(th); !ok || text != "Split pot" || color != th.Accent {
		t.Fatalf("showdown tie: %q %q %v", text, color, ok)
	}
}

// TestSettledOutcomeFold verifies a real fold result (no showdown snapshot)
// still maps to a banner outcome.
func TestSettledOutcomeFold(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 11
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	tok := m.Game.Token()
	if err := m.Game.Act(game.Human, game.Check, 0, tok); err != nil {
		t.Fatal(err)
	}
	if err := m.Game.Act(game.Opponent, game.Bet, m.Game.MinBet(), tok); err != nil {
		t.Fatal(err)
	}
	if err := m.Game.Act(game.Human, game.Fold, 0, tok); err != nil {
		t.Fatal(err)
	}
	m.syncEnginePresentation()
	if m.Showdown != nil {
		t.Fatal("fold must not open a showdown snapshot")
	}
	th := m.theme()
	text, color, ok := m.settledOutcome(th)
	if !ok {
		t.Fatal("fold result should map to a banner")
	}
	if color != th.Bad || text != m.character().Name+" wins" {
		t.Fatalf("fold opponent win: %q %q", text, color)
	}
}

// TestResultBannerWidthAndContent verifies the banner is exactly w cells wide,
// centred, and uses solid blocks (## in ASCII fallback).
func TestResultBannerWidthAndContent(t *testing.T) {
	m := fixture()
	th := m.theme()
	for _, w := range []int{98, 102, 80} {
		b := m.resultBanner("You win", th.Good, w, th)
		if got := ansi.StringWidth(b); got != w {
			t.Fatalf("width %d: banner width %d", w, got)
		}
		if !strings.Contains(b, "██ You win ██") {
			t.Fatalf("banner missing block text: %q", b)
		}
	}
	m.Config.ASCII = true
	b := m.resultBanner("You win", th.Good, 98, th)
	if !strings.Contains(b, "## You win ##") {
		t.Fatalf("ASCII banner missing ## blocks: %q", b)
	}
}

// TestShowdownDrawerRendersBanner verifies the banner actually reaches the
// rendered showdown result area.
func TestShowdownDrawerRendersBanner(t *testing.T) {
	m := fixture()
	m.Config.DeterministicSeed = 1
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	playHandToResult(t, m)
	if m.Showdown == nil {
		t.Fatal("no showdown")
	}
	text, _, ok := m.settledOutcome(m.theme())
	if !ok {
		t.Fatal("no settled outcome")
	}
	if !strings.Contains(m.render().String(), "██ "+text+" ██") {
		t.Fatalf("showdown banner missing %q in render", text)
	}
}
