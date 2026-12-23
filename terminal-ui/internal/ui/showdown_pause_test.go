package ui

import (
	"testing"

	"midnight-royale/internal/game"
)

// showdownModel starts a real (non-demo) match so a settled hand result can be
// forced and the reveal state machine exercised without real audio or timers.
func showdownModel(t *testing.T) *Model {
	t.Helper()
	m := fixture()
	m.Config.DeterministicSeed = 21
	m.Config.DisableSave = true
	m.Config.Demo = false
	m.Config.ReducedMotion = true
	m.Stage = 1
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestShowdownEntersPendingReveal(t *testing.T) {
	m := showdownModel(t)
	m.Game.ForceBustForFixture(game.Opponent) // genuine (non-fold) showdown
	m.syncEnginePresentation()

	if !m.opponentRevealPending {
		t.Fatal("genuine showdown did not enter the pending-reveal state")
	}
	if m.Showdown != nil {
		t.Fatal("opponent revealed before the pause elapsed")
	}
	// The result must not be shown prematurely.
	if _, _, ok := m.settledOutcome(m.theme()); ok {
		t.Fatal("result banner shown while the reveal is pending")
	}
	want := "Showdown… " + m.character().Name + " reveals her hand."
	if got := m.phaseText(); got != want {
		t.Fatalf("phase text = %q, want %q", got, want)
	}
}

func TestRevealAfterTimerCompletion(t *testing.T) {
	m := showdownModel(t)
	m.Game.ForceBustForFixture(game.Opponent)
	m.syncEnginePresentation()
	token := m.opponentRevealToken

	m.Update(opponentRevealMsg{Token: token})
	if m.opponentRevealPending {
		t.Fatal("still pending after the reveal timer")
	}
	if m.Showdown == nil {
		t.Fatal("reveal timer did not open the showdown")
	}
	// A duplicate completion must not settle twice.
	before := m.Showdown
	m.Update(opponentRevealMsg{Token: token})
	if m.Showdown != before {
		t.Fatal("duplicate reveal timer mutated the showdown")
	}
}

func TestPlayerFoldHasNoRevealDelay(t *testing.T) {
	m := showdownModel(t)
	m.Game.ForceFoldForFixture(game.Human)
	m.syncEnginePresentation()
	if m.opponentRevealPending {
		t.Fatal("player fold scheduled a reveal delay")
	}
	if m.Showdown != nil {
		t.Fatal("player fold opened a showdown")
	}
}

func TestOpponentFoldHasNoRevealDelay(t *testing.T) {
	m := showdownModel(t)
	m.Game.ForceFoldForFixture(game.Opponent)
	m.syncEnginePresentation()
	if m.opponentRevealPending {
		t.Fatal("opponent fold scheduled a reveal delay")
	}
	if m.Showdown != nil {
		t.Fatal("opponent fold opened a showdown")
	}
}

func TestResizeDuringPendingDoesNotRevealOrDuplicate(t *testing.T) {
	m := showdownModel(t)
	m.Game.ForceBustForFixture(game.Opponent)
	m.syncEnginePresentation()
	for i := 0; i < 5; i++ {
		m.resize(104, 40)
		_ = m.render()
	}
	if !m.opponentRevealPending {
		t.Fatal("resize cleared the pending reveal")
	}
	if m.Showdown != nil {
		t.Fatal("resize revealed the opponent")
	}
}

func TestStaleRevealTokenIgnored(t *testing.T) {
	m := showdownModel(t)
	m.Game.ForceBustForFixture(game.Opponent)
	m.syncEnginePresentation()
	stale := m.opponentRevealToken

	// The hand advances (a new match starts), clearing the pending state.
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.Update(opponentRevealMsg{Token: stale})
	if m.Showdown != nil {
		t.Fatal("stale reveal timer opened a showdown in a newer hand")
	}
}

func TestPendingRevealSchedulesSingleTimer(t *testing.T) {
	m := showdownModel(t)
	m.Game.ForceBustForFixture(game.Opponent)
	m.syncEnginePresentation()
	// commands() runs every update; the scheduled flag must prevent stacking.
	m.commands()
	if !m.opponentRevealScheduled {
		t.Fatal("reveal timer was not scheduled")
	}
	m.commands()
	if !m.opponentRevealScheduled {
		t.Fatal("scheduled flag dropped between updates")
	}
}

func TestHelpDuringPendingRevealDoesNotStick(t *testing.T) {
	m := showdownModel(t)
	m.Game.ForceBustForFixture(game.Opponent)
	m.syncEnginePresentation()
	token := m.opponentRevealToken

	// Help opens before the reveal timer fires.
	m.openModal("help")
	m.Update(opponentRevealMsg{Token: token})
	if m.Showdown != nil {
		t.Fatal("reveal completed while help was open")
	}
	if m.opponentRevealScheduled {
		t.Fatal("scheduled flag stayed set while the reveal was blocked")
	}
	if !m.opponentRevealPending {
		t.Fatal("pending reveal was cleared while blocked")
	}

	// Help closes; the next timer fires and completes the reveal.
	m.Modal = ""
	m.Update(opponentRevealMsg{Token: token})
	if m.Showdown == nil {
		t.Fatal("reveal did not complete after help closed")
	}
	if m.opponentRevealPending {
		t.Fatal("still pending after the reveal")
	}
}
