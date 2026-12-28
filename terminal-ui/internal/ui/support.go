package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/fxscene"
	"midnight-royale/internal/sfx"
)

// Version is shown in Help > About and by --version. The entrypoint sets it from
// the VERSION file, the single version source.
var Version = "dev"

type settingItem struct {
	id, label, description string
}

func (m *Model) sshAudioSession() (sfx.AudioSession, sfx.AudioPairInfo, bool) {
	sess, ok := m.Audio.(sfx.AudioSession)
	if !ok || sess == nil {
		return nil, sfx.AudioPairInfo{}, false
	}
	info := sess.PairInfo()
	if !info.Enabled || info.PageURL == "" || info.PairCode == "" {
		return nil, sfx.AudioPairInfo{}, false
	}
	return sess, info, true
}

// settingsItems lists the settings rows.
func (m *Model) settingsItems() []settingItem {
	items := []settingItem{
		{id: "reduced-motion", label: fmt.Sprintf("Reduced motion: %t", m.Config.ReducedMotion), description: "Immediate drawer reveal when on. No idle animations."},
		{id: "scroll-step", label: fmt.Sprintf("Mouse wheel: %d rows per step", m.ScrollStep), description: "Keyboard arrows always move one row; portrait dimensions stay fixed."},
		{id: "ascii", label: fmt.Sprintf("ASCII UI fallback: %t", m.Config.ASCII), description: "Uses letters for suits and simpler UI marks. Artwork stays Unicode."},
		{id: "sound", label: fmt.Sprintf("Sound effects: %t", m.SoundEffects), description: "Card, chip, ambience loops, and portrait giggles during play."},
		{id: "fx-profile", label: fmt.Sprintf("Living scene FX: %s", m.EffectiveFXProfile().String()), description: "Ambient water, fire, lamp & snow cadence (OFF = 0 B/s over SSH)."},
	}
	if _, info, ok := m.sshAudioSession(); ok {
		state := "Waiting for pairing"
		if info.ClientConnected {
			state = "Connected"
		}
		browserLink := strings.TrimRight(info.PageURL, "/") + "/#pair=" + info.PairCode
		browserDesc := fmt.Sprintf("%s  (%s)", browserLink, state)
		if m.sshAudioCopyNotice == "browser" {
			browserDesc = "Copied browser link to clipboard! Paste in Chrome/Firefox."
		}
		items = append(items,
			settingItem{id: "ssh-copy-browser", label: "Copy SSH browser audio link", description: browserDesc},
		)
	}
	return items
}

func (m *Model) activateSetting(id string) {
	switch id {
	case "reduced-motion":
		m.Config.ReducedMotion = !m.Config.ReducedMotion
		if m.Config.ReducedMotion {
			m.resetPortraitToStatic()
			m.stopLivingFXTimer()
			if m.DrawerOpen {
				m.Reveal = m.geometry().DrawerH
			} else {
				m.Reveal = 0
			}
		} else if m.livingFX.profile == fxscene.ProfileReduced {
			m.livingFX.profile = fxscene.ProfileNormal
			m.livingFX.userProfile = fxscene.ProfileNormal
		}
	case "fx-profile":
		next := m.EffectiveFXProfile().Next()
		m.SetFXProfile(next)
		if next != fxscene.ProfileReduced {
			m.Config.ReducedMotion = false
		}
	case "scroll-step":
		m.ScrollStep = m.ScrollStep%5 + 1
	case "ascii":
		m.Config.ASCII = !m.Config.ASCII
	case "sound":
		m.SoundEffects = !m.SoundEffects
		if m.Audio != nil {
			m.Audio.SetEnabled(m.SoundEffects)
		}
		m.syncSceneAmbience()
	case "ssh-copy-browser":
		if _, info, ok := m.sshAudioSession(); ok {
			m.pendingClipboard = strings.TrimRight(info.PageURL, "/") + "/#pair=" + info.PairCode
			m.sshAudioCopyNotice = "browser"
		}
	}
}

func (m *Model) settings(c *Canvas, t Theme) {
	wp := collectionWallpaper(m.SelectedCollection)
	c.drawBayerWallpaper(2, m.H-2, wp)
	items := m.settingsItems()
	w := min(88, m.W-6)
	h := min(m.H-5, 6+len(items)*3+3)
	x := (m.W - w) / 2
	y := max(3, (m.H-h)/2)
	c.box(x, y, w, h, t)
	pt := t
	pt.BG = t.Panel
	c.putStyled(x+3, y+2, "SETTINGS · DISPLAY, LIVING FX & AUDIO", t.Accent, t.Panel, true)
	c.putStyled(x+3, y+3, "Display, interaction, and sound.", t.Muted, t.Panel, false)
	for i, item := range items {
		ry := y + 5 + i*3
		if ry+1 >= y+h-2 {
			break
		}
		c.button(x+3, ry, item.label, fmt.Sprintf("setting:%d", i), m.Setting == i, pt)
		switch item.id {
		case "reduced-motion":
			c.drawAmigaTogglePill(x+w-9, ry, m.Config.ReducedMotion, pt)
		case "ascii":
			c.drawAmigaTogglePill(x+w-9, ry, m.Config.ASCII, pt)
		case "sound":
			c.drawAmigaTogglePill(x+w-9, ry, m.SoundEffects, pt)
		case "fx-profile":
			prof := m.EffectiveFXProfile()
			tag := prof.String()
			c.drawAmigaBadgePill(x+w-4-(len(tag)+2), ry, tag, prof != fxscene.ProfileReduced, pt)
		}
		c.putStyled(x+4, ry+1, item.description, t.Muted, t.Panel, false)
	}
	c.button(x+3, y+h-3, "Back", "back", m.settingsBackFocused(), pt)
}

func (m *Model) modal(c *Canvas, t Theme) {
	if m.Modal == "profile" {
		m.profileModal(c, t)
		return
	}
	if m.Modal == "highscores" {
		m.highScoresModal(c, t)
		return
	}
	if m.Modal == "pause" {
		m.pauseModal(c, t)
		return
	}
	if m.Modal == "victory" {
		m.victoryModal(c, t)
		return
	}
	if m.Modal == "quit" {
		m.quitModal(c, t)
		return
	}
	if m.Modal == "quittomenu" {
		m.quitToMenuModal(c, t)
		return
	}
	if m.Modal == "help" {
		x, y, w, h := m.helpGeometry()
		if m.helpBackdrop == nil {
			m.helpBackdrop = &Canvas{Cells: slices.Clone(c.Cells)}
		}
		c.box(x, y, w, h, t)
		pt := t
		pt.BG = t.Panel
		c.Hits = nil
		m.helpModal(c, x, y, w, h, t, pt)
		return
	}
	if m.Modal == "developer" && !m.devEnabled() {
		return
	}
	w, h := 82, 19
	x := (m.W - w) / 2
	y := (m.H - h) / 2
	c.Hits = nil
	c.panel(x, y, w, h, t)
	pt := t
	pt.BG = t.Panel
	title, body := "", ""
	switch m.Modal {
	case "levelresult":
		title, body = m.levelTransitionText()
	case "developer":
		title = "DEVELOPMENT INSPECTOR / DETERMINISTIC FIXTURES"
		body = fmt.Sprintf("Theme: %s   Screen: %s   Character: %s\nPhase: %s   Level: %d/5\nTerminal: %d x %d   Portrait: 96 x 72   Scroll: %d\n\nF3  Cycle screen\nF4  Cycle hand state\nF5  Next character\nF6  Next image\nF7  Force opponent bust\nF8  Force player bust\nF9  Jump to level 4\n\nEsc closes this inspector. Launch with --dev for visible shortcuts.", t.Name, m.Screen, m.character().Name, m.Phase, m.Stage, m.W, m.H, m.Scroll)
	}
	c.putStyled(x+3, y+2, title, t.Accent, t.Panel, true)
	c.putStyled(x+3, y+4, body, t.Text, t.Panel, false)
	switch m.Modal {
	case "levelresult":
		if m.HasPendingMilestoneSave() {
			c.putStyled(x+3, y+h-4, "Not saved · Retry before starting the next level.", t.Bad, t.Panel, true)
			c.button(x+3, y+h-2, "Retry save", "retry-save", m.ModalFocus == 0, pt)
			c.button(x+18, y+h-2, "Continue anyway", "discard-save", m.ModalFocus == 1, pt)
		} else {
			c.button(x+3, y+h-2, "Continue", "level-continue", true, pt)
		}
	default:
		c.button(x+w-10, y+h-2, "Close", "close", true, pt)
	}
}

// pauseModal sizes the actual border box from ANSI-aware wrapped content.
// Lip Gloss v2 Width/Height include borders; no second border subtraction.
func (m *Model) pauseModal(c *Canvas, t Theme) {
	const padding = 2
	w := min(82, m.W-4)
	inner := w - 2 - 2*padding
	title := ansi.Wrap("TAKE YOUR TIME", inner, "")
	body := ansi.Wrap("Your cards and portrait position are waiting right here.\n\nCompletion checkmarks and preferences are saved locally.", inner, "")
	items := pauseItems()
	titleH, bodyH := strings.Count(title, "\n")+1, strings.Count(body, "\n")+1
	// Two borders, top padding, title/body separator, action separator,
	// every action, and a full blank row below Quit.
	h := 2 + 1 + titleH + 1 + bodyH + 1 + len(items) + 1
	x, y := (m.W-w)/2, (m.H-h)/2
	c.box(x, y, w, h, t)
	c.Hits = nil
	contentX, titleY := x+1+padding, y+2
	bodyY := titleY + titleH + 1
	c.putStyled(contentX, titleY, title, t.Accent, t.Panel, true)
	c.putStyled(contentX, bodyY, body, t.Text, t.Panel, false)
	pt := t
	pt.BG = t.Panel
	for i, item := range items {
		c.button(contentX, bodyY+bodyH+1+i, item.label, item.id, m.ModalFocus == i, pt)
	}
}

// quitModal renders the title-screen quit confirmation. It reuses the pause
// modal's panel chrome with a single question and two inline choices; "No"
// is focused by default so a stray Enter can never quit.
func (m *Model) quitModal(c *Canvas, t Theme) {
	const padding = 2
	title := "Do you want to quit Midnight Royale?"
	w := min(72, m.W-4)
	inner := w - 2 - 2*padding
	x, y := (m.W-w)/2, (m.H-9)/2
	c.Hits = nil
	c.panel(x, y, w, 9, t)
	pt := t
	pt.BG = t.Panel
	c.putStyled(x+1+padding, y+2, ansi.Wrap(title, inner, ""), t.Text, t.Panel, true)
	// Two inline choices centred under the question. quitConfirmItems returns
	// Yes then No; openQuitConfirm sets ModalFocus to 1 (No).
	cx := x + (w-12)/2
	c.button(cx, y+5, "Yes", "quit-yes", m.ModalFocus == 0, pt)
	c.button(cx+8, y+5, "No", "quit-no", m.ModalFocus == 1, pt)
}

// quitToMenuModal renders the Quit-to-Main-Menu confirmation shown from the
// pause menu. It mirrors the title-screen quit confirmation: one question, a
// one-line consequence, and Yes/No choices with "No" focused by default.
func (m *Model) quitToMenuModal(c *Canvas, t Theme) {
	const padding = 2
	title := "Quit current game?"
	body := "Your current run will be lost."
	w := min(72, m.W-4)
	inner := w - 2 - 2*padding
	x, y := (m.W-w)/2, (m.H-9)/2
	c.Hits = nil
	c.panel(x, y, w, 9, t)
	pt := t
	pt.BG = t.Panel
	c.putStyled(x+1+padding, y+2, ansi.Wrap(title, inner, ""), t.Text, t.Panel, true)
	c.putStyled(x+1+padding, y+3, body, t.Text, t.Panel, false)
	cx := x + (w-12)/2
	c.button(cx, y+5, "Yes", "quittomenu-yes", m.ModalFocus == 0, pt)
	c.button(cx+8, y+5, "No", "quittomenu-no", m.ModalFocus == 1, pt)
}
