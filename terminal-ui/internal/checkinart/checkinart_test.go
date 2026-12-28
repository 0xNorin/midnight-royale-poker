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

	// Verify area-downsampled concierge portrait for resize hint renders cleanly without mutating base.
	sp56 := p.Sprite(56)
	for _, outSide := range []int{24, 28, 32, 36} {
		dst := make([]cell.Cell, outSide*(outSide/2))
		sp56.DrawScaled(dst, outSide, outSide/2, 0, 0, outSide, 8)
		nonZero := 0
		for _, cl := range dst {
			if cl.Rune != '▀' {
				t.Fatalf("outSide=%d unexpected rune %q", outSide, cl.Rune)
			}
			if cl.FG != 0 || cl.BG != 0 {
				nonZero++
			}
		}
		if nonZero != len(dst) {
			t.Fatalf("outSide=%d rendered %d/%d colored cells", outSide, nonZero, len(dst))
		}
	}

	// Verify transparent compositing preserves untouched background cells around corners
	// while painting opaque foreground pixels over the silhouette.
	bgMarker := cell.Cell{Rune: ' ', FG: cell.RGB(1, 2, 3), BG: cell.RGB(10, 12, 24)}
	dst := make([]cell.Cell, 40*20)
	for i := range dst {
		dst[i] = bgMarker
	}
	sp56.DrawScaledTransparent(dst, 40, 20, 0, 0, 40, 4)
	if dst[0] != bgMarker || dst[39] != bgMarker {
		t.Fatalf("expected outer transparent corners to stay untouched wallpaper: tl=%+v tr=%+v", dst[0], dst[39])
	}
	changed := 0
	for _, cl := range dst {
		if cl != bgMarker {
			changed++
		}
	}
	if changed < 250 || changed > 650 {
		t.Fatalf("transparent concierge silhouette changed %d/800 cells, expected ~400-500", changed)
	}
}
