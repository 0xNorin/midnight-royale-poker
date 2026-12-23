package ui

import (
	"testing"

	"midnight-royale/internal/art"
)

// TestAssetsCloneIsIndependent proves the per-session asset clone never leaks
// artwork back into the shared bundle other sessions see.
func TestAssetsCloneIsIndependent(t *testing.T) {
	orig := &Assets{
		Art:         map[string]*art.Art{"shared-scene": {}},
		Faces:       map[string]*art.Art{},
		Collections: map[string]*art.Art{},
	}
	clone := orig.Clone()

	// Add artwork to the session clone only.
	clone.Art["jenny-scene"] = &art.Art{}

	if _, leaked := orig.Art["jenny-scene"]; leaked {
		t.Fatal("clone mutation leaked into the shared asset bundle")
	}
	if _, ok := clone.Art["shared-scene"]; !ok {
		t.Fatal("clone must retain the shared artwork")
	}
}
