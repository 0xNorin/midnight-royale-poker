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
		c.button(x, y, "F1: Help", "help", false, t)
		x -= 2
		x -= len(space) + 2
		c.button(x, y, space, "drawer", false, t)
	} else if m.Screen == "game" && m.Phase == "victory" {
		vLabel := "Esc/Space: Menu"
		x := m.W - 2
		x -= len(" F1: Help ")
		c.button(x, y, "F1: Help", "help", false, t)
		x -= 2
		x -= len(vLabel) + 2
		c.button(x, y, vLabel, "victory-menu", false, t)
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

// resizeHint renders a compact, welcoming message when the terminal is
// below the minimum 100x35. The whole block is centered horizontally and
// vertically; on extremely small windows it collapses to a minimal
// instruction instead of clipping. It recenters on every resize event.
func (m *Model) resizeHint(c *Canvas, t Theme) {
	w, h := m.W, m.H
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
			{fmt.Sprintf("Current: %d × %d · Q: Quit", w, h), t.Muted, false},
		}
	} else {
		lines = []line{
			{"MIDNIGHT ROYALE", t.Accent, true},
			{m.sym("↔", "<->") + "  A little more room  " + m.sym("↕", "|"), t.Hot, true},
			{"Drag the window edges or maximize it to enter the night.", t.Text, false},
			{"Minimum: 100 columns × 35 rows", t.Muted, false},
			{fmt.Sprintf("Current: %d × %d", w, h), t.Muted, false},
			{"Q: Quit", t.Hot, true},
		}
	}
	// Preferred content width ~54 columns, constrained by the viewport.
	contentW := min(54, max(20, w-6))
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
	heading, sub := "Choose your opponent", "A seat is waiting for you."
	headingY, top := m.collectionBadge(c, t)
	c.centerStyled(headingY, heading, t.Accent, t.BG, true)
	c.centerStyled(headingY+1, sub, t.Muted, t.BG, false)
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

// collection renders the collection-selection screen: one framed artwork at a
// time, centred horizontally in the viewport, with a status marker above for
// unreleased collections and a compact navigation row just above the footer.
// The collection title lives on a nameplate overlaid on the artwork itself.
func (m *Model) collectionScreen(c *Canvas, t Theme) {
	col := m.collection()
	m.collectionStatus(c, 2, t)

	if art := m.collectionArt(col.Art); art != nil {
		x := (m.W - collectionColumns) / 2
		c.art(x+1, 4, art, 0, art.Height)
		m.collectionFrame(c, x, 3, collectionColumns, collectionRows, t)
		m.collectionPlaque(c, x, 3, collectionColumns, collectionRows, t)
		c.hit("collection-art", x, 3, collectionColumns, collectionRows)
		m.collectionArrows(c, x, 3, collectionColumns, collectionRows, t)
	} else {
		c.centerStyled(17, "Artwork unavailable", t.Muted, t.BG, false)
	}
	m.collectionNav(c, m.H-2, t)
}

// collectionStatus renders the completed-collection high score above the artwork.
func (m *Model) collectionStatus(c *Canvas, y int, t Theme) {
	if hs, ok := m.collectionHighScoreLine(); ok {
		c.centerStyled(y, hs, t.Muted, t.BG, false)
	}
}

// collectionFrame draws the frame around the artwork in the collection's accent.
func (m *Model) collectionFrame(c *Canvas, ax, ay, aw, ah int, t Theme) {
	gold := t.Accent
	c.putStyled(ax, ay, "╭", gold, t.BG, false)
	c.putRepeat(ax+1, ay, '─', aw-2, gold, t.BG, false)
	c.putStyled(ax+aw-1, ay, "╮", gold, t.BG, false)
	c.putStyled(ax, ay+ah-1, "╰", gold, t.BG, false)
	c.putRepeat(ax+1, ay+ah-1, '─', aw-2, gold, t.BG, false)
	c.putStyled(ax+aw-1, ay+ah-1, "╯", gold, t.BG, false)
	for i := 1; i < ah-1; i++ {
		c.putStyled(ax, ay+i, "│", gold, t.BG, false)
		c.putStyled(ax+aw-1, ay+i, "│", gold, t.BG, false)
	}
}

// collectionPlaque draws the vintage hotel nameplate overlaid on the centre of
// the framed artwork. It is terminal text (never baked into the ANSI), framed
// in the same gold as the artwork border, with a solid dark background that
// fully covers the image cells beneath it. The plaque is a fixed size derived
// from the longest title, so every collection shares identical dimensions and
// the overlay never shifts or leaves residue when switching collections.
func (m *Model) collectionPlaque(c *Canvas, ax, ay, aw, ah int, t Theme) {
	title, subtitle := m.collection().PlaqueTitle()
	const padX, padY = 2, 1
	inner := collectionPlaqueInnerWidth()
	pw := inner + 2*padX + 2
	ph := 2*padY + 2 + 2

	px := ax + (aw-pw)/2
	py := ay + (ah-ph)/2
	gold, bg := t.Accent, t.BG

	c.putStyled(px, py, "╭", gold, bg, false)
	c.putRepeat(px+1, py, '─', pw-2, gold, bg, false)
	c.putStyled(px+pw-1, py, "╮", gold, bg, false)
	c.putStyled(px, py+1, "│", gold, bg, false)
	c.putRepeat(px+1, py+1, ' ', pw-2, gold, bg, false)
	c.putStyled(px+pw-1, py+1, "│", gold, bg, false)
	drawPlaqueTextRow(c, px, py+2, title, inner, padX, gold, bg)
	drawPlaqueTextRow(c, px, py+3, subtitle, inner, padX, gold, bg)
	c.putStyled(px, py+4, "│", gold, bg, false)
	c.putRepeat(px+1, py+4, ' ', pw-2, gold, bg, false)
	c.putStyled(px+pw-1, py+4, "│", gold, bg, false)
	c.putStyled(px, py+5, "╰", gold, bg, false)
	c.putRepeat(px+1, py+5, '─', pw-2, gold, bg, false)
	c.putStyled(px+pw-1, py+5, "╯", gold, bg, false)
}

func drawPlaqueTextRow(c *Canvas, x, y int, s string, inner, padX int, gold, bg string) {
	sw := cell.PlainWidth(s)
	left := (inner - sw) / 2
	right := inner - left - sw
	c.putStyled(x, y, "│", gold, bg, false)
	cx := x + 1
	c.putRepeat(cx, y, ' ', padX+left, bg, bg, false)
	cx += padX + left
	c.putStyled(cx, y, s, gold, bg, true)
	cx += sw
	c.putRepeat(cx, y, ' ', padX+right, bg, bg, false)
	cx += padX + right
	c.putStyled(cx, y, "│", gold, bg, false)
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

// collectionArrows draws the left/right collection-navigation arrows outside
// the framed artwork, vertically centred on the frame, using the same padded
// button style (and hover highlight) as the character-selection pager, so the
// click target is a comfortable button rather than a thin glyph.
func (m *Model) collectionArrows(c *Canvas, ax, ay, aw, ah int, t Theme) {
	arrowY := ay + ah/2
	c.button(ax-3, arrowY, "<", "collection-prev", false, t)
	c.button(ax+aw, arrowY, ">", "collection-next", false, t)
}

// collectionNav renders the centred n / m indicator, the "Enter: Open" action,
// and the "H: High Scores" trigger. The left/right navigation arrows live
// beside the framed artwork (see collectionArrows).
func (m *Model) collectionNav(c *Canvas, y int, t Theme) {
	cols := Collections()
	idx := m.collectionIndex()
	mid := fmt.Sprintf(" %d / %d ", idx+1, len(cols))
	const gap = 2
	midW := len(mid)

	const action = "Enter: Open"
	const hsAction = "H: Online High Scores"
	actionW := len(action) + 2
	hsW := len(hsAction) + 2
	total := midW + gap + actionW + gap + hsW
	x := (m.W - total) / 2

	c.putStyled(x, y, mid, t.Muted, t.BG, false)
	c.button(x+midW+gap, y, action, "collection-open", false, t)
	c.button(x+midW+gap+actionW+gap, y, hsAction, "collection-highscores", m.CollectionHighScoresFocus, t)
}

// centeredSelectorFooter lays out the selected character's description, the
// action-button row, and pagination on their own centred rows below the card
// group, sharing the card group's horizontal axis. When vertical space is tight
// the blank separators are dropped first so controls stay above the footer.
func (m *Model) centeredSelectorFooter(c *Canvas, y int, t Theme, buttons []pauseItem, focus func(int) bool) {
	contentWidth := min(m.W-8, 94)
	lines := strings.Split(ansi.Wrap(m.character().Intro, contentWidth, ""), "\n")
	descH := len(lines)
	for i, line := range lines {
		c.centerStyled(y+i, line, t.Text, t.BG, false)
	}
	descGap, actionGap := 1, 1
	needed := descH + 4 // desc + gap + action + gap + pagination
	footerY := m.H - 1
	if y+needed > footerY {
		actionGap = 0
		if y+descH+3 > footerY {
			descGap = 0
		}
	}
	actionY := y + descH + descGap
	centeredButtonRow(c, actionY, buttons, focus, t)
	m.centeredPagination(c, actionY+1+actionGap, t)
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
	c.button(x, y, "<", "page-prev", false, t)
	x += prevW + gap
	c.putStyled(x, y, mid, t.Muted, t.BG, false)
	x += len(mid) + gap
	c.button(x, y, ">", "page-next", false, t)
}

// pickerTile draws one character tile: an enlarged face crop inside a border
// that turns the theme gold when selected. Border space is reserved identically
// on selected and unselected tiles so navigation never moves or resizes them.
func (m *Model) pickerTile(c *Canvas, x, y, tileW, tileH int, ch Character, num int, sel, active bool, t Theme) {
	border := t.Muted
	if sel {
		border = t.Accent
	}
	horiz := '─'
	vert := "│"
	if m.Config.ASCII {
		horiz = '-'
		vert = "|"
	}
	c.putStyled(x, y, m.sym("╭", "+"), border, t.BG, false)
	c.putRepeat(x+1, y, horiz, tileW-2, border, t.BG, false)
	c.putStyled(x+tileW-1, y, m.sym("╮", "+"), border, t.BG, false)
	for r := 1; r < tileH-1; r++ {
		c.putStyled(x, y+r, vert, border, t.BG, false)
		c.putStyled(x+tileW-1, y+r, vert, border, t.BG, false)
	}
	c.putStyled(x, y+tileH-1, m.sym("╰", "+"), border, t.BG, false)
	c.putRepeat(x+1, y+tileH-1, horiz, tileW-2, border, t.BG, false)
	c.putStyled(x+tileW-1, y+tileH-1, m.sym("╯", "+"), border, t.BG, false)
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
	c.button(m.W-len(" F1: Help ")-1, m.H-1, "F1: Help", "help", focused, t)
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
				out = append(out, "P / Tab — open Profile (Save Code)")
			} else {
				out = append(out, "P / Tab — open Profile (local by default; optional online sync)")
			}
		}
		out = append(out, "")
	case "select":
		out = append(out, "§Choose your opponent", "", "← → — choose a character", "↓ — focus the actions · ↑ — back to the character", "← → — move between actions (when focused)", "Enter — open a character / activate action", "Tab — move between the character and actions", "Gallery — revisit artwork earned through play", "Collections — switch between the three collections", "Title screen — return to the neon intro", "PgUp / PgDn — next page · Esc — back")
		if m.Profile != nil {
			if m.Config.Hosted {
				out = append(out, "P — open Profile (Save Code)")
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
		"Optional Save Code sync can be enabled or turned off under Profile.",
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
