package ui

import (
	"fmt"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/art"
	"midnight-royale/internal/cell"
)

type Theme struct {
	Name, BG, Panel, Text, Muted, Accent, Hot, Good, Bad, Card, Ink string
}

func (m *Model) theme() Theme {
	t := Theme{"MIDNIGHT ROYALE", "#0D101C", "#1B1B2C", "#F3EDDE", "#ABA6B7", defaultAccent, "#BE94C9", "#94C9AA", "#E07A7A", "#F2EBD9", "#25243B"}
	if accent := m.activeAccent(); accent != "" {
		t.Accent = accent
	}
	return t
}

// collectionAccentActive reports whether the current screen carries the active
// collection's accent. Shared screens (opening, adult-content, settings) keep
// the default gold.
func (m *Model) collectionAccentActive() bool {
	switch m.Screen {
	case "collection", "select", "intro", "game":
		return true
	}
	return false
}

// activeAccent returns the accent for the active collection on collection
// screens, or "" to keep the screen's default gold accent.
func (m *Model) activeAccent() string {
	if !m.collectionAccentActive() {
		return ""
	}
	return collectionAccent(m.SelectedCollection)
}

// paint styles text. In a multi-line block every line is padded to the widest.
func paint(s, fg, bg string, bold bool) string {
	attr := cell.Attr(0)
	if bold {
		attr = cell.Bold
	}
	style := cell.Style(cell.Hex(fg), cell.Hex(bg), attr)
	if !strings.Contains(s, "\n") {
		return style + s + "\x1b[m"
	}
	w := 0
	for line := range strings.SplitSeq(s, "\n") {
		w = max(w, ansi.StringWidth(line))
	}
	var b strings.Builder
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(style + line + strings.Repeat(" ", w-ansi.StringWidth(line)) + "\x1b[m")
	}
	return b.String()
}

type Hit struct {
	ID         string
	X, Y, W, H int
}

func (h Hit) contains(x, y int) bool { return x >= h.X && x < h.X+h.W && y >= h.Y && y < h.Y+h.H }

// Canvas is one frame being composed. Everything is drawn into cells, so
// overlapping layers cost nothing, and String writes each cell once.
type Canvas struct {
	W, H    int
	Cells   []cell.Cell // W*H, row by row
	Hits    []Hit
	HoverID string
	scratch []cell.Cell
	pooled  *[]cell.Cell
}

var canvasCellPool = sync.Pool{New: func() any { return new([]cell.Cell) }}

func newCanvas(w, h int, bg string) *Canvas {
	n := w * h
	var cells []cell.Cell
	var pooled *[]cell.Cell
	if n > 0 && n <= 32768 {
		buf := canvasCellPool.Get().(*[]cell.Cell)
		if cap(*buf) >= n {
			cells = (*buf)[:n]
		} else {
			cells = make([]cell.Cell, n)
		}
		pooled = buf
	} else {
		cells = make([]cell.Cell, n)
	}
	c := &Canvas{W: w, H: h, Cells: cells, pooled: pooled}
	c.fill(0, 0, w, h, bg)
	return c
}

// release returns the canvas's cell backing slice to the pool after String()
// has copied the immutable output string. Callers that expose Canvas directly
// (e.g. tests calling m.render()) never call release and keep full ownership.
func (c *Canvas) release() {
	if c.pooled != nil {
		if cap(c.Cells) <= 32768 {
			*c.pooled = c.Cells[:0]
			canvasCellPool.Put(c.pooled)
		}
		c.pooled = nil
		c.Cells = nil
	}
}

func (c *Canvas) row(y int) []cell.Cell { return c.Cells[y*c.W : (y+1)*c.W] }

// fill paints a rectangle with a plain background.
func (c *Canvas) fill(x, y, w, h int, bg string) {
	c.fillColor(x, y, w, h, cell.Hex(bg))
}

func (c *Canvas) fillColor(x, y, w, h int, bg cell.Color) {
	x0, x1 := max(0, x), min(c.W, x+w)
	y0, y1 := max(0, y), min(c.H, y+h)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	blank := cell.Cell{Rune: ' ', BG: bg}
	first := c.row(y0)[x0:x1]
	first[0] = blank
	for filled := 1; filled < len(first); filled *= 2 {
		copy(first[filled:], first[:filled])
	}
	for yy := y0 + 1; yy < y1; yy++ {
		copy(c.row(yy)[x0:x1], first)
	}
}

// putStyled writes plain text with explicit colours directly into the canvas
// without allocating intermediate ANSI strings or parsing escapes back.
// Multi-line strings pad every line to the widest line, matching paint().
func (c *Canvas) putStyled(x, y int, s, fg, bg string, bold bool) {
	if x < 0 || x >= c.W {
		return
	}
	fgc, bgc := cell.Hex(fg), cell.Hex(bg)
	var attr cell.Attr
	if bold {
		attr = cell.Bold
	}
	if !strings.Contains(s, "\n") {
		if y >= 0 && y < c.H {
			cell.WritePlain(c.row(y)[x:], s, fgc, bgc, attr)
		}
		return
	}
	w := 0
	for line := range strings.SplitSeq(s, "\n") {
		w = max(w, cell.PlainWidth(line))
	}
	pad := cell.Cell{Rune: ' ', FG: fgc, BG: bgc, Attr: attr}
	for line := range strings.SplitSeq(s, "\n") {
		if y >= 0 && y < c.H {
			row := c.row(y)[x:]
			written := cell.WritePlain(row, line, fgc, bgc, attr)
			limit := min(w, len(row))
			for i := written; i < limit; i++ {
				row[i] = pad
			}
		}
		y++
	}
}

// putPadded writes s left-aligned and space-padded to width w directly into cells.
func (c *Canvas) putPadded(x, y, w int, s, fg, bg string, bold bool) {
	if x < 0 || x >= c.W || y < 0 || y >= c.H || w <= 0 {
		return
	}
	fgc, bgc := cell.Hex(fg), cell.Hex(bg)
	var attr cell.Attr
	if bold {
		attr = cell.Bold
	}
	row := c.row(y)[x:]
	written := cell.WritePlain(row, s, fgc, bgc, attr)
	limit := min(w, len(row))
	pad := cell.Cell{Rune: ' ', FG: fgc, BG: bgc, Attr: attr}
	for i := written; i < limit; i++ {
		row[i] = pad
	}
}

// putRepeat writes count copies of a single-width rune directly into cells.
func (c *Canvas) putRepeat(x, y int, r rune, count int, fg, bg string, bold bool) {
	if y < 0 || y >= c.H || count <= 0 || x >= c.W {
		return
	}
	x0 := max(0, x)
	x1 := min(c.W, x+count)
	if x0 >= x1 {
		return
	}
	var attr cell.Attr
	if bold {
		attr = cell.Bold
	}
	cl := cell.Cell{Rune: r, FG: cell.Hex(fg), BG: cell.Hex(bg), Attr: attr}
	dst := c.row(y)[x0:x1]
	dst[0] = cl
	for filled := 1; filled < len(dst); filled *= 2 {
		copy(dst[filled:], dst[:filled])
	}
}

func (c *Canvas) centerStyled(y int, s, fg, bg string, bold bool) {
	c.putStyled(max(0, (c.W-cell.PlainWidth(s))/2), y, s, fg, bg, bold)
}

// put draws styled text with its top left corner at x, y, clipped to the canvas.
func (c *Canvas) put(x, y int, s string) {
	if x < 0 || x >= c.W {
		return
	}
	for line := range strings.SplitSeq(s, "\n") {
		if y >= 0 && y < c.H {
			// All text is composed by the game itself; an escape sequence that is
			// not a colour ends the line instead of reaching the terminal.
			c.scratch, _ = cell.Append(c.scratch[:0], line)
			copy(c.row(y)[x:], c.scratch)
		}
		y++
	}
}

// art draws rows of a picture, starting at row from.
func (c *Canvas) art(x, y int, a *art.Art, from, rows int) {
	for i := max(0, -from, -y); i < min(rows, a.Height-from, c.H-y); i++ {
		a.Row(c.row(y + i)[x:], from+i)
	}
}

// blit copies the first rows of another canvas and its click targets.
func (c *Canvas) blit(x, y int, src *Canvas, rows int) {
	for i := range rows {
		copy(c.row(y + i)[x:], src.row(i))
	}
	for _, h := range src.Hits {
		if h.Y < rows {
			h.H = min(h.H, rows-h.Y)
			h.X += x
			h.Y += y
			c.Hits = append(c.Hits, h)
		}
	}
}

func (c *Canvas) text(x, y int, s string, t Theme) { c.putStyled(x, y, s, t.Text, t.BG, false) }
func (c *Canvas) center(y int, s string)           { c.put(max(0, (c.W-ansi.StringWidth(s))/2), y, s) }
func (c *Canvas) hit(id string, x, y, w, h int)    { c.Hits = append(c.Hits, Hit{id, x, y, w, h}) }
func (c *Canvas) button(x, y int, label, id string, focus bool, t Theme) {
	fg, bg := t.Accent, t.Panel
	if focus || c.HoverID == id {
		fg, bg = t.BG, t.Accent
	}
	w := cell.PlainWidth(label) + 2
	if y >= 0 && y < c.H && x >= 0 && x < c.W {
		fgc, bgc := cell.Hex(fg), cell.Hex(bg)
		row := c.row(y)[x:]
		row[0] = cell.Cell{Rune: ' ', FG: fgc, BG: bgc, Attr: cell.Bold}
		n := cell.WritePlain(row[1:], label, fgc, bgc, cell.Bold)
		if 1+n < len(row) {
			row[1+n] = cell.Cell{Rune: ' ', FG: fgc, BG: bgc, Attr: cell.Bold}
		}
	}
	c.hit(id, x, y, w, 1)
}

type borderSet struct{ tl, tr, bl, br, h, v string }

var (
	roundedBorder = borderSet{"╭", "╮", "╰", "╯", "─", "│"}
	asciiBorder   = borderSet{"+", "+", "+", "+", "-", "|"}
)

// box draws an empty panel with a border in the accent colour.
func (c *Canvas) box(x, y, w, h int, t Theme) {
	c.fill(x+1, y+1, w-2, h-2, t.Panel)
	c.putStyled(x, y, "╭", t.Accent, "", false)
	c.putRepeat(x+1, y, '─', max(0, w-2), t.Accent, "", false)
	c.putStyled(x+w-1, y, "╮", t.Accent, "", false)
	c.putStyled(x, y+h-1, "╰", t.Accent, "", false)
	c.putRepeat(x+1, y+h-1, '─', max(0, w-2), t.Accent, "", false)
	c.putStyled(x+w-1, y+h-1, "╯", t.Accent, "", false)
	for i := 1; i < h-1; i++ {
		c.putStyled(x, y+i, "│", t.Accent, "", false)
		c.putStyled(x+w-1, y+i, "│", t.Accent, "", false)
	}
}
func (c *Canvas) panel(x, y, w, h int, t Theme) {
	c.fill(x, y, w, h, t.Panel)
	c.box(x, y, w-2, h-2, t)
}

// Only scratch bytes are shared. String copies the finished frame before
// returning the buffer, so a previous View remains immutable during redraws.
var frameBuffers = sync.Pool{New: func() any { return new([]byte) }}

func (c *Canvas) String() string {
	// Artwork needs about 40 bytes per cell, text far less.
	buf := frameBuffers.Get().(*[]byte)
	out := (*buf)[:0]
	if cap(out) == 0 {
		out = make([]byte, 0, min(len(c.Cells)*24, 256<<10))
	}
	for y := range c.H {
		if y > 0 {
			out = append(out, '\n')
		}
		out = cell.AppendANSI(out, c.row(y))
	}
	frame := string(out)
	if cap(out) <= 512<<10 {
		*buf = out[:0]
		frameBuffers.Put(buf)
	}
	return frame
}

func (m *Model) sym(u, a string) string {
	if m.Config.ASCII {
		return a
	}
	return u
}
func num(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%d,%03d", n/1000, n%1000)
	}
	return fmt.Sprint(n)
}
