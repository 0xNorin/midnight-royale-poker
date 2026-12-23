package ui

import (
	"slices"
	"strings"
	"testing"

	"midnight-royale/internal/art"
	"midnight-royale/internal/cell"
)

// testArt is a picture made of one repeated character.
func testArt(w, h int, glyph string) *art.Art {
	a, err := art.Parse(strings.Repeat(strings.Repeat(glyph, w)+"\n", h))
	if err != nil {
		panic(err)
	}
	return a
}

func (c *Canvas) lines() []string { return strings.Split(c.String(), "\n") }

// shows reports whether row y contains exactly this styled text.
func (c *Canvas) shows(y int, styled string) bool {
	want, err := cell.Append(nil, styled)
	if err != nil {
		panic(err)
	}
	row := c.row(y)
	for x := 0; x+len(want) <= len(row); x++ {
		if slices.Equal(row[x:x+len(want)], want) {
			return true
		}
	}
	return false
}

func TestCanvasClipsAndLayers(t *testing.T) {
	c := newCanvas(6, 3, "#000000")
	c.put(4, 0, paint("abcd", "#FFFFFF", "#000000", false))
	c.put(-1, 1, "never")
	c.put(6, 1, "never")
	c.put(1, 1, "one\ntwo\nthree")
	c.put(2, 1, paint("X", "#010203", "#040506", true))
	want := []string{"    ab", " oXe  ", " two  "}
	for y, row := range want {
		got := ""
		for _, cl := range c.row(y) {
			got += string(cl.Rune)
		}
		if got != row {
			t.Errorf("row %d = %q, want %q", y, got, row)
		}
	}
	if !c.shows(1, paint("X", "#010203", "#040506", true)) {
		t.Error("the top layer lost its colours")
	}
	src := newCanvas(3, 3, "#111111")
	src.hit("a", 0, 0, 2, 3)
	src.hit("b", 0, 2, 1, 1)
	c.Hits = nil
	c.blit(2, 1, src, 2)
	if len(c.Hits) != 1 || c.Hits[0] != (Hit{"a", 2, 1, 2, 2}) {
		t.Errorf("blit clipped the click targets to %v", c.Hits)
	}
}

func TestPaintPadsBlocks(t *testing.T) {
	c := newCanvas(4, 2, "#000000")
	c.put(0, 0, paint("abc\nd", "#FFFFFF", "#123456", false))
	if !c.shows(1, paint("d  ", "#FFFFFF", "#123456", false)) {
		t.Error("the short line of a block is not padded")
	}
}
