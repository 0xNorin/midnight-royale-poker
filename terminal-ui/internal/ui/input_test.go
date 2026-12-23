package ui

import (
	tea "charm.land/bubbletea/v2"
	"testing"
)

func TestVisibleLayerOwnsInput(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.Scroll = 9
	m.Modal = "help"
	press(m, "space")
	if !m.DrawerOpen || m.Scroll != 9 {
		t.Fatal("modal leaked Space")
	}
	press(m, "esc")
	g := m.geometry()
	m.mouse(tea.Mouse{X: 20, Y: g.DrawerY + 4, Button: tea.MouseWheelDown}, true)
	if m.Scroll != 9 {
		t.Fatal("drawer wheel leaked")
	}
	m.mouse(tea.Mouse{X: 20, Y: 4, Button: tea.MouseWheelDown}, true)
	if m.Scroll <= 9 {
		t.Fatal("exposed art not scrollable")
	}
	press(m, "space")
	press(m, "end")
	if m.Scroll != 35 {
		t.Fatalf("end %d", m.Scroll)
	}
	m.resize(104, 80)
	if m.Scroll != 0 {
		t.Fatal("resize bounds")
	}
}
func TestInterruptedRevealSettlesOnLatestIntent(t *testing.T) {
	m := fixture()
	m.Config.ReducedMotion = false
	for i := 0; i < 9; i++ {
		press(m, "space")
	}
	for i := 0; i < 10; i++ {
		m.animate()
	}
	if m.DrawerOpen || m.Reveal != 0 || m.Focus != "art" {
		t.Fatal("toggle did not settle")
	}
}
