package ui

import (
	"strings"

	"midnight-royale/internal/cell"
	"midnight-royale/internal/game"
)

// Amiga / Deluxe Paint Compact Poker Table for Midnight Royale (Pass 6A/6B).
// Ported 1:1 pixel-for-pixel verbatim from Claes's approved 0xNorin Terminal FX
// Lab design (engine/table.go / tools/nadia_table.py):
//   - Copper-gradient emerald baize + riveted mahogany & antique-brass rail
//   - Rounded-corner 15x17 Amiga sprite cards with crisp dark-navy outline
//     (20,16,36), warm ivory top-left specular & bottom-right shadow bevel
//     (248,244,232 / 236,230,214 / 198,185,158), +2 px focus lift with dual-tone
//     cyan bevel & 4-corner Copper glint, and true darkened-baize drop shadows
//   - Crisp 4x6 rank font (including 7-px wide "10") + specular suit glints
//   - Clean classic DISCARD card backs: rounded 1-px #b2aa98 border around full
//     dark-blue woven interior (42,54,104 / 24,32,68) — no gold trim or diamond
//   - Semantic 3D Amiga action buttons (Gold / Emerald / Amber / Crimson)
//   - Preserves 100% of hit IDs, Held/Replaced/dealReveal/Showdown/settledOutcome
//     semantics, Space hide/show, and ASCII fallback.

const (
	amigaTableW = 96
	amigaCardW  = 15
	amigaCardH  = 17
	amigaPixH20 = 20
	amigaPixH18 = 18
)

var amigaCardX0 = [5]int{4, 22, 40, 58, 76}

var amigaRankFont4x6 = map[string][6]string{
	"A":  {".##.", "#..#", "#..#", "####", "#..#", "#..#"},
	"2":  {".##.", "#..#", "..#.", ".#..", "#...", "####"},
	"3":  {"###.", "...#", ".##.", "...#", "#..#", ".##."},
	"4":  {"#..#", "#..#", "####", "...#", "...#", "...#"},
	"5":  {"####", "#...", "###.", "...#", "#..#", ".##."},
	"6":  {".##.", "#...", "###.", "#..#", "#..#", ".##."},
	"7":  {"####", "...#", "..#.", ".#..", ".#..", ".#.."},
	"8":  {".##.", "#..#", ".##.", "#..#", "#..#", ".##."},
	"9":  {".##.", "#..#", ".###", "...#", "..#.", "##.."},
	"10": {".#..##.", "##.#..#", ".#.#..#", ".#.#..#", ".#.#..#", ".#..##."},
	"J":  {".###", "..#.", "..#.", "..#.", "#.#.", ".#.."},
	"Q":  {".##.", "#..#", "#..#", "#.##", ".##.", "...#"},
	"K":  {"#..#", "#.#.", "##..", "#.#.", "#..#", "#..#"},
}

var amigaSuitSmall5x5 = map[game.Suit][5]string{
	game.Spades:   {"..#..", ".###.", "#####", "##.##", "..#.."},
	game.Hearts:   {".#.#.", "#####", "#####", ".###.", "..#.."},
	game.Diamonds: {"..#..", ".###.", "#####", ".###.", "..#.."},
	game.Clubs:    {"..#..", ".###.", "#####", "#.#.#", "..#.."},
}

var amigaSuitLarge7x6 = map[game.Suit][6]string{
	game.Spades:   {"...#...", "..*##..", ".*####.", "#######", "###.###", "..###.."},
	game.Hearts:   {".*#.##.", "*######", "#######", ".#####.", "..###..", "...#..."},
	game.Diamonds: {"...#...", "..*##..", ".*####.", ".#####.", "..###..", "...#..."},
	game.Clubs:    {"..*##..", "..###..", "*#.#.##", "#######", "...#...", "..###.."},
}

var (
	amigaPulseKeep = [6][3]byte{
		{74, 212, 224}, {118, 236, 244}, {176, 250, 252},
		{235, 255, 252}, {176, 250, 252}, {118, 236, 244},
	}
	amigaPulseDiscard = [6][3]byte{
		{214, 168, 56}, {236, 198, 78}, {254, 226, 118},
		{255, 248, 186}, {254, 226, 118}, {236, 198, 78},
	}
)

var (
	amigaBaize20 [amigaTableW * amigaPixH20 * 3]byte
	amigaBaize18 [amigaTableW * amigaPixH18 * 3]byte
)

func init() {
	buildAmigaBaize(amigaBaize20[:], amigaPixH20)
	buildAmigaBaize(amigaBaize18[:], amigaPixH18)
}

func buildAmigaBaize(buf []byte, pixH int) {
	put := func(x, y int, r, g, b byte) {
		if x >= 0 && x < amigaTableW && y >= 0 && y < pixH {
			o := (y*amigaTableW + x) * 3
			buf[o], buf[o+1], buf[o+2] = r, g, b
		}
	}
	copperFelt := [18][3]byte{
		{16, 48, 42}, {20, 66, 54}, {22, 78, 62}, {24, 84, 66},
		{22, 80, 64}, {20, 74, 58}, {18, 70, 56}, {18, 68, 54},
		{16, 64, 52}, {16, 62, 50}, {15, 58, 48}, {14, 54, 45},
		{13, 50, 42}, {12, 46, 40}, {11, 42, 37}, {10, 38, 34},
		{9, 34, 31}, {9, 34, 31},
	}
	railH := 2
	if pixH < 20 {
		railH = 1
	}
	for y := railH; y < pixH; y++ {
		bc := copperFelt[min(len(copperFelt)-1, y-railH)]
		ac := [3]byte{
			byte(max(0, int(bc[0])-2)),
			byte(max(0, int(bc[1])-4)),
			byte(max(0, int(bc[2])-3)),
		}
		for x := range amigaTableW {
			edgeDark := 0
			if x < 3 || x >= amigaTableW-3 {
				edgeDark = 4
			}
			c := bc
			if (x+y)&3 == 0 {
				c = ac
			}
			put(x, y,
				byte(max(0, int(c[0])-edgeDark)),
				byte(max(0, int(c[1])-edgeDark)),
				byte(max(0, int(c[2])-edgeDark)),
			)
		}
	}
	// Beveled mahogany & brass top rail with specular rivets (y=0..1)
	for x := range amigaTableW {
		switch {
		case x == 0 || x == amigaTableW-1:
			put(x, 0, 112, 74, 34)
		case x == 2 || x == 3 || x == amigaTableW-4 || x == amigaTableW-3:
			put(x, 0, 254, 232, 148)
		case x%24 == 10 || x%24 == 11:
			put(x, 0, 246, 214, 122)
		default:
			put(x, 0, 216, 174, 86)
		}
		if railH >= 2 {
			switch {
			case x == 0 || x == amigaTableW-1:
				put(x, 1, 38, 18, 16)
			case x == 2 || x == 3 || x == amigaTableW-4 || x == amigaTableW-3:
				put(x, 1, 148, 98, 42)
			default:
				put(x, 1, 92, 42, 30)
			}
		}
	}
	for y := railH; y < pixH; y++ {
		put(0, y, 132, 78, 42)
		put(1, y, 58, 28, 22)
		put(amigaTableW-2, y, 58, 28, 22)
		put(amigaTableW-1, y, 96, 52, 28)
	}
	// Recessed dotted brass inner trim along top & sides on 20-px baize
	// (bottom flows seamlessly into the extended action-button baize).
	if pixH >= 20 {
		for x := 3; x < amigaTableW-3; x++ {
			if x%2 == 0 || x < 6 || x >= amigaTableW-6 {
				put(x, 3, 128, 120, 64)
			}
		}
		for y := 4; y < pixH; y++ {
			put(2, y, 98, 94, 52)
			put(amigaTableW-3, y, 98, 94, 52)
		}
	}
}

var amigaRankNames = [15]string{"", "", "2", "3", "4", "5", "6", "7", "8", "9", "10", "J", "Q", "K", "A"}

func amigaRankString(r game.Rank) string {
	if int(r) >= 2 && int(r) < len(amigaRankNames) {
		return amigaRankNames[r]
	}
	return "A"
}

type amigaCardSpec struct {
	rank     string
	suit     game.Suit
	faceDown bool
	focused  bool
	hovered  bool
	replaced bool
	accent   [3]byte
	hasAcc   bool
}

func paintAmigaBaizeWithCards(buf []byte, pixH int, cards [5]amigaCardSpec, pulseStep int, pulseOn bool) {
	if pixH == amigaPixH20 {
		copy(buf, amigaBaize20[:])
	} else {
		copy(buf, amigaBaize18[:])
	}
	setPx := func(x, y int, r, g, b byte) {
		if x >= 0 && x < amigaTableW && y >= 0 && y < pixH {
			o := (y*amigaTableW + x) * 3
			buf[o], buf[o+1], buf[o+2] = r, g, b
		}
	}
	darkenPx := func(x, y, num, den int) {
		if x >= 0 && x < amigaTableW && y >= 0 && y < pixH {
			o := (y*amigaTableW + x) * 3
			buf[o] = byte((int(buf[o]) * num) / den)
			buf[o+1] = byte((int(buf[o+1]) * num) / den)
			buf[o+2] = byte((int(buf[o+2]) * num) / den)
		}
	}

	for i, sp := range cards {
		x0 := amigaCardX0[i]
		isActive := sp.focused || sp.hovered
		lift := 0
		if isActive && pixH >= 20 {
			lift = 2 // authentic +2 px Amiga focus/hover lift!
		}
		y0 := (pixH - amigaCardH) - lift

		// True darkened-baize offset Amiga drop shadow
		shD := 1
		shNum := 58
		if lift > 0 {
			shD = 2
			shNum = 42
		}
		for sy := y0 + shD; sy < min(pixH, y0+amigaCardH+shD); sy++ {
			for sx := x0 + shD; sx < min(amigaTableW-2, x0+amigaCardW+shD); sx++ {
				if !(sx >= x0 && sx < x0+amigaCardW && sy >= y0 && sy < y0+amigaCardH) {
					darkenPx(sx, sy, shNum, 100)
				}
			}
		}

		if sp.faceDown {
			// Classic rounded playing-card back: clean 1-px #b2aa98 border
			// around the full dark-blue woven interior (42,54,104 / 24,32,68).
			for dy := range amigaCardH {
				yy := y0 + dy
				for dx := range amigaCardW {
					xx := x0 + dx
					if (dx == 0 || dx == amigaCardW-1) && (dy == 0 || dy == amigaCardH-1) {
						continue
					}
					if dy == 0 || dy == amigaCardH-1 || dx == 0 || dx == amigaCardW-1 {
						setPx(xx, yy, 178, 170, 152) // #b2aa98
					} else if (dx+dy)&1 == 0 {
						setPx(xx, yy, 42, 54, 104)
					} else {
						setPx(xx, yy, 24, 32, 68)
					}
				}
			}
		} else {
			// Crisp 1:1 original Amiga face-up card!
			var ivHiR, ivHiG, ivHiB byte = 248, 244, 232
			var ivR, ivG, ivB byte = 236, 230, 214
			var fHiR, fHiG, fHiB byte = 20, 16, 36
			var fLoR, fLoG, fLoB byte = 20, 16, 36
			switch {
			case isActive:
				ivHiR, ivHiG, ivHiB = 255, 253, 244
				ivR, ivG, ivB = 246, 240, 226
				fHiR, fHiG, fHiB = 118, 240, 248
				fLoR, fLoG, fLoB = 52, 166, 186
			case sp.replaced:
				ivHiR, ivHiG, ivHiB = 252, 250, 242
				ivR, ivG, ivB = 240, 236, 222
				fHiR, fHiG, fHiB = 127, 209, 174
				fLoR, fLoG, fLoB = 62, 138, 108
			case sp.hasAcc:
				fHiR, fHiG, fHiB = sp.accent[0], sp.accent[1], sp.accent[2]
				fLoR, fLoG, fLoB = sp.accent[0], sp.accent[1], sp.accent[2]
			}
			for dy := range amigaCardH {
				yy := y0 + dy
				for dx := range amigaCardW {
					xx := x0 + dx
					if (dx == 0 || dx == amigaCardW-1) && (dy == 0 || dy == amigaCardH-1) {
						continue // authentic rounded Amiga card corners!
					}
					switch {
					case dy == 0 || dx == 0:
						setPx(xx, yy, fHiR, fHiG, fHiB)
					case dy == amigaCardH-1 || dx == amigaCardW-1:
						setPx(xx, yy, fLoR, fLoG, fLoB)
					case dy == 1 || dx == 1:
						setPx(xx, yy, ivHiR, ivHiG, ivHiB)
					case dy == amigaCardH-2 || dx == amigaCardW-2:
						setPx(xx, yy, 198, 185, 158)
					default:
						setPx(xx, yy, ivR, ivG, ivB)
					}
				}
			}

			var ir, ig, ib byte = 26, 30, 54
			var gr, gg, gb byte = 94, 114, 166
			if sp.suit == game.Hearts || sp.suit == game.Diamonds {
				ir, ig, ib = 208, 30, 56
				gr, gg, gb = 255, 126, 138
			}
			// Top-left 4x6 (or 7x6 for "10") rank glyph
			if g, ok := amigaRankFont4x6[sp.rank]; ok {
				gx0, gy0 := x0+2, y0+2
				for ry, rowS := range g {
					for rx := range len(rowS) {
						if rowS[rx] == '#' {
							setPx(gx0+rx, gy0+ry, ir, ig, ib)
						}
					}
				}
				// Top-right 5x5 mini suit ONLY if rank leaves >=1 px clean margin (auto-skipped for "10")
				px0 := x0 + amigaCardW - 2 - 5
				if gx0+len(g[0])+1 <= px0 {
					if s5, ok := amigaSuitSmall5x5[sp.suit]; ok {
						for ry, rowS := range s5 {
							for rx := range len(rowS) {
								if rowS[rx] == '#' {
									setPx(px0+rx, y0+2+ry, ir, ig, ib)
								}
							}
						}
					}
				}
			}
			// Center 7x6 suit emblem with Amiga specular glint '*'
			if s7, ok := amigaSuitLarge7x6[sp.suit]; ok {
				ex0, ey0 := x0+(amigaCardW-7)/2, y0+9
				for ry, rowS := range s7 {
					for rx := range len(rowS) {
						if rowS[rx] == '#' {
							setPx(ex0+rx, ey0+ry, ir, ig, ib)
						} else if rowS[rx] == '*' {
							setPx(ex0+rx, ey0+ry, gr, gg, gb)
						}
					}
				}
			}
		}

		// Calm 4-corner breathing Copper glint on active card (4 cells!)
		if isActive {
			var pc [3]byte
			idx := 1
			if pulseOn {
				idx = pulseStep % len(amigaPulseKeep)
			}
			if sp.faceDown {
				pc = amigaPulseDiscard[idx]
			} else {
				pc = amigaPulseKeep[idx]
			}
			corners := [8][2]int{
				{x0 + 1, y0}, {x0, y0 + 1},
				{x0 + amigaCardW - 2, y0}, {x0 + amigaCardW - 1, y0 + 1},
				{x0 + 1, y0 + amigaCardH - 1}, {x0, y0 + amigaCardH - 2},
				{x0 + amigaCardW - 2, y0 + amigaCardH - 1}, {x0 + amigaCardW - 1, y0 + amigaCardH - 2},
			}
			for _, pt := range corners {
				setPx(pt[0], pt[1], pc[0], pc[1], pc[2])
			}
		}
	}
}

func blitAmigaRGBToCanvas(dst *Canvas, xOff, yOff, pixH int, rgb []byte) {
	rows := pixH / 2
	for r := range rows {
		yy := yOff + r
		if yy < 0 || yy >= dst.H {
			continue
		}
		row := dst.row(yy)
		topBase := (r * 2) * amigaTableW * 3
		botBase := (r*2 + 1) * amigaTableW * 3
		for x := range amigaTableW {
			xx := xOff + x
			if xx < 0 || xx >= dst.W {
				continue
			}
			o1 := topBase + x*3
			o2 := botBase + x*3
			row[xx] = cell.Cell{
				Rune: '▀',
				FG:   cell.RGB(rgb[o1], rgb[o1+1], rgb[o1+2]),
				BG:   cell.RGB(rgb[o2], rgb[o2+1], rgb[o2+2]),
			}
		}
	}
}

// amigaActionKind maps poker action wording to its 3.1.1 semantic Arcade Keycap
// colour: Crimson=Fold, Deep Emerald (white text)=Bet/Call/Raise/All-in,
// Slate=Show hand toggle, Gold=Check/Exchange/Keep all/Next hand/Continue.
func amigaActionKind(label string) arcadeKeyKind {
	low := strings.ToLower(label)
	switch {
	case strings.Contains(low, "fold"):
		return arcadeCrimson
	case strings.HasPrefix(low, "bet") || strings.HasPrefix(low, "call") || strings.HasPrefix(low, "raise") || strings.HasPrefix(low, "all"):
		return arcadeEmerald
	case strings.HasPrefix(low, "show "):
		return arcadeSlate
	default:
		return arcadeGold
	}
}

// paintExtendedAmigaBoardRows extends the mahogany side rails and graduated
// dark emerald copper felt continuously behind the label and button rows so
// cards and action controls share one unified Amiga poker board.
func paintExtendedAmigaBoardRows(d *Canvas, tableX, startY, endY, rivetY int) {
	feltStops := [...]cell.Color{
		cell.Hex("#0B2824"),
		cell.Hex("#0A2420"),
		cell.Hex("#09201D"),
		cell.Hex("#081D1A"),
	}
	edgeFelt := cell.Hex("#061916")
	mahogLOut := cell.RGB(132, 78, 42)
	mahogLIn := cell.RGB(58, 28, 22)
	mahogRIn := cell.RGB(58, 28, 22)
	mahogROut := cell.RGB(96, 52, 28)
	rivetL := cell.Hex("#F6D67A")
	rivetR := cell.Hex("#D8B058")

	for r := startY; r <= endY; r++ {
		if r < 0 || r >= d.H {
			continue
		}
		row := d.row(r)
		felt := feltStops[min(len(feltStops)-1, max(0, r-startY))]
		isRivet := r == rivetY
		put := func(dx int, cl cell.Cell) {
			xx := tableX + dx
			if xx >= 0 && xx < d.W {
				row[xx] = cl
			}
		}
		if isRivet {
			put(0, cell.Cell{Rune: '▀', FG: rivetL, BG: mahogLOut})
		} else {
			put(0, cell.Cell{Rune: ' ', BG: mahogLOut})
		}
		put(1, cell.Cell{Rune: ' ', BG: mahogLIn})
		put(2, cell.Cell{Rune: ' ', BG: edgeFelt})
		for x := 3; x < amigaTableW-3; x++ {
			put(x, cell.Cell{Rune: ' ', BG: felt})
		}
		put(amigaTableW-3, cell.Cell{Rune: ' ', BG: edgeFelt})
		put(amigaTableW-2, cell.Cell{Rune: ' ', BG: mahogRIn})
		if isRivet {
			put(amigaTableW-1, cell.Cell{Rune: '▀', FG: rivetR, BG: mahogROut})
		} else {
			put(amigaTableW-1, cell.Cell{Rune: ' ', BG: mahogROut})
		}
	}
}

// drawAmigaBottomRail closes the unified poker board on row 15 with a beveled
// mahogany & antique-brass rail whose specular rivets align vertically with the
// top rail. It also acts as a physical 1-row anti-misclick barrier above the
// Space: Hide cards / F1: Help footer.
func drawAmigaBottomRail(d *Canvas, tableX, y int) {
	if y < 0 || y >= d.H {
		return
	}
	row := d.row(y)
	for x := range amigaTableW {
		xx := tableX + x
		if xx < 0 || xx >= d.W {
			continue
		}
		topCol := cell.RGB(96, 56, 28)
		switch {
		case x == 0 || x == amigaTableW-1:
			topCol = cell.RGB(74, 38, 22)
		case x == 1 || x == amigaTableW-2:
			topCol = cell.RGB(134, 88, 42)
		}
		botCol := cell.RGB(196, 154, 72)
		switch {
		case x == 0 || x == amigaTableW-1:
			botCol = cell.RGB(98, 64, 28)
		case x == 2 || x == 3 || x == amigaTableW-4 || x == amigaTableW-3:
			botCol = cell.RGB(250, 224, 138)
		case x%24 == 10 || x%24 == 11:
			botCol = cell.RGB(240, 206, 114)
		}
		row[xx] = cell.Cell{Rune: '▀', FG: topCol, BG: botCol}
	}
}

// renderAmigaActionBar draws the centered row of 2-row Arcade Keycaps (Förslag 2)
// and matching 5x2 bet +/- steppers directly on the extended emerald baize.
func (m *Model) renderAmigaActionBar(d *Canvas, tableX, actionY int, withSteppers bool, t Theme) {
	actions := m.actions()
	hasSteppers := false
	if withSteppers && m.Phase == "bet" {
		if _, _, ok := m.betAmountRange(); ok {
			hasSteppers = true
		}
	}
	if len(actions) == 0 && !hasSteppers {
		return
	}

	const (
		actionGap  = 2
		stepperGap = 3
		stepPair   = 1
		stepW      = 5
	)
	widths := make([]int, len(actions))
	totalW := 0
	for i, lbl := range actions {
		// Generous padding (min 10 cols, +6 cols for room around focus arrow).
		w := max(10, cell.PlainWidth(lbl)+6)
		widths[i] = w
		totalW += w
		if i > 0 {
			totalW += actionGap
		}
	}
	if hasSteppers {
		if len(actions) > 0 {
			totalW += stepperGap
		}
		totalW += stepW + stepPair + stepW
	}

	// If an unusually wide label set ever exceeds the 90-col inner baize, tighten padding slightly.
	innerLeft := tableX + 3
	innerW := amigaTableW - 6
	if totalW > innerW {
		totalW = 0
		for i, lbl := range actions {
			w := max(8, cell.PlainWidth(lbl)+4)
			widths[i] = w
			totalW += w
			if i > 0 {
				totalW += actionGap
			}
		}
		if hasSteppers {
			if len(actions) > 0 {
				totalW += stepperGap
			}
			totalW += stepW + stepPair + stepW
		}
	}

	x := innerLeft + max(0, (innerW-totalW)/2)
	baizeShadow := cell.Hex("#030E0C")

	for i, lbl := range actions {
		id := ""
		if i < len(actionHitIDs) {
			id = actionHitIDs[i]
		} else {
			id = "action:" + string(rune('0'+i))
		}
		focused := m.Focus == "actions" && m.Action == i
		w := d.drawArcadeKeycap(x, actionY, lbl, id, amigaActionKind(lbl), focused, 2, widths[i], 0, baizeShadow, 0, true, t)
		x += w + actionGap
	}

	if hasSteppers {
		if len(actions) > 0 {
			// Replace trailing actionGap with exact stepperGap (3 cols after last action).
			x += stepperGap - actionGap
		}
		minus := m.sym("−", "-")
		stepButtons := [2]struct {
			label, id string
		}{{"+", "bet-plus"}, {minus, "bet-minus"}}
		for idx, sb := range stepButtons {
			var flash cell.Color
			if !m.betFeedbackUntil[idx].IsZero() {
				flash = cell.Hex(t.Good)
			}
			focused := m.Focus == sb.id
			w := d.drawArcadeKeycap(x, actionY, sb.label, sb.id, arcadeStepper, focused, 2, stepW, 0, baizeShadow, flash, false, t)
			x += w + stepPair
		}
	}
}

func (m *Model) renderAmigaDrawer(c *Canvas, t Theme) {
	g := m.geometry()
	d := newCanvas(m.W-2, g.DrawerH, t.Panel)
	d.ASCII = m.Config.ASCII
	defer d.release()
	d.HoverID = m.HoverID

	// Row 0..1: Result banner (if settled) + crisp phase text on velvet header
	if text, color, ok := m.settledOutcome(t); ok {
		m.drawResultBanner(d, 0, 0, d.W, text, color, t)
		d.putStyled(3, 1, m.phaseText(), t.Accent, t.Panel, true)
	} else {
		d.putRepeat(0, 0, '─', d.W, t.Accent, t.Panel, false)
		d.putStyled(3, 1, m.phaseText(), t.Accent, t.Panel, true)
	}
	if m.Stage >= 1 && m.Stage <= 4 {
		stageLbl := "Stage " + string(rune('0'+m.Stage)) + "/4"
		sx := d.W - 3 - cell.PlainWidth(stageLbl)
		if sx > 3+cell.PlainWidth(m.phaseText())+2 {
			d.putStyled(sx, 1, stageLbl, t.Muted, t.Panel, true)
		}
	}

	// Build 5 Amiga card specs from live game or demo hand
	var specs [5]amigaCardSpec
	for i := range 5 {
		var rankStr string
		var suitID game.Suit
		if m.Game != nil {
			card := m.Game.Hand(0)[i]
			rankStr = amigaRankString(card.Rank)
			suitID = card.Suit
		} else {
			demoRanks := [5]string{"A", "K", "Q", "J", "9"}
			if m.Phase == "win" {
				demoRanks = [5]string{"A", "A", "A", "K", "K"}
			}
			demoSuits := [5]game.Suit{game.Spades, game.Hearts, game.Clubs, game.Diamonds, game.Spades}
			rankStr = demoRanks[i]
			suitID = demoSuits[i]
		}
		faceDown := m.cardFaceDown(i) || (m.Game == nil && m.inDrawPhase() && !m.Held[i])
		specs[i] = amigaCardSpec{
			rank:     rankStr,
			suit:     suitID,
			faceDown: faceDown,
			focused:  m.DrawerOpen && m.Focus == "cards" && i == m.SelectedCard,
			hovered:  d.HoverID == cardHitIDs[i],
			replaced: m.Replaced[i],
		}
	}

	var rgb [amigaTableW * amigaPixH20 * 3]byte
	pulseStep := int((m.livingFX.t24 / 8) % 6)
	paintAmigaBaizeWithCards(rgb[:], amigaPixH20, specs, pulseStep, !m.Config.ReducedMotion)
	tableX := max(0, (d.W-amigaTableW)/2)
	blitAmigaRGBToCanvas(d, tableX, 2, amigaPixH20, rgb[:])

	// Extend mahogany rails & emerald baize behind label row (12) and 2-row buttons (13..14)
	paintExtendedAmigaBoardRows(d, tableX, 12, 14, 13)

	// Register exact hit boxes over all 5 Amiga cards + render KEEP/DISCARD/NEW on the felt (row 12)
	const feltLabelBG = "#0B2824"
	for i := range 5 {
		cx := tableX + amigaCardX0[i]
		if m.Phase == "new" || m.Phase == "hold" {
			d.hit(cardHitIDs[i], cx, 2, amigaCardW, 11)
		}
		label, color := m.cardLabel(i, t)
		if i == m.SelectedCard && m.Focus == "cards" {
			bg := "#74ECF6"
			if specs[i].faceDown {
				bg = "#F4BC4A"
			}
			lbl := " ▸ " + label + " "
			pad := max(0, (amigaCardW-cell.PlainWidth(lbl))/2)
			d.putStyled(cx+pad, 12, lbl, "#12181E", bg, true)
		} else if label != "" {
			if label == "KEEP" {
				color = "#C8D6CE"
			}
			pad := max(0, (amigaCardW-cell.PlainWidth(label))/2)
			d.putStyled(cx+pad, 12, label, color, feltLabelBG, true)
		}
	}

	// Rows 13..14: Centered 2-row Arcade Keycaps + matching 5x2 bet +/- steppers on the baize
	m.renderAmigaActionBar(d, tableX, 13, true, t)

	// Row 15: Matching riveted mahogany & antique-brass bottom rail (physical barrier above footer)
	drawAmigaBottomRail(d, tableX, 15)

	m.blitDrawer(c, d, g)
}

func (m *Model) renderAmigaShowdownDrawer(c *Canvas, t Theme) {
	g := m.geometry()
	d := newCanvas(m.W-2, g.DrawerH, t.Panel)
	d.ASCII = m.Config.ASCII
	defer d.release()
	d.HoverID = m.HoverID

	show := m.Showdown
	name := m.character().Name
	heading, headingColor := strings.ToUpper(name)+"'S HAND", t.Bad
	accRGB := [3]byte{224, 122, 122}
	if show.ShowMine {
		heading, headingColor = "YOUR HAND", t.Good
		accRGB = [3]byte{148, 201, 170}
	}
	d.putStyled(3, 0, heading, headingColor, t.Panel, true)
	if m.Stage >= 1 && m.Stage <= 4 {
		stageLbl := "Stage " + string(rune('0'+m.Stage)) + "/4"
		sx := d.W - 3 - cell.PlainWidth(stageLbl)
		if sx > 3+cell.PlainWidth(heading)+2 {
			d.putStyled(sx, 0, stageLbl, t.Muted, t.Panel, true)
		}
	}
	if text, color, ok := m.settledOutcome(t); ok {
		m.drawResultBanner(d, 0, 1, d.W, text, color, t)
	} else {
		d.putRepeat(0, 1, '─', d.W, t.Accent, t.Panel, false)
	}

	hand := show.OppHand
	if show.ShowMine {
		hand = show.HumanHand
	}
	var specs [5]amigaCardSpec
	for i := range 5 {
		specs[i] = amigaCardSpec{
			rank:   amigaRankString(hand[i].Rank),
			suit:   hand[i].Suit,
			accent: accRGB,
			hasAcc: true,
		}
	}
	var rgb [amigaTableW * amigaPixH18 * 3]byte
	paintAmigaBaizeWithCards(rgb[:], amigaPixH18, specs, 1, false)
	tableX := max(0, (d.W-amigaTableW)/2)
	blitAmigaRGBToCanvas(d, tableX, 2, amigaPixH18, rgb[:])

	// Extend mahogany rails & emerald baize behind hand scores (rows 11..12) and 2-row buttons (13..14)
	paintExtendedAmigaBoardRows(d, tableX, 11, 14, 13)

	d.putStyled(tableX+4, 11, name+"'s hand: "+describeScore(show.OppScore), t.Text, "#0B2824", false)
	d.putStyled(tableX+4, 12, "Your hand: "+describeScore(show.HumanScore), t.Text, "#0A2420", false)

	m.renderAmigaActionBar(d, tableX, 13, false, t)
	drawAmigaBottomRail(d, tableX, 15)

	m.blitDrawer(c, d, g)
}
