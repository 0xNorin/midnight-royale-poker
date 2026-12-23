package poseanim_test

import (
	"bytes"
	"crypto/sha256"
	"testing"

	"midnight-royale/assets"
	"midnight-royale/internal/cell"
	"midnight-royale/internal/poseanim"
	"midnight-royale/internal/ui"
)

func TestPackAll180Keys(t *testing.T) {
	artAssets, err := ui.LoadAssets(assets.Art)
	if err != nil {
		t.Fatal(err)
	}
	if err := artAssets.Validate(); err != nil {
		t.Fatal(err)
	}
	pack, err := poseanim.Open(assets.Poses)
	if err != nil {
		t.Fatal(err)
	}

	cols := []ui.CollectionID{
		ui.CollectionGrandRivieraHotel,
		ui.CollectionAzurePalmsResort,
		ui.CollectionStarlightLodge,
	}
	for _, col := range cols {
		f, ok := pack.Collections[string(col)]
		if !ok {
			t.Fatalf("missing collection format %s", col)
		}
		pf, ff := f.Portrait, f.Final
		if pf.PauseMinMs != 3000 || pf.PauseMaxMs != 10000 || pf.LightProbability != 0.55 ||
			pf.MaxConsecutive != 2 || pf.PoseStepMs != 90 || pf.LightStepMs != 135 ||
			pf.OptionalGiggleOnTransition != 0 {
			t.Fatalf("%s: unexpected portrait format: %+v", col, pf)
		}
		if ff.StartIntervalMinMs != 3000 || ff.StartIntervalMaxMs != 5000 ||
			ff.BlinkStepMs != 55 || ff.Blink != [4]int{0, 1, 2, 3} {
			t.Fatalf("%s: unexpected final format: %+v", col, ff)
		}
	}

	count := 0
	for _, ch := range ui.ShippedCharacters() {
		otherCol := string(ui.CollectionGrandRivieraHotel)
		if ch.Collection == ui.CollectionGrandRivieraHotel {
			otherCol = string(ui.CollectionAzurePalmsResort)
		}
		for stage := 1; stage <= 5; stage++ {
			key := ch.ID + string([]byte{'0', byte('0' + stage)})
			mode := poseanim.ModePortrait
			wrongMode := poseanim.ModeFinal
			if stage == 5 {
				mode = poseanim.ModeFinal
				wrongMode = poseanim.ModePortrait
			}
			if pack.Scene(key, otherCol, mode) != nil {
				t.Fatalf("%s: accepted wrong collection %s", key, otherCol)
			}
			if pack.Scene(key, string(ch.Collection), wrongMode) != nil {
				t.Fatalf("%s: accepted wrong mode %v", key, wrongMode)
			}
			sc := pack.Scene(key, string(ch.Collection), mode)
			if sc == nil {
				t.Fatalf("%s: missing scene", key)
			}
			dec, err := sc.Decode(artAssets.Art[key])
			if err != nil {
				t.Fatalf("%s: decode failed: %v", key, err)
			}
			if stage == 5 {
				if len(dec.Frames) != poseanim.FinalFrames {
					t.Fatalf("%s: frame count=%d want %d", key, len(dec.Frames), poseanim.FinalFrames)
				}
				if len(dec.Frames[3].Samples) != 0 {
					t.Fatalf("%s: blink frame 3 not transparent", key)
				}
				if len(dec.BlinkCells) == 0 || len(dec.PoseCells) != 0 || len(dec.LightCells) != 0 {
					t.Fatalf("%s: invalid final cell lists: blink=%d pose=%d light=%d", key, len(dec.BlinkCells), len(dec.PoseCells), len(dec.LightCells))
				}
			} else {
				if len(dec.Frames) != poseanim.PortraitFrames {
					t.Fatalf("%s: frame count=%d want %d", key, len(dec.Frames), poseanim.PortraitFrames)
				}
				if len(dec.Frames[17].Samples) != 0 || len(dec.Frames[23].Samples) != 0 {
					t.Fatalf("%s: reset frames 17/23 not transparent", key)
				}
				if len(dec.Frames[poseanim.PortraitHeldB].Samples) == 0 || len(dec.Frames[poseanim.PortraitHeldC].Samples) == 0 {
					t.Fatalf("%s: held pose B or C is empty", key)
				}
				if len(dec.PoseCells) == 0 || len(dec.LightCells) == 0 {
					t.Fatalf("%s: empty pose or light cells", key)
				}
			}
			for _, list := range [][]poseanim.CellCoord{dec.PoseCells, dec.LightCells, dec.BlinkCells} {
				for _, cc := range list {
					if cc.X >= poseanim.TileWidth || cc.Y >= poseanim.TileHeight/2 {
						t.Fatalf("%s: cell coord out of bounds: %+v", key, cc)
					}
				}
			}
			count++
		}
	}
	if count != 180 {
		t.Fatalf("verified %d scenes, want 180", count)
	}
}

func TestDamagedPosePackIsRefused(t *testing.T) {
	good := assets.Poses
	for name, data := range map[string][]byte{
		"nil":             nil,
		"wrong magic":     []byte("MRP0123456"),
		"truncated index": good[:120],
		"truncated data":  good[:len(good)-1000],
		"trailing bytes":  append(bytes.Clone(good), 0x00),
	} {
		if _, err := poseanim.Open(data); err == nil {
			t.Errorf("%s: accepted damaged pose pack", name)
		}
	}

	artAssets, err := ui.LoadAssets(assets.Art)
	if err != nil {
		t.Fatal(err)
	}

	// Mismatched base artwork must fail baseRGB verification on Decode.
	pack, err := poseanim.Open(good)
	if err != nil {
		t.Fatal(err)
	}
	sc := pack.Scene("amy01", string(ui.CollectionGrandRivieraHotel), poseanim.ModePortrait)
	if _, err := sc.Decode(artAssets.Art["amy02"]); err == nil {
		t.Fatal("Decode accepted wrong base artwork")
	}

	// Flipping a bit inside the last scene's compressed payload (lucia05) must fail Decode.
	corrupt := bytes.Clone(good)
	corrupt[len(corrupt)-20] ^= 0x40
	badPack, err := poseanim.Open(corrupt)
	if err != nil {
		t.Fatal(err)
	}
	lastScene := badPack.Scene("lucia05", string(ui.CollectionStarlightLodge), poseanim.ModeFinal)
	if lastScene == nil {
		t.Fatal("missing lucia05 in pack")
	}
	if _, err := lastScene.Decode(artAssets.Art["lucia05"]); err == nil {
		t.Fatal("flipped payload bit went unnoticed")
	}
}

func TestPackerValidationAndRoundTrip(t *testing.T) {
	frames := []poseanim.Patch{
		{Samples: []poseanim.Sample{{X: 10, Y: 12, Color: cell.RGB(120, 80, 40)}}},
		{Samples: []poseanim.Sample{{X: 10, Y: 12, Color: cell.RGB(130, 90, 50)}}},
		{Samples: []poseanim.Sample{{X: 11, Y: 13, Color: cell.RGB(200, 190, 180)}}},
		{}, // frame 3 transparent
	}
	base := make([]byte, poseanim.TileWidth*poseanim.TileHeight*2*3)
	for i := range base {
		base[i] = byte((i * 17) & 0xff)
	}
	packer := poseanim.NewPacker()
	cf := poseanim.CollectionFormat{
		Portrait: poseanim.PortraitFormat{
			Columns: 6, Rows: 4,
			Poses:      [3][6]int{{0, 1, 2, 3, 4, 5}, {6, 7, 8, 9, 10, 11}, {12, 13, 14, 15, 16, 17}},
			Light:      [6]int{18, 19, 20, 21, 22, 23},
			PoseStepMs: 90, LightStepMs: 135, PauseMinMs: 3000, PauseMaxMs: 10000,
			LightProbability: 0.55, MaxConsecutive: 2, OptionalGiggleOnTransition: 0,
		},
		Final: poseanim.FinalFormat{
			Columns: 4, Rows: 1, Blink: [4]int{0, 1, 2, 3}, BlinkStepMs: 55,
			StartIntervalMinMs: 3000, StartIntervalMaxMs: 5000,
		},
	}
	if err := packer.AddCollection("test-col", cf); err != nil {
		t.Fatal(err)
	}
	if err := packer.AddScene("test05", "test-col", poseanim.ModeFinal, "", base, frames); err != nil {
		t.Fatal(err)
	}
	opened, err := poseanim.Open(packer.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	sc := opened.Scene("test05", "test-col", poseanim.ModeFinal)
	if sc == nil || sc.BaseRGB != sha256.Sum256(base) {
		t.Fatal("round-trip scene lookup or baseRGB hash mismatch")
	}

	// Non-empty final reset frame 3 must be rejected.
	badFrames := []poseanim.Patch{
		frames[0], frames[1], frames[2],
		{Samples: []poseanim.Sample{{X: 5, Y: 5, Color: cell.RGB(1, 2, 3)}}},
	}
	if _, _, err := poseanim.EncodeScene(poseanim.ModeFinal, badFrames, base[:poseanim.TileWidth*poseanim.TileHeight*3]); err == nil {
		t.Fatal("EncodeScene accepted non-empty final reset frame")
	}
}
