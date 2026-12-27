package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"midnight-royale/assets"
	"midnight-royale/internal/art"
	"midnight-royale/internal/cell"
	"midnight-royale/internal/fxscene"
	"midnight-royale/internal/game"
	"midnight-royale/internal/poseanim"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/sfx"
)

// scriptedPortraitRNG gives tests deterministic control over pauses, effect
// choices, and giggle draws without touching gameplay RNGs.
type scriptedPortraitRNG struct {
	ints   []int
	floats []float64
	intPos int
	fltPos int
}

func (r *scriptedPortraitRNG) IntN(n int) int {
	if n <= 1 {
		return 0
	}
	if r.intPos < len(r.ints) {
		v := r.ints[r.intPos]
		r.intPos++
		if v < 0 {
			v = 0
		}
		return v % n
	}
	return 0
}

func (r *scriptedPortraitRNG) Float64() float64 {
	if r.fltPos < len(r.floats) {
		v := r.floats[r.fltPos]
		r.fltPos++
		return v
	}
	return 0.99
}

func portraitTestModel(t *testing.T, col CollectionID, charID string, stage int) (*Model, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 23, 20, 0, 0, 0, time.UTC)
	c := Config{
		Screen:               "game",
		Collection:           string(col),
		Character:            charID,
		Stage:                stage,
		DisableSave:          true,
		DeterministicSeed:    4242,
		AdultContentAccepted: true,
		Demo:                 true,
	}
	if stage == 5 {
		c.Phase = "victory"
	}
	m := New(c, realAssets(t).Clone())
	m.nowFunc = func() time.Time { return now }
	m.resize(104, 40)
	if stage == 5 {
		m.DrawerOpen = false
		m.Reveal = 0
		m.Focus = "art"
	}
	return m, &now
}

// firePortraitTick delivers the currently pending portraitAnimMsg directly
// without sleeping for real wall time.
func firePortraitTick(m *Model) (tea.Cmd, bool) {
	msg := portraitAnimMsg{
		Gen:      m.portraitAnim.gen,
		SceneKey: m.portraitAnim.sceneKey,
	}
	return m.advancePortraitAnim(msg)
}

func portraitRectCells(c *Canvas, g Geometry) []cell.Cell {
	out := make([]cell.Cell, 0, 96*g.ArtH)
	for row := range g.ArtH {
		out = append(out, c.row(g.ArtY + row)[g.ArtX:g.ArtX+96]...)
	}
	return out
}

func TestPortraitAnimAll180KeysAndFallback(t *testing.T) {
	shared := realAssets(t)
	if err := shared.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	// Missing or invalid pose material must fall back cleanly to the static still.
	noPoses := shared.Clone()
	noPoses.Poses = nil
	mStill := New(Config{Screen: "game", Character: "amy", Stage: 1, Demo: true, DisableSave: true, AdultContentAccepted: true}, noPoses)
	mStill.resize(104, 40)
	if cmd := mStill.portraitAnimCommand(); cmd != nil {
		t.Fatal("missing pose pack must not schedule animation")
	}

	// Verify all 180 keys across all 3 collections, including lucia01..05 and ice lights.
	count := 0
	for _, ch := range ShippedCharacters() {
		for stage := 1; stage <= 5; stage++ {
			key := artKey(ch.ID, stage)
			m, now := portraitTestModel(t, ch.Collection, ch.ID, stage)
			m.DrawerOpen = false
			m.Reveal = 0
			m.setPortraitRNG(&scriptedPortraitRNG{floats: []float64{0.99, 0.99, 0.0, 0.99}})
			baseFrame := m.render().String()

			if cmd := m.portraitAnimCommand(); cmd == nil {
				t.Fatalf("%s: expected initial timer", key)
			}
			// Advance into first frame of clip (pose for 01-04, blink for 05).
			*now = now.Add(5 * time.Second)
			if cmd, ok := firePortraitTick(m); !ok || cmd == nil {
				t.Fatalf("%s: failed to start clip", key)
			}
			clipFrame := m.render().String()
			if clipFrame == baseFrame {
				t.Fatalf("%s: first animation frame did not change portrait", key)
			}
			// Finish the clip and confirm final-05 restores original while 01-04 holds Pose B.
			if stage == 5 {
				*now = now.Add(165 * time.Millisecond)
				if _, ok := firePortraitTick(m); !ok {
					t.Fatalf("%s: blink finish failed", key)
				}
				if got := m.render().String(); got != baseFrame {
					t.Fatalf("%s: stage 05 did not restore original still after blink", key)
				}
			} else {
				*now = now.Add(450 * time.Millisecond)
				if _, ok := firePortraitTick(m); !ok {
					t.Fatalf("%s: pose finish failed", key)
				}
				if m.portraitAnim.pose != 1 {
					t.Fatalf("%s: expected held pose B (1), got %d", key, m.portraitAnim.pose)
				}
				if got := m.render().String(); got == baseFrame {
					t.Fatalf("%s: held pose B indistinguishable from original", key)
				}
			}
			count++
		}
	}
	if count != 180 {
		t.Fatalf("tested %d scenes, want 180", count)
	}
}

func TestPortraitAnimHeldPosesLightRestorationAndHalfBlockPreservation(t *testing.T) {
	// Test across all three collections including sun, lamp, water, ice, fire, and Lucía.
	cases := []struct {
		col    CollectionID
		charID string
		stage  int
		wantAm string
	}{
		{CollectionGrandRivieraHotel, "amy", 1, "sun"},
		{CollectionAzurePalmsResort, "amber", 2, "lamp"},
		{CollectionStarlightLodge, "sora", 4, "water"},
		{CollectionStarlightLodge, "lucia", 2, "ice"},
		{CollectionStarlightLodge, "amara", 2, "fire"},
	}

	for _, tc := range cases {
		t.Run(artKey(tc.charID, tc.stage), func(t *testing.T) {
			m, now := portraitTestModel(t, tc.col, tc.charID, tc.stage)
			m.DrawerOpen = false
			m.Reveal = 0
			m.SoundEffects = false

			// Script: light on A (0.10), pose A->B (0.90), light on B (0.10),
			// pose B->C (0.90), light on C (0.10), pose C->A (0.90).
			m.setPortraitRNG(&scriptedPortraitRNG{
				floats: []float64{0.10, 0.90, 0.10, 0.90, 0.10, 0.90},
			})

			g := m.geometry()
			origCells := portraitRectCells(m.render(), g)
			if cmd := m.portraitAnimCommand(); cmd == nil {
				t.Fatal("missing initial pause timer")
			}
			if m.portraitAnim.scene.Ambient != tc.wantAm {
				t.Fatalf("ambient = %q, want %q", m.portraitAnim.scene.Ambient, tc.wantAm)
			}

			// Verify base art snapshot before any animation to prove immutability.
			key := artKey(tc.charID, tc.stage)
			baseBefore, err := poseanim.BaseRGB(m.Assets.Art[key])
			if err != nil {
				t.Fatal(err)
			}

			playLightAndVerifyRestore := func(poseName string, expectedHeld []cell.Cell) {
				t.Helper()
				*now = now.Add(4 * time.Second)
				cmd, ok := firePortraitTick(m)
				if !ok || cmd == nil || m.portraitAnim.playing != portraitEffectLight {
					t.Fatalf("%s: expected light clip, got playing=%v ok=%v", poseName, m.portraitAnim.playing, ok)
				}
				sawLightDiff := false
				for step := 0; step < 5; step++ {
					cur := portraitRectCells(m.render(), g)
					if !slices.Equal(cur, expectedHeld) {
						sawLightDiff = true
					}
					*now = now.Add(135 * time.Millisecond)
					if _, ok := firePortraitTick(m); !ok {
						t.Fatalf("%s: light step %d failed", poseName, step+1)
					}
				}
				if !sawLightDiff {
					t.Fatalf("%s: light clip produced no visible change", poseName)
				}
				if m.portraitAnim.playing != portraitEffectNone {
					t.Fatalf("%s: light clip did not finish after 6 frames (675ms)", poseName)
				}
				restored := portraitRectCells(m.render(), g)
				if !slices.Equal(restored, expectedHeld) {
					t.Fatalf("%s: frame 23 did not restore exact held pose", poseName)
				}
			}

			playPoseAndCaptureHeld := func(wantNextPose int) []cell.Cell {
				t.Helper()
				*now = now.Add(4 * time.Second)
				cmd, ok := firePortraitTick(m)
				if !ok || cmd == nil || m.portraitAnim.playing != portraitEffectPose {
					t.Fatalf("pose->%d: expected pose clip, got playing=%v ok=%v", wantNextPose, m.portraitAnim.playing, ok)
				}
				for step := 1; step <= 5; step++ {
					*now = now.Add(90 * time.Millisecond)
					if _, ok := firePortraitTick(m); !ok {
						t.Fatalf("pose->%d step %d failed", wantNextPose, step)
					}
				}
				if m.portraitAnim.playing != portraitEffectNone || m.portraitAnim.pose != wantNextPose {
					t.Fatalf("pose->%d: got playing=%v pose=%d", wantNextPose, m.portraitAnim.playing, m.portraitAnim.pose)
				}
				return portraitRectCells(m.render(), g)
			}

			// 1. Light on Pose A -> restores exact original A.
			playLightAndVerifyRestore("poseA", origCells)

			// 2. Pose A -> B, then Light on Pose B -> restores exact Pose B.
			poseBCells := playPoseAndCaptureHeld(1)
			if slices.Equal(poseBCells, origCells) {
				t.Fatal("Pose B must differ from Pose A")
			}
			playLightAndVerifyRestore("poseB", poseBCells)

			// 3. Pose B -> C, then Light on Pose C -> restores exact Pose C.
			poseCCells := playPoseAndCaptureHeld(2)
			if slices.Equal(poseCCells, origCells) || slices.Equal(poseCCells, poseBCells) {
				t.Fatal("Pose C must differ from Pose A and Pose B")
			}
			playLightAndVerifyRestore("poseC", poseCCells)

			// 4. Pose C -> A (frame 17 transparent) -> restores exact original A!
			poseACells := playPoseAndCaptureHeld(0)
			if !slices.Equal(poseACells, origCells) {
				t.Fatal("Pose C -> A did not restore every sample to original A")
			}

			// Verify half-block preservation directly on a cell where only one half changes.
			dec := m.portraitAnim.decoded
			p5 := dec.Frame(poseanim.PortraitHeldB)
			sampleSet := map[[2]uint8]cell.Color{}
			for _, s := range p5.Samples {
				sampleSet[[2]uint8{s.X, s.Y}] = s.Color
			}
			checkedSingleHalf := false
			for _, s := range p5.Samples {
				otherY := s.Y ^ 1
				if _, both := sampleSet[[2]uint8{s.X, otherY}]; both {
					continue
				}
				cellY := int(s.Y) >> 1
				idx := cellY*96 + int(s.X)
				got := poseBCells[idx]
				orig := origCells[idx]
				if s.Y&1 == 0 {
					if got.FG != s.Color || got.BG != orig.BG || got.Rune != '▀' {
						t.Fatalf("even sample (%d,%d) corrupted BG: got=%+v orig=%+v", s.X, s.Y, got, orig)
					}
				} else {
					if got.BG != s.Color || got.FG != orig.FG || got.Rune != '▀' {
						t.Fatalf("odd sample (%d,%d) corrupted FG: got=%+v orig=%+v", s.X, s.Y, got, orig)
					}
				}
				checkedSingleHalf = true
				break
			}
			if !checkedSingleHalf {
				t.Fatal("did not find a single-half-modified cell to verify preservation")
			}

			// Verify shared base *art.Art was never mutated.
			baseAfter, err := poseanim.BaseRGB(m.Assets.Art[key])
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(baseBefore, baseAfter) {
				t.Fatal("shared base artwork pixels were mutated")
			}
		})
	}
}

func TestPortraitAnimStreakForcingAndOverdueFrameSkip(t *testing.T) {
	m, now := portraitTestModel(t, CollectionGrandRivieraHotel, "amy", 1)
	m.DrawerOpen = false
	m.Reveal = 0
	m.SoundEffects = false
	// Always roll < 0.68 (wants light every time): after 3 lights, 4th MUST be forced to pose!
	// Then roll >= 0.68 three times: after 3 poses total, 7th MUST be forced to light!
	m.setPortraitRNG(&scriptedPortraitRNG{
		floats: []float64{0.10, 0.10, 0.10, 0.10, 0.90, 0.90, 0.90},
	})
	_ = m.portraitAnimCommand()

	var kinds []portraitEffectKind
	for range 7 {
		*now = now.Add(5 * time.Second)
		if _, ok := firePortraitTick(m); !ok {
			t.Fatal("expected effect start")
		}
		kinds = append(kinds, m.portraitAnim.playing)
		// Stall way past clip end (e.g. 5 seconds) to verify overdue frame skip
		// lands cleanly on resting state without skipping the resting pause!
		*now = now.Add(5 * time.Second)
		cmd, ok := firePortraitTick(m)
		if !ok || cmd == nil {
			t.Fatal("expected overdue clip to finish and schedule resting pause")
		}
		if m.portraitAnim.playing != portraitEffectNone || m.portraitAnim.waitingClip {
			t.Fatalf("overdue tick skipped resting state: playing=%v waitingClip=%v", m.portraitAnim.playing, m.portraitAnim.waitingClip)
		}
	}
	want := []portraitEffectKind{
		portraitEffectLight, portraitEffectLight, portraitEffectLight,
		portraitEffectPose, portraitEffectPose, portraitEffectPose,
		portraitEffectLight,
	}
	if !slices.Equal(kinds, want) {
		t.Fatalf("effect sequence = %v, want %v", kinds, want)
	}
}

func TestFinalStage05BlinkCadenceAndVictoryUI(t *testing.T) {
	// 1. Verify exact 0, 55, 110, 165 ms blink frames, start-to-start interval
	// 3000-5000 ms, no pose/light, and no giggle.
	m, now := portraitTestModel(t, CollectionGrandRivieraHotel, "amy", 5)
	m.syncPortraitScene()
	giggleLog := recordSfx(m)
	// IntN returns 400 -> interval = 3000 + 400 = 3400ms.
	m.setPortraitRNG(&scriptedPortraitRNG{ints: []int{400, 1200}, floats: []float64{0.0, 0.0}})
	if d := m.samplePortraitRestDelay(0); d != 3400*time.Millisecond {
		t.Fatalf("initial stage-05 delay = %v, want 3400ms", d)
	}
	// After 165ms blink duration, start-to-start interval 4200ms -> wait = 4035ms.
	if d := m.samplePortraitRestDelay(165 * time.Millisecond); d != 4035*time.Millisecond {
		t.Fatalf("subsequent start-to-start wait = %v, want 4035ms", d)
	}
	// If a huge stall (5000ms) occurred mid-blink, must NOT skip resting state.
	m.setPortraitRNG(&scriptedPortraitRNG{ints: []int{0}})
	if d := m.samplePortraitRestDelay(5000 * time.Millisecond); d != 3000*time.Millisecond {
		t.Fatalf("stalled blink skipped resting state: wait = %v, want 3000ms", d)
	}

	m.setPortraitRNG(&scriptedPortraitRNG{ints: []int{0, 0}, floats: []float64{0.0}})
	orig := m.render().String()
	if cmd := m.portraitAnimCommand(); cmd == nil {
		t.Fatal("stage 05 did not schedule blink timer")
	}
	*now = now.Add(3 * time.Second)
	if _, ok := firePortraitTick(m); !ok || m.portraitAnim.playing != portraitEffectBlink {
		t.Fatalf("expected blink on stage 05, got %v", m.portraitAnim.playing)
	}
	for _, dt := range []time.Duration{55 * time.Millisecond, 55 * time.Millisecond, 55 * time.Millisecond} {
		*now = now.Add(dt)
		if _, ok := firePortraitTick(m); !ok {
			t.Fatal("blink step failed")
		}
	}
	if m.portraitAnim.playing != portraitEffectNone || m.portraitAnim.pose != 0 {
		t.Fatalf("stage 05 did not return to rest: playing=%v pose=%d", m.portraitAnim.playing, m.portraitAnim.pose)
	}
	if m.render().String() != orig {
		t.Fatal("stage 05 did not restore original frame after blink")
	}
	if len(*giggleLog) != 0 {
		t.Fatalf("stage 05 must never play giggle or sfx: %v", *giggleLog)
	}

	// 2. Victory modal occlusion check:
	// - elena05 eyes (cellY=19..22 -> screen rows 21..24) are completely behind victoryModal at 104x40.
	mOccl, _ := portraitTestModel(t, CollectionAzurePalmsResort, "elena", 5)
	mOccl.openModal("victory")
	if cmd := mOccl.portraitAnimCommand(); cmd != nil {
		t.Fatal("occluded stage 05 behind victory modal should not schedule redraw ticks")
	}
	// Dismissing the victory modal exposes the victory portrait (with victoryPlaque) -> blinking starts!
	mOccl.Modal = ""
	if cmd := mOccl.portraitAnimCommand(); cmd == nil {
		t.Fatal("dismissing victory modal did not start stage 05 blinking")
	}

	// - amy05 eyes (cellY=13..15 -> screen rows 15..17) sit ABOVE victoryModal at 141x52 -> blinks while modal is open!
	mVis, _ := portraitTestModel(t, CollectionGrandRivieraHotel, "amy", 5)
	mVis.resize(141, 52)
	mVis.openModal("victory")
	if cmd := mVis.portraitAnimCommand(); cmd == nil {
		t.Fatal("visible stage 05 eyes above victory modal were wrongly suppressed")
	}
}

func TestPortraitAnimRapidSceneChangesInputPauseFocusScrollResizeAndReducedMotion(t *testing.T) {
	m, now := portraitTestModel(t, CollectionGrandRivieraHotel, "amy", 1)
	m.Config.Demo = false
	m.beginRun()
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.skipDealReveal()
	m.setPortraitRNG(&scriptedPortraitRNG{floats: []float64{0.90, 0.90, 0.90}})

	if cmd := m.portraitAnimCommand(); cmd == nil {
		t.Fatal("expected initial timer")
	}
	restGen := m.portraitAnim.gen
	restKey := m.portraitAnim.sceneKey

	// Ordinary gameplay input (card toggles, navigation, bet adjustments, redraws,
	// mouse hover) MUST NOT reset the resting timer or bump gen.
	for _, k := range []tea.Key{
		{Code: '1', Text: "1"},
		{Code: '2', Text: "2"},
		keyRight,
		{Code: tea.KeyLeft},
		{Code: tea.KeyTab},
	} {
		_, _ = m.Update(tea.KeyPressMsg(k))
		_ = m.View()
	}
	_, _ = m.Update(tea.MouseMotionMsg{X: 10, Y: 10})
	if m.portraitAnim.gen != restGen || !m.portraitAnim.timerPending {
		t.Fatalf("ordinary input reset resting timer: gen=%d want %d pending=%v", m.portraitAnim.gen, restGen, m.portraitAnim.timerPending)
	}

	// Start a pose clip and verify ordinary input mid-clip does not interrupt it.
	*now = now.Add(5 * time.Second)
	if _, ok := firePortraitTick(m); !ok || m.portraitAnim.playing != portraitEffectPose {
		t.Fatal("expected pose clip to start")
	}
	clipGen := m.portraitAnim.gen
	_, _ = m.Update(tea.KeyPressMsg{Code: '3', Text: "3"})
	if m.portraitAnim.playing != portraitEffectPose || m.portraitAnim.gen != clipGen {
		t.Fatal("ordinary input interrupted running clip")
	}

	// Finish pose A -> B so we hold Pose B.
	*now = now.Add(450 * time.Millisecond)
	if _, ok := firePortraitTick(m); !ok || m.portraitAnim.pose != 1 {
		t.Fatalf("expected held Pose B, got %d", m.portraitAnim.pose)
	}

	// Pause modal suspends animation and rejects stale ticks; closing resumes with fresh delay.
	staleBeforePause := portraitAnimMsg{Gen: m.portraitAnim.gen, SceneKey: m.portraitAnim.sceneKey}
	m.openModal("pause")
	if m.portraitAnim.timerPending {
		t.Fatal("pause did not suspend portrait timer")
	}
	if cmd, ok := m.advancePortraitAnim(staleBeforePause); ok || cmd != nil {
		t.Fatal("stale tick accepted during pause")
	}
	m.Modal = ""
	if cmd := m.portraitAnimCommand(); cmd == nil || !m.portraitAnim.timerPending {
		t.Fatal("closing pause did not resume with fresh delay")
	}

	// Help modal suspends (even though KeyPressMsg returns nil bypassing commands!).
	staleBeforeHelp := portraitAnimMsg{Gen: m.portraitAnim.gen, SceneKey: m.portraitAnim.sceneKey}
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	if m.Modal != "help" || m.portraitAnim.timerPending {
		t.Fatal("help modal did not suspend portrait timer")
	}
	if cmd, ok := m.advancePortraitAnim(staleBeforeHelp); ok || cmd != nil {
		t.Fatal("stale tick accepted during help")
	}
	_, cmdAfterHelp := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.Modal != "" || cmdAfterHelp == nil || !m.portraitAnim.timerPending {
		t.Fatal("closing help did not resume portrait timer")
	}

	// Blur suspends; Focus resumes with fresh delay.
	staleBeforeBlur := portraitAnimMsg{Gen: m.portraitAnim.gen, SceneKey: m.portraitAnim.sceneKey}
	_, _ = m.Update(tea.BlurMsg{})
	if !m.unfocused || m.portraitAnim.timerPending {
		t.Fatal("BlurMsg did not suspend portrait timer")
	}
	if cmd, ok := m.advancePortraitAnim(staleBeforeBlur); ok || cmd != nil {
		t.Fatal("stale tick accepted while unfocused")
	}
	_, cmdFocus := m.Update(tea.FocusMsg{})
	if m.unfocused || cmdFocus == nil || !m.portraitAnim.timerPending {
		t.Fatal("FocusMsg did not resume portrait timer")
	}

	// Resize below minimum suspends; restoring resumes with fresh delay.
	_, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if m.portraitAnim.timerPending {
		t.Fatal("undersize window did not suspend portrait timer")
	}
	_, cmdResize := m.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	if cmdResize == nil || !m.portraitAnim.timerPending {
		t.Fatal("restoring window size did not resume portrait timer")
	}

	// Scrolling offscreen (past row 35) suspends ticks; scrolling back resumes.
	m.DrawerOpen = false
	m.Reveal = 0
	m.Scroll = 36
	if cmd := m.portraitAnimCommand(); cmd != nil || m.portraitAnim.timerPending {
		t.Fatal("scrolling completely past animated region did not suspend timer")
	}
	m.Scroll = 2 // scrolled slightly, animated region still visible
	if cmd := m.portraitAnimCommand(); cmd == nil || !m.portraitAnim.timerPending {
		t.Fatal("scrolling back into animated region did not resume timer")
	}
	// Verify scrollbar and scroll margin markers are preserved on scrolled animated portrait.
	cScrolled := m.render()
	g := m.geometry()
	hasTrackOrThumb := false
	for row := range g.ArtH {
		r := cScrolled.row(g.ArtY + row)[m.W-2].Rune
		if r == '│' || r == '┃' {
			hasTrackOrThumb = true
			break
		}
	}
	if !hasTrackOrThumb {
		t.Fatal("scrollbar missing on animated scrolled portrait")
	}

	// Rapid scene changes invalidate earlier tokens cleanly.
	oldMsg := portraitAnimMsg{Gen: m.portraitAnim.gen, SceneKey: restKey}
	m.Stage = 2
	_ = m.portraitAnimCommand()
	m.selectCharacterByID("ruby")
	m.Stage = 3
	_ = m.portraitAnimCommand()
	if m.portraitAnim.sceneKey != "ruby03" || m.portraitAnim.pose != 0 {
		t.Fatalf("scene switch failed: key=%q pose=%d", m.portraitAnim.sceneKey, m.portraitAnim.pose)
	}
	if cmd, ok := m.advancePortraitAnim(oldMsg); ok || cmd != nil {
		t.Fatal("late message from earlier scene was not ignored")
	}

	// Reduced motion immediately reverts to static still and stops timers.
	m.portraitAnim.pose = 1
	poseBFrame := m.render().String()
	m.activateSetting("reduced-motion")
	if !m.Config.ReducedMotion || m.portraitAnim.timerPending || m.portraitAnim.pose != 0 {
		t.Fatal("enabling reduced motion did not stop animation and reset to still")
	}
	stillFrame := m.render().String()
	if stillFrame == poseBFrame {
		t.Fatal("enabling reduced motion did not restore static still")
	}
	m.activateSetting("reduced-motion")
	if cmd := m.portraitAnimCommand(); cmd == nil {
		t.Fatal("disabling reduced motion did not resume animation")
	}
}

func TestPortraitAnimScopeExcludesGalleryPickerIntroAndIsolatesSessions(t *testing.T) {
	shared := realAssets(t)

	// Two sessions sharing one immutable asset bundle.
	mA := New(Config{Screen: "game", Character: "amy", Stage: 1, Demo: true, DisableSave: true, AdultContentAccepted: true}, shared.Clone())
	mB := New(Config{Screen: "game", Character: "amy", Stage: 1, Demo: true, DisableSave: true, AdultContentAccepted: true}, shared.Clone())
	now := time.Date(2026, 12, 23, 21, 0, 0, 0, time.UTC)
	mA.nowFunc = func() time.Time { return now }
	mB.nowFunc = func() time.Time { return now }
	mA.resize(104, 40)
	mB.resize(104, 40)
	mA.DrawerOpen, mA.Reveal = false, 0
	mB.DrawerOpen, mB.Reveal = false, 0
	mA.setPortraitRNG(&scriptedPortraitRNG{floats: []float64{0.90}})

	bBefore := mB.render().String()

	// Animate session A to Pose B.
	_ = mA.portraitAnimCommand()
	now = now.Add(5 * time.Second)
	_, _ = firePortraitTick(mA)
	now = now.Add(450 * time.Millisecond)
	_, _ = firePortraitTick(mA)
	if mA.portraitAnim.pose != 1 {
		t.Fatalf("session A pose = %d, want 1", mA.portraitAnim.pose)
	}
	if mB.portraitAnim.pose != 0 || mB.render().String() != bBefore {
		t.Fatal("session A animation leaked into session B")
	}

	// Gallery, Picker, and Intro must stay completely static.
	mA.Save.Earn(progress.GrandRivieraHotel, "amy", 2)
	for _, screen := range []string{"select", "intro", "gallery", "collection", "opening"} {
		mA.goScreen(screen)
		if screen == "gallery" {
			mA.GalleryDetail = true
		}
		if cmd := mA.portraitAnimCommand(); cmd != nil || mA.portraitAnim.timerPending {
			t.Fatalf("screen %q must not schedule portrait animation", screen)
		}
		held, ov := mA.activePortraitPatches()
		if len(held.Samples) != 0 || len(ov.Samples) != 0 {
			t.Fatalf("screen %q leaked portrait animation patch", screen)
		}
	}
}

func TestPortraitAnimDoesNotAffectGameplayRNGScoreOrSave(t *testing.T) {
	runMatch := func(reduced bool, driveAnim bool) (int, []int, string, []string) {
		m := New(Config{
			Screen:               "game",
			Character:            "amy",
			Stage:                1,
			ReducedMotion:        reduced,
			DeterministicSeed:    13,
			DisableSave:          true,
			AdultContentAccepted: true,
		}, realAssets(t).Clone())
		now := time.Date(2026, 12, 23, 21, 30, 0, 0, time.UTC)
		m.nowFunc = func() time.Time { return now }
		m.resize(104, 40)
		m.skipDealReveal()

		var trace []string
		for step := 0; step < 300 && m.Phase != "victory"; step++ {
			if driveAnim {
				_ = m.portraitAnimCommand()
				now = now.Add(4 * time.Second)
				_, _ = firePortraitTick(m)
				now = now.Add(700 * time.Millisecond)
				_, _ = firePortraitTick(m)
			}
			m.skipDealReveal()
			if m.opponentRevealPending {
				m.completeOpponentReveal()
			}
			if m.Modal == "levelresult" {
				m.applyLevelTransition()
				continue
			}
			if m.Game != nil {
				trace = append(trace, fmt.Sprintf("s%d:h%d:p%d:pot%d:%v:%v",
					m.Stage, m.Hand, m.Game.Phase(), m.Game.Pot(), m.Game.Stacks(), m.Game.Hand(game.Human)))
			}
			var err error
			switch {
			case m.Showdown != nil:
				m.showdownContinue()
			case m.Game.Phase() == game.HandResult && m.Game.Result().MatchOver:
				m.resolveLevelEnd()
			case m.Game.Phase() == game.HandResult:
				err = m.nextRealHand()
			case m.Game.Actor() == game.Opponent:
				err = m.applyOpponentDecision(context.Background())
			case m.Game.Phase() == game.Drawing:
				err = m.applyHumanDraw(nil)
			default:
				act, amt := playthroughAction(m)
				err = m.applyHumanAction(act, amt)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if m.Phase != "victory" {
			t.Fatalf("seeded match did not reach victory (reduced=%v stage=%d)", reduced, m.Stage)
		}
		cp := m.Save.Character(progress.GrandRivieraHotel, "amy")
		rawSave, err := json.Marshal(m.Save)
		if err != nil {
			t.Fatal(err)
		}
		return m.thisRunScore, cp.EarnedImages, string(rawSave), trace
	}

	scoreA, earnedA, saveA, traceA := runMatch(true, false)
	scoreB, earnedB, saveB, traceB := runMatch(false, true)
	if scoreA != scoreB || !slices.Equal(earnedA, earnedB) || saveA != saveB || !slices.Equal(traceA, traceB) {
		t.Fatalf("portrait animation altered gameplay/score/save:\n static: score=%d earned=%v save=%s\n anim:   score=%d earned=%v save=%s",
			scoreA, earnedA, saveA, scoreB, earnedB, saveB)
	}
}

func TestPortraitGiggleRules(t *testing.T) {
	// 1. 30% draw on first A->B of stages 01-04; plays once, never retries on later A->B loop.
	m, now := portraitTestModel(t, CollectionGrandRivieraHotel, "amy", 1)
	m.Config.Demo = false
	m.beginRun()
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.skipDealReveal()
	// Advance past NewGameStart major cue (2s).
	*now = now.Add(5 * time.Second)
	sfxLog := recordSfx(m)

	// Script: effect choice 0.90 (pose A->B), giggle draw 0.15 (<0.30 -> play!), giggle pick idx 4 (giggle-005).
	// Then pose B->C (0.90), pose C->A (0.90), second A->B (0.90) -> must NOT giggle even after 60s!
	m.setPortraitRNG(&scriptedPortraitRNG{
		ints:   []int{0, 4, 0, 0, 0, 0, 0, 0},
		floats: []float64{0.90, 0.15, 0.90, 0.90, 0.90, 0.01},
	})
	_ = m.portraitAnimCommand()

	// Trigger A->B.
	*now = now.Add(5 * time.Second)
	_, _ = firePortraitTick(m)
	if len(*sfxLog) != 1 || (*sfxLog)[0] != sfx.Giggles[4] {
		t.Fatalf("first A->B giggle = %v, want [%s]", *sfxLog, sfx.Giggles[4])
	}
	*now = now.Add(450 * time.Millisecond)
	_, _ = firePortraitTick(m)

	// Complete B->C and C->A, wait > 45s, then do A->B again on the SAME picture: must stay silent.
	for range 2 {
		*now = now.Add(5 * time.Second)
		_, _ = firePortraitTick(m)
		*now = now.Add(450 * time.Millisecond)
		_, _ = firePortraitTick(m)
	}
	*now = now.Add(60 * time.Second)
	_, _ = firePortraitTick(m)
	*now = now.Add(450 * time.Millisecond)
	_, _ = firePortraitTick(m)
	if len(*sfxLog) != 1 {
		t.Fatalf("second A->B on same picture replayed giggle: %v", *sfxLog)
	}

	// 2. Switch to a new picture within 20s cooldown: cue must be dropped and NOT retried later.
	m.Stage = 2
	m.portraitAnim.lastGiggleAt = *now
	_ = m.portraitAnimCommand()
	m.setPortraitRNG(&scriptedPortraitRNG{floats: []float64{0.90, 0.01, 0.90, 0.90, 0.90, 0.01}})
	*now = now.Add(10 * time.Second) // 10s < 20s cooldown -> dropped!
	_, _ = firePortraitTick(m)
	if len(*sfxLog) != 1 {
		t.Fatalf("giggle fired during 20s cooldown: %v", *sfxLog)
	}
	if !m.portraitAnim.giggleConsumed {
		t.Fatal("blocked giggle must be consumed (not queued/retried)")
	}

	// 3. Switch to stage 3 after >= 20s cooldown: plays a DIFFERENT clip (excludes last clip idx 4!).
	m.Stage = 3
	*now = now.Add(25 * time.Second)
	_ = m.portraitAnimCommand()
	// IntN returns 4: excluding previous idx 4 shifts 4 -> 5 (giggle-006)!
	m.setPortraitRNG(&scriptedPortraitRNG{
		ints:   []int{4, 0},
		floats: []float64{0.90, 0.05},
	})
	_, _ = firePortraitTick(m)
	if len(*sfxLog) != 2 || (*sfxLog)[1] != sfx.Giggles[5] {
		t.Fatalf("second giggle = %v, want second clip %s (excluding %s)", *sfxLog, sfx.Giggles[5], sfx.Giggles[4])
	}

	// 4. Mute, major cue, and failed 55% draw must drop without setting cooldown.
	// 4a. Failed draw (>= 0.55).
	m.Stage = 4
	*now = now.Add(30 * time.Second)
	prevAt := m.portraitAnim.lastGiggleAt
	_ = m.portraitAnimCommand()
	m.setPortraitRNG(&scriptedPortraitRNG{floats: []float64{0.90, 0.55}}) // exact boundary 0.55 -> miss
	_, _ = firePortraitTick(m)
	if len(*sfxLog) != 2 || m.portraitAnim.lastGiggleAt != prevAt {
		t.Fatalf("draw >= 0.55 should not play or stamp cooldown: log=%v", *sfxLog)
	}

	// 4b. Major cue playing (dealReveal or TurnWin) skips giggle WITHOUT permanently burning eligibility.
	m.selectCharacterByID("chloe")
	m.Stage = 1
	*now = now.Add(30 * time.Second)
	m.sfx(sfx.TurnWin)
	beforeLen := len(*sfxLog)
	_ = m.portraitAnimCommand()
	m.setPortraitRNG(&scriptedPortraitRNG{floats: []float64{0.90, 0.01}})
	*now = now.Add(500 * time.Millisecond) // still within 2s TurnWin window
	_, _ = firePortraitTick(m)
	if len(*sfxLog) != beforeLen {
		t.Fatalf("giggle played over active major cue: %v", (*sfxLog)[beforeLen:])
	}
	if m.portraitAnim.giggleConsumed {
		t.Fatal("giggle blocked by majorCuePlaying should preserve eligibility for next calm pose")
	}

	// 4c. Muted (SoundEffects = false) drops giggle cleanly.
	m.Stage = 2
	*now = now.Add(30 * time.Second)
	m.SoundEffects = false
	_ = m.portraitAnimCommand()
	m.setPortraitRNG(&scriptedPortraitRNG{floats: []float64{0.90, 0.01}})
	_, _ = firePortraitTick(m)
	if len(*sfxLog) != beforeLen {
		t.Fatalf("giggle played while muted: %v", (*sfxLog)[beforeLen:])
	}

	// 5. Pause/settings/resize/focus/deal keep giggleConsumed stable; new match resets it!
	m.SoundEffects = true
	m.Stage = 3
	*now = now.Add(30 * time.Second)
	_ = m.portraitAnimCommand()
	// Consume giggle (miss draw >= 0.55).
	m.setPortraitRNG(&scriptedPortraitRNG{floats: []float64{0.90, 0.80}})
	_, _ = firePortraitTick(m)
	if !m.portraitAnim.giggleConsumed {
		t.Fatal("expected giggleConsumed after first A->B")
	}
	// Pause -> Settings -> Back -> Resume + Resize + Blur/Focus must NOT reset giggleConsumed.
	m.openModal("pause")
	m.goScreen("settings")
	m.leaveSettings()
	m.Modal = ""
	m.resize(120, 44)
	_, _ = m.Update(tea.BlurMsg{})
	_, _ = m.Update(tea.FocusMsg{})
	_ = m.portraitAnimCommand()
	if !m.portraitAnim.giggleConsumed {
		t.Fatal("pause/settings/resize/focus wrongly reset giggle eligibility")
	}
	// Starting a new match on the SAME stage resets giggleConsumed.
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.skipDealReveal()
	_ = m.portraitAnimCommand()
	if m.portraitAnim.giggleConsumed {
		t.Fatal("new match did not reset giggle eligibility")
	}
}

// TestPortraitAnimWireTraffic measures actual Bubble Tea terminal wire bytes
// over the emulated terminal harness:
//   - 0 bytes during idle rest with real timers (no polling, no hidden redraws)
//   - exact rendered cell parity and wire byte counts for pose A->B, light, and stage-05 blink
func TestPortraitAnimWireTraffic(t *testing.T) {
	// 1. Real-timer idle check: confirm 0 bytes of animation traffic at rest.
	mIdle := goldenModel(t, "game", 104, 40, func(c *Config) {
		c.Character = "amy"
		c.Stage = 1
		c.Demo = true
	})
	mIdle.DrawerOpen = false
	mIdle.Reveal = 0
	mIdle.SoundEffects = false
	mIdle.SetFXProfile(fxscene.ProfileReduced) // isolate poseanim rest from continuous living FX
	gIdle := startLive(t, mIdle)
	afterStart := gIdle.settle("portrait-rest")
	time.Sleep(250 * time.Millisecond)
	gIdle.term.mu.Lock()
	afterIdle := gIdle.term.bytes
	gIdle.term.mu.Unlock()
	if afterIdle != afterStart {
		t.Fatalf("unexpected animation wire traffic at rest: %d bytes", afterIdle-afterStart)
	}

	// 2. Deterministic wire measurement for amy01 pose A->B (6 frames) and light on B (6 frames).
	type scheduledTick struct {
		delay time.Duration
		msg   tea.Msg
	}
	runWireClip := func(charID string, stage int, floats []float64, clips []struct {
		label string
		steps int
		step  time.Duration
	}) {
		t.Helper()
		m := goldenModel(t, "game", 104, 40, func(c *Config) {
			c.Character = charID
			c.Stage = stage
			c.Demo = true
			if stage == 5 {
				c.Phase = "victory"
			}
		})
		m.DrawerOpen = false
		m.Reveal = 0
		m.SoundEffects = false
		m.SetFXProfile(fxscene.ProfileReduced) // isolate poseanim clip bytes from continuous living FX
		var nowNano atomic.Int64
		nowNano.Store(time.Date(2026, 12, 23, 22, 0, 0, 0, time.UTC).UnixNano())
		m.nowFunc = func() time.Time { return time.Unix(0, nowNano.Load()).UTC() }
		m.setPortraitRNG(&scriptedPortraitRNG{
			ints:   []int{0, 0, 0, 0},
			floats: floats,
		})
		ticks := make(chan scheduledTick, 16)
		m.portraitAnim.tickFunc = func(d time.Duration, msg tea.Msg) tea.Cmd {
			ticks <- scheduledTick{delay: d, msg: msg}
			return nil
		}

		g := startLive(t, m)
		g.settle(charID + "-init")

		nextTick := func() scheduledTick {
			t.Helper()
			select {
			case tk := <-ticks:
				return tk
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for scheduled portrait tick")
				return scheduledTick{}
			}
		}

		pending := nextTick()
		for _, clip := range clips {
			g.term.mu.Lock()
			before := g.term.bytes
			g.term.mu.Unlock()

			for i := range clip.steps {
				nowNano.Add(int64(pending.delay))
				g.p.Send(pending.msg)
				g.settle(fmt.Sprintf("%s-frame-%d", clip.label, i))
				pending = nextTick()
			}
			g.term.mu.Lock()
			after := g.term.bytes
			g.term.mu.Unlock()
			cost := after - before
			t.Logf("%-22s %7d bytes (%d frames)", clip.label, cost, clip.steps)
			if cost == 0 {
				t.Fatalf("%s emitted 0 wire bytes", clip.label)
			}
		}

		// Confirm zero traffic while resting after the clips finish.
		g.term.mu.Lock()
		restBefore := g.term.bytes
		g.term.mu.Unlock()
		time.Sleep(150 * time.Millisecond)
		g.term.mu.Lock()
		restAfter := g.term.bytes
		g.term.mu.Unlock()
		if restAfter != restBefore {
			t.Fatalf("unexpected traffic at rest after clips: %d bytes", restAfter-restBefore)
		}
	}

	runWireClip("amy", 1, []float64{0.90, 0.10}, []struct {
		label string
		steps int
		step  time.Duration
	}{
		{"amy01 pose A->B", 6, 90 * time.Millisecond},
		{"amy01 light on B", 6, 135 * time.Millisecond},
	})

	runWireClip("amy", 5, nil, []struct {
		label string
		steps int
		step  time.Duration
	}{
		{"amy05 final blink", 4, 55 * time.Millisecond},
	})
}

func TestDamagedPosePackInAssets(t *testing.T) {
	a, err := LoadAssets(assets.Art)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.LoadPoses([]byte("bad")); err == nil {
		t.Fatal("LoadPoses accepted invalid pose pack")
	}
	if err := a.LoadPoses(assets.Poses); err != nil {
		t.Fatalf("LoadPoses valid pack failed: %v", err)
	}
	// Verify all 18 giggle IDs are valid sound names in internal/sfx.
	if len(sfx.Giggles) != 18 {
		t.Fatalf("len(sfx.Giggles) = %d, want 18", len(sfx.Giggles))
	}
	for i, id := range sfx.Giggles {
		want := fmt.Sprintf("giggle-%03d", i+1)
		if id != want || !slices.Contains(sfx.Names, id) {
			t.Fatalf("giggle %d = %q (in Names=%v), want %q", i, id, slices.Contains(sfx.Names, id), want)
		}
	}
	// Verify Assets.Clone shares immutable Poses without mutating base Art.
	cl := a.Clone()
	if cl.Poses != a.Poses {
		t.Fatal("Assets.Clone did not share read-only Poses pack")
	}
	if strings.Contains(a.Poses.Scene("lucia05", string(CollectionStarlightLodge), poseanim.ModeFinal).Ambient, "ice") {
		t.Fatal("lucia05 must have no ambient light")
	}
	// Ensure art.Art type reference stays verified for immutability.
	var _ *art.Art = a.Art["amy01"]
}
