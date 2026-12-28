package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/run"
)

func TestAmigaVictoryCrownSpriteUniformEvenDimensions(t *testing.T) {
	if len(spriteVictoryCrown) == 0 || len(spriteVictoryCrown)%2 != 0 {
		t.Fatalf("spriteVictoryCrown height = %d, want positive even", len(spriteVictoryCrown))
	}
	w := len(spriteVictoryCrown[0])
	for i, row := range spriteVictoryCrown {
		if len(row) != w {
			t.Fatalf("spriteVictoryCrown row %d width = %d, want %d", i, len(row), w)
		}
	}
}

func TestLevelResultModalCompactCenteredAndInsideFrame(t *testing.T) {
	cases := []struct {
		name      string
		tr        run.Transition
		wantTitle string
		wantStage string
	}{
		{"advance", run.Transition{Kind: run.Advance, NextLevel: 2}, "LEVEL CLEARED", "Next level: 2"},
		{"retreat", run.Transition{Kind: run.Retreat, NextLevel: 2}, "HAND LOST", "Back to level 2"},
		{"retry", run.Transition{Kind: run.Retry, NextLevel: 1}, "TRY AGAIN", "Free retry"},
	}
	for _, size := range [][2]int{{100, 35}, {104, 40}, {141, 52}} {
		for _, tc := range cases {
			m := fixture()
			m.resize(size[0], size[1])
			m.goScreen("game")
			m.Phase = "match"
			m.LevelTransition = tc.tr
			m.openModal("levelresult")

			c := m.render()
			plain := ansi.Strip(c.String())
			if !strings.Contains(plain, tc.wantTitle) {
				t.Fatalf("%dx%d %s: missing title %q", size[0], size[1], tc.name, tc.wantTitle)
			}
			if !strings.Contains(plain, tc.wantStage) {
				t.Fatalf("%dx%d %s: missing body fragment %q", size[0], size[1], tc.name, tc.wantStage)
			}

			// Verify Continue hit target sits strictly inside the modal frame
			// (regression guard for the legacy dangling button below the border).
			var cont Hit
			for _, h := range c.Hits {
				if h.ID == "level-continue" {
					cont = h
					break
				}
			}
			if cont.ID == "" {
				t.Fatalf("%dx%d %s: missing level-continue hit", size[0], size[1], tc.name)
			}
			mw := min(60, size[0]-4)
			mh := 14
			mx := (size[0] - mw) / 2
			my := (size[1] - mh) / 2
			if cont.X <= mx || cont.X+cont.W >= mx+mw || cont.Y <= my || cont.Y+cont.H > my+mh-1 {
				t.Fatalf("%dx%d %s: Continue hit %+v escapes modal interior (%d,%d,%d,%d)",
					size[0], size[1], tc.name, cont, mx, my, mw, mh)
			}

			// Hover on level-continue activates cleanly.
			m.mouseMotion(tea.Mouse{X: cont.X + 1, Y: cont.Y})
			if m.HoverID != "level-continue" {
				t.Fatalf("%dx%d %s: hover on level-continue failed (got %q)", size[0], size[1], tc.name, m.HoverID)
			}
		}
	}
}

func TestOutcomeModalsASCIIFallbackHasNoBlockGlyphs(t *testing.T) {
	disallowed := []rune{'▀', '▄', '▌', '▐', '█', '╭', '╮', '╰', '╯', '─', '│', '✦', '◆', '◈', '◇', '✕', '↺', '★'}
	checkNoUnicode := func(label, s string) {
		t.Helper()
		for _, r := range disallowed {
			if strings.ContainsRune(s, r) {
				t.Fatalf("%s ASCII frame leaked Unicode rune %q", label, r)
			}
		}
	}

	for _, tr := range []run.Transition{
		{Kind: run.Advance, NextLevel: 2},
		{Kind: run.Retreat, NextLevel: 1},
		{Kind: run.Retry, NextLevel: 1},
	} {
		m := fixture()
		m.Config.ASCII = true
		m.resize(100, 35)
		m.Phase = "match"
		m.LevelTransition = tr
		c := newCanvas(m.W, m.H, m.theme().BG)
		c.ASCII = true
		m.levelResultModal(c, m.theme())
		checkNoUnicode("levelresult/"+tr.Kind.String(), ansi.Strip(c.String()))
	}

	m := scoredModel(t)
	m.Config.ASCII = true
	m.resize(100, 35)
	m.thisRunScore = 9500
	m.runLostHands = 2
	m.runNewBest = true
	c := newCanvas(m.W, m.H, m.theme().BG)
	c.ASCII = true
	m.victoryModal(c, m.theme())
	checkNoUnicode("victoryModal", ansi.Strip(c.String()))

	c2 := newCanvas(m.W, m.H, m.theme().BG)
	c2.ASCII = true
	m.victoryPlaque(c2, m.theme())
	checkNoUnicode("victoryPlaque", ansi.Strip(c2.String()))
}
