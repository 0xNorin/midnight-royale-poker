package sshserver

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"midnight-royale/internal/game"
	"midnight-royale/internal/opponent"
	"midnight-royale/internal/profile"
	profilesqlite "midnight-royale/internal/profile/sqlite"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/ui"
)

func openSSHProfileStore(t *testing.T, dbPath string) *profilesqlite.Store {
	t.Helper()
	st, err := profilesqlite.Open(context.Background(), profilesqlite.Config{
		Path:            dbPath,
		DeletionLogPath: dbPath + ".deletions.log",
		Catalog:         ui.ProfileCatalog(),
		AllowCreate:     true,
	})
	if err != nil {
		t.Fatalf("open profile store: %v", err)
	}
	return st
}

func TestSSHLobbySubtitleConditionalOnProfiles(t *testing.T) {
	assets := mustTestAssets(t)

	// 1. Profiles disabled (nil): legacy ephemeral subtitle unchanged.
	legacy := NewMenuModel(assets, SessionOptions{ReducedMotion: true}, false, 240, 100)
	defer legacy.Close()
	_, _ = legacy.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	if view := legacy.View().Content; !strings.Contains(view, "ephemeral session") {
		t.Fatalf("legacy lobby missing 'ephemeral session':\n%s", view)
	}

	// 2. Profiles enabled & available: "Guest play · Optional saved profile".
	st := openSSHProfileStore(t, filepath.Join(t.TempDir(), "profiles.sqlite"))
	defer st.Close()
	enabled := NewMenuModel(assets, SessionOptions{ReducedMotion: true, Profile: st.NewSession("127.0.0.1")}, false, 240, 100)
	defer enabled.Close()
	_, _ = enabled.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	if view := enabled.View().Content; !strings.Contains(view, "Guest play") || !strings.Contains(view, "Optional saved profile") {
		t.Fatalf("enabled lobby missing profile subtitle:\n%s", view)
	}

	// 3. Profiles configured but DB unavailable: "Saves unavailable · Guest only".
	unavail := NewMenuModel(assets, SessionOptions{
		ReducedMotion: true,
		Profile:       profile.NewUnavailableProvider(365).NewSession("127.0.0.1"),
	}, false, 240, 100)
	defer unavail.Close()
	_, _ = unavail.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	if view := unavail.View().Content; !strings.Contains(view, "Saves unavailable") || !strings.Contains(view, "Guest only") {
		t.Fatalf("unavailable lobby missing degraded subtitle:\n%s", view)
	}
}

func TestTwoSSHSessionsIsolatedGuestZeroRowsAndPersistAcrossRestart(t *testing.T) {
	ctx := context.Background()
	assets := mustTestAssets(t)
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")

	// Start server 1 with real SQLite profile store.
	st1 := openSSHProfileStore(t, dbPath)

	// Real SSH connections over TCP (verifying live Wish server wiring + cleanup).
	srv1, err := Start(Config{
		Listen:                    "127.0.0.1:0",
		HostKeyPath:               filepath.Join(t.TempDir(), "host_ed25519"),
		MaxSessions:               8,
		RateEvery:                 0,
		ReducedMotion:             true,
		DeterministicSeed:         41,
		AllowSeededProfileForTest: true,
		ProfileProvider:           st1,
	}, assets, t.Logf)
	if err != nil {
		st1.Close()
		t.Fatalf("start srv1: %v", err)
	}

	// Two real SSH connections open simultaneously and disconnect as guests -> ZERO DB rows!
	c1 := dialTestSSH(t, srv1)
	c2 := dialTestSSH(t, srv1)
	s1, err := c1.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	s2, err := c2.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.RequestPty("xterm-256color", 40, 104, nil); err != nil {
		t.Fatal(err)
	}
	if err := s2.RequestPty("xterm-256color", 40, 104, nil); err != nil {
		t.Fatal(err)
	}
	if err := s1.Shell(); err != nil {
		t.Fatal(err)
	}
	if err := s2.Shell(); err != nil {
		t.Fatal(err)
	}
	// Wait briefly for both sessions to become active.
	deadline := time.Now().Add(3 * time.Second)
	for srv1.Stats().ActiveSessions < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if srv1.Stats().ActiveSessions != 2 {
		t.Fatalf("active sessions = %d, want 2", srv1.Stats().ActiveSessions)
	}
	_ = s1.Close()
	_ = s2.Close()
	_ = c1.Close()
	_ = c2.Close()

	// Shut down srv1 cleanly.
	shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_ = srv1.Shutdown(shutCtx)
	cancel()

	// Guests connecting and disconnecting must leave ZERO durable rows.
	pCount, imgCount, rCount, err := st1.CountRows(ctx)
	if err != nil || pCount != 0 || imgCount != 0 || rCount != 0 {
		t.Fatalf("guest SSH connections left DB rows: profiles=%d images=%d runs=%d err=%v", pCount, imgCount, rCount, err)
	}

	fastSeed := findFastWinSeed(t, "amy")

	// Now exercise two isolated SSH MenuModels on the same store:
	// - Session A stays Guest, wins an advance, disconnects -> still ZERO DB rows!
	// - Session B creates a Save Code, plays legally to advance + final victory,
	//   disconnects BEFORE Continue on the final victory hand!
	sessA := st1.NewSession("10.0.0.10")
	menuA := NewMenuModel(assets, SessionOptions{
		ReducedMotion:             true,
		DeterministicSeed:         fastSeed,
		AllowSeededProfileForTest: true,
		Profile:                   sessA,
	}, true, 240, 100)
	_, _ = menuA.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	passAdultGate(t, menuA.GameModel())
	pressEnter(menuA.GameModel())                              // collection -> select
	pressEnter(menuA.GameModel())                              // select -> intro
	drainCmd(menuA.GameModel(), pressEnter(menuA.GameModel())) // intro -> game (Amy)
	playUntilNextLevelOrVictory(t, menuA.GameModel(), false)
	menuA.Close()

	// Guest A disconnected -> STILL zero durable DB rows!
	pCount, imgCount, rCount, err = st1.CountRows(ctx)
	if err != nil || pCount != 0 || imgCount != 0 || rCount != 0 {
		t.Fatalf("guest play left DB rows: profiles=%d images=%d runs=%d err=%v", pCount, imgCount, rCount, err)
	}

	// Session B attaches a profile, plays Amy legally all the way to level 4 victory,
	// and disconnects IMMEDIATELY after the winning hand settles (BEFORE pressing Continue!).
	sessB := st1.NewSession("10.0.0.11")
	created, err := sessB.Create(ctx, "PILOT_1")
	if err != nil {
		t.Fatalf("Create profile B: %v", err)
	}
	menuB := NewMenuModel(assets, SessionOptions{
		ReducedMotion:             true,
		DeterministicSeed:         fastSeed,
		AllowSeededProfileForTest: true,
		Profile:                   sessB,
	}, true, 240, 100)
	_, _ = menuB.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	passAdultGate(t, menuB.GameModel())
	menuB.GameModel().ApplyProfileSnapshot(created.Snapshot)
	pressEnter(menuB.GameModel())                              // collection -> select
	pressEnter(menuB.GameModel())                              // select -> intro
	drainCmd(menuB.GameModel(), pressEnter(menuB.GameModel())) // intro -> game (Amy)

	playUntilFullVictoryStopBeforeContinue(t, menuB.GameModel(), fastSeed)
	// Disconnect BEFORE pressing Continue on the final victory hand!
	menuB.Close()
	// Close DB to simulate full server restart.
	if err := st1.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen DB after restart (AllowCreate=false) and restore on a brand-new SSH session C.
	st2, err := profilesqlite.Open(ctx, profilesqlite.Config{
		Path:        dbPath,
		Catalog:     ui.ProfileCatalog(),
		AllowCreate: false,
	})
	if err != nil {
		t.Fatalf("reopen store after restart: %v", err)
	}
	defer st2.Close()

	sessC := st2.NewSession("10.0.0.12")
	menuC := NewMenuModel(assets, SessionOptions{
		ReducedMotion: true,
		Profile:       sessC,
	}, true, 240, 100)
	defer menuC.Close()
	_, _ = menuC.Update(tea.WindowSizeMsg{Width: 104, Height: 40})

	// 18+ gate MUST still appear on the fresh connection (never bypassed by profiles).
	pressEnter(menuC.GameModel())
	if menuC.GameModel().Screen != "adult-content" {
		t.Fatalf("expected 18+ gate on fresh SSH session, got %q", menuC.GameModel().Screen)
	}

	// Restore with Save Code only -> must recover all 4 images, Completed marker, and exact Royal Score!
	ch, err := sessC.PrepareRestore(ctx, created.SaveCode)
	if err != nil {
		t.Fatalf("restore after restart: %v", err)
	}
	if ch.NeedsMerge || ch.Nickname != "PILOT_1" {
		t.Fatalf("unexpected restore challenge: %+v", ch)
	}
	cp := ch.Snapshot.Data.Character(progress.GrandRivieraHotel, "amy")
	if !cp.Completed || !slices.Equal(cp.EarnedImages, []int{2, 3, 4, 5}) {
		t.Fatalf("victory images lost on pre-Continue disconnect: %+v", cp)
	}
	if best, ok := ch.Snapshot.Data.Best(progress.GrandRivieraHotel, "amy"); !ok || best < 0 || best > 10000 {
		t.Fatalf("victory score lost on pre-Continue disconnect: best=%d ok=%v", best, ok)
	}
}

func playUntilNextLevelOrVictory(t *testing.T, m *ui.Model, stopBeforeFinalContinue bool) {
	t.Helper()
	for step := 0; step < 50000; step++ {
		if m.Game == nil {
			t.Fatal("nil game")
		}
		if m.Game.Phase() == game.HandResult {
			if m.Game.Result().MatchOver {
				if stopBeforeFinalContinue && m.Stage == 4 && m.Game.Stacks()[game.Opponent] == 0 {
					return
				}
				return
			}
			// Next hand.
			if m.Showdown != nil {
				m.Action = 1
				drainCmd(m, pressEnter(m))
			} else {
				drainCmd(m, pressEnter(m))
			}
			continue
		}
		if m.Game.Actor() == game.Opponent {
			drainCmd(m, m.Init())
			continue
		}
		if m.Game.Phase() == game.Drawing {
			// Draw 0 cards (Keep all).
			m.Focus = "actions"
			m.Action = 0
			drainCmd(m, pressEnter(m))
			continue
		}
		// Aggressive all-in bet/raise/call to resolve match quickly.
		m.Focus = "actions"
		legal := m.Game.LegalActions(game.Human)
		targetIdx := 0
		for i, a := range legal {
			if a == game.Raise || a == game.Bet {
				targetIdx = i
				m.BetAmount = m.Game.MaxCommitTo(game.Human)
				break
			}
			if a == game.Call {
				targetIdx = i
			}
		}
		m.Action = targetIdx
		drainCmd(m, pressEnter(m))
	}
	t.Fatal("did not settle a match within step budget")
}

func findFastWinSeed(t *testing.T, charID string) int64 {
	t.Helper()
	prof, ok := opponent.ProfileFor(charID)
	if !ok {
		t.Fatalf("unknown character %q", charID)
	}
	for seed := int64(1); seed < 5000; seed++ {
		g, err := game.New(game.DefaultConfig(), game.NewSeededRNG(seed))
		if err != nil {
			t.Fatal(err)
		}
		if err := g.StartHand(); err != nil {
			t.Fatal(err)
		}
		bot := opponent.New(prof, game.NewSeededRNG(seed+1))
		for step := 0; step < 30 && g.Phase() != game.HandResult; step++ {
			if g.Actor() == game.Opponent {
				s := g.Snapshot(game.Opponent)
				v := opponent.DecisionView{
					OwnHand: s.Hand, Phase: s.Phase, Stack: s.Stacks[game.Opponent],
					OpponentStack: s.Stacks[game.Human], Pot: s.Pot, ToCall: s.ToCall,
					MinBet: g.MinBet(), MinRaiseTo: g.MinRaiseTo(game.Opponent),
					MaxCommitTo: g.MaxCommitTo(game.Opponent), Raises: s.Raises,
					Dealer: s.Dealer == game.Opponent, OpponentDrawCount: s.OpponentDrawCount,
					History: s.History, Legal: s.Legal,
				}
				if s.Phase == game.Drawing {
					d, _ := bot.ChooseDraw(context.Background(), v)
					_ = g.Draw(game.Opponent, d, g.Token())
				} else {
					a, amt, _ := bot.ChooseBet(context.Background(), v)
					_ = g.Act(game.Opponent, a, amt, g.Token())
				}
			} else if g.Phase() == game.Drawing {
				_ = g.Draw(game.Human, nil, g.Token())
			} else {
				legal := g.LegalActions(game.Human)
				a, amt := game.Check, 0
				if slices.Contains(legal, game.Raise) {
					a, amt = game.Raise, g.MaxCommitTo(game.Human)
				} else if slices.Contains(legal, game.Bet) {
					a, amt = game.Bet, g.MaxCommitTo(game.Human)
				} else if slices.Contains(legal, game.Call) {
					a = game.Call
				}
				_ = g.Act(game.Human, a, amt, g.Token())
			}
		}
		if g.Phase() == game.HandResult && g.Result().MatchOver && g.Stacks()[game.Opponent] == 0 {
			return seed
		}
	}
	t.Fatal("could not locate 1-hand opponent bust seed")
	return 1
}

func playUntilFullVictoryStopBeforeContinue(t *testing.T, m *ui.Model, fastSeed int64) {
	t.Helper()
	for step := 0; step < 500; step++ {
		if m.Game == nil {
			t.Fatal("nil game")
		}
		if m.Game.Phase() == game.HandResult {
			res := m.Game.Result()
			if res.MatchOver {
				if m.Stage == 4 && m.Game.Stacks()[game.Opponent] == 0 {
					// STOP HERE: final winning hand settled, BEFORE Continue!
					return
				}
				// Advance/retreat/retry -> press Continue through showdown & levelresult modal.
				if m.Showdown != nil {
					m.Action = 1
					drainCmd(m, pressEnter(m))
				} else {
					drainCmd(m, pressEnter(m))
				}
				if m.Modal == "levelresult" {
					m.Config.DeterministicSeed = fastSeed
					drainCmd(m, pressEnter(m))
				}
				continue
			}
			// Ordinary hand end -> next hand.
			if m.Showdown != nil {
				m.Action = 1
				drainCmd(m, pressEnter(m))
			} else {
				drainCmd(m, pressEnter(m))
			}
			continue
		}
		if m.Game.Actor() == game.Opponent {
			drainCmd(m, m.Init())
			continue
		}
		if m.Game.Phase() == game.Drawing {
			m.Focus = "actions"
			m.Action = 0
			drainCmd(m, pressEnter(m))
			continue
		}
		m.Focus = "actions"
		legal := m.Game.LegalActions(game.Human)
		targetIdx := 0
		for i, a := range legal {
			if a == game.Raise || a == game.Bet {
				targetIdx = i
				m.BetAmount = m.Game.MaxCommitTo(game.Human)
				break
			}
			if a == game.Call {
				targetIdx = i
			}
		}
		m.Action = targetIdx
		drainCmd(m, pressEnter(m))
	}
	t.Fatal("did not reach level 4 victory within step budget")
}
