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

// Returns the heading row and card top; rendering and mouse hit registration
// share these positions through the existing picker, never a second hit table.
func (m *Model) collectionBadge(c *Canvas, t Theme) (headingY, cardTop int) {
	ornament := m.sym("✦", "*")
	offset := 0
	if hs, ok := m.collectionHighScoreLine(); ok {
		c.centerStyled(2, hs, t.Accent, t.BG, true)
		offset = 1
	}
	if m.H < 38 {
		c.centerStyled(2+offset, ornament+" "+m.collection().Name+" "+ornament, t.Accent, t.BG, true)
		return 3 + offset, 5 + offset // consume the old spacer; keep minimum-size cards/actions in place
	}
	lines := splitCollectionBadge(m.collection().Name)
	inner := max(cell.PlainWidth(lines[0]), cell.PlainWidth(lines[1])) + 4
	if inner%2 == 0 {
		inner++
	} // a single centered ornament with equal solid arms
	arm := (inner - 1) / 2
	totalW := inner + 2
	bx := max(0, (c.W-totalW)/2)
	eq := '═'
	if m.Config.ASCII {
		eq = '='
	}
	c.putStyled(bx, 2+offset, m.sym("╔", "+"), t.Accent, t.BG, false)
	c.putRepeat(bx+1, 2+offset, eq, arm, t.Accent, t.BG, false)
	c.putStyled(bx+1+arm, 2+offset, ornament, t.Accent, t.BG, false)
	c.putRepeat(bx+2+arm, 2+offset, eq, arm, t.Accent, t.BG, false)
	c.putStyled(bx+1+inner, 2+offset, m.sym("╗", "+"), t.Accent, t.BG, false)
	vt := m.sym("║", "|")
	for i, line := range lines {
		lw := cell.PlainWidth(line)
		left := (inner - lw) / 2
		yy := 3 + offset + i
		c.putStyled(bx, yy, vt, t.Accent, t.BG, true)
		c.putRepeat(bx+1, yy, ' ', left, t.Accent, t.BG, true)
		c.putStyled(bx+1+left, yy, line, t.Accent, t.BG, true)
		c.putRepeat(bx+1+left+lw, yy, ' ', inner-left-lw, t.Accent, t.BG, true)
		c.putStyled(bx+1+inner, yy, vt, t.Accent, t.BG, true)
	}
	c.putStyled(bx, 5+offset, m.sym("╚", "+"), t.Accent, t.BG, false)
	c.putRepeat(bx+1, 5+offset, eq, arm, t.Accent, t.BG, false)
	c.putStyled(bx+1+arm, 5+offset, ornament, t.Accent, t.BG, false)
	c.putRepeat(bx+2+arm, 5+offset, eq, arm, t.Accent, t.BG, false)
	c.putStyled(bx+1+inner, 5+offset, m.sym("╝", "+"), t.Accent, t.BG, false)
	return 6 + offset, 8 + offset
}
