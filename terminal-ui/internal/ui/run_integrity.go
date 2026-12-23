package ui

import (
	"crypto/rand"
	"encoding/hex"
	"time"

	"midnight-royale/internal/game"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/run"
)

// SettledMilestoneKind classifies an authoritative real-play milestone emitted
// at the first settled HandResult before the player acknowledges Continue.
type SettledMilestoneKind uint8

const (
	MilestoneAdvance SettledMilestoneKind = iota + 1
	MilestoneVictory
)

// SettledMilestone captures one proven real-game milestone bound to a single
// character run. Online persistence consumes this event at settlement time so
// disconnecting before Continue never loses a genuine advance or victory.
type SettledMilestone struct {
	Kind         SettledMilestoneKind
	RunID        string
	CollectionID string
	CharacterID  string
	ScoreVersion int
	Image        int
	LostHands    int
	LostStages   int
	Score        int
	CompletedAt  time.Time
}

// runAttempt binds one genuine character run to its starting identity, scoring
// rules, and expected stage progression.
type runAttempt struct {
	id            string
	collectionID  CollectionID
	characterID   string
	scoreVersion  int
	expectedStage int
	active        bool
	completed     bool
	tainted       bool
	seeded        bool
}

type settledHandKey struct {
	runID    string
	matchGen uint64
	token    uint64
}

func newRunID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failure should never happen on supported platforms; panic
		// rather than fabricating a predictable or colliding run ID.
		panic("ui: generate run id: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// devEnabled reports whether developer inspector and fixture shortcuts are
// permitted. Hosted sessions always disable developer actions even if Dev were
// accidentally configured.
func (m *Model) devEnabled() bool {
	return m.Config.Dev && !m.Config.Hosted
}

// taintRun permanently marks the active run ineligible for durable progress and
// online milestones after any developer fixture or synthetic action.
func (m *Model) taintRun() {
	m.progressEligible = false
	m.run.tainted = true
	m.run.active = false
}

func (m *Model) clearRunBinding() {
	m.run = runAttempt{}
	m.lastSettledHand = settledHandKey{}
	m.lastSettledHandValid = false
	m.clearSettledTransition()
}

func (m *Model) clearSettledTransition() {
	m.settledTransition = run.Transition{}
	m.settledTransitionKey = settledHandKey{}
	m.settledTransitionValid = false
	m.settledStageCharged = false
}

// bindNewRun initializes an authoritative run binding at the start of a real
// character attempt (image 1). Demo, developer, or non-level-1 starts cannot
// produce an eligible online run binding.
func (m *Model) bindNewRun() {
	m.clearRunBinding()
	ch := m.character()
	if m.Config.Demo || m.Config.Dev || m.Stage != run.MinLevel || ch.ID == "" {
		return
	}
	m.run = runAttempt{
		id:            newRunID(),
		collectionID:  ch.Collection,
		characterID:   ch.ID,
		scoreVersion:  progress.RoyalScoreVersion,
		expectedStage: run.MinLevel,
		active:        true,
		seeded:        m.Config.DeterministicSeed != 0,
	}
}

func (m *Model) currentHandKey() settledHandKey {
	var tok uint64
	if m.Game != nil {
		tok = m.Game.Token()
	}
	return settledHandKey{
		runID:    m.run.id,
		matchGen: m.matchGen,
		token:    tok,
	}
}

// isOnlineMilestoneEligible verifies every server-authoritative prerequisite
// before emitting an online advance or victory milestone:
//   - real non-demo, non-dev play
//   - production randomness (unless explicit test flag permits seeded play)
//   - genuine settled engine outcome (showdown or fold; never fixture)
//   - active, untainted, uncompleted run binding matching current character,
//     collection, scoring version, and expected stage.
func (m *Model) isOnlineMilestoneEligible(result game.HandResultState) bool {
	if m.Config.Demo || m.Config.Dev || !m.progressEligible {
		return false
	}
	if (m.run.seeded || m.Config.DeterministicSeed != 0) && !m.Config.AllowSeededProfileForTest {
		return false
	}
	if !m.run.active || m.run.tainted || m.run.completed || m.run.id == "" {
		return false
	}
	if m.run.scoreVersion != progress.RoyalScoreVersion {
		return false
	}
	if !result.Settled || !result.MatchOver {
		return false
	}
	if result.Reason != "showdown" && result.Reason != "fold" {
		return false
	}
	ch := m.character()
	if ch.ID == "" || ch.ID != m.run.characterID || ch.Collection != m.run.collectionID {
		return false
	}
	if m.Stage != m.run.expectedStage || m.Stage < run.MinLevel || m.Stage > run.MaxLevel {
		return false
	}
	return true
}

// settleHandResult processes the first authoritative HandResult for the current
// hand exactly once per (runID, matchGen, game token). Lost-hand accounting,
// level-loss stage deductions, and online advance/victory milestone persistence
// all happen here before the player sees or acknowledges Continue.
func (m *Model) settleHandResult(result game.HandResultState) {
	key := m.currentHandKey()
	if m.lastSettledHandValid && m.lastSettledHand == key {
		return
	}
	m.lastSettledHand = key
	m.lastSettledHandValid = true

	// Count a lost hand exactly once per settled hand: a fold by the player or
	// a showdown loss. Ties cost nothing.
	if !result.Tie && result.Winner == game.Opponent {
		m.countLostHand()
	}

	if !result.MatchOver {
		return
	}

	playerBusted := m.Game.Stacks()[game.Human] == 0
	tr := run.ResolveBust(m.Stage, playerBusted)
	m.settledTransition = tr
	m.settledTransitionKey = key
	m.settledTransitionValid = true
	m.settledStageCharged = false

	switch tr.Kind {
	case run.Retreat, run.Retry:
		m.countLostStage()
		m.settledStageCharged = true
	case run.Advance:
		if m.isOnlineMilestoneEligible(result) && tr.NextLevel >= progress.FirstEarnedArtworkImage && tr.NextLevel < progress.FinalArtworkImage {
			m.emitSettledMilestone(SettledMilestone{
				Kind:         MilestoneAdvance,
				RunID:        m.run.id,
				CollectionID: progressNamespace(m.run.collectionID),
				CharacterID:  m.run.characterID,
				ScoreVersion: m.run.scoreVersion,
				Image:        tr.NextLevel,
				CompletedAt:  m.now().UTC(),
			})
		}
	case run.Victory:
		if m.isOnlineMilestoneEligible(result) {
			m.run.completed = true
			m.emitSettledMilestone(SettledMilestone{
				Kind:         MilestoneVictory,
				RunID:        m.run.id,
				CollectionID: progressNamespace(m.run.collectionID),
				CharacterID:  m.run.characterID,
				ScoreVersion: m.run.scoreVersion,
				Image:        progress.FinalArtworkImage,
				LostHands:    m.runLostHands,
				LostStages:   m.runLostStages,
				Score:        run.RoyalScore(m.runLostHands, m.runLostStages),
				CompletedAt:  m.now().UTC(),
			})
		}
	}
}

func (m *Model) emitSettledMilestone(ms SettledMilestone) {
	if m.Profile != nil {
		m.persistOnlineMilestone(ms)
	}
	if m.milestoneHook != nil {
		m.milestoneHook(ms)
	}
}
