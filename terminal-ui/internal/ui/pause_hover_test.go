package ui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
)

func TestPauseModalFitsContents(t *testing.T) {
	for _, size := range [][2]int{{100, 35}, {104, 40}} {
		m := fixture()
		m.resize(size[0], size[1])
		m.DrawerOpen = false
		m.Reveal = 0
		m.key("esc")
		if m.Modal != "pause" {
			t.Fatal("Escape did not open pause")
		}
		c := m.render()
		lines := strings.Split(ansi.Strip(c.String()), "\n")
		if strings.Contains(ansi.Strip(c.String()), "verified signed") {
			t.Fatal("technical installation sentence remains")
		}
		top, bottom, left, right := -1, -1, -1, -1
		for y, line := range lines {
			runes := []rune(line)
			for x, ch := range runes {
				if ch == '╭' {
					top, left = y, x
				}
				if ch == '╮' {
					right = x
				}
				if ch == '╰' {
					bottom = y
				}
			}
		}
		if top < 0 || bottom < 0 || left < 0 || right >= m.W {
			t.Fatal("missing bounded pause frame")
		}
		for y := top + 1; y < bottom; y++ {
			row := []rune(lines[y])
			if row[left] != '│' || row[right] != '│' {
				t.Fatalf("overwritten border row=%d", y)
			}
			inner := strings.TrimSpace(string(row[left+1 : right]))
			if inner != "" && (row[left+1] != ' ' || row[right-1] != ' ') {
				t.Fatalf("missing inner padding row=%d", y)
			}
		}
		for _, id := range []string{"resume", "settings", "characters", "quit"} {
			h := guiHit(t, m, id)
			if h.X <= left || h.X+h.W >= right || h.Y >= bottom-1 {
				t.Fatalf("action hits border: %+v bottom=%d", h, bottom)
			}
		}
		h := guiHit(t, m, "resume")
		m.mouse(tea.Mouse{X: h.X, Y: h.Y, Button: tea.MouseLeft}, false)
		if m.Modal != "" {
			t.Fatal("Resume click failed")
		}
	}
}
func TestHoverMotionDoesNotRenderArtwork(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	h := guiHit(t, m, "settings")
	m.Assets = nil // a motion lookup must use cached displayed hits, not touch artwork
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("motion rendered artwork: %v", r)
		}
	}()
	m.mouseMotion(tea.Mouse{X: h.X, Y: h.Y})
	if m.HoverID != "settings" {
		t.Fatal("cached hover target not found")
	}
}
