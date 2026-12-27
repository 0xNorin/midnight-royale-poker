package fxscene

import (
	"testing"

	"midnight-royale/assets"
	"midnight-royale/internal/art"
	"midnight-royale/internal/cell"
)

func TestEmbedded180ScenesAndZeroAlloc(t *testing.T) {
	cat := DefaultCatalog()
	if len(cat.Scenes) != 180 {
		t.Fatalf("expected 180 embedded scenes, got %d", len(cat.Scenes))
	}
	pack, err := art.Open(assets.Art)
	if err != nil {
		t.Fatalf("art.Open: %v", err)
	}
	w, h := 104, 40
	cells := make([]cell.Cell, w*h)

	for sid, cs := range cat.Scenes {
		if len(cs.Layers) == 0 {
			t.Fatalf("%s: expected >= 1 active FX layer", sid)
		}
		a := pack["scene/"+sid]
		if a == nil {
			t.Fatalf("missing art scene/%s", sid)
		}
		for row := range 36 {
			a.Row(cells[(2+row)*w+4:], row)
		}
		cs.ApplyToCanvasCells(cells, w, h, 4, 2, 36, 0, a, 16, ProfileNormal)
	}

	// Verify strict 0 allocations on steady-state multi-preset scenes!
	for _, sid := range []string{"lucia04", "elise02", "nadia01", "vanessa01", "ruby04"} {
		cs := cat.Scene(sid)
		a := pack["scene/"+sid]
		_ = a.Load()
		allocs := testing.AllocsPerRun(100, func() {
			cs.ApplyToCanvasCells(cells, w, h, 4, 2, 36, 0, a, 16, ProfileNormal)
		})
		if allocs != 0 {
			t.Fatalf("%s allocated %.1f/op, want 0", sid, allocs)
		}
	}
}
