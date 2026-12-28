package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// findCollectionHit returns the hit with the given id from a fresh render, or
// nil when absent.
func findCollectionHit(m *Model, id string) *Hit {
	c := m.render()
	for i := range c.Hits {
		if c.Hits[i].ID == id {
			return &c.Hits[i]
		}
	}
	return nil
}

// plainCell returns the ANSI-stripped character at a visible cell (x, y).
func plainCell(c *Canvas, x, y int) string {
	lines := strings.Split(c.String(), "\n")
	if y < 0 || y >= len(lines) {
		return ""
	}
	r := []rune(ansi.Strip(lines[y]))
	if x < 0 || x >= len(r) {
		return ""
	}
	return string(r[x])
}

// TestCollectionArrowsBesideArtwork verifies the nav arrows sit outside the
// frame edges, vertically centred on the frame, with a small balanced gutter,
// at the minimum, normal and larger widths.
func TestCollectionArrowsBesideArtwork(t *testing.T) {
	for _, sz := range [][2]int{{100, 40}, {104, 40}, {120, 40}, {104, 50}} {
		w, h := sz[0], sz[1]
		m := collectionModel()
		m.resize(w, h)
		_, ay, _ := m.collectionLayout()
		ax, aw, ah := (w-collectionColumns)/2, collectionColumns, collectionRows
		arrowY := ay + ah/2
		if h == 50 && ay <= 5 {
			t.Fatalf("%dx%d: expected vertically centered collection artwork, got ay=%d", w, h, ay)
		}

		prev := findCollectionHit(m, "collection-prev")
		next := findCollectionHit(m, "collection-next")
		if prev == nil || next == nil {
			t.Fatalf("w=%d: missing arrow hits", w)
		}
		// 3x3 tactile Amiga side paddles vertically centred on arrowY.
		if prev.W != 3 || next.W != 3 || prev.H != 3 || next.H != 3 {
			t.Fatalf("w=%d: arrow button size prev=%dx%d next=%dx%d, want 3x3", w, prev.W, prev.H, next.W, next.H)
		}
		// The glyph sits one cell inside the button, keeping it one cell clear
		// of the frame border on each side.
		prevGlyph, nextGlyph := prev.X+1, next.X+1
		if prevGlyph >= ax {
			t.Fatalf("w=%d: left arrow glyph col %d not left of frame %d", w, prevGlyph, ax)
		}
		if nextGlyph <= ax+aw-1 {
			t.Fatalf("w=%d: right arrow glyph col %d not right of frame edge %d", w, nextGlyph, ax+aw-1)
		}
		if prev.Y != arrowY-1 || next.Y != arrowY-1 || !prev.contains(prevGlyph, arrowY) || !next.contains(nextGlyph, arrowY) {
			t.Fatalf("w=%d: arrows not vertically centred on midpoint row (prev=%+v next=%+v want mid %d)", w, prev, next, arrowY)
		}
		if ax-prevGlyph-1 != 1 || nextGlyph-(ax+aw-1)-1 != 1 {
			t.Fatalf("w=%d: glyph not one cell clear of the frame (left=%d right=%d)", w, ax-prevGlyph-1, nextGlyph-(ax+aw-1)-1)
		}

		// The arrow glyph must actually render on the midpoint row inside the paddle.
		c := m.render()
		if got := plainCell(c, prevGlyph, arrowY); got != "<" {
			t.Fatalf("w=%d: left arrow cell = %q, want %q", w, got, "<")
		}
		if got := plainCell(c, nextGlyph, arrowY); got != ">" {
			t.Fatalf("w=%d: right arrow cell = %q, want %q", w, got, ">")
		}
	}
}

// TestCollectionNavRowHasNoArrows verifies the nav row keeps only the pager
// and action buttons (no arrows) and adapts cleanly between 100x35 and 104x40.
func TestCollectionNavRowHasNoArrows(t *testing.T) {
	for _, sz := range [][2]int{{100, 35}, {104, 40}} {
		m := collectionModel()
		m.resize(sz[0], sz[1])
		openHit := findCollectionHit(m, "collection-open")
		if openHit == nil {
			t.Fatalf("%dx%d: missing collection-open hit", sz[0], sz[1])
		}
		if sz[1] >= 38 && openHit.H != 2 {
			t.Fatalf("%dx%d: expected 2-row Arcade Keycap, got H=%d", sz[0], sz[1], openHit.H)
		}
		if sz[1] < 38 && openHit.H != 1 {
			t.Fatalf("%dx%d: expected compact 1-row fallback, got H=%d", sz[0], sz[1], openHit.H)
		}
		if openHit.Y+openHit.H > m.H-1 {
			t.Fatalf("%dx%d: collection nav overlapped footer: %+v", sz[0], sz[1], openHit)
		}
		lines := strings.Split(m.View().Content, "\n")
		navRow := ansi.Strip(lines[openHit.Y])
		for _, glyph := range []string{"<", ">", "‹", "›"} {
			if strings.Contains(navRow, glyph) {
				t.Fatalf("%dx%d: nav row still contains %q: %q", sz[0], sz[1], glyph, navRow)
			}
		}
		if !strings.Contains(navRow, "1 / 3") {
			t.Fatalf("%dx%d: nav row missing pager: %q", sz[0], sz[1], navRow)
		}
		if !strings.Contains(navRow, "Enter: Open") {
			t.Fatalf("%dx%d: nav row missing action: %q", sz[0], sz[1], navRow)
		}
	}
}

// TestCollectionArrowHitNavigates verifies the relocated arrow hit regions
// still drive navigation (with wrapping) and the old bottom row has no nav hit.
func TestCollectionArrowHitNavigates(t *testing.T) {
	m := collectionModel()
	if idx := m.collectionIndex(); idx != 0 {
		t.Fatalf("start index = %d, want 0", idx)
	}
	m.clickHit("collection-prev", time.Now())
	if idx := m.collectionIndex(); idx != 2 {
		t.Fatalf("prev did not wrap: index=%d want 2", idx)
	}
	m.clickHit("collection-next", time.Now())
	if idx := m.collectionIndex(); idx != 0 {
		t.Fatalf("next did not advance: index=%d want 0", idx)
	}

	// The nav hits must not sit on the old bottom row (y == m.H-2).
	for _, id := range []string{"collection-prev", "collection-next"} {
		h := findCollectionHit(m, id)
		if h == nil {
			t.Fatalf("missing %s hit", id)
		}
		if h.Y == m.H-2 {
			t.Fatalf("%s hit still on the bottom nav row", id)
		}
	}
}

// TestCollectionKeyboardNavUnchanged verifies Left/Right still change the
// collection exactly once and wrap.
func TestCollectionKeyboardNavUnchanged(t *testing.T) {
	m := collectionModel()
	m.key("left")
	if idx := m.collectionIndex(); idx != 2 {
		t.Fatalf("left from 0: index=%d want 2", idx)
	}
	m.key("right")
	if idx := m.collectionIndex(); idx != 0 {
		t.Fatalf("right from 2: index=%d want 0", idx)
	}
	m.key("right")
	if idx := m.collectionIndex(); idx != 1 {
		t.Fatalf("right from 0: index=%d want 1", idx)
	}
}
