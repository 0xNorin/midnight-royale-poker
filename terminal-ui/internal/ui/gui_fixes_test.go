package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// ---- GUI-fix 1: Settings must not expose the deployment environment ----

func TestSettingsOmitsEnvironmentRow(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("settings")
	view := ansi.Strip(m.render().String())
	if strings.Contains(view, "Environment") {
		t.Fatal("settings still renders the Environment row")
	}
	for _, want := range []string{
		"Display, interaction, and sound.",
		"Reduced motion",
		"Mouse wheel",
		"Sound effects",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("settings missing %q after removing the Environment row", want)
		}
	}
}

// ---- GUI-fix 2: title Esc opens a No-defaulted quit confirmation ----

func TestTitleEscapeOpensQuitConfirmationDefaultNo(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("opening")
	m.key("esc")
	if m.Modal != "quit" {
		t.Fatalf("modal = %q, want quit", m.Modal)
	}
	if m.ModalFocus != 1 {
		t.Fatalf("default focus = %d, want 1 (No)", m.ModalFocus)
	}
	if m.Screen != "opening" {
		t.Fatalf("screen = %q, want title", m.Screen)
	}
}

func TestQuitConfirmationNoReturnsToTitle(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("opening")
	m.key("esc")
	m.key("enter") // default focus is No
	if m.Modal != "" || m.Screen != "opening" {
		t.Fatalf("No did not return to title: modal=%q screen=%q", m.Modal, m.Screen)
	}
	if m.QuitRequested {
		t.Fatal("No must not request quit")
	}
}

func TestQuitConfirmationYesRoutesToCleanShutdown(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("opening")
	m.key("esc")
	m.key("left") // focus Yes (index 0)
	if m.ModalFocus != 0 {
		t.Fatalf("left did not focus Yes: focus=%d", m.ModalFocus)
	}
	m.key("enter")
	if !m.QuitRequested {
		t.Fatal("Yes did not request exit")
	}
	if m.Modal != "" {
		t.Fatalf("modal should close after Yes: %q", m.Modal)
	}
	// Route through the end of Update exactly as the live loop does.
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	if m.Screen != exitScreen {
		t.Fatalf("screen = %q, want exit (clean shutdown)", m.Screen)
	}
	if cmd != nil {
		t.Fatal("first quit request must not terminate immediately")
	}
}

func TestQuitConfirmationEscapeCannotBypass(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("opening")
	for i := 0; i < 5; i++ {
		m.key("esc")
		if m.QuitRequested {
			t.Fatalf("esc %d bypassed the confirmation", i)
		}
		if i%2 == 0 {
			if m.Modal != "quit" {
				t.Fatalf("esc %d did not open the dialog: modal=%q", i, m.Modal)
			}
		} else if m.Modal != "" {
			t.Fatalf("esc %d did not close the dialog: modal=%q", i, m.Modal)
		}
	}
}

func TestQuitConfirmationArrowAndTabSwitch(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("opening")
	m.key("esc") // focus No (1)
	for _, k := range []string{"left", "right", "tab", "shift+tab", "up", "down"} {
		m.ModalFocus = 1
		m.key(k)
		if m.ModalFocus != 0 {
			t.Fatalf("%s did not switch focus from No to Yes: focus=%d", k, m.ModalFocus)
		}
		m.key(k)
		if m.ModalFocus != 1 {
			t.Fatalf("%s did not switch focus back to No: focus=%d", k, m.ModalFocus)
		}
	}
}

func TestQuitConfirmationMouseClicks(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("opening")
	m.key("esc")
	no := guiHit(t, m, "quit-no")
	yes := guiHit(t, m, "quit-yes")
	click(m, no)
	if m.Modal != "" || m.QuitRequested {
		t.Fatalf("clicking No: modal=%q quitRequested=%v", m.Modal, m.QuitRequested)
	}
	m.key("esc") // reopen the dialog
	click(m, yes)
	if !m.QuitRequested {
		t.Fatal("clicking Yes did not request quit")
	}
}
