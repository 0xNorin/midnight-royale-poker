package ui

import "testing"

func TestNormalNewPlayerDoesNotInheritVisualCompletionFixture(t *testing.T) {
	m := New(Config{DisableSave: true, AdultContentAccepted: true}, &Assets{})
	for _, c := range m.Characters {
		if c.Completed {
			t.Fatalf("normal new player inherited completion fixture for %s", c.ID)
		}
	}
}
