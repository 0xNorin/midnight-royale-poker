// Package sfw defines the embedded Safe-For-Work artwork policy and half-block
// pixel masking applied at render time without mutating shared artwork packs.
package sfw

import (
	"fmt"

	"midnight-royale/internal/cell"
)

const (
	// SceneSampleWidth and SceneSampleHeight are the canonical RGB sample
	// dimensions of every 96x72 half-block character scene.
	SceneSampleWidth  = 96
	SceneSampleHeight = 144
)

// Mode selects how gameplay and gallery character scenes are displayed for the
// current session. The zero value is ModeSFW so uninitialized callers fail
// closed to SFW.
type Mode uint8

const (
	ModeSFW  Mode = 0
	ModeNSFW Mode = 1
)

func (m Mode) String() string {
	switch m {
	case ModeSFW:
		return "SFW"
	case ModeNSFW:
		return "NSFW"
	default:
		return fmt.Sprintf("mode(%d)", m)
	}
}

// SceneStatus records the explicit SFW review state of one character scene for
// a pinned art.pack SHA-256. The zero value is StatusUnreviewed so any unknown
// or unlisted scene fails closed.
type SceneStatus uint8

const (
	StatusUnreviewed    SceneStatus = 0
	StatusReviewedClear SceneStatus = 1
	StatusMasked        SceneStatus = 2
)

func (s SceneStatus) String() string {
	switch s {
	case StatusUnreviewed:
		return "unreviewed"
	case StatusReviewedClear:
		return "reviewed-without-mask"
	case StatusMasked:
		return "masked"
	default:
		return fmt.Sprintf("status(%d)", s)
	}
}

// Rect is an opaque black half-open rectangle [X, X+W) x [Y, Y+H) in 96x144
// top-left zero-based RGB sample coordinates.
type Rect struct {
	X, Y, W, H uint8
}

// Valid reports whether r is a non-empty rectangle inside 96x144 samples.
func (r Rect) Valid() bool {
	if r.W == 0 || r.H == 0 {
		return false
	}
	return int(r.X)+int(r.W) <= SceneSampleWidth && int(r.Y)+int(r.H) <= SceneSampleHeight
}

// Contains reports whether sample coordinate (x, y) lies inside r.
func (r Rect) Contains(x, y int) bool {
	return x >= int(r.X) && x < int(r.X)+int(r.W) && y >= int(r.Y) && y < int(r.Y)+int(r.H)
}

// SceneEntry pairs a scene's explicit review status with any verified mask
// rectangles.
type SceneEntry struct {
	Status SceneStatus
	Rects  []Rect
}

// DecisionKind tells the renderer how to display a scene in the active mode.
type DecisionKind uint8

const (
	// DecisionOpaqueCover renders a completely opaque safe cover with zero
	// pixels read from the underlying scene artwork.
	DecisionOpaqueCover DecisionKind = iota
	// DecisionRenderClear renders DisplayStage unmodified.
	DecisionRenderClear
	// DecisionRenderMasked renders DisplayStage, applies any active portrait
	// animation overlay, and then paints Rects with explicit RGB(0,0,0).
	DecisionRenderMasked
	// DecisionFallbackStage renders an approved earlier clothed stage
	// (DisplayStage < requested stage) instead of an unreviewed or invalid scene.
	DecisionFallbackStage
)

// Decision is the read-only rendering directive returned by Policy.Resolve.
type Decision struct {
	Kind         DecisionKind
	DisplayStage int
	Rects        []Rect
	Status       SceneStatus
	Reason       string
}

// Policy binds explicit per-scene SFW statuses and masks to a specific
// art.pack SHA-256 hash. It is read-only after construction and safe for
// concurrent use across sessions.
type Policy struct {
	ArtPackSHA256 string
	Scenes        map[string]SceneEntry
}

// SceneKey formats the canonical lowercase scene identifier (e.g. "amy04").
func SceneKey(charID string, stage int) string {
	return fmt.Sprintf("%s%02d", charID, stage)
}

// Resolve computes how (charID, stage) must be rendered for the given art.pack
// SHA-256 and artwork mode. In ModeSFW it fails closed on any pack-hash
// mismatch, unknown scene, unreviewed scene, or malformed mask entry.
func (p *Policy) Resolve(packSHA256, charID string, stage int, mode Mode) Decision {
	if mode == ModeNSFW {
		return Decision{
			Kind:         DecisionRenderClear,
			DisplayStage: stage,
		}
	}
	if p == nil || p.ArtPackSHA256 == "" || packSHA256 == "" || packSHA256 != p.ArtPackSHA256 {
		return Decision{
			Kind:   DecisionOpaqueCover,
			Status: StatusUnreviewed,
			Reason: "unverified-art-pack",
		}
	}
	if charID == "" || stage < 1 || stage > 5 {
		return Decision{
			Kind:   DecisionOpaqueCover,
			Status: StatusUnreviewed,
			Reason: "invalid-scene",
		}
	}
	entry, ok := p.Scenes[SceneKey(charID, stage)]
	if !ok {
		return p.fallbackFor(charID, stage, StatusUnreviewed, "unknown-scene")
	}
	switch entry.Status {
	case StatusReviewedClear:
		return Decision{
			Kind:         DecisionRenderClear,
			DisplayStage: stage,
			Status:       StatusReviewedClear,
		}
	case StatusMasked:
		if !rectsValid(entry.Rects) {
			return p.fallbackFor(charID, stage, StatusMasked, "invalid-mask")
		}
		return Decision{
			Kind:         DecisionRenderMasked,
			DisplayStage: stage,
			Rects:        entry.Rects,
			Status:       StatusMasked,
		}
	default:
		return p.fallbackFor(charID, stage, StatusUnreviewed, "unreviewed-scene")
	}
}

func (p *Policy) fallbackFor(charID string, stage int, status SceneStatus, reason string) Decision {
	for fb := stage - 1; fb >= 1; fb-- {
		if e, ok := p.Scenes[SceneKey(charID, fb)]; ok && e.Status == StatusReviewedClear {
			return Decision{
				Kind:         DecisionFallbackStage,
				DisplayStage: fb,
				Status:       status,
				Reason:       reason,
			}
		}
	}
	return Decision{
		Kind:   DecisionOpaqueCover,
		Status: status,
		Reason: reason,
	}
}

func rectsValid(rects []Rect) bool {
	if len(rects) == 0 {
		return false
	}
	for _, r := range rects {
		if !r.Valid() {
			return false
		}
	}
	return true
}

// OpaqueBlack is explicit 24-bit RGB(0,0,0) (with the color-set flag), never
// the terminal default color, so masked half-blocks stay black on every
// terminal background and palette profile.
var OpaqueBlack = cell.RGB(0, 0, 0)

// ApplyRects overlays rects with explicit OpaqueBlack onto a composed canvas's
// half-block cells. Call this AFTER both base art drawing and any portrait
// animation patch application so no overlay can paint past a mask on any frame.
func ApplyRects(cells []cell.Cell, canvasW, canvasH, artX, artY, artH, scroll int, rects []Rect) {
	if len(rects) == 0 || canvasW <= 0 || canvasH <= 0 || artH <= 0 {
		return
	}
	for _, r := range rects {
		if !r.Valid() {
			continue
		}
		x0 := int(r.X)
		x1 := x0 + int(r.W)
		y0 := int(r.Y)
		y1 := y0 + int(r.H)
		for sy := y0; sy < y1; sy++ {
			cellY := sy >> 1
			screenRow := cellY - scroll
			if screenRow < 0 || screenRow >= artH {
				continue
			}
			cy := artY + screenRow
			if cy < 0 || cy >= canvasH {
				continue
			}
			rowOff := cy * canvasW
			isTop := (sy & 1) == 0
			for sx := x0; sx < x1; sx++ {
				cx := artX + sx
				if cx < 0 || cx >= canvasW {
					continue
				}
				cl := &cells[rowOff+cx]
				cl.Rune = '▀'
				if isTop {
					cl.FG = OpaqueBlack
				} else {
					cl.BG = OpaqueBlack
				}
			}
		}
	}
}
