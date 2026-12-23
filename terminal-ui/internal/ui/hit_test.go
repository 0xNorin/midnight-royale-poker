package ui

import (
	tea "charm.land/bubbletea/v2"
	"testing"
)

func findHit(t *testing.T, m *Model, id string) Hit {
	t.Helper()
	for _, h := range m.render().Hits {
		if h.ID == id {
			return h
		}
	}
	t.Fatalf("missing hit %s", id)
	return Hit{}
}
func click(m *Model, h Hit) { m.mouse(tea.Mouse{X: h.X, Y: h.Y, Button: tea.MouseLeft}, false) }
func TestClickableDrawerCardActionAndModal(t *testing.T) {
	m := fixture()
	m.Scroll = 7
	click(m, findHit(t, m, "card:3"))
	if m.SelectedCard != 3 || m.Focus != "cards" {
		t.Fatal("card mouse focus")
	}
	if m.Held[3] {
		t.Fatal("card click must toggle discard selection")
	}
	press(m, "enter")
	if !m.Held[3] {
		t.Fatal("enter must toggle discard back to keep")
	}
	click(m, findHit(t, m, "action:0"))
	if m.Phase != "bet" || m.Scroll != 7 {
		t.Fatal("action or scroll")
	}
	click(m, findHit(t, m, "drawer"))
	if m.DrawerOpen {
		t.Fatal("close")
	}
	click(m, findHit(t, m, "drawer"))
	if !m.DrawerOpen || m.Focus != "bet" {
		t.Fatal("open focus")
	}
	m.Modal = "help"
	m.mouse(tea.Mouse{X: 30, Y: 28, Button: tea.MouseLeft}, false)
	if m.Phase != "bet" || m.Modal != "help" {
		t.Fatal("modal leaked mouse")
	}
}
