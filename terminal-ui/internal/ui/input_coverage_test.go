package ui

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"midnight-royale/internal/game"
	"midnight-royale/internal/progress"
)

// TestAdultContentEnterAndSpaceWorkAfterPauseWithoutKeyRelease verifies that
// terminals and SSH clients which never emit KeyReleaseMsg still accept a
// deliberate Enter or Space on the 18+ screen once the quiet debounce passes,
// while continuous held/buffered repeats remain blocked.
func TestAdultContentEnterAndSpaceWorkAfterPauseWithoutKeyRelease(t *testing.T) {
	for _, key := range []string{"enter", "space"} {
		t.Run(key, func(t *testing.T) {
			now := time.Date(2026, 12, 22, 16, 0, 0, 0, time.UTC)
			access := &adultContentAccessFixture{}
			m := New(Config{Screen: "opening", DisableSave: true, AdultContent: access}, fixture().Assets)
			m.nowFunc = func() time.Time { return now }
			adultContentWindowSize(m, 104, 40)

			// Press Enter on the title screen -> lands on 18+ screen, blocked immediately.
			press(m, "enter")
			if m.Screen != adultContentScreen || !m.adultContentInputBlocked {
				t.Fatalf("after opening Enter: screen=%q blocked=%v", m.Screen, m.adultContentInputBlocked)
			}

			// Simulate a held/auto-repeating key firing every 80ms on a legacy terminal
			// that reports IsRepeat=false and never sends KeyReleaseMsg.
			for range 6 {
				now = now.Add(80 * time.Millisecond)
				press(m, key)
				if m.Screen != adultContentScreen || access.acceptCall != 0 {
					t.Fatalf("held legacy %s accepted 18+ gate prematurely", key)
				}
			}

			// Now simulate a genuine human pause (>= 250ms) and a single deliberate press,
			// with NO arrow navigation, NO mouse click, and NO KeyReleaseMsg.
			now = now.Add(adultContentQuietGap + 50*time.Millisecond)
			press(m, key)
			if m.Screen != "collection" || access.acceptCall != 1 {
				t.Fatalf("deliberate %s after pause did not accept 18+ gate: screen=%q calls=%d", key, m.Screen, access.acceptCall)
			}
		})
	}
}

// TestKeyboardOnlyEveryScreenAndModal walks every screen, modal, control, and
// exit path using ONLY keyboard presses (zero mouse events, zero KeyReleaseMsg).
func TestKeyboardOnlyEveryScreenAndModal(t *testing.T) {
	now := time.Date(2026, 12, 22, 16, 0, 0, 0, time.UTC)
	access := &adultContentAccessFixture{}
	m := New(Config{
		Screen:            "opening",
		DisableSave:       true,
		ReducedMotion:     true,
		DeterministicSeed: 13,
		AdultContent:      access,
	}, realAssets(t).Clone())
	m.nowFunc = func() time.Time { return now }
	adultContentWindowSize(m, 104, 40)

	// 1. Opening screen: Tab to Help, open Help, scroll Help, Esc closes Help, Tab back to Enter.
	press(m, "tab")
	if m.OpeningFocus != 1 {
		t.Fatalf("opening Tab focus=%d want 1", m.OpeningFocus)
	}
	press(m, "enter")
	if m.Modal != "help" {
		t.Fatalf("opening Help modal=%q want help", m.Modal)
	}
	press(m, "down")
	press(m, "pgdown")
	if m.HelpScroll == 0 {
		t.Fatal("Help did not scroll via keyboard")
	}
	press(m, "esc")
	if m.Modal != "" {
		t.Fatalf("Esc did not close Help: modal=%q", m.Modal)
	}
	press(m, "tab")
	if m.OpeningFocus != 0 {
		t.Fatalf("opening Tab back focus=%d want 0", m.OpeningFocus)
	}

	// 2. Opening -> 18+ gate -> accept with plain Enter after quiet pause (no mouse, no KeyReleaseMsg!).
	press(m, "enter")
	if m.Screen != adultContentScreen {
		t.Fatalf("expected 18+ screen, got %q", m.Screen)
	}
	now = now.Add(adultContentQuietGap + 50*time.Millisecond)
	press(m, "enter")
	if m.Screen != "collection" || !access.accepted {
		t.Fatalf("18+ Enter failed: screen=%q accepted=%v", m.Screen, access.accepted)
	}

	// 3. Collection screen: navigate right/left and open.
	firstCol := m.SelectedCollection
	press(m, "right")
	if m.SelectedCollection == firstCol {
		t.Fatal("collection Right did not switch collection")
	}
	press(m, "left")
	if m.SelectedCollection != firstCol {
		t.Fatal("collection Left did not return to first collection")
	}
	press(m, "enter")
	if m.Screen != "select" {
		t.Fatalf("collection Enter -> %q want select", m.Screen)
	}

	// 4. Select screen: navigate characters, pages, Settings (toggle all 4 options), Gallery (overview + detail).
	m.Save.Earn(progress.GrandRivieraHotel, "amy", 2)
	m.Save.Earn(progress.GrandRivieraHotel, "amy", 3)

	press(m, "right")
	if m.Selected != 1 {
		t.Fatalf("select Right -> %d want 1", m.Selected)
	}
	press(m, "pgdown")
	if m.Selected < 3 {
		t.Fatalf("select PgDn -> %d want >=3", m.Selected)
	}
	press(m, "pgup")
	press(m, "left")

	// Move to action buttons (Down), Tab across Continue -> Gallery -> Title -> Settings.
	press(m, "down")
	if m.SelectFocus != 1 {
		t.Fatalf("select Down -> SelectFocus=%d want 1", m.SelectFocus)
	}
	// Open Gallery (SelectFocus 2).
	press(m, "right")
	press(m, "enter")
	if m.Screen != "gallery" || m.GalleryDetail {
		t.Fatalf("select Gallery -> screen=%q detail=%v", m.Screen, m.GalleryDetail)
	}
	press(m, "right")
	press(m, "enter")
	if !m.GalleryDetail {
		t.Fatal("gallery Enter did not open detail view")
	}
	press(m, "down")
	if m.GalleryScroll == 0 {
		t.Fatal("gallery detail Down did not scroll")
	}
	press(m, "esc")
	if m.GalleryDetail {
		t.Fatal("gallery detail Esc did not return to overview")
	}
	press(m, "esc")
	if m.Screen != "select" {
		t.Fatalf("gallery Esc -> %q want select", m.Screen)
	}

	// Open Collections (SelectFocus 3, one Right from remembered Gallery focus) and return to select.
	press(m, "down")  // remembered Gallery (2)
	press(m, "right") // collections (3)
	press(m, "enter")
	if m.Screen != "collection" {
		t.Fatalf("select Collections -> %q want collection", m.Screen)
	}
	press(m, "enter")
	if m.Screen != "select" {
		t.Fatalf("collection Enter back -> %q want select", m.Screen)
	}

	// Open Settings (SelectFocus 5, two Rights from remembered Collections focus) and toggle every setting via keyboard.
	press(m, "down")  // remembered Collections (3)
	press(m, "right") // title (4)
	press(m, "right") // settings (5)
	press(m, "enter")
	if m.Screen != "settings" {
		t.Fatalf("select Settings -> %q want settings", m.Screen)
	}
	rmBefore, scrollBefore, asciiBefore, soundBefore := m.Config.ReducedMotion, m.ScrollStep, m.Config.ASCII, m.SoundEffects
	press(m, "enter") // toggle ReducedMotion
	press(m, "down")
	press(m, "enter") // change ScrollStep
	press(m, "down")
	press(m, "enter") // toggle ASCII
	press(m, "down")
	press(m, "enter") // toggle SoundEffects
	if m.Config.ReducedMotion == rmBefore || m.ScrollStep == scrollBefore || m.Config.ASCII == asciiBefore || m.SoundEffects == soundBefore {
		t.Fatalf("settings keyboard toggles failed: rm=%v scroll=%d ascii=%v sound=%v", m.Config.ReducedMotion, m.ScrollStep, m.Config.ASCII, m.SoundEffects)
	}
	// Restore settings and return via Back button.
	press(m, "enter")
	press(m, "up")
	press(m, "enter")
	press(m, "up")
	press(m, "up")
	press(m, "enter")
	press(m, "esc")
	if m.Screen != "select" {
		t.Fatalf("settings Esc -> %q want select", m.Screen)
	}

	// 5. Select -> Intro -> Game.
	press(m, "up") // back to character grid
	press(m, "enter")
	if m.Screen != "intro" {
		t.Fatalf("select Enter -> %q want intro", m.Screen)
	}
	press(m, "down")
	if m.Scroll == 0 {
		t.Fatal("intro Down did not scroll portrait")
	}
	press(m, "enter")
	if m.Screen != "game" || m.Game == nil {
		t.Fatalf("intro Enter -> screen=%q game=%v", m.Screen, m.Game != nil)
	}

	// 6. Gameplay: Space hide/show drawer, scroll portrait, betting controls, Pause modal, Quit to Menu, Quit exit.
	press(m, "space")
	if m.DrawerOpen {
		t.Fatal("game Space did not hide drawer")
	}
	press(m, "down")
	if m.Scroll == 0 {
		t.Fatal("game Down did not scroll portrait")
	}
	press(m, "up")
	press(m, "space")
	if !m.DrawerOpen {
		t.Fatal("game Space did not reopen drawer")
	}
	// Test card discard toggle when in draw phase or bet adjustment in bet phase.
	if m.Game.Phase() == game.BettingBeforeDraw && m.Game.Actor() == game.Human {
		beforeBet := m.BetAmount
		press(m, "=")
		press(m, "-")
		if beforeBet > 0 && m.BetAmount != beforeBet {
			t.Fatalf("bet +/- did not roundtrip: before=%d after=%d", beforeBet, m.BetAmount)
		}
	}
	// Pause modal via P -> navigate to Quit to Main Menu -> No -> Resume.
	press(m, "p")
	if m.Modal != "pause" {
		t.Fatalf("game P -> modal=%q want pause", m.Modal)
	}
	press(m, "down") // Settings
	press(m, "down") // Quit to Main Menu
	press(m, "enter")
	if m.Modal != "quittomenu" {
		t.Fatalf("pause Quit to Main Menu -> modal=%q want quittomenu", m.Modal)
	}
	press(m, "enter") // No is focused by default -> returns to pause
	if m.Modal != "pause" {
		t.Fatalf("quittomenu default No -> modal=%q want pause", m.Modal)
	}
	press(m, "enter") // Resume
	if m.Modal != "" {
		t.Fatalf("pause Resume -> modal=%q want empty", m.Modal)
	}

	// Q opens exit screen; Enter on exit screen returns tea.Quit.
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'q', Text: "q"}))
	if m.Screen != exitScreen || cmd != nil {
		t.Fatalf("first Q -> screen=%q cmd=%v", m.Screen, cmd)
	}
	_, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if cmd == nil {
		t.Fatal("Enter on exit screen did not return tea.Quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("Enter on exit screen did not emit tea.QuitMsg")
	}
}

// TestMouseOnlyEveryScreenAndModal walks every screen and modal using ONLY
// rendered Canvas.Hits mouse clicks and mouse wheel events.
func TestMouseOnlyEveryScreenAndModal(t *testing.T) {
	access := &adultContentAccessFixture{}
	m := New(Config{
		Screen:            "opening",
		DisableSave:       true,
		ReducedMotion:     true,
		DeterministicSeed: 13,
		AdultContent:      access,
	}, realAssets(t).Clone())
	adultContentWindowSize(m, 104, 40)

	clickByID := func(id string) {
		t.Helper()
		h := findHit(t, m, id)
		click(m, h)
	}

	// 1. Opening: click F1: Help -> click Close -> click [ ENTER THE NIGHT ].
	clickByID("help")
	if m.Modal != "help" {
		t.Fatalf("mouse click help -> modal=%q", m.Modal)
	}
	clickByID("close")
	if m.Modal != "" {
		t.Fatalf("mouse click help close -> modal=%q", m.Modal)
	}
	clickByID("activate")
	if m.Screen != adultContentScreen {
		t.Fatalf("mouse click activate -> screen=%q want adult-content", m.Screen)
	}

	// 2. 18+ screen: click Continue.
	clickByID("adult-content-primary")
	if m.Screen != "collection" || !access.accepted {
		t.Fatalf("mouse click 18+ primary -> screen=%q accepted=%v", m.Screen, access.accepted)
	}

	// 3. Collection: click next/prev arrows, then Enter: Open.
	firstCol := m.SelectedCollection
	clickByID("collection-next")
	if m.SelectedCollection == firstCol {
		t.Fatal("mouse click collection-next did not change collection")
	}
	clickByID("collection-prev")
	if m.SelectedCollection != firstCol {
		t.Fatal("mouse click collection-prev did not return")
	}
	clickByID("collection-open")
	if m.Screen != "select" {
		t.Fatalf("mouse click collection-open -> %q want select", m.Screen)
	}

	// 4. Select: click character tile, pagination, Settings (all 4 toggles + Back), Gallery (earned image + wheel + Overview + Back), Continue.
	m.Save.Earn(progress.GrandRivieraHotel, "amy", 2)
	clickByID("character:chloe")
	if m.character().ID != "chloe" {
		t.Fatalf("mouse click character:chloe -> %q", m.character().ID)
	}
	clickByID("page-next")
	if m.Selected < 3 {
		t.Fatalf("mouse click page-next -> Selected=%d", m.Selected)
	}
	clickByID("page-prev")

	clickByID("collections")
	if m.Screen != "collection" {
		t.Fatalf("mouse click collections -> %q want collection", m.Screen)
	}
	clickByID("collection-open")
	if m.Screen != "select" {
		t.Fatalf("mouse click collection-open back -> %q want select", m.Screen)
	}

	clickByID("settings")
	if m.Screen != "settings" {
		t.Fatalf("mouse click settings -> %q", m.Screen)
	}
	for _, id := range []string{"setting:0", "setting:1", "setting:2", "setting:3"} {
		clickByID(id)
	}
	// Restore toggles back to initial ReducedMotion=true, ASCII=false.
	clickByID("setting:0")
	clickByID("setting:2")
	clickByID("back")
	if m.Screen != "select" {
		t.Fatalf("mouse click settings back -> %q", m.Screen)
	}

	clickByID("gallery")
	if m.Screen != "gallery" {
		t.Fatalf("mouse click gallery -> %q", m.Screen)
	}
	clickByID("gallery-item:0")
	if !m.GalleryDetail {
		t.Fatal("mouse click gallery-item:0 did not open detail")
	}
	// Mouse wheel down scrolls gallery detail.
	_, _ = m.Update(tea.MouseWheelMsg{X: 50, Y: 15, Button: tea.MouseWheelDown})
	if m.GalleryScroll == 0 {
		t.Fatal("mouse wheel did not scroll gallery detail")
	}
	clickByID("gallery-overview")
	if m.GalleryDetail {
		t.Fatal("mouse click gallery-overview did not return")
	}
	clickByID("gallery-back")
	if m.Screen != "select" {
		t.Fatalf("mouse click gallery-back -> %q", m.Screen)
	}

	// 5. Select -> Intro -> Game via mouse.
	clickByID("activate")
	if m.Screen != "intro" {
		t.Fatalf("mouse click Continue -> %q want intro", m.Screen)
	}
	_, _ = m.Update(tea.MouseWheelMsg{X: 50, Y: 15, Button: tea.MouseWheelDown})
	if m.Scroll == 0 {
		t.Fatal("mouse wheel did not scroll intro portrait")
	}
	clickByID("activate")
	if m.Screen != "game" || m.Game == nil {
		t.Fatalf("mouse click Start game -> screen=%q game=%v", m.Screen, m.Game != nil)
	}

	// 6. Gameplay mouse controls: hide/show drawer, wheel scroll, bet controls, Menu -> Pause -> Resume -> Quit to Main Menu -> Yes.
	clickByID("drawer")
	if m.DrawerOpen {
		t.Fatal("mouse click drawer did not hide cards")
	}
	_, _ = m.Update(tea.MouseWheelMsg{X: 50, Y: 15, Button: tea.MouseWheelDown})
	if m.Scroll == 0 {
		t.Fatal("mouse wheel did not scroll gameplay portrait")
	}
	clickByID("drawer")
	if !m.DrawerOpen {
		t.Fatal("mouse click drawer did not show cards")
	}
	if m.Game.Phase() == game.BettingBeforeDraw && m.Game.Actor() == game.Human {
		clickByID("bet-plus")
		clickByID("bet-minus")
	}
	clickByID("menu")
	if m.Modal != "pause" {
		t.Fatalf("mouse click menu -> modal=%q want pause", m.Modal)
	}
	clickByID("resume")
	if m.Modal != "" {
		t.Fatalf("mouse click pause resume -> modal=%q", m.Modal)
	}
	clickByID("menu")
	clickByID("characters")
	if m.Modal != "quittomenu" {
		t.Fatalf("mouse click pause characters -> modal=%q want quittomenu", m.Modal)
	}
	clickByID("quittomenu-yes")
	if m.Screen != "select" || m.Modal != "" {
		t.Fatalf("mouse click quittomenu-yes -> screen=%q modal=%q", m.Screen, m.Modal)
	}
}
