package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestEnterTitleRestartsIntroAndResets verifies returning to the title screen
// from character selection restores the default title focus and (re)starts the
// intro theme through the music seam.
func TestEnterTitleRestartsIntroAndResets(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	m.resize(104, 40) // the terminal is already sized at this point
	m.OpeningFocus = 1
	var log []string
	m.musicHook = func(s string) { log = append(log, s) }
	m.enterTitle()
	if m.Screen != "opening" {
		t.Fatalf("screen=%s want opening", m.Screen)
	}
	if m.OpeningFocus != 0 {
		t.Fatalf("title focus not reset: %d", m.OpeningFocus)
	}
	if len(log) != 1 || log[0] != "play" {
		t.Fatalf("want [play], got %v", log)
	}
}

// TestRepeatedTitleVisitsDoesNotAccumulate verifies two full title->select
// round trips leave exactly one timer/audio lifecycle active each time.
func TestRepeatedTitleVisitsDoesNotAccumulate(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	m.resize(104, 40)
	var log []string
	m.musicHook = func(s string) { log = append(log, s) }
	for i := 0; i < 2; i++ {
		m.enterTitle() // play
		if m.Screen != "opening" {
			t.Fatal("not on opening")
		}
		m.goScreen("select") // fade
	}
	// Exactly one "play" and one "fade" per round trip.
	if len(log) != 4 {
		t.Fatalf("round trips produced wrong music log: %v", log)
	}
	if log[0] != "play" || log[1] != "fade" || log[2] != "play" || log[3] != "fade" {
		t.Fatalf("unexpected music sequence: %v", log)
	}
}

// TestSelectTabFocusAndTitleButton verifies Tab cycles the selection focus and
// Enter on the Title screen button returns to the opening screen.
func TestSelectTabFocusAndTitleButton(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	if m.SelectFocus != 0 {
		t.Fatalf("initial SelectFocus=%d", m.SelectFocus)
	}
	m.key("tab") // grid -> Continue
	if m.SelectFocus != 1 {
		t.Fatalf("tab: SelectFocus=%d want 1", m.SelectFocus)
	}
	m.key("tab") // Continue -> Gallery
	if m.SelectFocus != 2 {
		t.Fatalf("tab: SelectFocus=%d want 2", m.SelectFocus)
	}
	m.key("tab") // Gallery -> Collections
	if m.SelectFocus != 3 {
		t.Fatalf("tab: SelectFocus=%d want 3", m.SelectFocus)
	}
	m.key("tab") // Collections -> Title screen
	if m.SelectFocus != 4 {
		t.Fatalf("tab: SelectFocus=%d want 4", m.SelectFocus)
	}
	m.key("enter") // activate Title screen
	if m.Screen != "opening" {
		t.Fatalf("screen=%s want opening", m.Screen)
	}
}

// TestSelectCollectionsButtonReturnsToCollectionScreen verifies both keyboard
// activation and mouse click on the Collections button return to collection selection.
func TestSelectCollectionsButtonReturnsToCollectionScreen(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("select")
	m.key("tab") // Continue
	m.key("tab") // Gallery
	m.key("tab") // Collections
	m.key("enter")
	if m.Screen != "collection" {
		t.Fatalf("keyboard Collections -> screen=%q want collection", m.Screen)
	}
	m.goScreen("select")
	click(m, guiHit(t, m, "collections"))
	if m.Screen != "collection" {
		t.Fatalf("mouse Collections -> screen=%q want collection", m.Screen)
	}
}

// TestSelectUpReturnsFocusToGrid verifies Up moves focus from the action row
// back to the character grid without changing the selected character.
func TestSelectUpReturnsFocusToGrid(t *testing.T) {
	m := fixture()
	m.goScreen("select")
	m.key("down") // focus the primary action (Continue)
	if m.SelectFocus != 1 {
		t.Fatalf("down: SelectFocus=%d want 1", m.SelectFocus)
	}
	before := m.Selected
	m.key("up")
	if m.SelectFocus != 0 {
		t.Fatalf("up did not return focus to grid: %d", m.SelectFocus)
	}
	if m.Selected != before {
		t.Fatal("up changed the selected character")
	}
}

// TestTitleMusicSurvivesTemporaryTooSmall verifies a temporary shrink below
// the minimum only changes what is rendered - the theme keeps playing on the
// same player and is neither stopped nor restarted when the terminal grows
// back.
func TestTitleMusicSurvivesTemporaryTooSmall(t *testing.T) {
	m := openingModel()
	var log []string
	m.musicHook = func(s string) { log = append(log, s) }
	m.Init() // size still unknown -> no music
	if len(log) != 0 {
		t.Fatalf("want no music before size known, got %v", log)
	}
	m.resize(104, 40) // usable -> play
	if len(log) != 1 || log[0] != "play" {
		t.Fatalf("want [play], got %v", log)
	}
	m.resize(120, 30) // below minimum -> render only, no stop
	if len(log) != 1 {
		t.Fatalf("temporary too-small must not stop music: %v", log)
	}
	m.resize(104, 40) // back to usable -> no restart
	if len(log) != 1 || log[0] != "play" {
		t.Fatalf("want exactly one [play], got %v", log)
	}
}

// TestResizeHintCentered verifies the too-small screen is centered, bounded,
// and recenters at the tested sizes.
func TestResizeHintCentered(t *testing.T) {
	for _, size := range [][2]int{{120, 30}, {104, 25}, {90, 20}, {60, 15}, {20, 8}} {
		m := fixture()
		m.resize(size[0], size[1])
		lines := strings.Split(m.render().String(), "\n")
		if len(lines) != size[1] {
			t.Fatalf("size %v: %d lines", size, len(lines))
		}
		for y, line := range lines {
			if ansi.StringWidth(line) != size[0] {
				t.Fatalf("size %v row %d width %d", size, y, ansi.StringWidth(line))
			}
		}
		view := m.render().String()
		if size[0] >= 30 && size[1] >= 10 {
			if !strings.Contains(view, "MIDNIGHT ROYALE") || !strings.Contains(view, "Minimum: 100 columns") {
				t.Fatalf("size %v missing welcome content", size)
			}
		} else if !strings.Contains(view, "Resize the terminal") {
			t.Fatalf("size %v missing minimal hint", size)
		}
	}
}

func TestResizeHintAmigaCardGaugesAndASCII(t *testing.T) {
	for _, ascii := range []bool{false, true} {
		for _, sz := range [][2]int{{120, 30}, {83, 34}, {80, 24}, {58, 16}} {
			m := fixture()
			m.Config.ASCII = ascii
			m.resize(sz[0], sz[1])
			plain := ansi.Strip(m.render().String())
			lines := strings.Split(plain, "\n")
			if len(lines) != sz[1] {
				t.Fatalf("ascii=%v %v: rows=%d want %d", ascii, sz, len(lines), sz[1])
			}
			for r, line := range lines {
				if w := ansi.StringWidth(line); w != sz[0] {
					t.Fatalf("ascii=%v %v row %d: width=%d want %d", ascii, sz, r, w, sz[0])
				}
			}
			for _, want := range []string{"MIDNIGHT ROYALE", "size isn't everything", "WIDTH", "HEIGHT", "Minimum: 100 columns", "Q: Quit"} {
				if !strings.Contains(plain, want) {
					t.Fatalf("ascii=%v %v missing %q:\n%s", ascii, sz, want, plain)
				}
			}
			if sz[0] >= 100 && !strings.Contains(plain, "taller") {
				t.Fatalf("ascii=%v %v expected taller prompt when width already ok:\n%s", ascii, sz, plain)
			}
			if sz[0] < 100 && !strings.Contains(plain, "wider") {
				t.Fatalf("ascii=%v %v expected wider prompt when width too small:\n%s", ascii, sz, plain)
			}
			if ascii {
				for _, bad := range []string{"▀", "▄", "█", "░", "╭", "─", "│", "♦", "✦", "↔", "↕", "✓", "↖", "↘"} {
					if strings.Contains(plain, bad) {
						t.Fatalf("ascii=true %v leaked non-ASCII glyph %q", sz, bad)
					}
				}
			}
		}
	}
}
