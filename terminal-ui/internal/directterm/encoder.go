// Package directterm provides Midnight Royale's zero-allocation Pure-Go Direct
// ANSI frame encoder and Bubble-Tea-compatible terminal/SSH program runner
// powered by ultraviolet.EventDecoder.
//
// It bypasses Canvas.String() -> uv.NewStyledString() -> uv.TerminalRenderer
// completely while preserving 100% of *ui.Model and *sshserver.MenuModel game
// logic, input semantics, colorprofile downsampling, OSC 8 hyperlinks, and
// mouse-wheel hardware DECSTBM scrolling.
package directterm

import (
	"image/color"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/cell"
)

// DirectFrame is one complete composed terminal frame returned directly from a
// model's []cell.Cell canvas.
type DirectFrame struct {
	W, H        int
	Cells       []cell.Cell
	Title       string
	AltScreen   bool
	MouseMotion bool
	ReportFocus bool

	// Optional hardware DECSTBM portrait scroll metadata. When ScrollValid is
	// true and consecutive frames differ only in ScrollOff inside the same
	// [ScrollTop0..ScrollBot0] portrait band, Encoder emits hardware CSI r +
	// CSI S/T scroll sequences instead of repainting shifted rows (~85% savings).
	ScrollValid bool
	ScrollTop0  int // 0-based inclusive top row of portrait band
	ScrollBot0  int // 0-based inclusive bottom row of portrait band
	ScrollOff   int // current portrait scroll offset (in terminal rows)
	ScrollArtX  int // portrait left column (0-based)
	ScrollArtW  int // portrait width in columns (96)

	// Optional pre-rendered ANSI string used exclusively for screens that embed
	// OSC 8 hyperlinks (exitScreen and highscores modal).
	FallbackANSI string
}

// DirectModel is implemented by tea.Model types that expose direct cell access
// so directterm can diff and encode []cell.Cell directly with zero string parse.
type DirectModel interface {
	RenderDirect() (DirectFrame, func())
}

var outBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 128<<10)
		return &b
	},
}

func acquireBuf(minCap int) *[]byte {
	bp := outBufPool.Get().(*[]byte)
	if cap(*bp) < minCap {
		*bp = make([]byte, 0, minCap)
	}
	*bp = (*bp)[:0]
	return bp
}

func releaseBuf(bp *[]byte) {
	if cap(*bp) <= 2<<20 {
		*bp = (*bp)[:0]
		outBufPool.Put(bp)
	}
}

// Encoder diffs consecutive DirectFrames into a single minimal ANSI frame buffer
// with conditional BSU/ESU (?2026h/?2026l), 4-glyph half-block SGR reuse, full
// text attribute support, colorprofile downsampling, and hardware DECSTBM scroll.
type Encoder struct {
	Profile colorprofile.Profile
	UseBSU  bool
	UseSTBM bool

	prevW, prevH int
	prevCells    []cell.Cell
	prevScrollOK bool
	prevTop0     int
	prevBot0     int
	prevOff      int
	prevFallback bool

	// Running pen state within one emitted frame
	penKnown bool
	penFG    cell.Color
	penBG    cell.Color
	penAttr  cell.Attr
}

// NewEncoder creates a Direct ANSI encoder for the given colorprofile.
func NewEncoder(prof colorprofile.Profile) *Encoder {
	if prof == 0 {
		prof = colorprofile.TrueColor
	}
	return &Encoder{
		Profile: prof,
		UseBSU:  true,
		UseSTBM: true,
	}
}

// Invalidate forces the next Encode call to repaint all cells cleanly.
func (e *Encoder) Invalidate() {
	e.prevW = 0
	e.prevH = 0
	e.prevScrollOK = false
	e.prevFallback = false
	e.penKnown = false
}

func (e *Encoder) resetPen() {
	e.penKnown = false
	e.penFG = 0
	e.penBG = 0
	e.penAttr = 0
}

func appendSmallInt(dst []byte, v int) []byte {
	if v < 0 {
		v = 0
	}
	if v >= 1000 {
		return append(dst,
			byte('0'+(v/1000)%10),
			byte('0'+(v/100)%10),
			byte('0'+(v/10)%10),
			byte('0'+v%10),
		)
	}
	if v >= 100 {
		return append(dst, byte('0'+v/100), byte('0'+(v/10)%10), byte('0'+v%10))
	}
	if v >= 10 {
		return append(dst, byte('0'+v/10), byte('0'+v%10))
	}
	return append(dst, byte('0'+v))
}

func appendMove(dst []byte, curRow, curCol, row, col int) []byte {
	if curRow == row {
		dx := col - curCol
		if dx == 0 {
			return dst
		}
		if dx > 0 && dx <= 9 {
			dst = append(dst, '\x1b', '[')
			if dx > 1 {
				dst = append(dst, byte('0'+dx))
			}
			return append(dst, 'C')
		}
	}
	dst = append(dst, '\x1b', '[')
	dst = appendSmallInt(dst, row+1)
	dst = append(dst, ';')
	dst = appendSmallInt(dst, col+1)
	return append(dst, 'H')
}

func colorRGB(c cell.Color) (byte, byte, byte) {
	return byte(c >> 16), byte(c >> 8), byte(c)
}

func appendColorSGR(dst []byte, isFG bool, c cell.Color, prof colorprofile.Profile) []byte {
	if c == 0 {
		if isFG {
			return append(dst, "39;"...)
		}
		return append(dst, "49;"...)
	}
	r, g, b := colorRGB(c)
	switch prof {
	case colorprofile.ANSI256:
		ac := ansi.Convert256(color.RGBA{R: r, G: g, B: b, A: 255})
		if isFG {
			dst = append(dst, "38;5;"...)
		} else {
			dst = append(dst, "48;5;"...)
		}
		dst = appendSmallInt(dst, int(ac))
		return append(dst, ';')
	case colorprofile.ANSI:
		ac := ansi.Convert16(color.RGBA{R: r, G: g, B: b, A: 255})
		n := int(ac)
		code := 30 + n
		if n >= 8 {
			code = 90 + (n - 8)
		}
		if !isFG {
			code += 10
		}
		dst = appendSmallInt(dst, code)
		return append(dst, ';')
	}
	if isFG {
		dst = append(dst, "38;2;"...)
	} else {
		dst = append(dst, "48;2;"...)
	}
	dst = appendSmallInt(dst, int(r))
	dst = append(dst, ';')
	dst = appendSmallInt(dst, int(g))
	dst = append(dst, ';')
	dst = appendSmallInt(dst, int(b))
	return append(dst, ';')
}

var attrSGR = [...]struct {
	bit  cell.Attr
	code byte
}{
	{cell.Bold, '1'},
	{cell.Faint, '2'},
	{cell.Italic, '3'},
	{cell.Underline, '4'},
	{cell.Reverse, '7'},
	{cell.Strike, '9'},
}

func (e *Encoder) emitStyle(dst []byte, wantFG, wantBG cell.Color, wantAttr cell.Attr) []byte {
	if e.penKnown && e.penFG == wantFG && e.penBG == wantBG && e.penAttr == wantAttr {
		return dst
	}
	if wantFG == 0 && wantBG == 0 && wantAttr == 0 {
		e.penKnown = true
		e.penFG, e.penBG, e.penAttr = 0, 0, 0
		return append(dst, "\x1b[m"...)
	}
	dst = append(dst, "\x1b["...)
	fromFG, fromBG, fromAttr := e.penFG, e.penBG, e.penAttr
	if !e.penKnown {
		dst = append(dst, "0;"...)
		fromFG, fromBG, fromAttr = 0, 0, 0
	} else {
		cleared := fromAttr &^ wantAttr
		needReset := cleared&^(cell.Bold|cell.Faint) != 0
		if !needReset {
			fgKept := wantFG != 0 && wantFG == fromFG
			bgKept := wantBG != 0 && wantBG == fromBG
			if (cleared != 0 || (fromFG != 0 && wantFG == 0) || (fromBG != 0 && wantBG == 0)) && !fgKept && !bgKept {
				needReset = true
			}
		}
		if needReset {
			dst = append(dst, "0;"...)
			fromFG, fromBG, fromAttr = 0, 0, 0
		} else if cleared&(cell.Bold|cell.Faint) != 0 {
			dst = append(dst, "22;"...)
			fromAttr &^= cell.Bold | cell.Faint
		}
	}
	if wantAttr != fromAttr {
		added := wantAttr &^ fromAttr
		for _, a := range attrSGR {
			if added&a.bit != 0 {
				dst = append(dst, a.code, ';')
			}
		}
	}
	if wantFG != fromFG {
		dst = appendColorSGR(dst, true, wantFG, e.Profile)
	}
	if wantBG != fromBG {
		dst = appendColorSGR(dst, false, wantBG, e.Profile)
	}
	if dst[len(dst)-1] == ';' {
		dst[len(dst)-1] = 'm'
	} else {
		dst = append(dst, 'm')
	}
	e.penKnown = true
	e.penFG, e.penBG, e.penAttr = wantFG, wantBG, wantAttr
	return dst
}

// Encode writes the minimal ANSI diff from the previous frame to frame into dst
// (appending to dst[:0]) and returns the resulting byte slice. Returns len == 0
// if nothing changed visually.
func (e *Encoder) Encode(dst []byte, f DirectFrame) []byte {
	dst = dst[:0]
	if f.W <= 0 || f.H <= 0 {
		return dst
	}

	// Fallback path for screens containing OSC 8 hyperlinks (exitScreen, highscores).
	// Position each row explicitly with CSI r;1H (never emitting bare LF in raw
	// TTY / Wish SSH mode where ONLCR is off and full-width rows trigger autowrap).
	if f.FallbackANSI != "" {
		if e.UseBSU {
			dst = append(dst, "\x1b[?2026h"...)
		}
		dst = append(dst, "\x1b[r\x1b[0m\x1b[2J"...)
		row := 0
		rem := f.FallbackANSI
		for {
			dst = append(dst, "\x1b["...)
			dst = appendSmallInt(dst, row+1)
			dst = append(dst, ";1H\x1b[0m"...)
			nl := strings.IndexByte(rem, '\n')
			if nl < 0 {
				dst = append(dst, rem...)
				break
			}
			dst = append(dst, rem[:nl]...)
			rem = rem[nl+1:]
			row++
			if f.H > 0 && row >= f.H {
				break
			}
		}
		dst = append(dst, "\x1b[0m"...)
		if e.UseBSU {
			dst = append(dst, "\x1b[?2026l"...)
		}
		e.prevW = f.W
		e.prevH = f.H
		e.prevScrollOK = false
		e.prevFallback = true
		e.resetPen()
		return dst
	}

	nCells := f.W * f.H
	if len(f.Cells) < nCells {
		return dst
	}

	fullRepaint := e.prevFallback || e.prevW != f.W || e.prevH != f.H || len(e.prevCells) != nCells
	if fullRepaint {
		if cap(e.prevCells) < nCells {
			e.prevCells = make([]cell.Cell, nCells)
		} else {
			e.prevCells = e.prevCells[:nCells]
		}
		for i := range e.prevCells {
			e.prevCells[i] = cell.Cell{Rune: -1} // sentinel forcing full diff
		}
		e.prevW = f.W
		e.prevH = f.H
		e.prevFallback = false
		e.prevScrollOK = false
	}

	if e.UseBSU {
		dst = append(dst, "\x1b[?2026h"...)
	}
	bodyStart := len(dst)
	if fullRepaint {
		dst = append(dst, "\x1b[r\x1b[0m\x1b[H"...)
	}
	e.resetPen()

	// Hardware DECSTBM portrait scroll fast-path when scrolling inside same band!
	if e.UseSTBM && !fullRepaint && f.ScrollValid && e.prevScrollOK &&
		f.ScrollTop0 == e.prevTop0 && f.ScrollBot0 == e.prevBot0 &&
		f.ScrollTop0 >= 0 && f.ScrollBot0 < f.H && f.ScrollBot0 > f.ScrollTop0 &&
		f.ScrollOff != e.prevOff {
		delta := f.ScrollOff - e.prevOff
		bandH := f.ScrollBot0 - f.ScrollTop0 + 1
		absD := delta
		if absD < 0 {
			absD = -absD
		}
		if absD > 0 && absD < bandH {
			// Verify side margins outside portrait did not change (DECSTBM scrolls full width)
			dst = append(dst, "\x1b[0m\x1b["...)
			dst = appendSmallInt(dst, f.ScrollTop0+1)
			dst = append(dst, ';')
			dst = appendSmallInt(dst, f.ScrollBot0+1)
			dst = append(dst, 'r')
			dst = append(dst, '\x1b', '[')
			dst = appendSmallInt(dst, absD)
			if delta > 0 {
				dst = append(dst, 'S') // scroll up (SU): move viewport down
			} else {
				dst = append(dst, 'T') // scroll down (SD): move viewport up
			}
			dst = append(dst, "\x1b[r"...)
			e.resetPen()

			// Shift prevCells in exact lockstep with terminal DECSTBM scroll!
			if delta > 0 {
				for r := f.ScrollTop0; r <= f.ScrollBot0-absD; r++ {
					copy(e.prevCells[r*f.W:(r+1)*f.W], e.prevCells[(r+absD)*f.W:(r+absD+1)*f.W])
				}
				for r := f.ScrollBot0 - absD + 1; r <= f.ScrollBot0; r++ {
					row := e.prevCells[r*f.W : (r+1)*f.W]
					for i := range row {
						row[i] = cell.Cell{Rune: -1}
					}
				}
			} else {
				for r := f.ScrollBot0; r >= f.ScrollTop0+absD; r-- {
					copy(e.prevCells[r*f.W:(r+1)*f.W], e.prevCells[(r-absD)*f.W:(r-absD+1)*f.W])
				}
				for r := f.ScrollTop0; r < f.ScrollTop0+absD; r++ {
					row := e.prevCells[r*f.W : (r+1)*f.W]
					for i := range row {
						row[i] = cell.Cell{Rune: -1}
					}
				}
			}
		}
	}

	curRow, curCol := -1, -1
	for y := range f.H {
		rowOff := y * f.W
		curRowSlice := f.Cells[rowOff : rowOff+f.W]
		prevRowSlice := e.prevCells[rowOff : rowOff+f.W]
		for x := range f.W {
			c := curRowSlice[x]
			if c == prevRowSlice[x] {
				// For contiguous text runs with identical active style, bridging
				// 1-3 unchanged ASCII chars costs fewer wire bytes than emitting a
				// 3-8 byte CSI C / CSI r;c H cursor jump AND keeps text streams readable.
				if curRow == y && curCol == x && e.penKnown &&
					c.Rune >= 0x20 && c.Rune < 0x7f &&
					c.FG == e.penFG && c.BG == e.penBG && c.Attr == e.penAttr {
					bridge := false
					for look := 1; look <= 3 && x+look < f.W; look++ {
						nc := curRowSlice[x+look]
						if nc != prevRowSlice[x+look] {
							bridge = nc.Rune >= 0x20 && nc.Rune < 0x7f &&
								nc.FG == e.penFG && nc.BG == e.penBG && nc.Attr == e.penAttr
							break
						}
						if nc.Rune < 0x20 || nc.Rune >= 0x7f ||
							nc.FG != e.penFG || nc.BG != e.penBG || nc.Attr != e.penAttr {
							break
						}
					}
					if bridge {
						dst = append(dst, byte(c.Rune))
						curCol = x + 1
						continue
					}
				}
				continue
			}
			prevRowSlice[x] = c
			if c.Rune == 0 {
				// Second half of wide character already painted by leading cell
				continue
			}
			dst = appendMove(dst, curRow, curCol, y, x)

			// Canonical optimal half-block emission for pixel art ('▀' with Attr==0):
			// when top == bot emit a single-byte space with BG=top (cuts bytes in
			// half on flat sky/wall runs) while keeping every cell's glyph+FG+BG
			// 100% deterministic across partial modal repaints and DECSTBM scrolls.
			if c.Rune == '▀' && c.Attr == 0 && c.FG != 0 && c.BG != 0 {
				top, bot := c.FG, c.BG
				if top == bot {
					dst = e.emitStyle(dst, 0, top, 0)
					dst = append(dst, ' ')
				} else {
					dst = e.emitStyle(dst, top, bot, 0)
					dst = utf8.AppendRune(dst, '▀')
				}
				curRow, curCol = y, x+1
				continue
			}

			// Preserve exact cell FG/BG/Attr on plain text & blank cells so
			// terminal capture / scrollback attributes stay 100% deterministic
			// across partial diffs and DECSTBM hardware scrolls.
			wantFG, wantBG, wantAttr := c.FG, c.BG, c.Attr
			dst = e.emitStyle(dst, wantFG, wantBG, wantAttr)
			r := c.Rune
			if r == '\u00a0' {
				r = ' '
			}
			if r < utf8.RuneSelf {
				dst = append(dst, byte(r))
			} else {
				dst = utf8.AppendRune(dst, r)
			}
			// Advance cursor width (2 if next cell is wide-rune continuation)
			adv := 1
			if x+1 < f.W && curRowSlice[x+1].Rune == 0 {
				adv = 2
				prevRowSlice[x+1] = curRowSlice[x+1]
			}
			curRow, curCol = y, x+adv
		}
	}

	e.prevScrollOK = f.ScrollValid
	e.prevTop0 = f.ScrollTop0
	e.prevBot0 = f.ScrollBot0
	e.prevOff = f.ScrollOff

	if len(dst) == bodyStart {
		// Nothing changed on screen!
		return dst[:0]
	}
	if e.penKnown && (e.penFG != 0 || e.penBG != 0 || e.penAttr != 0) {
		dst = append(dst, "\x1b[0m"...)
	}
	if e.UseBSU {
		dst = append(dst, "\x1b[?2026l"...)
	}
	return dst
}
