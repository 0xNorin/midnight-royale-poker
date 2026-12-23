package ui

import "testing"

// TestIntroMusicStartsWhenSized verifies the theme starts only once the real
// terminal size has arrived (and is large enough) — never at Init, where the
// model still holds the launch-default size. This is the guard against the
// "two tracks play at once" bug on a small launch terminal.
func TestIntroMusicStartsWhenSized(t *testing.T) {
	m := openingModel()
	var log []string
	m.musicHook = func(s string) { log = append(log, s) }
	m.Init() // size still unknown -> no music
	if len(log) != 0 {
		t.Fatalf("music started before size known: %v", log)
	}
	m.resize(104, 40) // real size arrives -> play
	if len(log) != 1 || log[0] != "play" {
		t.Fatalf("want [play], got %v", log)
	}
}

// TestSmallLaunchThenGrowPlaysExactlyOnce captures the reported bug: a launch
// on a too-small terminal followed by a resize to a usable size must start the
// theme exactly once — not once at Init (default size) and again after the
// resize, which produced two overlapping tracks.
func TestSmallLaunchThenGrowPlaysExactlyOnce(t *testing.T) {
	m := openingModel()
	var log []string
	m.musicHook = func(s string) { log = append(log, s) }
	m.Init()          // size unknown -> no music
	m.resize(120, 30) // real (small) size arrives -> no music (below minimum)
	m.resize(104, 40) // grow to usable -> exactly one play
	if len(log) != 1 || log[0] != "play" {
		t.Fatalf("want exactly [play], got %v", log)
	}
}

// TestIntroMusicFadesOnLeavingOpening verifies Enter/Space (goScreen to select)
// triggers a fade-out rather than a hard stop.
func TestIntroMusicFadesOnLeavingOpening(t *testing.T) {
	m := openingModel()
	var log []string
	m.musicHook = func(s string) { log = append(log, s) }
	m.goScreen("select")
	if len(log) != 1 || log[0] != "fade" {
		t.Fatalf("want [fade], got %v", log)
	}
}

// TestNoFadeOutsideOpening verifies navigating between non-opening screens
// never triggers the intro fade.
func TestNoFadeOutsideOpening(t *testing.T) {
	m := openingModel()
	var log []string
	m.musicHook = func(s string) { log = append(log, s) }
	m.goScreen("game") // leaving opening: one fade
	log = log[:0]
	m.goScreen("select") // game -> select: no fade
	m.goScreen("intro")  // select -> intro: no fade
	if len(log) != 0 {
		t.Fatalf("want no fade, got %v", log)
	}
}
