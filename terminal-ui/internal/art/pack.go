package art

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
)

// A pack is one file with every picture:
//
//	"MRA1", number of pictures (uint16)
//	per picture: name length and name, kind, width, height (bytes),
//	             data length, CRC-32 of the unpacked data (uint32)
//	the data of all pictures, in the same order
//
// Opening a pack only reads the index; Load does the rest per picture.
const magic = "MRA1"

const (
	kindPixels = 0 // codec.go
	kindText   = 1 // deflated text with SGR colours
)

// Open indexes a pack. The pictures keep referring to data.
func Open(data []byte) (map[string]*Art, error) {
	bad := func(what string) (map[string]*Art, error) { return nil, fmt.Errorf("art pack: %s", what) }
	if len(data) < 6 || string(data[:4]) != magic {
		return bad("not an art pack")
	}
	type entry struct {
		name       string
		kind       byte
		w, h       int
		size, want uint32
	}
	count := int(binary.LittleEndian.Uint16(data[4:]))
	if count > (len(data)-6)/12 {
		return bad("truncated index")
	}
	entries := make([]entry, count)
	rest := data[6:]
	for i := range entries {
		if len(rest) < 1 || len(rest) < 12+int(rest[0]) {
			return bad("truncated index")
		}
		n := int(rest[0])
		e := &entries[i]
		e.name, rest = string(rest[1:1+n]), rest[1+n:]
		e.kind, e.w, e.h = rest[0], int(rest[1]), int(rest[2])
		e.size, e.want = binary.LittleEndian.Uint32(rest[3:]), binary.LittleEndian.Uint32(rest[7:])
		rest = rest[11:]
	}
	all := make(map[string]*Art, len(entries))
	for _, e := range entries {
		if e.w == 0 || e.h == 0 {
			return bad("empty picture")
		}
		if _, ok := all[e.name]; ok {
			return bad("duplicate picture name")
		}
		if uint64(e.size) > uint64(len(rest)) {
			return bad("truncated data")
		}
		var packed []byte
		packed, rest = rest[:e.size:e.size], rest[e.size:]
		switch e.kind {
		case kindPixels:
			all[e.name] = &Art{Width: e.w, Height: e.h, unpack: func() ([]byte, error) {
				px, err := decodePixels(packed, e.w, 2*e.h)
				if err == nil && crc32.ChecksumIEEE(px) != e.want {
					err = errCorrupt
				}
				if err != nil {
					return nil, fmt.Errorf("%s: %w", e.name, err)
				}
				return px, nil
			}}
		case kindText:
			text, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(packed)), 1<<20))
			if err != nil || crc32.ChecksumIEEE(text) != e.want {
				return bad(e.name + " is corrupt")
			}
			a, err := Parse(string(text))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", e.name, err)
			}
			if a.Width != e.w || a.Height != e.h {
				return bad(e.name + " has the wrong size")
			}
			all[e.name] = a
		default:
			return bad("unknown picture kind")
		}
	}
	if len(rest) != 0 {
		return bad("unindexed data")
	}
	return all, nil
}

// Packer builds a pack.
type Packer struct {
	count       int
	index, data []byte
}

func (p *Packer) add(name string, kind byte, w, h int, sum uint32, packed []byte) error {
	if len(name) > 255 || w > 255 || h > 255 {
		return fmt.Errorf("%s does not fit the pack format", name)
	}
	p.count++
	p.index = append(p.index, byte(len(name)))
	p.index = append(p.index, name...)
	p.index = append(p.index, kind, byte(w), byte(h))
	p.index = binary.LittleEndian.AppendUint32(p.index, uint32(len(packed)))
	p.index = binary.LittleEndian.AppendUint32(p.index, sum)
	p.data = append(p.data, packed...)
	return nil
}

// Packed is a picture that is ready to be added to a pack.
type Packed struct {
	w, h int
	sum  uint32
	data []byte
}

// Pack compresses a picture that consists of upper half blocks only, and proves
// that unpacking gives back exactly the same cells.
func Pack(a *Art) (*Packed, error) {
	px := make([]byte, 6*a.Width*a.Height)
	for i, c := range a.cells {
		if c.Rune != '▀' || c.FG == 0 || c.BG == 0 || c.Attr != 0 {
			return nil, fmt.Errorf("cell %d,%d is not a two-colour half block", i%a.Width, i/a.Width)
		}
		top := (2*(i/a.Width)*a.Width + i%a.Width) * 3
		bottom := top + 3*a.Width
		px[top], px[top+1], px[top+2] = byte(c.FG>>16), byte(c.FG>>8), byte(c.FG)
		px[bottom], px[bottom+1], px[bottom+2] = byte(c.BG>>16), byte(c.BG>>8), byte(c.BG)
	}
	data := encodePixels(px, a.Width, 2*a.Height)
	back, err := decodePixels(data, a.Width, 2*a.Height)
	if err != nil || !bytes.Equal(back, px) {
		return nil, fmt.Errorf("picture does not survive packing: %v", err)
	}
	return &Packed{a.Width, a.Height, crc32.ChecksumIEEE(px), data}, nil
}

func (p *Packer) Add(name string, a *Packed) error {
	return p.add(name, kindPixels, a.w, a.h, a.sum, a.data)
}

// AddText stores a picture of any characters as its source text.
func (p *Packer) AddText(name, text string) error {
	a, err := Parse(text)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	w, _ := flate.NewWriter(&buf, flate.BestCompression)
	io.WriteString(w, text)
	w.Close()
	return p.add(name, kindText, a.Width, a.Height, crc32.ChecksumIEEE([]byte(text)), buf.Bytes())
}

func (p *Packer) Bytes() []byte {
	out := binary.LittleEndian.AppendUint16([]byte(magic), uint16(p.count))
	return append(append(out, p.index...), p.data...)
}

// Crop returns the inside of a picture without its outermost cells.
func (a *Art) Crop() *Art {
	in := &Art{Width: a.Width - 2, Height: a.Height - 2}
	for y := range in.Height {
		in.cells = append(in.cells, a.cells[(y+1)*a.Width+1:][:in.Width]...)
	}
	return in
}
