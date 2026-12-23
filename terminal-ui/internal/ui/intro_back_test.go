package ui

import (
	"testing"
)

// TestIntroBackButtonHitbox asserts the visible Back button on the character
// introduction screen sits in the lower-right corner of the intro panel and
// exposes a real clickable hit region within the terminal bounds.
func TestIntroBackButtonHitbox(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("intro")
	h := guiHit(t, m, "intro-back")
	// The Back control sits on the panel's action row, right-aligned inside the
	// panel and one row above its bottom border (never drawn on the border).
	panel := m.introLayout()
	if h.Y != panel.actionY {
		t.Fatalf("back hit row = %d, want the action row %d", h.Y, panel.actionY)
	}
	// c.panel draws its box at width panel.w-2, height panel.h-2, so the actual
	// visible box borders are at panel.x .. panel.x+panel.w-3 and
	// panel.y .. panel.y+panel.h-3.
	boxRight := panel.x + panel.w - 3
	boxBottom := panel.y + panel.h - 3
	if h.Y < panel.y+1 || h.Y >= boxBottom {
		t.Fatalf("back hit row %d is not inside the box (%d..%d)", h.Y, panel.y+1, boxBottom-1)
	}
	if h.X+h.W > boxRight {
		t.Fatalf("back hit right edge %d overlaps the box border at %d", h.X+h.W, boxRight)
	}
	if h.W <= 0 || h.H != 1 {
		t.Fatalf("back hit size = %dx%d, want non-zero width and height 1", h.W, h.H)
	}
	if h.X < 0 || h.X+h.W > m.W || h.Y < 0 || h.Y+h.H > m.H {
		t.Fatalf("back hit (%d,%d,%d,%d) outside %dx%d", h.X, h.Y, h.W, h.H, m.W, m.H)
	}
}

// TestIntroBackButtonSymmetryAndIntactBorder guards against the regression
// where Back overlapped the intro panel's right vertical border. The border
// glyph must stay intact and Back's right margin must match Start game's left
// margin across terminal sizes.
func TestIntroBackButtonSymmetryAndIntactBorder(t *testing.T) {
	for _, sz := range [][2]int{{100, 35}, {104, 40}, {140, 50}} {
		m := fixture()
		m.resize(sz[0], sz[1])
		m.goScreen("intro")
		panel := m.introLayout()
		startHit := guiHit(t, m, "activate")
		backHit := guiHit(t, m, "intro-back")

		boxLeft := panel.x
		boxRight := panel.x + panel.w - 3
		leftMargin := startHit.X - (boxLeft + 1)
		rightMargin := boxRight - (backHit.X + backHit.W)
		if leftMargin != 2 || rightMargin != 2 {
			t.Fatalf("%dx%d: margins left=%d right=%d, want symmetric 2/2 (box=%d..%d start=%+v back=%+v)",
				sz[0], sz[1], leftMargin, rightMargin, boxLeft, boxRight, startHit, backHit)
		}

		c := m.render()
		if got := plainCell(c, boxLeft, panel.actionY); got != "│" {
			t.Fatalf("%dx%d: left border at (%d,%d) = %q, want │", sz[0], sz[1], boxLeft, panel.actionY, got)
		}
		if got := plainCell(c, boxRight, panel.actionY); got != "│" {
			t.Fatalf("%dx%d: right border at (%d,%d) = %q, want │ (Back button clipped border)", sz[0], sz[1], boxRight, panel.actionY, got)
		}
		// Check both unfocused and focused Back states leave the right border intact.
		m.IntroFocus = 1
		cFocused := m.render()
		if got := plainCell(cFocused, boxRight, panel.actionY); got != "│" {
			t.Fatalf("%dx%d focused Back: right border at (%d,%d) = %q, want │", sz[0], sz[1], boxRight, panel.actionY, got)
		}
	}
}

// TestIntroBackMouseClickReturnsToSelection asserts a mouse click on the Back
// button navigates back to the character-selection screen without opening the
// quit dialog.
func TestIntroBackMouseClickReturnsToSelection(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("intro")
	click(m, guiHit(t, m, "intro-back"))
	if m.Screen != "select" {
		t.Fatalf("clicking Back: screen = %q, want select", m.Screen)
	}
	if m.Modal != "" {
		t.Fatalf("clicking Back opened modal %q, want none", m.Modal)
	}
	if m.QuitRequested {
		t.Fatal("clicking Back must never request quit")
	}
}

// TestIntroBackFocusedEnterReturnsToSelection asserts that with keyboard focus
// on the Back button, Enter activates it identically to a mouse click.
func TestIntroBackFocusedEnterReturnsToSelection(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("intro")
	if m.IntroFocus != 0 {
		t.Fatalf("intro focus default = %d, want 0 (Start game)", m.IntroFocus)
	}
	m.key("tab") // Start game (0) -> Back (1)
	if m.IntroFocus != 1 {
		t.Fatalf("tab focus = %d, want 1 (Back)", m.IntroFocus)
	}
	m.key("enter")
	if m.Screen != "select" {
		t.Fatalf("Enter on focused Back: screen = %q, want select", m.Screen)
	}
	if m.Modal != "" || m.QuitRequested {
		t.Fatalf("Enter on focused Back opened modal=%q quit=%v", m.Modal, m.QuitRequested)
	}
}

// TestIntroBackPreservesDestinationState asserts that navigating back from the
// character introduction screen keeps the current collection, character page
// and selected character.
func TestIntroBackPreservesDestinationState(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.SelectedCollection = CollectionAzurePalmsResort
	m.Selected = 5 // a mid-roster Azure Palms character
	m.goScreen("intro")
	before, beforeCollection := m.Selected, m.SelectedCollection
	m.key("esc")
	if m.Screen != "select" {
		t.Fatalf("Esc: screen = %q, want select", m.Screen)
	}
	if m.SelectedCollection != beforeCollection {
		t.Fatalf("collection changed: %v -> %v", beforeCollection, m.SelectedCollection)
	}
	if m.Selected != before {
		t.Fatalf("selected character changed: %d -> %d", before, m.Selected)
	}
}

// TestIntroEscAndBackShareAction asserts Esc and the visible Back button use
// the same back-navigation action and never invoke the quit dialog.
func TestIntroEscAndBackShareAction(t *testing.T) {
	esc := fixture()
	esc.resize(104, 40)
	esc.goScreen("intro")
	esc.key("esc")
	if esc.Screen != "select" || esc.Modal != "" || esc.QuitRequested {
		t.Fatalf("Esc: screen=%q modal=%q quit=%v, want select/none/false",
			esc.Screen, esc.Modal, esc.QuitRequested)
	}

	btn := fixture()
	btn.resize(104, 40)
	btn.goScreen("intro")
	click(btn, guiHit(t, btn, "intro-back"))
	if btn.Screen != "select" || btn.Modal != "" || btn.QuitRequested {
		t.Fatalf("Back: screen=%q modal=%q quit=%v, want select/none/false",
			btn.Screen, btn.Modal, btn.QuitRequested)
	}
}

// TestIntroBackAtMinimumTerminal asserts the Back navigation works at the
// minimum supported 100x35 terminal.
func TestIntroBackAtMinimumTerminal(t *testing.T) {
	m := fixture()
	m.resize(100, 35)
	m.goScreen("intro")
	click(m, guiHit(t, m, "intro-back"))
	if m.Screen != "select" {
		t.Fatalf("screen = %q, want select", m.Screen)
	}
	if m.Modal != "" || m.QuitRequested {
		t.Fatalf("modal=%q quit=%v, want none/false", m.Modal, m.QuitRequested)
	}
}

// TestDetailBackButtonUnchanged asserts the shared intro renderer still gives
// the detail screen its original "back" id and Esc-to-shop routing, so no other
// screen's Back behavior changed.
