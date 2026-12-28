// Package checkinart decodes the compact embedded Check-in concierge portraits
// (56, 60, 68, 80) into read-only half-block cells and sparse animation deltas.
// All decoded frames are immutable and safe for concurrent use across sessions.
package checkinart

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	"midnight-royale/internal/cell"
)

const (
	magicHeader = "MRCI"
	packVersion = 1
)

// CellPatch is one changed half-block cell at (X, Y) in portrait cell coords
// (X in 0..Side-1, Y in 0..Side/2-1).
type CellPatch struct {
	X, Y uint8
	Cell cell.Cell
}

// Sprite holds the immutable neutral half-block base image and sparse per-frame
// deltas for frames 1..8 (step 0 = BaseCells, step 1..8 = BaseCells + Deltas[step-1]).
type Sprite struct {
	Side      int
	Rows      int
	BaseCells []cell.Cell
	Deltas    [][]CellPatch
}

// Pack indexes the decoded immutable concierge sprites by pixel side length.
type Pack struct {
	sprites map[int]*Sprite
}

var (
	defaultOnce sync.Once
	defaultPack *Pack
	defaultErr  error
)

// Open parses a checkin.pack binary payload into read-only immutable Sprites.
func Open(raw []byte) (*Pack, error) {
	if len(raw) < 6 || string(raw[:4]) != magicHeader {
		return nil, errors.New("checkinart: invalid header")
	}
	if raw[4] != packVersion {
		return nil, fmt.Errorf("checkinart: unsupported version %d", raw[4])
	}
	count := int(raw[5])
	if count <= 0 || count > 16 {
		return nil, fmt.Errorf("checkinart: invalid sprite count %d", count)
	}
	zr, err := zlib.NewReader(bytes.NewReader(raw[6:]))
	if err != nil {
		return nil, fmt.Errorf("checkinart: zlib open: %w", err)
	}
	defer zr.Close()
	body, err := io.ReadAll(io.LimitReader(zr, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("checkinart: zlib read: %w", err)
	}

	sprites := make(map[int]*Sprite, count)
	off := 0
	for range count {
		if off+3 > len(body) {
			return nil, errors.New("checkinart: truncated sprite header")
		}
		side := int(binary.LittleEndian.Uint16(body[off : off+2]))
		patchCount := int(body[off+2])
		off += 3
		if side <= 0 || side%2 != 0 || side > 256 || patchCount < 0 || patchCount > 32 {
			return nil, fmt.Errorf("checkinart: invalid sprite metadata side=%d patches=%d", side, patchCount)
		}
		rgbLen := side * side * 3
		if off+rgbLen > len(body) {
			return nil, errors.New("checkinart: truncated base RGB")
		}
		baseRGB := body[off : off+rgbLen]
		off += rgbLen

		rows := side / 2
		baseCells := make([]cell.Cell, side*rows)
		line := side * 3
		for cy := range rows {
			top := baseRGB[(2*cy)*line:]
			bot := baseRGB[(2*cy+1)*line:]
			rowOff := cy * side
			for cx := range side {
				i := cx * 3
				baseCells[rowOff+cx] = cell.Cell{
					Rune: '▀',
					FG:   cell.RGB(top[i], top[i+1], top[i+2]),
					BG:   cell.RGB(bot[i], bot[i+1], bot[i+2]),
				}
			}
		}

		deltas := make([][]CellPatch, patchCount)
		frameRGB := make([]byte, rgbLen)
		for p := range patchCount {
			if off+2 > len(body) {
				return nil, errors.New("checkinart: truncated patch count")
			}
			changes := int(binary.LittleEndian.Uint16(body[off : off+2]))
			off += 2
			if off+changes*5 > len(body) {
				return nil, errors.New("checkinart: truncated patch entries")
			}
			copy(frameRGB, baseRGB)
			touched := make(map[int]struct{}, changes)
			for range changes {
				idx := int(binary.LittleEndian.Uint16(body[off : off+2]))
				r, g, b := body[off+2], body[off+3], body[off+4]
				off += 5
				if idx >= side*side {
					return nil, fmt.Errorf("checkinart: pixel index %d out of range", idx)
				}
				pxOff := idx * 3
				frameRGB[pxOff] = r
				frameRGB[pxOff+1] = g
				frameRGB[pxOff+2] = b
				cx := idx % side
				cy := (idx / side) >> 1
				touched[cy*side+cx] = struct{}{}
			}
			cellPatches := make([]CellPatch, 0, len(touched))
			for cy := range rows {
				for cx := range side {
					ci := cy*side + cx
					if _, ok := touched[ci]; !ok {
						continue
					}
					topOff := (2*cy)*line + cx*3
					botOff := (2*cy+1)*line + cx*3
					cl := cell.Cell{
						Rune: '▀',
						FG:   cell.RGB(frameRGB[topOff], frameRGB[topOff+1], frameRGB[topOff+2]),
						BG:   cell.RGB(frameRGB[botOff], frameRGB[botOff+1], frameRGB[botOff+2]),
					}
					if cl != baseCells[ci] {
						cellPatches = append(cellPatches, CellPatch{
							X:    uint8(cx),
							Y:    uint8(cy),
							Cell: cl,
						})
					}
				}
			}
			deltas[p] = cellPatches
		}
		sprites[side] = &Sprite{
			Side:      side,
			Rows:      rows,
			BaseCells: baseCells,
			Deltas:    deltas,
		}
	}
	if off != len(body) {
		return nil, errors.New("checkinart: trailing bytes in pack")
	}
	return &Pack{sprites: sprites}, nil
}

// LoadEmbedded lazily decodes raw once and returns the shared read-only Pack.
func LoadEmbedded(raw []byte) (*Pack, error) {
	defaultOnce.Do(func() {
		defaultPack, defaultErr = Open(raw)
	})
	return defaultPack, defaultErr
}

// Sprite returns the immutable sprite for the given side length (56, 60, 68, 80).
func (p *Pack) Sprite(side int) *Sprite {
	if p == nil {
		return nil
	}
	return p.sprites[side]
}

// Draw copies the sprite at animation step (0=neutral, 1..8=wink frames) into
// dst cells at top-left (dstX, dstY). It never mutates the Sprite.
func (s *Sprite) Draw(dst []cell.Cell, dstW, dstH, dstX, dstY, step int) {
	if s == nil || dstW <= 0 || dstH <= 0 {
		return
	}
	for cy := range s.Rows {
		yy := dstY + cy
		if yy < 0 || yy >= dstH {
			continue
		}
		srcRow := s.BaseCells[cy*s.Side : (cy+1)*s.Side]
		dstRow := dst[yy*dstW:]
		for cx := range s.Side {
			xx := dstX + cx
			if xx >= 0 && xx < dstW {
				dstRow[xx] = srcRow[cx]
			}
		}
	}
	if step > 0 && len(s.Deltas) > 0 {
		idx := min(step-1, len(s.Deltas)-1)
		for _, p := range s.Deltas[idx] {
			xx := dstX + int(p.X)
			yy := dstY + int(p.Y)
			if xx >= 0 && xx < dstW && yy >= 0 && yy < dstH {
				dst[yy*dstW+xx] = p.Cell
			}
		}
	}
}

// DrawScaled renders the sprite area-downsampled to an even square pixel size
// outSide (outSide columns by outSide/2 terminal rows) at (dstX, dstY). It
// never mutates the Sprite.
func (s *Sprite) DrawScaled(dst []cell.Cell, dstW, dstH, dstX, dstY, outSide, step int) {
	if s == nil || dstW <= 0 || dstH <= 0 || outSide < 2 {
		return
	}
	if outSide%2 != 0 {
		outSide--
	}
	if outSide == s.Side {
		s.Draw(dst, dstW, dstH, dstX, dstY, step)
		return
	}
	// Reconstruct the immutable source half-block cell slice with optional wink delta.
	srcCells := s.BaseCells
	if step > 0 && len(s.Deltas) > 0 {
		patched := make([]cell.Cell, len(s.BaseCells))
		copy(patched, s.BaseCells)
		idx := min(step-1, len(s.Deltas)-1)
		for _, p := range s.Deltas[idx] {
			ci := int(p.Y)*s.Side + int(p.X)
			if ci >= 0 && ci < len(patched) {
				patched[ci] = p.Cell
			}
		}
		srcCells = patched
	}

	srcSide := s.Side
	samplePixel := func(dx, dy int) cell.Color {
		sx0 := (dx * srcSide) / outSide
		sx1 := ((dx + 1) * srcSide) / outSide
		if sx1 <= sx0 {
			sx1 = min(srcSide, sx0+1)
		}
		sy0 := (dy * srcSide) / outSide
		sy1 := ((dy + 1) * srcSide) / outSide
		if sy1 <= sy0 {
			sy1 = min(srcSide, sy0+1)
		}
		var sr, sg, sb, count int
		for sy := sy0; sy < sy1; sy++ {
			rowOff := (sy >> 1) * srcSide
			bot := sy&1 == 1
			for sx := sx0; sx < sx1; sx++ {
				cl := srcCells[rowOff+sx]
				col := cl.FG
				if bot {
					col = cl.BG
				}
				sr += int((col >> 16) & 0xff)
				sg += int((col >> 8) & 0xff)
				sb += int(col & 0xff)
				count++
			}
		}
		if count == 0 {
			return 0
		}
		return cell.RGB(byte(sr/count), byte(sg/count), byte(sb/count))
	}

	outRows := outSide / 2
	for cy := range outRows {
		yy := dstY + cy
		if yy < 0 || yy >= dstH {
			continue
		}
		rowOff := yy * dstW
		for cx := range outSide {
			xx := dstX + cx
			if xx < 0 || xx >= dstW {
				continue
			}
			dst[rowOff+xx] = cell.Cell{
				Rune: '▀',
				FG:   samplePixel(cx, 2*cy),
				BG:   samplePixel(cx, 2*cy+1),
			}
		}
	}
}

func existingHalfPixels(cl cell.Cell) (top, bot cell.Color) {
	switch cl.Rune {
	case '▀':
		return cl.FG, cl.BG
	case '▄':
		return cl.BG, cl.FG
	case '█':
		return cl.FG, cl.FG
	default:
		return cl.BG, cl.BG
	}
}

// DrawScaledTransparent renders the sprite scaled to outSide x (outSide/2)
// cells with its solid outer backdrop flood-filled away from the 4 edges so
// the underlying canvas (such as an Amiga Bayer wallpaper) shows seamlessly
// behind the character silhouette with zero rectangular seam or dark halo.
func (s *Sprite) DrawScaledTransparent(dst []cell.Cell, dstW, dstH, dstX, dstY, outSide, step int) {
	if s == nil || dstW <= 0 || dstH <= 0 || outSide < 2 {
		return
	}
	if outSide%2 != 0 {
		outSide--
	}

	srcCells := s.BaseCells
	if step > 0 && len(s.Deltas) > 0 {
		patched := make([]cell.Cell, len(s.BaseCells))
		copy(patched, s.BaseCells)
		idx := min(step-1, len(s.Deltas)-1)
		for _, p := range s.Deltas[idx] {
			ci := int(p.Y)*s.Side + int(p.X)
			if ci >= 0 && ci < len(patched) {
				patched[ci] = p.Cell
			}
		}
		srcCells = patched
	}

	srcSide := s.Side
	pxColor := func(x, y int) cell.Color {
		cl := srcCells[(y>>1)*srcSide+x]
		if y&1 == 1 {
			return cl.BG
		}
		return cl.FG
	}
	bgRef := pxColor(0, 0)
	refR, refG, refB := int((bgRef>>16)&0xff), int((bgRef>>8)&0xff), int(bgRef&0xff)
	isNearBG := func(c cell.Color) bool {
		dr := int((c>>16)&0xff) - refR
		if dr < 0 {
			dr = -dr
		}
		dg := int((c>>8)&0xff) - refG
		if dg < 0 {
			dg = -dg
		}
		db := int(c&0xff) - refB
		if db < 0 {
			db = -db
		}
		return dr+dg+db <= 12
	}

	// 4-connected flood-fill from all four outer borders so interior dark hair
	// and uniform pixels stay 100% opaque.
	isBG := make([]bool, srcSide*srcSide)
	queue := make([]int, 0, srcSide*4)
	push := func(x, y int) {
		i := y*srcSide + x
		if !isBG[i] && isNearBG(pxColor(x, y)) {
			isBG[i] = true
			queue = append(queue, i)
		}
	}
	for x := range srcSide {
		push(x, 0)
		push(x, srcSide-1)
	}
	for y := range srcSide {
		push(0, y)
		push(srcSide-1, y)
	}
	for head := 0; head < len(queue); head++ {
		idx := queue[head]
		x, y := idx%srcSide, idx/srcSide
		if x > 0 {
			push(x-1, y)
		}
		if x+1 < srcSide {
			push(x+1, y)
		}
		if y > 0 {
			push(x, y-1)
		}
		if y+1 < srcSide {
			push(x, y+1)
		}
	}

	samplePixel := func(dx, dy int) (cell.Color, bool) {
		sx0 := (dx * srcSide) / outSide
		sx1 := ((dx + 1) * srcSide) / outSide
		if sx1 <= sx0 {
			sx1 = min(srcSide, sx0+1)
		}
		sy0 := (dy * srcSide) / outSide
		sy1 := ((dy + 1) * srcSide) / outSide
		if sy1 <= sy0 {
			sy1 = min(srcSide, sy0+1)
		}
		var sr, sg, sb, opaque, total int
		for sy := sy0; sy < sy1; sy++ {
			for sx := sx0; sx < sx1; sx++ {
				total++
				if isBG[sy*srcSide+sx] {
					continue
				}
				col := pxColor(sx, sy)
				sr += int((col >> 16) & 0xff)
				sg += int((col >> 8) & 0xff)
				sb += int(col & 0xff)
				opaque++
			}
		}
		if opaque == 0 || opaque*2 < total {
			return 0, false
		}
		return cell.RGB(byte(sr/opaque), byte(sg/opaque), byte(sb/opaque)), true
	}

	outRows := outSide / 2
	for cy := range outRows {
		yy := dstY + cy
		if yy < 0 || yy >= dstH {
			continue
		}
		rowOff := yy * dstW
		for cx := range outSide {
			xx := dstX + cx
			if xx < 0 || xx >= dstW {
				continue
			}
			topC, topOk := samplePixel(cx, 2*cy)
			botC, botOk := samplePixel(cx, 2*cy+1)
			if !topOk && !botOk {
				continue
			}
			bgTop, bgBot := existingHalfPixels(dst[rowOff+xx])
			if !topOk {
				topC = bgTop
			}
			if !botOk {
				botC = bgBot
			}
			dst[rowOff+xx] = cell.Cell{
				Rune: '▀',
				FG:   topC,
				BG:   botC,
			}
		}
	}
}
