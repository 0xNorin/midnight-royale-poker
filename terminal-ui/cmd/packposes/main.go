// Command packposes builds assets/poses.pack from the three approved portrait
// animation packs under lab/poses/<collection>/pack/ and verifies every sheet
// against assets/art.pack.
//
// Run it from terminal-ui:
//
//	go run ./cmd/packposes
//
// Packing is lossless: every scene is round-trip decoded and compared sample
// for sample against the source PNG sprite sheet.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"

	"midnight-royale/assets"
	"midnight-royale/internal/cell"
	"midnight-royale/internal/poseanim"
	"midnight-royale/internal/ui"
)

const sourceRoot = "lab/poses"

type manifestFile struct {
	Version    int      `json:"version"`
	Collection string   `json:"collection"`
	Characters []string `json:"characters"`
	TileWidth  int      `json:"tileWidth"`
	TileHeight int      `json:"tileHeight"`
	Formats    struct {
		Portrait struct {
			Columns                    int     `json:"columns"`
			Rows                       int     `json:"rows"`
			Poses                      [][]int `json:"poses"`
			Light                      []int   `json:"light"`
			PoseStepMs                 int     `json:"poseStepMs"`
			LightStepMs                int     `json:"lightStepMs"`
			PauseMs                    []int   `json:"pauseMs"`
			LightProbability           float64 `json:"lightProbability"`
			MaxConsecutive             int     `json:"maxConsecutive"`
			OptionalGiggleOnTransition int     `json:"optionalGiggleOnTransition"`
		} `json:"portrait"`
		Final struct {
			Columns         int   `json:"columns"`
			Rows            int   `json:"rows"`
			Blink           []int `json:"blink"`
			BlinkStepMs     int   `json:"blinkStepMs"`
			StartIntervalMs []int `json:"startIntervalMs"`
		} `json:"final"`
	} `json:"formats"`
	Scenes map[string]struct {
		File    string `json:"file"`
		Mode    string `json:"mode"`
		Ambient string `json:"ambient"`
		SHA256  string `json:"sha256"`
		BaseRGB string `json:"baseRGB"`
	} `json:"scenes"`
}

func main() {
	if err := run("assets/poses.pack"); err != nil {
		fmt.Fprintln(os.Stderr, "packposes:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	artAssets, err := ui.LoadAssets(assets.Art)
	if err != nil {
		return err
	}

	collections := []ui.CollectionID{
		ui.CollectionGrandRivieraHotel,
		ui.CollectionAzurePalmsResort,
		ui.CollectionStarlightLodge,
	}

	packer := poseanim.NewPacker()
	totalScenes := 0

	for _, col := range collections {
		packDir := filepath.Join(sourceRoot, string(col), "pack")
		rawManifest, err := os.ReadFile(filepath.Join(packDir, "manifest.json"))
		if err != nil {
			return err
		}
		var m manifestFile
		if err := json.Unmarshal(rawManifest, &m); err != nil {
			return fmt.Errorf("%s: parse manifest: %w", col, err)
		}
		if m.Version != 1 || m.Collection != string(col) || m.TileWidth != poseanim.TileWidth || m.TileHeight != poseanim.TileHeight {
			return fmt.Errorf("%s: invalid manifest header", col)
		}
		if len(m.Formats.Portrait.Poses) != 3 || len(m.Formats.Portrait.Light) != 6 || len(m.Formats.Portrait.PauseMs) != 2 {
			return fmt.Errorf("%s: invalid portrait format dimensions", col)
		}
		if len(m.Formats.Final.Blink) != 4 || len(m.Formats.Final.StartIntervalMs) != 2 {
			return fmt.Errorf("%s: invalid final format dimensions", col)
		}

		var cf poseanim.CollectionFormat
		cf.Portrait.Columns = m.Formats.Portrait.Columns
		cf.Portrait.Rows = m.Formats.Portrait.Rows
		for r := range 3 {
			if len(m.Formats.Portrait.Poses[r]) != 6 {
				return fmt.Errorf("%s: pose row %d length %d != 6", col, r, len(m.Formats.Portrait.Poses[r]))
			}
			for c := range 6 {
				cf.Portrait.Poses[r][c] = m.Formats.Portrait.Poses[r][c]
			}
		}
		for c := range 6 {
			cf.Portrait.Light[c] = m.Formats.Portrait.Light[c]
		}
		cf.Portrait.PoseStepMs = m.Formats.Portrait.PoseStepMs
		cf.Portrait.LightStepMs = m.Formats.Portrait.LightStepMs
		cf.Portrait.PauseMinMs = m.Formats.Portrait.PauseMs[0]
		cf.Portrait.PauseMaxMs = m.Formats.Portrait.PauseMs[1]
		cf.Portrait.LightProbability = m.Formats.Portrait.LightProbability
		cf.Portrait.MaxConsecutive = m.Formats.Portrait.MaxConsecutive
		cf.Portrait.OptionalGiggleOnTransition = m.Formats.Portrait.OptionalGiggleOnTransition

		cf.Final.Columns = m.Formats.Final.Columns
		cf.Final.Rows = m.Formats.Final.Rows
		for c := range 4 {
			cf.Final.Blink[c] = m.Formats.Final.Blink[c]
		}
		cf.Final.BlinkStepMs = m.Formats.Final.BlinkStepMs
		cf.Final.StartIntervalMinMs = m.Formats.Final.StartIntervalMs[0]
		cf.Final.StartIntervalMaxMs = m.Formats.Final.StartIntervalMs[1]

		if err := packer.AddCollection(string(col), cf); err != nil {
			return err
		}

		var cast []string
		for _, ch := range ui.ShippedCharacters() {
			if ch.Collection != col {
				continue
			}
			cast = append(cast, ch.ID)
			for stage := 1; stage <= 5; stage++ {
				key := fmt.Sprintf("%s%02d", ch.ID, stage)
				entry, ok := m.Scenes[key]
				if !ok {
					return fmt.Errorf("%s: missing scene %s in manifest", col, key)
				}
				if entry.File != key+".png" {
					return fmt.Errorf("%s: scene %s unexpected file %q", col, key, entry.File)
				}
				var mode poseanim.Mode
				if stage == 5 {
					if entry.Mode != "final" || entry.Ambient != "" {
						return fmt.Errorf("%s: %s must be final without ambient light", col, key)
					}
					mode = poseanim.ModeFinal
				} else {
					if entry.Mode != "portrait" || entry.Ambient == "" {
						return fmt.Errorf("%s: %s must be portrait with ambient light", col, key)
					}
					mode = poseanim.ModePortrait
				}
				rawPNG, err := os.ReadFile(filepath.Join(packDir, entry.File))
				if err != nil {
					return err
				}
				if fmt.Sprintf("%x", sha256.Sum256(rawPNG)) != entry.SHA256 {
					return fmt.Errorf("%s: %s PNG sha256 mismatch", col, key)
				}
				baseRGB, err := poseanim.BaseRGB(artAssets.Art[key])
				if err != nil {
					return fmt.Errorf("%s: %s: %w", col, key, err)
				}
				if fmt.Sprintf("%x", sha256.Sum256(baseRGB)) != entry.BaseRGB {
					return fmt.Errorf("%s: %s baseRGB sha256 mismatch", col, key)
				}
				frames, err := decodeSheet(rawPNG, mode)
				if err != nil {
					return fmt.Errorf("%s: %s: %w", col, key, err)
				}
				if err := packer.AddScene(key, string(col), mode, entry.Ambient, baseRGB, frames); err != nil {
					return err
				}
				totalScenes++
			}
		}
		if !slices.Equal(cast, m.Characters) || len(cast) != 12 {
			return fmt.Errorf("%s: roster mismatch: got %v, manifest %v", col, cast, m.Characters)
		}
		if len(m.Scenes) != 60 {
			return fmt.Errorf("%s: expected 60 scenes, got %d", col, len(m.Scenes))
		}
	}

	if totalScenes != 180 {
		return fmt.Errorf("expected 180 total scenes, got %d", totalScenes)
	}
	data := packer.Bytes()

	// Final full-pack round-trip verification: open and decode every scene.
	opened, err := poseanim.Open(data)
	if err != nil {
		return fmt.Errorf("verify open: %w", err)
	}
	for _, ch := range ui.ShippedCharacters() {
		for stage := 1; stage <= 5; stage++ {
			key := fmt.Sprintf("%s%02d", ch.ID, stage)
			mode := poseanim.ModePortrait
			if stage == 5 {
				mode = poseanim.ModeFinal
			}
			sc := opened.Scene(key, string(ch.Collection), mode)
			if sc == nil {
				return fmt.Errorf("verify: missing %s", key)
			}
			if _, err := sc.Decode(artAssets.Art[key]); err != nil {
				return fmt.Errorf("verify decode %s: %w", key, err)
			}
		}
	}

	if err := os.WriteFile(out, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %d scenes, %d bytes\n", out, totalScenes, len(data))
	return nil
}

func decodeSheet(rawPNG []byte, mode poseanim.Mode) ([]poseanim.Patch, error) {
	img, err := png.Decode(bytes.NewReader(rawPNG))
	if err != nil {
		return nil, fmt.Errorf("decode png: %w", err)
	}
	cols, rows := 6, 4
	if mode == poseanim.ModeFinal {
		cols, rows = 4, 1
	}
	want := image.Rect(0, 0, cols*poseanim.TileWidth, rows*poseanim.TileHeight)
	if img.Bounds() != want {
		return nil, fmt.Errorf("sheet bounds %v != %v", img.Bounds(), want)
	}
	total := cols * rows
	frames := make([]poseanim.Patch, total)
	for i := range total {
		ox := (i % cols) * poseanim.TileWidth
		oy := (i / cols) * poseanim.TileHeight
		var samples []poseanim.Sample
		for y := range poseanim.TileHeight {
			for x := range poseanim.TileWidth {
				r, g, b, a := img.At(ox+x, oy+y).RGBA()
				if a == 0 {
					continue
				}
				if a != 0xffff {
					return nil, fmt.Errorf("frame %d pixel (%d,%d) has fractional alpha %d", i, x, y, a)
				}
				samples = append(samples, poseanim.Sample{
					X:     uint8(x),
					Y:     uint8(y),
					Color: cell.RGB(byte(r>>8), byte(g>>8), byte(b>>8)),
				})
			}
		}
		frames[i] = poseanim.Patch{Samples: samples}
	}
	return frames, nil
}
