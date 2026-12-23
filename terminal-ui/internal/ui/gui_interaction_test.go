package ui

import (
	tea "charm.land/bubbletea/v2"
	"testing"
)

func guiHit(t *testing.T, m *Model, id string) Hit {
	t.Helper()
	for _, h := range m.render().Hits {
		if h.ID == id {
			return h
		}
	}
	t.Fatalf("missing hit %s", id)
	return Hit{}
}
func TestGUIRequestedControls(t *testing.T) {
	t.Run("hover", func(t *testing.T) {
		m := fixture()
		m.goScreen("select")
		h := guiHit(t, m, "settings")
		before := m.render().String()
		focus := m.SelectFocus
		m.Update(tea.MouseMotionMsg{X: h.X, Y: h.Y})
		if m.render().String() == before {
			t.Fatal("hover did not highlight padded button")
		}
		if m.SelectFocus != focus {
			t.Fatal("hover changed keyboard focus")
		}
		m.Update(tea.MouseMotionMsg{X: 0, Y: 0})
		if m.render().String() != before {
			t.Fatal("hover did not clear")
		}
	})
	t.Run("double-click", func(t *testing.T) {
		m := fixture()
		m.goScreen("select")
		h := guiHit(t, m, "character:chloe")
		p := tea.Mouse{X: h.X, Y: h.Y, Button: tea.MouseLeft}
		m.mouse(p, false)
		if m.Selected != 1 || m.Screen != "select" {
			t.Fatal("single click must select only")
		}
		m.mouse(p, false)
		if m.Screen != "intro" {
			t.Fatal("double click must open free character")
		}
	})
	t.Run("navigation-sound", func(t *testing.T) {
		m := fixture()
		m.goScreen("select")
		log := recordSfx(m)
		m.key("up")
		if len(*log) != 0 {
			t.Fatal("no-op navigation sounded")
		}
		m.key("right")
		if len(*log) != 1 || (*log)[0] != "blip" {
			t.Fatalf("navigation sounds=%v", *log)
		}
	})
}
