package sfw

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"midnight-royale/assets"
	"midnight-royale/internal/cell"
)

func TestDefaultPolicyCoversAll180ScenesAndMatchesArtPack(t *testing.T) {
	sum := sha256.Sum256(assets.Art)
	gotHash := hex.EncodeToString(sum[:])
	p := DefaultPolicy()
	if p.ArtPackSHA256 != gotHash {
		t.Fatalf("policy ArtPackSHA256 = %s, want %s", p.ArtPackSHA256, gotHash)
	}
	if len(p.Scenes) != 180 {
		t.Fatalf("len(Scenes) = %d, want 180", len(p.Scenes))
	}

	var clearCount, maskedCount, unrevCount, rectCount, totalArea int
	for key, entry := range p.Scenes {
		switch entry.Status {
		case StatusReviewedClear:
			clearCount++
			if len(entry.Rects) != 0 {
				t.Fatalf("%s is StatusReviewedClear but has %d rects", key, len(entry.Rects))
			}
		case StatusMasked:
			maskedCount++
			if !rectsValid(entry.Rects) {
				t.Fatalf("%s is StatusMasked with invalid rects: %+v", key, entry.Rects)
			}
			rectCount += len(entry.Rects)
			for _, r := range entry.Rects {
				totalArea += int(r.W) * int(r.H)
			}
		case StatusUnreviewed:
			unrevCount++
		default:
			t.Fatalf("%s has unknown status %v", key, entry.Status)
		}
	}
	if clearCount != 143 || maskedCount != 37 || unrevCount != 0 || rectCount != 66 || totalArea != 19619 {
		t.Fatalf("counts: clear=%d masked=%d unrev=%d rects=%d area=%d, want 143/37/0/66/19619",
			clearCount, maskedCount, unrevCount, rectCount, totalArea)
	}
}

func TestPolicyResolveFailClosedAndFallbacks(t *testing.T) {
	p := DefaultPolicy()
	hash := p.ArtPackSHA256

	// 1. Default zero mode is SFW.
	var zeroMode Mode
	if zeroMode != ModeSFW {
		t.Fatalf("zero Mode = %v, want ModeSFW", zeroMode)
	}

	// 2. Masked scene in SFW vs NSFW.
	dec := p.Resolve(hash, "amy", 5, ModeSFW)
	if dec.Kind != DecisionRenderMasked || dec.DisplayStage != 5 || len(dec.Rects) != 2 {
		t.Fatalf("amy05 SFW = %+v, want masked with 2 rects", dec)
	}
	decNSFW := p.Resolve(hash, "amy", 5, ModeNSFW)
	if decNSFW.Kind != DecisionRenderClear || decNSFW.DisplayStage != 5 || len(decNSFW.Rects) != 0 {
		t.Fatalf("amy05 NSFW = %+v, want clear unmodified", decNSFW)
	}

	// 3. Author-confirmed clear stage 05 (leila05) and all 34 author-approved
	// stage 04 scenes resolve to clear stage 04/05, while amy04/sophie04 stay masked.
	if d := p.Resolve(hash, "leila", 5, ModeSFW); d.Kind != DecisionRenderClear || d.DisplayStage != 5 {
		t.Fatalf("leila05 SFW = %+v, want clear", d)
	}
	for _, masked04 := range []string{"amy", "sophie"} {
		if d := p.Resolve(hash, masked04, 4, ModeSFW); d.Kind != DecisionRenderMasked || d.DisplayStage != 4 {
			t.Fatalf("%s04 SFW = %+v, want masked stage 4", masked04, d)
		}
	}
	if d := p.Resolve(hash, "ruby", 4, ModeSFW); d.Kind != DecisionRenderClear || d.DisplayStage != 4 || d.Status != StatusReviewedClear {
		t.Fatalf("ruby04 SFW = %+v, want clear stage 4", d)
	}

	// 4. Separate copied policy with a synthetically unreviewed stage 04 falls back
	// to approved stage 03 without mutating DefaultPolicy().
	copied := &Policy{
		ArtPackSHA256: p.ArtPackSHA256,
		Scenes:        make(map[string]SceneEntry, len(p.Scenes)),
	}
	for k, v := range p.Scenes {
		copied.Scenes[k] = v
	}
	copied.Scenes["ruby04"] = SceneEntry{Status: StatusUnreviewed}
	if d := copied.Resolve(hash, "ruby", 4, ModeSFW); d.Kind != DecisionFallbackStage || d.DisplayStage != 3 || d.Status != StatusUnreviewed {
		t.Fatalf("synthetic unreviewed ruby04 SFW = %+v, want fallback to stage 3", d)
	}
	if d := p.Resolve(hash, "ruby", 4, ModeSFW); d.Kind != DecisionRenderClear || d.DisplayStage != 4 {
		t.Fatal("shared DefaultPolicy was unexpectedly mutated")
	}

	// 5. Stale / mismatched / empty art.pack hash fails closed to opaque cover for ALL stages in SFW!
	for _, badHash := range []string{"", "0000000000000000000000000000000000000000000000000000000000000000"} {
		for stage := 1; stage <= 5; stage++ {
			d := p.Resolve(badHash, "amy", stage, ModeSFW)
			if d.Kind != DecisionOpaqueCover {
				t.Fatalf("bad hash %q stage %d resolved to %+v, want DecisionOpaqueCover", badHash, stage, d)
			}
		}
	}

	// 6. Unknown character or synthetic policy with corrupt/missing earlier stages fails closed to opaque cover.
	if d := p.Resolve(hash, "unknown-char", 2, ModeSFW); d.Kind != DecisionOpaqueCover {
		t.Fatalf("unknown char = %+v, want DecisionOpaqueCover", d)
	}
	synthetic := &Policy{
		ArtPackSHA256: "testhash",
		Scenes: map[string]SceneEntry{
			"test01": {Status: StatusUnreviewed},
			"test02": {Status: StatusMasked, Rects: nil},                                // corrupt empty rects
			"test03": {Status: StatusMasked, Rects: []Rect{{X: 90, Y: 0, W: 10, H: 5}}}, // out of bounds
		},
	}
	for stage := 1; stage <= 3; stage++ {
		if d := synthetic.Resolve("testhash", "test", stage, ModeSFW); d.Kind != DecisionOpaqueCover {
			t.Fatalf("synthetic corrupt stage %d = %+v, want DecisionOpaqueCover", stage, d)
		}
	}
}

func TestApplyRectsExplicitHalfBlockBlackAndOddBoundaries(t *testing.T) {
	// Fill 96x72 portrait inside a 100x35 canvas at artX=2, artY=2, artH=32, scroll=10.
	w, h := 100, 35
	cells := make([]cell.Cell, w*h)
	origFG := cell.RGB(200, 120, 80)
	origBG := cell.RGB(180, 100, 60)
	for i := range cells {
		cells[i] = cell.Cell{Rune: '▀', FG: origFG, BG: origBG}
	}

	// Rect spanning odd top (y=37) through even bottom (y=42):
	// y=37 -> cellRow 18 BG only (FG at y=36 untouched!)
	// y=38..41 -> cellRows 19,20 FG & BG
	// y=42 -> cellRow 21 FG only (BG at y=43 untouched!)
	ApplyRects(cells, w, h, 2, 2, 32, 10, []Rect{{X: 10, Y: 37, W: 5, H: 6}})

	cellAt := func(sx, cellY int) cell.Cell {
		cy := 2 + (cellY - 10)
		cx := 2 + sx
		return cells[cy*w+cx]
	}

	// Boundary checks at x=12 (inside [10,15)):
	if c := cellAt(12, 18); c.FG != origFG || c.BG != OpaqueBlack {
		t.Fatalf("row 18 (y=36/37) = %+v, want FG=orig BG=OpaqueBlack", c)
	}
	for _, r := range []int{19, 20} {
		if c := cellAt(12, r); c.FG != OpaqueBlack || c.BG != OpaqueBlack {
			t.Fatalf("row %d = %+v, want FG=BG=OpaqueBlack", r, c)
		}
	}
	if c := cellAt(12, 21); c.FG != OpaqueBlack || c.BG != origBG {
		t.Fatalf("row 21 (y=42/43) = %+v, want FG=OpaqueBlack BG=orig", c)
	}
	// Adjacent columns outside [10,15) untouched:
	for _, sx := range []int{9, 15} {
		if c := cellAt(sx, 19); c.FG != origFG || c.BG != origBG {
			t.Fatalf("outside col %d mutated: %+v", sx, c)
		}
	}
	// OpaqueBlack must never be terminal-default 0:
	if OpaqueBlack == 0 {
		t.Fatal("OpaqueBlack must have explicit RGB set bit, not terminal default 0")
	}
}
