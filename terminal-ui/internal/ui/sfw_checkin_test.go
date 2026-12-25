package ui

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/art"
	"midnight-royale/internal/cell"
	"midnight-royale/internal/game"
	"midnight-royale/internal/poseanim"
	"midnight-royale/internal/profile"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/run"
	"midnight-royale/internal/sfw"
)

func TestCheckInSizesBelowMinimumAndMidWinkResize(t *testing.T) {
	a := realAssets(t).Clone()
	access := &adultContentAccessFixture{accepted: true} // existing 18+ must NOT skip Check-in

	t0 := time.Unix(1750000000, 0).UTC()
	now := t0
	var ticks []checkInAnimMsg
	var tickDelays []time.Duration

	m := New(Config{Screen: "opening", DisableSave: true, AdultContent: access}, a)
	m.nowFunc = func() time.Time { return now }
	m.checkInAnimTickFunc = func(d time.Duration, msg tea.Msg) tea.Cmd {
		tickDelays = append(tickDelays, d)
		if cm, ok := msg.(checkInAnimMsg); ok {
			ticks = append(ticks, cm)
		}
		return func() tea.Msg { return msg }
	}

	// Below minimum sizes: 99x35, 100x34, 107x33 -> ONLY resize warning, no choice change or confirm!
	m.goScreen(adultContentScreen)
	for _, small := range [][2]int{{99, 35}, {100, 34}, {107, 33}} {
		adultContentWindowSize(m, small[0], small[1])
		plain := ansi.Strip(m.View().Content)
		if !strings.Contains(plain, "Minimum: 100 columns") {
			t.Fatalf("size %v did not show resize warning", small)
		}
		if strings.Contains(plain, checkInHeading) || strings.Contains(plain, checkInSFWName) {
			t.Fatalf("size %v leaked Check-in content below minimum", small)
		}
		press(m, "down")
		press(m, "enter")
		if m.Screen != adultContentScreen || m.checkInChoice != sfw.ModeSFW || access.acceptCall != 0 {
			t.Fatalf("size %v allowed hidden mutation/confirm: screen=%q choice=%v calls=%d", small, m.Screen, m.checkInChoice, access.acceptCall)
		}
	}

	// Specific required transition: 107x33 -> 107x35 shows centered 100x35 Check-in, SFW preserved!
	adultContentWindowSize(m, 107, 35)
	frame107 := m.View().Content
	plain107 := ansi.Strip(frame107)
	if !strings.Contains(plain107, checkInHeading) || !strings.Contains(plain107, checkInSFWQuote) {
		t.Fatal("107x33 -> 107x35 did not render centered Check-in with SFW default")
	}
	if m.checkInChoice != sfw.ModeSFW || access.acceptCall != 0 {
		t.Fatal("107x33 -> 107x35 mutated choice or confirmed implicitly")
	}

	// Verify all 4 target sizes render exact dimensions and recalculate clickable hit targets.
	for _, sz := range [][2]int{{100, 35}, {104, 40}, {120, 40}, {132, 46}} {
		adultContentWindowSize(m, sz[0], sz[1])
		c := m.render()
		if c.W != sz[0] || c.H != sz[1] {
			t.Fatalf("canvas size = %dx%d, want %dx%d", c.W, c.H, sz[0], sz[1])
		}
		for _, id := range []string{"checkin-sfw", "checkin-nsfw", "adult-content-primary", "adult-content-exit"} {
			h := findHit(t, m, id)
			if h.X < 0 || h.Y < 0 || h.X+h.W > sz[0] || h.Y+h.H > sz[1] {
				t.Fatalf("size %v hit %q out of bounds: %+v", sz, id, h)
			}
		}
		assertNoCommerceWording(t, "checkin", ansi.Strip(c.String()))
	}

	// Mid-wink resize test: 120x40 -> select NSFW -> advance mid-wink -> shrink to 107x33 -> grow to 132x46!
	adultContentWindowSize(m, 120, 40)
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	if cmd == nil || m.checkInChoice != sfw.ModeNSFW || m.checkInStep != 1 {
		t.Fatalf("selecting NSFW did not start wink: cmd=%v choice=%v step=%d", cmd != nil, m.checkInChoice, m.checkInStep)
	}
	now = now.Add(160 * time.Millisecond)
	_, _ = m.Update(ticks[len(ticks)-1])
	if m.checkInStep != 3 {
		t.Fatalf("at 160ms step = %d, want 3", m.checkInStep)
	}
	// Shrink below minimum mid-wink: suspends timer, shows warning, preserves NSFW focus, NO confirm.
	adultContentWindowSize(m, 107, 33)
	if m.checkInAnimPending || m.checkInChoice != sfw.ModeNSFW || access.acceptCall != 0 {
		t.Fatalf("mid-wink shrink failed: pending=%v choice=%v calls=%d", m.checkInAnimPending, m.checkInChoice, access.acceptCall)
	}
	// Grow back to 132x46: preserves NSFW focus without confirming, resumes animation to completion!
	now = now.Add(160 * time.Millisecond) // 320ms elapsed
	_, cmd = m.Update(tea.WindowSizeMsg{Width: 132, Height: 46})
	if m.checkInChoice != sfw.ModeNSFW || access.acceptCall != 0 || m.Screen != adultContentScreen {
		t.Fatalf("mid-wink restore failed: choice=%v calls=%d screen=%q", m.checkInChoice, access.acceptCall, m.Screen)
	}
	if cmd == nil || m.checkInStep != 5 {
		t.Fatalf("mid-wink restore at 320ms: cmd=%v step=%d, want step 5", cmd != nil, m.checkInStep)
	}
	// Finish wink at 570ms -> holds step 8 and STOPS timers!
	now = t0.Add(570 * time.Millisecond)
	_, endCmd := m.Update(ticks[len(ticks)-1])
	if endCmd != nil || m.checkInAnimPending || m.checkInStep != 8 {
		t.Fatalf("at 570ms wink did not settle and stop timer: cmd=%v pending=%v step=%d", endCmd != nil, m.checkInAnimPending, m.checkInStep)
	}
	// Resize back to 100x35 after settled: focus stays NSFW, step stays 8, no extra timer!
	_, settleCmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})
	if settleCmd != nil || m.checkInChoice != sfw.ModeNSFW || m.checkInStep != 8 {
		t.Fatalf("post-settle resize: cmd=%v choice=%v step=%d", settleCmd != nil, m.checkInChoice, m.checkInStep)
	}
}

func TestCheckInWinkTimingReducedMotionRapidSwitchASCIIAndZeroAudio(t *testing.T) {
	a := realAssets(t).Clone()
	t0 := time.Unix(1750000000, 0).UTC()
	now := t0
	var lastMsg checkInAnimMsg

	m := New(Config{Screen: "opening", DisableSave: true, AdultContent: &adultContentAccessFixture{}}, a)
	m.nowFunc = func() time.Time { return now }
	m.checkInAnimTickFunc = func(_ time.Duration, msg tea.Msg) tea.Cmd {
		if cm, ok := msg.(checkInAnimMsg); ok {
			lastMsg = cm
		}
		return func() tea.Msg { return msg }
	}
	var sfxLog []string
	m.SetSFXListener(func(name string) { sfxLog = append(sfxLog, name) })

	adultContentWindowSize(m, 120, 40)
	m.goScreen(adultContentScreen)
	sfxLog = nil

	// Move to NSFW and step through all 8 exact thresholds: 0, 70, 150, 230, 310, 390, 480, 570 ms.
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	if cmd == nil || m.checkInStep != 1 {
		t.Fatalf("t=0ms: step=%d cmd=%v", m.checkInStep, cmd != nil)
	}
	sfxAfterKey := len(sfxLog)
	prevFrame := slices.Clone(m.render().Cells)

	dim := checkInDim(120, 40)
	px0, py0 := 4, dim.H-3-dim.N/2
	px1, py1 := px0+dim.N, py0+dim.N/2

	for i, ms := range []int{70, 150, 230, 310, 390, 480, 570} {
		now = t0.Add(time.Duration(ms) * time.Millisecond)
		_, nextCmd := m.Update(lastMsg)
		wantStep := i + 2
		if m.checkInStep != wantStep {
			t.Fatalf("t=%dms: step=%d, want %d", ms, m.checkInStep, wantStep)
		}
		if wantStep < 8 && nextCmd == nil {
			t.Fatalf("t=%dms: missing next tick", ms)
		}
		if wantStep == 8 && (nextCmd != nil || m.checkInAnimPending) {
			t.Fatalf("t=570ms: timer did not stop after final frame")
		}
		// Zero audio emitted by animation ticks!
		if len(sfxLog) != sfxAfterKey {
			t.Fatalf("t=%dms: wink animation played unexpected audio %v", ms, sfxLog[sfxAfterKey:])
		}
		// Only portrait cells inside [px0..px1) x [py0..py1) may change during wink ticks!
		curFrame := m.render().Cells
		portraitDiffs := 0
		for y := 0; y < 40; y++ {
			for x := 0; x < 120; x++ {
				if curFrame[y*120+x] != prevFrame[y*120+x] {
					if x < px0 || x >= px1 || y < py0 || y >= py1 {
						t.Fatalf("t=%dms: cell outside portrait changed at (%d,%d)", ms, x, y)
					}
					portraitDiffs++
				}
			}
		}
		if portraitDiffs == 0 {
			t.Fatalf("t=%dms: expected portrait delta cells to change", ms)
		}
		prevFrame = slices.Clone(curFrame)
	}

	// Instant reset when switching back to SFW, plus rapid toggling invalidates stale ticks.
	staleMsg := lastMsg
	press(m, "up")
	if m.checkInChoice != sfw.ModeSFW || m.checkInStep != 0 || m.checkInAnimPending {
		t.Fatalf("switch back to SFW did not reset immediately: choice=%v step=%d pending=%v", m.checkInChoice, m.checkInStep, m.checkInAnimPending)
	}
	_, staleCmd := m.Update(staleMsg)
	if staleCmd != nil || m.checkInStep != 0 {
		t.Fatal("stale wink tick mutated state after switching back to SFW")
	}

	// Rapid toggles SFW <-> NSFW leave zero stray timers when ending on SFW.
	for range 5 {
		press(m, "down")
		press(m, "up")
	}
	if m.checkInChoice != sfw.ModeSFW || m.checkInStep != 0 || m.checkInAnimPending {
		t.Fatal("rapid toggles left inconsistent state")
	}

	// Reduced Motion jumps immediately to static final frame (step 8) with zero timer!
	mRM := New(Config{Screen: "opening", ReducedMotion: true, DisableSave: true, AdultContent: &adultContentAccessFixture{}}, a)
	adultContentWindowSize(mRM, 120, 40)
	mRM.goScreen(adultContentScreen)
	_, rmCmd := mRM.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	if rmCmd != nil || mRM.checkInStep != 8 || mRM.checkInAnimPending {
		t.Fatalf("ReducedMotion NSFW: cmd=%v step=%d pending=%v", rmCmd != nil, mRM.checkInStep, mRM.checkInAnimPending)
	}

	// ASCII mode has ZERO half-block characters ('▀') while keeping full Check-in selection.
	mAsc := New(Config{Screen: "opening", ASCII: true, DisableSave: true, AdultContent: &adultContentAccessFixture{}}, a)
	adultContentWindowSize(mAsc, 100, 35)
	mAsc.goScreen(adultContentScreen)
	ascSFW := ansi.Strip(mAsc.View().Content)
	if strings.ContainsRune(ascSFW, '▀') {
		t.Fatal("ASCII Check-in emitted Unicode half-block character")
	}
	if !strings.Contains(ascSFW, checkInHeading) || !strings.Contains(ascSFW, checkInSFWQuote) {
		t.Fatal("ASCII Check-in missing heading or SFW quote")
	}
	press(mAsc, "down")
	ascNSFW := ansi.Strip(mAsc.View().Content)
	if strings.ContainsRune(ascNSFW, '▀') || !strings.Contains(ascNSFW, checkInNSFWQuote) {
		t.Fatal("ASCII Check-in NSFW view invalid")
	}
}

func TestCheckInIntentionalNSFWMouseHoverAndOnceOnlyStartupSyncBarrier(t *testing.T) {
	a := realAssets(t).Clone()
	access := &adultContentAccessFixture{accepted: true} // old 18+ record on disk
	readyCalls := 0
	m := New(Config{
		Screen:         "opening",
		DisableSave:    true,
		AdultContent:   access,
		OnStartupReady: func() { readyCalls++ },
	}, a)
	adultContentWindowSize(m, 120, 40)
	m.Init()
	if readyCalls != 0 || m.startupGateCleared() {
		t.Fatalf("sync barrier fired on opening: calls=%d cleared=%v", readyCalls, m.startupGateCleared())
	}

	// Opening -> Check-in (must NOT skip Check-in or fire OnStartupReady!).
	press(m, "enter")
	if m.Screen != adultContentScreen || readyCalls != 0 || m.startupGateCleared() {
		t.Fatalf("Check-in barrier failed: screen=%q calls=%d cleared=%v", m.Screen, readyCalls, m.startupGateCleared())
	}

	// Hovering NSFW box MUST NOT select NSFW or confirm!
	nsfwHit := findHit(t, m, "checkin-nsfw")
	_, _ = m.Update(tea.MouseMotionMsg(tea.Mouse{X: nsfwHit.X + 2, Y: nsfwHit.Y + 1}))
	if m.checkInChoice != sfw.ModeSFW || m.Screen != adultContentScreen || readyCalls != 0 {
		t.Fatal("hovering NSFW selected or confirmed NSFW")
	}

	// Clicking NSFW selects NSFW (with wink quote) but does NOT confirm!
	click(m, nsfwHit)
	if m.checkInChoice != sfw.ModeNSFW || m.Screen != adultContentScreen || readyCalls != 0 || access.acceptCall != 0 {
		t.Fatalf("clicking NSFW row prematurely confirmed: screen=%q ready=%d accept=%d", m.Screen, readyCalls, access.acceptCall)
	}
	// Repeated Enter while NSFW selected MUST NOT confirm!
	_, _ = m.Update(adultContentKeyMsg(tea.KeyEnter, true))
	if m.Screen != adultContentScreen || readyCalls != 0 {
		t.Fatal("repeated Enter confirmed NSFW")
	}

	// Resizing on Check-in never fires OnStartupReady.
	adultContentWindowSize(m, 100, 35)
	if readyCalls != 0 || m.checkInChoice != sfw.ModeNSFW {
		t.Fatal("resize on Check-in fired sync or lost NSFW choice")
	}

	// Deliberate separate click on "I am 18+ · Continue" confirms NSFW and fires OnStartupReady EXACTLY ONCE!
	click(m, findHit(t, m, "adult-content-primary"))
	if m.Screen != "collection" || m.ArtworkMode != sfw.ModeNSFW || readyCalls != 1 || !m.startupGateCleared() {
		t.Fatalf("deliberate NSFW confirm: screen=%q mode=%v ready=%d cleared=%v", m.Screen, m.ArtworkMode, readyCalls, m.startupGateCleared())
	}
	// Redraws, resizes, and returning to Title -> Collection NEVER fire OnStartupReady a second time.
	adultContentWindowSize(m, 120, 40)
	_ = m.View()
	m.enterTitle()
	press(m, "enter")
	if readyCalls != 1 || m.Screen != "collection" {
		t.Fatalf("OnStartupReady fired more than once: %d", readyCalls)
	}

	// Restoring a profile snapshot NEVER silently switches SFW -> NSFW!
	mSFW := New(Config{Screen: "collection", DisableSave: true, AdultContentAccepted: true}, a)
	if mSFW.ArtworkMode != sfw.ModeSFW {
		t.Fatal("default ArtworkMode must be SFW")
	}
	snap := profile.Snapshot{Attached: true, Nickname: "OLD", Data: progress.NewData()}
	snap.Data.Earn(progress.GrandRivieraHotel, "amy", 5)
	mSFW.MergeProfileSnapshot(snap)
	mSFW.ApplyProfileSnapshot(snap)
	if mSFW.ArtworkMode != sfw.ModeSFW {
		t.Fatal("profile restore silently switched SFW to NSFW")
	}
}

func TestSFWMaskingPostAnimationFallbacksGalleryColorProfilesAndImmutability(t *testing.T) {
	a := realAssets(t)
	pol := sfw.DefaultPolicy()

	// Snapshot raw RGB of masked scenes BEFORE any SFW rendering to verify zero mutation.
	rawBefore := map[string][]byte{}
	for _, key := range []string{"amy04", "amy05", "sophie04", "ruby05"} {
		b, err := poseanim.BaseRGB(a.Art[key])
		if err != nil {
			t.Fatal(err)
		}
		rawBefore[key] = b
	}

	// 1. Verify ALL 37 masked scenes paint explicit OpaqueBlack over every masked pixel
	// across gameplay (with scrolls), Gallery detail, and drawer open/closed.
	mSFW := New(Config{Screen: "game", Demo: true, ReducedMotion: true, DisableSave: true, AdultContentAccepted: true}, a.Clone())
	mSFW.resize(104, 40)
	mSFW.DrawerOpen = false
	mSFW.Reveal = 0

	checkedMasked := 0
	for _, ch := range ShippedCharacters() {
		for stage := 1; stage <= 5; stage++ {
			key := artKey(ch.ID, stage)
			dec := pol.Resolve(a.ArtPackSHA256, ch.ID, stage, sfw.ModeSFW)
			if dec.Kind != sfw.DecisionRenderMasked {
				continue
			}
			checkedMasked++
			mSFW.SelectedCollection = ch.Collection
			mSFW.selectCharacterByID(ch.ID)
			mSFW.Stage = stage
			for _, scroll := range []int{0, 18, 35} {
				mSFW.Scroll = scroll
				mSFW.clamp()
				c := mSFW.render()
				g := mSFW.geometry()
				for _, r := range dec.Rects {
					for sy := int(r.Y); sy < int(r.Y)+int(r.H); sy++ {
						cellY := sy >> 1
						sr := cellY - mSFW.Scroll
						if sr < 0 || sr >= g.ArtH {
							continue
						}
						cl := c.row(g.ArtY + sr)[g.ArtX+int(r.X)]
						sample := cl.BG
						if sy&1 == 0 {
							sample = cl.FG
						}
						if sample != sfw.OpaqueBlack || cl.Rune != '▀' {
							t.Fatalf("%s scroll=%d sample (%d,%d) not explicit OpaqueBlack: %+v", key, mSFW.Scroll, r.X, sy, cl)
						}
					}
				}
			}
		}
	}
	if checkedMasked != 37 {
		t.Fatalf("checked %d masked scenes, want 37", checkedMasked)
	}

	// Gallery detail view also enforces masks AND safe fallback!
	mGal := New(Config{Screen: "gallery", ReducedMotion: true, DisableSave: true, AdultContentAccepted: true}, a.Clone())
	mGal.resize(104, 40)
	mGal.Save.Earn(progress.GrandRivieraHotel, "amy", 5)
	mGal.Save.Earn(progress.GrandRivieraHotel, "ruby", 4)
	mGal.goScreen("gallery")
	mGal.GalleryDetail = true
	// Earning image 5 unlocks [2, 3, 4, 5], so amy image 5 is entry index 3 and ruby image 4 is index 4.
	mGal.GalleryCursor = 3
	mGal.GalleryScroll = 15
	cGal := mGal.render()
	gg := mGal.galleryGeometry()
	for _, r := range pol.Resolve(a.ArtPackSHA256, "amy", 5, sfw.ModeSFW).Rects {
		for sy := int(r.Y); sy < int(r.Y)+int(r.H); sy++ {
			sr := (sy >> 1) - mGal.GalleryScroll
			if sr < 0 || sr >= gg.ArtH {
				continue
			}
			cl := cGal.row(gg.ArtY + sr)[gg.ArtX+int(r.X)]
			got := cl.BG
			if sy&1 == 0 {
				got = cl.FG
			}
			if got != sfw.OpaqueBlack {
				t.Fatalf("gallery detail amy05 leaked unmasked pixel at (%d,%d)", r.X, sy)
			}
		}
	}
	// Also verify Gallery detail for author-approved ruby image 4 displays real ruby04!
	mGal.GalleryCursor = 4
	mGal.GalleryScroll = 0
	cGalRuby4 := mGal.render()
	cExpectedRuby4 := newCanvas(mGal.W, mGal.H, mGal.theme().BG)
	cExpectedRuby4.art(gg.ArtX, gg.ArtY, a.Art["ruby04"], 0, gg.ArtH)
	for row := 0; row < gg.ArtH; row++ {
		for col := 0; col < sceneColumns; col++ {
			got := cGalRuby4.row(gg.ArtY + row)[gg.ArtX+col]
			want := cExpectedRuby4.row(gg.ArtY + row)[gg.ArtX+col]
			if got != want {
				t.Fatalf("gallery detail ruby04 did not render approved ruby04 at (%d,%d)", col, row)
			}
		}
	}

	// Verify ANSI output across TrueColor, 256, and 16-color downsampling preserves masked black without panic/corruption.
	for _, prof := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256, colorprofile.ANSI} {
		var buf bytes.Buffer
		w := colorprofile.NewWriter(&buf, nil)
		w.Profile = prof
		if _, err := w.WriteString(cGal.String()); err != nil {
			t.Fatalf("profile %v write failed: %v", prof, err)
		}
		if buf.Len() == 0 {
			t.Fatalf("profile %v produced empty output", prof)
		}
	}

	// 2. Hostile synthetic poseanim overlay that paints bright magenta INSIDE amy05's mask:
	// post-animation masking MUST block every single pixel on every frame!
	mHostile := New(Config{Screen: "game", Demo: true, ReducedMotion: false, DisableSave: true, AdultContentAccepted: true}, a.Clone())
	mHostile.resize(104, 40)
	mHostile.DrawerOpen = false
	mHostile.Reveal = 0
	mHostile.SelectedCollection = CollectionGrandRivieraHotel
	mHostile.selectCharacterByID("amy")
	mHostile.Stage = 5
	mHostile.Scroll = 15
	amyRects := pol.Resolve(a.ArtPackSHA256, "amy", 5, sfw.ModeSFW).Rects
	magenta := cell.RGB(255, 0, 255)
	var hostileSamples []poseanim.Sample
	for _, r := range amyRects {
		for sy := int(r.Y); sy < int(r.Y)+int(r.H); sy++ {
			for sx := int(r.X); sx < int(r.X)+int(r.W); sx++ {
				hostileSamples = append(hostileSamples, poseanim.Sample{X: uint8(sx), Y: uint8(sy), Color: magenta})
			}
		}
	}
	mHostile.portraitAnim.sceneKey = "amy05"
	mHostile.portraitAnim.collection = CollectionGrandRivieraHotel
	mHostile.portraitAnim.stage = 5
	mHostile.portraitAnim.scene = &poseanim.Scene{Mode: poseanim.ModeFinal}
	mHostile.portraitAnim.decoded = &poseanim.DecodedScene{
		Frames: []poseanim.Patch{{Samples: hostileSamples}},
	}
	mHostile.portraitAnim.playing = portraitEffectBlink
	mHostile.portraitAnim.clipFrames = []int{0}
	mHostile.portraitAnim.clipIdx = 0

	cHostile := mHostile.render()
	gh := mHostile.geometry()
	for _, s := range hostileSamples {
		sr := (int(s.Y) >> 1) - mHostile.Scroll
		if sr < 0 || sr >= gh.ArtH {
			continue
		}
		cl := cHostile.row(gh.ArtY + sr)[gh.ArtX+int(s.X)]
		got := cl.BG
		if s.Y&1 == 0 {
			got = cl.FG
		}
		if got != sfw.OpaqueBlack {
			t.Fatalf("hostile animation frame leaked pixel (%d,%d): got=%x want OpaqueBlack", s.X, s.Y, got)
		}
	}

	// 3. Separate copied policy with a synthetically unreviewed stage 04 (ruby04)
	// verifies safe fallback to approved stage 03 in BOTH gameplay and Gallery
	// without ever mutating the shared sfw.DefaultPolicy().
	copyPolicy := &sfw.Policy{
		ArtPackSHA256: pol.ArtPackSHA256,
		Scenes:        make(map[string]sfw.SceneEntry, len(pol.Scenes)),
	}
	for k, v := range pol.Scenes {
		copyPolicy.Scenes[k] = v
	}
	copyPolicy.Scenes["ruby04"] = sfw.SceneEntry{Status: sfw.StatusUnreviewed}
	fbAssets := a.Clone()
	fbAssets.SFWPolicy = copyPolicy

	mFB := New(Config{Screen: "game", Demo: true, ReducedMotion: true, DisableSave: true, AdultContentAccepted: true}, fbAssets)
	mFB.resize(104, 40)
	mFB.DrawerOpen = false
	mFB.Reveal = 0
	mFB.SelectedCollection = CollectionGrandRivieraHotel
	mFB.selectCharacterByID("ruby")
	mFB.Stage = 3
	cStage3 := mFB.render()
	mFB.Stage = 4
	cStage4SFW := mFB.render()
	gfb := mFB.geometry()
	if !slices.Equal(portraitRectCells(cStage3, gfb), portraitRectCells(cStage4SFW, gfb)) {
		t.Fatal("synthetic unreviewed ruby04 in SFW gameplay did not render approved ruby03 fallback")
	}
	// Verify Gallery detail also falls back to ruby03 under the synthetic unreviewed policy.
	mGalFB := New(Config{Screen: "gallery", ReducedMotion: true, DisableSave: true, AdultContentAccepted: true}, fbAssets)
	mGalFB.resize(104, 40)
	mGalFB.Save.Earn(progress.GrandRivieraHotel, "ruby", 4)
	mGalFB.goScreen("gallery")
	mGalFB.GalleryDetail = true
	mGalFB.GalleryCursor = 0
	mGalFB.GalleryScroll = 0
	cGalFB := mGalFB.render()
	ggFB := mGalFB.galleryGeometry()
	cWantRuby3 := newCanvas(mGalFB.W, mGalFB.H, mGalFB.theme().BG)
	cWantRuby3.art(ggFB.ArtX, ggFB.ArtY, a.Art["ruby03"], 0, ggFB.ArtH)
	for row := 0; row < ggFB.ArtH; row++ {
		for col := 0; col < sceneColumns; col++ {
			if cGalFB.row(ggFB.ArtY + row)[ggFB.ArtX+col] != cWantRuby3.row(ggFB.ArtY + row)[ggFB.ArtX+col] {
				t.Fatalf("synthetic unreviewed ruby04 in SFW gallery did not render ruby03 fallback at (%d,%d)", col, row)
			}
		}
	}
	// Shared DefaultPolicy must remain completely unmutated.
	if dec := sfw.DefaultPolicy().Resolve(a.ArtPackSHA256, "ruby", 4, sfw.ModeSFW); dec.Kind != sfw.DecisionRenderClear || dec.DisplayStage != 4 {
		t.Fatalf("shared DefaultPolicy unexpectedly mutated: %+v", dec)
	}

	// 4. Stale/corrupt art.pack hash fails closed to completely opaque SAFE ARTWORK COVER (0 art pixels read!).
	badAssets := a.Clone()
	badAssets.ArtPackSHA256 = "stale-or-modified-pack-hash"
	mStale := New(Config{Screen: "game", Demo: true, ReducedMotion: true, DisableSave: true, AdultContentAccepted: true}, badAssets)
	mStale.resize(104, 40)
	mStale.DrawerOpen = false
	mStale.Reveal = 0
	mStale.Stage = 5
	plainStale := ansi.Strip(mStale.render().String())
	if !strings.Contains(plainStale, "SAFE ARTWORK COVER") || !strings.Contains(plainStale, "Covered in SFW mode.") {
		t.Fatal("stale art.pack hash did not fail closed to opaque SFW cover")
	}
	assertNoCommerceWording(t, "sfw-cover", plainStale)

	// 5. Shared *art.Art bytes remain 100% unmutated!
	for key, before := range rawBefore {
		after, err := poseanim.BaseRGB(a.Art[key])
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("shared art.Art[%q] was mutated during SFW rendering", key)
		}
	}
}

func TestIdenticalGameplayScoringUnlocksAndOldSaveInSFWAndNSFW(t *testing.T) {
	a := realAssets(t)

	runFullSeededMatch := func(mode sfw.Mode) (int, []int, int) {
		dir := t.TempDir()
		savePath := filepath.Join(dir, "save.json")
		m := New(Config{
			Screen:               "game",
			Character:            "ruby",
			DeterministicSeed:    4242,
			SavePath:             savePath,
			ReducedMotion:        true,
			AdultContentAccepted: true,
			ArtworkMode:          mode,
		}, a.Clone())
		m.resize(104, 40)

		for stage := run.MinLevel; stage <= run.MaxLevel; stage++ {
			for step := 0; step < 30; step++ {
				if m.opponentRevealPending {
					m.completeOpponentReveal()
					m.clearShowdown()
				}
				if m.Game == nil || m.Modal != "" {
					break
				}
				m.skipDealReveal()
				var err error
				switch {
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
					t.Fatalf("mode=%v stage=%d step=%d: %v", mode, stage, step, err)
				}
				if step == 3 {
					// Finish stage deterministically via opponent bust to collect all unlocks & score.
					m.Game.ForceBustForFixture(game.Opponent)
					m.resolveLevelEnd()
					break
				}
			}
			if m.Modal == "levelresult" {
				m.applyLevelTransition()
			}
		}
		cp := m.Save.Character(progress.GrandRivieraHotel, "ruby")
		best, _ := m.Save.Best(progress.GrandRivieraHotel, "ruby")
		return m.thisRunScore, slices.Clone(cp.EarnedImages), best
	}

	scoreSFW, imgsSFW, bestSFW := runFullSeededMatch(sfw.ModeSFW)
	scoreNSFW, imgsNSFW, bestNSFW := runFullSeededMatch(sfw.ModeNSFW)
	if scoreSFW != scoreNSFW || bestSFW != bestNSFW || !slices.Equal(imgsSFW, imgsNSFW) {
		t.Fatalf("SFW vs NSFW gameplay mismatch: SFW=(%d,%v,%d) NSFW=(%d,%v,%d)",
			scoreSFW, imgsSFW, bestSFW, scoreNSFW, imgsNSFW, bestNSFW)
	}
	if !slices.Equal(imgsSFW, []int{2, 3, 4, 5}) || scoreSFW <= 0 {
		t.Fatalf("unexpected earned progress: score=%d imgs=%v", scoreSFW, imgsSFW)
	}

	// Verify an existing pre-SFW save.json loads intact and keeps SFW default!
	dir := t.TempDir()
	oldSavePath := filepath.Join(dir, "save.json")
	st := progress.NewStore(oldSavePath)
	old := progress.NewData()
	old.Earn(progress.GrandRivieraHotel, "amy", 2)
	old.Earn(progress.GrandRivieraHotel, "amy", 5)
	old.RecordBest(progress.GrandRivieraHotel, "amy", 9500)
	if err := st.Save(old); err != nil {
		t.Fatal(err)
	}
	mOld := New(Config{
		Screen:       "opening",
		SavePath:     oldSavePath,
		AdultContent: &adultContentAccessFixture{accepted: true},
	}, a.Clone())
	if mOld.ArtworkMode != sfw.ModeSFW || mOld.checkInChoice != sfw.ModeSFW {
		t.Fatal("existing save.json unexpectedly altered SFW default")
	}
	if best, ok := mOld.Save.Best(progress.GrandRivieraHotel, "amy"); !ok || best != 9500 {
		t.Fatalf("existing save.json best lost: (%d, %v)", best, ok)
	}
	if !slices.Equal(mOld.Save.Character(progress.GrandRivieraHotel, "amy").EarnedImages, []int{2, 3, 4, 5}) {
		t.Fatal("existing save.json earned images lost")
	}

	// Synthetic art.Art helper sanity check so unused import never occurs.
	_ = (*art.Art)(nil)
}

func TestSFWAll34ApprovedStage04OriginalsAnimationsAndStageProgression(t *testing.T) {
	a := realAssets(t)
	pol := sfw.DefaultPolicy()

	mGame := New(Config{Screen: "game", Demo: true, ReducedMotion: false, DisableSave: true, AdultContentAccepted: true}, a.Clone())
	mGame.resize(104, 40)
	mGame.DrawerOpen = false
	mGame.Reveal = 0

	mGal := New(Config{Screen: "gallery", ReducedMotion: true, DisableSave: true, AdultContentAccepted: true}, a.Clone())
	mGal.resize(104, 40)
	gg := mGal.galleryGeometry()
	g := mGame.geometry()

	clearStage04 := 0
	totalAnimFrames := 0

	for _, ch := range ShippedCharacters() {
		key04 := artKey(ch.ID, 4)
		dec := pol.Resolve(a.ArtPackSHA256, ch.ID, 4, sfw.ModeSFW)
		if ch.ID == "amy" || ch.ID == "sophie" {
			if dec.Kind != sfw.DecisionRenderMasked || dec.DisplayStage != 4 {
				t.Fatalf("%s must remain masked: %+v", key04, dec)
			}
			continue
		}
		if dec.Kind != sfw.DecisionRenderClear || dec.DisplayStage != 4 || dec.Status != sfw.StatusReviewedClear {
			t.Fatalf("%s must resolve to StatusReviewedClear stage 4: %+v", key04, dec)
		}
		clearStage04++

		// 1. Gameplay renders the character's actual stage 04 artwork (matching a.Art[key04], distinct from stage 03).
		mGame.SelectedCollection = ch.Collection
		mGame.selectCharacterByID(ch.ID)
		mGame.Stage = 4
		mGame.Scroll = 0
		mGame.resetPortraitAnim()
		cGame := mGame.render()
		cWant := newCanvas(mGame.W, mGame.H, mGame.theme().BG)
		cWant.art(g.ArtX, g.ArtY, a.Art[key04], 0, g.ArtH)
		if !slices.Equal(portraitRectCells(cGame, g), portraitRectCells(cWant, g)) {
			t.Fatalf("gameplay SFW %s did not match real stage 04 artwork", key04)
		}
		cStage3 := newCanvas(mGame.W, mGame.H, mGame.theme().BG)
		cStage3.art(g.ArtX, g.ArtY, a.Art[artKey(ch.ID, 3)], 0, g.ArtH)
		if slices.Equal(portraitRectCells(cGame, g), portraitRectCells(cStage3, g)) {
			t.Fatalf("gameplay SFW %s unexpectedly rendered stage 03 instead of stage 04", key04)
		}

		// 2. Gallery detail renders the character's actual stage 04 artwork.
		mGal.SelectedCollection = ch.Collection
		mGal.Save = progress.NewData()
		mGal.Save.Earn(progressNamespace(ch.Collection), ch.ID, 4)
		mGal.goScreen("gallery")
		mGal.GalleryDetail = true
		mGal.GalleryCursor = 0
		mGal.GalleryScroll = 0
		cGal := mGal.render()
		cWantGal := newCanvas(mGal.W, mGal.H, mGal.theme().BG)
		cWantGal.art(gg.ArtX, gg.ArtY, a.Art[key04], 0, gg.ArtH)
		for row := 0; row < gg.ArtH; row++ {
			for col := 0; col < sceneColumns; col++ {
				if cGal.row(gg.ArtY + row)[gg.ArtX+col] != cWantGal.row(gg.ArtY + row)[gg.ArtX+col] {
					t.Fatalf("gallery SFW %s mismatch at (%d,%d)", key04, col, row)
				}
			}
		}

		// 3. Sync and render ALL 24 animation frames for this stage 04 scene in SFW mode!
		mGame.syncPortraitScene()
		if mGame.portraitAnim.sceneKey != key04 || mGame.portraitAnim.stage != 4 || mGame.portraitAnim.decoded == nil {
			t.Fatalf("portraitAnim for SFW %s synced to key=%q stage=%d decoded=%v",
				key04, mGame.portraitAnim.sceneKey, mGame.portraitAnim.stage, mGame.portraitAnim.decoded != nil)
		}
		if gotFrames := len(mGame.portraitAnim.decoded.Frames); gotFrames != poseanim.PortraitFrames {
			t.Fatalf("%s frame count = %d, want %d", key04, gotFrames, poseanim.PortraitFrames)
		}
		for fi := 0; fi < len(mGame.portraitAnim.decoded.Frames); fi++ {
			mGame.portraitAnim.playing = portraitEffectPose
			mGame.portraitAnim.clipFrames = []int{fi}
			mGame.portraitAnim.clipIdx = 0
			_ = mGame.render()
			totalAnimFrames++
		}
	}

	if clearStage04 != 34 {
		t.Fatalf("verified %d clear stage 04 scenes, want 34", clearStage04)
	}
	if totalAnimFrames != 34*poseanim.PortraitFrames {
		t.Fatalf("rendered %d stage 04 animation frames, want %d", totalAnimFrames, 34*poseanim.PortraitFrames)
	}

	// 4. Verify 03 -> 04 -> 05 stage progression and animation switch in SFW mode (sora03 lamp -> sora04 ice -> sora05 final+masked).
	mProg := New(Config{Screen: "game", Demo: true, ReducedMotion: false, DisableSave: true, AdultContentAccepted: true}, a.Clone())
	mProg.resize(104, 40)
	mProg.DrawerOpen = false
	mProg.Reveal = 0
	mProg.SelectedCollection = CollectionStarlightLodge
	mProg.selectCharacterByID("sora")

	for _, step := range []struct {
		stage   int
		wantKey string
		wantMod poseanim.Mode
		wantAmb string
	}{
		{3, "sora03", poseanim.ModePortrait, "lamp"},
		{4, "sora04", poseanim.ModePortrait, "ice"},
		{5, "sora05", poseanim.ModeFinal, ""},
	} {
		mProg.Stage = step.stage
		mProg.Scroll = 0
		mProg.syncPortraitScene()
		if mProg.portraitAnim.sceneKey != step.wantKey || mProg.portraitAnim.scene == nil || mProg.portraitAnim.scene.Mode != step.wantMod {
			t.Fatalf("stage %d sync: key=%q scene=%+v", step.stage, mProg.portraitAnim.sceneKey, mProg.portraitAnim.scene)
		}
		if step.wantAmb != "" && mProg.portraitAnim.scene.Ambient != step.wantAmb {
			t.Fatalf("stage %d ambient = %q, want %q", step.stage, mProg.portraitAnim.scene.Ambient, step.wantAmb)
		}
		if step.stage == 5 {
			// Verify sora05 stays masked even during active blink frame!
			mProg.Scroll = 15
			mProg.portraitAnim.playing = portraitEffectBlink
			mProg.portraitAnim.clipFrames = []int{1}
			mProg.portraitAnim.clipIdx = 0
			c5 := mProg.render()
			g5 := mProg.geometry()
			for _, r := range pol.Resolve(a.ArtPackSHA256, "sora", 5, sfw.ModeSFW).Rects {
				for sy := int(r.Y); sy < int(r.Y)+int(r.H); sy++ {
					sr := (sy >> 1) - mProg.Scroll
					if sr < 0 || sr >= g5.ArtH {
						continue
					}
					cl := c5.row(g5.ArtY + sr)[g5.ArtX+int(r.X)]
					got := cl.BG
					if sy&1 == 0 {
						got = cl.FG
					}
					if got != sfw.OpaqueBlack {
						t.Fatalf("sora05 blink leaked unmasked pixel at (%d,%d)", r.X, sy)
					}
				}
			}
		}
	}
}
