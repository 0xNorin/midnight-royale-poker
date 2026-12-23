package ui

import (
	"github.com/charmbracelet/x/ansi"
	"slices"
	"testing"
)

func TestArtworkRowsAreByteIdenticalAboveDrawer(t *testing.T) {
	m := fixture()
	m.Scroll = 11
	m.Reveal = 14
	closed := m.DrawerOpen
	m.DrawerOpen = false
	m.Reveal = 0
	a := m.render()
	m.DrawerOpen = closed
	m.Reveal = 14
	b := m.render()
	for y := 2; y < m.geometry().DrawerY; y++ {
		if !slices.Equal(a.row(y), b.row(y)) {
			t.Fatalf("art jumped at %d", y)
		}
	}
	m.toggle()
	restored := m.render()
	for y := 2; y < m.H-2; y++ {
		if !slices.Equal(a.row(y), restored.row(y)) {
			t.Fatalf("art did not restore at %d", y)
		}
	}
}
func TestScreenControlsStayInsideGrid(t *testing.T) {
	m := fixture()
	for _, size := range [][2]int{{100, 35}, {104, 40}, {104, 50}, {120, 40}, {160, 50}, {180, 55}} {
		m.resize(size[0], size[1])
		for _, th := range []string{"midnight-royale"} {
			for _, s := range ScreenOrder {
				m.goScreen(s)
				c := m.render()
				for _, h := range c.Hits {
					if h.X < 0 || h.Y < 0 || h.X+h.W > m.W || h.Y+h.H > m.H {
						t.Fatalf("out of bounds %v %s %s: %+v", size, th, s, h)
					}
				}
				for y, l := range c.lines() {
					if ansi.StringWidth(l) != m.W {
						t.Fatalf("row width %s %s %d", th, s, y)
					}
				}
			}
		}
	}
}
