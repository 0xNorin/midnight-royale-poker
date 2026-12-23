package ui

import (
	"testing"

	"midnight-royale/internal/sfx"
)

// TestSetSFXListenerFiresWhenSoundDisabled verifies the semantic SFX listener
// (used by the web transport) fires even when the desktop SoundEffects toggle
// is off — hosted sessions force SoundEffects off yet still need SFX events.
func TestSetSFXListenerFiresWhenSoundDisabled(t *testing.T) {
	m := fixture()
	m.SoundEffects = false
	var got []string
	m.SetSFXListener(func(name string) { got = append(got, name) })
	m.sfx(sfx.CardSlide)
	if len(got) != 1 || got[0] != sfx.CardSlide {
		t.Fatalf("listener events = %v, want [%s]", got, sfx.CardSlide)
	}
}
