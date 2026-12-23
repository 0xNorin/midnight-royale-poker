package ui

import "testing"

// The free Open edition must present no commerce surface at all: no Shop
// action, no Check Updates row and no Purchases & Recovery row. It must also
// present the complete roster with every character playable.
func TestOpenEditionOmitsCommercialUI(t *testing.T) {
	if hasButton(fixture().selectButtons(), "shop") {
		t.Error("Open edition must omit the Shop action")
	}
	items := fixture().settingsItems()
	if hasSetting(items, "update") {
		t.Error("Open edition must omit Check Updates")
	}
	if hasSetting(items, "purchases") {
		t.Error("Open edition must omit Purchases & Recovery")
	}
	chars := ShippedCharacters()
	if len(chars) != 36 {
		t.Fatalf("Open edition roster = %d characters, want 36", len(chars))
	}
	m := fixture()
	for _, c := range chars {
		m.selectCharacterByID(c.ID)
		if !m.accessible() {
			t.Errorf("character %s must be playable", c.ID)
		}
	}
}
