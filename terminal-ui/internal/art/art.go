// Package art holds the game's artwork: half-block pictures that are stored as
// compressed pixels and unpacked the first time they are drawn.
package art

import (
	"fmt"
	"strings"
	"sync"

	"midnight-royale/internal/cell"
)

// Art is one picture, Width x Height terminal cells. It is safe for concurrent
// use, so every session of a server can share the same pictures.
type Art struct {
	Width, Height int

	once   sync.Once
	unpack func() ([]byte, error) // RGB, two pixel rows per cell row
	pixels []byte
	cells  []cell.Cell // for pictures that are more than half blocks
	err    error
}

// Load unpacks the picture unless that has already happened.
func (a *Art) Load() error {
	a.once.Do(func() {
		if a.unpack == nil {
			return
		}
		a.pixels, a.err = a.unpack()
		if a.err != nil {
			a.pixels = make([]byte, a.Width*a.Height*6)
		}
		a.unpack = nil
	})
	return a.err
}

// Row writes the cells of row y to dst, as many as fit.
func (a *Art) Row(dst []cell.Cell, y int) {
	a.Load()
	dst = dst[:min(len(dst), a.Width)]
	if a.cells != nil {
		copy(dst, a.cells[y*a.Width:])
		return
	}
	line := a.Width * 3
	top := a.pixels[2*y*line:][:line]
	bottom := a.pixels[(2*y+1)*line:][:line]
	for x := range dst {
		i := x * 3
		dst[x] = cell.Cell{
			Rune: '▀',
			FG:   cell.RGB(top[i], top[i+1], top[i+2]),
			BG:   cell.RGB(bottom[i], bottom[i+1], bottom[i+2]),
		}
	}
}

// At returns one cell.
func (a *Art) At(x, y int) cell.Cell {
	row := make([]cell.Cell, x+1)
	a.Row(row, y)
	return row[x]
}

// PixelRGB returns the unpacked 24-bit RGB colour of pixel (x, y) on the
// Width x (2*Height) pixel grid. Concurrent read-only safe after Load().
func (a *Art) PixelRGB(x, y int) (r, g, b byte, ok bool) {
	a.Load()
	if a.pixels == nil || x < 0 || x >= a.Width || y < 0 || y >= a.Height*2 {
		return 0, 0, 0, false
	}
	o := (y*a.Width + x) * 3
	return a.pixels[o], a.pixels[o+1], a.pixels[o+2], true
}

// Parse reads a picture from text with SGR colours, one line per row; every row
// sets its own colours. Lines at
// the end that contain only styling are ignored.
func Parse(raw string) (*Art, error) {
	a := &Art{}
	for line := range strings.Lines(raw) {
		n := len(a.cells)
		var err error
		if a.cells, err = cell.Append(a.cells, strings.TrimSuffix(line, "\n")); err != nil {
			return nil, fmt.Errorf("art row %d: %w", a.Height+1, err)
		}
		w := len(a.cells) - n
		if a.Height == 0 {
			a.Width = w
		} else if w == 0 {
			break
		}
		if w != a.Width {
			return nil, fmt.Errorf("ragged art row %d: %d != %d", a.Height+1, w, a.Width)
		}
		a.Height++
	}
	if a.Width == 0 {
		return nil, fmt.Errorf("empty artwork")
	}
	return a, nil
}
