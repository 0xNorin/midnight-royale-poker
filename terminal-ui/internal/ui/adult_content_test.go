package ui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/sfw"
)

type adultContentAccessFixture struct {
	accepted   bool
	statusErr  error
	acceptErr  error
	statusCall int
	acceptCall int
}

func (f *adultContentAccessFixture) Status() (bool, error) {
	f.statusCall++
	return f.accepted, f.statusErr
}

func (f *adultContentAccessFixture) Accept() error {
	f.acceptCall++
	if f.acceptErr != nil {
		return f.acceptErr
	}
	f.accepted = true
	return nil
}

func adultContentKeyMsg(key rune, repeat bool) tea.KeyPressMsg {
	return tea.KeyPressMsg(tea.Key{Code: key, IsRepeat: repeat})
}

func adultContentWindowSize(m *Model, width, height int) {
	_, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: height})
}

func TestFirstLaunchGatePrecedesDirectArtwork(t *testing.T) {
	m := New(Config{
		Screen:      "game",
		Character:   "jenny",
		Stage:       1,
		Demo:        true,
		DisableSave: true,
	}, fixture().Assets)
	m.resize(100, 35)

	if m.Screen != "adult-content" {
		t.Fatalf("first unaccepted screen = %q, want adult-content", m.Screen)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, checkInHeading) || !strings.Contains(view, checkInSFWName) {
		t.Fatal("Check-in screen heading or SFW option is missing")
	}
	if strings.Contains(view, "Jenny") {
		t.Fatal("character content rendered before acceptance")
	}
}

func TestAcceptedAdultContentPreservesDeveloperScreenShortcuts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config Config
		keys   []string
	}{
		{name: "inspector", config: Config{Screen: "opening", Dev: true, AdultContentAccepted: true, DisableSave: true}, keys: []string{"f12", "f3"}},
		{name: "dev config", config: Config{Screen: "opening", AdultContentAccepted: true, Dev: true, DisableSave: true}, keys: []string{"f3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(tc.config, fixture().Assets)
			for _, key := range tc.keys {
				press(m, key)
			}
			if m.Screen != "collection" {
				t.Fatalf("accepted developer shortcut opened %q, want collection", m.Screen)
			}
		})
	}
}

func TestFirstRunIntroInputIsConsumedAndRestartStillShowsCheckInSFW(t *testing.T) {
	access := &adultContentAccessFixture{}
	m := New(Config{Screen: "opening", DisableSave: true, AdultContent: access}, fixture().Assets)
	adultContentWindowSize(m, 104, 40)

	_, _ = m.Update(adultContentKeyMsg(tea.KeyEnter, false))
	if m.Screen != adultContentScreen || !m.adultContentInputBlocked {
		t.Fatalf("after intro: screen=%q blocked=%v", m.Screen, m.adultContentInputBlocked)
	}
	_, _ = m.Update(adultContentKeyMsg(tea.KeyEnter, false))
	_, _ = m.Update(adultContentKeyMsg(tea.KeyEnter, true))
	if access.acceptCall != 0 || m.Screen != adultContentScreen {
		t.Fatal("carried or repeated intro input accepted Check-in")
	}

	_, _ = m.Update(tea.KeyReleaseMsg(tea.Key{Code: tea.KeyEnter}))
	_, _ = m.Update(adultContentKeyMsg(tea.KeyEnter, false))
	if access.acceptCall != 1 || m.Screen != "collection" || m.ArtworkMode != sfw.ModeSFW {
		t.Fatalf("fresh acceptance: calls=%d screen=%q mode=%v", access.acceptCall, m.Screen, m.ArtworkMode)
	}

	// Returning to the title screen within the SAME session does not re-show Check-in.
	m.enterTitle()
	press(m, "enter")
	if m.Screen != "collection" {
		t.Fatalf("same-session return from title re-opened %q, want collection", m.Screen)
	}

	// A brand-new launch with an already-accepted adult-content.json MUST STILL
	// show Check-in with SFW focused by default (never silently skip or pick NSFW).
	restarted := New(Config{Screen: "opening", DisableSave: true, AdultContent: access}, fixture().Assets)
	adultContentWindowSize(restarted, 104, 40)
	press(restarted, "enter")
	if restarted.Screen != adultContentScreen {
		t.Fatalf("accepted restart skipped Check-in: screen=%q", restarted.Screen)
	}
	if restarted.checkInChoice != sfw.ModeSFW || restarted.ArtworkMode != sfw.ModeSFW {
		t.Fatalf("accepted restart did not default to SFW: choice=%v mode=%v", restarted.checkInChoice, restarted.ArtworkMode)
	}
	_, _ = restarted.Update(tea.KeyReleaseMsg(tea.Key{Code: tea.KeyEnter}))
	press(restarted, "enter")
	if restarted.Screen != "collection" || restarted.ArtworkMode != sfw.ModeSFW {
		t.Fatalf("confirmed restart: screen=%q mode=%v", restarted.Screen, restarted.ArtworkMode)
	}
}

func TestLegacyInputRequiresNavigationBeforeAcceptance(t *testing.T) {
	access := &adultContentAccessFixture{}
	m := New(Config{Screen: "opening", DisableSave: true, AdultContent: access}, fixture().Assets)
	adultContentWindowSize(m, 100, 35)
	press(m, "space")
	for range 4 {
		press(m, "space")
	}
	if access.acceptCall != 0 {
		t.Fatal("unmarked legacy repeat accepted Check-in")
	}
	press(m, "down") // SFW -> NSFW
	press(m, "up")   // NSFW -> SFW
	press(m, "enter")
	if access.acceptCall != 1 || m.Screen != "collection" || m.ArtworkMode != sfw.ModeSFW {
		t.Fatalf("separate navigation and activation failed: calls=%d screen=%q mode=%v", access.acceptCall, m.Screen, m.ArtworkMode)
	}
}

func TestAdultContentExitDoesNotSave(t *testing.T) {
	access := &adultContentAccessFixture{}
	m := New(Config{Screen: "select", DisableSave: true, AdultContent: access}, fixture().Assets)
	adultContentWindowSize(m, 104, 40)
	press(m, "esc")
	if !m.QuitRequested {
		t.Fatal("Escape did not request exit")
	}
	if access.acceptCall != 0 || access.accepted {
		t.Fatal("exit saved acceptance")
	}

	m = New(Config{Screen: "select", DisableSave: true, AdultContent: access}, fixture().Assets)
	adultContentWindowSize(m, 104, 40)
	click(m, findHit(t, m, "adult-content-exit"))
	if !m.QuitRequested || access.acceptCall != 0 {
		t.Fatal("Exit click did not quit without saving")
	}
}

func TestAdultContentAcceptanceRequiresMinimumTerminal(t *testing.T) {
	for _, key := range []string{"enter", "space"} {
		t.Run("keyboard/"+key, func(t *testing.T) {
			access := &adultContentAccessFixture{}
			m := New(Config{Screen: "game", Demo: true, DisableSave: true, AdultContent: access}, fixture().Assets)
			adultContentWindowSize(m, 100, 35)

			adultContentWindowSize(m, 80, 20)
			press(m, key)
			adultContentWindowSize(m, 100, 35)

			if access.acceptCall != 0 || m.Screen != adultContentScreen {
				t.Fatalf("hidden %s accepted warning: calls=%d screen=%q", key, access.acceptCall, m.Screen)
			}
			press(m, key)
			if access.acceptCall != 1 || m.Screen != "game" {
				t.Fatalf("visible %s did not accept warning: calls=%d screen=%q", key, access.acceptCall, m.Screen)
			}
		})
	}

	t.Run("mouse", func(t *testing.T) {
		access := &adultContentAccessFixture{}
		m := New(Config{Screen: "game", Demo: true, DisableSave: true, AdultContent: access}, fixture().Assets)
		adultContentWindowSize(m, 100, 35)
		primary := findHit(t, m, "adult-content-primary")

		adultContentWindowSize(m, 80, 20)
		click(m, primary)
		adultContentWindowSize(m, 100, 35)

		if access.acceptCall != 0 || m.Screen != adultContentScreen {
			t.Fatalf("hidden click accepted warning: calls=%d screen=%q", access.acceptCall, m.Screen)
		}
		click(m, findHit(t, m, "adult-content-primary"))
		if access.acceptCall != 1 || m.Screen != "game" {
			t.Fatalf("visible click did not accept warning: calls=%d screen=%q", access.acceptCall, m.Screen)
		}
	})
}

func TestAdultContentAcceptanceWaitsForFirstWindowSize(t *testing.T) {
	for _, tc := range []struct {
		name    string
		attempt func(*testing.T, *Model)
	}{
		{name: "enter", attempt: func(_ *testing.T, m *Model) { press(m, "enter") }},
		{name: "space", attempt: func(_ *testing.T, m *Model) { press(m, "space") }},
		{name: "mouse", attempt: func(t *testing.T, m *Model) {
			click(m, findHit(t, m, "adult-content-primary"))
		}},
		{name: "direct activation", attempt: func(_ *testing.T, m *Model) { m.activateAdultContentPrimary() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			access := &adultContentAccessFixture{}
			m := New(Config{Screen: "game", Demo: true, DisableSave: true, AdultContent: access}, fixture().Assets)

			tc.attempt(t, m)
			if access.acceptCall != 0 || m.Screen != adultContentScreen {
				t.Fatalf("attempt before size event: calls=%d screen=%q", access.acceptCall, m.Screen)
			}

			adultContentWindowSize(m, 100, 35)
			tc.attempt(t, m)
			if access.acceptCall != 1 || m.Screen != "game" {
				t.Fatalf("attempt after valid size event: calls=%d screen=%q", access.acceptCall, m.Screen)
			}
		})
	}
}

func TestAdultContentExitRemainsAvailableBelowMinimum(t *testing.T) {
	t.Run("escape", func(t *testing.T) {
		access := &adultContentAccessFixture{}
		m := New(Config{Screen: "game", Demo: true, DisableSave: true, AdultContent: access}, fixture().Assets)
		adultContentWindowSize(m, 80, 20)
		press(m, "esc")
		if !m.QuitRequested || access.acceptCall != 0 {
			t.Fatalf("Escape: quit=%v acceptance calls=%d", m.QuitRequested, access.acceptCall)
		}
	})

	t.Run("q-key", func(t *testing.T) {
		access := &adultContentAccessFixture{}
		m := New(Config{Screen: "game", Demo: true, DisableSave: true, AdultContent: access}, fixture().Assets)
		adultContentWindowSize(m, 80, 20)
		_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: 'q', Text: "q"}))
		if m.Screen != exitScreen || access.acceptCall != 0 {
			t.Fatalf("q key below min: screen=%q calls=%d", m.Screen, access.acceptCall)
		}
	})

	t.Run("ctrl+c", func(t *testing.T) {
		access := &adultContentAccessFixture{}
		m := New(Config{Screen: "game", Demo: true, DisableSave: true, AdultContent: access}, fixture().Assets)
		adultContentWindowSize(m, 80, 20)
		_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
		if cmd != nil {
			t.Fatal("first Ctrl+C must not terminate immediately")
		}
		if m.Screen != exitScreen {
			t.Fatalf("first Ctrl+C screen = %q, want exit", m.Screen)
		}
		if access.acceptCall != 0 {
			t.Fatalf("Ctrl+C saved acceptance: calls=%d", access.acceptCall)
		}
		_, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
		if cmd == nil {
			t.Fatal("second Ctrl+C did not return a quit command")
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatal("second Ctrl+C did not produce tea.QuitMsg")
		}
	})
}

func TestEveryDirectScreenHonorsAdultContentGate(t *testing.T) {
	for _, screen := range []string{"select", "intro", "game", "settings", "help", "pause"} {
		t.Run(screen, func(t *testing.T) {
			access := &adultContentAccessFixture{}
			m := New(Config{Screen: screen, Character: "jenny", DisableSave: true, AdultContent: access}, fixture().Assets)
			if m.Screen != adultContentScreen {
				t.Fatalf("direct %s opened %q", screen, m.Screen)
			}
			if m.Game != nil || m.Modal != "" {
				t.Fatalf("direct %s initialized protected state", screen)
			}
			plain := ansi.Strip(m.View().Content)
			if strings.Contains(plain, "Jenny") {
				t.Fatalf("direct %s exposed adult content", screen)
			}
		})
	}
}

func TestAdultContentLayoutFitsSupportedSizes(t *testing.T) {
	a := realAssets(t).Clone()
	for _, size := range [][2]int{{100, 35}, {104, 40}, {120, 40}, {132, 46}} {
		m := New(Config{Screen: "game", Character: "jenny", DisableSave: true, AdultContent: &adultContentAccessFixture{}}, a)
		m.resize(size[0], size[1])
		view := m.View().Content
		lines := strings.Split(view, "\n")
		if len(lines) != size[1] {
			t.Fatalf("size %v: rows=%d", size, len(lines))
		}
		for row, line := range lines {
			if width := ansi.StringWidth(line); width != size[0] {
				t.Fatalf("size %v row %d: width=%d", size, row, width)
			}
		}
		plain := ansi.Strip(view)
		for _, want := range []string{
			checkInHeading,
			checkInSubheading,
			checkInSFWName,
			checkInSFWDesc,
			checkInNSFWName,
			checkInNSFWDesc,
			checkInSFWQuote,
			checkInContinue,
			"Esc  Exit",
		} {
			if !strings.Contains(plain, want) {
				t.Fatalf("size %v missing %q", size, want)
			}
		}
	}
}

func TestAdultContentPersistenceFailuresStayLockedWithRetryAndExit(t *testing.T) {
	access := &adultContentAccessFixture{statusErr: errors.New("read denied")}
	m := New(Config{Screen: "game", DisableSave: true, AdultContent: access}, fixture().Assets)
	adultContentWindowSize(m, 104, 40)
	plain := ansi.Strip(m.View().Content)
	if m.Screen != adultContentScreen || !strings.Contains(plain, "Retry") || !strings.Contains(plain, "Exit") {
		t.Fatal("load failure did not show safe retry/exit state")
	}
	access.statusErr = nil
	press(m, "enter")
	if m.Screen != adultContentScreen || m.adultContentFailure != "" || access.acceptCall != 0 {
		t.Fatal("load retry bypassed explicit confirmation")
	}

	access.acceptErr = errors.New("write denied")
	_, _ = m.Update(tea.KeyReleaseMsg(tea.Key{Code: tea.KeyEnter}))
	press(m, "enter")
	if m.Screen != adultContentScreen || m.adultContentFailure != "save" {
		t.Fatal("save failure bypassed the gate")
	}
	plain = ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Adult content remains locked") || !strings.Contains(plain, "Retry") {
		t.Fatal("save failure is missing safe status")
	}
	access.acceptErr = nil
	press(m, "enter")
	if m.Screen != "game" || !access.accepted {
		t.Fatal("successful save retry did not continue to target")
	}
}

func TestAdultContentLoadRetryRequiresDistinctConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rearm func(*Model)
	}{
		{name: "release", rearm: func(m *Model) {
			_, _ = m.Update(tea.KeyReleaseMsg(tea.Key{Code: tea.KeyEnter}))
		}},
		{name: "navigation", rearm: func(m *Model) {
			press(m, "down")
			press(m, "up")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			access := &adultContentAccessFixture{statusErr: errors.New("read denied")}
			m := New(Config{Screen: "game", DisableSave: true, AdultContent: access}, fixture().Assets)
			adultContentWindowSize(m, 104, 40)

			access.statusErr = nil
			_, _ = m.Update(adultContentKeyMsg(tea.KeyEnter, false))
			_, _ = m.Update(adultContentKeyMsg(tea.KeyEnter, false))
			if access.acceptCall != 0 || m.adultContentFailure != "" || !m.adultContentInputBlocked {
				t.Fatalf("consecutive legacy Enters: calls=%d failure=%q blocked=%v", access.acceptCall, m.adultContentFailure, m.adultContentInputBlocked)
			}

			tc.rearm(m)
			_, _ = m.Update(adultContentKeyMsg(tea.KeyEnter, false))
			if access.acceptCall != 1 || m.Screen != "game" {
				t.Fatalf("distinct confirmation: calls=%d screen=%q", access.acceptCall, m.Screen)
			}
		})
	}
}

func TestDirectSettingsAcceptanceEscapesToSelect(t *testing.T) {
	access := &adultContentAccessFixture{}
	m := New(Config{Screen: "settings", DisableSave: true, AdultContent: access}, fixture().Assets)
	adultContentWindowSize(m, 104, 40)

	press(m, "enter")
	if access.acceptCall != 1 || m.Screen != "settings" {
		t.Fatalf("acceptance: calls=%d screen=%q", access.acceptCall, m.Screen)
	}

	press(m, "esc")
	if m.Screen != "select" {
		t.Fatalf("Escape returned to %q, want select", m.Screen)
	}
	if m.adultContentPending || m.Screen == adultContentScreen {
		t.Fatal("accepted adult-content gate reappeared after leaving settings")
	}
}
