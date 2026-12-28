package ui

import (
	tea "charm.land/bubbletea/v2"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/game"
	"strings"
	"testing"
)

func bettingControlsFixture(t *testing.T) *Model {
	t.Helper()
	m := fixture()
	m.Config.Demo = false
	m.Config.DisableSave = true
	m.Config.DeterministicSeed = 44
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.skipDealReveal()
	m.Reveal = m.geometry().DrawerH
	return m
}
func TestAlignedBettingControls(t *testing.T) {
	for _, size := range [][2]int{{100, 35}, {104, 40}} {
		m := bettingControlsFixture(t)
		m.resize(size[0], size[1])
		plus, minus, check := guiHit(t, m, "bet-plus"), guiHit(t, m, "bet-minus"), guiHit(t, m, "action:1")
		help, drawerBtn := guiHit(t, m, "help"), guiHit(t, m, "drawer")
		if plus.Y != check.Y || minus.Y != check.Y || plus.X+plus.W+1 != minus.X || check.X+check.W+3 != plus.X {
			t.Fatalf("wrong row/order/gaps: %+v %+v %+v", plus, minus, check)
		}
		if plus.H != 2 || minus.H != 2 || check.H != 2 {
			t.Fatalf("expected 2-row Arcade Keycaps: plus=%+v minus=%+v check=%+v", plus, minus, check)
		}
		if check.Y+check.H >= help.Y || plus.Y+plus.H >= drawerBtn.Y {
			t.Fatalf("poker action buttons must leave a safety barrier above footer: check=%+v help=%+v drawer=%+v", check, help, drawerBtn)
		}
		text := ansi.Strip(m.render().String())
		if strings.Count(text, "Bet 50") != 1 || strings.Contains(text, "All-in") {
			t.Fatal("duplicate bet label or obsolete All-in")
		}
		before := m.Game.Token()
		// Click the lower row (Y+1) of the 2-row keycap to verify full 2-row hitbox.
		m.mouse(tea.Mouse{X: plus.X + 1, Y: plus.Y + 1, Button: tea.MouseLeft}, false)
		if m.BetAmount != 100 || m.Game.Token() != before {
			t.Fatal("plus click did not adjust only")
		}
		minus = guiHit(t, m, "bet-minus")
		m.mouse(tea.Mouse{X: minus.X + 1, Y: minus.Y + 1, Button: tea.MouseLeft}, false)
		if m.BetAmount != 50 || m.Game.Token() != before {
			t.Fatal("minus click did not adjust only")
		}
	}
}
func TestBettingRowKeyboardAndMaximum(t *testing.T) {
	m := bettingControlsFixture(t)
	token := m.Game.Token()
	m.Focus = "actions"
	m.Action = 0
	m.key("left")
	if m.Focus != "bet-minus" {
		t.Fatal("left from Check must focus minus")
	}
	m.key("left")
	if m.Focus != "bet-plus" {
		t.Fatal("left from minus must focus plus")
	}
	m.key("enter")
	if m.BetAmount != 100 || m.Game.Token() != token {
		t.Fatal("Enter on plus acted on the hand")
	}
	m.key("tab")
	if m.Focus != "bet-minus" {
		t.Fatal("Tab order")
	}
	m.key("enter")
	if m.BetAmount != 50 {
		t.Fatal("Enter on minus")
	}
	m.key("tab")
	if m.Focus != "actions" || m.Action != 0 {
		t.Fatal("Tab from minus must focus Check")
	}
	m.key("shift+tab")
	if m.Focus != "bet-minus" {
		t.Fatal("reverse Tab order")
	}
	minTo, maxTo, ok := m.betAmountRange()
	if !ok || maxTo%m.Game.BetStep() == 0 {
		t.Fatal("fixture lacks final partial increment")
	}
	for i := 0; i < maxTo/m.Game.BetStep()+2; i++ {
		m.key("+")
	}
	if m.BetAmount != maxTo || m.Game.Token() != token {
		t.Fatalf("plus did not clamp to legal max: %d want %d", m.BetAmount, maxTo)
	}
	for i := 0; i < maxTo/m.Game.BetStep()+2; i++ {
		m.key("-")
	}
	if m.BetAmount != minTo {
		t.Fatal("minus lower bound")
	}
	m.Focus = "actions"
	m.Action = 0
	m.key("enter")
	if m.Game.Actor() != game.Opponent {
		t.Fatal("Check no longer dispatches existing action")
	}
	if err := m.Game.Act(game.Opponent, game.Bet, 50, m.Game.Token()); err != nil {
		t.Fatal(err)
	}
	m.syncEnginePresentation()
	actions := strings.Join(m.actions(), " | ")
	if !strings.Contains(actions, "Call 50") || !strings.Contains(actions, "Raise to ") || !strings.Contains(actions, "Fold") {
		t.Fatalf("context actions changed: %s", actions)
	}
	_, maxTo, ok = m.betAmountRange()
	if !ok {
		t.Fatal("raise controls missing")
	}
	for i := 0; i < maxTo/m.Game.BetStep()+2; i++ {
		m.key("+")
	}
	if m.BetAmount != maxTo {
		t.Fatal("maximum raise unreachable")
	}
	plus, first := guiHit(t, m, "bet-plus"), guiHit(t, m, "action:0")
	if plus.Y != first.Y || plus.X <= first.X {
		t.Fatal("controls misplaced when facing a bet")
	}
}

func TestBetAdjustmentsFollowLastAction(t *testing.T) {
	for _, raising := range []bool{false, true} {
		m := bettingControlsFixture(t)
		if raising {
			if err := m.applyHumanAction(game.Check, 0); err != nil {
				t.Fatal(err)
			}
			if err := m.Game.Act(game.Opponent, game.Bet, 100, m.Game.Token()); err != nil {
				t.Fatal(err)
			}
			m.syncEnginePresentation()
		}
		for _, size := range [][2]int{{104, 40}, {100, 35}} {
			m.resize(size[0], size[1])
			last := len(m.actions()) - 1
			a, p, n := guiHit(t, m, fmt.Sprintf("action:%d", last)), guiHit(t, m, "bet-plus"), guiHit(t, m, "bet-minus")
			if a.X+a.W+3 != p.X || p.X+p.W+1 != n.X || a.H != 2 || p.H != 2 || n.H != 2 || n.X+n.W >= m.W-4 {
				t.Fatalf("raising=%t action=%+v plus=%+v minus=%+v", raising, a, p, n)
			}
			m.Focus = "actions"
			m.Action = 0
			for i := 1; i <= last; i++ {
				m.key("right")
				if m.Focus != "actions" || m.Action != i {
					t.Fatal("actions must precede adjustment pair")
				}
			}
			m.key("right")
			if m.Focus != "bet-plus" {
				t.Fatal("last action -> plus")
			}
			m.key("tab")
			if m.Focus != "bet-minus" {
				t.Fatal("plus -> minus")
			}
			m.key("shift+tab")
			m.key("left")
			if m.Focus != "actions" || m.Action != last {
				t.Fatal("plus -> last action")
			}
		}
	}
}
