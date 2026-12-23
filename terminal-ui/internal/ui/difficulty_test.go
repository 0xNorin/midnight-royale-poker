package ui

import (
	"strings"
	"testing"

	"midnight-royale/internal/opponent"
)

// TestFixedCharacterOrderAndBands verifies the fixed 36-character order and the
// three player-facing difficulty bands, in both the UI roster and the opponent
// profiles.
func TestFixedCharacterOrderAndBands(t *testing.T) {
	want := []string{"amy", "chloe", "ruby", "jenny", "sophie", "vanessa", "candy", "roxanne", "tiffany", "scarlett", "victoria", "electra", "amber", "bianca", "celeste", "elena", "leila", "maren", "marina", "nadia", "priya", "simone", "talia", "vivienne", "sora", "yasmin", "amara", "elise", "noura", "solveig", "leona", "valentina", "nadja", "imani", "samira", "lucia"}
	bands := []string{"Easy", "Easy", "Easy", "Easy", "Medium", "Medium", "Medium", "Medium", "Challenging", "Challenging", "Challenging", "Challenging", "Easy", "Easy", "Easy", "Easy", "Medium", "Medium", "Medium", "Medium", "Challenging", "Challenging", "Challenging", "Challenging", "Easy", "Easy", "Easy", "Easy", "Medium", "Medium", "Medium", "Medium", "Challenging", "Challenging", "Challenging", "Challenging"}

	chars := Characters()
	if len(chars) != 36 {
		t.Fatalf("characters = %d, want 36", len(chars))
	}
	for i, id := range want {
		if chars[i].ID != id {
			t.Fatalf("character %d = %s, want %s", i, chars[i].ID, id)
		}
		if characterBandFor(id) != bands[i] {
			t.Fatalf("band %d = %s, want %s", i, characterBandFor(id), bands[i])
		}
	}

	profiles := opponent.DefaultProfiles()
	if len(profiles) != 36 {
		t.Fatalf("profiles = %d, want 36", len(profiles))
	}
	for i, id := range want {
		if profiles[i].CharacterID != id || profiles[i].Band.String() != bands[i] {
			t.Fatalf("profile %d = %s/%s, want %s/%s", i, profiles[i].CharacterID, profiles[i].Band.String(), id, bands[i])
		}
	}
}

// TestDifficultyLabelIsInformationalNotSelectable verifies the manual selector
// is gone: left/right no longer change a difficulty, and the intro shows a fixed
// label with no arrows or obsolete selectable names.
func TestDifficultyLabelIsInformationalNotSelectable(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("intro")
	m.Difficulty = 0
	press(m, "right")
	press(m, "left")
	if m.Difficulty != 0 {
		t.Fatal("left/right still change the obsolete difficulty selector")
	}
	view := m.View().Content
	if !strings.Contains(view, "Difficulty:") {
		t.Fatal("intro no longer shows a difficulty label")
	}
	if strings.Contains(view, "‹") || strings.Contains(view, "›") {
		t.Fatal("difficulty selector arrows still rendered")
	}
	for _, old := range []string{"Relaxed", "Classic", "Bold"} {
		if strings.Contains(view, old) {
			t.Fatalf("obsolete selectable difficulty label %q still rendered", old)
		}
	}
}

// TestCharacterCardShowsNumberAndBand verifies the character card shows the
// numbered name and its difficulty band.
func TestCharacterCardShowsNumberAndBand(t *testing.T) {
	m := fixture()
	m.resize(104, 40)
	m.goScreen("select")
	view := m.View().Content
	if !strings.Contains(view, "01 · Amy") {
		t.Fatal("character card does not show the numbered name")
	}
	if !strings.Contains(view, "Easy") {
		t.Fatal("character card does not show the difficulty band")
	}
}

// TestObsoleteDifficultySettingDoesNotAffectProfile verifies that startRealMatch
// always selects the fixed profile for the chosen character regardless of the
// obsolete in-memory Difficulty field.
func TestObsoleteDifficultySettingDoesNotAffectProfile(t *testing.T) {
	for _, diff := range []int{0, 1, 2} {
		m := fixture()
		m.Config.Demo = false
		m.Config.DisableSave = true
		m.Config.DeterministicSeed = 7
		m.Selected = 11 // electra
		m.Difficulty = diff
		if err := m.startRealMatch(); err != nil {
			t.Fatalf("difficulty %d: %v", diff, err)
		}
		if m.Bot == nil {
			t.Fatalf("difficulty %d: no bot", diff)
		}
		p := m.Bot.Profile()
		if p.CharacterID != "electra" || p.Band != opponent.BandChallenging || p.Difficulty != opponent.Confident {
			t.Fatalf("difficulty %d selected wrong profile: %+v", diff, p)
		}
		if m.Game.Stacks() != [2]int{475, 475} {
			t.Fatalf("difficulty %d: stacks %v, want [475 475]", diff, m.Game.Stacks())
		}
	}
}
