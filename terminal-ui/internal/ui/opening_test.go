package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/art"
	"midnight-royale/internal/introanim"
)

func introFixture() *art.Art {
	rows := make([]string, 31)
	for i := range rows {
		rows[i] = strings.Repeat("█", 58)
	}
	rows[28] = "[ ENTER THE NIGHT ]" + strings.Repeat("█", 58-19)
	a, err := art.Parse(strings.Join(rows, "\n"))
	if err != nil {
		panic(err)
	}
	return a
}

func TestOpeningRendersNeonIntroAndIsSkippable(t *testing.T) {
	m := fixture()
	m.Assets.Intro = introFixture()
	m.goScreen("opening")
	m.setOpeningTime(introanim.SettledTime)
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "E N T E R   T H E   N I G H T") || !strings.Contains(view, "0xNorin.app") {
		t.Fatal("opening did not render the animated neon intro prompt and signature")
	}
	press(m, "enter")
	if m.Screen != "collection" {
		t.Fatalf("opening did not skip to collection selection: %s", m.Screen)
	}
}

func TestOpeningFallsBackWithoutIntro(t *testing.T) {
	m := fixture()
	m.Assets.Intro = nil
	m.goScreen("opening")
	view := m.View().Content
	if !strings.Contains(view, "M I D N I G H T   R O Y A L E") || !strings.Contains(view, "Enter") {
		t.Fatal("opening fallback is missing brand or skip affordance")
	}
	press(m, "enter")
	if m.Screen != "collection" {
		t.Fatalf("opening fallback did not skip to collection selection: %s", m.Screen)
	}
}
