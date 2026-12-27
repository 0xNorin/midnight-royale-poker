// Package fxscene executes all 180 declarative living-scene FX recipes
// (water, fire, warm lamps, neon marquees, snow, rain, steam, palm breeze,
// glints, and parallax) directly onto Midnight Royale portrait Canvas cells
// with zero heap allocations per frame.
package fxscene

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sync"

	"midnight-royale/internal/art"
	"midnight-royale/internal/cell"
)

//go:embed fx_catalog.json.gz
var embeddedCatalogGZ []byte

const (
	SceneW      = 96
	SceneH      = 144
	ScenePixels = SceneW * SceneH
	SceneCellsH = SceneH / 2
	SceneCells  = SceneW * SceneCellsH
)

// Profile governs continuous living-FX cadence and SSH bandwidth budget.
type Profile uint8

const (
	ProfileReduced Profile = iota // 0 B/s continuous FX
	ProfileSparsam                // Half cadence (3 Hz max), <= 6 kB/s
	ProfileNormal                 // Default balanced cadence (6 Hz), <= 15 kB/s
	ProfileFull                   // Full cadence
)

func (p Profile) String() string {
	switch p {
	case ProfileReduced:
		return "OFF"
	case ProfileSparsam:
		return "SPARSAM"
	case ProfileNormal:
		return "NORMAL"
	case ProfileFull:
		return "FULL"
	default:
		return "NORMAL"
	}
}

func (p Profile) Next() Profile {
	return (p + 1) % 4
}

type AmbienceConfig struct {
	ID     string  `json:"id"`
	GainDB float64 `json:"gain_db"`
}

type GiggleConfig struct {
	Chance    float64 `json:"chance"`
	CooldownS int     `json:"cooldown_s"`
	GainDB    float64 `json:"gain_db"`
}

type LayerJSON struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Preset    string `json:"preset"`
	Enabled   bool   `json:"enabled"`
	Hz        int    `json:"hz"`
	Intensity int    `json:"intensity"`
	Pixels    []int  `json:"pixels"`
}

type SceneJSON struct {
	SceneID  string         `json:"scene_id"`
	Ambience AmbienceConfig `json:"ambience"`
	Giggles  GiggleConfig   `json:"giggles"`
	Layers   []LayerJSON    `json:"layers"`
}

type CatalogJSON struct {
	SchemaVersion int                  `json:"schema_version"`
	TotalScenes   int                  `json:"total_scenes"`
	Scenes        map[string]SceneJSON `json:"scenes"`
}

type PresetKind uint8

const (
	PresetUnknown PresetKind = iota
	PresetHearthFire
	PresetCandleFlame
	PresetTorchBrazier
	PresetWarmLamp
	PresetNeonMarquee
	PresetSparkleGlint
	PresetOceanC4
	PresetPoolRipple
	PresetWindowSnow
	PresetRainGlass
	PresetCupSteam
	PresetPalmBreeze
	PresetWindowParallax
)

func ParsePreset(name string) PresetKind {
	switch name {
	case "hearth-fire":
		return PresetHearthFire
	case "candle-flame":
		return PresetCandleFlame
	case "torch-brazier":
		return PresetTorchBrazier
	case "warm-lamp":
		return PresetWarmLamp
	case "neon-marquee":
		return PresetNeonMarquee
	case "sparkle-glint":
		return PresetSparkleGlint
	case "ocean-c4":
		return PresetOceanC4
	case "pool-ripple":
		return PresetPoolRipple
	case "window-snow":
		return PresetWindowSnow
	case "rain-glass":
		return PresetRainGlass
	case "cup-steam":
		return PresetCupSteam
	case "palm-breeze":
		return PresetPalmBreeze
	case "window-parallax":
		return PresetWindowParallax
	default:
		return PresetUnknown
	}
}

type CompiledLayer struct {
	ID        string
	Name      string
	Kind      PresetKind
	Enabled   bool
	Hz        uint64
	Intensity int
	Pixels    []uint16
	MinX      int
	MaxX      int
	MinY      int
	MaxY      int
	BW        int
	BH        int
	PixMask   []uint64
}

func (l *CompiledLayer) hasPix(p int) bool {
	if p < 0 || p >= ScenePixels {
		return false
	}
	return (l.PixMask[p>>6] & (1 << uint(p&63))) != 0
}

// CompiledScene is immutable and safe for concurrent read-only access across SSH sessions.
type CompiledScene struct {
	ID       string
	Ambience AmbienceConfig
	Giggles  GiggleConfig
	Layers   []CompiledLayer
	FXCells  []uint16
}

type Catalog struct {
	Scenes map[string]*CompiledScene
}

var defaultCatalogOnce = sync.OnceValues(func() (*Catalog, error) {
	return LoadCatalogGzip(embeddedCatalogGZ)
})

// DefaultCatalog returns the embedded, precompiled 180-scene Midnight Royale FX catalog.
func DefaultCatalog() *Catalog {
	cat, err := defaultCatalogOnce()
	if err != nil {
		return &Catalog{Scenes: map[string]*CompiledScene{}}
	}
	return cat
}

func LoadCatalogGzip(gzBytes []byte) (*Catalog, error) {
	gr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return nil, fmt.Errorf("fxscene gzip: %w", err)
	}
	defer gr.Close()
	raw, err := io.ReadAll(gr)
	if err != nil {
		return nil, fmt.Errorf("fxscene read: %w", err)
	}
	var doc CatalogJSON
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("fxscene json: %w", err)
	}
	cat := &Catalog{Scenes: make(map[string]*CompiledScene, len(doc.Scenes))}
	for sid, sc := range doc.Scenes {
		cat.Scenes[sid] = CompileScene(sc)
	}
	return cat, nil
}

func CompileScene(sc SceneJSON) *CompiledScene {
	cs := &CompiledScene{
		ID:       sc.SceneID,
		Ambience: sc.Ambience,
		Giggles:  sc.Giggles,
	}
	if cs.Giggles.Chance <= 0 && cs.Giggles.CooldownS <= 0 {
		cs.Giggles = GiggleConfig{Chance: 0.55, CooldownS: 20, GainDB: 0}
	}
	var cellBitset [SceneCells/64 + 1]uint64

	for _, lj := range sc.Layers {
		if len(lj.Pixels) == 0 {
			continue
		}
		kind := ParsePreset(lj.Preset)
		if kind == PresetUnknown {
			continue
		}
		hz := max(1, min(12, lj.Hz))
		inten := lj.Intensity
		if inten < 10 {
			inten = 85
		} else if inten > 100 {
			inten = 100
		}
		cl := CompiledLayer{
			ID:        lj.ID,
			Name:      lj.Name,
			Kind:      kind,
			Enabled:   lj.Enabled,
			Hz:        uint64(hz),
			Intensity: inten,
			Pixels:    make([]uint16, 0, len(lj.Pixels)),
			MinX:      SceneW,
			MaxX:      0,
			MinY:      SceneH,
			MaxY:      0,
			PixMask:   make([]uint64, ScenePixels/64),
		}
		for _, p := range lj.Pixels {
			if p < 0 || p >= ScenePixels || cl.hasPix(p) {
				continue
			}
			cl.PixMask[p>>6] |= 1 << uint(p&63)
			cl.Pixels = append(cl.Pixels, uint16(p))
			y := p / SceneW
			x := p - y*SceneW
			if x < cl.MinX {
				cl.MinX = x
			}
			if x > cl.MaxX {
				cl.MaxX = x
			}
			if y < cl.MinY {
				cl.MinY = y
			}
			if y > cl.MaxY {
				cl.MaxY = y
			}
			cid := (y>>1)*SceneW + x
			cellBitset[cid>>6] |= 1 << uint(cid&63)
		}
		if len(cl.Pixels) == 0 {
			continue
		}
		slices.Sort(cl.Pixels)
		cl.BW = max(1, cl.MaxX-cl.MinX+1)
		cl.BH = max(1, cl.MaxY-cl.MinY+1)
		cs.Layers = append(cs.Layers, cl)
	}

	for cid := range SceneCells {
		if (cellBitset[cid>>6] & (1 << uint(cid&63))) != 0 {
			cs.FXCells = append(cs.FXCells, uint16(cid))
		}
	}
	return cs
}

func (c *Catalog) Scene(sceneID string) *CompiledScene {
	if c == nil {
		return nil
	}
	return c.Scenes[sceneID]
}

var (
	sin16    = [16]int64{0, 49, 90, 117, 127, 117, 90, 49, 0, -49, -90, -117, -127, -117, -90, -49}
	firePal6 = [6][3]byte{
		{112, 34, 14}, {168, 56, 18}, {214, 92, 24},
		{242, 138, 36}, {252, 190, 68}, {255, 236, 150},
	}
	warmLampWave = [6]int{0, 26, 54, 72, 54, 26}
)

func hash32(x uint32) uint32 {
	x = ((x >> 16) ^ x) * 0x45d9f3b
	x = ((x >> 16) ^ x) * 0x45d9f3b
	return (x >> 16) ^ x
}

func blendRGB(r, g, b, tr, tg, tb byte, alpha int) (byte, byte, byte) {
	inv := 256 - alpha
	return byte((int(r)*inv + int(tr)*alpha) >> 8),
		byte((int(g)*inv + int(tg)*alpha) >> 8),
		byte((int(b)*inv + int(tb)*alpha) >> 8)
}

// ApplyToCanvasCells paints all enabled living-FX layers for this scene directly
// into Midnight Royale's Canvas cells inside the visible portrait viewport.
// Call strictly BEFORE sfw.ApplyRects so SFW masks always win. Zero allocations.
func (cs *CompiledScene) ApplyToCanvasCells(
	cells []cell.Cell, canvasW, canvasH, artX, artY, artH, scroll int,
	base *art.Art, t24 uint64, prof Profile,
) {
	if cs == nil || base == nil || prof == ProfileReduced || artH <= 0 || len(cs.Layers) == 0 {
		return
	}
	minVisY := scroll * 2
	maxVisY := (scroll+artH)*2 - 1

	setPix := func(x, y int, r, g, b byte) {
		if y < minVisY || y > maxVisY {
			return
		}
		screenRow := (y >> 1) - scroll
		if screenRow < 0 || screenRow >= artH {
			return
		}
		yy := artY + screenRow
		xx := artX + x
		if yy < 0 || yy >= canvasH || xx < 0 || xx >= canvasW {
			return
		}
		cl := &cells[yy*canvasW+xx]
		col := cell.RGB(r, g, b)
		if y&1 == 0 {
			cl.FG = col
		} else {
			cl.BG = col
		}
	}

	blendPix := func(x, y int, tr, tg, tb byte, alpha int) {
		if alpha <= 0 || y < minVisY || y > maxVisY {
			return
		}
		if alpha >= 256 {
			setPix(x, y, tr, tg, tb)
			return
		}
		br, bg, bb, ok := base.PixelRGB(x, y)
		if !ok {
			return
		}
		r, g, b := blendRGB(br, bg, bb, tr, tg, tb, alpha)
		setPix(x, y, r, g, b)
	}

	cadenceDiv := uint64(1)
	if prof == ProfileSparsam {
		cadenceDiv = 2
	}

	for i := range cs.Layers {
		l := &cs.Layers[i]
		if !l.Enabled || len(l.Pixels) == 0 {
			continue
		}
		if l.MaxY < minVisY || l.MinY > maxVisY {
			continue // entire layer scrolled off-screen
		}
		if prof == ProfileSparsam && l.Kind == PresetPalmBreeze {
			continue
		}
		ltick := int((t24 * l.Hz) / (24 * cadenceDiv))
		inten := l.Intensity

		switch l.Kind {
		case PresetHearthFire, PresetTorchBrazier, PresetCandleFlame:
			cx2 := l.MinX + l.MaxX
			bh := float64(l.BH)
			denom := max(1.0, float64(l.BW)*0.55)
			swayScale := 1.35
			nyScale := 1.08
			if l.Kind == PresetCandleFlame {
				swayScale = 0.55
			} else if l.Kind == PresetTorchBrazier {
				nyScale = 0.85
			}
			intenF := float64(inten) / 100.0
			for _, p16 := range l.Pixels {
				p := int(p16)
				y := p / SceneW
				if y < minVisY || y > maxVisY {
					continue
				}
				x := p - y*SceneW
				ny := float64(l.MaxY-y) / bh
				sway := float64(sin16[(ltick*2+y*3)&15]) / 127.0
				dx := float64(2*x-cx2)*0.5 + sway*swayScale
				if dx < 0 {
					dx = -dx
				}
				dx /= denom
				hval := float64(hash32(uint32(x*37+y*17+ltick*131))%100) / 100.0
				heat := ((1.0-ny*nyScale)*1.15 - dx*0.65 + (hval-0.45)*0.38) * intenF
				if heat > 0.14 {
					idx := max(0, min(len(firePal6)-1, int(heat*6.0)))
					c := firePal6[idx]
					setPix(x, y, c[0], c[1], c[2])
				} else if l.Kind != PresetCandleFlame && ny > 0.65 && hval > 0.94 {
					setPix(x, y, 255, 224, 118)
				}
			}

		case PresetWarmLamp:
			alpha := (warmLampWave[ltick%6] * inten) / 100
			if alpha <= 0 {
				continue
			}
			for _, p16 := range l.Pixels {
				p := int(p16)
				y := p / SceneW
				x := p - y*SceneW
				blendPix(x, y, 250, 168, 66, alpha)
			}

		case PresetNeonMarquee:
			span := max(8, l.BW+l.BH)
			pos1 := (ltick * 2) % span
			pos2 := (ltick*2 + span/2) % span
			horiz := l.BW >= l.BH
			for _, p16 := range l.Pixels {
				p := int(p16)
				y := p / SceneW
				if y < minVisY || y > maxVisY {
					continue
				}
				x := p - y*SceneW
				u := y - l.MinY
				if horiz {
					u = x - l.MinX
				}
				d1 := u - pos1
				if d1 < 0 {
					d1 = -d1
				}
				d2 := u - pos2
				if d2 < 0 {
					d2 = -d2
				}
				d := min(d1, d2)
				if d == 0 {
					setPix(x, y, 255, 236, 255)
				} else if d == 1 {
					setPix(x, y, 230, 156, 255)
				}
			}

		case PresetSparkleGlint:
			ph := ltick & 15
			if ph != 2 && ph != 3 && ph != 9 && ph != 10 {
				continue
			}
			bright := ph == 2 || ph == 9
			off := 0
			if ph >= 9 {
				off = 1
			}
			for idx, p16 := range l.Pixels {
				if ((idx+off)&1) == 0 || len(l.Pixels) <= 4 {
					p := int(p16)
					y := p / SceneW
					x := p - y*SceneW
					if bright {
						setPix(x, y, 255, 252, 240)
					} else {
						setPix(x, y, 232, 206, 255)
					}
				}
			}

		case PresetOceanC4:
			tf := (ltick >> 1) & 15
			tn := ltick & 15
			midY := l.MinY + (l.BH*45)/100
			for _, p16 := range l.Pixels {
				p := int(p16)
				y := p / SceneW
				if y&1 != 0 || y < minVisY || y > maxVisY {
					continue
				}
				x := p - y*SceneW
				if y <= midY {
					v := sin16[(x+16-tf+y*3)&15]*4 + sin16[(x*2+tf+y*5)&15]
					if v >= 416 {
						setPix(x, y, 108, 194, 222)
					}
				} else {
					v := sin16[(x+tn+y*5)&15]*4 + sin16[(x*2+16-tn+y*3)&15]
					if v >= 432 {
						setPix(x, y, 126, 220, 224)
					}
				}
			}

		case PresetPoolRipple:
			t := ltick & 15
			alpha := (115 * inten) / 100
			for _, p16 := range l.Pixels {
				p := int(p16)
				y := p / SceneW
				if y&1 != 0 || y < minVisY || y > maxVisY {
					continue
				}
				x := p - y*SceneW
				v := sin16[(x+t+y*4)&15]*3 + sin16[(x*2+16-t+y*2)&15]
				if v >= 390 {
					blendPix(x, y, 175, 244, 252, alpha)
				}
			}

		case PresetWindowSnow:
			count := max(3, min(8, (len(l.Pixels)+37)/75))
			span := max(8, l.BH)
			for f := range count {
				bx := l.MinX + ((f*5 + 2) % l.BW)
				age := (ltick + f*7) % span
				y := l.MinY + age
				x := bx
				if (age>>2)&1 != 0 {
					x++
				}
				if x >= 0 && x < SceneW && y >= 0 && y < SceneH && l.hasPix(y*SceneW+x) {
					if f&1 == 1 {
						setPix(x, y, 150, 176, 208)
					} else {
						setPix(x, y, 184, 206, 234)
					}
				}
			}

		case PresetRainGlass:
			count := max(4, min(12, (len(l.Pixels)+27)/55))
			span := max(6, l.BH)
			a0 := (130 * inten) / 100
			a1 := (75 * inten) / 100
			for r := range count {
				sx := l.MinX + ((r*7 + 1) % l.BW)
				age := (ltick*2 + r*5) % span
				for seg := range 2 {
					y := l.MinY + ((age + seg) % span)
					if l.hasPix(y*SceneW + sx) {
						a := a0
						if seg == 1 {
							a = a1
						}
						blendPix(sx, y, 172, 206, 244, a)
					}
				}
			}

		case PresetCupSteam:
			cx := (l.MinX + l.MaxX + 1) / 2
			for _, p16 := range l.Pixels {
				p := int(p16)
				y := p / SceneW
				if y < minVisY || y > maxVisY {
					continue
				}
				x := p - y*SceneW
				h := l.MaxY - y
				aBase := 34
				if h < 5 {
					aBase = 82
				} else if h < 10 {
					aBase = 58
				}
				if ((h - ltick) & 7) < 5 {
					s1 := sin16[(h+ltick)&15]
					x1 := cx - 1
					if s1 > 50 {
						x1++
					} else if s1 < -50 {
						x1--
					}
					if x == x1 {
						blendPix(x, y, 228, 224, 234, (aBase*inten)/100)
					}
				}
				if ((h - ltick + 4) & 7) < 4 {
					s2 := sin16[(h*2+ltick+5)&15]
					x2 := cx + 2
					if s2 > 60 {
						x2++
					} else if s2 < -60 {
						x2--
					}
					if x == x2 {
						blendPix(x, y, 224, 220, 230, (aBase*75*inten)/10000)
					}
				}
			}

		case PresetPalmBreeze:
			ph := ltick % 36
			if ph < 6 || ph >= 16 {
				continue
			}
			for _, p16 := range l.Pixels {
				p := int(p16)
				y := p / SceneW
				if y < minVisY || y > maxVisY {
					continue
				}
				x := p - y*SceneW
				if x > 0 && l.hasPix(p-1) {
					if r, g, b, ok := base.PixelRGB(x-1, y); ok {
						setPix(x, y, r, g, b)
					}
				}
			}

		case PresetWindowParallax:
			for _, p16 := range l.Pixels {
				p := int(p16)
				y := p / SceneW
				if y < minVisY || y > maxVisY {
					continue
				}
				x := p - y*SceneW
				sx := l.MinX + ((x - l.MinX + ltick) % l.BW)
				if l.hasPix(y*SceneW + sx) {
					if r, g, b, ok := base.PixelRGB(sx, y); ok {
						setPix(x, y, r, g, b)
					}
				}
			}
		}
	}
}
