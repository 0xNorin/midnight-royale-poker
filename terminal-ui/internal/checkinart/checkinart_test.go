package checkinart

import (
	"testing"

	"midnight-royale/assets"
	"midnight-royale/internal/cell"
)

func TestOpenEmbeddedCheckInPack(t *testing.T) {
	p, err := Open(assets.CheckIn)
	if err != nil {
		t.Fatalf("Open(assets.CheckIn): %v", err)
	}
	for _, side := range []int{56, 60, 68, 80} {
		sp := p.Sprite(side)
		if sp == nil {
			t.Fatalf("missing sprite side %d", side)
		}
		if sp.Side != side || sp.Rows != side/2 || len(sp.BaseCells) != side*(side/2) {
			t.Fatalf("side %d bad dimensions: %+v", side, sp)
		}
		if len(sp.Deltas) != 8 {
			t.Fatalf("side %d deltas = %d, want 8", side, len(sp.Deltas))
		}
		for fi, d := range sp.Deltas {
			if len(d) == 0 {
				t.Fatalf("side %d frame %d has 0 changed cells", side, fi+1)
			}
		}
		// Draw base and wink frame without mutating Sprite.
		buf0 := make([]cell.Cell, side*(side/2))
		buf3 := make([]cell.Cell, side*(side/2))
		sp.Draw(buf0, side, side/2, 0, 0, 0)
		sp.Draw(buf3, side, side/2, 0, 0, 3)
		diffs := 0
		for i := range buf0 {
			if buf0[i] != buf3[i] {
				diffs++
			}
		}
		if diffs != len(sp.Deltas[2]) {
			t.Fatalf("side %d frame 3 diff cells = %d, want %d", side, diffs, len(sp.Deltas[2]))
		}
	}
}
