package main

import (
	"testing"

	"midnight-royale/internal/ui"
)

// TestInvalidLaunchRejected pins the launch contract: a screen, stage or
// character id that does not exist must be refused before the terminal is
// touched.
func TestInvalidLaunchRejected(t *testing.T) {
	for _, c := range []ui.Config{{Screen: "bad"}, {Screen: "game", Stage: 6}, {Screen: "game", Stage: 1, Character: "../amy"}} {
		if validate(c) == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
}
