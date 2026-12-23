package ui

import (
	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/sfx"
	"strings"
	"testing"
	"time"
)

func TestBetAdjustmentActivationTurnsSoftGreen(t *testing.T) {
	for _, input := range []string{"mouse", "keyboard", "shortcut"} {
		t.Run(input, func(t *testing.T) {
			m := bettingControlsFixture(t)
			switch input {
			case "mouse":
				m.hit("bet-plus")
			case "keyboard":
				m.Focus = "bet-plus"
				m.key("enter")
			case "shortcut":
				m.key("+")
			}
			h := guiHit(t, m, "bet-plus")
			c := m.render()
			cell := ansi.Cut(c.lines()[h.Y], h.X, h.X+h.W)
			if m.BetAmount != 100 {
				t.Fatal("adjustment delayed")
			}
			if !strings.Contains(cell, "48;2;148;201;170") {
				t.Fatalf("activation should use soft-green background: %q", cell)
			}
		})
	}
}

func TestBetFeedbackUsesOneWakeupAndLatestDeadlines(t *testing.T) {
	m := bettingControlsFixture(t)
	now := time.Unix(1000, 0)
	m.flashBetAdjustment(1, now)
	if !m.betFeedbackUntil[0].Equal(now.Add(120 * time.Millisecond)) {
		t.Fatal("wrong feedback duration")
	}
	if m.betFeedbackCommand(now) == nil {
		t.Fatal("no initial wakeup")
	}
	first := m.betFeedbackID
	for i := 1; i <= 100; i++ {
		at := now.Add(time.Duration(i) * time.Millisecond)
		m.flashBetAdjustment(1, at)
		if m.betFeedbackCommand(at) != nil || m.betFeedbackID != first {
			t.Fatal("rapid clicks accumulated timers")
		}
	}
	m.flashBetAdjustment(-1, now.Add(50*time.Millisecond))
	if m.betFeedbackTick(first, now.Add(120*time.Millisecond)) == nil {
		t.Fatal("newer activations lost")
	}
	second := m.betFeedbackID
	if m.betFeedbackTick(first, now.Add(130*time.Millisecond)) != nil || !m.betFeedbackPending {
		t.Fatal("stale callback changed current timer")
	}
	if m.betFeedbackTick(second, now.Add(170*time.Millisecond)) == nil || !m.betFeedbackUntil[1].IsZero() || m.betFeedbackUntil[0].IsZero() {
		t.Fatal("independent button expiry failed")
	}
	if m.betFeedbackTick(m.betFeedbackID, now.Add(220*time.Millisecond)) != nil || m.betFeedbackPending || m.betFeedbackUntil != [2]time.Time{} {
		t.Fatal("timer chain did not stop")
	}
	m.Focus = "bet-plus"
	theme := m.theme()
	if m.betAdjustmentBackground(0, "bet-plus", theme) != betFocusGold || m.betAdjustmentBackground(1, "bet-minus", theme) != theme.Accent {
		t.Fatal("gold/focus not restored")
	}
	c := newCanvas(20, 1, theme.Panel)
	m.betControls(c, 17, 0, theme)
	if strings.Contains(c.String(), ";4m") || strings.Contains(c.String(), ";4;") {
		t.Fatal("underline remains")
	}
}
func TestBetFeedbackClearsWhenLeavingAndPreservesSound(t *testing.T) {
	m := bettingControlsFixture(t)
	var sounds []string
	m.sfxHook = func(s string) { sounds = append(sounds, s) }
	m.key("+")
	m.hit("bet-minus")
	if m.BetAmount != 50 {
		t.Fatal("input blocked")
	}
	count := 0
	for _, s := range sounds {
		if s == sfx.ChipLay {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("immediate adjustment sounds=%v", sounds)
	}
	now := time.Now()
	m.betFeedbackCommand(now)
	id := m.betFeedbackID
	m.Screen = "select"
	if m.betFeedbackCommand(now) != nil || m.betFeedbackUntil != [2]time.Time{} {
		t.Fatal("feedback leaked to another screen")
	}
	if m.betFeedbackTick(id, now.Add(time.Second)) != nil || m.betFeedbackPending {
		t.Fatal("leftover timer kept running")
	}
}
