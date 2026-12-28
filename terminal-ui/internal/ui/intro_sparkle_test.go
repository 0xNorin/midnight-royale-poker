package ui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/introanim"
)

func TestOpeningAnimationLifecycle(t *testing.T) {
	m := fixture()
	m.Config.ReducedMotion = false
	m.Assets.Intro = realAssets(t).Intro
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	m.nowFunc = func() time.Time { return now }

	m.goScreen("opening")
	m.resize(104, 40)
	if m.openingAnimCommand() == nil {
		t.Fatal("no entry animation timer")
	}
	epoch := m.openingAnimEpoch
	for range 8 {
		if m.openingAnimCommand() != nil {
			t.Fatal("timer accumulated on input/redraw")
		}
	}

	// Elapsed-time progression produces distinct animation phases.
	frame0 := m.render().String()
	now = now.Add(1700 * time.Millisecond)
	if !m.advanceOpeningAnim(epoch) {
		t.Fatal("current timer refused at 1.7s")
	}
	if m.openingAnimCommand() == nil {
		t.Fatal("next timer missing after 1.7s tick")
	}
	frame17 := m.render().String()
	if frame17 == frame0 {
		t.Fatal("opening did not animate between 0.0s and 1.7s")
	}

	now = now.Add(2000 * time.Millisecond) // 3.7s: settled gold frame + button
	if !m.advanceOpeningAnim(epoch) {
		t.Fatal("current timer refused at 3.7s")
	}
	settled := ansi.Strip(m.render().String())
	if !strings.Contains(settled, "E N T E R   T H E   N I G H T") || !strings.Contains(settled, "0xNorin.app") {
		t.Fatalf("settled frame at 3.7s missing button or credit")
	}

	// Opening Help modal pauses the timer; closing Help resumes elapsed time without rewinding to 0.
	m.openModal("help")
	if m.openingAnimCommand() != nil || m.openingAnimPending {
		t.Fatal("animation continued while Help modal was open")
	}
	m.Modal = ""
	if m.openingAnimCommand() == nil {
		t.Fatal("animation did not resume after closing Help")
	}
	if sec := m.openingSeconds(); sec < 3.5 {
		t.Fatalf("closing Help rewound opening clock to %.2fs", sec)
	}

	// Leaving opening stops timer immediately and rejects stale epochs.
	activeEpoch := m.openingAnimEpoch
	m.goScreen("select")
	if m.advanceOpeningAnim(activeEpoch) || m.openingAnimCommand() != nil || m.openingAnimPending {
		t.Fatal("animation continued off opening screen")
	}

	// Re-entering via enterTitle starts a fresh epoch at t=0 and rejects stale ticks.
	m.enterTitle()
	if m.openingAnimCommand() == nil {
		t.Fatal("reentry timer missing")
	}
	current := m.openingAnimEpoch
	if m.advanceOpeningAnim(activeEpoch) || m.openingAnimEpoch != current || !m.openingAnimPending {
		t.Fatal("stale timer corrupted reentry")
	}
	if sec := m.openingSeconds(); sec > 0.1 {
		t.Fatalf("reentry did not reset opening clock: %.2fs", sec)
	}

	// Undersize terminal stops ticks; restoring >= 100x35 restarts them.
	m.resize(80, 20)
	if m.openingAnimCommand() != nil || m.openingAnimPending {
		t.Fatal("undersize terminal still ticks")
	}
	m.resize(100, 35)
	if m.openingAnimCommand() == nil {
		t.Fatal("restore size did not restart animation")
	}

	// Reduced Motion stops ticks and renders the settled composition immediately.
	m.Config.ReducedMotion = true
	if m.openingAnimCommand() != nil || m.openingAnimPending {
		t.Fatal("reduced motion still ticks")
	}
	rmView := ansi.Strip(m.render().String())
	if !strings.Contains(rmView, "E N T E R   T H E   N I G H T") || !strings.Contains(rmView, "0xNorin.app") {
		t.Fatal("reduced motion did not render finished composition statically")
	}
}

func TestOpeningSizesGoldBorderAndNonOverlap(t *testing.T) {
	m := fixture()
	m.Config.ReducedMotion = false
	m.Assets.Intro = realAssets(t).Intro

	for _, size := range [][2]int{{100, 35}, {104, 40}, {128, 42}, {160, 54}, {180, 60}} {
		m.goScreen("opening")
		m.resize(size[0], size[1])
		m.setOpeningTime(introanim.SettledTime)
		c := m.render()
		plain := ansi.Strip(c.String())

		// Gold rounded border must enclose both ENTER THE NIGHT and 0xNorin.app.
		a, b := strings.Index(plain, "╭"), strings.Index(plain, "╯")
		if a < 0 || b < a || !strings.Contains(plain[a:b], "E N T E R   T H E   N I G H T") || !strings.Contains(plain[a:b], "0xNorin.app") {
			t.Fatalf("%dx%d: gold frame did not enclose prompt and credit", size[0], size[1])
		}
		// F1: Help control must remain visible and never collide with the activate button.
		act := guiHit(t, m, "activate")
		help := guiHit(t, m, "help")
		if act.Y >= help.Y {
			t.Fatalf("%dx%d: activate button row %d overlaps F1: Help row %d", size[0], size[1], act.Y, help.Y)
		}
	}

	// Verify other screens' layout contracts remain completely unaffected.
	for _, size := range [][2]int{{100, 35}, {104, 40}} {
		m.resize(size[0], size[1])
		m.goScreen("select")
		c := m.render()
		for _, h := range c.Hits {
			if strings.HasPrefix(h.ID, "character:") && (h.W != 30 || h.H != 20) {
				t.Fatal("card resized")
			}
		}
		if m.H == 40 {
			const badgeW = 23
			bx := (m.W - badgeW) / 2
			baseY := m.pickerStartY()
			for row := baseY; row <= baseY+3; row++ {
				seg := ansi.Cut(c.lines()[row], bx, bx+badgeW)
				if w := ansi.StringWidth(ansi.Strip(seg)); w != badgeW {
					t.Fatalf("badge row %d width=%d", row, w)
				}
			}
			if !strings.Contains(ansi.Strip(c.lines()[baseY+1]), "GRAND RIVIERA") || !strings.Contains(ansi.Strip(c.lines()[baseY+2]), "HOTEL COLLECTION") {
				t.Fatal("badge missing hotel collection title lines")
			}
		}
		h := guiHit(t, m, "title")
		m.mouse(tea.Mouse{X: h.X, Y: h.Y, Button: tea.MouseLeft}, false)
		if m.Screen != "opening" {
			t.Fatal("title button hit failed")
		}
	}
}

func TestOpeningSkipDuringAnimationKeyboardAndMouse(t *testing.T) {
	// 1. Enter skips immediately at t=0.2s (mid-entry animation).
	for _, key := range []string{"enter", "space"} {
		m := fixture()
		m.Config.ReducedMotion = false
		m.Assets.Intro = realAssets(t).Intro
		m.goScreen("opening")
		m.resize(104, 40)
		m.setOpeningTime(0.2)
		press(m, key)
		if m.Screen != "collection" {
			t.Fatalf("%s at t=0.2s did not skip opening animation: screen=%q", key, m.Screen)
		}
	}

	// 2. Tab moves focus between ENTER THE NIGHT and F1: Help with visible distinction,
	//    and clicking the settled ENTER THE NIGHT button advances cleanly.
	m := fixture()
	m.Config.ReducedMotion = false
	m.Assets.Intro = realAssets(t).Intro
	m.goScreen("opening")
	m.resize(104, 40)
	m.setOpeningTime(introanim.SettledTime)
	vBtn := m.render().String()
	press(m, "tab")
	if m.OpeningFocus != 1 {
		t.Fatalf("Tab did not focus F1: Help: OpeningFocus=%d", m.OpeningFocus)
	}
	vHelp := m.render().String()
	if vBtn == vHelp {
		t.Fatal("focus transition between ENTER THE NIGHT and F1: Help produced no visual change")
	}
	press(m, "enter")
	if m.Modal != "help" {
		t.Fatalf("Enter with F1: Help focused did not open Help modal: modal=%q", m.Modal)
	}
	press(m, "esc")
	h := guiHit(t, m, "activate")
	m.mouse(tea.Mouse{X: h.X + h.W/2, Y: h.Y, Button: tea.MouseLeft}, false)
	if m.Screen != "collection" {
		t.Fatalf("mouse click on ENTER THE NIGHT button did not advance: screen=%q", m.Screen)
	}
}
