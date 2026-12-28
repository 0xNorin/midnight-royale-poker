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

	// Approved 3.1.1 Förslag 2 Arcade Keycap palettes (deep emerald with crisp white text).
	amigaKeyEmeraldFill = cell.Hex("#25825B")
	amigaKeyEmeraldHi   = cell.Hex("#66D6A4")
	amigaKeyEmeraldMid  = cell.Hex("#1B6042")
	amigaKeyEmeraldSh   = cell.Hex("#103D2A")
	amigaKeyEmeraldTxt  = cell.Hex("#F6FFF9")

	amigaKeyStepFill = cell.Hex("#247660")
	amigaKeyStepHi   = cell.Hex("#6AD8B8")
	amigaKeyStepMid  = cell.Hex("#1A5646")
	amigaKeyStepSh   = cell.Hex("#0F362C")

	amigaKeyGoldFill = cell.Hex("#DAB24A")
	amigaKeyGoldHi   = cell.Hex("#FCE286")
	amigaKeyGoldMid  = cell.Hex("#A8822A")
	amigaKeyGoldSh   = cell.Hex("#76541A")
	amigaKeyGoldTxt  = cell.Hex("#12100A")

	amigaKeyCrimsonFill = cell.Hex("#B03444")
	amigaKeyCrimsonHi   = cell.Hex("#EE7484")
	amigaKeyCrimsonMid  = cell.Hex("#862634")
	amigaKeyCrimsonSh   = cell.Hex("#581822")
	amigaKeyCrimsonTxt  = cell.Hex("#FCF4F4")

	amigaKeySlateFill = cell.Hex("#2E2644")
	amigaKeySlateHi   = cell.Hex("#78669E")
	amigaKeySlateMid  = cell.Hex("#201932")
	amigaKeySlateSh   = cell.Hex("#120D1F")
	amigaKeySlateTxt  = cell.Hex("#E8DFCC")

	amigaFocusHi  = cell.Hex("#EBFFFC")
	amigaFocusMid = cell.Hex("#76ECF4")
	amigaFocusSh  = cell.Hex("#3BA6B8")

	amigaCalmFooterBG    = cell.Hex("#151424")
	amigaCalmFooterFG    = cell.Hex("#8A869C")
	amigaCalmFooterHovBG = cell.Hex("#2C2440")
)

// Classic 4x4 Ordered Bayer threshold matrix (0..15) for authentic 16-bit Amiga
// Deluxe Paint diagonal background gradients rendered via pure '▀' half-blocks.
var amigaBayer4 = [4][4]int{
	{0, 8, 2, 10},
	{12, 4, 14, 6},
	{3, 11, 1, 9},
	{15, 7, 13, 5},
}

type amigaWallpaperTheme struct {
	Base cell.Color
	Hi   cell.Color
}

// collectionWallpaper returns a subtle collection-matched midnight Bayer pair.
// Grand Riviera (and shared Check-in) use midnight navy -> warm plum velvet;
// Azure Palms shifts toward deep coastal teal; Starlight Lodge toward alpine pine.
func collectionWallpaper(id CollectionID) amigaWallpaperTheme {
	switch id {
	case CollectionAzurePalmsResort:
		return amigaWallpaperTheme{Base: cell.Hex("#080E1A"), Hi: cell.Hex("#122B3B")}
	case CollectionStarlightLodge:
		return amigaWallpaperTheme{Base: cell.Hex("#081016"), Hi: cell.Hex("#122B25")}
	default:
		return amigaWallpaperTheme{Base: cell.Hex("#0A0D18"), Hi: cell.Hex("#291E2C")}
	}
}

func colorRGB(c cell.Color) (byte, byte, byte) {
	return byte(c >> 16), byte(c >> 8), byte(c)
}

func mixColor(a, b cell.Color, num, den int) cell.Color {
	if den <= 0 {
		return a
	}
	if num <= 0 {
		return a
	}
	if num >= den {
		return b
	}
	r1, g1, b1 := colorRGB(a)
	r2, g2, b2 := colorRGB(b)
	r := byte(int(r1) + (int(r2)-int(r1))*num/den)
	g := byte(int(g1) + (int(g2)-int(g1))*num/den)
	bl := byte(int(b1) + (int(b2)-int(b1))*num/den)
	return cell.RGB(r, g, bl)
}

func darkenColor(c cell.Color, num, den int) cell.Color {
	if c == 0 || den <= 0 {
		return c
	}
	r, g, b := colorRGB(c)
	return cell.RGB(
		byte((int(r)*num)/den),
		byte((int(g)*num)/den),
		byte((int(b)*num)/den),
	)
}

// darkenRect darkens both FG and BG of cells inside [x,x+w) x [y,y+h) so frames
// and plaques cast authentic translucent Amiga drop shadows over artwork and
// Bayer-dithered backgrounds.
func (c *Canvas) darkenRect(x, y, w, h, num, den int) {
	if c.ASCII {
		return
	}
	x0, x1 := max(0, x), min(c.W, x+w)
	y0, y1 := max(0, y), min(c.H, y+h)
	for yy := y0; yy < y1; yy++ {
		row := c.row(yy)
		for xx := x0; xx < x1; xx++ {
			row[xx].FG = darkenColor(row[xx].FG, num, den)
			row[xx].BG = darkenColor(row[xx].BG, num, den)
		}
	}
}

// drawBayerWallpaper fills rows [yStart..yEnd] across the canvas with a subtle
// 4x4 Ordered Bayer diagonal dither gradient using constant-palette block
// glyphs (' ', '▀', '▄', '█' with fixed FG=wp.Hi, BG=wp.Base). Keeping FG/BG
// constant across every cell produces the exact pixel-for-pixel Bayer image
// with a single SGR sequence per row (~95% fewer SSH wire bytes).
// No-op in ASCII mode so zero Unicode block glyphs leak into ASCII frames.
func (c *Canvas) drawBayerWallpaper(yStart, yEnd int, wp amigaWallpaperTheme) {
	if c.ASCII || c.W <= 0 || c.H <= 0 {
		return
	}
	y0 := max(0, yStart)
	y1 := min(c.H-1, yEnd)
	wDen := max(1, c.W-1)
	hDen := max(1, c.H*2-1)
	var glyphs = [4]rune{' ', '▀', '▄', '█'}
	for y := y0; y <= y1; y++ {
		row := c.row(y)
		py0 := y * 2
		py1 := py0 + 1
		yTerm0 := (py0 * 620) / hDen
		yTerm1 := (py1 * 620) / hDen
		bRow0 := amigaBayer4[py0&3]
		bRow1 := amigaBayer4[py1&3]
		for x := range c.W {
			xTerm := (x * 450) / wDen
			t0 := min(950, max(0, xTerm+yTerm0-40))
			t1 := min(950, max(0, xTerm+yTerm1-40))
			thr0 := (bRow0[x&3]*1000 + 500) / 16
			thr1 := (bRow1[x&3]*1000 + 500) / 16
			idx := 0
			if t0 > thr0 {
				idx |= 1
			}
			if t1 > thr1 {
				idx |= 2
			}
			row[x] = cell.Cell{Rune: glyphs[idx], FG: wp.Hi, BG: wp.Base}
		}
	}
}

// drawBayerRect paints a gentle subtle diagonal Bayer texture inside a bounded
// panel rectangle (e.g. Check-in right-hand menu velvet) with constant FG/BG
// for minimal SGR output.
func (c *Canvas) drawBayerRect(x0, y0, w, h int, base, hi cell.Color) {
	if c.ASCII || w <= 0 || h <= 0 {
		return
	}
	wDen := max(1, w)
	hDen := max(1, h*2)
	var glyphs = [4]rune{' ', '▀', '▄', '█'}
	for dy := range h {
		yy := y0 + dy
		if yy < 0 || yy >= c.H {
			continue
		}
		row := c.row(yy)
		py0 := dy * 2
		py1 := py0 + 1
		yTerm0 := (py0 * 520) / hDen
		yTerm1 := (py1 * 520) / hDen
		bRow0 := amigaBayer4[py0&3]
		bRow1 := amigaBayer4[py1&3]
		for dx := range w {
			xx := x0 + dx
			if xx < 0 || xx >= c.W {
				continue
			}
			xTerm := (dx * 280) / wDen
			t0 := min(920, max(0, xTerm+yTerm0))
			t1 := min(920, max(0, xTerm+yTerm1))
			thr0 := (bRow0[dx&3]*1000 + 500) / 16
			thr1 := (bRow1[dx&3]*1000 + 500) / 16
			idx := 0
			if t0 > thr0 {
				idx |= 1
			}
			if t1 > thr1 {
				idx |= 2
			}
			row[xx] = cell.Cell{Rune: glyphs[idx], FG: hi, BG: base}
		}
	}
}

// wallpaperLocalBG computes the smooth solid colour matching the Bayer gradient
// at (x, y) so floating text and button surrounds blend seamlessly into the
// wallpaper with crisp glyphs and no hard rectangular edges.
func (c *Canvas) wallpaperLocalBG(x, y int, wp amigaWallpaperTheme, fallback cell.Color) cell.Color {
	if c.ASCII {
		return fallback
	}
	wDen := max(1, c.W-1)
	hDen := max(1, c.H-1)
	t := min(1000, max(0, (x*420)/wDen+(y*650)/hDen))
	return mixColor(wp.Base, wp.Hi, (t*72)/100, 1000)
}

// rectVelvetLocalBG computes the matching blended colour for drawBayerRect.
func rectVelvetLocalBG(x, y, x0, y0, w, h int, base, hi cell.Color) cell.Color {
	wDen := max(1, w)
	hDen := max(1, h)
	t := min(1000, max(0, ((x-x0)*280)/wDen+((y-y0)*520)/hDen))
	return mixColor(base, hi, (t*55)/100, 1000)
}

// putStyledOverWallpaper writes plain text using a single locally sampled
// solid wallpaper background colour so glyphs stay razor-sharp and emit only
// one SGR sequence for the whole string.
func (c *Canvas) putStyledOverWallpaper(x, y int, s string, fg cell.Color, wp amigaWallpaperTheme, fallbackBG cell.Color, bold bool) {
	if y < 0 || y >= c.H || x < 0 || x >= c.W {
		return
	}
	var attr cell.Attr
	if bold {
		attr = cell.Bold
	}
	midX := min(c.W-1, x+cell.PlainWidth(s)/2)
	bg := c.wallpaperLocalBG(midX, y, wp, fallbackBG)
	cell.WritePlain(c.row(y)[x:], s, fg, bg, attr)
}

func (c *Canvas) centerStyledOverWallpaper(y int, s string, fg cell.Color, wp amigaWallpaperTheme, fallbackBG cell.Color, bold bool) {
	x := max(0, (c.W-cell.PlainWidth(s))/2)
	c.putStyledOverWallpaper(x, y, s, fg, wp, fallbackBG, bold)
}

type amigaFrameOpts struct {
	Accent     cell.Color
	FillBG     cell.Color
	HasFill    bool
	DropShadow bool
	Muted      bool
	PixelRail  bool
}

// drawStilAFrame draws the approved 3.1.1 Stil A riveted mahogany & antique-brass
// frame using an exact 1-cell border footprint so 100x35 minimum layouts never clip.
// Falls back to clean ASCII (+, -, |) when c.ASCII is true.
func (c *Canvas) drawStilAFrame(x, y, w, h int, opts amigaFrameOpts) {
	if w < 2 || h < 2 {
		return
	}
	setCell := func(xx, yy int, cl cell.Cell) {
		if yy >= 0 && yy < c.H && xx >= 0 && xx < c.W {
			c.row(yy)[xx] = cl
		}
	}
	if c.ASCII {
		if opts.HasFill {
			c.fillColor(x+1, y+1, w-2, h-2, opts.FillBG)
		}
		fg := opts.Accent
		bg := opts.FillBG
		if !opts.HasFill {
			bg = cell.Hex("#0D101C")
		}
		setCell(x, y, cell.Cell{Rune: '+', FG: fg, BG: bg})
		for i := 1; i < w-1; i++ {
			setCell(x+i, y, cell.Cell{Rune: '-', FG: fg, BG: bg})
			setCell(x+i, y+h-1, cell.Cell{Rune: '-', FG: fg, BG: bg})
		}
		setCell(x+w-1, y, cell.Cell{Rune: '+', FG: fg, BG: bg})
		setCell(x, y+h-1, cell.Cell{Rune: '+', FG: fg, BG: bg})
		setCell(x+w-1, y+h-1, cell.Cell{Rune: '+', FG: fg, BG: bg})
		for i := 1; i < h-1; i++ {
			setCell(x, y+i, cell.Cell{Rune: '|', FG: fg, BG: bg})
			setCell(x+w-1, y+i, cell.Cell{Rune: '|', FG: fg, BG: bg})
		}
		return
	}

	if opts.HasFill {
		c.fillColor(x+1, y+1, w-2, h-2, opts.FillBG)
	}
	if opts.DropShadow {
		c.darkenRect(x+w, y+1, 1, h, 35, 100)
		c.darkenRect(x+1, y+h, w-1, 1, 35, 100)
	}

	if opts.Muted {
		topFg := cell.Hex("#685E7E")
		sideL := cell.Hex("#58506E")
		sideR := cell.Hex("#3A344B")
		botFg := cell.Hex("#3A344B")
		woodT := cell.Hex("#231F33")
		woodS := cell.Hex("#1A1728")
		woodB := cell.Hex("#141120")
		setCell(x, y, cell.Cell{Rune: '╭', FG: topFg, BG: woodT})
		for i := 1; i < w-1; i++ {
			setCell(x+i, y, cell.Cell{Rune: '─', FG: topFg, BG: woodT})
			setCell(x+i, y+h-1, cell.Cell{Rune: '─', FG: botFg, BG: woodB})
		}
		setCell(x+w-1, y, cell.Cell{Rune: '╮', FG: sideR, BG: woodT})
		setCell(x, y+h-1, cell.Cell{Rune: '╰', FG: sideL, BG: woodB})
		setCell(x+w-1, y+h-1, cell.Cell{Rune: '╯', FG: botFg, BG: woodB})
		for i := 1; i < h-1; i++ {
			setCell(x, y+i, cell.Cell{Rune: '│', FG: sideL, BG: woodS})
			setCell(x+w-1, y+i, cell.Cell{Rune: '│', FG: sideR, BG: woodB})
		}
		return
	}

	accent := opts.Accent
	if accent == 0 {
		accent = amigaBrassTop
	}

	if opts.PixelRail {
		baseTopBrass := mixColor(cell.Hex("#D8AE56"), accent, 22, 100)
		baseBotBrass := mixColor(cell.Hex("#C49A48"), accent, 18, 100)
		for i := range w {
			isCorner := i == 0 || i == w-1
			isSpec := i == 2 || i == 3 || i == w-4 || i == w-3
			isRivet := w >= 40 && (i%24 == 10 || i%24 == 11)
			topBrass := baseTopBrass
			botBrass := baseBotBrass
			switch {
			case isCorner:
				topBrass = cell.Hex("#704A22")
				botBrass = cell.Hex("#62401C")
			case isSpec:
				topBrass = cell.Hex("#FEE894")
				botBrass = cell.Hex("#FAD980")
			case isRivet:
				topBrass = cell.Hex("#F6D67A")
				botBrass = cell.Hex("#EACA6E")
			}
			wood := cell.Hex("#60381C")
			if isCorner {
				wood = cell.Hex("#4A2616")
			} else if i == 1 || i == w-2 {
				wood = cell.Hex("#86582A")
			}
			setCell(x+i, y, cell.Cell{Rune: '▀', FG: topBrass, BG: wood})
			setCell(x+i, y+h-1, cell.Cell{Rune: '▀', FG: wood, BG: botBrass})
		}
		for i := 1; i < h-1; i++ {
			if h >= 12 && i == h/2 {
				setCell(x, y+i, cell.Cell{Rune: '▀', FG: cell.Hex("#F2D078"), BG: cell.Hex("#4A2416")})
				setCell(x+w-1, y+i, cell.Cell{Rune: '▀', FG: cell.Hex("#C49A48"), BG: cell.Hex("#542D18")})
			} else {
				setCell(x, y+i, cell.Cell{Rune: '▌', FG: cell.Hex("#784424"), BG: cell.Hex("#4A2416")})
				setCell(x+w-1, y+i, cell.Cell{Rune: '▐', FG: cell.Hex("#361A10"), BG: cell.Hex("#542D18")})
			}
		}
		return
	}

	brassTop := mixColor(amigaBrassTop, accent, 25, 100)
	brassL := mixColor(amigaBrassLeft, accent, 20, 100)
	setCell(x, y, cell.Cell{Rune: '╭', FG: amigaBrassSpec, BG: amigaWoodTop, Attr: cell.Bold})
	for i := 1; i < w-1; i++ {
		isSpec := i == 2 || i == w-3 || (w >= 48 && i%24 == 12)
		fg := brassTop
		var attr cell.Attr
		if isSpec {
			fg = amigaBrassSpec
			attr = cell.Bold
		}
		setCell(x+i, y, cell.Cell{Rune: '─', FG: fg, BG: amigaWoodTop, Attr: attr})
	}
	setCell(x+w-1, y, cell.Cell{Rune: '╮', FG: amigaBrassSpec, BG: amigaWoodTop, Attr: cell.Bold})
	for i := 1; i < h-1; i++ {
		if h >= 14 && i == h/2 {
			setCell(x, y+i, cell.Cell{Rune: '♦', FG: amigaBrassSpec, BG: amigaWoodLeft, Attr: cell.Bold})
			setCell(x+w-1, y+i, cell.Cell{Rune: '♦', FG: brassTop, BG: amigaWoodRight})
		} else {
			setCell(x, y+i, cell.Cell{Rune: '│', FG: brassL, BG: amigaWoodLeft})
			setCell(x+w-1, y+i, cell.Cell{Rune: '│', FG: amigaBrassRight, BG: amigaWoodRight})
		}
	}
	setCell(x, y+h-1, cell.Cell{Rune: '╰', FG: brassL, BG: amigaWoodBot})
	for i := 1; i < w-1; i++ {
		isSpec := i == 2 || i == w-3 || (w >= 48 && i%24 == 12)
		fg := amigaBrassBot
		if isSpec {
			fg = brassTop
		}
		setCell(x+i, y+h-1, cell.Cell{Rune: '─', FG: fg, BG: amigaWoodBot})
	}
	setCell(x+w-1, y+h-1, cell.Cell{Rune: '╯', FG: amigaBrassRight, BG: amigaWoodBot})
}

type arcadeKeyKind uint8

const (
	arcadeGold arcadeKeyKind = iota
	arcadeEmerald
	arcadeStepper
	arcadeCrimson
	arcadeSlate
)

type arcadeKeyPalette struct {
	fill, hi, mid, sh, txt cell.Color
}

func arcadePaletteFor(kind arcadeKeyKind) arcadeKeyPalette {
	switch kind {
	case arcadeEmerald:
		return arcadeKeyPalette{amigaKeyEmeraldFill, amigaKeyEmeraldHi, amigaKeyEmeraldMid, amigaKeyEmeraldSh, amigaKeyEmeraldTxt}
	case arcadeStepper:
		return arcadeKeyPalette{amigaKeyStepFill, amigaKeyStepHi, amigaKeyStepMid, amigaKeyStepSh, amigaKeyEmeraldTxt}
	case arcadeCrimson:
		return arcadeKeyPalette{amigaKeyCrimsonFill, amigaKeyCrimsonHi, amigaKeyCrimsonMid, amigaKeyCrimsonSh, amigaKeyCrimsonTxt}
	case arcadeSlate:
		return arcadeKeyPalette{amigaKeySlateFill, amigaKeySlateHi, amigaKeySlateMid, amigaKeySlateSh, amigaKeySlateTxt}
	default:
		return arcadeKeyPalette{amigaKeyGoldFill, amigaKeyGoldHi, amigaKeyGoldMid, amigaKeyGoldSh, amigaKeyGoldTxt}
	}
}

func arcadeKeycapWidth(label string, rows, minW int) int {
	if rows >= 2 {
		return max(minW, cell.PlainWidth(label)+4)
	}
	return max(minW, cell.PlainWidth(label)+2)
}

// drawArcadeKeycap renders the approved 3.1.1 Förslag 2 two-row tactile Arcade /
// Video-Poker Keycap button (or a clean 1-row semantic beveled button when rows
// == 1 on compact terminals). If surroundBG is 0, surrounding cell backgrounds
// are sampled per cell so the keycap blends cleanly onto Bayer wallpaper or baize.
func (c *Canvas) drawArcadeKeycap(x, y int, label, id string, kind arcadeKeyKind, focus bool, rows, minW int, surroundBG, shadowBG, flashFill cell.Color, focusPrefix bool, t Theme) int {
	w := arcadeKeycapWidth(label, rows, minW)
	active := focus || (id != "" && c.HoverID == id)
	if c.ASCII {
		fg, bg := t.Accent, t.Panel
		if active {
			fg, bg = t.BG, t.Accent
		}
		if flashFill != 0 {
			fg, bg = t.BG, t.Good
		}
		if y >= 0 && y < c.H && x >= 0 && x < c.W {
			fgc, bgc := cell.Hex(fg), cell.Hex(bg)
			row := c.row(y)[x:]
			limit := min(w, len(row))
			for i := range limit {
				row[i] = cell.Cell{Rune: ' ', FG: fgc, BG: bgc, Attr: cell.Bold}
			}
			padL := max(0, (w-cell.PlainWidth(label))/2)
			if padL < limit {
				cell.WritePlain(row[padL:limit], label, fgc, bgc, cell.Bold)
			}
		}
		c.hit(id, x, y, w, 1)
		return w
	}

	pal := arcadePaletteFor(kind)
	if flashFill != 0 {
		pal.fill = flashFill
		pal.hi = cell.Hex("#C8FFE0")
		pal.mid = cell.Hex("#5AA87A")
		pal.sh = cell.Hex("#2D6B48")
		pal.txt = cell.Hex("#0D101C")
	}
	hi, mid, sh := pal.hi, pal.mid, pal.sh
	if active {
		hi = amigaFocusHi
		mid = amigaFocusMid
		sh = amigaFocusSh
	}
	if shadowBG == 0 {
		shadowBG = amigaShadowBG
	}

	cellSurround := func(xx, yy int) cell.Color {
		if surroundBG != 0 {
			return surroundBG
		}
		if yy >= 0 && yy < c.H && xx >= 0 && xx < c.W && c.row(yy)[xx].BG != 0 {
			return c.row(yy)[xx].BG
		}
		return cell.Hex(t.BG)
	}

	if rows <= 1 {
		if y >= 0 && y < c.H && x >= 0 && x < c.W {
			row := c.row(y)
			if x < c.W {
				row[x] = cell.Cell{Rune: '▐', FG: hi, BG: cellSurround(x, y)}
			}
			innerW := w - 2
			for i := 1; i <= innerW && x+i < c.W; i++ {
				row[x+i] = cell.Cell{Rune: ' ', FG: pal.txt, BG: pal.fill, Attr: cell.Bold}
			}
			padL := max(0, (innerW-cell.PlainWidth(label))/2)
			if x+1+padL < c.W {
				cell.WritePlain(row[x+1+padL:min(c.W, x+w-1)], label, pal.txt, pal.fill, cell.Bold)
			}
			if x+w-1 < c.W {
				row[x+w-1] = cell.Cell{Rune: '▌', FG: sh, BG: cellSurround(x+w-1, y)}
			}
		}
		c.hit(id, x, y, w, 1)
		return w
	}

	// Row 0: Lit keycap top surface with bold centered label.
	if y >= 0 && y < c.H && x >= 0 && x < c.W {
		row := c.row(y)
		row[x] = cell.Cell{Rune: '▌', FG: hi, BG: pal.fill}
		innerW := w - 2
		for i := 1; i <= innerW && x+i < c.W; i++ {
			row[x+i] = cell.Cell{Rune: ' ', FG: pal.txt, BG: pal.fill, Attr: cell.Bold}
		}
		disp := label
		if focusPrefix && active && cell.PlainWidth(label)+2 <= innerW {
			disp = "▸ " + label
		}
		padL := max(0, (innerW-cell.PlainWidth(disp))/2)
		if x+1+padL < c.W {
			cell.WritePlain(row[x+1+padL:min(c.W, x+w-1)], disp, pal.txt, pal.fill, cell.Bold)
		}
		if x+w-1 < c.W {
			row[x+w-1] = cell.Cell{Rune: '▐', FG: mid, BG: pal.fill}
		}
		if x+w < c.W-1 {
			row[x+w] = cell.Cell{Rune: '▌', FG: shadowBG, BG: cellSurround(x+w, y)}
		}
	}

	// Row 1: Sculpted 3D extruded front pedestal ('▀' over surround BG).
	if y+1 >= 0 && y+1 < c.H && x >= 0 && x < c.W {
		row := c.row(y + 1)
		leftEdge := mid
		if active {
			leftEdge = amigaFocusMid
		}
		row[x] = cell.Cell{Rune: '▀', FG: leftEdge, BG: cellSurround(x, y+1)}
		for i := 1; i < w-1 && x+i < c.W; i++ {
			row[x+i] = cell.Cell{Rune: '▀', FG: sh, BG: cellSurround(x+i, y+1)}
		}
		if x+w-1 < c.W {
			row[x+w-1] = cell.Cell{Rune: '▀', FG: shadowBG, BG: cellSurround(x+w-1, y+1)}
		}
		if x+w < c.W-1 {
			row[x+w] = cell.Cell{Rune: '▘', FG: shadowBG, BG: cellSurround(x+w, y+1)}
		}
	}

	c.hit(id, x, y, w, 2)
	return w
}

// drawCalmFooterButton renders a de-emphasized utility tab in the bottom status
// bar (e.g. Space: Hide cards, F1: Help) so primary Amiga action buttons stand
// out clearly while hover/focus still gives crisp feedback.
func (c *Canvas) drawCalmFooterButton(x, y int, label, id string, focus bool, t Theme) {
	w := cell.PlainWidth(label) + 2
	active := focus || c.HoverID == id
	if c.ASCII {
		c.drawAmigaButton(x, y, label, id, focus, t)
		return
	}
	if y >= 0 && y < c.H && x >= 0 && x < c.W {
		fg, bg := amigaCalmFooterFG, amigaCalmFooterBG
		var attr cell.Attr
		if active {
			fg, bg = cell.Hex(t.Accent), amigaCalmFooterHovBG
			attr = cell.Bold
		}
		row := c.row(y)[x:]
		row[0] = cell.Cell{Rune: ' ', FG: fg, BG: bg, Attr: attr}
		n := cell.WritePlain(row[1:], label, fg, bg, attr)
		if 1+n < len(row) {
			row[1+n] = cell.Cell{Rune: ' ', FG: fg, BG: bg, Attr: attr}
		}
	}
	c.hit(id, x, y, w, 1)
}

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
	active := focus || (id != "" && c.HoverID == id)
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

// ArcadeKeyStyle selects one of the shared 3.1.x 3D Arcade Keycap palettes so
// the SSH lobby and main game share pixel-identical chrome with zero drift.
type ArcadeKeyStyle uint8

const (
	ArcadeKeyGold    ArcadeKeyStyle = ArcadeKeyStyle(arcadeGold)
	ArcadeKeyEmerald ArcadeKeyStyle = ArcadeKeyStyle(arcadeEmerald)
	ArcadeKeySlate   ArcadeKeyStyle = ArcadeKeyStyle(arcadeSlate)
)

var sharedChromeTheme = Theme{
	BG:     "#0D101C",
	Panel:  "#1B1B2C",
	Text:   "#F3EDDE",
	Muted:  "#ABA6B7",
	Accent: "#DDB979",
	Good:   "#94C9AA",
}

// ArcadeKeycapWidth returns the rendered width in columns for DrawArcadeKeycap.
func ArcadeKeycapWidth(label string, rows, minW int) int {
	return arcadeKeycapWidth(label, rows, minW)
}

// DrawBayerWallpaper fills rows [yStart..yEnd] of a flat w*h cell grid with the
// shared Grand Riviera midnight Bayer dithered wallpaper. No-op in ASCII mode.
func DrawBayerWallpaper(grid []cell.Cell, w, h, yStart, yEnd int, ascii bool) {
	if ascii || w <= 0 || h <= 0 || len(grid) < w*h {
		return
	}
	c := &Canvas{W: w, H: h, Cells: grid, ASCII: ascii}
	c.drawBayerWallpaper(yStart, yEnd, collectionWallpaper(CollectionGrandRivieraHotel))
}

// DrawAmigaBox paints the shared mahogany & antique-brass riveted modal frame
// with drop shadow and panel interior onto a flat w*h cell grid.
func DrawAmigaBox(grid []cell.Cell, w, h, x, y, boxW, boxH int, ascii bool) {
	if w <= 0 || h <= 0 || len(grid) < w*h {
		return
	}
	c := &Canvas{W: w, H: h, Cells: grid, ASCII: ascii}
	c.drawAmigaBox(x, y, boxW, boxH, sharedChromeTheme)
}

// DrawArcadeKeycap paints one 1- or 2-row 3D Arcade Keycap onto a flat w*h cell
// grid and returns its rendered width in columns.
func DrawArcadeKeycap(grid []cell.Cell, w, h, x, y int, label string, style ArcadeKeyStyle, focused bool, rows, minW int, ascii bool) int {
	if w <= 0 || h <= 0 || len(grid) < w*h {
		return 0
	}
	c := &Canvas{W: w, H: h, Cells: grid, ASCII: ascii}
	return c.drawArcadeKeycap(x, y, label, "", arcadeKeyKind(style), focused, rows, minW, 0, amigaShadowBG, 0, true, sharedChromeTheme)
}

// DrawAmigaButton paints one compact 1-row beveled Amiga button onto a flat w*h
// cell grid and returns its rendered width in columns.
func DrawAmigaButton(grid []cell.Cell, w, h, x, y int, label string, focused bool, ascii bool) int {
	if w <= 0 || h <= 0 || len(grid) < w*h {
		return 0
	}
	c := &Canvas{W: w, H: h, Cells: grid, ASCII: ascii}
	t := sharedChromeTheme
	t.BG = t.Panel
	c.drawAmigaButton(x, y, label, "", focused, t)
	return cell.PlainWidth(label) + 2
}
