package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"midnight-royale/internal/art"
	"midnight-royale/internal/directterm"
	"midnight-royale/internal/fxscene"
	"midnight-royale/internal/sfw"
	"midnight-royale/internal/sfx"
)

type livingFXMsg struct {
	Gen uint64
}

type livingFXState struct {
	catalog      *fxscene.Catalog
	profile      fxscene.Profile
	userProfile  fxscene.Profile
	t24          uint64
	gen          uint64
	timerPending bool
	activeAmbID  string
}

func (m *Model) initLivingFX() {
	m.livingFX.catalog = fxscene.DefaultCatalog()
	if m.Config.ReducedMotion {
		m.livingFX.profile = fxscene.ProfileReduced
		m.livingFX.userProfile = fxscene.ProfileReduced
	} else {
		m.livingFX.profile = fxscene.ProfileNormal
		m.livingFX.userProfile = fxscene.ProfileNormal
	}
}

// EffectiveFXProfile returns the currently active living-FX cadence profile.
func (m *Model) EffectiveFXProfile() fxscene.Profile {
	if m.Config.ReducedMotion {
		return fxscene.ProfileReduced
	}
	return m.livingFX.profile
}

// SetFXProfile sets the user-selected living-FX profile (and synchronizes ReducedMotion).
func (m *Model) SetFXProfile(p fxscene.Profile) {
	m.livingFX.userProfile = p
	m.livingFX.profile = p
	if p == fxscene.ProfileReduced {
		m.stopLivingFXTimer()
	}
}

// StepDownFXProfile is called by directterm backpressure telemetry when SSH writes stall.
func (m *Model) StepDownFXProfile() {
	if m.livingFX.profile > fxscene.ProfileReduced {
		m.livingFX.profile--
	}
}

func (m *Model) stopLivingFXTimer() {
	m.livingFX.gen++
	m.livingFX.timerPending = false
}

func (m *Model) activeSceneKeyForFX() string {
	if m.Screen != "game" && m.Screen != "intro" {
		return ""
	}
	ch := m.character()
	dec := m.sceneSFWDecision(ch.ID, m.Stage)
	if dec.Kind == sfw.DecisionOpaqueCover {
		return ""
	}
	return artKey(ch.ID, dec.DisplayStage)
}

func (m *Model) livingFXEligible() bool {
	if m.Config.ReducedMotion || m.livingFX.profile == fxscene.ProfileReduced {
		return false
	}
	if m.Screen != "game" && m.Screen != "intro" {
		return false
	}
	if !m.fitsMinimum() || m.unfocused {
		return false
	}
	if m.Modal != "" && !(m.Modal == "victory" && m.Phase == "victory" && m.Stage == 5) {
		return false
	}
	key := m.activeSceneKeyForFX()
	if key == "" || m.livingFX.catalog == nil {
		return false
	}
	sc := m.livingFX.catalog.Scene(key)
	return sc != nil && len(sc.Layers) > 0
}

func (m *Model) livingFXStepInterval() (time.Duration, uint64) {
	switch m.EffectiveFXProfile() {
	case fxscene.ProfileSparsam:
		return 333 * time.Millisecond, 8 // 3 Hz (8/24s)
	case fxscene.ProfileFull, fxscene.ProfileNormal:
		return 167 * time.Millisecond, 4 // 6 Hz (4/24s)
	default:
		return 0, 0
	}
}

func (m *Model) livingFXCommand() tea.Cmd {
	if !m.livingFXEligible() {
		if m.livingFX.timerPending {
			m.stopLivingFXTimer()
		}
		return nil
	}
	if m.livingFX.timerPending {
		return nil
	}
	interval, _ := m.livingFXStepInterval()
	if interval <= 0 {
		return nil
	}
	m.livingFX.gen++
	m.livingFX.timerPending = true
	gen := m.livingFX.gen
	return tea.Tick(interval, func(time.Time) tea.Msg {
		return livingFXMsg{Gen: gen}
	})
}

func (m *Model) advanceLivingFX(msg livingFXMsg) tea.Cmd {
	if msg.Gen != m.livingFX.gen || !m.livingFX.timerPending {
		return nil
	}
	m.livingFX.timerPending = false
	if !m.livingFXEligible() {
		return nil
	}
	_, step24 := m.livingFXStepInterval()
	m.livingFX.t24 += step24
	return m.livingFXCommand()
}

// applyActiveLivingFX overlays the active scene's declarative Studio FX layers
// onto the portrait canvas cells. Must be called strictly AFTER pose patches
// and BEFORE sfw.ApplyRects so SFW masks always win.
func (m *Model) applyActiveLivingFX(c *Canvas, a *art.Art, g Geometry, scroll int) {
	prof := m.EffectiveFXProfile()
	if prof == fxscene.ProfileReduced || m.livingFX.catalog == nil || a == nil || m.livingFX.t24 == 0 {
		return
	}
	if m.Screen != "game" && m.Screen != "intro" {
		return
	}
	ch := m.character()
	dec := m.sceneSFWDecision(ch.ID, m.Stage)
	if dec.Kind == sfw.DecisionOpaqueCover {
		return
	}
	key := artKey(ch.ID, dec.DisplayStage)
	sc := m.livingFX.catalog.Scene(key)
	if sc == nil {
		return
	}
	sc.ApplyToCanvasCells(c.Cells, c.W, c.H, g.ArtX, g.ArtY, g.ArtH, scroll, a, m.livingFX.t24, prof)
}

// SyncSceneAmbience synchronizes the active scene's Opus ambience loop with
// the current SoundEffects toggle and displayed scene (safe to invoke right
// after mid-game SSH browser audio pairing).
func (m *Model) SyncSceneAmbience() {
	m.syncSceneAmbience()
}

// syncSceneAmbience starts, crossfades, or stops the optional Opus ambience
// background loop whenever the displayed scene or sound-enabled state changes.
func (m *Model) syncSceneAmbience() {
	ap, ok := m.Audio.(sfx.AmbiencePlayer)
	if !ok || ap == nil {
		return
	}
	wantID := ""
	wantGainDB := 0.0
	if m.SoundEffects && (m.Screen == "game" || m.Screen == "intro") && m.livingFX.catalog != nil {
		if key := m.activeSceneKeyForFX(); key != "" {
			if sc := m.livingFX.catalog.Scene(key); sc != nil {
				wantID = sc.Ambience.ID
				wantGainDB = sc.Ambience.GainDB
			}
		}
	}
	if wantID == m.livingFX.activeAmbID {
		return
	}
	m.livingFX.activeAmbID = wantID
	if wantID == "" {
		ap.StopAmbience(800 * time.Millisecond)
		return
	}
	ap.PlayAmbience(wantID, wantGainDB)
}

// sceneGiggleConfig returns the per-scene Studio giggle tuning (defaulting to
// Claes's tuned 55% chance / 20s cooldown when no custom override exists).
func (m *Model) sceneGiggleConfig() (chance float64, cooldown time.Duration) {
	chance = giggleChance
	cooldown = giggleCooldown
	if m.livingFX.catalog == nil {
		return
	}
	if key := m.activeSceneKeyForFX(); key != "" {
		if sc := m.livingFX.catalog.Scene(key); sc != nil {
			if sc.Giggles.Chance > 0 {
				chance = sc.Giggles.Chance
			}
			if sc.Giggles.CooldownS > 0 {
				cooldown = time.Duration(sc.Giggles.CooldownS) * time.Second
			}
		}
	}
	return
}

// RenderDirect implements directterm.DirectModel so directterm encodes *ui.Model's
// Canvas cells directly without Canvas.String() or uv.NewStyledString() parsing.
func (m *Model) RenderDirect() (directterm.DirectFrame, func()) {
	c := m.render()
	// Screens with OSC 8 hyperlinks keep the exact linked ANSI string fallback.
	if m.Screen == exitScreen || m.Modal == "highscores" {
		out := c.String()
		c.release()
		if m.Screen == exitScreen {
			out = exitLinkedURLs.Replace(out)
		} else {
			out = highScoresWebLinkReplacer.Replace(out)
		}
		return directterm.DirectFrame{
			W:            m.W,
			H:            m.H,
			Title:        "Midnight Royale",
			AltScreen:    true,
			MouseMotion:  m.Screen != exitScreen,
			ReportFocus:  true,
			FallbackANSI: out,
		}, nil
	}

	g := m.geometry()
	scrollValid := false
	scrollTop0, scrollBot0 := 0, 0
	if m.Screen == "game" && m.Modal == "" && m.fitsMinimum() && g.ArtH > 2 && g.ArtH < sceneRows {
		scrollTop0 = g.ArtY
		scrollBot0 = g.ArtY + g.ArtH - 1
		// Keep DECSTBM strictly above any visible poker drawer or victory plaque!
		if m.Phase != "victory" && m.Phase != "match" && m.Reveal > 0 {
			drawerTop := m.H - 1 - min(m.Reveal, g.DrawerH)
			if drawerTop-1 < scrollBot0 {
				scrollBot0 = drawerTop - 1
			}
		}
		if scrollBot0 > scrollTop0+1 {
			scrollValid = true
		}
	}

	frame := directterm.DirectFrame{
		W:           c.W,
		H:           c.H,
		Cells:       c.Cells,
		Title:       "Midnight Royale",
		AltScreen:   true,
		MouseMotion: true,
		ReportFocus: true,
		ScrollValid: scrollValid,
		ScrollTop0:  scrollTop0,
		ScrollBot0:  scrollBot0,
		ScrollOff:   m.Scroll,
		ScrollArtX:  g.ArtX,
		ScrollArtW:  sceneColumns,
	}
	return frame, c.release
}
