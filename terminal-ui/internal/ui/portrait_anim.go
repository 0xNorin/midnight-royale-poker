package ui

import (
	cryptorand "crypto/rand"
	"encoding/binary"
	"math/rand/v2"
	"time"

	tea "charm.land/bubbletea/v2"

	"midnight-royale/internal/poseanim"
	"midnight-royale/internal/sfw"
	"midnight-royale/internal/sfx"
)

const (
	giggleChance   = 0.55
	giggleCooldown = 20 * time.Second
)

type portraitEffectKind uint8

const (
	portraitEffectNone portraitEffectKind = iota
	portraitEffectPose
	portraitEffectLight
	portraitEffectBlink
)

type portraitRNG interface {
	IntN(n int) int
	Float64() float64
}

type portraitAnimMsg struct {
	Gen      uint64
	SceneKey string
}

type portraitAnimState struct {
	sceneKey   string
	collection CollectionID
	stage      int
	scene      *poseanim.Scene
	decoded    *poseanim.DecodedScene
	loadFailed bool

	pose     int // 0=A (original), 1=B (frame 5), 2=C (frame 11)
	lastKind portraitEffectKind
	streak   int

	playing     portraitEffectKind
	clipStart   time.Time
	clipFrames  []int
	clipStep    time.Duration
	clipIdx     int
	clipPoseIdx int

	gen          uint64
	timerPending bool
	waitingClip  bool

	giggleSceneKey     string
	giggleMatchGen     uint64
	giggleVisitGen     uint64
	giggleLastVisitGen uint64
	giggleConsumed     bool
	lastGiggleAt       time.Time
	lastGiggleIndex    int
	giggleInited       bool

	rng      portraitRNG
	tickFunc func(time.Duration, tea.Msg) tea.Cmd
}

func newIndependentPortraitRNG() portraitRNG {
	var seed [16]byte
	_, _ = cryptorand.Read(seed[:])
	s1 := binary.LittleEndian.Uint64(seed[:8])
	s2 := binary.LittleEndian.Uint64(seed[8:])
	if s1 == 0 && s2 == 0 {
		s1 = uint64(time.Now().UnixNano()) | 1
		s2 = 0x9e3779b97f4a7c15
	}
	return rand.New(rand.NewPCG(s1, s2))
}

func (m *Model) portraitRNG() portraitRNG {
	if m.portraitAnim.rng == nil {
		m.portraitAnim.rng = newIndependentPortraitRNG()
	}
	return m.portraitAnim.rng
}

func (m *Model) setPortraitRNG(r portraitRNG) {
	m.portraitAnim.rng = r
}

func (m *Model) initGiggleIndex() {
	if !m.portraitAnim.giggleInited {
		m.portraitAnim.giggleInited = true
		m.portraitAnim.lastGiggleIndex = -1
	}
}

// stopPortraitAnim halts any pending timer and invalidates in-flight ticks on
// session close.
func (m *Model) stopPortraitAnim() {
	p := &m.portraitAnim
	p.gen++
	p.timerPending = false
	p.waitingClip = false
	p.playing = portraitEffectNone
	p.clipFrames = nil
	p.clipIdx = 0
}

// suspendPortraitAnim cancels any running clip and pending timer while keeping
// the held resting pose and per-picture giggle eligibility intact. Resuming
// schedules a fresh delay without replaying missed effects.
func (m *Model) suspendPortraitAnim() {
	p := &m.portraitAnim
	if p.timerPending || p.playing != portraitEffectNone {
		p.gen++
		p.timerPending = false
		p.waitingClip = false
		p.playing = portraitEffectNone
		p.clipFrames = nil
		p.clipIdx = 0
	}
}

// resetPortraitToStatic returns the portrait immediately to its untouched
// original still (used by Reduced Motion).
func (m *Model) resetPortraitToStatic() {
	p := &m.portraitAnim
	p.gen++
	p.timerPending = false
	p.waitingClip = false
	p.playing = portraitEffectNone
	p.clipFrames = nil
	p.clipIdx = 0
	p.pose = 0
	p.lastKind = portraitEffectNone
	p.streak = 0
}

// resetPortraitAnim clears scene-scoped animation state when leaving or
// re-entering gameplay. Session-wide giggle cooldown and last clip are kept.
func (m *Model) resetPortraitAnim() {
	m.resetPortraitToStatic()
	p := &m.portraitAnim
	p.sceneKey = ""
	p.collection = ""
	p.stage = 0
	p.scene = nil
	p.decoded = nil
	p.loadFailed = false
}

func (m *Model) portraitAnimModalAllowed() bool {
	if m.Modal == "" {
		return true
	}
	// Stage 05 victory portrait may still have visible eyes above/outside the
	// victory dialog; exact cell occlusion checks prevent invisible redraws.
	return m.Modal == "victory" && m.Phase == "victory" && m.Stage == 5
}

func (m *Model) portraitAnimEligible() bool {
	return m.Screen == "game" &&
		!m.Config.ReducedMotion &&
		m.fitsMinimum() &&
		!m.unfocused &&
		m.portraitAnimModalAllowed() &&
		m.Assets != nil &&
		m.Assets.Poses != nil
}

// syncPortraitScene aligns session-local animation state with the currently
// active gameplay scene (character, collection, stage). Normal bets, deals,
// card selections and redraws leave the scene key and resting timer unchanged.
func (m *Model) syncPortraitScene() {
	if m.Screen != "game" {
		return
	}
	p := &m.portraitAnim
	m.initGiggleIndex()

	ch := m.character()
	logicalKey := artKey(ch.ID, m.Stage)
	col := ch.Collection

	if p.giggleSceneKey != logicalKey || p.giggleMatchGen != m.matchGen || p.giggleLastVisitGen != p.giggleVisitGen {
		p.giggleSceneKey = logicalKey
		p.giggleMatchGen = m.matchGen
		p.giggleLastVisitGen = p.giggleVisitGen
		p.giggleConsumed = false
	}

	sfwDec := m.sceneSFWDecision(ch.ID, m.Stage)
	if sfwDec.Kind == sfw.DecisionOpaqueCover {
		p.gen++
		p.timerPending = false
		p.waitingClip = false
		p.playing = portraitEffectNone
		p.clipFrames = nil
		p.clipIdx = 0
		p.sceneKey = ""
		p.stage = 0
		p.scene = nil
		p.decoded = nil
		p.loadFailed = true
		return
	}
	displayStage := sfwDec.DisplayStage
	key := artKey(ch.ID, displayStage)
	mode := poseanim.ModePortrait
	if displayStage == 5 {
		mode = poseanim.ModeFinal
	}

	if p.sceneKey == key && p.collection == col && p.stage == displayStage && (p.decoded != nil || p.loadFailed) {
		return
	}

	p.gen++
	p.timerPending = false
	p.waitingClip = false
	p.pose = 0
	p.lastKind = portraitEffectNone
	p.streak = 0
	p.playing = portraitEffectNone
	p.clipFrames = nil
	p.clipIdx = 0
	p.sceneKey = key
	p.collection = col
	p.stage = displayStage
	p.scene = nil
	p.decoded = nil
	p.loadFailed = false

	if m.Assets == nil || m.Assets.Poses == nil || m.Assets.Art == nil {
		p.loadFailed = true
		return
	}
	sc := m.Assets.Poses.Scene(key, string(col), mode)
	if sc == nil {
		p.loadFailed = true
		return
	}
	dec, err := sc.Decode(m.Assets.Art[key])
	if err != nil {
		p.loadFailed = true
		return
	}
	p.scene = sc
	p.decoded = dec
}

// portraitCellsVisible reports whether at least one affected terminal cell is
// inside the portrait viewport and unobstructed by the card drawer, victory
// plaque, or victory modal.
func (m *Model) portraitCellsVisible(cells []poseanim.CellCoord) bool {
	if len(cells) == 0 {
		return false
	}
	g := m.geometry()
	if g.ArtH <= 0 {
		return false
	}
	drawerShown := m.Phase != "victory" && m.Phase != "match" && m.Reveal > 0
	drawerTop := m.H - 1 - min(m.Reveal, g.DrawerH)

	plaqueShown := m.Phase == "victory"
	var px, py, pw, ph int
	if plaqueShown {
		px, py, pw, ph = m.victoryPlaqueRect()
	}

	vModalShown := m.Modal == "victory"
	var vx, vy, vw, vh int
	if vModalShown {
		vx, vy, vw, vh = m.victoryModalRect()
	}

	for _, cc := range cells {
		screenRow := int(cc.Y) - m.Scroll
		if screenRow < 0 || screenRow >= g.ArtH {
			continue
		}
		sy := g.ArtY + screenRow
		sx := g.ArtX + int(cc.X)
		if sx < 0 || sx >= m.W || sy < 0 || sy >= m.H {
			continue
		}
		if drawerShown && sy >= drawerTop && sy < m.H-1 && sx >= 1 && sx < m.W-1 {
			continue
		}
		if plaqueShown && sx >= px && sx < px+pw && sy >= py && sy < py+ph {
			continue
		}
		if vModalShown && sx >= vx && sx < vx+vw && sy >= vy && sy < vy+vh {
			continue
		}
		return true
	}
	return false
}

func (m *Model) portraitEffectVisible(dec *poseanim.DecodedScene, kind portraitEffectKind) bool {
	if dec == nil {
		return false
	}
	switch kind {
	case portraitEffectPose:
		return m.portraitCellsVisible(dec.PoseCells)
	case portraitEffectLight:
		return m.portraitCellsVisible(dec.LightCells)
	case portraitEffectBlink:
		return m.portraitCellsVisible(dec.BlinkCells)
	default:
		return false
	}
}

func (m *Model) portraitSceneAnyVisible(dec *poseanim.DecodedScene, mode poseanim.Mode) bool {
	if dec == nil {
		return false
	}
	if mode == poseanim.ModeFinal {
		return m.portraitCellsVisible(dec.BlinkCells)
	}
	return m.portraitCellsVisible(dec.PoseCells) || m.portraitCellsVisible(dec.LightCells)
}

func (m *Model) samplePortraitRestDelay(sinceStart time.Duration) time.Duration {
	p := &m.portraitAnim
	rng := m.portraitRNG()
	if p.scene == nil {
		return 3000 * time.Millisecond
	}
	if p.scene.Mode == poseanim.ModeFinal {
		ff := p.scene.Format.Final
		span := max(1, ff.StartIntervalMaxMs-ff.StartIntervalMinMs+1)
		interval := time.Duration(ff.StartIntervalMinMs+rng.IntN(span)) * time.Millisecond
		// Preserve exact start-to-start cadence during normal blinks, while
		// refusing to skip the resting state if a long stall exceeded interval.
		if sinceStart > 0 && sinceStart < interval {
			return interval - sinceStart
		}
		return interval
	}
	pf := p.scene.Format.Portrait
	span := max(1, pf.PauseMaxMs-pf.PauseMinMs+1)
	return time.Duration(pf.PauseMinMs+rng.IntN(span)) * time.Millisecond
}

func (m *Model) schedulePortraitTick(delay time.Duration, waitingClip bool) tea.Cmd {
	p := &m.portraitAnim
	p.gen++
	p.timerPending = true
	p.waitingClip = waitingClip
	msg := portraitAnimMsg{Gen: p.gen, SceneKey: p.sceneKey}
	if p.tickFunc != nil {
		return p.tickFunc(delay, msg)
	}
	return tea.Tick(delay, func(time.Time) tea.Msg {
		return msg
	})
}

// portraitAnimCommand ensures at most one one-shot portrait animation timer is
// active when eligible, and suspends or resets cleanly otherwise.
func (m *Model) portraitAnimCommand() tea.Cmd {
	if m.Config.ReducedMotion {
		m.resetPortraitToStatic()
		return nil
	}
	if m.Screen != "game" {
		if m.Screen == "settings" {
			m.suspendPortraitAnim()
		} else {
			m.resetPortraitAnim()
		}
		return nil
	}
	m.syncPortraitScene()
	p := &m.portraitAnim
	if p.decoded == nil || p.scene == nil {
		return nil
	}
	if !m.portraitAnimEligible() {
		m.suspendPortraitAnim()
		return nil
	}
	if !m.portraitSceneAnyVisible(p.decoded, p.scene.Mode) {
		m.suspendPortraitAnim()
		return nil
	}
	if p.playing != portraitEffectNone && !m.portraitEffectVisible(p.decoded, p.playing) {
		m.suspendPortraitAnim()
	}
	if p.timerPending {
		return nil
	}
	return m.schedulePortraitTick(m.samplePortraitRestDelay(0), false)
}

func (m *Model) majorCuePlaying(now time.Time) bool {
	return m.victorySoundOn ||
		m.dealReveal ||
		m.revealPending ||
		m.opponentRevealPending ||
		now.Before(m.majorCueUntil) ||
		now.Before(m.cardShuffleUntil) ||
		now.Before(m.introFadeUntil)
}

func (m *Model) recordMajorCueSFX(name string) {
	if !m.SoundEffects && m.sfxListener == nil {
		return
	}
	now := m.now()
	switch name {
	case sfx.NewGameStart, sfx.TurnWin, sfx.Lost:
		if until := now.Add(2 * time.Second); until.After(m.majorCueUntil) {
			m.majorCueUntil = until
		}
	case sfx.CardShuffle:
		m.cardShuffleUntil = now.Add(3100 * time.Millisecond)
	case sfx.Win:
		if until := now.Add(17500 * time.Millisecond); until.After(m.majorCueUntil) {
			m.majorCueUntil = until
		}
	}
}

// maybePlayPortraitGiggle runs the optional giggle draw on a picture's calm
// A -> B pose transitions (stages 01-04 only). Uses per-scene Studio tuning
// (default 55% chance, 20s cooldown) and does not burn eligibility when
// temporarily blocked by an active major SFX cue (deal/shuffle/win).
func (m *Model) maybePlayPortraitGiggle(now time.Time) {
	p := &m.portraitAnim
	m.initGiggleIndex()
	if p.giggleConsumed {
		return
	}

	if m.Screen != "game" || m.Modal != "" || m.unfocused || m.Config.ReducedMotion || !m.fitsMinimum() {
		return
	}
	if m.Stage < 1 || m.Stage > 4 || len(sfx.Giggles) == 0 {
		return
	}
	if !m.SoundEffects && m.sfxListener == nil {
		return
	}
	if m.majorCuePlaying(now) {
		// Don't burn giggle eligibility while card-shuffle / turn-win is speaking!
		return
	}

	chance, cooldown := m.sceneGiggleConfig()
	p.giggleConsumed = true
	if !p.lastGiggleAt.IsZero() && now.Sub(p.lastGiggleAt) < cooldown {
		return
	}

	rng := m.portraitRNG()
	if rng.Float64() >= chance {
		return
	}

	var idx int
	if p.lastGiggleIndex < 0 || p.lastGiggleIndex >= len(sfx.Giggles) || len(sfx.Giggles) == 1 {
		idx = rng.IntN(len(sfx.Giggles))
	} else {
		idx = rng.IntN(len(sfx.Giggles) - 1)
		if idx >= p.lastGiggleIndex {
			idx++
		}
	}
	p.lastGiggleIndex = idx
	p.lastGiggleAt = now
	m.sfx(sfx.Giggles[idx])
}

func (m *Model) startPortraitClip(kind portraitEffectKind, now time.Time) tea.Cmd {
	p := &m.portraitAnim
	p.playing = kind
	p.clipStart = now
	p.clipIdx = 0

	switch kind {
	case portraitEffectPose:
		pf := p.scene.Format.Portrait
		p.clipPoseIdx = p.pose
		p.clipFrames = pf.Poses[p.pose][:]
		p.clipStep = time.Duration(pf.PoseStepMs) * time.Millisecond
		if p.pose == pf.OptionalGiggleOnTransition {
			m.maybePlayPortraitGiggle(now)
		}
	case portraitEffectLight:
		pf := p.scene.Format.Portrait
		p.clipFrames = pf.Light[:]
		p.clipStep = time.Duration(pf.LightStepMs) * time.Millisecond
	case portraitEffectBlink:
		ff := p.scene.Format.Final
		p.clipFrames = ff.Blink[:]
		p.clipStep = time.Duration(ff.BlinkStepMs) * time.Millisecond
	default:
		p.playing = portraitEffectNone
		return nil
	}
	return m.schedulePortraitTick(p.clipStep, true)
}

func (m *Model) choosePortraitEffect() portraitEffectKind {
	p := &m.portraitAnim
	pf := p.scene.Format.Portrait
	kind := portraitEffectPose
	if m.portraitRNG().Float64() < pf.LightProbability {
		kind = portraitEffectLight
	}
	if p.streak >= pf.MaxConsecutive {
		if p.lastKind == portraitEffectLight {
			kind = portraitEffectPose
		} else {
			kind = portraitEffectLight
		}
	}
	if p.lastKind == kind {
		p.streak++
	} else {
		p.streak = 1
		p.lastKind = kind
	}
	return kind
}

// advancePortraitAnim handles one-shot portrait animation timer messages.
// Stale tokens from earlier scenes or suspended states are ignored.
func (m *Model) advancePortraitAnim(msg portraitAnimMsg) (tea.Cmd, bool) {
	p := &m.portraitAnim
	if msg.Gen != p.gen || msg.SceneKey != p.sceneKey || !p.timerPending {
		return nil, false
	}
	p.timerPending = false

	if m.Config.ReducedMotion {
		m.resetPortraitToStatic()
		return nil, false
	}
	m.syncPortraitScene()
	if msg.SceneKey != p.sceneKey || p.decoded == nil || p.scene == nil || !m.portraitAnimEligible() {
		m.suspendPortraitAnim()
		return nil, false
	}
	if !m.portraitSceneAnyVisible(p.decoded, p.scene.Mode) {
		m.suspendPortraitAnim()
		return nil, false
	}

	now := m.now()

	if !p.waitingClip {
		if p.scene.Mode == poseanim.ModeFinal {
			if !m.portraitCellsVisible(p.decoded.BlinkCells) {
				m.suspendPortraitAnim()
				return nil, false
			}
			return m.startPortraitClip(portraitEffectBlink, now), true
		}
		kind := m.choosePortraitEffect()
		if !m.portraitEffectVisible(p.decoded, kind) {
			return m.schedulePortraitTick(m.samplePortraitRestDelay(0), false), false
		}
		return m.startPortraitClip(kind, now), true
	}

	if p.playing == portraitEffectNone || len(p.clipFrames) == 0 || p.clipStep <= 0 {
		return m.schedulePortraitTick(m.samplePortraitRestDelay(0), false), false
	}
	if !m.portraitEffectVisible(p.decoded, p.playing) {
		p.playing = portraitEffectNone
		p.clipFrames = nil
		p.clipIdx = 0
		return m.schedulePortraitTick(m.samplePortraitRestDelay(0), false), false
	}

	elapsed := max(0, now.Sub(p.clipStart))
	idx := min(len(p.clipFrames)-1, int(elapsed/p.clipStep))
	p.clipIdx = idx

	if idx >= len(p.clipFrames)-1 {
		finished := p.playing
		if finished == portraitEffectPose {
			p.pose = (p.pose + 1) % 3
		}
		p.playing = portraitEffectNone
		p.clipFrames = nil
		p.clipIdx = 0
		if finished == portraitEffectBlink {
			return m.schedulePortraitTick(m.samplePortraitRestDelay(elapsed), false), true
		}
		return m.schedulePortraitTick(m.samplePortraitRestDelay(0), false), true
	}

	nextOffset := time.Duration(idx+1) * p.clipStep
	wait := nextOffset - elapsed
	if wait < time.Millisecond {
		wait = time.Millisecond
	}
	return m.schedulePortraitTick(wait, true), true
}

func (p *portraitAnimState) heldPosePatch() poseanim.Patch {
	if p.decoded == nil || p.scene == nil || p.scene.Mode != poseanim.ModePortrait {
		return poseanim.Patch{}
	}
	pf := p.scene.Format.Portrait
	switch p.pose {
	case 1:
		return p.decoded.Frame(pf.Poses[0][len(pf.Poses[0])-1])
	case 2:
		return p.decoded.Frame(pf.Poses[1][len(pf.Poses[1])-1])
	default:
		return poseanim.Patch{}
	}
}

func (m *Model) activePortraitPatches() (held, overlay poseanim.Patch) {
	if m.Config.ReducedMotion || m.Screen != "game" {
		return poseanim.Patch{}, poseanim.Patch{}
	}
	p := &m.portraitAnim
	if p.decoded == nil || p.scene == nil {
		return poseanim.Patch{}, poseanim.Patch{}
	}
	ch := m.character()
	dec := m.sceneSFWDecision(ch.ID, m.Stage)
	if dec.Kind == sfw.DecisionOpaqueCover {
		return poseanim.Patch{}, poseanim.Patch{}
	}
	displayStage := dec.DisplayStage
	if p.sceneKey != artKey(ch.ID, displayStage) || p.collection != ch.Collection || p.stage != displayStage {
		return poseanim.Patch{}, poseanim.Patch{}
	}
	switch p.playing {
	case portraitEffectPose, portraitEffectBlink:
		if p.clipIdx >= 0 && p.clipIdx < len(p.clipFrames) {
			return poseanim.Patch{}, p.decoded.Frame(p.clipFrames[p.clipIdx])
		}
		return p.heldPosePatch(), poseanim.Patch{}
	case portraitEffectLight:
		held = p.heldPosePatch()
		if p.clipIdx >= 0 && p.clipIdx < len(p.clipFrames) {
			overlay = p.decoded.Frame(p.clipFrames[p.clipIdx])
		}
		return held, overlay
	default:
		return p.heldPosePatch(), poseanim.Patch{}
	}
}

func applyPortraitPatch(c *Canvas, g Geometry, scroll int, patch poseanim.Patch) {
	for _, s := range patch.Samples {
		cellY := int(s.Y) >> 1
		screenRow := cellY - scroll
		if screenRow < 0 || screenRow >= g.ArtH {
			continue
		}
		yy := g.ArtY + screenRow
		xx := g.ArtX + int(s.X)
		if yy < 0 || yy >= c.H || xx < 0 || xx >= c.W {
			continue
		}
		cl := &c.row(yy)[xx]
		if s.Y&1 == 0 {
			cl.FG = s.Color
		} else {
			cl.BG = s.Color
		}
	}
}

func (m *Model) applyActivePortraitPatches(c *Canvas, g Geometry, scroll int) {
	held, overlay := m.activePortraitPatches()
	if len(held.Samples) > 0 {
		applyPortraitPatch(c, g, scroll, held)
	}
	if len(overlay.Samples) > 0 {
		applyPortraitPatch(c, g, scroll, overlay)
	}
}
