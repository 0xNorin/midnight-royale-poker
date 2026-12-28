package ui

import (
	tea "charm.land/bubbletea/v2"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/art"
	"midnight-royale/internal/cell"
	"midnight-royale/internal/game"
	"midnight-royale/internal/introanim"
	"midnight-royale/internal/sfw"
	"strings"
)

const completedGold = "#DDB979"

func (m *Model) View() tea.View {
	c := m.render()
	out := c.String()
	c.release()
	if m.Screen == exitScreen {
		out = exitLinkedURLs.Replace(out)
	} else if m.Modal == "highscores" {
		out = highScoresWebLinkReplacer.Replace(out)
	}
	v := tea.NewView(out)
	v.AltScreen = true
	if m.Screen == exitScreen {
		// Leave mouse handling to the terminal so OSC 8 links can be clicked
		// or copied without triggering game input or accidental exit.
		v.MouseMode = tea.MouseModeNone
	} else {
		v.MouseMode = tea.MouseModeAllMotion
	}
	v.ReportFocus = true
	v.WindowTitle = "Midnight Royale"
	return v
}
func (m *Model) render() *Canvas {
	t := m.theme()
	c := newCanvas(m.W, m.H, t.BG)
	c.ASCII = m.Config.ASCII
	defer func() { m.cacheHoverHits(c) }()
	if m.hoverEnabled() {
		c.HoverID = m.HoverID
	}
	if m.Screen == exitScreen {
		m.exitScreen(c, t)
		return c
	}
	if m.W < 100 || m.H < 35 {
		m.resizeHint(c, t)
		return c
	}
	if m.Modal != "help" {
		m.helpBackdrop = nil
	}
	if m.Modal == "help" && m.helpBackdrop != nil {
		copy(c.Cells, m.helpBackdrop.Cells)
		m.modal(c, t)
		return c
	}
	if m.Screen == "opening" {
		m.opening(c, t)
	} else if m.Screen == adultContentScreen {
		m.adultContent(c, t)
	} else {
		m.header(c, t)
		switch m.Screen {
		case "collection":
			m.collectionScreen(c, t)
		case "select":
			m.picker(c, t)
		case "gallery":
			m.gallery(c, t)
		case "intro":
			m.portrait(c, t)
			m.intro(c, t)
		case "game":
			m.portrait(c, t)
			if m.Phase == "victory" {
				m.victoryPlaque(c, t)
			}
			if m.Phase != "victory" && m.Phase != "match" && m.Reveal > 0 {
				m.drawer(c, t)
			}
		case "settings":
			m.settings(c, t)
		}
		m.footer(c, t)
	}
	if m.Modal != "" {
		m.modal(c, t)
	}
	return c
}
func (m *Model) opening(c *Canvas, t Theme) {
	if m.Assets.Intro == nil {
		c.centerStyled(8, "M I D N I G H T   R O Y A L E", t.Accent, t.BG, true)
		c.centerStyled(11, "HEADS-UP FIVE-CARD DRAW", t.Text, t.BG, true)
		c.centerStyled(14, "Press Enter or Space to take your seat", t.Hot, t.BG, true)
		m.helpControl(c, t, m.OpeningFocus == 1)
		return
	}
	sec := m.openingSeconds()
	layout := m.introRenderer.RenderInto(c.Cells, m.W, m.H, sec, introanim.Options{
		ASCII:         m.Config.ASCII,
		ButtonFocused: m.OpeningFocus == 0,
	})
	if layout.PromptVisible {
		c.hit("activate", layout.ButtonX, layout.ButtonY, layout.ButtonW, 1)
	}
	m.helpControl(c, t, m.OpeningFocus == 1)
}

func (m *Model) header(c *Canvas, t Theme) {
	c.putStyled(0, 0, " MIDNIGHT ROYALE", t.Accent, t.Panel, true)
	if m.Screen == "game" {
		label := "Menu"
		id := "menu"
		if m.Phase == "victory" {
			id = "victory-menu"
		}
		x := (m.W - (len(label) + 2)) / 2
		c.button(x, 0, label, id, m.HeaderMenuFocus, t)
	} else if m.profileAvailableOnScreen() {
		m.renderHeaderProfileButton(c, t)
	}
	if ctx := m.headerContext(); ctx != "" {
		w := cell.PlainWidth(ctx) + 2
		c.putStyled(m.W-w, 0, ctx, t.Muted, t.BG, false)
		c.putRepeat(m.W-2, 0, ' ', 2, t.Muted, t.BG, false)
	}
	rule := '─'
	if m.Config.ASCII {
		rule = '-'
	}
	c.putRepeat(0, 1, rule, m.W, t.Accent, t.BG, false)
}
func (m *Model) footer(c *Canvas, t Theme) {
	y := m.H - 1
	// Right-aligned controls: Space toggle during play, Victory menu on Stage 05, plus shared F1 Help.
	if m.Screen == "game" && m.Phase != "victory" {
		space := "Space: Show cards"
		if m.DrawerOpen {
			space = "Space: Hide cards"
		}
		x := m.W - 2
		x -= len(" F1: Help ")
		c.drawCalmFooterButton(x, y, "F1: Help", "help", false, t)
		x -= 2
		x -= len(space) + 2
		c.drawCalmFooterButton(x, y, space, "drawer", false, t)
	} else if m.Screen == "game" && m.Phase == "victory" {
		vLabel := "Esc/Space: Menu"
		x := m.W - 2
		x -= len(" F1: Help ")
		c.drawCalmFooterButton(x, y, "F1: Help", "help", false, t)
		x -= 2
		x -= len(vLabel) + 2
		c.drawCalmFooterButton(x, y, vLabel, "victory-menu", false, t)
	} else {
		m.helpControl(c, t, false)
	}
	// Left-aligned live status; the DEV hint takes priority over status.
	if m.devEnabled() {
		c.putStyled(0, y, " DEV  F3: Screen  F4: State  F5: Character  F6: Image  F12: Inspector  Q: Quit", t.Muted, t.BG, false)
	} else if m.Screen == "game" {
		if m.Phase == "victory" {
			if m.Profile != nil && m.Profile.Available() && !m.Profile.Attached() && m.guestVictoryHintPending {
				c.putStyled(0, y, " You won! · Save progress from Character Selection with P.", t.Text, t.Panel, false)
			} else {
				c.putStyled(0, y, " You won! · "+m.character().Name+" defeated", t.Text, t.Panel, false)
			}
		} else if m.Game != nil {
			m.drawRealGameSummary(c, 0, y, t)
		} else {
			c.putStyled(0, y, " You 975 · Pot 50 · "+m.character().Name+" 975", t.Text, t.Panel, false)
		}
	} else if m.Screen == "collection" {
		if m.profileBanner != "" {
			c.putStyled(1, y, m.profileBanner, t.Good, t.BG, true)
		} else {
			c.putStyled(0, y, "← → choose collection · Enter open · H online high scores · Esc back", t.Muted, t.BG, false)
		}
	} else if m.Screen == "select" {
		if m.profileBanner != "" {
			c.putStyled(1, y, m.profileBanner, t.Good, t.BG, true)
		} else {
			c.putStyled(0, y, " ← → choose · ↓ actions · Tab next · Enter/Space open · Esc back", t.Muted, t.BG, false)
		}
	}
}

// resizeHint renders a welcoming frameless Amiga resize screen when the
// terminal is below the minimum 100x35. On typical default terminal sizes
// (e.g. 80x24, 83x34, 120x30) the 100% SFW winking Check-in concierge stands
// directly on the subtle 4x4 Bayer wallpaper at maximum crisp size alongside
// live WIDTH/HEIGHT gauges; on smaller windows it collapses smoothly without
// clipping and recenters on every resize event.
func (m *Model) resizeHint(c *Canvas, t Theme) {
	w, h := m.W, m.H
	if w <= 0 || h <= 0 {
		return
	}

	// Ultra-tiny fallback (< 44 cols or < 12 rows): minimal centered text.
	if w < 44 || h < 12 {
		type line struct {
			text  string
			color string
			bold  bool
		}
		var lines []line
		if w < 30 || h < 10 {
			lines = []line{
				{"MIDNIGHT ROYALE", t.Accent, true},
				{"Resize the terminal to continue", t.Text, false},
				{fmt.Sprintf("Current: %d × %d · Q: Quit", w, h), t.Hot, false},
			}
			if m.Config.ASCII {
				lines[2].text = fmt.Sprintf("Current: %d x %d - Q: Quit", w, h)
			}
		} else {
			lines = []line{
				{"MIDNIGHT ROYALE", t.Accent, true},
				{"Resize the terminal to continue", t.Text, false},
				{"Minimum: 100 columns × 35 rows", t.Muted, false},
				{fmt.Sprintf("Current: %d × %d · Q: Quit", w, h), t.Hot, false},
			}
			if m.Config.ASCII {
				lines[2].text = "Minimum: 100 columns x 35 rows"
				lines[3].text = fmt.Sprintf("Current: %d x %d - Q: Quit", w, h)
			}
		}
		contentW := min(44, max(20, w-4))
		var rendered []string
		for _, ln := range lines {
			for _, part := range strings.Split(ansi.Wrap(ln.text, contentW, ""), "\n") {
				rendered = append(rendered, paint(part, ln.color, t.BG, ln.bold))
			}
		}
		startY := max(0, (h-len(rendered))/2)
		for i, r := range rendered {
			x := max(0, (w-ansi.StringWidth(r))/2)
			c.put(x, startY+i, r)
		}
		return
	}

	wp := collectionWallpaper(CollectionGrandRivieraHotel)
	if !m.Config.ASCII {
		c.drawBayerWallpaper(0, h-1, wp)
	}

	// Subtle outer corner drag cues right at the viewport corners.
	if !m.Config.ASCII {
		cueColor := cell.Hex("#7E6B52")
		c.putStyledOverWallpaper(1, 0, "↖", cueColor, wp, cell.Hex(t.BG), false)
		c.putStyledOverWallpaper(w-2, 0, "↗", cueColor, wp, cell.Hex(t.BG), false)
		c.putStyledOverWallpaper(1, h-1, "↙", cueColor, wp, cell.Hex(t.BG), false)
		c.putStyledOverWallpaper(w-2, h-1, "↘", cueColor, wp, cell.Hex(t.BG), false)
	}

	// Pick largest clean even portrait side that leaves room for the right-hand
	// text column (>= 39 cols) and the 1-row gold counter rail beneath her.
	const (
		minCols = 100
		minRows = 35
	)
	var portraitSide int
	hasSprite := !m.Config.ASCII && m.Assets != nil && m.Assets.CheckIn != nil && m.Assets.CheckIn.Sprite(56) != nil
	if hasSprite && w >= 72 && h >= 17 {
		maxByW := w - 43 // leaves >= 39 cols text + gap + margins (zero truncation)
		maxByH := (h - 3) * 2
		side := min(60, min(maxByW, maxByH))
		side &^= 1 // even
		if side >= 28 {
			portraitSide = side
		}
	}

	goldHex := "#DDB979"
	brightGoldHex := "#FFE1A1"
	creamHex := "#F3EDDE"
	mutedHex := "#ABA6B7"
	goodHex := "#6BE8AA"
	needHex := "#F692B5"

	// Horizontal & vertical layout: center [portrait + gap + text] above the
	// antique-brass reception counter rail so she appears behind the desk.
	tx, tw := 2, w-4
	contentH := 12
	if h < 15 {
		contentH = 11
	}
	sy := max(1, (h-contentH)/2)

	if portraitSide > 0 {
		pRows := portraitSide / 2
		gap := 2
		if w < 88 {
			gap = 1
		}
		textColW := min(43, max(39, w-portraitSide-gap-3))
		groupW := portraitSide + gap + textColW
		gx := max(1, (w-groupW)/2)
		py := max(1, (h-(pRows+1))/2)
		deskY := py + pRows

		// Choose the closest native sprite >= portraitSide for crisp scaling.
		sp := m.Assets.CheckIn.Sprite(56)
		if portraitSide > 56 {
			if sp60 := m.Assets.CheckIn.Sprite(60); sp60 != nil {
				sp = sp60
			}
		}
		sp.DrawScaledTransparent(c.Cells, c.W, c.H, gx, py, portraitSide, 4)

		// Antique-brass & mahogany hotel counter rail sweeping cleanly below
		// her silhouette with specular highlights and a soft translucent shadow.
		if deskY < h-1 {
			lineX := 2
			lineW := max(4, w-4)
			row := c.row(deskY)
			for i := range lineW {
				xx := lineX + i
				topBrass := cell.Hex("#DFB65C")
				botWood := cell.Hex("#58301A")
				switch {
				case i == 0 || i == lineW-1:
					topBrass = cell.Hex("#8E642E")
					botWood = cell.Hex("#3E1E12")
				case i == 2 || i == 3 || i == lineW-4 || i == lineW-3:
					topBrass = cell.Hex("#FEE894")
					botWood = cell.Hex("#764622")
				case lineW >= 40 && (i%20 == 10 || i%20 == 11):
					topBrass = cell.Hex("#F6D67A")
				}
				row[xx] = cell.Cell{Rune: '▀', FG: topBrass, BG: botWood}
			}
			if deskY+1 < h-1 {
				c.darkenRect(lineX+1, deskY+1, max(0, lineW-2), 1, 45, 100)
			}
		}

		tx = gx + portraitSide + gap
		tw = min(textColW, w-1-tx)
		// Vertically center the text column cleanly above the gold counter rail.
		sy = py + max(0, (pRows-contentH)/2)
	} else {
		tw = min(46, w-4)
		tx = (w - tw) / 2
	}

	bgFallback := cell.Hex(t.BG)
	putText := func(x, y int, s, fg string, bold bool) {
		if y < 0 || y >= h || x < 0 || x >= w {
			return
		}
		limit := min(w, tx+tw) - x
		if limit <= 0 {
			return
		}
		if cell.PlainWidth(s) > limit {
			s = ansi.Truncate(s, limit, "")
		}
		c.putStyledOverWallpaper(x, y, s, cell.Hex(fg), wp, bgFallback, bold)
	}
	centerText := func(y int, s, fg string, bold bool) {
		sw := cell.PlainWidth(s)
		if sw > tw {
			s = ansi.Truncate(s, tw, "")
			sw = cell.PlainWidth(s)
		}
		putText(tx+(tw-sw)/2, y, s, fg, bold)
	}

	// Header + divider.
	header := m.sym("✦  MIDNIGHT ROYALE  ✦", "* MIDNIGHT ROYALE *")
	if cell.PlainWidth(header) > tw {
		header = "MIDNIGHT ROYALE"
	}
	centerText(sy, header, brightGoldHex, true)

	divW := min(26, max(10, tw-8))
	halfDiv := max(3, (divW-3)/2)
	divGlyph := m.sym("─", "-")
	divMid := m.sym(" ♦ ", " * ")
	divider := strings.Repeat(divGlyph, halfDiv) + divMid + strings.Repeat(divGlyph, halfDiv)
	centerText(sy+1, divider, goldHex, false)

	// Concierge quote (Option C, adapting wider/taller dynamically).
	quote1 := `"Relax — size isn't everything."`
	if m.Config.ASCII {
		quote1 = `"Relax - size isn't everything."`
	}
	quote2 := "Just stretch the window a little wider."
	if w >= minCols && h < minRows {
		quote2 = "Just pull the window a little taller."
	}
	centerText(sy+3, quote1, creamHex, true)
	centerText(sy+4, quote2, mutedHex, false)

	// Live WIDTH and HEIGHT gauges.
	barW := min(14, max(8, tw-22))
	drawGauge := func(y int, label string, cur, want int, dirSym string) {
		ok := cur >= want
		n := 0
		if ok {
			n = barW
		} else if want > 0 && cur > 0 {
			n = min(barW-1, (cur*barW+want/2)/want)
			if n < 1 {
				n = 1
			}
		}
		fGlyph, eGlyph := m.sym("█", "#"), m.sym("░", "-")
		filled := strings.Repeat(fGlyph, n)
		empty := strings.Repeat(eGlyph, barW-n)
		statusSym := dirSym
		barColor := needHex
		numColor := brightGoldHex
		if ok {
			statusSym = m.sym("✓", "OK")
			barColor = goodHex
			numColor = goodHex
		}
		statStr := fmt.Sprintf("%3d/%-3d", cur, want)
		totalW := 6 + 2 + barW + 2 + len(statStr) + 2 + cell.PlainWidth(statusSym)
		gx := tx + max(0, (tw-totalW)/2)
		putText(gx, y, fmt.Sprintf("%-6s", label), mutedHex, true)
		putText(gx+8, y, filled, barColor, false)
		if n < barW {
			putText(gx+8+n, y, empty, "#433C56", false)
		}
		putText(gx+8+barW+2, y, statStr, numColor, true)
		putText(gx+8+barW+2+len(statStr)+2, y, statusSym, barColor, true)
	}

	gaugeY := sy + 6
	drawGauge(gaugeY, "WIDTH", w, minCols, m.sym("↔", "<>"))
	drawGauge(gaugeY+1, "HEIGHT", h, minRows, m.sym("↕", "^v"))

	minRow := gaugeY + 3
	if contentH == 11 {
		minRow = gaugeY + 2
	}
	minText := "Minimum: 100 columns × 35 rows"
	if m.Config.ASCII {
		minText = "Minimum: 100 columns x 35 rows"
	}
	centerText(minRow, minText, mutedHex, false)

	footerY := minRow + 2
	if footerY >= h-1 {
		footerY = h - 2
	}
	sep := m.sym("·", "-")
	hintLeft := "Drag edges " + sep + " Maximize " + sep + " "
	quitText := "Q: Quit"
	footW := cell.PlainWidth(hintLeft) + len(quitText)
	if footW <= tw {
		fx := tx + (tw-footW)/2
		putText(fx, footerY, hintLeft, mutedHex, false)
		putText(fx+cell.PlainWidth(hintLeft), footerY, quitText, needHex, true)
	} else {
		centerText(footerY, quitText, needHex, true)
	}
}

func (m *Model) sceneSFWDecision(charID string, stage int) sfw.Decision {
	var policy *sfw.Policy
	var packHash string
	if m.Assets != nil {
		policy = m.Assets.SFWPolicy
		packHash = m.Assets.ArtPackSHA256
	}
	if policy == nil {
		policy = sfw.DefaultPolicy()
	}
	return policy.Resolve(packHash, charID, stage, m.ArtworkMode)
}

func (m *Model) portrait(c *Canvas, t Theme) {
	g := m.geometry()
	m.paintScenePortrait(c, t, m.character().ID, m.Stage, m.Scroll, g)
}

// paintScenePortrait resolves the SFW display decision for (charID, stage),
// draws either an opaque safe cover or the approved base scene + gameplay
// animation overlays, and applies any SFW mask rectangles AFTER animation so
// no frame or overlay can ever paint past a mask. Shared *art.Art is never
// mutated.
func (m *Model) paintScenePortrait(c *Canvas, t Theme, charID string, stage, scroll int, g Geometry) {
	if m.Assets == nil || m.Assets.Art == nil {
		c.text(3, 5, "Artwork unavailable. Check the asset bundle; no substitute is displayed.", t)
		return
	}
	dec := m.sceneSFWDecision(charID, stage)
	if dec.Kind == sfw.DecisionOpaqueCover {
		m.paintOpaqueSFWCover(c, t, g)
		return
	}
	a := m.Assets.Art[artKey(charID, dec.DisplayStage)]
	if a == nil {
		if m.ArtworkMode == sfw.ModeSFW {
			m.paintOpaqueSFWCover(c, t, g)
			return
		}
		c.text(3, 5, "Artwork unavailable. Check the asset bundle; no substitute is displayed.", t)
		return
	}
	m.paintPortrait(c, t, a, scroll, g, dec)
}

func (m *Model) paintOpaqueSFWCover(c *Canvas, t Theme, g Geometry) {
	if g.ArtH <= 0 {
		return
	}
	x0 := max(0, g.ArtX)
	w := min(sceneColumns, c.W-x0)
	if w <= 0 {
		return
	}
	c.fillColor(x0, g.ArtY, w, g.ArtH, sfw.OpaqueBlack)
	boxW := min(56, w-4)
	boxH := min(9, g.ArtH-2)
	if boxW >= 24 && boxH >= 5 {
		bx := x0 + (w-boxW)/2
		by := g.ArtY + (g.ArtH-boxH)/2
		c.box(bx, by, boxW, boxH, t)
		centerInBox := func(y int, s, fg string, bold bool) {
			if y > by && y < by+boxH-1 {
				c.putStyled(bx+(boxW-cell.PlainWidth(s))/2, y, s, fg, t.Panel, bold)
			}
		}
		centerInBox(by+2, "SAFE ARTWORK COVER", t.Accent, true)
		centerInBox(by+4, "Covered in SFW mode.", t.Text, false)
		centerInBox(by+6, "This scene is hidden until verified.", t.Muted, false)
	}
}

// paintPortrait is the shared, read-only renderer used by gameplay and the
// Gallery. Callers own their cursor/scroll state and availability decision.
func (m *Model) paintPortrait(c *Canvas, t Theme, a *art.Art, scroll int, g Geometry, dec sfw.Decision) {
	c.art(g.ArtX, g.ArtY, a, scroll, g.ArtH)
	if m.Screen == "game" {
		m.applyActivePortraitPatches(c, g, scroll)
	}
	m.applyActiveLivingFX(c, a, g, scroll)
	if dec.Kind == sfw.DecisionRenderMasked {
		sfw.ApplyRects(c.Cells, c.W, c.H, g.ArtX, g.ArtY, g.ArtH, scroll, dec.Rects)
	}
	c.markScrollRows(g, a, scroll)
	contentH := a.Height
	thumb := max(1, g.ArtH*g.ArtH/max(1, contentH))
	maxScroll := max(0, contentH-g.ArtH)
	top := 0
	if maxScroll > 0 {
		top = scroll * max(0, g.ArtH-thumb) / maxScroll
	}
	bgc := cell.Hex(t.BG)
	mutedC := cell.Hex(t.Muted)
	accentC := cell.Hex(t.Accent)
	trackRune, thumbRune := '│', '┃'
	if m.Config.ASCII {
		trackRune, thumbRune = '|', '#'
	}
	for row := 0; row < g.ArtH; row++ {
		yy := g.ArtY + row
		if yy < 0 || yy >= c.H || m.W-2 < 0 || m.W-2 >= c.W {
			continue
		}
		if row >= top && row < top+thumb {
			c.row(yy)[m.W-2] = cell.Cell{Rune: thumbRune, FG: accentC, BG: bgc}
		} else {
			c.row(yy)[m.W-2] = cell.Cell{Rune: trackRune, FG: mutedC, BG: bgc}
		}
	}
}

// markScrollRows makes scrolling artwork cheap. The terminal library finds rows
// that moved by comparing characters without their colours, and to it every row
// of half blocks looks the same, so it would repaint the whole picture for each
// step. Every eleventh row therefore gets its own pattern of no-break spaces in
// the margin: invisible to the player, but enough to recognise the shift and let
// the terminal scroll by itself. That is 5 kB per step instead of 130 kB.
func (c *Canvas) markScrollRows(g Geometry, a *art.Art, scroll int) {
	var margin []int
	for x := 0; x < c.W-2 && len(margin) < 3; x++ {
		if x < g.ArtX || x >= g.ArtX+a.Width {
			margin = append(margin, x)
		}
	}
	for y := range min(g.ArtH, a.Height-scroll) {
		if (y+scroll)%11 != 0 {
			continue
		}
		id := (y+scroll)/11 + 1
		for bit, x := range margin {
			if id>>bit&1 != 0 {
				c.row(g.ArtY + y)[x].Rune = '\u00a0'
			}
		}
	}
}

var cardHitIDs = [5]string{"card:0", "card:1", "card:2", "card:3", "card:4"}
var actionHitIDs = [6]string{"action:0", "action:1", "action:2", "action:3", "action:4", "action:5"}

func (m *Model) suitRune(s game.Suit) rune {
	if m.Config.ASCII {
		return [4]rune{'C', 'D', 'H', 'S'}[s]
	}
	return [4]rune{'♣', '♦', '♥', '♠'}[s]
}

func (m *Model) drawer(c *Canvas, t Theme) {
	if m.Showdown != nil {
		m.showdownDrawer(c, t)
		return
	}
	if !m.Config.ASCII {
		m.renderAmigaDrawer(c, t)
		return
	}
	g := m.geometry()
	d := newCanvas(m.W-2, g.DrawerH, t.Panel)
	d.ASCII = m.Config.ASCII
	defer d.release()
	d.HoverID = m.HoverID
	pt := t
	pt.BG = t.Panel
	hz := '─'
	if m.Config.ASCII {
		hz = '-'
	}
	d.putRepeat(0, 0, hz, d.W, t.Accent, t.Panel, false)
	// Row 1–2: contextual instruction. A settled hand renders a prominent
	// banner with its explanation (fold, winning hand) directly below it.
	if text, color, ok := m.settledOutcome(t); ok {
		m.drawResultBanner(d, 0, 1, d.W, text, color, t)
		d.putStyled(3, 2, m.phaseText(), t.Accent, t.Panel, true)
	} else {
		d.putStyled(3, 1, m.phaseText(), t.Accent, t.Panel, true)
	}
	// Row 2 is blank in the normal case; a result banner uses it for the explanation.
	cw := 13
	gap := 3
	start := (d.W - (cw*5 + gap*4)) / 2
	for i := 0; i < 5; i++ {
		x := start + i*(cw+gap)
		m.drawCard(d, x, 3, i, cw, t)
		if m.Phase == "new" || m.Phase == "hold" {
			d.hit(cardHitIDs[i], x, 3, cw, 7)
		}
		label, color := m.cardLabel(i, t)
		if i == m.SelectedCard && m.Focus == "cards" {
			label = m.sym("▸ ", "> ") + label
			color = t.Accent
		}
		d.putPadded(x, 10, cw, label, color, t.Panel, true)
	}
	actionY := 12
	actions := m.actions()
	x := m.betControls(d, d.W-3, actionY, t)
	for i := len(actions) - 1; i >= 0; i-- {
		label := actions[i]
		w := cell.PlainWidth(label) + 2
		x -= w
		id := ""
		if i < len(actionHitIDs) {
			id = actionHitIDs[i]
		} else {
			id = fmt.Sprintf("action:%d", i)
		}
		d.button(x, actionY, label, id, m.Focus == "actions" && m.Action == i, pt)
		x -= 2
	}
	m.blitDrawer(c, d, g)
}

// card renders one card to an ANSI string (kept for unit tests).
func (m *Model) card(i, w int, t Theme) string {
	c := newCanvas(w, 7, t.Panel)
	m.drawCard(c, 0, 0, i, w, t)
	return c.String()
}

func (m *Model) drawCard(c *Canvas, x, y, i, w int, t Theme) {
	if m.cardFaceDown(i) {
		m.drawCardBack(c, x, y, w, m.DrawerOpen && m.Focus == "cards" && i == m.SelectedCard, t)
		return
	}
	var rank byte
	var suitID game.Suit
	if m.Game != nil {
		card := m.Game.Hand(0)[i]
		rank = "--23456789TJQKA"[card.Rank]
		suitID = card.Suit
	} else {
		demoRanks := [5]byte{'A', 'K', 'Q', 'J', '9'}
		if m.Phase == "win" {
			demoRanks = [5]byte{'A', 'A', 'A', 'K', 'K'}
		}
		demoSuits := [5]game.Suit{game.Spades, game.Hearts, game.Clubs, game.Diamonds, game.Spades}
		rank = demoRanks[i]
		suitID = demoSuits[i]
	}
	suit := m.suitRune(suitID)
	ink := suitInk(suitID, t)
	border := t.Muted
	focus := m.DrawerOpen && m.Focus == "cards" && i == m.SelectedCard
	if focus {
		border = t.Accent
	} else if m.Replaced[i] {
		border = t.Good
	}
	m.drawFaceUpCard(c, x, y, w, rank, suit, ink, t.Card, border, focus || m.Replaced[i])
}

func (m *Model) drawFaceUpCard(c *Canvas, x, y, w int, rank byte, suit rune, ink, bg, border string, bold bool) {
	tl, tr, bl, br, hz, vt := '╭', '╮', '╰', '╯', '─', '│'
	if m.Config.ASCII {
		tl, tr, bl, br, hz, vt = '+', '+', '+', '+', '-', '|'
	}
	innerW := w - 2
	borderC, bgC, inkC := cell.Hex(border), cell.Hex(bg), cell.Hex(ink)
	var attr cell.Attr
	if bold {
		attr = cell.Bold
	}
	setCell := func(xx, yy int, cl cell.Cell) {
		if yy >= 0 && yy < c.H && xx >= 0 && xx < c.W {
			c.row(yy)[xx] = cl
		}
	}
	borderCell := func(r rune) cell.Cell { return cell.Cell{Rune: r, FG: borderC, BG: bgC} }
	inkCell := func(r rune) cell.Cell { return cell.Cell{Rune: r, FG: inkC, BG: bgC, Attr: attr} }
	blank := inkCell(' ')

	// Top border
	setCell(x, y, borderCell(tl))
	for k := 1; k <= innerW; k++ {
		setCell(x+k, y, borderCell(hz))
	}
	setCell(x+w-1, y, borderCell(tr))

	// 5 inner rows
	mid := (w - 3) / 2
	for r := 0; r < 5; r++ {
		yy := y + 1 + r
		if yy < 0 || yy >= c.H {
			continue
		}
		setCell(x, yy, borderCell(vt))
		for k := 1; k <= innerW; k++ {
			setCell(x+k, yy, blank)
		}
		switch r {
		case 0:
			setCell(x+1, yy, inkCell(rune(rank)))
			setCell(x+3, yy, inkCell(suit))
		case 2:
			setCell(x+1+mid, yy, inkCell(suit))
		case 4:
			setCell(x+innerW-2, yy, inkCell(suit))
			setCell(x+innerW, yy, inkCell(rune(rank)))
		}
		setCell(x+w-1, yy, borderCell(vt))
	}

	// Bottom border
	setCell(x, y+6, borderCell(bl))
	for k := 1; k <= innerW; k++ {
		setCell(x+k, y+6, borderCell(hz))
	}
	setCell(x+w-1, y+6, borderCell(br))
}

func (m *Model) drawCardBack(c *Canvas, x, y, w int, focused bool, t Theme) {
	tl, tr, bl, br, hz, vt := '╭', '╮', '╰', '╯', '─', '│'
	pat, pip := '▚', '◆'
	if m.Config.ASCII {
		tl, tr, bl, br, hz, vt = '+', '+', '+', '+', '-', '|'
		pat, pip = '#', 'o'
	}
	border := t.Muted
	if focused {
		border = t.Accent
	}
	borderC, bgC, inkC := cell.Hex(border), cell.Hex("#141127"), cell.Hex("#5C5875")
	innerW := w - 2
	half := max(0, (innerW-1)/2)
	setCell := func(xx, yy int, cl cell.Cell) {
		if yy >= 0 && yy < c.H && xx >= 0 && xx < c.W {
			c.row(yy)[xx] = cl
		}
	}
	borderCell := func(r rune) cell.Cell { return cell.Cell{Rune: r, FG: borderC, BG: bgC} }
	patCell := cell.Cell{Rune: pat, FG: inkC, BG: bgC}
	pipCell := cell.Cell{Rune: pip, FG: inkC, BG: bgC}

	setCell(x, y, borderCell(tl))
	for k := 1; k <= innerW; k++ {
		setCell(x+k, y, borderCell(hz))
	}
	setCell(x+w-1, y, borderCell(tr))
	for r := 0; r < 5; r++ {
		yy := y + 1 + r
		if yy < 0 || yy >= c.H {
			continue
		}
		setCell(x, yy, borderCell(vt))
		for k := 1; k <= innerW; k++ {
			setCell(x+k, yy, patCell)
		}
		if r == 2 {
			setCell(x+1+half, yy, pipCell)
		}
		setCell(x+w-1, yy, borderCell(vt))
	}
	setCell(x, y+6, borderCell(bl))
	for k := 1; k <= innerW; k++ {
		setCell(x+k, y+6, borderCell(hz))
	}
	setCell(x+w-1, y+6, borderCell(br))
}

// cardFaceDown reports whether slot i should render as a face-down card back:
// either it is selected for discard during the draw, or it is a freshly dealt
// replacement still waiting its turn in the reveal sequence.
func (m *Model) cardFaceDown(i int) bool {
	if m.Game == nil {
		return false
	}
	if m.dealReveal && i >= m.dealRevealed {
		return true
	}
	if m.Game.Phase() == game.Drawing && m.Game.Actor() == game.Human && !m.Held[i] {
		return true
	}
	if m.Replaced[i] && m.revealPending {
		for step, slot := range m.revealOrder {
			if slot == i && step >= m.revealStep {
				return true
			}
		}
	}
	return false
}

// inDrawPhase reports whether the human is currently choosing cards to discard.
func (m *Model) inDrawPhase() bool {
	if m.Game != nil {
		return m.Game.Phase() == game.Drawing && m.Game.Actor() == game.Human
	}
	return m.Phase == "new" || m.Phase == "hold"
}

// cardLabel returns the fixed label and color beneath a card. NEW marks a
// replacement card, DISCARD a face-down selection, KEEP the default retention.
func (m *Model) cardLabel(i int, t Theme) (string, string) {
	if m.Replaced[i] {
		return "NEW", t.Good
	}
	if m.inDrawPhase() {
		if m.Held[i] {
			return "KEEP", t.Muted
		}
		return "DISCARD", t.Accent
	}
	return "", t.Muted
}
func (m *Model) picker(c *Canvas, t Theme) {
	wp := collectionWallpaper(m.SelectedCollection)
	c.drawBayerWallpaper(2, m.H-2, wp)
	bgFallback := cell.Hex(t.BG)

	heading, sub := "Choose your opponent", "A seat is waiting for you."
	headingY, top := m.collectionBadge(c, t)
	c.centerStyledOverWallpaper(headingY, heading, cell.Hex(t.Accent), wp, bgFallback, true)
	c.centerStyledOverWallpaper(headingY+1, sub, cell.Hex(t.Muted), wp, bgFallback, false)
	per := m.perPage()
	page := m.selectedIndex() / per
	roster := m.roster()
	tileW, tileH, gap := 30, 20, 2
	start := (m.W - (tileW*per + gap*(per-1))) / 2
	for j := 0; j < per; j++ {
		i := page*per + j
		if i >= len(roster) {
			break
		}
		x := start + j*(tileW+gap)
		m.pickerTile(c, x, top, tileW, tileH, roster[i], i+1, i == m.selectedIndex(), i == m.selectedIndex() && m.SelectFocus == 0, t)
	}
	m.centeredSelectorFooter(c, top+tileH+1, t, m.selectButtons(), func(i int) bool { return m.SelectFocus == i+1 })
}

// collectionLayout computes the vertically centered row coordinates for the
// Collection Selection screen inside rows [2 .. m.H-2] so tall terminals stay
// balanced like Check-in and the Resize screen while 100x35 stays compact.
func (m *Model) collectionLayout() (statusY, artY, navY int) {
	_, hasHS := m.collectionHighScoreLine()
	hsH := 0
	if hasHS {
		hsH = 1
	}
	navRows := 1
	navGap := 0
	if !m.Config.ASCII && m.H >= 38 {
		navRows = 2
		navGap = 2 // 1-row drop shadow + 1-row breathing space before 2-row Arcade Keycaps
	} else if m.H >= 37 {
		navGap = 1
	}
	bandTop := 2
	bandH := max(1, m.H-3) // rows [2 .. m.H-2] inclusive
	blockH := hsH + collectionRows + navGap + navRows
	topY := bandTop + max(0, (bandH-blockH)/2)
	if !hasHS && m.H <= 36 {
		// Preserve classic 1-row breathing gap above the frame at minimum 100x35.
		topY = 3
	}
	statusY = topY
	artY = topY + hsH
	navY = artY + collectionRows + navGap
	maxNavY := m.H - 1 - navRows
	if navY > maxNavY {
		navY = maxNavY
	}
	return statusY, artY, navY
}

// collection renders the collection-selection screen: one framed artwork at a
// time, centred horizontally and vertically in the viewport over a subtle
// collection-matched Amiga Bayer diagonal dither, with a status marker above
// and adaptive navigation controls below.
func (m *Model) collectionScreen(c *Canvas, t Theme) {
	col := m.collection()
	wp := collectionWallpaper(m.SelectedCollection)
	c.drawBayerWallpaper(2, m.H-2, wp)
	statusY, artY, navY := m.collectionLayout()
	m.collectionStatus(c, statusY, t)

	if art := m.collectionArt(col.Art); art != nil {
		x := (m.W - collectionColumns) / 2
		c.art(x+1, artY+1, art, 0, art.Height)
		m.collectionFrame(c, x, artY, collectionColumns, collectionRows, t)
		m.collectionPlaque(c, x, artY, collectionColumns, collectionRows, t)
		c.hit("collection-art", x, artY, collectionColumns, collectionRows)
		m.collectionArrows(c, x, artY, collectionColumns, collectionRows, t)
	} else {
		c.centerStyledOverWallpaper(artY+collectionRows/2, "Artwork unavailable", cell.Hex(t.Muted), wp, cell.Hex(t.BG), false)
	}
	m.collectionNav(c, navY, t)
}

// collectionStatus renders the completed-collection high score above the artwork.
func (m *Model) collectionStatus(c *Canvas, y int, t Theme) {
	if hs, ok := m.collectionHighScoreLine(); ok {
		wp := collectionWallpaper(m.SelectedCollection)
		c.centerStyledOverWallpaper(y, hs, cell.Hex(t.Muted), wp, cell.Hex(t.BG), false)
	}
}

// collectionFrame draws the Stil A riveted mahogany & antique-brass frame
// around the artwork using the exact 1-cell border footprint (94x30) so 100x35
// minimum viewports never clip.
func (m *Model) collectionFrame(c *Canvas, ax, ay, aw, ah int, t Theme) {
	if m.Config.ASCII {
		gold := t.Accent
		c.putStyled(ax, ay, "+", gold, t.BG, false)
		c.putRepeat(ax+1, ay, '-', aw-2, gold, t.BG, false)
		c.putStyled(ax+aw-1, ay, "+", gold, t.BG, false)
		c.putStyled(ax, ay+ah-1, "+", gold, t.BG, false)
		c.putRepeat(ax+1, ay+ah-1, '-', aw-2, gold, t.BG, false)
		c.putStyled(ax+aw-1, ay+ah-1, "+", gold, t.BG, false)
		for i := 1; i < ah-1; i++ {
			c.putStyled(ax, ay+i, "|", gold, t.BG, false)
			c.putStyled(ax+aw-1, ay+i, "|", gold, t.BG, false)
		}
		return
	}
	c.drawStilAFrame(ax, ay, aw, ah, amigaFrameOpts{
		Accent:     cell.Hex(t.Accent),
		DropShadow: m.W >= 102 && m.H >= 37,
		PixelRail:  true,
	})
}

// collectionPlaque draws the vintage hotel nameplate overlaid on the centre of
// the framed artwork with a Stil A mahogany & brass frame and translucent
// darkened shadow over the painting beneath it.
func (m *Model) collectionPlaque(c *Canvas, ax, ay, aw, ah int, t Theme) {
	title, subtitle := m.collection().PlaqueTitle()
	const padX, padY = 2, 1
	inner := collectionPlaqueInnerWidth()
	pw := inner + 2*padX + 2
	ph := 2*padY + 2 + 2

	px := ax + (aw-pw)/2
	py := ay + (ah-ph)/2
	if m.Config.ASCII {
		gold, bg := t.Accent, t.BG
		c.putStyled(px, py, "+", gold, bg, false)
		c.putRepeat(px+1, py, '-', pw-2, gold, bg, false)
		c.putStyled(px+pw-1, py, "+", gold, bg, false)
		c.putStyled(px, py+1, "|", gold, bg, false)
		c.putRepeat(px+1, py+1, ' ', pw-2, gold, bg, false)
		c.putStyled(px+pw-1, py+1, "|", gold, bg, false)
		drawPlaqueTextRow(c, px, py+2, title, inner, padX, gold, bg, true)
		drawPlaqueTextRow(c, px, py+3, subtitle, inner, padX, gold, bg, true)
		c.putStyled(px, py+4, "|", gold, bg, false)
		c.putRepeat(px+1, py+4, ' ', pw-2, gold, bg, false)
		c.putStyled(px+pw-1, py+4, "|", gold, bg, false)
		c.putStyled(px, py+5, "+", gold, bg, false)
		c.putRepeat(px+1, py+5, '-', pw-2, gold, bg, false)
		c.putStyled(px+pw-1, py+5, "+", gold, bg, false)
		return
	}

	const plaqueBG = "#161426"
	c.darkenRect(px+1, py+ph, pw, 1, 35, 100)
	c.darkenRect(px+pw, py+1, 1, ph, 35, 100)
	c.drawStilAFrame(px, py, pw, ph, amigaFrameOpts{
		Accent:  cell.Hex(t.Accent),
		FillBG:  cell.Hex(plaqueBG),
		HasFill: true,
	})
	orn := "─ ✦ ─"
	ornFG := mixColor(cell.Hex(t.Accent), cell.Hex("#FFF6CE"), 40, 100)
	if py+1 >= 0 && py+1 < c.H {
		ox := px + (pw-cell.PlainWidth(orn))/2
		if ox > px && ox < c.W {
			cell.WritePlain(c.row(py + 1)[ox:min(c.W, px+pw-1)], orn, ornFG, cell.Hex(plaqueBG), 0)
		}
	}
	c.putStyled(px+(pw-cell.PlainWidth(title))/2, py+2, title, "#FFF6DA", plaqueBG, true)
	c.putStyled(px+(pw-cell.PlainWidth(subtitle))/2, py+3, subtitle, t.Accent, plaqueBG, false)
	ruleC := mixColor(cell.Hex(t.Accent), cell.Hex(plaqueBG), 55, 100)
	if py+4 >= 0 && py+4 < c.H {
		row := c.row(py + 4)
		for i := px + 5; i < px+pw-5 && i < c.W; i++ {
			row[i] = cell.Cell{Rune: '─', FG: ruleC, BG: cell.Hex(plaqueBG)}
		}
	}
}

func drawPlaqueTextRow(c *Canvas, x, y int, s string, inner, padX int, gold, bg string, ascii bool) {
	sw := cell.PlainWidth(s)
	left := (inner - sw) / 2
	right := inner - left - sw
	vt := "│"
	if ascii {
		vt = "|"
	}
	c.putStyled(x, y, vt, gold, bg, false)
	cx := x + 1
	c.putRepeat(cx, y, ' ', padX+left, bg, bg, false)
	cx += padX + left
	c.putStyled(cx, y, s, gold, bg, true)
	cx += sw
	c.putRepeat(cx, y, ' ', padX+right, bg, bg, false)
	cx += padX + right
	c.putStyled(cx, y, vt, gold, bg, false)
}

// collectionPlaqueInnerWidth returns the fixed inner text width for the
// nameplate, sized to the longest collection title so every plaque shares the
// same width and position.
func collectionPlaqueInnerWidth() int {
	w := 0
	for _, col := range Collections() {
		title, subtitle := col.PlaqueTitle()
		w = max(w, cell.PlainWidth(title), cell.PlainWidth(subtitle))
	}
	return w
}

// collectionArrows draws tactile 3x3 beveled Amiga navigation paddles beside
// the framed artwork (exact 3-col width fits 100-col minimum viewports).
func (m *Model) collectionArrows(c *Canvas, ax, ay, aw, ah int, t Theme) {
	arrowY := ay + ah/2
	if m.Config.ASCII {
		c.button(ax-3, arrowY, "<", "collection-prev", false, t)
		c.button(ax+aw, arrowY, ">", "collection-next", false, t)
		return
	}
	wp := collectionWallpaper(m.SelectedCollection)
	bgFallback := cell.Hex(t.BG)
	paddles := [2]struct {
		id string
		ch rune
		x  int
	}{
		{"collection-prev", '<', ax - 3},
		{"collection-next", '>', ax + aw},
	}
	for _, p := range paddles {
		hov := c.HoverID == p.id
		fill := cell.Hex("#2C2440")
		hi := mixColor(cell.Hex(t.Accent), cell.Hex("#6C5886"), 60, 100)
		sh := cell.Hex("#141022")
		fg := cell.Hex("#FFF4CE")
		if hov {
			hi = amigaFocusHi
			sh = amigaFocusSh
			fg = cell.Hex("#FFFFFF")
		}
		if arrowY-1 >= 0 && arrowY-1 < c.H {
			row := c.row(arrowY - 1)
			for dx := range 3 {
				if p.x+dx >= 0 && p.x+dx < c.W {
					row[p.x+dx] = cell.Cell{Rune: '▄', FG: hi, BG: c.wallpaperLocalBG(p.x+dx, arrowY-1, wp, bgFallback)}
				}
			}
		}
		if arrowY >= 0 && arrowY < c.H {
			row := c.row(arrowY)
			if p.x >= 0 && p.x < c.W {
				row[p.x] = cell.Cell{Rune: '▌', FG: hi, BG: fill}
			}
			if p.x+1 >= 0 && p.x+1 < c.W {
				row[p.x+1] = cell.Cell{Rune: p.ch, FG: fg, BG: fill, Attr: cell.Bold}
			}
			if p.x+2 >= 0 && p.x+2 < c.W {
				row[p.x+2] = cell.Cell{Rune: '▐', FG: sh, BG: fill}
			}
		}
		if arrowY+1 >= 0 && arrowY+1 < c.H {
			row := c.row(arrowY + 1)
			for dx := range 3 {
				if p.x+dx >= 0 && p.x+dx < c.W {
					row[p.x+dx] = cell.Cell{Rune: '▀', FG: sh, BG: c.wallpaperLocalBG(p.x+dx, arrowY+1, wp, bgFallback)}
				}
			}
		}
		c.hit(p.id, p.x, arrowY-1, 3, 3)
	}
}

// collectionNav renders the centred n / m indicator, the "Enter: Open" action,
// and the "H: Online High Scores" trigger using adaptive 2-row Arcade Keycaps
// when vertical room permits (H >= 38) and compact 1-row fallback on 100x35.
func (m *Model) collectionNav(c *Canvas, y int, t Theme) {
	cols := Collections()
	idx := m.collectionIndex()
	mid := fmt.Sprintf(" %d / %d ", idx+1, len(cols))

	const action = "Enter: Open"
	const hsAction = "H: Online High Scores"
	if m.Config.ASCII {
		const gap = 2
		midW := len(mid)
		actionW := len(action) + 2
		hsW := len(hsAction) + 2
		total := midW + gap + actionW + gap + hsW
		x := (m.W - total) / 2
		c.putStyled(x, y, mid, t.Muted, t.BG, false)
		c.button(x+midW+gap, y, action, "collection-open", false, t)
		c.button(x+midW+gap+actionW+gap, y, hsAction, "collection-highscores", m.CollectionHighScoresFocus, t)
		return
	}

	wp := collectionWallpaper(m.SelectedCollection)
	bgFallback := cell.Hex(t.BG)
	btnRows := 1
	if m.H >= 38 {
		btnRows = 2
	}
	const gap = 3
	cntW := len(mid) + 2
	openW := arcadeKeycapWidth(action, btnRows, 0)
	hsW := arcadeKeycapWidth(hsAction, btnRows, 0)
	total := cntW + gap + openW + gap + hsW
	x := (m.W - total) / 2

	if y >= 0 && y < c.H && x >= 0 && x+cntW <= c.W {
		row := c.row(y)
		row[x] = cell.Cell{Rune: '▐', FG: cell.Hex("#584E70"), BG: c.wallpaperLocalBG(x, y, wp, bgFallback)}
		cell.WritePlain(row[x+1:x+cntW-1], mid, cell.Hex(t.Text), cell.Hex("#1D1A2E"), cell.Bold)
		row[x+cntW-1] = cell.Cell{Rune: '▌', FG: cell.Hex("#100E1A"), BG: c.wallpaperLocalBG(x+cntW-1, y, wp, bgFallback)}
	}
	x += cntW + gap
	x += c.drawArcadeKeycap(x, y, action, "collection-open", arcadeEmerald, false, btnRows, 0, 0, amigaShadowBG, 0, false, t) + gap
	c.drawArcadeKeycap(x, y, hsAction, "collection-highscores", arcadeSlate, m.CollectionHighScoresFocus, btnRows, 0, 0, amigaShadowBG, 0, false, t)
}

// centeredSelectorFooter lays out the selected character's description, the
// action-button row (adaptive 2-row Arcade Keycaps on H >= 40, 1-row compact on
// tighter viewports), and pagination centred beneath the card group.
func (m *Model) centeredSelectorFooter(c *Canvas, y int, t Theme, buttons []pauseItem, focus func(int) bool) {
	wp := collectionWallpaper(m.SelectedCollection)
	bgFallback := cell.Hex(t.BG)
	contentWidth := min(m.W-8, 94)
	lines := strings.Split(ansi.Wrap(m.character().Intro, contentWidth, ""), "\n")
	descH := len(lines)
	for i, line := range lines {
		c.centerStyledOverWallpaper(y+i, line, cell.Hex(t.Text), wp, bgFallback, false)
	}
	footerY := m.H - 1
	btnRows := 1
	descGap, actionGap := 1, 1
	// Use 2-row Arcade Keycaps whenever description + gap + 2-row buttons + gap + pager fit cleanly above the footer.
	if !m.Config.ASCII && y+descH+1+2+1+1 <= footerY {
		btnRows = 2
	} else {
		needed := descH + 4 // desc + gap + 1-row action + gap + pagination
		if y+needed > footerY {
			actionGap = 0
			if y+descH+3 > footerY {
				descGap = 0
			}
		}
	}
	actionY := y + descH + descGap
	centeredSelectorButtonRow(c, actionY, buttons, focus, btnRows, t)
	m.centeredPagination(c, actionY+btnRows+actionGap, t)
}

// centeredSelectorButtonRow renders the Character Selection action bar with
// Continue emphasized in Deep Emerald (white text) and secondary nav actions in
// Amiga Slate-Plum.
func centeredSelectorButtonRow(c *Canvas, y int, items []pauseItem, focus func(int) bool, rows int, t Theme) {
	if c.ASCII {
		centeredButtonRow(c, y, items, focus, t)
		return
	}
	gap := 3
	if rows >= 2 {
		gap = 2
	}
	total := 0
	for _, it := range items {
		total += arcadeKeycapWidth(it.label, rows, 0)
	}
	if n := len(items); n > 1 {
		total += (n - 1) * gap
	}
	x := (c.W - total) / 2
	for i, it := range items {
		kind := arcadeSlate
		if i == 0 {
			kind = arcadeEmerald
		}
		x += c.drawArcadeKeycap(x, y, it.label, it.id, kind, focus(i), rows, 0, 0, amigaShadowBG, 0, false, t) + gap
	}
}

// centeredButtonRow renders a list of buttons as one centred group with a
// consistent inter-button gap.
func centeredButtonRow(c *Canvas, y int, items []pauseItem, focus func(int) bool, t Theme) {
	const gap = 3
	total := 0
	for _, it := range items {
		total += cell.PlainWidth(it.label) + 2
	}
	if n := len(items); n > 1 {
		total += (n - 1) * gap
	}
	x := (c.W - total) / 2
	for i, it := range items {
		c.button(x, y, it.label, it.id, focus(i), t)
		x += cell.PlainWidth(it.label) + 2 + gap
	}
}

// centeredPagination renders the < N / M > pager as one centred group.
func (m *Model) centeredPagination(c *Canvas, y int, t Theme) {
	n := m.rosterCount()
	sel := m.selectedIndex()
	page := sel / m.perPage()
	total := (n + m.perPage() - 1) / m.perPage()
	mid := fmt.Sprintf(" %d / %d ", page+1, total)
	const gap = 2
	prevW, nextW := 3, 3
	totalW := prevW + gap + len(mid) + gap + nextW
	x := (m.W - totalW) / 2
	if m.Config.ASCII {
		c.button(x, y, "<", "page-prev", false, t)
		x += prevW + gap
		c.putStyled(x, y, mid, t.Muted, t.BG, false)
		x += len(mid) + gap
		c.button(x, y, ">", "page-next", false, t)
		return
	}
	c.drawArcadeKeycap(x, y, "<", "page-prev", arcadeSlate, false, 1, 3, 0, amigaShadowBG, 0, false, t)
	x += prevW + gap
	c.putStyled(x, y, mid, t.Text, "#1A182B", true)
	x += len(mid) + gap
	c.drawArcadeKeycap(x, y, ">", "page-next", arcadeSlate, false, 1, 3, 0, amigaShadowBG, 0, false, t)
}

// pickerTile draws one character tile: an enlarged face crop framed in Stil A
// mahogany & antique brass (selected) or muted slate-mahogany (unselected)
// keeping the exact 30x20 footprint so navigation never shifts layout.
func (m *Model) pickerTile(c *Canvas, x, y, tileW, tileH int, ch Character, num int, sel, active bool, t Theme) {
	if m.Config.ASCII {
		border := t.Muted
		if sel {
			border = t.Accent
		}
		c.putStyled(x, y, "+", border, t.BG, false)
		c.putRepeat(x+1, y, '-', tileW-2, border, t.BG, false)
		c.putStyled(x+tileW-1, y, "+", border, t.BG, false)
		for r := 1; r < tileH-1; r++ {
			c.putStyled(x, y+r, "|", border, t.BG, false)
			c.putStyled(x+tileW-1, y+r, "|", border, t.BG, false)
		}
		c.putStyled(x, y+tileH-1, "+", border, t.BG, false)
		c.putRepeat(x+1, y+tileH-1, '-', tileW-2, border, t.BG, false)
		c.putStyled(x+tileW-1, y+tileH-1, "+", border, t.BG, false)
		if ch.Completed {
			marker := " COMPLETED "
			c.putStyled(x+tileW-len(marker)-1, y+1, marker, completedGold, t.BG, true)
		}
		if face := m.Assets.Faces[ch.ID]; face != nil {
			c.art(x+1, y+2, face, 0, face.Height)
		}
		nameColor := t.Text
		if active {
			nameColor = t.Accent
		} else if sel {
			nameColor = t.Muted
		}
		c.putPadded(x+1, y+2+faceRows, tileW-2, fmt.Sprintf("%02d · %s", num, ch.Name), nameColor, t.BG, sel)
		c.putPadded(x+1, y+3+faceRows, tileW-2, characterBandFor(ch.ID), t.Muted, t.BG, false)
		c.putPadded(x+1, y+4+faceRows, tileW-2, ch.Tag, t.Muted, t.BG, false)
		c.hit("character:"+ch.ID, x, y, tileW, tileH)
		return
	}

	hov := c.HoverID == "character:"+ch.ID
	cardBg := "#131221"
	topStripBg := "#171526"
	footBg := "#151324"
	if sel {
		cardBg = "#1E1C30"
		topStripBg = "#28223D"
		footBg = "#231E38"
	}
	c.drawStilAFrame(x, y, tileW, tileH, amigaFrameOpts{
		Accent:     cell.Hex(t.Accent),
		FillBG:     cell.Hex(cardBg),
		HasFill:    true,
		DropShadow: sel,
		Muted:      !sel && !hov,
	})

	// Top header strip (row y+1): SEAT indicator + retro gold COMPLETED marker.
	c.fill(x+1, y+1, tileW-2, 1, topStripBg)
	if sel {
		seatFg := "#FFE8A0"
		if !active {
			seatFg = t.Muted
		}
		c.putStyled(x+2, y+1, "▸ SEAT", seatFg, topStripBg, active)
	}
	if ch.Completed {
		marker := " COMPLETED "
		c.putStyled(x+tileW-len(marker)-1, y+1, marker, completedGold, topStripBg, true)
	}

	if face := m.Assets.Faces[ch.ID]; face != nil {
		c.art(x+1, y+2, face, 0, face.Height)
	}

	// Bottom velvet info pedestal (rows y+16..y+18).
	c.fill(x+1, y+2+faceRows, tileW-2, 3, footBg)
	nameColor := t.Text
	if active {
		nameColor = "#FFF4CE"
	} else if sel {
		nameColor = t.Accent
	}
	nameLabel := fmt.Sprintf("%02d · %s", num, ch.Name)
	c.putStyled(x+2, y+2+faceRows, nameLabel, nameColor, footBg, sel)

	band := characterBandFor(ch.ID)
	badgeBg := "#25825B"
	badgeFg := "#F6FFF9"
	switch band {
	case "Medium":
		badgeBg = "#9A7422"
		badgeFg = "#FFF8E4"
	case "Challenging":
		badgeBg = "#8E2A38"
		badgeFg = "#FCF4F4"
	}
	badgeTxt := " " + band + " "
	innerW := tileW - 2
	if cell.PlainWidth(nameLabel)+2+cell.PlainWidth(badgeTxt) > innerW-1 {
		badgeTxt = band
	}
	badgeX := x + tileW - 2 - cell.PlainWidth(badgeTxt)
	if badgeX > x+2+cell.PlainWidth(nameLabel) {
		c.putStyled(badgeX, y+2+faceRows, badgeTxt, badgeFg, badgeBg, true)
		c.putStyled(x+2, y+3+faceRows, ch.Tag, func() string {
			if sel {
				return t.Accent
			}
			return t.Muted
		}(), footBg, false)
	} else {
		c.putStyled(x+2, y+3+faceRows, badgeTxt, badgeFg, badgeBg, true)
		c.putStyled(x+2, y+4+faceRows, ch.Tag, t.Muted, footBg, false)
	}
	if sel && badgeX > x+2+cell.PlainWidth(nameLabel) {
		ruleC := mixColor(cell.Hex(t.Accent), cell.Hex(footBg), 55, 100)
		if y+4+faceRows >= 0 && y+4+faceRows < c.H {
			row := c.row(y + 4 + faceRows)
			for xx := x + 2; xx < x+tileW-2 && xx < c.W; xx++ {
				row[xx] = cell.Cell{Rune: '─', FG: ruleC, BG: cell.Hex(footBg)}
			}
		}
	}
	c.hit("character:"+ch.ID, x, y, tileW, tileH)
}

// introPanel describes the layout of the character panel on the intro screen. It is computed before anything is drawn so wrapped text,
// status lines and the action row can never overlap the panel border or each
// other.
type introPanel struct {
	x, y, w, h int
	lines      []string // wrapped character description
	actions    []introAction
	back       introAction
	oneRow     bool
	actionY    int
}

// introAction is one focusable control on the panel's action row.
type introAction struct {
	label string
	id    string
	focus bool
}

// introLayout measures the panel for the current screen and state.
func (m *Model) introLayout() introPanel {
	w := m.W - 8
	best := m.bestLabel()
	bestLabel := ""
	if best != "" {
		bestLabel = " " + best + " "
	}
	introW := w - 8
	if bestLabel != "" {
		introW -= ansi.StringWidth(bestLabel) + 2
	}
	lines := strings.Split(ansi.Wrap(m.character().Intro, max(1, introW), ""), "\n")

	p := introPanel{x: 4, w: w, lines: lines}
	p.actions = append(p.actions, introAction{"Start game", "activate", m.IntroFocus == 0})
	p.back = introAction{"Back", "intro-back", m.IntroFocus == 1}

	const inset, gap = 7, 3
	buttonW := func(label string) int { return ansi.StringWidth(" " + label + " ") }
	x := inset
	for i, action := range p.actions {
		if i > 0 {
			x += gap
		}
		x += buttonW(action.label)
	}
	// c.panel draws its inner box at width w-2 (borders at p.x and p.x+w-3).
	// Both Start game (left inset = p.x+3) and Back leave 2 cells of interior
	// margin inside the border, giving w-8 usable columns for the action row.
	p.oneRow = (x-inset)+gap+buttonW(p.back.label) <= w-8
	actionRows := 1
	if !p.oneRow {
		actionRows = 2
	}
	// rows: 1 pad + description + name + scenes + status + gap + actions + pad
	rows := 1 + len(lines) + 1 + 1 + 1 + actionRows + 1
	p.h = max(8, rows+2)
	p.y = m.H - 1 - p.h
	p.actionY = p.y + 1 + len(lines) + 2 + 1
	return p
}

func (m *Model) intro(c *Canvas, t Theme) {
	p := m.introLayout()
	w := p.w
	pt := t
	pt.BG = t.Panel
	c.panel(p.x, p.y, w, p.h, t)
	c.Hits = nil

	c.putStyled(7, p.y+1, strings.Join(p.lines, "\n"), t.Text, t.Panel, false)
	row := p.y + 1 + len(p.lines)
	if best := m.bestLabel(); best != "" {
		// The BEST marker keeps the panel's top-right interior corner; the
		// description was wrapped narrower to leave room for it.
		bestLabel := " " + best + " "
		c.putStyled(m.W-7-cell.PlainWidth(bestLabel), p.y+1, bestLabel, t.Good, t.Panel, false)
	}
	m.difficultyLabel(c, 7, row, pt)

	buttonW := func(label string) int { return cell.PlainWidth(label) + 2 }
	const inset, gap = 7, 3
	x := inset
	for _, action := range p.actions {
		c.button(x, p.actionY, action.label, action.id, action.focus, pt)
		x += buttonW(action.label) + gap
	}
	// Right border of c.panel's box is at p.x+w-3; leave 2 empty interior cells
	// before it to match Start game's 2-cell left inset (p.x+1..p.x+2).
	backX := p.x + w - 5 - buttonW(p.back.label)
	if p.oneRow {
		c.button(backX, p.actionY, p.back.label, p.back.id, p.back.focus, pt)
	} else {
		c.button(inset, p.actionY+1, p.back.label, p.back.id, p.back.focus, pt)
	}
	c.hit("shield", p.x, p.y, w, p.h)
}

// headerContext returns the right-hand header context: a character name for
// character-focused screens, otherwise a screen name.
func (m *Model) headerContext() string {
	switch m.Screen {
	case "select", "intro", "game":
		return m.character().Name
	case "gallery":
		return "Gallery"
	case "settings":
		return "Settings"
	}
	return ""
}

// helpControl draws the discreet, clickable F1: Help control at the standard
// bottom-right position.
func (m *Model) helpControl(c *Canvas, t Theme, focused bool) {
	c.drawCalmFooterButton(m.W-len(" F1: Help ")-1, m.H-1, "F1: Help", "help", focused, t)
}

// difficultyLabel renders a fixed, non-interactive difficulty label. The
// difficulty is fixed per character and never selectable, so there are no
// arrows or keyboard instructions.
func (m *Model) difficultyLabel(c *Canvas, x, y int, t Theme) {
	prefix := "Difficulty: "
	c.putStyled(x, y, prefix, t.Text, t.Panel, false)
	c.putStyled(x+len(prefix), y, " "+m.characterBand()+" ", t.Accent, t.Panel, true)
}

// helpContextTitle names the originating screen for the Help header.
func (m *Model) helpContextTitle() string {
	switch m.Screen {
	case "opening":
		return "Welcome"
	case "collection":
		return "Collections"
	case "select":
		return "Characters"
	case "gallery":
		return "Gallery"
	case "intro":
		return "Before you play"
	case "game":
		if m.Phase == "victory" {
			return "Victory"
		}
		return "At the table"
	case "settings":
		return "Settings"
	}
	return "Help"
}

// helpContentWidth is the usable width of the Help body: the panel width
// minus the left inset and the scrollbar column, so a wrapped line can never be
// drawn over the bar or past the frame.
func (m *Model) helpContentWidth() int {
	_, _, w, _ := m.helpGeometry()
	return max(20, w-6)
}

// wrapHelpLines wraps authored help lines to the panel body width. Section
// headings are kept on one line; blank lines are preserved as section breaks.
func wrapHelpLines(lines []string, width int) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if line == "" || strings.HasPrefix(line, "§") {
			out = append(out, line)
			continue
		}
		out = append(out, strings.Split(ansi.Wrap(line, width, ""), "\n")...)
	}
	return out
}

// helpLines builds the contextual Help content. Section headings are prefixed
// with "§" and rendered distinctly; everything else is body text. Every
// line is wrapped to the panel body before it is drawn.
func (m *Model) helpLines() []string {
	var out []string
	switch m.Screen {
	case "opening":
		out = append(out, "§This screen", "", "Enter / Space — take your seat", "Tab — move between the action and Help", "Q — quit", "")
	case "collection":
		out = append(out, "§Collections", "", "← → — choose a collection", "Enter — open an available collection", "H — view online Top 10 High Scores (connects to server)", "Esc — back to the title screen")
		if m.Profile != nil {
			if m.Config.Hosted {
				out = append(out, "P / Tab — open Profile (Nickname & Profile ID)")
			} else {
				out = append(out, "P / Tab — open Profile (local by default; optional online sync)")
			}
		}
		out = append(out, "")
	case "select":
		out = append(out, "§Choose your opponent", "", "← → — choose a character", "↓ — focus the actions · ↑ — back to the character", "← → — move between actions (when focused)", "Enter — open a character / activate action", "Tab — move between the character and actions", "Gallery — revisit artwork earned through play", "Collections — switch between the three collections", "Title screen — return to the neon intro", "PgUp / PgDn — next page · Esc — back")
		if m.Profile != nil {
			if m.Config.Hosted {
				out = append(out, "P — open Profile (Nickname & Profile ID)")
			} else {
				out = append(out, "P — open Profile (local by default; optional online sync)")
			}
		}
		out = append(out, "")
	case "gallery":
		out = append(out, "§Gallery", "", "Only images 2–5 earned by reaching their stages appear.", "Locked slots never preview unearned artwork.", "← → — previous / next earned image", "Enter — inspect the selected image", "Tab — move to the visible Back / Overview control", "Esc — detail to overview, then back to characters", "")
	case "intro":
		out = append(out, "§Before you play", "", "Difficulty is fixed per character.", "Enter — start the game", "Esc — back to characters", "")
	case "game":
		if m.Phase == "victory" {
			out = append(out, "§Victory", "", "Esc / Space / Enter — open victory menu (Play again / Character selection)", "Esc (in menu) — return to image 5", "")
		} else {
			out = append(out, "§At the table", "", "← → — select cards or actions", "Enter — confirm", "1–5 — toggle a card to discard", "Space — show / hide your cards", "= / - — bet amount · A — all-in", "Tab — switch focus · P — pause", "")
		}
	}
	out = append(out,
		"§Navigation", "",
		"← → ↑ ↓ move · Enter confirm · Esc back · Tab focus",
		"Mouse: click buttons and cards; the wheel scrolls artwork.", "",
		"§Artwork", "",
		"↑ ↓ scroll · PgUp / PgDn faster · Home / End top and bottom",
		"SFW is default at Check-in; NSFW requires an active 18+ choice.",
		"Original scenes remain inside the same game bundle.", "",
		"§The hand", "",
		"Both players ante 25 chips, then receive five cards.",
		"Bet, exchange 0–5 cards, then bet again.", "",
		"§Betting", "",
		"Check, call, bet, raise to a total, or fold.",
		"Minimum bet is 50; a raise must be at least the previous raise.", "",
		"§Hand ranking", "",
		"Straight flush · Four of a kind · Full house · Flush · Straight",
		"Three of a kind · Two pair · Pair · High card",
		"A-2-3-4-5 is the low straight.", "",
		"§Progression", "",
		"Levels 1–4 are playable; image 5 is the victory reward.",
		"Bust your opponent to advance; lose and you fall back a level.",
		"Level 1 retries are free. A run always starts at image 1.",
		"Each level starts with 500 chips.", "",
		"§Opponents", "",
		"Ordered by challenge: Easy (1–4), Medium (5–8), Challenging (9–12).",
		"Later characters bluff more selectively and read bets more carefully.",
		"All cards are dealt fairly — difficulty never changes the deal.", "",
		"§Sound & motion", "",
		"Toggle sound effects and reduced motion in Settings.", "",
		"§Offline & online", "",
		"Desktop starts locally with zero network calls and no account.",
		"Progress and preferences stay in your local save.json file.",
		"Optional online Profile sync can be enabled or turned off under Profile.",
		"Online High Scores (H) is a manual read-only fetch and never creates a profile.",
		"Pass --offline or MR_OFFLINE=1 to disable all online features.", "",
		"§About", "",
		"Midnight Royale · 0xNorin.app · Open edition",
		"Version "+Version, "",
	)
	return wrapHelpLines(out, m.helpContentWidth())
}

// helpModal renders the scrollable contextual Help overlay.
func (m *Model) helpModal(c *Canvas, x, y, w, h int, t, pt Theme) {
	c.put(x+3, y+2, paint("Help — "+m.helpContextTitle(), t.Accent, t.Panel, true))
	lines := m.helpLines()
	viewH := m.helpViewHeight()
	maxScroll := max(0, len(lines)-viewH)
	m.HelpScroll = max(0, min(m.HelpScroll, maxScroll))
	for i := 0; i < viewH && m.HelpScroll+i < len(lines); i++ {
		line := lines[m.HelpScroll+i]
		if strings.HasPrefix(line, "§") {
			c.put(x+3, y+4+i, paint(strings.TrimPrefix(line, "§"), t.Accent, t.Panel, true))
		} else {
			c.put(x+3, y+4+i, paint(line, t.Text, t.Panel, false))
		}
	}
	if maxScroll > 0 {
		barH := max(1, viewH*viewH/len(lines))
		top := m.HelpScroll * (viewH - barH) / maxScroll
		for i := 0; i < viewH; i++ {
			s := m.sym("│", "|")
			col := t.Muted
			if i >= top && i < top+barH {
				s = m.sym("┃", "#")
				col = t.Accent
			}
			c.put(x+w-2, y+4+i, paint(s, col, t.Panel, false))
		}
	}
	c.put(x+3, y+h-3, paint("F1 / Esc: Close   ↑ ↓ PgUp PgDn: scroll", t.Muted, t.Panel, false))
	c.button(x+w-10, y+h-3, "Close", "close", true, pt)
}
