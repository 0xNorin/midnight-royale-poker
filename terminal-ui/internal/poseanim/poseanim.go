// Package poseanim stores and decodes Midnight Royale's sparse portrait
// animation overlays (head pose transitions, ambient light glints, and final
// victory blinks).
//
// A Pack is read-only and safe for concurrent use across sessions: Open reads
// only the manifest timing parameters and scene index, while each Scene lazily
// decodes its immutable frame patches once on first use.
package poseanim

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"

	"midnight-royale/internal/art"
	"midnight-royale/internal/cell"
)

const (
	// TileWidth and TileHeight are the overlay dimensions in sample coordinates
	// (x=0..95, y=0..71), covering the top 96x36 terminal cells of a 96x72
	// portrait illustration.
	TileWidth  = 96
	TileHeight = 72

	// PortraitFrames is the total tile count for stages 01-04 (6 columns x 4 rows).
	// Rows 0-2 (frames 0-17) are pose transitions A->B, B->C, C->A.
	// Row 3 (frames 18-23) is the pre-rendered ambient light clip.
	PortraitFrames = 24

	// FinalFrames is the total tile count for stage 05 (4 columns x 1 row).
	FinalFrames = 4

	// PortraitPoseEndA, PortraitPoseEndB, PortraitPoseEndC are the held final
	// frame indices for transitions A->B (5), B->C (11), and C->A (17, transparent).
	PortraitHeldB = 5
	PortraitHeldC = 11
)

// Mode identifies whether a scene animates as a portrait (stages 01-04) or a
// final victory illustration (stage 05, blink only).
type Mode uint8

const (
	ModePortrait Mode = 1
	ModeFinal    Mode = 2
)

func (m Mode) String() string {
	switch m {
	case ModePortrait:
		return "portrait"
	case ModeFinal:
		return "final"
	default:
		return fmt.Sprintf("mode(%d)", m)
	}
}

// PortraitFormat holds the manifest timing and layout parameters for stages 01-04.
type PortraitFormat struct {
	Columns, Rows              int
	Poses                      [3][6]int
	Light                      [6]int
	PoseStepMs                 int
	LightStepMs                int
	PauseMinMs, PauseMaxMs     int
	LightProbability           float64
	MaxConsecutive             int
	OptionalGiggleOnTransition int
}

// FinalFormat holds the manifest timing and layout parameters for stage 05.
type FinalFormat struct {
	Columns, Rows                          int
	Blink                                  [4]int
	BlinkStepMs                            int
	StartIntervalMinMs, StartIntervalMaxMs int
}

// CollectionFormat groups the portrait and final formats from one collection's
// pack/manifest.json.
type CollectionFormat struct {
	Portrait PortraitFormat
	Final    FinalFormat
}

// Sample is one opaque RGB sample override in image sample coordinates
// (X in 0..95, Y in 0..71). Even Y updates a half-block cell's FG; odd Y
// updates its BG.
type Sample struct {
	X, Y  uint8
	Color cell.Color
}

// CellCoord is one terminal cell coordinate (X in 0..95, Y in 0..35) relative
// to the top-left of the portrait illustration.
type CellCoord struct {
	X, Y uint8
}

// Patch holds the immutable sparse sample overrides for a single animation frame.
// Transparent frames (17, 23, and final frame 3) have len(Samples) == 0.
type Patch struct {
	Samples []Sample
}

// DecodedScene holds all decoded immutable patches for one scene plus the union
// of terminal cells touched by each effect kind for exact viewport visibility
// checks.
type DecodedScene struct {
	Frames     []Patch
	PoseCells  []CellCoord
	LightCells []CellCoord
	BlinkCells []CellCoord
}

// Frame returns the patch for tile index i, or an empty Patch if out of range.
func (d *DecodedScene) Frame(i int) Patch {
	if d == nil || i < 0 || i >= len(d.Frames) {
		return Patch{}
	}
	return d.Frames[i]
}

// Scene represents one indexed animation sheet inside a Pack. Its payload is
// decoded at most once and shared read-only across all sessions.
type Scene struct {
	Key        string
	Collection string
	Mode       Mode
	Ambient    string
	BaseRGB    [sha256.Size]byte
	Format     CollectionFormat

	once    sync.Once
	unpack  func(base *art.Art) (*DecodedScene, error)
	decoded *DecodedScene
	err     error
}

// Decode lazily verifies the scene's base RGB hash and decodes its immutable
// sparse patches. Safe for concurrent calls from multiple sessions.
func (s *Scene) Decode(base *art.Art) (*DecodedScene, error) {
	if s == nil {
		return nil, errors.New("poseanim: nil scene")
	}
	s.once.Do(func() {
		if s.unpack == nil {
			s.err = errors.New("poseanim: missing unpacker")
			return
		}
		s.decoded, s.err = s.unpack(base)
		s.unpack = nil
	})
	return s.decoded, s.err
}

// Pack is an indexed collection of animation sheets opened from poses.pack.
type Pack struct {
	Collections map[string]CollectionFormat
	Scenes      map[string]*Scene
}

// Scene looks up key and checks that its collection and mode match. Missing or
// mismatched entries return nil so callers fall back to the static still.
func (p *Pack) Scene(key, collection string, mode Mode) *Scene {
	if p == nil {
		return nil
	}
	s := p.Scenes[key]
	if s == nil || s.Collection != collection || s.Mode != mode {
		return nil
	}
	return s
}

// BaseRGB extracts the canonical 96x144 row-major RGB sample buffer (3 bytes
// per pixel, no padding) from an unpacked scene *art.Art.
func BaseRGB(a *art.Art) ([]byte, error) {
	if a == nil {
		return nil, errors.New("poseanim: nil base art")
	}
	if a.Width != TileWidth || a.Height != TileHeight {
		return nil, fmt.Errorf("poseanim: unexpected base art size %dx%d", a.Width, a.Height)
	}
	if err := a.Load(); err != nil {
		return nil, fmt.Errorf("poseanim: load base art: %w", err)
	}
	out := make([]byte, TileWidth*TileHeight*2*3)
	row := make([]cell.Cell, TileWidth)
	for y := range TileHeight {
		a.Row(row, y)
		topOff := (2 * y) * TileWidth * 3
		botOff := (2*y + 1) * TileWidth * 3
		for x, c := range row {
			i := x * 3
			out[topOff+i] = byte(c.FG >> 16)
			out[topOff+i+1] = byte(c.FG >> 8)
			out[topOff+i+2] = byte(c.FG)
			out[botOff+i] = byte(c.BG >> 16)
			out[botOff+i+1] = byte(c.BG >> 8)
			out[botOff+i+2] = byte(c.BG)
		}
	}
	return out, nil
}
