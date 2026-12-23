package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/cell"
	"midnight-royale/internal/introanim"
)

const exitScreen = "exit"

type exitLink struct {
	suit, asciiSuit, label, url string
	color                       cell.Color
}

var (
	exitNightColor  = cell.Hex("#0D101C")
	exitPurpleColor = cell.Hex("#1C1134")
	exitGoldColor   = cell.Hex("#FFE0A0")
	exitBottomGold  = cell.Hex("#DDB979")
	exitCreamColor  = cell.Hex("#F3EDDE")

	// Fixed, approved farewell destinations. Keep longer URLs before prefixes
	// (https://0xnorin.app/ is a prefix of https://0xnorin.app/midnight-royale/)
	// so exitLinkedURLs replaces every URL cleanly in one pass.
	exitLinks = []exitLink{
		{"♠", "S", "Check your high scores", HighScoresWebURL, cell.Hex("#72F5FF")},
		{"♥", "H", "Midnight Royale updates", "https://0xnorin.app/midnight-royale/", cell.Hex("#FF89CF")},
		{"♦", "D", "Upcoming games by 0xNorin", "https://0xnorin.app/", cell.Hex("#C1ABFF")},
	}

	exitLinkedURLs = func() *strings.Replacer {
		var pairs []string
		for _, l := range exitLinks {
			pairs = append(pairs, l.url, ansi.SetHyperlink(l.url)+l.url+ansi.ResetHyperlink())
		}
		return strings.NewReplacer(pairs...)
	}()
)

// requestExit routes a deliberate quit action to the native exit screen. The
// first request opens the screen (consuming the input that triggered it); a
// request that arrives while the screen is already open terminates the program
// cleanly. The update-restart path bypasses this and returns tea.Quit directly,
// so a restart never shows the farewell screen.
func (m *Model) requestExit() tea.Cmd {
	if m.Screen == exitScreen {
		return tea.Quit
	}
	m.goScreen(exitScreen)
	return nil
}

// openQuitConfirm opens the global-title-screen quit confirmation, defaulting focus
// to "No" so a stray Enter can never quit.
func (m *Model) openQuitConfirm() {
	m.openModal("quit")
	m.ModalFocus = 1 // "No"
}

// quitConfirmChoice resolves the quit confirmation. Yes routes through the
// existing clean shutdown flow (requestExit -> farewell screen); No closes
// the dialog and returns to the title screen.
func (m *Model) quitConfirmChoice(quit bool) {
	if quit {
		m.Modal = ""
		m.QuitRequested = true
		return
	}
	m.Modal = ""
}

// openQuitToMenuConfirm opens the Quit-to-Main-Menu confirmation from the
// pause menu, defaulting focus to "No" so a stray Enter can never abandon the
// run.
func (m *Model) openQuitToMenuConfirm() {
	m.openModal("quittomenu")
	m.ModalFocus = 1 // "No"
}

// quitToMenuChoice resolves the Quit-to-Main-Menu confirmation. Yes abandons
// the active run and returns to character selection; No returns to the pause
// menu without touching the run.
func (m *Model) quitToMenuChoice(abandon bool) {
	if abandon {
		m.abandonRun()
		m.goScreen("select")
		return
	}
	m.Modal = "pause"
	m.ModalFocus = 0 // Resume
}

// exitScreenKey handles keyboard input while the exit screen is visible.
// Enter, Escape and q/Q are deliberate exits. Ctrl+C is handled earlier in
// Update and terminates immediately when the exit screen is open.
func (m *Model) exitScreenKey(k string, _ bool) {
	switch k {
	case "enter", "esc", "q", "Q":
		m.QuitRequested = true
	}
}

// exitScreen renders the static neon farewell screen matching the opening
// composition. It renders safely at any terminal size (bypassing the gameplay
// resize hint) and falls back to a compact centered text layout below 100x35.
func (m *Model) exitScreen(c *Canvas, _ Theme) {
	w, h := c.W, c.H
	c.fillColor(0, 0, w, h, exitNightColor)
	if w < 1 || h < 1 {
		return
	}
	put := func(x, y int, text string, fg, bg cell.Color) {
		if y < 0 || y >= h || x >= w {
			return
		}
		cell.WritePlain(c.Cells[y*w+max(0, x):(y+1)*w], text, fg, bg, cell.Bold)
	}
	center := func(y int, text string, fg, bg cell.Color) {
		put(w/2-cell.PlainWidth(text)/2, y, text, fg, bg)
	}

	if w < 100 || h < 35 {
		// Compact fallback keeps the URLs and exit prompt readable after a resize.
		top := max(0, (h-7)/2)
		if h >= 7 {
			center(top, "MIDNIGHT ROYALE", exitGoldColor, exitNightColor)
			center(top+1, "Thanks for playing!", exitCreamColor, exitNightColor)
			top += 3
		}
		for i, l := range exitLinks {
			if top+i >= h-1 {
				break
			}
			url := l.url
			if len(url) > w {
				url = strings.TrimPrefix(url, "https://")
			}
			if len(url) > w {
				url = l.label
			}
			center(top+i, url, l.color, exitNightColor)
		}
		center(min(h-1, top+4), "Enter to exit", exitGoldColor, exitNightColor)
		return
	}

	// Render the settled neon title backdrop directly into the shared canvas,
	// omitting the opening ENTER THE NIGHT prompt, then composite the farewell
	// panel at the exact same vertical bounds.
	layout := m.introRenderer.RenderInto(c.Cells, w, h, introanim.SettledTime, introanim.Options{
		ASCII:      m.Config.ASCII,
		SkipPrompt: true,
	})
	top, bottom := layout.PanelTop, layout.PanelBottom
	const width = 77
	left := w/2 - width/2

	tl, tr, bl, br := m.sym("╭", "+"), m.sym("╮", "+"), m.sym("╰", "+"), m.sym("╯", "+")
	horiz, vert := m.sym("─", "-"), m.sym("│", "|")
	star := m.sym("✦", "*")
	arrow := m.sym("›", ">")

	for y := top; y <= bottom; y++ {
		for x := left; x < left+width; x++ {
			c.Cells[y*w+x] = cell.Cell{Rune: ' ', BG: exitPurpleColor}
		}
		put(left, y, vert, exitGoldColor, exitPurpleColor)
		put(left+width-1, y, vert, exitGoldColor, exitPurpleColor)
	}
	rule := strings.Repeat(horiz, width-2)
	put(left, top, tl+rule+tr, exitGoldColor, exitPurpleColor)
	put(left, bottom, bl+rule+br, exitBottomGold, exitPurpleColor)
	center(top, "  "+star+"  T H A N K S   F O R   P L A Y I N G  "+star+"  ", exitGoldColor, exitPurpleColor)
	for i, l := range exitLinks {
		y := top + 2 + i
		suit := l.suit
		if m.Config.ASCII {
			suit = l.asciiSuit
		}
		put(left+4, y, suit, l.color, exitPurpleColor)
		put(left+7, y, l.label, exitCreamColor, exitPurpleColor)
		put(left+34, y, arrow, l.color, exitPurpleColor)
		put(left+37, y, l.url, l.color, exitPurpleColor)
	}
	center(bottom, "   ENTER   Return to terminal   ", exitNightColor, exitGoldColor)
}
