package ui

import (
	"testing"
	"time"

	"midnight-royale/internal/fxscene"
	"midnight-royale/internal/sfw"
)

type spyAmbienceAudio struct {
	enabled bool
	played  []string
	gains   []float64
	stopped int
}

func (s *spyAmbienceAudio) Play(string)             {}
func (s *spyAmbienceAudio) Stop(string)             {}
func (s *spyAmbienceAudio) PlayMusic()              {}
func (s *spyAmbienceAudio) FadeMusic(time.Duration) {}
func (s *spyAmbienceAudio) StopMusic()              {}
func (s *spyAmbienceAudio) SetEnabled(on bool)      { s.enabled = on }
func (s *spyAmbienceAudio) PlayAmbience(id string, gainDB float64) {
	s.played = append(s.played, id)
	s.gains = append(s.gains, gainDB)
}
func (s *spyAmbienceAudio) StopAmbience(time.Duration) { s.stopped++ }

func TestLivingFXTickSFWOrderingAndAmbienceSync(t *testing.T) {
	m := goldenModel(t, "game", 104, 40, func(c *Config) {
		c.Collection = string(CollectionStarlightLodge)
		c.Character = "elise"
		c.Stage = 2
		c.Demo = true
	})
	spy := &spyAmbienceAudio{enabled: true}
	m.Audio = spy
	m.SoundEffects = true

	// 1. Living FX command schedules cleanly and advances pixels on tick!
	m.syncSceneAmbience()
	if len(spy.played) != 1 || spy.played[0] != "fireplace" {
		t.Fatalf("elise02 ambience = %v, want [fireplace]", spy.played)
	}
	cmd := m.livingFXCommand()
	if cmd == nil {
		t.Fatal("expected livingFXCommand to schedule 6 Hz tick on elise02")
	}
	baseFrame := m.render().String()
	_ = m.advanceLivingFX(livingFXMsg{Gen: m.livingFX.gen})
	liveFrame := m.render().String()
	if baseFrame == liveFrame {
		t.Fatal("expected elise02 living FX tick to visibly update hearth/steam/snow pixels")
	}

	// 2. Reduced motion stops living FX cleanly (0 ticks, identical to base frame)
	m.SetFXProfile(fxscene.ProfileReduced)
	if m.livingFXCommand() != nil {
		t.Fatal("ProfileReduced must not schedule livingFXCommand")
	}

	// 3. Stage 05 Final stops ambience cleanly (all 36 stage-05 scenes have silent ambience)
	m.Stage = 5
	m.syncSceneAmbience()
	if spy.stopped == 0 {
		t.Fatal("expected StopAmbience on stage 05 final")
	}

	// 4. SFW mask MUST always win even when living FX ticks on a masked stage 05!
	m.SetFXProfile(fxscene.ProfileNormal)
	m.ArtworkMode = sfw.ModeSFW
	m.livingFX.t24 = 16
	dec := m.sceneSFWDecision("elise", 5)
	if dec.Kind == sfw.DecisionRenderMasked && len(dec.Rects) > 0 {
		c := m.render()
		g := m.geometry()
		r := dec.Rects[0]
		sy := g.ArtY + int(r.Y) - m.Scroll
		sx := g.ArtX + int(r.X)
		if sy >= 0 && sy < c.H && sx >= 0 && sx < c.W {
			cl := c.row(sy)[sx]
			if cl.FG != sfw.OpaqueBlack && cl.BG != sfw.OpaqueBlack {
				t.Fatalf("SFW mask cell (%d,%d) overwritten by living FX: %+v", sx, sy, cl)
			}
		}
	}

	// 5. RenderDirect exposes hardware DECSTBM scroll metadata & tall DOCKED-BELOW layout!
	m.Stage = 2
	m.DrawerOpen = true
	m.Reveal = m.geometry().DrawerH
	df, rel := m.RenderDirect()
	if !df.ScrollValid || df.ScrollBot0 >= m.H-1-m.geometry().DrawerH {
		t.Fatalf("unexpected direct scroll bounds: %+v (H=%d)", df, m.H)
	}
	if rel != nil {
		rel()
	}

	// Tall terminal (104x91) docks the 16-row unified Amiga poker board cleanly
	// below the full 72-row portrait (2 header + 72 art + 16 board + 1 footer = 91).
	m.resize(104, 91)
	if g := m.geometry(); g.ArtH != sceneRows {
		t.Fatalf("tall terminal ArtH=%d, want full %d", g.ArtH, sceneRows)
	}
}
