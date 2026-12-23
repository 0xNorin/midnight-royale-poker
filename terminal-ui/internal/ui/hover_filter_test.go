package ui

import (
	tea "charm.land/bubbletea/v2"
	"testing"
)

func TestHoverFiltersMotionWithoutSideEffects(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	h := guiHit(t, m, "settings")
	motion := tea.MouseMotionMsg{X: h.X, Y: h.Y}
	if FilterUnchangedHover(m, motion) == nil {
		t.Fatal("new hover was filtered")
	}
	log := recordSfx(m)
	_, cmd := m.Update(motion)
	if cmd != nil || len(*log) != 0 {
		t.Fatal("hover scheduled commands/audio/IO")
	}
	m.Assets = nil
	for i := 0; i < 1000; i++ {
		if FilterUnchangedHover(m, motion) != nil {
			t.Fatal("redundant motion reaches Update/View")
		}
	}
	for _, msg := range []tea.Msg{tea.MouseClickMsg{Button: tea.MouseLeft}, tea.MouseReleaseMsg{Button: tea.MouseLeft}, tea.MouseWheelMsg{Button: tea.MouseWheelDown}, tea.KeyPressMsg{Code: tea.KeyEnter}} {
		if FilterUnchangedHover(m, msg) == nil {
			t.Fatal("non-motion input filtered")
		}
	}
	if FilterUnchangedHover(m, tea.MouseMotionMsg{X: 0, Y: 0}) == nil {
		t.Fatal("mouse leave filtered")
	}
	m.clearPointer()
	if len(m.hoverHits) != 0 || m.HoverID != "" || m.lastCardClick != "" {
		t.Fatal("stale pointer state")
	}
}
