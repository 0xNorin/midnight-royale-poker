package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/cell"
	"midnight-royale/internal/game"
	"midnight-royale/internal/run"
)

// Amiga / Deluxe Paint IV Outcome Modals (v3.1.3):
// Compact, centered progression modals for LEVEL CLEARED, HAND LOST, TRY AGAIN,
// and Stage 5 YOU WON! (plus the Stage 5 Royal Score portrait plaque).
//
// Each modal combines:
//   - A riveted mahogany & antique-brass PixelRail frame with translucent drop
//     shadow over the live portrait
//   - A subtle 4x4 Ordered Bayer velvet interior tinted to match the outcome
//     (emerald/gold for victory & stage clear, muted crimson for retreat,
//     warm amber for level-1 retry)
//   - A hand-pixelled 16-bit Deluxe Paint half-block ('▀') emblem composited
//     transparently onto the Bayer velvet with a soft 1-px Amiga BOB shadow
//   - Centered concise copy, a 4-stage progress jewel bar (for level transitions)
//     or aligned Royal Score ledger (for victory), and tactile 2-row 3D Arcade
//     Keycap buttons cleanly inside the frame
//   - Clean plain-ASCII fallback whenever m.Config.ASCII is true.

var amigaModalPalette = map[byte]cell.Color{
	// Dark ink outline & shadow crevices
	'K': cell.Hex("#110E1D"),
	'D': cell.Hex("#3A1F10"),

	// 4-stop antique gold / brass ramp (top-left lit)
	'G': cell.Hex("#FFF6C8"), // bright specular champagne
	'Y': cell.Hex("#F4CF6C"), // highlight gold
	'O': cell.Hex("#CE9638"), // mid antique gold
	'B': cell.Hex("#8A541C"), // deep bronze shadow

	// Emerald casino chip ramp
	'E': cell.Hex("#6CE0AE"), // specular emerald
	'e': cell.Hex("#269066"), // mid emerald
	'f': cell.Hex("#12523B"), // shaded emerald

	// Crimson velvet & broken-chip ramp
	'R': cell.Hex("#FF8492"), // specular rose-crimson
	'r': cell.Hex("#D8344C"), // bright crimson
	'm': cell.Hex("#7E1C2E"), // deep burgundy shadow

	// Playing-card ivory, bevel & navy suit ink (matched 1:1 with amiga_table.go)
	'W': cell.Hex("#FBF7EC"), // bright ivory specular
	'I': cell.Hex("#E8DFCC"), // card face ivory
	'S': cell.Hex("#BEB196"), // card bottom-right bevel shadow
	'k': cell.Hex("#1A1E38"), // spade dark navy ink
	'g': cell.Hex("#667EB8"), // spade specular glint

	// Woven dark-blue card back (matched 1:1 with amiga_table.go)
	't': cell.Hex("#B2AA98"), // card back rim
	'b': cell.Hex("#364886"), // woven light blue
	'n': cell.Hex("#1B244E"), // woven dark blue

	// Warm amber / copper retry ramp
	'A': cell.Hex("#FFE296"), // bright amber highlight
	'a': cell.Hex("#DF903C"), // mid copper-amber
	'c': cell.Hex("#904A1E"), // deep copper shadow

	// Royal sapphire jewel (Victory crown)
	'Q': cell.Hex("#8EEBFF"),
	'q': cell.Hex("#2D7CC8"),

	// Subtle Deluxe Paint sparkle glints
	'*': cell.Hex("#FFF4BE"),
	'+': cell.Hex("#BDA05E"),
}

type suitRamp struct {
	spec, hi, mid, lo cell.Color
}

var (
	// Embossed 24k antique gold (LEVEL CLEARED)
	suitRampGold = suitRamp{
		spec: cell.Hex("#FFF8D2"),
		hi:   cell.Hex("#F6D472"),
		mid:  cell.Hex("#D8A240"),
		lo:   cell.Hex("#9A6820"),
	}
	// Embossed crimson-rose (HAND LOST)
	suitRampCrimson = suitRamp{
		spec: cell.Hex("#FFAAB4"),
		hi:   cell.Hex("#E05066"),
		mid:  cell.Hex("#B83248"),
		lo:   cell.Hex("#781C2E"),
	}
	// Embossed warm copper-amber (TRY AGAIN)
	suitRampAmber = suitRamp{
		spec: cell.Hex("#FFE6A8"),
		hi:   cell.Hex("#E8A44C"),
		mid:  cell.Hex("#C4782E"),
		lo:   cell.Hex("#82441A"),
	}
)

// drawAmigaSuitCrest paints a crisp 4-suit Deluxe Paint casino crest
// (♠  ♥  ♦  ♣) using the exact 7x6 Amiga suit sprites from amiga_table.go,
// shaded with top-left specular glints, diagonal metallic bevels, and a 1-px
// drop shadow composited seamlessly onto the modal's Bayer velvet interior.
// Footprint: 40x8 px (4 terminal rows, with 1-px top/bottom velvet margin).
func (c *Canvas) drawAmigaSuitCrest(dstX, dstY int, ramp suitRamp, boxX, boxY, boxW, boxH int, base, hi cell.Color) {
	if c.ASCII {
		return
	}
	const (
		suitW  = 7
		suitH  = 6
		gap    = 4
		crestW = 4*suitW + 3*gap // 40 px
		crestH = suitH + 2       // 8 px = 4 terminal rows (1-px top & bottom margin)
	)
	suits := [4][6]string{
		// Spades: classic twin lobes cleanly separated from the center stem.
		{"...#...", "..*##..", ".*####.", "#######", "##.#.##", "..###.."},
		amigaSuitLarge7x6[game.Hearts],
		amigaSuitLarge7x6[game.Diamonds],
		amigaSuitLarge7x6[game.Clubs],
	}

	// Rasterize suit markers into a tiny 40x8 buffer: 0=empty, 1=body, 2=specular.
	var mask [crestH][crestW]uint8
	for idx, s7 := range suits {
		ox := idx * (suitW + gap)
		for ry := range suitH {
			rowS := s7[ry]
			for rx := range suitW {
				switch rowS[rx] {
				case '*':
					mask[ry+1][ox+rx] = 2
				case '#':
					mask[ry+1][ox+rx] = 1
				}
			}
		}
	}

	wDen := max(1, boxW)
	hDen := max(1, boxH*2)
	velvetAt := func(canvasX, canvasPy int) cell.Color {
		dx := max(0, canvasX-boxX)
		py := max(0, canvasPy-boxY*2)
		xTerm := (dx * 280) / wDen
		yTerm := (py * 520) / hDen
		t := min(920, max(0, xTerm+yTerm))
		thr := (amigaBayer4[py&3][dx&3]*1000 + 500) / 16
		if t > thr {
			return hi
		}
		return base
	}

	pixelAt := func(sx, sy int) cell.Color {
		v := mask[sy][sx]
		if v == 2 {
			return ramp.spec
		}
		if v == 1 {
			// Subtle top-left metallic bevel inside each 7x6 suit silhouette.
			localX := sx % (suitW + gap)
			localY := sy - 1
			switch {
			case localX+localY <= 3:
				return ramp.hi
			case localX+localY >= 8:
				return ramp.lo
			default:
				return ramp.mid
			}
		}
		bg := velvetAt(dstX+sx, dstY*2+sy)
		if sx > 0 && sy > 0 && mask[sy-1][sx-1] != 0 {
			return darkenColor(bg, 42, 100)
		}
		return bg
	}

	for r := range crestH / 2 {
		yy := dstY + r
		if yy < 0 || yy >= c.H {
			continue
		}
		row := c.row(yy)
		syTop := r * 2
		syBot := syTop + 1
		for sx := range crestW {
			xx := dstX + sx
			if xx < 0 || xx >= c.W {
				continue
			}
			row[xx] = cell.Cell{
				Rune: '▀',
				FG:   pixelAt(sx, syTop),
				BG:   pixelAt(sx, syBot),
			}
		}
	}
}

// YOU WON! (28x12 px = 6 rows, 1-px velvet margin top & bottom):
// Regal 16-bit Amiga Gold Crown with crimson velvet cushion and inset jewels.
var spriteVictoryCrown = []string{
	"............................",
	".............GG.............",
	"..*...GG....GYYO....YY...*..",
	".....GYYO...GYrO...GYOB.....",
	"..+..KGYOK.KGYrOK.KGYBK..+..",
	".+*+.KGYOrKGYrrrOKGYrBK.+*+.",
	"..+..KGYrrGYrrrrrOGYrBK..+..",
	".....KGGYYYYYYYYYYYOOBK.....",
	".....KGYEGeYYRrrYYQqOBK.....",
	".....KGOeeOOrmmOOOqqBBK.....",
	"......KDDDDDDDDDDDDDDK......",
	"............................",
}

// drawAmigaEmblem composites a half-block ('▀') pixel art sprite transparently
// onto a modal's Bayer-dithered velvet interior (x0,y0,w,h), adding a subtle
// 1-px bottom-right Amiga BOB drop shadow on transparent pixels.
func (c *Canvas) drawAmigaEmblem(dstX, dstY int, sprite []string, boxX, boxY, boxW, boxH int, base, hi cell.Color) {
	if c.ASCII || len(sprite) == 0 {
		return
	}
	sh := len(sprite)
	sw := len(sprite[0])
	rows := (sh + 1) / 2

	wDen := max(1, boxW)
	hDen := max(1, boxH*2)

	velvetAt := func(canvasX, canvasPy int) cell.Color {
		dx := canvasX - boxX
		py := canvasPy - boxY*2
		if dx < 0 {
			dx = 0
		}
		if py < 0 {
			py = 0
		}
		xTerm := (dx * 280) / wDen
		yTerm := (py * 520) / hDen
		t := min(920, max(0, xTerm+yTerm))
		thr := (amigaBayer4[py&3][dx&3]*1000 + 500) / 16
		if t > thr {
			return hi
		}
		return base
	}

	opaqueAt := func(sx, sy int) bool {
		if sy < 0 || sy >= sh || sx < 0 || sx >= sw {
			return false
		}
		ch := sprite[sy][sx]
		return ch != '.' && ch != ' '
	}

	pixelAt := func(sx, sy int) cell.Color {
		if sy >= 0 && sy < sh && sx >= 0 && sx < sw {
			ch := sprite[sy][sx]
			if col, ok := amigaModalPalette[ch]; ok {
				return col
			}
		}
		bg := velvetAt(dstX+sx, dstY*2+sy)
		// Soft 1-px offset drop shadow beneath opaque sprite pixels.
		if opaqueAt(sx-1, sy-1) {
			return darkenColor(bg, 45, 100)
		}
		return bg
	}

	for r := range rows {
		yy := dstY + r
		if yy < 0 || yy >= c.H {
			continue
		}
		row := c.row(yy)
		syTop := r * 2
		syBot := syTop + 1
		for sx := range sw {
			xx := dstX + sx
			if xx < 0 || xx >= c.W {
				continue
			}
			row[xx] = cell.Cell{
				Rune: '▀',
				FG:   pixelAt(sx, syTop),
				BG:   pixelAt(sx, syBot),
			}
		}
	}
}

// putStyledOnVelvet writes plain text on a Bayer-dithered panel interior using
// a locally sampled solid velvet colour so glyphs stay razor-sharp and emit a
// single SGR run.
func (c *Canvas) putStyledOnVelvet(x, y int, s string, fg cell.Color, boxX, boxY, boxW, boxH int, base, hi cell.Color, bold bool) {
	if y < 0 || y >= c.H || x < 0 || x >= c.W {
		return
	}
	var attr cell.Attr
	if bold {
		attr = cell.Bold
	}
	midX := min(boxX+boxW-1, x+cell.PlainWidth(s)/2)
	bg := rectVelvetLocalBG(midX, y, boxX, boxY, boxW, boxH, base, hi)
	cell.WritePlain(c.row(y)[x:], s, fg, bg, attr)
}

func (c *Canvas) centerOnVelvet(boxX, boxW, y int, s string, fg cell.Color, boxY, boxH int, base, hi cell.Color, bold bool) {
	sw := cell.PlainWidth(s)
	x := boxX + max(1, (boxW-sw)/2)
	c.putStyledOnVelvet(x, y, s, fg, boxX, boxY, boxW, boxH, base, hi, bold)
}

type levelModalStyle struct {
	suitRamp     suitRamp
	velvetBase   cell.Color
	velvetHi     cell.Color
	frameAccent  cell.Color
	titleColor   cell.Color
	ornColor     cell.Color
	ruleColor    cell.Color
	subColor     cell.Color
	continueKind arcadeKeyKind
}

func levelModalStyleFor(kind run.Kind, t Theme) levelModalStyle {
	switch kind {
	case run.Advance:
		return levelModalStyle{
			suitRamp:     suitRampGold,
			velvetBase:   cell.Hex("#141926"),
			velvetHi:     cell.Hex("#1C2A32"),
			frameAccent:  cell.Hex("#78DFAF"),
			titleColor:   cell.Hex("#FFE9A6"),
			ornColor:     cell.Hex("#6CE0AE"),
			ruleColor:    cell.Hex("#4B6D62"),
			subColor:     cell.Hex("#9AE2BF"),
			continueKind: arcadeEmerald,
		}
	case run.Retreat:
		return levelModalStyle{
			suitRamp:     suitRampCrimson,
			velvetBase:   cell.Hex("#1A1322"),
			velvetHi:     cell.Hex("#281A28"),
			frameAccent:  cell.Hex("#D86C7A"),
			titleColor:   cell.Hex("#F798A4"),
			ornColor:     cell.Hex("#D84A5E"),
			ruleColor:    cell.Hex("#6A3D4C"),
			subColor:     cell.Hex("#D4AEB4"),
			continueKind: arcadeGold,
		}
	case run.Retry:
		return levelModalStyle{
			suitRamp:     suitRampAmber,
			velvetBase:   cell.Hex("#191524"),
			velvetHi:     cell.Hex("#272030"),
			frameAccent:  cell.Hex("#E4A858"),
			titleColor:   cell.Hex("#FFD68A"),
			ornColor:     cell.Hex("#DF903C"),
			ruleColor:    cell.Hex("#6D533C"),
			subColor:     cell.Hex("#DFC49C"),
			continueKind: arcadeGold,
		}
	default:
		return levelModalStyle{
			suitRamp:     suitRampGold,
			velvetBase:   cell.Hex("#151426"),
			velvetHi:     cell.Hex("#241E36"),
			frameAccent:  cell.Hex(t.Accent),
			titleColor:   cell.Hex("#FFF2BC"),
			ornColor:     cell.Hex(t.Accent),
			ruleColor:    cell.Hex("#6A5A46"),
			subColor:     cell.Hex(t.Accent),
			continueKind: arcadeGold,
		}
	}
}

// drawStageProgressBar renders a compact 4-stage Amiga jewel indicator
// centered on row y: e.g. "──  1 ◆ · 2 ◈ · 3 ◇ · 4 ◇  ──".
func (c *Canvas) drawStageProgressBar(boxX, boxY, boxW, boxH, y int, tr run.Transition, st levelModalStyle) {
	if y < 0 || y >= c.H {
		return
	}
	type seg struct {
		text string
		fg   cell.Color
		bold bool
	}
	clearedFG := cell.Hex("#6CE0AE")
	targetFG := cell.Hex("#FFE9A6")
	lostFG := cell.Hex("#E86A7A")
	retryFG := cell.Hex("#F4B662")
	aheadFG := cell.Hex("#6E6882")
	sepFG := st.ruleColor

	if tr.Kind == run.Retreat {
		clearedFG = cell.Hex("#A88D68")
		targetFG = cell.Hex("#F2C48C")
	}

	segs := make([]seg, 0, 15)
	segs = append(segs, seg{"───  ", sepFG, false})
	for stage := run.MinLevel; stage <= run.MaxLevel; stage++ {
		if stage > run.MinLevel {
			segs = append(segs, seg{" · ", sepFG, false})
		}
		numStr := fmt.Sprintf("%d ", stage)
		var glyph string
		var col cell.Color
		bold := false
		switch tr.Kind {
		case run.Advance:
			switch {
			case stage < tr.NextLevel:
				glyph, col, bold = "◆", clearedFG, true
			case stage == tr.NextLevel:
				glyph, col, bold = "◈", targetFG, true
			default:
				glyph, col = "◇", aheadFG
			}
		case run.Retreat:
			switch {
			case stage < tr.NextLevel:
				glyph, col = "◆", clearedFG
			case stage == tr.NextLevel:
				glyph, col, bold = "◈", targetFG, true
			case stage == tr.NextLevel+1:
				glyph, col, bold = "✕", lostFG, true
			default:
				glyph, col = "◇", aheadFG
			}
		case run.Retry:
			if stage == run.MinLevel {
				glyph, col, bold = "↺", retryFG, true
			} else {
				glyph, col = "◇", aheadFG
			}
		default:
			glyph, col, bold = "◆", clearedFG, true
		}
		segs = append(segs, seg{numStr + glyph, col, bold})
	}
	segs = append(segs, seg{"  ───", sepFG, false})

	totalW := 0
	for _, s := range segs {
		totalW += cell.PlainWidth(s.text)
	}
	cx := boxX + max(1, (boxW-totalW)/2)
	for _, s := range segs {
		c.putStyledOnVelvet(cx, y, s.text, s.fg, boxX, boxY, boxW, boxH, st.velvetBase, st.velvetHi, s.bold)
		cx += cell.PlainWidth(s.text)
	}
}

// levelResultModal renders the compact, centered Deluxe Paint / Amiga modal
// for LEVEL CLEARED, HAND LOST, and TRY AGAIN (plus clean ASCII fallback).
func (m *Model) levelResultModal(c *Canvas, t Theme) {
	title, body := m.levelTransitionText()
	paragraphs := strings.Split(body, "\n\n")
	line1 := paragraphs[0]
	line2 := ""
	if len(paragraphs) > 1 {
		line2 = paragraphs[1]
	}

	pending := m.HasPendingMilestoneSave()
	pt := t
	pt.BG = t.Panel

	if m.Config.ASCII {
		w := min(60, m.W-4)
		h := 11
		if pending {
			h = 13
		}
		x := (m.W - w) / 2
		y := (m.H - h) / 2
		c.Hits = nil
		c.box(x, y, w, h, t)
		centerASCII := func(ry int, s, fg string, bold bool) {
			sw := cell.PlainWidth(s)
			c.putStyled(x+max(2, (w-sw)/2), ry, s, fg, t.Panel, bold)
		}
		centerASCII(y+2, "* "+title+" *", t.Accent, true)
		centerASCII(y+4, line1, t.Text, false)
		if line2 != "" {
			centerASCII(y+5, line2, t.Muted, false)
		}
		if pending {
			centerASCII(y+7, "Not saved - Retry before starting the next level.", t.Bad, true)
			b1w := cell.PlainWidth("Retry save") + 2
			b2w := cell.PlainWidth("Continue anyway") + 2
			bx := x + max(2, (w-(b1w+3+b2w))/2)
			c.button(bx, y+9, "Retry save", "retry-save", m.ModalFocus == 0, pt)
			c.button(bx+b1w+3, y+9, "Continue anyway", "discard-save", m.ModalFocus == 1, pt)
		} else {
			bw := cell.PlainWidth("Continue") + 2
			c.button(x+(w-bw)/2, y+8, "Continue", "level-continue", true, pt)
		}
		return
	}

	st := levelModalStyleFor(m.LevelTransition.Kind, t)
	w := min(60, m.W-4)
	h := 14
	if pending {
		h = 16
	}
	x := (m.W - w) / 2
	y := (m.H - h) / 2
	c.Hits = nil

	// Outer riveted mahogany & antique-brass frame with translucent drop shadow.
	c.drawStilAFrame(x, y, w, h, amigaFrameOpts{
		Accent:     st.frameAccent,
		DropShadow: true,
		PixelRail:  true,
	})
	// Subtle 4x4 Ordered Bayer velvet interior.
	c.drawBayerRect(x+1, y+1, w-2, h-2, st.velvetBase, st.velvetHi)

	// Centered 4-Suit Deluxe Paint crest (rows y+1..y+4, 40x8 px).
	const crestW = 4*7 + 3*4
	c.drawAmigaSuitCrest(x+(w-crestW)/2, y+1, st.suitRamp, x+1, y+1, w-2, h-2, st.velvetBase, st.velvetHi)

	// Row y+5: Centered outcome title with subtle star ornaments.
	titleLine := "✦  " + title + "  ✦"
	tx := x + max(2, (w-cell.PlainWidth(titleLine))/2)
	c.putStyledOnVelvet(tx, y+5, "✦  ", st.ornColor, x+1, y+1, w-2, h-2, st.velvetBase, st.velvetHi, true)
	c.putStyledOnVelvet(tx+3, y+5, title, st.titleColor, x+1, y+1, w-2, h-2, st.velvetBase, st.velvetHi, true)
	c.putStyledOnVelvet(tx+3+cell.PlainWidth(title), y+5, "  ✦", st.ornColor, x+1, y+1, w-2, h-2, st.velvetBase, st.velvetHi, true)

	// Row y+6: 4-stage progression jewel bar.
	c.drawStageProgressBar(x+1, y+1, w-2, h-2, y+6, m.LevelTransition, st)

	// Rows y+8..y+9: Centered concise narrative and next-step summary.
	c.centerOnVelvet(x+1, w-2, y+8, line1, cell.Hex(t.Text), y+1, h-2, st.velvetBase, st.velvetHi, false)
	if line2 != "" {
		c.centerOnVelvet(x+1, w-2, y+9, line2, st.subColor, y+1, h-2, st.velvetBase, st.velvetHi, true)
	}

	// Bottom action row: tactile 2-row 3D Arcade Keycaps cleanly inside frame.
	if pending {
		warn := "Not saved · Retry before starting the next level."
		c.centerOnVelvet(x+1, w-2, y+11, warn, cell.Hex(t.Bad), y+1, h-2, st.velvetBase, st.velvetHi, true)
		w1 := arcadeKeycapWidth("Retry save", 2, 14)
		w2 := arcadeKeycapWidth("Continue anyway", 2, 18)
		const gap = 3
		bx := x + max(2, (w-(w1+gap+w2))/2)
		c.drawArcadeKeycap(bx, y+13, "Retry save", "retry-save", arcadeEmerald, m.ModalFocus == 0, 2, w1, 0, amigaShadowBG, 0, true, pt)
		c.drawArcadeKeycap(bx+w1+gap, y+13, "Continue anyway", "discard-save", arcadeSlate, m.ModalFocus == 1, 2, w2, 0, amigaShadowBG, 0, true, pt)
	} else {
		btnW := arcadeKeycapWidth("Continue", 2, 16)
		bx := x + (w-btnW)/2
		c.drawArcadeKeycap(bx, y+11, "Continue", "level-continue", st.continueKind, true, 2, btnW, 0, amigaShadowBG, 0, true, pt)
	}
}

// victoryModalLayout computes the exact dimensions of the Stage 5 Victory modal
// for both Amiga Deluxe Paint mode and ASCII mode so victoryModalRect() and
// victoryModal() share one single source of truth.
func (m *Model) victoryModalLayout() (x, y, w, h int) {
	if m.Config.ASCII {
		w = min(76, m.W-4)
		rowCount := 8 // header (3) + this run + best + total + blank + deductions
		if m.runNewBest {
			rowCount++
		}
		if m.runCompletedCollection {
			rowCount += 2
		}
		if m.HasPendingMilestoneSave() {
			rowCount += 2
		}
		items := m.victoryItems()
		h = 2 + 1 + rowCount + 1 + len(items) + 1
		x, y = (m.W-w)/2, (m.H-h)/2
		return x, y, w, h
	}

	w = min(72, m.W-4)
	// Base rows inside frame:
	//   0: top rail
	//   1..6: 6-row Deluxe Paint Royal Gold Crown emblem (with 1-px top/bottom velvet margin)
	//   7: ✦  You won!  ✦
	//   8: Name / DEFEATED
	//   9: brass rule
	//  10: THIS RUN
	//  11: CHARACTER BEST
	//  [+1 if runNewBest: NEW HIGH SCORE! badge]
	//  12: COLLECTION TOTAL
	//  13: blank gap
	//  14: deductions line
	//  [+1 if runCompletedCollection: completion line]
	//  [+1 if HasPendingMilestoneSave: unsaved warning]
	//  15: blank gap before buttons
	//  16..17: 2-row Arcade Keycaps
	//  18: bottom rail
	h = 19
	if m.runNewBest {
		h++
	}
	if m.runCompletedCollection {
		h++
	}
	if m.HasPendingMilestoneSave() {
		h++
	}
	x, y = (m.W-w)/2, (m.H-h)/2
	return x, y, w, h
}

func (m *Model) renderAmigaVictoryModal(c *Canvas, t Theme) {
	x, y, w, h := m.victoryModalLayout()
	pt := t
	pt.BG = t.Panel

	velvetBase := cell.Hex("#141326")
	velvetHi := cell.Hex("#241D36")
	accentC := cell.Hex(t.Accent)
	goldBright := cell.Hex("#FFF2BC")
	textC := cell.Hex(t.Text)
	mutedC := cell.Hex(t.Muted)
	goodC := cell.Hex(t.Good)
	badC := cell.Hex(t.Bad)
	ruleC := mixColor(accentC, velvetBase, 55, 100)

	c.Hits = nil
	c.drawStilAFrame(x, y, w, h, amigaFrameOpts{
		Accent:     accentC,
		DropShadow: true,
		PixelRail:  true,
	})
	c.drawBayerRect(x+1, y+1, w-2, h-2, velvetBase, velvetHi)

	// Rows y+1..y+6: Centered Deluxe Paint Royal Gold Crown emblem (28x12 px).
	sw := len(spriteVictoryCrown[0])
	c.drawAmigaEmblem(x+(w-sw)/2, y+1, spriteVictoryCrown, x+1, y+1, w-2, h-2, velvetBase, velvetHi)

	// Row y+7: Centered celebratory title ("✦  You won!  ✦").
	title := "You won!"
	titleLine := "✦  " + title + "  ✦"
	tx := x + max(2, (w-cell.PlainWidth(titleLine))/2)
	c.putStyledOnVelvet(tx, y+7, "✦  ", accentC, x+1, y+1, w-2, h-2, velvetBase, velvetHi, true)
	c.putStyledOnVelvet(tx+3, y+7, title, goldBright, x+1, y+1, w-2, h-2, velvetBase, velvetHi, true)
	c.putStyledOnVelvet(tx+3+cell.PlainWidth(title), y+7, "  ✦", accentC, x+1, y+1, w-2, h-2, velvetBase, velvetHi, true)

	// Row y+8: Centered opponent defeat badge ("Jenny / DEFEATED").
	name := m.character().Name
	subLeft := name + " / "
	subRight := "DEFEATED"
	subX := x + max(2, (w-cell.PlainWidth(subLeft+subRight))/2)
	c.putStyledOnVelvet(subX, y+8, subLeft, textC, x+1, y+1, w-2, h-2, velvetBase, velvetHi, true)
	c.putStyledOnVelvet(subX+cell.PlainWidth(subLeft), y+8, subRight, accentC, x+1, y+1, w-2, h-2, velvetBase, velvetHi, true)

	// Row y+9: Centered antique-brass hairline rule.
	ledgerW := min(50, w-8)
	lx := x + (w-ledgerW)/2
	ruleStr := strings.Repeat("─", ledgerW)
	c.putStyledOnVelvet(lx, y+9, ruleStr, ruleC, x+1, y+1, w-2, h-2, velvetBase, velvetHi, false)

	// Score ledger rows (centered fixed-width ledger so numbers align crisply).
	ns := progressNamespace(m.character().Collection)
	charBest, _ := m.Save.Best(ns, m.character().ID)
	total, recorded := m.collectionScore()
	charCount := len(m.roster())

	drawLedgerRow := func(ry int, label, value string, valColor cell.Color, valBold bool) {
		gap := ledgerW - cell.PlainWidth(label) - cell.PlainWidth(value)
		if gap < 2 {
			gap = 2
		}
		c.putStyledOnVelvet(lx, ry, label, mutedC, x+1, y+1, w-2, h-2, velvetBase, velvetHi, false)
		// Subtle dotted leader for classic Amiga scoreboard feel.
		if gap >= 4 {
			dots := " " + strings.Repeat("·", gap-2) + " "
			c.putStyledOnVelvet(lx+cell.PlainWidth(label), ry, dots, darkenColor(ruleC, 75, 100), x+1, y+1, w-2, h-2, velvetBase, velvetHi, false)
		}
		c.putStyledOnVelvet(lx+ledgerW-cell.PlainWidth(value), ry, value, valColor, x+1, y+1, w-2, h-2, velvetBase, velvetHi, valBold)
	}

	ry := y + 10
	drawLedgerRow(ry, "THIS RUN", num(m.thisRunScore), textC, true)
	ry++
	drawLedgerRow(ry, "CHARACTER BEST", num(charBest), textC, false)
	ry++
	if m.runNewBest {
		c.centerOnVelvet(x+1, w-2, ry, "★  NEW HIGH SCORE!  ★", goodC, y+1, h-2, velvetBase, velvetHi, true)
		ry++
	}
	totalColor := accentC
	if m.runCompletedCollection {
		totalColor = goodC
	}
	drawLedgerRow(ry, "COLLECTION TOTAL", num(total)+fmt.Sprintf(" (%d/%d)", recorded, charCount), totalColor, true)
	ry += 2 // 1 breathing row below the score ledger

	// Centered deduction breakdown.
	ded := fmt.Sprintf("-250 × %d lost hand · -1,000 × %d lost stage", m.runLostHands, m.runLostStages)
	dedColor := mutedC
	dedBold := false
	if m.runLostHands == 0 && m.runLostStages == 0 {
		ded = "✦ No deductions — a perfect run ✦"
		dedColor = goodC
		dedBold = true
	}
	c.centerOnVelvet(x+1, w-2, ry, ded, dedColor, y+1, h-2, velvetBase, velvetHi, dedBold)
	ry++

	if m.runCompletedCollection {
		msg := "Congratulations! You completed the " + m.collectionCompletionBase() + " collection."
		if cell.PlainWidth(msg) > w-4 {
			msg = ansi.Truncate(msg, w-4, "…")
		}
		c.centerOnVelvet(x+1, w-2, ry, msg, goodC, y+1, h-2, velvetBase, velvetHi, true)
		ry++
	}
	if m.HasPendingMilestoneSave() {
		c.centerOnVelvet(x+1, w-2, ry, "Not saved · Retry before starting another run.", badC, y+1, h-2, velvetBase, velvetHi, true)
		ry++
	}

	// Centered horizontal row of tactile 2-row 3D Arcade Keycaps.
	items := m.victoryItems()
	btnY := y + h - 3
	gap := 2
	widths := make([]int, len(items))
	totalBtnW := 0
	for i, it := range items {
		widths[i] = arcadeKeycapWidth(it.label, 2, 0)
		totalBtnW += widths[i]
		if i > 0 {
			totalBtnW += gap
		}
	}
	// If wide labels ever exceed the inner width on tight screens, drop to 1-row keycaps.
	btnRows := 2
	if totalBtnW > w-4 {
		btnRows = 1
		btnY = y + h - 2
		totalBtnW = 0
		for i, it := range items {
			widths[i] = arcadeKeycapWidth(it.label, 1, 0)
			totalBtnW += widths[i]
			if i > 0 {
				totalBtnW += gap
			}
		}
	}
	bx := x + max(2, (w-totalBtnW)/2)
	for i, it := range items {
		kind := arcadeSlate
		switch it.id {
		case "victory-playagain", "retry-save":
			kind = arcadeEmerald
		case "victory-close":
			kind = arcadeGold
		}
		bw := c.drawArcadeKeycap(bx, btnY, it.label, it.id, kind, m.ModalFocus == i, btnRows, widths[i], 0, amigaShadowBG, 0, false, pt)
		bx += bw + gap
	}
}
