package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/cell"
	"midnight-royale/internal/run"
	"midnight-royale/internal/sfw"
)

const (
	adultContentScreen = "adult-content"
	checkInHeading     = "C H E C K   I N"
	checkInSubheading  = "Choose your artwork"
	checkInSFWName     = "SFW    Safe for work"
	checkInSFWDesc     = "Covered artwork"
	checkInSFWQuote    = `"Strictly business, then?"`
	checkInNSFWName    = "NSFW   Not safe for work"
	checkInNSFWDesc    = "Nudity & adult themes"
	checkInNSFWQuote   = `"I'll tell room service to knock."`
	checkInContinue    = "[ Enter ]  I am 18+  ·  Continue"
	checkInContinueASC = "[ Enter ]  I am 18+  -  Continue"

	// adultContentQuietGap distinguishes held/buffered title-screen Enter/Space
	// repeats from a deliberate keypress on legacy terminals and SSH clients
	// that do not report key-release events.
	adultContentQuietGap = 250 * time.Millisecond
)

type checkInSize struct {
	W, H, N int
}

// Approved responsive Check-in sizes: pick the largest panel that fits both
// dimensions and center it inside the viewport.
var checkInSizes = []checkInSize{
	{100, 35, 56},
	{104, 36, 60},
	{120, 40, 68},
	{132, 46, 80},
}

// Eight animation timestamps in ms: 0, 70, 150, 230, 310, 390, 480, 570.
// Frame 0 is neutral SFW; frames 1..8 correspond to these 8 timestamps, and
// frame 8 is held until focus returns to SFW or Check-in closes.
var checkInWinkThresholds = [...]time.Duration{
	0,
	70 * time.Millisecond,
	150 * time.Millisecond,
	230 * time.Millisecond,
	310 * time.Millisecond,
	390 * time.Millisecond,
	480 * time.Millisecond,
	570 * time.Millisecond,
}

type checkInAnimMsg struct {
	Gen uint64
}

type checkInCacheKey struct {
	w, h    int
	ascii   bool
	hoverID string
	choice  sfw.Mode
	failure string
	focus   int
	step    int
	hasArt  bool
}

func checkInDim(w, h int) checkInSize {
	for i := len(checkInSizes) - 1; i >= 0; i-- {
		s := checkInSizes[i]
		if w >= s.W && h >= s.H {
			return s
		}
	}
	return checkInSizes[0]
}

func checkInPositions(h int) (top, low, accept, exitRow int) {
	return h/2 - 5, h / 2, h - 7, h - 4
}

func (m *Model) now() time.Time {
	if m.nowFunc != nil {
		return m.nowFunc()
	}
	return time.Now()
}

// AdultContentAccess is the narrow seam between the launch UI and the local,
// independent acceptance record. It deliberately has no buyer or network
// methods.
type AdultContentAccess interface {
	Status() (bool, error)
	Accept() error
}

func (m *Model) initAdultContent(requestedScreen string) {
	m.adultContentTarget = requestedScreen
	if requestedScreen == "opening" {
		m.adultContentTarget = "collection"
	}
	// Always start Check-in focused on SFW; old 18+ records never silently
	// enable NSFW or skip the artwork choice on a new game launch.
	m.checkInChoice = sfw.ModeSFW
	m.checkInStep = 0
	if m.Config.AdultContentAccepted {
		return
	}
	m.ArtworkMode = sfw.ModeSFW
	m.adultContentPending = true
	if m.Config.AdultContent != nil {
		if _, err := m.Config.AdultContent.Status(); err != nil {
			m.adultContentFailure = "load"
		}
	}
	if m.adultContentPending && requestedScreen != "opening" {
		m.Screen = adultContentScreen
		m.adultContentInputBlocked = false
	}
}

func (m *Model) markAdultContentAccepted() {
	m.Config.AdultContentAccepted = true
	m.adultContentPending = false
	m.adultContentFailure = ""
	m.adultContentInputBlocked = false
	m.stopCheckInAnim()
}

// startupGateCleared reports whether the player has finished the launch flow
// (left the title screen and cleared Check-in + 18+ confirmation).
// Explicitly remembered desktop sync must never start while this is false.
func (m *Model) startupGateCleared() bool {
	if m.adultContentPending {
		return false
	}
	switch m.Screen {
	case "", "opening", adultContentScreen, exitScreen:
		return false
	default:
		return true
	}
}

// notifyStartupReady fires Config.OnStartupReady at most once after the
// startup gate clears. Age, artwork-mode, and sync consent stay independent.
func (m *Model) notifyStartupReady() {
	if m.startupReadyFired || !m.startupGateCleared() {
		return
	}
	m.startupReadyFired = true
	if m.Config.OnStartupReady != nil {
		m.Config.OnStartupReady()
	}
}

func (m *Model) showAdultContentAfterOpening() {
	if !m.adultContentPending {
		m.goScreen("collection")
		return
	}
	m.checkInChoice = sfw.ModeSFW
	m.stopCheckInAnim()
	m.goScreen(adultContentScreen)
	// Legacy terminals and SSH clients often do not emit KeyReleaseMsg. Block
	// immediate buffered/held Enter or Space repeats from the title screen until
	// a release event, navigation, or a deliberate quiet pause arrives.
	m.adultContentInputBlocked = true
	m.adultContentBlockedAt = m.now()
}

func (m *Model) stopCheckInAnim() {
	m.checkInAnimGen++
	m.checkInAnimPending = false
	m.checkInStep = 0
	m.checkInCache = nil
}

func (m *Model) suspendCheckInAnim() {
	if m.checkInAnimPending {
		m.checkInAnimGen++
		m.checkInAnimPending = false
	}
	m.checkInCache = nil
}

func (m *Model) selectCheckInChoice(choice sfw.Mode) {
	if m.adultContentFailure != "" || !m.fitsMinimum() {
		return
	}
	m.adultContentInputBlocked = false
	if choice == m.checkInChoice {
		return
	}
	m.checkInChoice = choice
	m.checkInAnimGen++
	m.checkInAnimPending = false
	m.checkInCache = nil
	if choice == sfw.ModeSFW {
		m.checkInStep = 0
		return
	}
	if m.Config.ReducedMotion {
		m.checkInStep = len(checkInWinkThresholds) // static final frame (8)
		return
	}
	m.checkInStep = 1
	m.checkInAnimStart = m.now()
}

func (m *Model) checkInStepForElapsed(elapsed time.Duration) int {
	step := 1
	for i := 1; i < len(checkInWinkThresholds); i++ {
		if elapsed >= checkInWinkThresholds[i] {
			step = i + 1
		}
	}
	return step
}

func (m *Model) scheduleCheckInTick(delay time.Duration) tea.Cmd {
	m.checkInAnimGen++
	m.checkInAnimPending = true
	msg := checkInAnimMsg{Gen: m.checkInAnimGen}
	if m.checkInAnimTickFunc != nil {
		return m.checkInAnimTickFunc(delay, msg)
	}
	return tea.Tick(delay, func(time.Time) tea.Msg { return msg })
}

func (m *Model) checkInAnimCommand() tea.Cmd {
	if m.Screen != adultContentScreen || m.adultContentFailure != "" {
		if m.checkInAnimPending {
			m.suspendCheckInAnim()
		}
		return nil
	}
	if !m.fitsMinimum() || m.unfocused {
		m.suspendCheckInAnim()
		return nil
	}
	if m.checkInChoice != sfw.ModeNSFW {
		if m.checkInAnimPending || m.checkInStep != 0 {
			m.stopCheckInAnim()
		}
		return nil
	}
	maxStep := len(checkInWinkThresholds)
	if m.Config.ReducedMotion {
		m.checkInStep = maxStep
		m.checkInAnimPending = false
		return nil
	}
	if m.checkInStep >= maxStep {
		m.checkInAnimPending = false
		return nil
	}
	if m.checkInAnimPending {
		return nil
	}
	elapsed := max(0, m.now().Sub(m.checkInAnimStart))
	step := m.checkInStepForElapsed(elapsed)
	m.checkInStep = step
	if step >= maxStep {
		return nil
	}
	wait := checkInWinkThresholds[step] - elapsed
	if wait < time.Millisecond {
		wait = time.Millisecond
	}
	return m.scheduleCheckInTick(wait)
}

func (m *Model) advanceCheckInAnim(msg checkInAnimMsg) tea.Cmd {
	if msg.Gen != m.checkInAnimGen || !m.checkInAnimPending {
		return nil
	}
	m.checkInAnimPending = false
	if m.Screen != adultContentScreen || m.adultContentFailure != "" || m.checkInChoice != sfw.ModeNSFW || !m.fitsMinimum() || m.unfocused {
		return nil
	}
	maxStep := len(checkInWinkThresholds)
	if m.Config.ReducedMotion {
		m.checkInStep = maxStep
		return nil
	}
	elapsed := max(0, m.now().Sub(m.checkInAnimStart))
	step := m.checkInStepForElapsed(elapsed)
	m.checkInStep = step
	if step >= maxStep {
		return nil
	}
	wait := checkInWinkThresholds[step] - elapsed
	if wait < time.Millisecond {
		wait = time.Millisecond
	}
	return m.scheduleCheckInTick(wait)
}

func (m *Model) acceptAdultContent() {
	if m.Config.AdultContent == nil {
		m.adultContentFailure = "save"
		m.AdultContentFocus = 0
		m.checkInCache = nil
		return
	}
	if err := m.Config.AdultContent.Accept(); err != nil {
		m.adultContentFailure = "save"
		m.AdultContentFocus = 0
		m.checkInCache = nil
		return
	}
	m.ArtworkMode = m.checkInChoice
	m.markAdultContentAccepted()
	m.enterAdultContentTarget()
}

func (m *Model) activateAdultContentPrimary() {
	if !m.sized || !m.fitsMinimum() {
		return
	}
	m.adultContentInputBlocked = false
	if m.adultContentFailure != "" {
		m.retryAdultContent()
	} else {
		m.acceptAdultContent()
	}
}

func (m *Model) retryAdultContent() {
	if m.Config.AdultContent == nil {
		m.adultContentFailure = "save"
		m.AdultContentFocus = 0
		m.checkInCache = nil
		return
	}
	if m.adultContentFailure == "save" {
		m.acceptAdultContent()
		return
	}
	if _, err := m.Config.AdultContent.Status(); err != nil {
		m.adultContentFailure = "load"
		m.AdultContentFocus = 0
		m.checkInCache = nil
		return
	}
	// The store is now readable. Always return to Check-in with SFW focused;
	// Retry itself never counts as acceptance and never skips the artwork choice.
	m.adultContentFailure = ""
	m.AdultContentFocus = 0
	m.checkInChoice = sfw.ModeSFW
	m.stopCheckInAnim()
	m.adultContentInputBlocked = true
	m.adultContentBlockedAt = m.now()
}

func (m *Model) enterAdultContentTarget() {
	target := m.adultContentTarget
	if target == "" || target == adultContentScreen || target == "opening" {
		target = "collection"
	}
	if target == "help" || target == "pause" {
		modal := target
		m.goScreen("game")
		if !m.Config.Demo {
			if err := m.startRealMatch(); err != nil {
				m.Notice = err.Error()
				return
			}
		}
		m.openModal(modal)
	} else {
		m.goScreen(target)
		if target == "settings" {
			m.SettingsReturnScreen = "select"
		}
		if target == "game" && !m.Config.Demo {
			if m.Stage == run.MinLevel {
				m.beginRun()
			}
			if err := m.startRealMatch(); err != nil {
				m.Notice = err.Error()
			}
		}
	}
}

func (m *Model) adultContentKey(key string, repeat bool) {
	if key == "esc" {
		m.QuitRequested = true
		return
	}
	if repeat {
		if m.adultContentInputBlocked {
			m.adultContentBlockedAt = m.now()
		}
		return
	}
	// Below minimum size only the resize warning is visible: never mutate
	// selection or confirm choices while the screen is hidden.
	if !m.fitsMinimum() {
		return
	}
	if m.adultContentFailure != "" {
		switch key {
		case "tab", "shift+tab", "left", "right", "up", "down":
			m.adultContentInputBlocked = false
			m.AdultContentFocus = 1 - m.AdultContentFocus
		case "enter", "space":
			if m.adultContentInputBlocked {
				now := m.now()
				if !m.adultContentBlockedAt.IsZero() && now.Sub(m.adultContentBlockedAt) >= adultContentQuietGap {
					m.adultContentInputBlocked = false
				} else {
					m.adultContentBlockedAt = now
					return
				}
			}
			if m.AdultContentFocus == 1 {
				m.QuitRequested = true
			} else {
				m.activateAdultContentPrimary()
			}
		}
		return
	}

	switch key {
	case "tab", "shift+tab", "left", "right", "up", "down":
		if m.checkInChoice == sfw.ModeSFW {
			m.selectCheckInChoice(sfw.ModeNSFW)
		} else {
			m.selectCheckInChoice(sfw.ModeSFW)
		}
	case "enter", "space":
		if m.adultContentInputBlocked {
			now := m.now()
			if !m.adultContentBlockedAt.IsZero() && now.Sub(m.adultContentBlockedAt) >= adultContentQuietGap {
				m.adultContentInputBlocked = false
			} else {
				m.adultContentBlockedAt = now
				return
			}
		}
		m.activateAdultContentPrimary()
	}
}

// Check-in palette matching the approved checkin-mj prototype.
var checkInPalette = map[byte]cell.Color{
	' ': cell.Hex("#0D101C"),
	'.': cell.Hex("#1B1B2C"),
	'+': cell.Hex("#514054"),
	'g': cell.Hex("#9B7951"),
	'G': cell.Hex("#DDB979"),
	'L': cell.Hex("#FFE1A1"),
	'w': cell.Hex("#F3EDDE"),
	'h': cell.Hex("#ABA6B7"),
	'P': cell.Hex("#F692B5"),
	'r': cell.Hex("#E4567D"),
	'R': cell.Hex("#A92E58"),
}

// Hotel service bell half-block pixel rows (15x10 samples -> 15x5 cells).
var checkInBellRows = [10]string{
	"      GLG      ",
	"       g       ",
	"     LLLGG     ",
	"   gLLLGGGgg   ",
	"  gLLGGGGGggg  ",
	"  GLGGGGggggg  ",
	" gGGGGgggggggg ",
	"LLLLLLLLLLLLLLL",
	"  RRRRRRRRRRR  ",
	" rRRRRRRRRRRRR ",
}

var checkInBellASCII = [5]string{
	"      ===      ",
	"     /   \\     ",
	"   _/_____\\_   ",
	"  /=========\\  ",
	"  [_________]  ",
}

func (m *Model) adultContent(c *Canvas, t Theme) {
	dim := checkInDim(m.W, m.H)
	ox := (m.W - dim.W) / 2
	oy := (m.H - dim.H) / 2

	step := 0
	if m.adultContentFailure == "" && m.checkInChoice == sfw.ModeNSFW {
		step = m.checkInStep
		if m.Config.ReducedMotion {
			step = len(checkInWinkThresholds)
		}
	}

	var spriteHasArt bool
	if m.Assets != nil && m.Assets.CheckIn != nil && m.Assets.CheckIn.Sprite(dim.N) != nil {
		spriteHasArt = true
	}

	wantKey := checkInCacheKey{
		w:       m.W,
		h:       m.H,
		ascii:   m.Config.ASCII,
		hoverID: c.HoverID,
		choice:  m.checkInChoice,
		failure: m.adultContentFailure,
		focus:   m.AdultContentFocus,
		step:    step,
		hasArt:  spriteHasArt,
	}

	// Fast differential portrait update: when only the animation step changed
	// during the 570 ms wink, reuse the cached panel and rewrite ONLY the
	// changed portrait cells.
	if m.checkInCache != nil && !m.Config.ASCII && spriteHasArt {
		prev := m.checkInCacheMeta
		sameChrome := prev.w == wantKey.w && prev.h == wantKey.h &&
			prev.ascii == wantKey.ascii && prev.hoverID == wantKey.hoverID &&
			prev.choice == wantKey.choice && prev.failure == wantKey.failure &&
			prev.focus == wantKey.focus && prev.hasArt == wantKey.hasArt
		if sameChrome && len(m.checkInCache.Cells) == len(c.Cells) {
			copy(c.Cells, m.checkInCache.Cells)
			c.Hits = append(c.Hits[:0], m.checkInCache.Hits...)
			if prev.step != step {
				sp := m.Assets.CheckIn.Sprite(dim.N)
				px := ox + 4
				py := oy + dim.H - 3 - dim.N/2
				// Restore cells touched by previous delta back to BaseCells.
				if prev.step > 0 && len(sp.Deltas) > 0 {
					oldIdx := min(prev.step-1, len(sp.Deltas)-1)
					for _, p := range sp.Deltas[oldIdx] {
						xx := px + int(p.X)
						yy := py + int(p.Y)
						if xx >= 0 && xx < c.W && yy >= 0 && yy < c.H {
							c.Cells[yy*c.W+xx] = sp.BaseCells[int(p.Y)*sp.Side+int(p.X)]
						}
					}
				}
				// Apply ONLY the new step's sparse delta cells.
				if step > 0 && len(sp.Deltas) > 0 {
					newIdx := min(step-1, len(sp.Deltas)-1)
					for _, p := range sp.Deltas[newIdx] {
						xx := px + int(p.X)
						yy := py + int(p.Y)
						if xx >= 0 && xx < c.W && yy >= 0 && yy < c.H {
							c.Cells[yy*c.W+xx] = p.Cell
						}
					}
				}
				copy(m.checkInCache.Cells, c.Cells)
				m.checkInCacheMeta.step = step
			}
			return
		}
	}

	W, H, N := dim.W, dim.H, dim.N
	bgHex := "#0D101C"
	panelHex := "#1B1B2C"
	unselectedHex := "#514054"
	brassHex := "#9B7951"
	goldHex := "#DDB979"
	brightGoldHex := "#FFE1A1"
	creamHex := "#F3EDDE"
	mutedHex := "#ABA6B7"
	pinkHex := "#F692B5"

	wp := collectionWallpaper(CollectionGrandRivieraHotel)
	velvetBase := cell.Hex("#181828")
	velvetHi := mixColor(velvetBase, wp.Hi, 48, 100)
	rightX := ox + N + 5
	rightW := (ox + W - 2) - rightX

	if !m.Config.ASCII {
		// Subtle 4x4 Ordered Bayer diagonal dither across the outer viewport.
		c.drawBayerWallpaper(0, c.H-1, wp)
	}

	put := func(x, y int, s, fg, bg string, bold bool) {
		c.putStyled(ox+x, oy+y, s, fg, bg, bold)
	}
	putVelvet := func(x, y int, s, fg string, bold bool) {
		if m.Config.ASCII {
			c.putStyled(ox+x, oy+y, s, fg, panelHex, bold)
			return
		}
		yy := oy + y
		xx := ox + x
		if yy < 0 || yy >= c.H || xx < 0 || xx >= c.W {
			return
		}
		var attr cell.Attr
		if bold {
			attr = cell.Bold
		}
		midX := min(c.W-1, xx+cell.PlainWidth(s)/2)
		bgc := rectVelvetLocalBG(midX, yy, rightX, oy+2, rightW, H-4, velvetBase, velvetHi)
		cell.WritePlain(c.row(yy)[xx:], s, cell.Hex(fg), bgc, attr)
	}
	drawBox := func(x, y, w, h int, fg, fill string, rounded bool) {
		var tl, tr, bl, br string
		hz := '─'
		vt := "│"
		if m.Config.ASCII {
			tl, tr, bl, br, hz, vt = "+", "+", "+", "+", '-', "|"
		} else if rounded {
			tl, tr, bl, br = "╭", "╮", "╰", "╯"
		} else {
			tl, tr, bl, br = "┌", "┐", "└", "┘"
		}
		c.fill(ox+x+1, oy+y+1, max(0, w-2), max(0, h-2), fill)
		put(x, y, tl, fg, fill, false)
		c.putRepeat(ox+x+1, oy+y, hz, max(0, w-2), fg, fill, false)
		put(x+w-1, y, tr, fg, fill, false)
		put(x, y+h-1, bl, fg, fill, false)
		c.putRepeat(ox+x+1, oy+y+h-1, hz, max(0, w-2), fg, fill, false)
		put(x+w-1, y+h-1, br, fg, fill, false)
		for iy := y + 1; iy < y+h-1; iy++ {
			put(x, iy, vt, fg, fill, false)
			put(x+w-1, iy, vt, fg, fill, false)
		}
	}

	// Outer Midnight Royale hotel frame (Stil A beveled mahogany & antique brass).
	if m.Config.ASCII {
		drawBox(1, 1, W-2, H-2, goldHex, panelHex, true)
		put(5, 1, "  M I D N I G H T   R O Y A L E  ", brightGoldHex, panelHex, true)
		put(W-14, 1, "  18+  ", brightGoldHex, panelHex, true)
	} else {
		c.drawStilAFrame(ox+1, oy+1, W-2, H-2, amigaFrameOpts{
			Accent:     cell.Hex(goldHex),
			FillBG:     cell.Hex(panelHex),
			HasFill:    true,
			DropShadow: true,
		})
		put(5, 1, "  M I D N I G H T   R O Y A L E  ", "#FFF2BC", "#4E241A", true)
		put(W-14, 1, "  18+  ", "#FFF2BC", "#4E241A", true)
		// Subtle diagonal Bayer velvet texture inside the right-hand menu column
		// (left portrait frame stays solid panelHex so sp.Deltas wink cache stays untouched).
		c.drawBayerRect(rightX, oy+2, rightW, H-4, velvetBase, velvetHi)
	}

	// Left portrait frame with brass corner ornaments and bottom rail.
	diamond := m.sym("♦", "*")
	heart := m.sym("♥", "*")
	sparkle := m.sym("✦", "*")
	if m.Config.ASCII {
		drawBox(3, 2, N+2, H-4, brassHex, panelHex, false)
		hzCorner := m.sym("─", "-")
		vtCorner := m.sym("│", "|")
		for _, xc := range [2][2]int{{3, 1}, {N + 4, -1}} {
			for _, yc := range [2][2]int{{2, 1}, {H - 3, -1}} {
				x, dx := xc[0], xc[1]
				y, dy := yc[0], yc[1]
				put(x, y, diamond, goldHex, panelHex, false)
				put(x+dx, y, hzCorner, brightGoldHex, panelHex, false)
				put(x+2*dx, y, hzCorner, goldHex, panelHex, false)
				put(x, y+dy, vtCorner, goldHex, panelHex, false)
			}
		}
	} else {
		c.drawStilAFrame(ox+3, oy+2, N+2, H-4, amigaFrameOpts{
			Accent:  cell.Hex(goldHex),
			FillBG:  cell.Hex(panelHex),
			HasFill: true,
		})
	}

	if m.Config.ASCII {
		// ASCII fallback renders clean framed concierge emblem with zero half-blocks.
		midX := 4 + N/2
		midY := H / 2
		centerPortrait := func(y int, s, fg string, bold bool) {
			put(midX-len(s)/2, y, s, fg, panelHex, bold)
		}
		centerPortrait(midY-4, "+--------------------+", brassHex, false)
		centerPortrait(midY-3, "|   NIGHT CONCIERGE  |", brightGoldHex, true)
		centerPortrait(midY-2, "|   HOTEL CHECK IN   |", goldHex, false)
		centerPortrait(midY-1, "+--------------------+", brassHex, false)
		if m.adultContentFailure != "" {
			centerPortrait(midY+1, "[ Verification needed ]", t.Bad, true)
		} else if m.checkInChoice == sfw.ModeNSFW {
			centerPortrait(midY+1, "[ NSFW selected ]", pinkHex, true)
		} else {
			centerPortrait(midY+1, "[ SFW default ]", brightGoldHex, true)
		}
		centerPortrait(midY+3, "(ASCII mode)", mutedHex, false)
	} else if spriteHasArt {
		sp := m.Assets.CheckIn.Sprite(N)
		sp.Draw(c.Cells, c.W, c.H, ox+4, oy+H-3-N/2, step)
	} else {
		// Minimal fallback for lightweight unit fixtures without checkin.pack.
		midX := 4 + N/2
		midY := H / 2
		label := "NIGHT CONCIERGE"
		put(midX-len(label)/2, midY, label, goldHex, panelHex, true)
	}

	rail := "  " + diamond + "  " + heart + "  " + diamond + "  "
	railBG := panelHex
	if !m.Config.ASCII {
		railBG = "#2C1412"
	}
	put(N/2-1, H-3, rail, brightGoldHex, railBG, false)

	// Right column centered at cx = (W + N + 4) / 2.
	cx := (W + N + 4) / 2
	midVelvet := func(y int, s, fg string, bold bool) {
		putVelvet(cx-cell.PlainWidth(s)/2, y, s, fg, bold)
	}

	// Hotel service bell.
	by := max(2, (H/2-14)/2)
	if m.Config.ASCII {
		for yy, row := range checkInBellASCII {
			fg := goldHex
			if yy == 4 {
				fg = "#A92E58"
			}
			put(cx-7, by+yy, row, fg, panelHex, yy == 0 || yy == 3)
		}
	} else {
		for yy := range 5 {
			cy := oy + by + yy
			if cy < 0 || cy >= c.H {
				continue
			}
			topRow := checkInBellRows[yy*2]
			botRow := checkInBellRows[yy*2+1]
			for xx := range 15 {
				px := ox + cx - 7 + xx
				if px < 0 || px >= c.W {
					continue
				}
				bgLocal := rectVelvetLocalBG(px, cy, rightX, oy+2, rightW, H-4, velvetBase, velvetHi)
				tc, bc := topRow[xx], botRow[xx]
				topC := checkInPalette[tc]
				if tc == ' ' || tc == '.' {
					topC = bgLocal
				}
				botC := checkInPalette[bc]
				if bc == ' ' || bc == '.' {
					botC = bgLocal
				}
				c.Cells[cy*c.W+px] = cell.Cell{
					Rune: '▀',
					FG:   topC,
					BG:   botC,
				}
			}
		}
	}
	putVelvet(cx-11, by+2, diamond, brassHex, false)
	putVelvet(cx+10, by+1, sparkle, brightGoldHex, false)

	midVelvet(by+6, checkInHeading, brightGoldHex, true)

	top, low, accept, exitRow := checkInPositions(H)

	if m.adultContentFailure != "" {
		// Fail-closed persistence error state inside the Check-in right column.
		operation := "loaded"
		if m.adultContentFailure == "save" {
			operation = "saved"
		}
		body := fmt.Sprintf("Acceptance could not be %s safely.\n\nAdult content remains locked.\n\nCheck access to the app user-data folder, then retry or exit.", operation)
		errBoxW := min(35, max(24, W-(N+8)))
		var wrapped []string
		for _, para := range strings.Split(body, "\n") {
			if para == "" {
				wrapped = append(wrapped, "")
				continue
			}
			wrapped = append(wrapped, strings.Split(ansi.Wrap(para, errBoxW, ""), "\n")...)
		}
		errTop := max(by+8, top)
		for i, line := range wrapped {
			if errTop+i < accept-1 {
				midVelvet(errTop+i, line, creamHex, false)
			}
		}
		retryLabel := "Retry"
		exitLabel := "Exit"
		retryW := len(retryLabel) + 2
		exitW := len(exitLabel) + 2
		gap := 4
		ax := ox + cx - (retryW+gap+exitW)/2
		ay := oy + accept + 1
		pt := t
		pt.Panel = panelHex
		c.button(ax, ay, retryLabel, "adult-content-primary", m.AdultContentFocus == 0, pt)
		c.button(ax+retryW+gap, ay, exitLabel, "adult-content-exit", m.AdultContentFocus == 1, pt)
		hint := m.sym("↑ ↓  Choose       Esc  Exit", "Tab  Choose       Esc  Exit")
		midVelvet(exitRow, hint, mutedHex, false)
	} else {
		midVelvet(top-2, checkInSubheading, creamHex, false)

		options := [2]struct {
			mode sfw.Mode
			id   string
			name string
			desc string
			y    int
		}{
			{sfw.ModeSFW, "checkin-sfw", checkInSFWName, checkInSFWDesc, top},
			{sfw.ModeNSFW, "checkin-nsfw", checkInNSFWName, checkInNSFWDesc, low},
		}
		ptr := m.sym("▸", ">")
		for _, opt := range options {
			hot := m.checkInChoice == opt.mode
			hov := c.HoverID == opt.id
			bx := ox + cx - 17
			byy := oy + opt.y

			if m.Config.ASCII {
				borderFg := unselectedHex
				if hot {
					borderFg = goldHex
				}
				drawBox(cx-17, opt.y, 35, 4, borderFg, panelHex, true)
				prefix := "    "
				rowFg, rowBg := creamHex, panelHex
				if hot {
					prefix = "  " + ptr + " "
					rowFg, rowBg = bgHex, goldHex
				}
				rowText := prefix + opt.name
				if pad := 33 - cell.PlainWidth(rowText); pad > 0 {
					rowText += strings.Repeat(" ", pad)
				}
				put(cx-16, opt.y+1, rowText, rowFg, rowBg, hot)
				descFg := mutedHex
				if hot {
					descFg = creamHex
				}
				put(cx-5, opt.y+2, opt.desc, descFg, panelHex, false)
			} else if hot {
				// Raised 3D Deluxe Paint selector plaque (exact 35 x 4 footprint!).
				isNSFW := opt.mode == sfw.ModeNSFW
				cardBg := cell.Hex("#25213A")
				barBg := cell.Hex("#DAB24A")
				barFg := cell.Hex("#12100A")
				bHi := cell.Hex("#FFE8A0")
				bSh := cell.Hex("#8A6422")
				if isNSFW {
					cardBg = cell.Hex("#2E182B")
					barBg = cell.Hex("#C8446C")
					barFg = cell.Hex("#FCF6F8")
					bHi = cell.Hex("#FF9CC0")
					bSh = cell.Hex("#78223E")
				}
				c.fillColor(bx+1, byy+1, 33, 2, cardBg)
				setC := func(xx, yy int, r rune, fg, bg cell.Color, bold bool) {
					if yy >= 0 && yy < c.H && xx >= 0 && xx < c.W {
						var attr cell.Attr
						if bold {
							attr = cell.Bold
						}
						c.row(yy)[xx] = cell.Cell{Rune: r, FG: fg, BG: bg, Attr: attr}
					}
				}
				vbg := func(xx, yy int) cell.Color {
					return rectVelvetLocalBG(xx, yy, rightX, oy+2, rightW, H-4, velvetBase, velvetHi)
				}
				setC(bx, byy, '┏', cell.Hex("#FFFFFF"), vbg(bx, byy), true)
				for i := 1; i < 34; i++ {
					setC(bx+i, byy, '━', bHi, vbg(bx+i, byy), true)
					setC(bx+i, byy+3, '━', bSh, vbg(bx+i, byy+3), true)
				}
				setC(bx+34, byy, '┓', bSh, vbg(bx+34, byy), true)
				setC(bx, byy+1, '┃', bHi, barBg, true)
				rowText := "  " + ptr + " " + opt.name
				if pad := 33 - cell.PlainWidth(rowText); pad > 0 {
					rowText += strings.Repeat(" ", pad)
				}
				if byy+1 >= 0 && byy+1 < c.H && bx+1 >= 0 && bx+1 < c.W {
					cell.WritePlain(c.row(byy + 1)[bx+1:min(c.W, bx+34)], rowText, barFg, barBg, cell.Bold)
				}
				setC(bx+34, byy+1, '┃', bSh, barBg, true)
				setC(bx, byy+2, '┃', bHi, cardBg, true)
				if byy+2 >= 0 && byy+2 < c.H && ox+cx-5 >= 0 && ox+cx-5 < c.W {
					cell.WritePlain(c.row(byy + 2)[ox+cx-5:min(c.W, bx+34)], opt.desc, cell.Hex(creamHex), cardBg, 0)
				}
				setC(bx+34, byy+2, '┃', bSh, cardBg, true)
				setC(bx, byy+3, '┗', bHi, vbg(bx, byy+3), true)
				setC(bx+34, byy+3, '┛', bSh, vbg(bx+34, byy+3), true)
				if bx+35 < ox+W-2 {
					setC(bx+35, byy+1, '▌', amigaShadowBG, vbg(bx+35, byy+1), false)
					setC(bx+35, byy+2, '▌', amigaShadowBG, vbg(bx+35, byy+2), false)
				}
			} else {
				// Recessed inactive Amiga velvet plaque.
				cardBg := cell.Hex("#131222")
				bTop := cell.Hex("#262138")
				bBot := cell.Hex("#4A4260")
				nameFg := cell.Hex("#C8C2D4")
				if hov {
					bTop = cell.Hex("#78669E")
					bBot = cell.Hex("#9A86C0")
					nameFg = cell.Hex("#FFFFFF")
				}
				c.fillColor(bx+1, byy+1, 33, 2, cardBg)
				setC := func(xx, yy int, r rune, fg, bg cell.Color) {
					if yy >= 0 && yy < c.H && xx >= 0 && xx < c.W {
						c.row(yy)[xx] = cell.Cell{Rune: r, FG: fg, BG: bg}
					}
				}
				vbg := func(xx, yy int) cell.Color {
					return rectVelvetLocalBG(xx, yy, rightX, oy+2, rightW, H-4, velvetBase, velvetHi)
				}
				setC(bx, byy, '╭', bTop, vbg(bx, byy))
				for i := 1; i < 34; i++ {
					setC(bx+i, byy, '─', bTop, vbg(bx+i, byy))
					setC(bx+i, byy+3, '─', bBot, vbg(bx+i, byy+3))
				}
				setC(bx+34, byy, '╮', bTop, vbg(bx+34, byy))
				setC(bx, byy+1, '│', bTop, cardBg)
				rowText := "    " + opt.name
				if pad := 33 - cell.PlainWidth(rowText); pad > 0 {
					rowText += strings.Repeat(" ", pad)
				}
				if byy+1 >= 0 && byy+1 < c.H && bx+1 >= 0 && bx+1 < c.W {
					cell.WritePlain(c.row(byy + 1)[bx+1:min(c.W, bx+34)], rowText, nameFg, cardBg, 0)
				}
				setC(bx+34, byy+1, '│', bBot, cardBg)
				setC(bx, byy+2, '│', bTop, cardBg)
				if byy+2 >= 0 && byy+2 < c.H && ox+cx-5 >= 0 && ox+cx-5 < c.W {
					cell.WritePlain(c.row(byy + 2)[ox+cx-5:min(c.W, bx+34)], opt.desc, cell.Hex(mutedHex), cardBg, 0)
				}
				setC(bx+34, byy+2, '│', bBot, cardBg)
				setC(bx, byy+3, '╰', bTop, vbg(bx, byy+3))
				setC(bx+34, byy+3, '╯', bBot, vbg(bx+34, byy+3))
			}
			c.hit(opt.id, bx, byy, 35, 4)
		}

		qy := (low + 4 + accept) / 2
		if m.checkInChoice == sfw.ModeNSFW {
			midVelvet(qy, checkInNSFWQuote, pinkHex, true)
		} else {
			midVelvet(qy, checkInSFWQuote, brightGoldHex, true)
		}

		divY := accept - 1
		if H >= 38 {
			divY = accept - 2
		}
		divider := m.sym("─────────────   ♦   ─────────────", "-------------   *   -------------")
		midVelvet(divY, divider, brassHex, false)

		contLabel := checkInContinue
		if m.Config.ASCII {
			contLabel = checkInContinueASC
			contFg, contBg := goldHex, panelHex
			if c.HoverID == "adult-content-primary" {
				contFg, contBg = bgHex, goldHex
			}
			contW := cell.PlainWidth(contLabel)
			contX := cx - contW/2
			put(contX, accept+1, contLabel, contFg, contBg, true)
			c.hit("adult-content-primary", ox+cx-17, oy+accept+1, 35, 1)
		} else {
			// Approved 2-row Arcade Keycap CTA (fits cleanly in all 4 Check-in sizes!).
			// Width is kept to 34 cols (1-cell bevel on each side of the 32-col label)
			// so even at 100x35 it stays strictly inside the mahogany outer rail.
			kind := arcadeEmerald
			if m.checkInChoice == sfw.ModeNSFW {
				kind = arcadeCrimson
			}
			pal := arcadePaletteFor(kind)
			active := c.HoverID == "adult-content-primary"
			hi, mid, sh := pal.hi, pal.mid, pal.sh
			if active {
				hi, mid, sh = amigaFocusHi, amigaFocusMid, amigaFocusSh
			}
			bw := cell.PlainWidth(contLabel) + 2
			bx := ox + cx - bw/2
			by0 := oy + accept
			vbg := func(xx, yy int) cell.Color {
				return rectVelvetLocalBG(xx, yy, rightX, oy+2, rightW, H-4, velvetBase, velvetHi)
			}
			if by0 >= 0 && by0 < c.H && bx >= 0 && bx+bw <= c.W {
				row0 := c.row(by0)
				row0[bx] = cell.Cell{Rune: '▌', FG: hi, BG: pal.fill}
				cell.WritePlain(row0[bx+1:bx+bw-1], contLabel, pal.txt, pal.fill, cell.Bold)
				row0[bx+bw-1] = cell.Cell{Rune: '▐', FG: mid, BG: pal.fill}
				if bx+bw < ox+W-2 {
					row0[bx+bw] = cell.Cell{Rune: '▌', FG: amigaShadowBG, BG: vbg(bx+bw, by0)}
				}
			}
			if by0+1 >= 0 && by0+1 < c.H && bx >= 0 && bx+bw <= c.W {
				row1 := c.row(by0 + 1)
				leftEdge := mid
				if active {
					leftEdge = amigaFocusMid
				}
				row1[bx] = cell.Cell{Rune: '▀', FG: leftEdge, BG: vbg(bx, by0+1)}
				for i := 1; i < bw-1; i++ {
					row1[bx+i] = cell.Cell{Rune: '▀', FG: sh, BG: vbg(bx+i, by0+1)}
				}
				row1[bx+bw-1] = cell.Cell{Rune: '▀', FG: amigaShadowBG, BG: vbg(bx+bw-1, by0+1)}
				if bx+bw < ox+W-2 {
					row1[bx+bw] = cell.Cell{Rune: '▘', FG: amigaShadowBG, BG: vbg(bx+bw, by0+1)}
				}
			}
			c.hit("adult-content-primary", bx, by0, bw, 2)
		}

		chooseHint := m.sym("↑ ↓  Choose", "Up/Down Choose")
		exitHint := "Esc  Exit"
		gapStr := "       "
		if m.Config.ASCII {
			gapStr = "    "
		}
		totalW := cell.PlainWidth(chooseHint) + len(gapStr) + cell.PlainWidth(exitHint)
		fx := cx - totalW/2
		putVelvet(fx, exitRow, chooseHint+gapStr, mutedHex, false)
		exitX := fx + cell.PlainWidth(chooseHint) + len(gapStr)
		if c.HoverID == "adult-content-exit" {
			put(exitX, exitRow, exitHint, bgHex, goldHex, true)
		} else {
			putVelvet(exitX, exitRow, exitHint, mutedHex, false)
		}
		c.hit("adult-content-exit", ox+exitX, oy+exitRow, cell.PlainWidth(exitHint), 1)
	}

	if !m.Config.ASCII && spriteHasArt {
		m.checkInCache = &Canvas{
			W:     c.W,
			H:     c.H,
			Cells: slices.Clone(c.Cells),
			Hits:  slices.Clone(c.Hits),
		}
		m.checkInCacheMeta = wantKey
	} else {
		m.checkInCache = nil
	}
}
