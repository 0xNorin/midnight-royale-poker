package poseanim

import (
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"

	"midnight-royale/internal/art"
	"midnight-royale/internal/cell"
)

const (
	magic          = "MRP1"
	maxStreamBytes = 256 << 10
)

var errCorrupt = errors.New("poseanim: corrupt pose pack")

func zigzagEncode(d int) byte {
	// Wrap difference into signed 8-bit [-128, 127], then map small magnitudes
	// near 0 to small unsigned values for flate.
	s := int8(d)
	if s < 0 {
		return byte((-int(s))<<1 - 1)
	}
	return byte(int(s) << 1)
}

func zigzagDecode(u byte) int {
	if u&1 == 0 {
		return int(u >> 1)
	}
	return -int((u >> 1) + 1)
}

type bitWriter struct {
	buf []byte
	cur byte
	n   uint8
}

func (w *bitWriter) writeBit(b uint8) {
	w.cur = (w.cur << 1) | (b & 1)
	w.n++
	if w.n == 8 {
		w.buf = append(w.buf, w.cur)
		w.cur = 0
		w.n = 0
	}
}

func (w *bitWriter) flush() {
	if w.n > 0 {
		w.buf = append(w.buf, w.cur<<(8-w.n))
		w.cur = 0
		w.n = 0
	}
}

func (w *bitWriter) writeByte(b byte) {
	w.flush()
	w.buf = append(w.buf, b)
}

type bitReader struct {
	buf []byte
	pos int
	cur byte
	n   uint8
}

func (r *bitReader) readBit() (uint8, error) {
	if r.n == 0 {
		if r.pos >= len(r.buf) {
			return 0, errCorrupt
		}
		r.cur = r.buf[r.pos]
		r.pos++
		r.n = 8
	}
	r.n--
	return (r.cur >> r.n) & 1, nil
}

func (r *bitReader) align() {
	r.n = 0
	r.cur = 0
}

func (r *bitReader) readByte() (byte, error) {
	r.align()
	if r.pos >= len(r.buf) {
		return 0, errCorrupt
	}
	b := r.buf[r.pos]
	r.pos++
	return b, nil
}

func framesCRC(frames []Patch) uint32 {
	h := crc32.NewIEEE()
	var hdr [2]byte
	var px [5]byte
	for _, f := range frames {
		binary.LittleEndian.PutUint16(hdr[:], uint16(len(f.Samples)))
		_, _ = h.Write(hdr[:])
		for _, s := range f.Samples {
			px[0] = s.X
			px[1] = s.Y
			px[2] = byte(s.Color >> 16)
			px[3] = byte(s.Color >> 8)
			px[4] = byte(s.Color)
			_, _ = h.Write(px[:])
		}
	}
	return h.Sum32()
}

func deflateBest(src []byte) ([]byte, error) {
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(src); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func inflateBounded(src []byte) ([]byte, error) {
	r := flate.NewReader(bytes.NewReader(src))
	defer r.Close()
	out, err := io.ReadAll(io.LimitReader(r, maxStreamBytes+1))
	if err != nil {
		return nil, err
	}
	if len(out) > maxStreamBytes {
		return nil, errCorrupt
	}
	return out, nil
}

func validateFrameInvariants(mode Mode, frames []Patch) error {
	switch mode {
	case ModePortrait:
		if len(frames) != PortraitFrames {
			return fmt.Errorf("poseanim: portrait frame count %d != %d", len(frames), PortraitFrames)
		}
		if len(frames[17].Samples) != 0 || len(frames[23].Samples) != 0 {
			return errors.New("poseanim: portrait reset frames 17 and 23 must be transparent")
		}
	case ModeFinal:
		if len(frames) != FinalFrames {
			return fmt.Errorf("poseanim: final frame count %d != %d", len(frames), FinalFrames)
		}
		if len(frames[3].Samples) != 0 {
			return errors.New("poseanim: final reset frame 3 must be transparent")
		}
	default:
		return fmt.Errorf("poseanim: invalid mode %v", mode)
	}
	return nil
}

// EncodeScene losslessly encodes a scene's patches relative to its 96x72 top
// base RGB samples and proves exact round-trip decoding.
func EncodeScene(mode Mode, frames []Patch, baseRGB []byte) ([]byte, uint32, error) {
	if len(baseRGB) < TileWidth*TileHeight*3 {
		return nil, 0, errors.New("poseanim: baseRGB too short")
	}
	if err := validateFrameInvariants(mode, frames); err != nil {
		return nil, 0, err
	}

	var mw bitWriter
	var cg, crg, cbg []byte

	encodeGroup := func(group []Patch) {
		var present [TileWidth * TileHeight]bool
		minX, maxX := TileWidth, -1
		minY, maxY := TileHeight, -1
		for _, f := range group {
			for _, s := range f.Samples {
				x, y := int(s.X), int(s.Y)
				present[y*TileWidth+x] = true
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
		if maxX < 0 {
			mw.writeByte(0)
			mw.writeByte(0)
			mw.writeByte(0)
			mw.writeByte(0)
			return
		}
		w := maxX - minX + 1
		h := maxY - minY + 1
		mw.writeByte(byte(minX))
		mw.writeByte(byte(minY))
		mw.writeByte(byte(w))
		mw.writeByte(byte(h))

		var coords []int
		for y := minY; y <= maxY; y++ {
			for x := minX; x <= maxX; x++ {
				idx := y*TileWidth + x
				if present[idx] {
					mw.writeBit(1)
					coords = append(coords, idx)
				} else {
					mw.writeBit(0)
				}
			}
		}
		mw.flush()

		prevOpaque := make([]bool, len(coords))
		prevColor := make([]cell.Color, len(coords))
		curOpaque := make([]bool, len(coords))
		curColor := make([]cell.Color, len(coords))

		// Map flat pixel index -> position in coords.
		var coordPos [TileWidth * TileHeight]int
		for i := range coordPos {
			coordPos[i] = -1
		}
		for pos, idx := range coords {
			coordPos[idx] = pos
		}

		for _, f := range group {
			if len(f.Samples) == 0 {
				mw.writeByte(0)
				clear(prevOpaque)
				clear(prevColor)
				continue
			}
			mw.writeByte(1)
			clear(curOpaque)
			for _, s := range f.Samples {
				pos := coordPos[int(s.Y)*TileWidth+int(s.X)]
				curOpaque[pos] = true
				curColor[pos] = s.Color
			}

			var keepBits []uint8
			for pos, idx := range coords {
				inC := curOpaque[pos]
				inP := prevOpaque[pos]
				if (!inC && !inP) || (inC && inP && curColor[pos] == prevColor[pos]) {
					mw.writeBit(0)
					continue
				}
				mw.writeBit(1)
				if inP {
					if inC {
						keepBits = append(keepBits, 1)
					} else {
						keepBits = append(keepBits, 0)
					}
				}
				if inC {
					var pr, pg, pb byte
					if inP {
						c := prevColor[pos]
						pr, pg, pb = byte(c>>16), byte(c>>8), byte(c)
					} else {
						bo := idx * 3
						pr, pg, pb = baseRGB[bo], baseRGB[bo+1], baseRGB[bo+2]
					}
					c := curColor[pos]
					r, g, b := byte(c>>16), byte(c>>8), byte(c)
					dg := int(g) - int(pg)
					drg := (int(r) - int(pr)) - dg
					dbg := (int(b) - int(pb)) - dg
					cg = append(cg, zigzagEncode(dg))
					crg = append(crg, zigzagEncode(drg))
					cbg = append(cbg, zigzagEncode(dbg))
				}
			}
			mw.flush()
			for _, kb := range keepBits {
				mw.writeBit(kb)
			}
			mw.flush()
			copy(prevOpaque, curOpaque)
			copy(prevColor, curColor)
		}
	}

	if mode == ModePortrait {
		encodeGroup(frames[:18])
		encodeGroup(frames[18:])
	} else {
		encodeGroup(frames)
	}

	streams := [4][]byte{mw.buf, cg, crg, cbg}
	var compressed [4][]byte
	for i, s := range streams {
		c, err := deflateBest(s)
		if err != nil {
			return nil, 0, err
		}
		compressed[i] = c
	}
	var payload []byte
	for _, c := range compressed {
		payload = binary.LittleEndian.AppendUint32(payload, uint32(len(c)))
	}
	for _, c := range compressed {
		payload = append(payload, c...)
	}

	wantCRC := framesCRC(frames)
	got, err := decodeScenePayload(mode, payload, baseRGB, wantCRC)
	if err != nil {
		return nil, 0, fmt.Errorf("poseanim: round-trip decode failed: %w", err)
	}
	if !patchesEqual(frames, got.Frames) {
		return nil, 0, errors.New("poseanim: round-trip mismatch")
	}
	return payload, wantCRC, nil
}

func patchesEqual(a, b []Patch) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if len(a[i].Samples) != len(b[i].Samples) {
			return false
		}
		for j := range a[i].Samples {
			if a[i].Samples[j] != b[i].Samples[j] {
				return false
			}
		}
	}
	return true
}

func decodeScenePayload(mode Mode, payload, baseRGB []byte, wantCRC uint32) (*DecodedScene, error) {
	if len(baseRGB) < TileWidth*TileHeight*3 {
		return nil, errCorrupt
	}
	if len(payload) < 16 {
		return nil, errCorrupt
	}
	var lens [4]uint32
	var total uint64 = 16
	for i := range 4 {
		lens[i] = binary.LittleEndian.Uint32(payload[i*4:])
		total += uint64(lens[i])
	}
	if total != uint64(len(payload)) {
		return nil, errCorrupt
	}
	var raw [4][]byte
	off := 16
	for i := range 4 {
		var err error
		raw[i], err = inflateBounded(payload[off : off+int(lens[i])])
		if err != nil {
			return nil, errCorrupt
		}
		off += int(lens[i])
	}

	mr := &bitReader{buf: raw[0]}
	cg, crg, cbg := raw[1], raw[2], raw[3]
	if len(cg) != len(crg) || len(cg) != len(cbg) {
		return nil, errCorrupt
	}
	ci := 0

	decodeGroup := func(frameCount int) ([]Patch, []CellCoord, error) {
		x0, err := mr.readByte()
		if err != nil {
			return nil, nil, err
		}
		y0, err := mr.readByte()
		if err != nil {
			return nil, nil, err
		}
		w, err := mr.readByte()
		if err != nil {
			return nil, nil, err
		}
		h, err := mr.readByte()
		if err != nil {
			return nil, nil, err
		}
		frames := make([]Patch, frameCount)
		if w == 0 || h == 0 {
			return frames, nil, nil
		}
		if int(x0)+int(w) > TileWidth || int(y0)+int(h) > TileHeight {
			return nil, nil, errCorrupt
		}
		var coords []int
		var cellSeen [TileWidth * (TileHeight / 2)]bool
		var cells []CellCoord
		for y := int(y0); y < int(y0)+int(h); y++ {
			for x := int(x0); x < int(x0)+int(w); x++ {
				b, err := mr.readBit()
				if err != nil {
					return nil, nil, err
				}
				if b == 1 {
					coords = append(coords, y*TileWidth+x)
					cy := y >> 1
					cidx := cy*TileWidth + x
					if !cellSeen[cidx] {
						cellSeen[cidx] = true
						cells = append(cells, CellCoord{X: uint8(x), Y: uint8(cy)})
					}
				}
			}
		}
		mr.align()

		prevOpaque := make([]bool, len(coords))
		prevColor := make([]cell.Color, len(coords))
		curOpaque := make([]bool, len(coords))
		curColor := make([]cell.Color, len(coords))
		changed := make([]bool, len(coords))

		for fi := range frameCount {
			flag, err := mr.readByte()
			if err != nil {
				return nil, nil, err
			}
			if flag == 0 {
				clear(prevOpaque)
				clear(prevColor)
				continue
			}
			if flag != 1 {
				return nil, nil, errCorrupt
			}
			for pos := range coords {
				b, err := mr.readBit()
				if err != nil {
					return nil, nil, err
				}
				changed[pos] = b == 1
			}
			mr.align()

			clear(curOpaque)
			opaqueCount := 0
			for pos, idx := range coords {
				inP := prevOpaque[pos]
				if !changed[pos] {
					if inP {
						curOpaque[pos] = true
						curColor[pos] = prevColor[pos]
						opaqueCount++
					}
					continue
				}
				inC := true
				if inP {
					kb, err := mr.readBit()
					if err != nil {
						return nil, nil, err
					}
					inC = kb == 1
				}
				if !inC {
					continue
				}
				if ci >= len(cg) {
					return nil, nil, errCorrupt
				}
				var pr, pg, pb byte
				if inP {
					c := prevColor[pos]
					pr, pg, pb = byte(c>>16), byte(c>>8), byte(c)
				} else {
					bo := idx * 3
					pr, pg, pb = baseRGB[bo], baseRGB[bo+1], baseRGB[bo+2]
				}
				dg := zigzagDecode(cg[ci])
				drg := zigzagDecode(crg[ci])
				dbg := zigzagDecode(cbg[ci])
				ci++
				r := byte(int(pr) + dg + drg)
				g := byte(int(pg) + dg)
				b := byte(int(pb) + dg + dbg)
				curOpaque[pos] = true
				curColor[pos] = cell.RGB(r, g, b)
				opaqueCount++
			}
			mr.align()

			samples := make([]Sample, 0, opaqueCount)
			for pos, idx := range coords {
				if curOpaque[pos] {
					samples = append(samples, Sample{
						X:     uint8(idx % TileWidth),
						Y:     uint8(idx / TileWidth),
						Color: curColor[pos],
					})
				}
			}
			frames[fi] = Patch{Samples: samples}
			copy(prevOpaque, curOpaque)
			copy(prevColor, curColor)
		}
		return frames, cells, nil
	}

	var decoded *DecodedScene
	switch mode {
	case ModePortrait:
		poseFrames, poseCells, err := decodeGroup(18)
		if err != nil {
			return nil, err
		}
		lightFrames, lightCells, err := decodeGroup(6)
		if err != nil {
			return nil, err
		}
		frames := make([]Patch, 0, PortraitFrames)
		frames = append(frames, poseFrames...)
		frames = append(frames, lightFrames...)
		decoded = &DecodedScene{
			Frames:     frames,
			PoseCells:  poseCells,
			LightCells: lightCells,
		}
	case ModeFinal:
		blinkFrames, blinkCells, err := decodeGroup(FinalFrames)
		if err != nil {
			return nil, err
		}
		decoded = &DecodedScene{
			Frames:     blinkFrames,
			BlinkCells: blinkCells,
		}
	default:
		return nil, errCorrupt
	}

	if mr.pos != len(mr.buf) || ci != len(cg) {
		return nil, errCorrupt
	}
	if err := validateFrameInvariants(mode, decoded.Frames); err != nil {
		return nil, err
	}
	if framesCRC(decoded.Frames) != wantCRC {
		return nil, errCorrupt
	}
	return decoded, nil
}

// ValidateFormat checks that a collection's timing and grid parameters are sound.
func ValidateFormat(f CollectionFormat) error {
	p := f.Portrait
	if p.Columns != 6 || p.Rows != 4 {
		return fmt.Errorf("poseanim: invalid portrait grid %dx%d", p.Columns, p.Rows)
	}
	for row := range 3 {
		for col := range 6 {
			if p.Poses[row][col] < 0 || p.Poses[row][col] >= PortraitFrames {
				return fmt.Errorf("poseanim: pose index out of range: %d", p.Poses[row][col])
			}
		}
	}
	for col := range 6 {
		if p.Light[col] < 0 || p.Light[col] >= PortraitFrames {
			return fmt.Errorf("poseanim: light index out of range: %d", p.Light[col])
		}
	}
	if p.PoseStepMs <= 0 || p.LightStepMs <= 0 || p.PauseMinMs <= 0 || p.PauseMaxMs < p.PauseMinMs {
		return errors.New("poseanim: invalid portrait timings")
	}
	if math.IsNaN(p.LightProbability) || p.LightProbability < 0 || p.LightProbability > 1 || p.MaxConsecutive < 1 {
		return errors.New("poseanim: invalid portrait probabilities")
	}
	if p.OptionalGiggleOnTransition < -1 || p.OptionalGiggleOnTransition >= 3 {
		return errors.New("poseanim: invalid optional giggle transition index")
	}
	fn := f.Final
	if fn.Columns != 4 || fn.Rows != 1 {
		return fmt.Errorf("poseanim: invalid final grid %dx%d", fn.Columns, fn.Rows)
	}
	for col := range 4 {
		if fn.Blink[col] < 0 || fn.Blink[col] >= FinalFrames {
			return fmt.Errorf("poseanim: blink index out of range: %d", fn.Blink[col])
		}
	}
	if fn.BlinkStepMs <= 0 || fn.StartIntervalMinMs <= 0 || fn.StartIntervalMaxMs < fn.StartIntervalMinMs {
		return errors.New("poseanim: invalid final timings")
	}
	return nil
}

// Packer builds a binary poses.pack file.
type Packer struct {
	colNames []string
	colIndex map[string]uint8
	colBuf   []byte

	sceneCount int
	sceneIndex []byte
	sceneData  []byte
	seenKeys   map[string]bool
}

// NewPacker initializes a new Packer.
func NewPacker() *Packer {
	return &Packer{
		colIndex: map[string]uint8{},
		seenKeys: map[string]bool{},
	}
}

// AddCollection registers one collection's manifest format parameters.
func (p *Packer) AddCollection(id string, f CollectionFormat) error {
	if id == "" || len(id) > 255 {
		return fmt.Errorf("poseanim: invalid collection id %q", id)
	}
	if _, exists := p.colIndex[id]; exists {
		return fmt.Errorf("poseanim: duplicate collection %q", id)
	}
	if len(p.colNames) >= 255 {
		return errors.New("poseanim: too many collections")
	}
	if err := ValidateFormat(f); err != nil {
		return err
	}
	idx := uint8(len(p.colNames))
	p.colNames = append(p.colNames, id)
	p.colIndex[id] = idx

	p.colBuf = append(p.colBuf, byte(len(id)))
	p.colBuf = append(p.colBuf, id...)
	p.colBuf = binary.LittleEndian.AppendUint16(p.colBuf, TileWidth)
	p.colBuf = binary.LittleEndian.AppendUint16(p.colBuf, TileHeight)

	pf := f.Portrait
	p.colBuf = append(p.colBuf, byte(pf.Columns), byte(pf.Rows))
	for row := range 3 {
		for col := range 6 {
			p.colBuf = append(p.colBuf, byte(pf.Poses[row][col]))
		}
	}
	for col := range 6 {
		p.colBuf = append(p.colBuf, byte(pf.Light[col]))
	}
	p.colBuf = binary.LittleEndian.AppendUint32(p.colBuf, uint32(pf.PoseStepMs))
	p.colBuf = binary.LittleEndian.AppendUint32(p.colBuf, uint32(pf.LightStepMs))
	p.colBuf = binary.LittleEndian.AppendUint32(p.colBuf, uint32(pf.PauseMinMs))
	p.colBuf = binary.LittleEndian.AppendUint32(p.colBuf, uint32(pf.PauseMaxMs))
	p.colBuf = binary.LittleEndian.AppendUint64(p.colBuf, math.Float64bits(pf.LightProbability))
	p.colBuf = binary.LittleEndian.AppendUint16(p.colBuf, uint16(pf.MaxConsecutive))
	p.colBuf = binary.LittleEndian.AppendUint16(p.colBuf, uint16(int16(pf.OptionalGiggleOnTransition)))

	ff := f.Final
	p.colBuf = append(p.colBuf, byte(ff.Columns), byte(ff.Rows))
	for col := range 4 {
		p.colBuf = append(p.colBuf, byte(ff.Blink[col]))
	}
	p.colBuf = binary.LittleEndian.AppendUint32(p.colBuf, uint32(ff.BlinkStepMs))
	p.colBuf = binary.LittleEndian.AppendUint32(p.colBuf, uint32(ff.StartIntervalMinMs))
	p.colBuf = binary.LittleEndian.AppendUint32(p.colBuf, uint32(ff.StartIntervalMaxMs))
	return nil
}

// AddScene encodes and adds one scene to the pack.
func (p *Packer) AddScene(key, collection string, mode Mode, ambient string, baseRGB []byte, frames []Patch) error {
	if key == "" || len(key) > 255 || len(ambient) > 255 {
		return fmt.Errorf("poseanim: invalid scene metadata %q", key)
	}
	if p.seenKeys[key] {
		return fmt.Errorf("poseanim: duplicate scene %q", key)
	}
	colIdx, ok := p.colIndex[collection]
	if !ok {
		return fmt.Errorf("poseanim: unknown collection %q", collection)
	}
	if len(baseRGB) != TileWidth*TileHeight*2*3 {
		return fmt.Errorf("poseanim: %s baseRGB length %d != %d", key, len(baseRGB), TileWidth*TileHeight*2*3)
	}
	payload, sum, err := EncodeScene(mode, frames, baseRGB[:TileWidth*TileHeight*3])
	if err != nil {
		return fmt.Errorf("poseanim: %s: %w", key, err)
	}
	baseHash := sha256.Sum256(baseRGB)

	p.seenKeys[key] = true
	p.sceneCount++
	p.sceneIndex = append(p.sceneIndex, byte(len(key)))
	p.sceneIndex = append(p.sceneIndex, key...)
	p.sceneIndex = append(p.sceneIndex, colIdx, byte(mode), byte(len(ambient)))
	p.sceneIndex = append(p.sceneIndex, ambient...)
	p.sceneIndex = append(p.sceneIndex, baseHash[:]...)
	p.sceneIndex = binary.LittleEndian.AppendUint32(p.sceneIndex, uint32(len(payload)))
	p.sceneIndex = binary.LittleEndian.AppendUint32(p.sceneIndex, sum)
	p.sceneData = append(p.sceneData, payload...)
	return nil
}

// Bytes serializes the completed pack.
func (p *Packer) Bytes() []byte {
	out := make([]byte, 0, 8+len(p.colBuf)+len(p.sceneIndex)+len(p.sceneData))
	out = append(out, magic...)
	out = binary.LittleEndian.AppendUint16(out, uint16(len(p.colNames)))
	out = append(out, p.colBuf...)
	out = binary.LittleEndian.AppendUint16(out, uint16(p.sceneCount))
	out = append(out, p.sceneIndex...)
	out = append(out, p.sceneData...)
	return out
}

// Open indexes a binary poses.pack without unpacking any scene payloads.
func Open(data []byte) (*Pack, error) {
	bad := func(what string) (*Pack, error) { return nil, fmt.Errorf("pose pack: %s", what) }
	if len(data) < 6 || string(data[:4]) != magic {
		return bad("not a pose pack")
	}
	rest := data[4:]
	readU8 := func() (byte, bool) {
		if len(rest) < 1 {
			return 0, false
		}
		v := rest[0]
		rest = rest[1:]
		return v, true
	}
	readU16 := func() (uint16, bool) {
		if len(rest) < 2 {
			return 0, false
		}
		v := binary.LittleEndian.Uint16(rest)
		rest = rest[2:]
		return v, true
	}
	readU32 := func() (uint32, bool) {
		if len(rest) < 4 {
			return 0, false
		}
		v := binary.LittleEndian.Uint32(rest)
		rest = rest[4:]
		return v, true
	}
	readU64 := func() (uint64, bool) {
		if len(rest) < 8 {
			return 0, false
		}
		v := binary.LittleEndian.Uint64(rest)
		rest = rest[8:]
		return v, true
	}
	readStr := func() (string, bool) {
		n, ok := readU8()
		if !ok || len(rest) < int(n) {
			return "", false
		}
		s := string(rest[:n])
		rest = rest[n:]
		return s, true
	}

	colCount, ok := readU16()
	if !ok || colCount == 0 {
		return bad("missing collections")
	}
	colNames := make([]string, colCount)
	colFormats := make([]CollectionFormat, colCount)
	collections := make(map[string]CollectionFormat, colCount)

	for i := range colCount {
		name, ok := readStr()
		if !ok || name == "" {
			return bad("truncated collection header")
		}
		if _, dup := collections[name]; dup {
			return bad("duplicate collection")
		}
		tw, ok1 := readU16()
		th, ok2 := readU16()
		if !ok1 || !ok2 || tw != TileWidth || th != TileHeight {
			return bad("unexpected tile dimensions")
		}
		var f CollectionFormat
		pcols, ok1 := readU8()
		prows, ok2 := readU8()
		if !ok1 || !ok2 {
			return bad("truncated portrait format")
		}
		f.Portrait.Columns, f.Portrait.Rows = int(pcols), int(prows)
		for row := range 3 {
			for col := range 6 {
				v, ok := readU8()
				if !ok {
					return bad("truncated portrait poses")
				}
				f.Portrait.Poses[row][col] = int(v)
			}
		}
		for col := range 6 {
			v, ok := readU8()
			if !ok {
				return bad("truncated portrait light")
			}
			f.Portrait.Light[col] = int(v)
		}
		pStep, ok1 := readU32()
		lStep, ok2 := readU32()
		pMin, ok3 := readU32()
		pMax, ok4 := readU32()
		lProbBits, ok5 := readU64()
		maxConsec, ok6 := readU16()
		giggle, ok7 := readU16()
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 {
			return bad("truncated portrait timings")
		}
		f.Portrait.PoseStepMs = int(pStep)
		f.Portrait.LightStepMs = int(lStep)
		f.Portrait.PauseMinMs = int(pMin)
		f.Portrait.PauseMaxMs = int(pMax)
		f.Portrait.LightProbability = math.Float64frombits(lProbBits)
		f.Portrait.MaxConsecutive = int(maxConsec)
		f.Portrait.OptionalGiggleOnTransition = int(int16(giggle))

		fcols, ok1 := readU8()
		frows, ok2 := readU8()
		if !ok1 || !ok2 {
			return bad("truncated final format")
		}
		f.Final.Columns, f.Final.Rows = int(fcols), int(frows)
		for col := range 4 {
			v, ok := readU8()
			if !ok {
				return bad("truncated final blink")
			}
			f.Final.Blink[col] = int(v)
		}
		bStep, ok1 := readU32()
		siMin, ok2 := readU32()
		siMax, ok3 := readU32()
		if !ok1 || !ok2 || !ok3 {
			return bad("truncated final timings")
		}
		f.Final.BlinkStepMs = int(bStep)
		f.Final.StartIntervalMinMs = int(siMin)
		f.Final.StartIntervalMaxMs = int(siMax)

		if err := ValidateFormat(f); err != nil {
			return nil, err
		}
		colNames[i] = name
		colFormats[i] = f
		collections[name] = f
	}

	sceneCount, ok := readU16()
	if !ok {
		return bad("truncated scene count")
	}
	if int(sceneCount) > len(rest)/44 {
		return bad("truncated scene index")
	}
	type rawEntry struct {
		key      string
		colIdx   uint8
		mode     Mode
		ambient  string
		baseHash [sha256.Size]byte
		size     uint32
		wantCRC  uint32
	}
	entries := make([]rawEntry, sceneCount)
	for i := range entries {
		key, ok := readStr()
		if !ok || key == "" {
			return bad("truncated scene key")
		}
		colIdx, ok1 := readU8()
		modeB, ok2 := readU8()
		ambient, ok3 := readStr()
		if !ok1 || !ok2 || !ok3 || int(colIdx) >= len(colNames) {
			return bad("truncated scene metadata")
		}
		mode := Mode(modeB)
		if mode != ModePortrait && mode != ModeFinal {
			return bad("unknown scene mode")
		}
		if len(rest) < sha256.Size {
			return bad("truncated scene base hash")
		}
		var baseHash [sha256.Size]byte
		copy(baseHash[:], rest[:sha256.Size])
		rest = rest[sha256.Size:]
		size, ok1 := readU32()
		wantCRC, ok2 := readU32()
		if !ok1 || !ok2 {
			return bad("truncated scene sizes")
		}
		entries[i] = rawEntry{
			key:      key,
			colIdx:   colIdx,
			mode:     mode,
			ambient:  ambient,
			baseHash: baseHash,
			size:     size,
			wantCRC:  wantCRC,
		}
	}

	scenes := make(map[string]*Scene, len(entries))
	for _, e := range entries {
		if _, dup := scenes[e.key]; dup {
			return bad("duplicate scene key")
		}
		if uint64(e.size) > uint64(len(rest)) {
			return bad("truncated scene payload")
		}
		payload := rest[:e.size:e.size]
		rest = rest[e.size:]

		key := e.key
		mode := e.mode
		baseHash := e.baseHash
		wantCRC := e.wantCRC
		scenes[key] = &Scene{
			Key:        key,
			Collection: colNames[e.colIdx],
			Mode:       mode,
			Ambient:    e.ambient,
			BaseRGB:    baseHash,
			Format:     colFormats[e.colIdx],
			unpack: func(base *art.Art) (*DecodedScene, error) {
				rgb, err := BaseRGB(base)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", key, err)
				}
				if sha256.Sum256(rgb) != baseHash {
					return nil, fmt.Errorf("%s: baseRGB hash mismatch", key)
				}
				decoded, err := decodeScenePayload(mode, payload, rgb[:TileWidth*TileHeight*3], wantCRC)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", key, err)
				}
				return decoded, nil
			},
		}
	}
	if len(rest) != 0 {
		return bad("unindexed trailing data")
	}
	return &Pack{
		Collections: collections,
		Scenes:      scenes,
	}, nil
}
