package ui

import (
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
)

func TestIntroDecorAndCollectionBadge(t *testing.T) {
	m := fixture()
	m.Assets.Intro = realAssets(t).Intro
	for _, size := range [][2]int{{100, 35}, {104, 40}} {
		m.resize(size[0], size[1])
		m.goScreen("opening")
		rendered := ansi.Strip(m.render().String())
		if !strings.Contains(rendered, "╭") || !strings.Contains(rendered, "╯") || !strings.Contains(rendered, "E N T E R   T H E   N I G H T") || !strings.Contains(rendered, "0xNorin.app") {
			t.Fatal("missing rounded gold panel around complete title")
		}
		m.goScreen("select")
		rendered = ansi.Strip(m.render().String())
		if size[1] == 35 {
			if !strings.Contains(rendered, "✦ Grand Riviera Hotel Collection ✦") {
				t.Fatal("missing compact collection badge")
			}
		} else if !strings.Contains(rendered, "GRAND RIVIERA") || !strings.Contains(rendered, "HOTEL COLLECTION") || !strings.Contains(rendered, "╭") {
			t.Fatal("missing full Stil A mahogany/brass collection marquee")
		}
		if !strings.Contains(rendered, "Choose your opponent") {
			t.Fatal("heading lost")
		}
		for _, h := range m.render().Hits {
			if h.Y+h.H > m.H {
				t.Fatalf("control overflow %+v", h)
			}
		}
	}
}
