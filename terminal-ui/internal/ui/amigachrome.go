package ui

import (
	"midnight-royale/internal/cell"
)

// Pass 6B: Amiga / Deluxe Paint UI Chrome & Modal Kit.
// Frames standard crisp, copyable terminal text with beveled mahogany/brass
// borders, specular brass corner rivets, soft drop shadows, 3D beveled buttons,
// and tactile Settings switches & meters. Falls back cleanly to plain ASCII
// whenever c.ASCII is true.

var (
	amigaBrassSpec  = cell.Hex("#FFF2BC") // bright specular brass corner rivet
	amigaBrassTop   = cell.Hex("#F0CA74") // illuminated top rail
	amigaBrassLeft  = cell.Hex("#DFB25E") // left side bevel
	amigaBrassRight = cell.Hex("#B6883C") // shaded right side bevel
	amigaBrassBot   = cell.Hex("#A87E38") // shaded bottom bevel
	amigaWoodTop    = cell.Hex("#5C2A1E") // warm mahogany top bevel BG
	amigaWoodLeft   = cell.Hex("#4E241A") // mahogany left BG
	amigaWoodRight  = cell.Hex("#381A15") // mahogany right shadow BG
	amigaWoodBot    = cell.Hex("#2C1412") // mahogany bottom shadow BG
	amigaShadowBG   = cell.Hex("#07060F") // soft obsidian drop shadow
	amigaPanelTop   = cell.Hex("#221C36") // subtle copper-plum header band
	amigaBtnBg      = cell.Hex("#2C2440") // unfocused 3D slate-plum button face
	amigaBtnHi      = cell.Hex("#6C5886") // unfocused left bevel highlight
	amigaBtnSh      = cell.Hex("#130E20") // unfocused right bevel shadow
	amigaBtnFocHi   = cell.Hex("#FFF6C4") // focused specular gold highlight
	amigaBtnFocSh   = cell.Hex("#9B6F2A") // focused bronze shadow
	amigaOnBG       = cell.Hex("#225E48") // tactile ON switch emerald face
	amigaOnFG       = cell.Hex("#E8FFF4")
	amigaOnHi       = cell.Hex("#78DFB4")
	amigaOnSh       = cell.Hex("#113428")
)

// drawAmigaBox paints a beveled mahogany & antique-brass frame using the
// standard rounded box glyphs so structural frame invariants stay intact while
// adding truecolor Amiga lighting, specular rivets, and a soft 1-cell shadow.
func (c *Canvas) drawAmigaBox(x, y, w, h int, t Theme) {
	if w < 2 || h < 2 {
		return
	}
	if c.ASCII {
		c.fill(x+1, y+1, w-2, h-2, t.Panel)
		c.putStyled(x, y, "+", t.Accent, "", false)
		c.putRepeat(x+1, y, '-', max(0, w-2), t.Accent, "", false)
		c.putStyled(x+w-1, y, "+", t.Accent, "", false)
		c.putStyled(x, y+h-1, "+", t.Accent, "", false)
		c.putRepeat(x+1, y+h-1, '-', max(0, w-2), t.Accent, "", false)
		c.putStyled(x+w-1, y+h-1, "+", t.Accent, "", false)
		for i := 1; i < h-1; i++ {
			c.putStyled(x, y+i, "|", t.Accent, "", false)
			c.putStyled(x+w-1, y+i, "|", t.Accent, "", false)
		}
		return
	}

	// Fill interior with crisp panel colour (keeps all existing interior text
	// colours/backgrounds 100% consistent and sharp).
	c.fill(x+1, y+1, w-2, h-2, t.Panel)

	setCell := func(xx, yy int, cl cell.Cell) {
		if yy >= 0 && yy < c.H && xx >= 0 && xx < c.W {
			c.row(yy)[xx] = cl
		}
	}

	// Subtle 1-cell drop shadow along right and bottom edges.
	for i := 1; i <= h; i++ {
		setCell(x+w, y+i, cell.Cell{Rune: ' ', BG: amigaShadowBG})
	}
	for i := 1; i < w; i++ {
		setCell(x+i, y+h, cell.Cell{Rune: ' ', BG: amigaShadowBG})
	}

	// Top rail: bright brass on warm mahogany with specular rivets near corners.
	setCell(x, y, cell.Cell{Rune: '╭', FG: amigaBrassSpec, BG: amigaWoodTop, Attr: cell.Bold})
	for i := 1; i < w-1; i++ {
		fg := amigaBrassTop
		var attr cell.Attr
		if i == 2 || i == w-3 {
			fg = amigaBrassSpec
			attr = cell.Bold
		}
		setCell(x+i, y, cell.Cell{Rune: '─', FG: fg, BG: amigaWoodTop, Attr: attr})
	}
	setCell(x+w-1, y, cell.Cell{Rune: '╮', FG: amigaBrassSpec, BG: amigaWoodTop, Attr: cell.Bold})

	// Left & right mahogany bevel rails (lit from top-left).
	for i := 1; i < h-1; i++ {
		setCell(x, y+i, cell.Cell{Rune: '│', FG: amigaBrassLeft, BG: amigaWoodLeft})
		setCell(x+w-1, y+i, cell.Cell{Rune: '│', FG: amigaBrassRight, BG: amigaWoodRight})
	}

	// Bottom rail: deeper antique bronze on dark mahogany shadow.
	setCell(x, y+h-1, cell.Cell{Rune: '╰', FG: amigaBrassLeft, BG: amigaWoodBot})
	for i := 1; i < w-1; i++ {
		fg := amigaBrassBot
		if i == 2 || i == w-3 {
			fg = amigaBrassTop
		}
		setCell(x+i, y+h-1, cell.Cell{Rune: '─', FG: fg, BG: amigaWoodBot})
	}
	setCell(x+w-1, y+h-1, cell.Cell{Rune: '╯', FG: amigaBrassRight, BG: amigaWoodBot})
}

// drawAmigaPanel mirrors Canvas.panel's exact inner box geometry (x, y, w-2, h-2)
// with a deep obsidian drop shadow in the outer right/bottom margin.
func (c *Canvas) drawAmigaPanel(x, y, w, h int, t Theme) {
	if c.ASCII {
		c.fill(x, y, w, h, t.Panel)
		c.drawAmigaBox(x, y, w-2, h-2, t)
		return
	}
	c.fillColor(x, y, w, h, amigaShadowBG)
	c.drawAmigaBox(x, y, w-2, h-2, t)
}

// drawAmigaButton renders a 3D beveled Amiga button occupying the exact same
// width (PlainWidth(label) + 2) as the legacy button so every centered row,
// modal, and hit target keeps pixel-exact alignment.
func (c *Canvas) drawAmigaButton(x, y int, label, id string, focus bool, t Theme) {
	w := cell.PlainWidth(label) + 2
	active := focus || c.HoverID == id
	if c.ASCII {
		fg, bg := t.Accent, t.Panel
		if active {
			fg, bg = t.BG, t.Accent
		}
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
		return
	}

	if y >= 0 && y < c.H && x >= 0 && x < c.W {
		surroundBG := cell.Hex(t.BG)
		if c.row(y)[x].BG != 0 {
			surroundBG = c.row(y)[x].BG
		}
		var fgc, bgc, hiC, shC cell.Color
		if active {
			fgc = cell.Hex(t.BG)
			bgc = cell.Hex(t.Accent)
			hiC = amigaBtnFocHi
			shC = amigaBtnFocSh
		} else {
			fgc = cell.Hex(t.Accent)
			bgc = amigaBtnBg
			hiC = amigaBtnHi
			shC = amigaBtnSh
		}
		row := c.row(y)[x:]
		row[0] = cell.Cell{Rune: '▐', FG: hiC, BG: surroundBG}
		n := cell.WritePlain(row[1:], label, fgc, bgc, cell.Bold)
		if 1+n < len(row) {
			row[1+n] = cell.Cell{Rune: '▌', FG: shC, BG: surroundBG}
		}
	}
	c.hit(id, x, y, w, 1)
}

// drawAmigaTogglePill draws a compact tactile 3D ON/OFF status badge in Settings.
func (c *Canvas) drawAmigaTogglePill(x, y int, on bool, t Theme) {
	if y < 0 || y >= c.H || x < 0 || x+5 > c.W {
		return
	}
	if c.ASCII {
		txt := "[OFF]"
		fg := t.Muted
		if on {
			txt = "[ON] "
			fg = t.Good
		}
		c.putStyled(x, y, txt, fg, t.Panel, on)
		return
	}
	surround := cell.Hex(t.Panel)
	row := c.row(y)[x:]
	if on {
		row[0] = cell.Cell{Rune: '▐', FG: amigaOnHi, BG: surround}
		cell.WritePlain(row[1:], "ON ", amigaOnFG, amigaOnBG, cell.Bold)
		row[4] = cell.Cell{Rune: '▌', FG: amigaOnSh, BG: surround}
	} else {
		row[0] = cell.Cell{Rune: '▐', FG: amigaBtnHi, BG: surround}
		cell.WritePlain(row[1:], "OFF", cell.Hex(t.Muted), amigaBtnBg, 0)
		row[4] = cell.Cell{Rune: '▌', FG: amigaBtnSh, BG: surround}
	}
}

// drawAmigaBadgePill draws a compact tactile 3D status pill (e.g. NORMAL/SPARSAM/FULL/OFF).
func (c *Canvas) drawAmigaBadgePill(x, y int, text string, active bool, t Theme) {
	w := cell.PlainWidth(text) + 2
	if y < 0 || y >= c.H || x < 0 || x+w > c.W {
		return
	}
	if c.ASCII {
		fg := t.Muted
		if active {
			fg = t.Accent
		}
		c.putStyled(x, y, "["+text+"]", fg, t.Panel, active)
		return
	}
	surround := cell.Hex(t.Panel)
	row := c.row(y)[x:]
	if active {
		row[0] = cell.Cell{Rune: '▐', FG: amigaBrassSpec, BG: surround}
		n := cell.WritePlain(row[1:], text, cell.Hex("#FFF6DA"), cell.Hex("#6C4D1E"), cell.Bold)
		if 1+n < len(row) {
			row[1+n] = cell.Cell{Rune: '▌', FG: amigaWoodBot, BG: surround}
		}
	} else {
		row[0] = cell.Cell{Rune: '▐', FG: amigaBtnHi, BG: surround}
		n := cell.WritePlain(row[1:], text, cell.Hex(t.Muted), amigaBtnBg, 0)
		if 1+n < len(row) {
			row[1+n] = cell.Cell{Rune: '▌', FG: amigaBtnSh, BG: surround}
		}
	}
}
