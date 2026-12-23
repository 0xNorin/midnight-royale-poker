package art

import (
	"errors"
	"math"
	"sync"
)

// The pixel codec is lossless and tuned for small, noisy images, where PNG and
// WebP barely compress. Every sample is predicted by a linear model that learns
// from the pixels already decoded (least squares over neighbours and the other
// colour channels), and the value is then arithmetic coded, one bit at a time,
// against a logistic distribution centred on that prediction.
//
// Encoder and decoder run the same floating point model and must agree to the
// last bit on every CPU. Hence two rules in this file: no math.Exp or math.Log
// (they differ between architectures), and every product that is added to
// something is wrapped in float64(), which forbids fused multiply-add. That
// includes arguments: an inlined call fuses across its boundary. `make portable`
// unpacks everything with fused instructions enabled and catches a slip.

const (
	border      = 2 // padding columns and rows around the image
	maxFeatures = 17
	forget      = 0.997 // how fast the predictor forgets older pixels
	ridge       = 15.0
	solveEvery  = 8 // samples between two solves of the predictor
	scaleBands  = 32
	mixRate     = 0.006
)

// channelOrder codes red first, then blue, then green.
var channelOrder = [3]int{0, 2, 1}

var errCorrupt = errors.New("art: corrupt pixel data")

var tables mathTables

func init() { initTables(&tables) }

type mathTables struct {
	cdf   [2*cdfRange*cdfSteps + 2]float64 // logistic CDF over -cdfRange..cdfRange
	log   [logSteps + 2]float64            // ln over 0.5..1
	bands [scaleBands]float64
}

const (
	cdfRange = 16
	cdfSteps = 32
	logSteps = 1024
)

func initTables(t *mathTables) {
	// exp(1/cdfSteps) as a Taylor series, then powers of it.
	step, term := 1.0, 1.0
	for i := 1; i < 16; i++ {
		term = term / float64(i*cdfSteps)
		step += term
	}
	half := cdfRange * cdfSteps
	pow := 1.0
	for i := 0; i <= half+1; i++ {
		if half+i < len(t.cdf) {
			t.cdf[half+i] = pow / (1 + pow)
		}
		if i <= half {
			t.cdf[half-i] = 1 / (1 + pow)
		}
		pow *= step
	}
	for i := range t.log {
		x := 0.5 + float64(float64(i)/(2*logSteps))
		z := (x - 1) / (x + 1)
		zz, p, sum := z*z, z, 0.0
		for k := 1; k < 60; k += 2 {
			sum += p / float64(k)
			p *= zz
		}
		t.log[i] = 2 * sum
	}
	const cubeRoot2 = 1.2599210498948732
	b := 0.25
	for i := range t.bands {
		t.bands[i] = b
		b *= cubeRoot2
	}
}

func logistic(x float64) float64 {
	pos := float64((float64(x) + cdfRange) * cdfSteps) // float64: x may be an inlined product
	if pos <= 0 {
		return tables.cdf[0]
	}
	if pos >= 2*cdfRange*cdfSteps {
		return tables.cdf[2*cdfRange*cdfSteps]
	}
	i := int(pos)
	a := tables.cdf[i]
	return a + float64((pos-float64(i))*(tables.cdf[i+1]-a))
}

func ln(x float64) float64 {
	// Bit-exact IEEE-754 Frexp for positive normal numbers (callers clamp p to
	// [1e-4, 1-1e-4], so x = p/(1-p) is always in [1e-4, 1e4]).
	bits := math.Float64bits(x)
	exp := int((bits>>52)&0x7ff) - 1022
	frac := math.Float64frombits((bits & ((1 << 52) - 1)) | (1022 << 52))
	pos := float64((frac - 0.5) * (2 * logSteps))
	i := int(pos)
	a := tables.log[i]
	return float64(float64(exp)*math.Ln2) + a + float64((pos-float64(i))*(tables.log[i+1]-a))
}

// predictor is a recursive least-squares fit of a sample on its neighbourhood.
type predictor struct {
	n       int
	count   int
	a       [maxFeatures][maxFeatures]float64
	b, w, f [maxFeatures]float64
}

func initPredictor(p *predictor, channel int) {
	p.n = 13 + 2*channel
	p.w[1], p.w[2] = -0.3, 0.3
	for k := range channel {
		p.w[9+4*k] = 0.9 / float64(channel)
	}
	for i := range p.n {
		p.a[i][i] = ridge * 100
		p.b[i] = p.w[i] * (ridge * 100)
	}
}

func (p *predictor) predict() float64 {
	s := 0.0
	w, f := &p.w, &p.f
	for i := range p.n {
		s += float64(w[i] * f[i])
	}
	return s
}

func (p *predictor) learn(y, weight float64) {
	n := p.n
	f := &p.f
	b := &p.b
	for i := range n {
		fi := f[i] * weight
		row := &p.a[i]
		j := 0
		for ; j+1 <= i; j += 2 {
			row[j] = float64(row[j]*forget) + float64(fi*f[j])
			row[j+1] = float64(row[j+1]*forget) + float64(fi*f[j+1])
		}
		if j <= i {
			row[j] = float64(row[j]*forget) + float64(fi*f[j])
		}
		b[i] = float64(b[i]*forget) + float64(fi*y)
	}
	if p.count++; p.count%solveEvery != 0 {
		return
	}
	// Cholesky: a = L·Lᵀ, with the inverted diagonal stored in L.
	var l [maxFeatures][maxFeatures]float64
	for i := range n {
		li := &l[i]
		ai := &p.a[i]
		for j := range i {
			s := ai[j]
			lj := &l[j]
			for k := range j {
				s -= float64(li[k] * lj[k])
			}
			li[j] = s * lj[j]
		}
		s := ai[i] + ridge
		for k := range i {
			v := li[k]
			s -= float64(v * v)
		}
		if s < 1e-9 {
			return
		}
		li[i] = 1 / math.Sqrt(s)
	}
	var z [maxFeatures]float64
	for i := range n {
		s := b[i]
		li := &l[i]
		for k := range i {
			s -= float64(li[k] * z[k])
		}
		z[i] = s * li[i]
	}
	w := &p.w
	for i := n - 1; i >= 0; i-- {
		s := z[i]
		for k := i + 1; k < n; k++ {
			s -= float64(l[k][i] * w[k])
		}
		w[i] = s * l[i][i]
	}
}

// bitCoder is a binary arithmetic coder; it encodes when out is non-nil.
type bitCoder struct {
	lo, hi, code uint32
	in           []byte
	pos          int
	out          *[]byte
}

func (c *bitCoder) next() uint32 {
	var b byte
	if c.pos < len(c.in) {
		b = c.in[c.pos]
	}
	c.pos++
	return uint32(b)
}

func (c *bitCoder) decodeBit(p uint32) bool {
	r := c.hi - c.lo
	mid := c.lo + r>>16*p + r&0xffff*p>>16
	set := c.code <= mid
	if set {
		c.hi = mid
	} else {
		c.lo = mid + 1
	}
	if (c.lo^c.hi)>>24 == 0 {
		c.renormDecode()
	}
	return set
}

func (c *bitCoder) renormDecode() {
	for (c.lo^c.hi)>>24 == 0 {
		var b uint32
		if c.pos < len(c.in) {
			b = uint32(c.in[c.pos])
		}
		c.pos++
		c.code = c.code<<8 | b
		c.lo <<= 8
		c.hi = c.hi<<8 | 0xff
	}
}

func (c *bitCoder) encodeBit(p uint32, set bool) bool {
	r := c.hi - c.lo
	mid := c.lo + r>>16*p + r&0xffff*p>>16
	if set {
		c.hi = mid
	} else {
		c.lo = mid + 1
	}
	for (c.lo^c.hi)>>24 == 0 {
		*c.out = append(*c.out, byte(c.hi>>24))
		c.lo <<= 8
		c.hi = c.hi<<8 | 0xff
	}
	return set
}

var codecScratchPool = sync.Pool{New: func() any { return new([]float64) }}

// encodePixels packs w*h RGB pixels.
func encodePixels(px []byte, w, h int) []byte {
	var out []byte
	c := &bitCoder{hi: math.MaxUint32, out: &out}
	codePixels(c, px, w, h)
	out = append(out, byte(c.hi>>24), byte(c.hi>>16), byte(c.hi>>8), byte(c.hi))
	return out
}

func decodePixels(data []byte, w, h int) ([]byte, error) {
	c := &bitCoder{hi: math.MaxUint32, in: data}
	for range 4 {
		c.code = c.code<<8 | c.next()
	}
	px := make([]byte, w*h*3)
	codePixels(c, px, w, h)
	if c.pos > len(data)+4 {
		return nil, errCorrupt
	}
	return px, nil
}

// codePixels walks the image once. Encoding reads px, decoding fills it in; all
// modelling is shared, so the two can not drift apart.
func codePixels(c *bitCoder, px []byte, w, h int) {
	stride := w + 2*border
	size := stride * (h + border + 1)
	need := 6 * size
	slabPtr := codecScratchPool.Get().(*[]float64)
	slab := *slabPtr
	if cap(slab) < need {
		slab = make([]float64, need)
	} else {
		slab = slab[:need]
		clear(slab)
	}
	defer func() {
		if cap(slab) <= 256*1024 {
			*slabPtr = slab[:0]
			codecScratchPool.Put(slabPtr)
		}
	}()

	var val, miss [3][]float64 // samples, and how far off each prediction was
	var models [3]predictor
	var scales [3][scaleBands][2]float64
	var mix [3][8][8]float64
	for i := range 3 {
		val[i] = slab[i*size : (i+1)*size]
		miss[i] = slab[(3+i)*size : (4+i)*size]
		initPredictor(&models[i], i)
		for q := range scaleBands {
			scales[i][q] = [2]float64{tables.bands[q] * 4, 2}
		}
		for b := range mix[i] {
			for s := range mix[i][b] {
				mix[i][b][s] = 1
			}
		}
	}
	encoding := c.out != nil
	for y := range h {
		for i := range 3 {
			padRow(val[i], stride, w, y)
			padRow(miss[i], stride, w, y)
		}
		at := (y+border)*stride + border
		pxRow := px[y*w*3:]
		for x := range w {
			pxBase := x * 3
			for i, channel := range channelOrder {
				v, m := val[i], &models[i]
				base := v[at-1]
				if y > 0 {
					base = (v[at-1] + v[at-stride]) / 2
				}
				f := &m.f
				f[0] = v[at-1] - base
				f[1] = v[at-stride-1] - base
				f[2] = v[at-stride+1] - base
				f[3] = v[at-2] - base
				f[4] = v[at-2*stride] - base
				f[5] = v[at-2*stride+1] - base
				f[6] = v[at-stride+2] - base
				f[7] = v[at-stride-2] - base
				f[8] = v[at-2*stride-1] - base
				n := 9
				for k := range 3 {
					if k == i {
						continue
					}
					o := val[k]
					oBase := o[at-1]
					if y > 0 {
						oBase = (o[at-1] + o[at-stride]) / 2
					}
					if k < i {
						f[n] = o[at] - oBase
						f[n+1] = o[at-stride-1] - oBase
						f[n+2] = o[at-stride+1] - oBase
						f[n+3] = o[at-1] - oBase
						n += 4
					} else {
						f[n] = o[at-1] - oBase
						f[n+1] = o[at-stride+1] - oBase
						n += 2
					}
				}
				mean := min(255.5, max(-0.5, base+m.predict()))

				// How wrong were we around here? That sets the spread.
				e := miss[i]
				near := (float64(2*(e[at-1]+e[at-stride])) + e[at-stride-1] + e[at-stride+1] + float64(0.5*(e[at-2]+e[at-2*stride]))) / 7
				if i > 0 {
					near = float64(near*0.7) + float64(miss[i-1][at]*0.4)
				}
				near += 0.3
				band := 0
				if near >= tables.bands[16] {
					band = 16
				}
				if near >= tables.bands[band+8] {
					band += 8
				}
				if near >= tables.bands[band+4] {
					band += 4
				}
				if near >= tables.bands[band+2] {
					band += 2
				}
				if near >= tables.bands[band+1] {
					band++
				}
				seen := &scales[i][band]
				spread := max(0.15, seen[0]/seen[1]/1.386)
				inv := 1 / spread
				sharp := 0
				for s := spread; s > 1 && sharp < 7; s /= 1.7 {
					sharp++
				}

				sample := 0
				if encoding {
					sample = int(pxRow[pxBase+channel])
				}
				lo, hi := 0, 256
				below, above := 0.0, 1.0
				mixCh := &mix[i]
				for b := range 8 {
					half := (lo + hi) >> 1
					split := float64(logistic(float64((float64(half)-0.5-mean)*inv))*0.9995) + float64(float64(half)*(0.0005/256))
					p := min(1-1e-4, max(1e-4, (above-split)/(above-below)))
					stretched := ln(p / (1 - p))
					weight := &mixCh[b][sharp]
					p = logistic(float64(*weight * stretched))
					scaled := min(65535, max(1, uint32(p*65536)))
					miss := -p
					var bitSet bool
					if encoding {
						bitSet = c.encodeBit(scaled, sample >= half)
					} else {
						bitSet = c.decodeBit(scaled)
					}
					if bitSet {
						lo, below = half, split
						miss = 1 - p
					} else {
						hi, above = half, split
					}
					*weight += float64(float64(miss*mixRate) * stretched)
				}
				pxRow[pxBase+channel] = byte(lo)

				actual := float64(lo)
				v[at] = actual
				off := math.Abs(actual - mean)
				e[at] = off
				seen[0] += off
				if seen[1]++; seen[1] > 60 {
					seen[0] /= 2
					seen[1] /= 2
				}
				m.learn(actual-base, 16/(float64(spread*spread)+1))
			}
			at++
		}
	}
}

// padRow extends the finished rows sideways and upwards, so that edge pixels
// have a full neighbourhood.
func padRow(v []float64, stride, w, y int) {
	row := v[(y+border)*stride:]
	if y == 0 {
		return
	}
	above := v[(y+border-1)*stride:]
	for p := range border {
		row[p] = above[border]
		above[border+w+p] = above[border+w-1]
	}
	if y == 1 {
		copy(v[(border-1)*stride:border*stride], above[:stride])
	}
}
