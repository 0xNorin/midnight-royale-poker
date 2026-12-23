package ui

import "testing"

// TestRapidResizeStartsMusicOnce drives the model through many invalid/valid
// transitions; the theme must start exactly once and never restart.
func TestRapidResizeStartsMusicOnce(t *testing.T) {
	m := openingModel()
	var play, stop, fade int
	m.musicHook = func(s string) {
		switch s {
		case "play":
			play++
		case "stop":
			stop++
		case "fade":
			fade++
		}
	}
	m.Init()
	m.resize(120, 30) // too small
	for i := 0; i < 20; i++ {
		m.resize(104, 40) // valid
		m.resize(120, 30) // too small
	}
	m.resize(104, 40) // valid
	if play != 1 {
		t.Fatalf("play=%d want 1", play)
	}
	if stop != 0 || fade != 0 {
		t.Fatalf("unexpected stop/fade: stop=%d fade=%d", stop, fade)
	}
}

// TestSeveralValidResizesStartMusicOnce verifies repeated valid WindowSizeMsg
// events are idempotent.
func TestSeveralValidResizesStartMusicOnce(t *testing.T) {
	m := openingModel()
	var play int
	m.musicHook = func(s string) {
		if s == "play" {
			play++
		}
	}
	m.Init()
	for i := 0; i < 10; i++ {
		m.resize(104+i, 40)
	}
	if play != 1 {
		t.Fatalf("play=%d want 1", play)
	}
}

// TestLeaveIntroStopsOnce verifies leaving the intro fades the theme exactly
// once, and that resizing afterward does not start music again.
func TestLeaveIntroStopsOnce(t *testing.T) {
	m := openingModel()
	var log []string
	m.musicHook = func(s string) { log = append(log, s) }
	m.Init()
	m.resize(104, 40) // play
	log = log[:0]
	m.goScreen("select") // fade
	if len(log) != 1 || log[0] != "fade" {
		t.Fatalf("want [fade], got %v", log)
	}
	log = log[:0]
	m.resize(104, 40)
	if len(log) != 0 {
		t.Fatalf("music restarted after leaving intro: %v", log)
	}
}

// TestNewLifecycleMayStartAgain verifies a fresh title visit after a fade may
// start one new player.
func TestNewLifecycleMayStartAgain(t *testing.T) {
	m := openingModel()
	var log []string
	m.musicHook = func(s string) { log = append(log, s) }
	m.Init()
	m.resize(104, 40)    // play
	m.goScreen("select") // fade
	log = log[:0]
	m.enterTitle() // fresh lifecycle -> play
	if len(log) != 1 || log[0] != "play" {
		t.Fatalf("want [play], got %v", log)
	}
}
