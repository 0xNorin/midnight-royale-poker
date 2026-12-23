package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// updatePress delivers a single key press through the full Update loop and
// returns the resulting command.
func updatePress(m *Model, k tea.Key) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg(k))
	return cmd
}

func quitMsg(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestFirstCtrlCOpensExitScreen(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	cmd := updatePress(m, tea.Key{Code: 'c', Mod: tea.ModCtrl})
	if cmd != nil {
		t.Fatal("first Ctrl+C must not terminate immediately")
	}
	if m.Screen != exitScreen {
		t.Fatalf("screen = %q, want exit", m.Screen)
	}
	if !quitMsg(updatePress(m, tea.Key{Code: 'c', Mod: tea.ModCtrl})) {
		t.Fatal("second Ctrl+C must terminate")
	}
}

func TestQKeyRoutesToExitScreen(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	cmd := updatePress(m, tea.Key{Code: 'q'})
	if cmd != nil {
		t.Fatal("first q must not terminate immediately")
	}
	if m.Screen != exitScreen {
		t.Fatalf("screen = %q, want exit", m.Screen)
	}
	if !quitMsg(updatePress(m, tea.Key{Code: 'q'})) {
		t.Fatal("second q must terminate")
	}
}

func TestExitScreenAllExitKeysTerminate(t *testing.T) {
	for _, k := range []tea.Key{
		{Code: tea.KeyEnter},
		{Code: tea.KeyEsc},
		{Code: 'q', Text: "q"},
		{Code: 'Q', Text: "Q"},
		{Code: 'c', Mod: tea.ModCtrl},
	} {
		m := fixture()
		m.resize(104, 40)
		updatePress(m, tea.Key{Code: 'c', Mod: tea.ModCtrl})
		if m.Screen != exitScreen {
			t.Fatalf("key %v: screen = %q", k, m.Screen)
		}
		if !quitMsg(updatePress(m, k)) {
			t.Fatalf("key %v did not terminate", k)
		}
	}
}

func TestPauseMenuQuitOpensExitScreen(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.openModal("pause")
	m.ModalFocus = 3 // Quit is the fourth pause item
	m.keyEvent("enter", false)
	if !m.QuitRequested {
		t.Fatal("pause quit did not request exit")
	}
	// The end of Update routes the request to the exit screen.
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	if m.Screen != exitScreen {
		t.Fatalf("screen = %q, want exit", m.Screen)
	}
	if cmd != nil {
		t.Fatal("first quit request must not terminate immediately")
	}
}

func TestOpeningQuitConfirmYesOpensExitScreen(t *testing.T) {
	m := fixture()
	m.goScreen("opening")
	m.resize(104, 40)
	var musicEvents []string
	m.musicHook = func(ev string) { musicEvents = append(musicEvents, ev) }

	m.openQuitConfirm()
	m.quitConfirmChoice(true)
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	if m.Screen != exitScreen {
		t.Fatalf("screen = %q, want exit", m.Screen)
	}
	if cmd != nil {
		t.Fatal("exit screen must not schedule timers or quit immediately")
	}
	for _, ev := range musicEvents {
		if ev == "play" {
			t.Fatalf("entering exit screen must not start music: %v", musicEvents)
		}
	}
}

func TestAdultContentExitOpensExitScreen(t *testing.T) {
	access := &adultContentAccessFixture{}
	m := New(Config{Screen: "game", Demo: true, DisableSave: true, AdultContent: access}, fixture().Assets)
	adultContentWindowSize(m, 100, 35)
	m.keyEvent("esc", false)
	if !m.QuitRequested {
		t.Fatal("escape did not request exit")
	}
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})
	if m.Screen != exitScreen {
		t.Fatalf("screen = %q, want exit", m.Screen)
	}
	if cmd != nil {
		t.Fatal("adult-content exit must not terminate immediately")
	}
	if access.acceptCall != 0 {
		t.Fatal("exit must not save acceptance")
	}
}

func TestExitScreenNeonCompositionLinksAndPurity(t *testing.T) {
	for _, size := range [][2]int{{100, 35}, {104, 40}, {120, 38}, {128, 42}, {160, 54}, {200, 70}} {
		w, h := size[0], size[1]
		m := fixture()
		m.resize(w, h)
		m.goScreen(exitScreen)

		view := m.View()
		if view.MouseMode != tea.MouseModeNone {
			t.Fatalf("%v: exit screen MouseMode = %v, want MouseModeNone for OSC 8 links", size, view.MouseMode)
		}
		raw := view.Content
		plain := ansi.Strip(raw)
		rows := strings.Split(plain, "\n")
		if len(rows) != h {
			t.Fatalf("%v: rows = %d, want %d", size, len(rows), h)
		}
		for rowIdx, row := range rows {
			if rw := ansi.StringWidth(row); rw != w {
				t.Fatalf("%v row %d: width = %d, want %d", size, rowIdx, rw, w)
			}
		}
		for _, want := range []string{
			"T H A N K S   F O R   P L A Y I N G",
			"Check your high scores",
			"Midnight Royale updates",
			"Upcoming games by 0xNorin",
			"ENTER   Return to terminal",
		} {
			if !strings.Contains(plain, want) {
				t.Errorf("%v: exit screen missing %q", size, want)
			}
		}
		for _, l := range exitLinks {
			if !strings.Contains(plain, l.url) {
				t.Errorf("%v: exit screen missing plaintext URL %q", size, l.url)
			}
			wantLink := ansi.SetHyperlink(l.url) + l.url + ansi.ResetHyperlink()
			if !strings.Contains(raw, wantLink) {
				t.Errorf("%v: exit screen missing exact OSC 8 link for %q", size, l.url)
			}
		}
		// Ensure prefix URL https://0xnorin.app/ never corrupts https://0xnorin.app/midnight-royale/.
		if strings.Contains(raw, ansi.SetHyperlink("https://0xnorin.app/")+"https://0xnorin.app/"+ansi.ResetHyperlink()+"midnight-royale/") {
			t.Fatalf("%v: prefix URL corrupted midnight-royale hyperlink", size)
		}
		// Ensure old DOS exit copy, opening prompt, and F1 Help are completely absent.
		for _, forbidden := range []string{
			"Quit already?",
			"unnecessary activity",
			"Press Enter to return to your terminal...",
			"E N T E R   T H E",
			"F1: Help",
		} {
			if strings.Contains(plain, forbidden) {
				t.Errorf("%v: exit screen must not contain %q", size, forbidden)
			}
		}
	}
}

func TestExitScreenCompactFallbackAndResize(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {40, 10}, {30, 5}, {20, 5}, {1, 1}} {
		w, h := size[0], size[1]
		m := fixture()
		m.resize(w, h)
		m.goScreen(exitScreen)

		raw := m.View().Content
		plain := ansi.Strip(raw)
		rows := strings.Split(plain, "\n")
		if len(rows) != h {
			t.Fatalf("%v: rows = %d, want %d", size, len(rows), h)
		}
		for rowIdx, row := range rows {
			if rw := ansi.StringWidth(row); rw != w {
				t.Fatalf("%v row %d: width = %d, want %d", size, rowIdx, rw, w)
			}
		}
		if w >= 40 && h >= 10 {
			for _, l := range exitLinks {
				if !strings.Contains(raw, ansi.SetHyperlink(l.url)+l.url+ansi.ResetHyperlink()) {
					t.Errorf("%v: compact exit screen missing OSC 8 link for %q", size, l.url)
				}
			}
			if !strings.Contains(plain, "Enter to exit") {
				t.Errorf("%v: compact exit screen missing Enter to exit", size)
			}
		}
	}

	// Resizing dynamically while on exit screen transitions cleanly between full and compact layouts.
	m := fixture()
	m.resize(120, 38)
	m.goScreen(exitScreen)
	if !strings.Contains(ansi.Strip(m.View().Content), "Return to terminal") {
		t.Fatal("120x38 exit screen missing full panel")
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !strings.Contains(ansi.Strip(m.View().Content), "Enter to exit") {
		t.Fatal("resized 80x24 exit screen missing compact fallback")
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})
	if !strings.Contains(ansi.Strip(m.View().Content), "Return to terminal") {
		t.Fatal("resized 100x35 exit screen did not restore full panel")
	}
}

func TestExitScreenIgnoresUnrelatedInputAndHasNoTimers(t *testing.T) {
	m := fixture()
	m.Config.ReducedMotion = false
	m.Assets.Intro = testArt(10, 10, "▀")
	m.goScreen("opening")
	m.resize(104, 40)
	// Start opening animation, then jump to exit screen.
	if cmd := m.openingAnimCommand(); cmd == nil {
		t.Fatal("expected opening animation command before exit")
	}
	if cmd := m.requestExit(); cmd != nil {
		t.Fatal("entering exit screen must not immediately quit")
	}
	if m.openingAnimActive || m.openingAnimPending {
		t.Fatal("opening animation was not stopped when entering exit screen")
	}
	if cmd := m.commands(); cmd != nil {
		t.Fatal("exit screen must not schedule any background commands or timers")
	}

	// F1, ?, F12, and mouse clicks must neither open modals nor exit.
	for _, k := range []tea.Key{{Code: tea.KeyF1}, {Code: '?', Text: "?"}, {Code: tea.KeyF12}} {
		if cmd := updatePress(m, k); cmd != nil {
			t.Fatalf("key %v unexpectedly returned cmd on exit screen", k)
		}
		if m.Modal != "" || m.Screen != exitScreen {
			t.Fatalf("key %v mutated exit screen: screen=%q modal=%q", k, m.Screen, m.Modal)
		}
	}
	_, cmd := m.Update(tea.MouseClickMsg{X: 50, Y: 30, Button: tea.MouseLeft})
	if cmd != nil || m.Screen != exitScreen || m.Modal != "" {
		t.Fatalf("mouse click on exit screen must not close or mutate state: cmd=%v screen=%q modal=%q", cmd, m.Screen, m.Modal)
	}
}

func TestExitScreenASCIIMode(t *testing.T) {
	m := fixture()
	m.Config.ASCII = true
	m.resize(120, 38)
	m.goScreen(exitScreen)
	plain := ansi.Strip(m.View().Content)
	for _, forbidden := range []string{"╭", "╮", "╰", "╯", "✦", "♠", "♥", "♦", "›"} {
		if strings.Contains(plain, forbidden) {
			t.Errorf("ASCII exit screen emitted non-ASCII panel glyph %q", forbidden)
		}
	}
	for _, want := range []string{"*  T H A N K S   F O R   P L A Y I N G  *", "ENTER   Return to terminal", "https://play.0xnorin.app/highscores"} {
		if !strings.Contains(plain, want) {
			t.Errorf("ASCII exit screen missing %q", want)
		}
	}
}
