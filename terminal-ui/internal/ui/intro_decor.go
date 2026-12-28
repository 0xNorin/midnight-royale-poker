package ui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"midnight-royale/internal/cell"
	"midnight-royale/internal/introanim"
)

const openingAnimInterval = time.Second / introanim.FPS

type openingAnimMsg struct{ Epoch uint64 }

func (m *Model) openingAnimEnabled() bool {
	return m.Screen == "opening" && m.Modal == "" && m.sized && m.fitsMinimum() && !m.Config.ReducedMotion && m.Assets.Intro != nil
}

// stopOpeningAnim halts any pending animation timer and invalidates in-flight
// tick messages. Elapsed time is preserved so closing a modal (such as Help)
// resumes smoothly instead of restarting from zero.
func (m *Model) stopOpeningAnim() {
	if m.openingAnimActive || m.openingAnimPending {
		if m.openingAnimActive && !m.openingAnimStart.IsZero() && !m.openingManualClock {
			if el := m.now().Sub(m.openingAnimStart).Seconds(); el > 0 {
				m.openingElapsed = el
			}
		}
		m.openingAnimEpoch++
		m.openingAnimActive, m.openingAnimPending = false, false
	}
}

// resetOpeningAnim stops the opening timer and rewinds the choreography to t=0
// for a fresh visit to the opening screen.
func (m *Model) resetOpeningAnim() {
	m.stopOpeningAnim()
	m.openingAnimStart = time.Time{}
	m.openingElapsed = 0
	m.openingManualClock = false
}

func (m *Model) openingAnimCommand() tea.Cmd {
	if !m.openingAnimEnabled() {
		m.stopOpeningAnim()
		return nil
	}
	if !m.openingAnimActive {
		m.openingAnimActive = true
		m.openingAnimEpoch++
		if !m.openingManualClock {
			offset := time.Duration(m.openingElapsed * float64(time.Second))
			m.openingAnimStart = m.now().Add(-offset)
		}
	}
	if m.openingAnimPending {
		return nil
	}
	m.openingAnimPending = true
	epoch := m.openingAnimEpoch // never capture mutable model state in a timer closure
	return tea.Tick(openingAnimInterval, func(time.Time) tea.Msg { return openingAnimMsg{Epoch: epoch} })
}

func (m *Model) advanceOpeningAnim(epoch uint64) bool {
	if epoch != m.openingAnimEpoch || !m.openingAnimPending || !m.openingAnimEnabled() {
		return false
	}
	m.openingAnimPending = false
	if !m.openingManualClock && !m.openingAnimStart.IsZero() {
		if el := m.now().Sub(m.openingAnimStart).Seconds(); el > 0 {
			m.openingElapsed = el
		}
	}
	return true
}

func (m *Model) openingSeconds() float64 {
	if m.Config.ReducedMotion {
		return introanim.SettledTime
	}
	if m.openingManualClock {
		return m.openingElapsed
	}
	if m.openingAnimActive && !m.openingAnimStart.IsZero() {
		if el := m.now().Sub(m.openingAnimStart).Seconds(); el > 0 {
			return el
		}
	}
	return m.openingElapsed
}

// setOpeningTime pins the opening animation clock to an exact timestamp for
// deterministic tests and golden frame snapshots.
func (m *Model) setOpeningTime(sec float64) {
	m.openingManualClock = true
	m.openingElapsed = sec
}

// splitCollectionBadge upper-cases a collection display name and splits it
// into two word-balanced lines for the decorative two-line selector badge.
func splitCollectionBadge(name string) [2]string {
	words := strings.Fields(strings.ToUpper(name))
	if len(words) == 0 {
		return [2]string{name, ""}
	}
	mid := (len(words) + 1) / 2
	return [2]string{strings.Join(words[:mid], " "), strings.Join(words[mid:], " ")}
}

// pickerStartY computes the vertically centered starting row for Character
// Selection inside rows [2 .. m.H-2] so tall terminals keep balanced margins
// above and below the marquee/cards/controls without shifting when browsing
// characters with 1-line vs 2-line intros.
func (m *Model) pickerStartY() int {
	bandTop := 2
	bandH := max(1, m.H-3)
	hsH := 0
	if _, ok := m.collectionHighScoreLine(); ok {
		hsH = 1
	}
	badgeH := 1
	if m.H >= 38 {
		badgeH = 4
	}
	btnRows := 1
	if !m.Config.ASCII && m.H >= 40 {
		btnRows = 2
	}
	// badge + 2 heading + 20 cards + 1 gap + 2 stable desc slot + 1 gap + btnRows + 1 gap + 1 pager
	descSlot := 1
	if m.H >= 42 {
		descSlot = 2
	}
	blockH := hsH + badgeH + 2 + 20 + 1 + descSlot + 1 + btnRows + 1 + 1
	return bandTop + max(0, (bandH-blockH)/2)
}

// Returns the heading row and card top; rendering and mouse hit registration
// share these positions through the existing picker, never a second hit table.
func (m *Model) collectionBadge(c *Canvas, t Theme) (headingY, cardTop int) {
	ornament := m.sym("✦", "*")
	wp := collectionWallpaper(m.SelectedCollection)
	bgFallback := cell.Hex(t.BG)
	baseY := m.pickerStartY()
	offset := 0
	if hs, ok := m.collectionHighScoreLine(); ok {
		c.centerStyledOverWallpaper(baseY, hs, cell.Hex(t.Accent), wp, bgFallback, true)
		offset = 1
	}
	if m.H < 38 {
		c.centerStyledOverWallpaper(baseY+offset, ornament+" "+m.collection().Name+" "+ornament, cell.Hex(t.Accent), wp, bgFallback, true)
		return baseY + 1 + offset, baseY + 3 + offset // consume the old spacer; keep minimum-size cards/actions in place
	}
	lines := splitCollectionBadge(m.collection().Name)
	inner := max(cell.PlainWidth(lines[0]), cell.PlainWidth(lines[1])) + 4
	if inner%2 == 0 {
		inner++
	} // a single centered ornament with equal solid arms
	totalW := inner + 2
	bx := max(0, (c.W-totalW)/2)
	if m.Config.ASCII {
		arm := (inner - 1) / 2
		c.putStyled(bx, baseY+offset, "+", t.Accent, t.BG, false)
		c.putRepeat(bx+1, baseY+offset, '=', arm, t.Accent, t.BG, false)
		c.putStyled(bx+1+arm, baseY+offset, ornament, t.Accent, t.BG, false)
		c.putRepeat(bx+2+arm, baseY+offset, '=', arm, t.Accent, t.BG, false)
		c.putStyled(bx+1+inner, baseY+offset, "+", t.Accent, t.BG, false)
		for i, line := range lines {
			lw := cell.PlainWidth(line)
			left := (inner - lw) / 2
			yy := baseY + 1 + offset + i
			c.putStyled(bx, yy, "|", t.Accent, t.BG, true)
			c.putRepeat(bx+1, yy, ' ', left, t.Accent, t.BG, true)
			c.putStyled(bx+1+left, yy, line, t.Accent, t.BG, true)
			c.putRepeat(bx+1+left+lw, yy, ' ', inner-left-lw, t.Accent, t.BG, true)
			c.putStyled(bx+1+inner, yy, "|", t.Accent, t.BG, true)
		}
		c.putStyled(bx, baseY+3+offset, "+", t.Accent, t.BG, false)
		c.putRepeat(bx+1, baseY+3+offset, '=', arm, t.Accent, t.BG, false)
		c.putStyled(bx+1+arm, baseY+3+offset, ornament, t.Accent, t.BG, false)
		c.putRepeat(bx+2+arm, baseY+3+offset, '=', arm, t.Accent, t.BG, false)
		c.putStyled(bx+1+inner, baseY+3+offset, "+", t.Accent, t.BG, false)
		return baseY + 4 + offset, baseY + 6 + offset
	}

	// Stil A beveled mahogany & antique-brass hotel marquee (right-side shadow only
	// so the "Choose your opponent" heading directly below stays clean and crisp).
	const marqueeBG = "#1B192C"
	c.drawStilAFrame(bx, baseY+offset, totalW, 4, amigaFrameOpts{
		Accent:  cell.Hex(t.Accent),
		FillBG:  cell.Hex(marqueeBG),
		HasFill: true,
	})
	c.darkenRect(bx+totalW, baseY+1+offset, 1, 3, 35, 100)
	for i, line := range lines {
		lw := cell.PlainWidth(line)
		left := (inner - lw) / 2
		yy := baseY + 1 + offset + i
		fg := "#FFF4CE"
		if i == 1 {
			fg = t.Accent
		}
		c.putStyled(bx+1+left, yy, line, fg, marqueeBG, true)
	}
	return baseY + 4 + offset, baseY + 6 + offset
}
