// Package introanim renders Midnight Royale's animated cyberpunk opening screen
// onto half-block TrueColor terminal cells.
//
// All motion is driven strictly by elapsed seconds on a 120 BPM clock so slow
// terminals or SSH links can drop frames without stretching choreography.
// Callers may reuse a single Renderer across frames to avoid per-frame pixel
// and cell slice allocations.
package introanim

import (
	"math"
	"math/rand/v2"
	"unicode/utf8"

	"midnight-royale/internal/cell"
)

const (
	// FPS is the target frame rate for the live opening choreography.
	FPS = 30
	// MaxWidth and MaxHeight clamp the centered composition on large terminals.
	MaxWidth  = 160
	MaxHeight = 54
	// SettledTime is the canonical elapsed time (on-beat after the 3s reveal)
	// used for Reduced Motion and static snapshots.
	SettledTime = 3.5
)

// Options controls visual fallbacks and focus rendering for one opening frame.
type Options struct {
	// ASCII substitutes ASCII panel borders, arrows, and credit marks while
	// preserving Unicode half-block artwork cells.
	ASCII bool
	// ButtonFocused renders the ENTER THE NIGHT button with its active pulsing
	// gold highlight (true by default). When false (e.g. F1: Help holds focus),
	// the button renders in a visibly unfocused style while keeping its panel.
	ButtonFocused bool
	// SkipPrompt omits the opening screen's ENTER THE NIGHT panel so callers
	// such as the farewell screen can composite their own panel directly over
	// the settled neon backdrop without drawing the opening prompt beneath it.
	SkipPrompt bool
}

// Layout reports the centered composition bounds and interactive prompt
// geometry in terminal cell coordinates.
type Layout struct {
	OffsetX, OffsetY int
	Width, Height    int
	PanelLeft        int
	PanelTop         int
	PanelRight       int
	PanelBottom      int
	ButtonX          int
	ButtonY          int
	ButtonW          int
	PromptVisible    bool
}

// Renderer owns reusable pixel and cell scratch buffers so 30 FPS rendering
// performs near-zero per-frame heap allocations.
type Renderer struct {
	pixels []cell.Color
	cells  []cell.Cell
}

// Work in square pixels, then pack two scanlines into each terminal cell.
type screen struct {
	w, h   int
	pixels []cell.Color
}

var (
	night  = cell.Hex("#0D101C")
	cyan   = cell.Hex("#38DCE8")
	pink   = cell.Hex("#FA59BA")
	violet = cell.Hex("#9474ED")
	gold   = cell.Hex("#DDB979")
	ice    = cell.Hex("#D4FFFF")

	rainColors = [3]cell.Color{pink, cyan, violet}
	starColors = [4]cell.Color{violet, cyan, pink, ice}

	chromePinpoints = [6][2]int{{-37, 14}, {31, 33}, {10, 14}, {-26, 33}, {-7, 4}, {36, 14}}
)

func clamp(v float64) float64 { return min(1, max(0, v)) }

func smooth(v float64) float64 { v = clamp(v); return v * v * (3 - 2*v) }

func mix(a, b cell.Color, t float64) cell.Color {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	r := byte(float64(a>>16&255) + (float64(b>>16&255)-float64(a>>16&255))*t + 0.5)
	g := byte(float64(a>>8&255) + (float64(b>>8&255)-float64(a>>8&255))*t + 0.5)
	bl := byte(float64(a&255) + (float64(b&255)-float64(a&255))*t + 0.5)
	return cell.RGB(r, g, bl)
}

func (s screen) dot(x, y int, c cell.Color) {
	if x >= 0 && y >= 0 && x < s.w && y < s.h {
		s.pixels[y*s.w+x] = c
	}
}

func (s screen) line(x, y, u, v int, c cell.Color) {
	steps := max(1, abs(u-x), abs(v-y))
	for i := 0; i <= steps; i++ {
		s.dot(x+(u-x)*i/steps, y+(v-y)*i/steps, c)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func (s screen) packCells(out []cell.Cell) {
	w := s.w
	rows := s.h / 2
	for y := range rows {
		topRow := s.pixels[2*y*w : (2*y+1)*w]
		botRow := s.pixels[(2*y+1)*w : (2*y+2)*w]
		dstRow := out[y*w : (y+1)*w]
		for x := range w {
			a, b := topRow[x], botRow[x]
			r := '▀'
			if a == b {
				r = ' '
			}
			dstRow[x] = cell.Cell{Rune: r, FG: a, BG: b}
		}
	}
}

// ComputeLayout computes the exact centered composition and prompt bounds for a
// terminal of size termW x termH at elapsed time t without rendering pixels.
func ComputeLayout(termW, termH int, t float64) Layout {
	cw, ch := min(termW, MaxWidth), min(termH, MaxHeight)
	ox, oy := (termW-cw)/2, (termH-ch)/2
	sh := 2 * ch
	topPx := (sh - 70) / 3
	horizon := topPx + 52
	firstRow := horizon/2 + 1
	available := ch - firstRow
	height := min(8, available-1)
	pTop := firstRow + (available-height)/2
	pBottom := pTop + height - 1
	pLeft, pRight := cw/2-26, cw/2+26
	btnLabel := "  E N T E R   T H E   N I G H T  "
	btnW := len(btnLabel)
	btnX := cw/2 - btnW/2
	btnY := pTop + 2
	return Layout{
		OffsetX:       ox,
		OffsetY:       oy,
		Width:         cw,
		Height:        ch,
		PanelLeft:     ox + pLeft,
		PanelTop:      oy + pTop,
		PanelRight:    ox + pRight,
		PanelBottom:   oy + pBottom,
		ButtonX:       ox + btnX,
		ButtonY:       oy + btnY,
		ButtonW:       btnW,
		PromptVisible: t > 2.8,
	}
}

// Frame renders one composition of size w x h at elapsed seconds t and returns
// a slice backed by r's internal buffer (valid until the next call on r).
func (r *Renderer) Frame(w, h int, t float64, opts Options) ([]cell.Cell, Layout) {
	if w < 1 || h < 1 {
		return nil, Layout{}
	}
	if t < 0 {
		t = 0
	}
	pxCount := w * h * 2
	if cap(r.pixels) < pxCount {
		r.pixels = make([]cell.Color, pxCount)
	} else {
		r.pixels = r.pixels[:pxCount]
		clear(r.pixels)
	}
	cellCount := w * h
	if cap(r.cells) < cellCount {
		r.cells = make([]cell.Cell, cellCount)
	} else {
		r.cells = r.cells[:cellCount]
	}

	s := screen{w: w, h: 2 * h, pixels: r.pixels}
	// The theme moves at 120 BPM. All motion follows elapsed time so slow
	// terminals can drop frames without stretching the choreography.
	beat := t * 2
	pulse := math.Exp(-5 * (beat - math.Floor(beat)))
	rise := smooth((t - 1.05) / .85)
	cx := w / 2
	top := (s.h - 70) / 3
	horizon := top + 52
	s.landscape(t, rise, pulse, horizon)
	s.stars(t, rise, horizon)
	if t < 1.85 {
		s.prism(t, pulse)
	}
	s.crown(cx, int(math.Round(float64(h-5)*(1-rise)+float64(top+2)*rise)), t, rise, pulse)
	if t > 1.58 {
		s.word("MIDNIGHT", top+14, t-1.58, false)
		s.word("ROYALE", top+33, t-2.05, true)
	}
	if t > 3 {
		// Pinpoint highlights on alternating edges of the chrome.
		for i, pt := range chromePinpoints {
			phase := math.Mod(t-3, 6) - float64(i) - .28
			if b := 1 - math.Abs(phase)*4; b > 0 {
				x, y := cx+pt[0], top+pt[1]
				for n := -3; n <= 3; n++ {
					k := b * float64(4-abs(n)) * .29
					if abs(n) < 3 {
						s.light(x+n, y, k)
					}
					s.light(x, y+n, k)
				}
			}
		}
	}
	out := r.cells
	s.packCells(out)
	if t < 2.5 {
		s.rain(out, t)
	}
	if t > 2.8 && !opts.SkipPrompt {
		s.prompt(out, t, horizon/2+1, pulse, opts)
	}
	return out, ComputeLayout(w, h, t)
}

// RenderInto composites the centered opening frame directly into a terminal
// cell buffer of size termW x termH (row-major, assumed filled with night BG).
func (r *Renderer) RenderInto(dst []cell.Cell, termW, termH int, t float64, opts Options) Layout {
	if termW < 1 || termH < 1 || len(dst) < termW*termH {
		return Layout{}
	}
	cw, ch := min(termW, MaxWidth), min(termH, MaxHeight)
	cells, _ := r.Frame(cw, ch, t, opts)
	layout := ComputeLayout(termW, termH, t)
	for y := range ch {
		srcRow := cells[y*cw : (y+1)*cw]
		dstStart := (layout.OffsetY+y)*termW + layout.OffsetX
		copy(dst[dstStart:dstStart+cw], srcRow)
	}
	return layout
}

func (s screen) light(x, y int, b float64) {
	if x < 0 || y < 0 || x >= s.w || y >= s.h {
		return
	}
	i := y*s.w + x
	s.pixels[i] = mix(s.pixels[i], ice, b)
}

// Short streams at the edge of the tunnel dissolve as the title settles.
func (s screen) rain(out []cell.Cell, t float64) {
	const digits = "0123456789ABCDEF"
	var rainPCG rand.PCG
	rainPCG.Seed(37, 21)
	rng := rand.New(&rainPCG)
	for x := 1; x < s.w; x += 2 + rng.IntN(4) {
		speed := 14 + rng.IntN(20)
		head := (int(t*float64(speed)) + rng.IntN(s.h)) % (s.h/2 + 14)
		length := 5 + rng.IntN(10)
		color := rainColors[rng.IntN(3)]
		opacity := smooth((2.5-t)/.85) * smooth(float64(abs(x-s.w/2)-24)/18)
		for i := 0; i < length; i++ {
			y := head - i
			if y < 0 || y >= s.h/2 || opacity == 0 {
				continue
			}
			pos := y*s.w + x
			if out[pos].Rune != ' ' {
				continue
			}
			glyph := digits[(pos*11+x*y+int(t*8))%len(digits)]
			c := mix(night, color, .55*(1-float64(i)/float64(length)))
			if i == 0 {
				c = ice
			}
			out[pos].Rune = rune(glyph)
			out[pos].FG = mix(out[pos].BG, c, opacity)
		}
	}
}

func (s screen) prompt(out []cell.Cell, t float64, firstRow int, pulse float64, opts Options) {
	fade := smooth((t - 2.8) / .35)
	// Center the panel between the horizon and the bottom of the screen.
	// Keep one row of padding around the controls even at 100 x 35.
	available := s.h/2 - firstRow
	height := min(8, available-1)
	if height < 5 {
		return
	}
	top := firstRow + (available-height)/2
	bottom := top + height - 1
	row := top + 2
	left, right := s.w/2-26, s.w/2+26
	if left < 0 || right >= s.w || top < 0 || bottom >= s.h/2 {
		return
	}
	purple := cell.Hex("#1C1134")
	tl, tr, bl, br, vt, hz := '╭', '╮', '╰', '╯', '│', '─'
	if opts.ASCII {
		tl, tr, bl, br, vt, hz = '+', '+', '+', '+', '|', '-'
	}
	for y := top; y <= bottom; y++ {
		tint := mix(cell.Hex("#FFE4A0"), cell.Hex("#CE974E"), float64(y-top)/float64(height-1))
		for x := left; x <= right; x++ {
			i := y*s.w + x
			c := &out[i]
			c.FG = mix(c.FG, purple, .82*fade)
			c.BG = mix(c.BG, purple, .82*fade)
			var edge rune
			switch {
			case y == top && x == left:
				edge = tl
			case y == top && x == right:
				edge = tr
			case y == bottom && x == left:
				edge = bl
			case y == bottom && x == right:
				edge = br
			case x == left || x == right:
				edge = vt
			case y == top || y == bottom:
				edge = hz
			default:
				continue
			}
			c.Rune = edge
			c.FG = mix(c.BG, tint, fade)
		}
	}
	write := func(y int, text string, fg, bg cell.Color) {
		nRunes := utf8.RuneCountInString(text)
		i := y*s.w + s.w/2 - nRunes/2
		j := 0
		for _, g := range text {
			if g != ' ' && y == row && t-2.8 < float64(j)*.012 {
				g = rune("0123456789ABCDEF"[(j*7+int(t*24))%16])
			}
			out[i+j] = cell.Cell{Rune: g, FG: mix(night, fg, fade), BG: mix(night, bg, fade), Attr: cell.Bold}
			j++
		}
	}
	btnFG := night
	btnBG := mix(gold, cell.Hex("#FFF1BA"), .25+.7*pulse)
	if !opts.ButtonFocused {
		// Unfocused state when keyboard focus moves to F1: Help: visibly
		// distinct dark-gold outline inside the same panel footprint.
		btnFG = gold
		btnBG = cell.Hex("#281A45")
	}
	write(row, "  E N T E R   T H E   N I G H T  ", btnFG, btnBG)
	arrowL, arrowR := '›', '‹'
	if opts.ASCII {
		arrowL, arrowR = '>', '<'
	}
	arrowScale := 1.0
	if !opts.ButtonFocused {
		arrowScale = 0.35
	}
	for side := -1; side <= 1; side += 2 {
		for n := 0; n < 3; n++ {
			x := s.w/2 + side*(19+2*n)
			r := arrowL
			if side == 1 {
				r = arrowR
			}
			arrow := &out[row*s.w+x]
			arrow.Rune, arrow.Attr = r, cell.Bold
			arrow.FG = mix(arrow.BG, ice, fade*arrowScale*(.58+.4*math.Cos(2*math.Pi*t+float64(n)*1.4)))
		}
	}
	credit := "  ░▒▓  0xNorin.app  ▓▒░  "
	if opts.ASCII {
		credit = "  :::  0xNorin.app  :::  "
	}
	write(bottom-2, credit, cell.Hex("#AC91E5"), purple)
}
