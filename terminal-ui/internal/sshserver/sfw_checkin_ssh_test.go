package sshserver

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/poseanim"
	"midnight-royale/internal/sfw"
)

func TestSSHCheckInDefaultSFWAndConcurrentOppositeModeIsolation(t *testing.T) {
	shared := mustTestAssets(t)

	// Capture shared raw amy05 RGB before concurrent SFW + NSFW sessions run.
	rawBefore, err := poseanim.BaseRGB(shared.Art["amy05"])
	if err != nil {
		t.Fatal(err)
	}

	// Verify both SSH lobby and direct start enter Check-in with SFW focused by default.
	for _, direct := range []bool{false, true} {
		mm := NewMenuModel(shared, SessionOptions{ReducedMotion: true}, direct, 240, 80)
		defer mm.Close()
		_, _ = mm.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		if !direct {
			_, _ = mm.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})) // Play Midnight Royale
		}
		_, _ = mm.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})) // Opening -> Check-in
		plain := ansi.Strip(mm.View().Content)
		if !strings.Contains(plain, "C H E C K   I N") || !strings.Contains(plain, `"Strictly business, then?"`) {
			t.Fatalf("direct=%v did not open Check-in with SFW default", direct)
		}
		if mm.GameModel().ArtworkMode != sfw.ModeSFW {
			t.Fatalf("direct=%v ArtworkMode before confirm = %v, want SFW", direct, mm.GameModel().ArtworkMode)
		}
	}

	// Two concurrent SSH sessions sharing the exact same immutable *ui.Assets:
	// Session A confirms SFW; Session B intentionally selects NSFW and confirms 18+.
	sessA := NewMenuModel(shared, SessionOptions{ReducedMotion: true, DeterministicSeed: 101}, true, 240, 80)
	sessB := NewMenuModel(shared, SessionOptions{ReducedMotion: true, DeterministicSeed: 101}, true, 240, 80)
	defer sessA.Close()
	defer sessB.Close()

	for _, s := range []*MenuModel{sessA, sessB} {
		_, _ = s.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
		_, _ = s.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})) // opening -> Check-in
		_, _ = s.Update(tea.KeyReleaseMsg(tea.Key{Code: tea.KeyEnter}))
	}
	// A confirms default SFW.
	_, _ = sessA.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	// B deliberately moves to NSFW, then confirms 18+.
	_, _ = sessB.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	_, _ = sessB.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))

	if sessA.GameModel().ArtworkMode != sfw.ModeSFW || sessB.GameModel().ArtworkMode != sfw.ModeNSFW {
		t.Fatalf("modes: A=%v B=%v, want SFW and NSFW", sessA.GameModel().ArtworkMode, sessB.GameModel().ArtworkMode)
	}

	// Navigate both sessions to gameplay stage 5 (amy05) with drawer hidden so
	// masked region is visible, then render concurrently across resizes!
	for _, s := range []*MenuModel{sessA, sessB} {
		g := s.GameModel()
		g.Screen = "game"
		g.Stage = 5
		g.DrawerOpen = false
		g.Reveal = 0
		g.Scroll = 15
	}

	var wg sync.WaitGroup
	var frameA, frameB string
	wg.Add(2)
	go func() {
		defer wg.Done()
		for _, sz := range [][2]int{{100, 35}, {120, 40}, {104, 40}} {
			_, _ = sessA.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			frameA = sessA.View().Content
		}
	}()
	go func() {
		defer wg.Done()
		for _, sz := range [][2]int{{120, 40}, {100, 35}, {104, 40}} {
			_, _ = sessB.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			frameB = sessB.View().Content
		}
	}()
	wg.Wait()

	if frameA == frameB {
		t.Fatal("concurrent SFW and NSFW SSH sessions rendered identical amy05 frames")
	}
	if !strings.Contains(frameA, "38;2;0;0;0") && !strings.Contains(frameA, "48;2;0;0;0") {
		t.Fatal("SFW SSH session frame missing explicit RGB black mask SGR")
	}

	// Verify shared raw artwork was never mutated by concurrent sessions.
	rawAfter, err := poseanim.BaseRGB(shared.Art["amy05"])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rawBefore, rawAfter) {
		t.Fatal("shared amy05 artwork was mutated under concurrent SSH sessions")
	}
}
