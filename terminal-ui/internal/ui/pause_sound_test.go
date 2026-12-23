package ui

import (
	"testing"

	"midnight-royale/internal/sfx"
)

// pauseCount counts how many times the pause-menu effect was requested.
func pauseCount(played []string) int {
	n := 0
	for _, s := range played {
		if s == sfx.Pause {
			n++
		}
	}
	return n
}

// TestPauseMenuSound verifies the pause sound fires exactly once on the
// transition into the pause modal, respects mute, and never fires on back
// navigation, drawer toggle, or unrelated modals. A generic key-press "blip"
// is unrelated feedback and is deliberately ignored.
func TestPauseMenuSound(t *testing.T) {
	t.Run("opens and plays once", func(t *testing.T) {
		m := fixture()
		var played []string
		m.sfxHook = func(name string) { played = append(played, name) }
		m.openModal("pause")
		if m.Modal != "pause" || pauseCount(played) != 1 {
			t.Fatalf("modal=%q played=%v, want one pause", m.Modal, played)
		}
		// Reopening while already paused must not replay.
		m.openModal("pause")
		if pauseCount(played) != 1 {
			t.Fatalf("duplicate replay: %v", played)
		}
		// A different modal must not play the pause sound.
		m.Modal = ""
		m.openModal("help")
		if pauseCount(played) != 1 {
			t.Fatalf("help modal played pause sound: %v", played)
		}
		// Closing then reopening replays exactly once.
		m.Modal = ""
		m.openModal("pause")
		if pauseCount(played) != 2 {
			t.Fatalf("reopen played %v, want two pause", played)
		}
	})

	t.Run("escape opens when drawer closed", func(t *testing.T) {
		m := fixture()
		var played []string
		m.sfxHook = func(name string) { played = append(played, name) }
		m.goScreen("game")
		m.DrawerOpen = false
		m.key("esc")
		if m.Modal != "pause" || pauseCount(played) != 1 {
			t.Fatalf("modal=%q played=%v", m.Modal, played)
		}
	})

	t.Run("escape closes drawer without pause sound", func(t *testing.T) {
		m := fixture()
		var played []string
		m.sfxHook = func(name string) { played = append(played, name) }
		m.goScreen("game")
		m.DrawerOpen = true
		m.key("esc")
		if m.Modal != "" || pauseCount(played) != 0 {
			t.Fatalf("modal=%q played=%v (drawer toggle must not pause)", m.Modal, played)
		}
	})

	t.Run("escape back navigation has no pause sound", func(t *testing.T) {
		m := fixture()
		var played []string
		m.sfxHook = func(name string) { played = append(played, name) }
		m.goScreen("select")
		m.key("esc") // select -> collection
		if pauseCount(played) != 0 {
			t.Fatalf("back navigation played pause sound: %v", played)
		}
	})

	t.Run("menu control plays once", func(t *testing.T) {
		m := fixture()
		var played []string
		m.sfxHook = func(name string) { played = append(played, name) }
		m.goScreen("game")
		m.hit("menu")
		if m.Modal != "pause" || pauseCount(played) != 1 {
			t.Fatalf("modal=%q played=%v", m.Modal, played)
		}
	})

	t.Run("muted model is silent but still opens", func(t *testing.T) {
		m := fixture()
		var played []string
		m.sfxHook = func(name string) { played = append(played, name) }
		m.SoundEffects = false
		m.openModal("pause")
		if m.Modal != "pause" || pauseCount(played) != 0 {
			t.Fatalf("modal=%q played=%v (muted should be silent)", m.Modal, played)
		}
	})
}
