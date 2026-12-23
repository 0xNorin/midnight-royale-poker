package sshserver

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	profilesqlite "midnight-royale/internal/profile/sqlite"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/ui"
)

// TestSSHProfileUIEndToEndRestoreWithSaveCodeOnly verifies the Slice 4 exit
// condition: Terminal 1 creates a Save Code via the in-game Profile UI, earns
// gallery artwork and a Royal Score through legal play, disconnects; the server
// restarts; Terminal 2 connects fresh, passes the 18+ gate, opens Profile with
// one keystroke (P), pastes ONLY the Save Code, and restores the exact same
// gallery, personal bests, nickname, and last selection.
func TestSSHProfileUIEndToEndRestoreWithSaveCodeOnly(t *testing.T) {
	ctx := context.Background()
	assets := mustTestAssets(t)
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")
	fastSeed := findFastWinSeed(t, "amy")

	// === Terminal 1 (before server restart) ===
	st1 := openSSHProfileStore(t, dbPath)
	menu1 := NewMenuModel(assets, SessionOptions{
		ReducedMotion:             true,
		DeterministicSeed:         fastSeed,
		AllowSeededProfileForTest: true,
		Profile:                   st1.NewSession("10.0.0.21"),
	}, false, 240, 100)
	_, _ = menu1.Update(tea.WindowSizeMsg{Width: 104, Height: 40})

	// Enter game from lobby -> title -> 18+ -> collection.
	_, _ = menu1.Update(tea.KeyPressMsg(tea.Key{Code: '1', Text: "1"}))
	passAdultGate(t, menu1.GameModel())
	if menu1.GameModel().Screen != "collection" {
		t.Fatalf("expected collection screen, got %q", menu1.GameModel().Screen)
	}

	// Open Profile with 'p' from the first collection screen and create a Save Code.
	pressKey(menu1.GameModel(), tea.Key{Code: 'p', Text: "p"})
	pressEnter(menu1.GameModel()) // Create Save Code
	_, _ = menu1.Update(tea.PasteMsg{Content: "NORIN_1"})
	pressEnter(menu1.GameModel()) // Submit Create

	// Extract the one-line 34-char Save Code rendered on screen.
	revealText := ansi.Strip(menu1.View().Content)
	saveCode := extractSaveCodeFromFrame(revealText)
	if saveCode == "" {
		t.Fatalf("could not find Save Code on reveal screen:\n%s", revealText)
	}

	// Deliberately copy the Save Code, then confirm "I've saved it" and Esc to collection.
	time.Sleep(260 * time.Millisecond)
	copyCmd := pressEnter(menu1.GameModel()) // Copy to clipboard (default focus)
	if copyCmd == nil || !strings.Contains(ansi.Strip(menu1.View().Content), "Copied Save Code to clipboard.") {
		t.Fatalf("Copy to clipboard did not confirm on SSH E2E reveal screen (cmd=%v):\n%s", copyCmd != nil, ansi.Strip(menu1.View().Content))
	}
	pressTab(menu1.GameModel())   // focus I've saved it
	pressEnter(menu1.GameModel()) // I've saved it -> Summary
	pressKey(menu1.GameModel(), tea.Key{Code: tea.KeyEscape})
	if menu1.GameModel().Modal != "" {
		t.Fatalf("expected profile modal closed, got %q", menu1.GameModel().Modal)
	}

	// Play Amy legally all the way through level 4 victory, disconnect before Continue.
	pressEnter(menu1.GameModel())                              // collection -> select
	pressEnter(menu1.GameModel())                              // select -> intro
	drainCmd(menu1.GameModel(), pressEnter(menu1.GameModel())) // intro -> game
	playUntilFullVictoryStopBeforeContinue(t, menu1.GameModel(), fastSeed)
	menu1.Close()
	if err := st1.Close(); err != nil {
		t.Fatal(err)
	}

	// === Server Restart & Terminal 2 (brand-new SSH session) ===
	st2, err := profilesqlite.Open(ctx, profilesqlite.Config{
		Path:        dbPath,
		Catalog:     ui.ProfileCatalog(),
		AllowCreate: false,
	})
	if err != nil {
		t.Fatalf("reopen DB after restart: %v", err)
	}
	defer st2.Close()

	menu2 := NewMenuModel(assets, SessionOptions{
		ReducedMotion: true,
		Profile:       st2.NewSession("10.0.0.22"),
	}, true, 240, 100)
	defer menu2.Close()
	_, _ = menu2.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	passAdultGate(t, menu2.GameModel())

	// Switch to a different collection first to prove restore brings back last saved selection!
	pressRight(menu2.GameModel())
	if menu2.GameModel().SelectedCollection == ui.CollectionGrandRivieraHotel {
		t.Fatal("failed to move off Grand Riviera before restore")
	}

	// Press 'p' -> Enter code -> paste Save Code -> Enter!
	pressKey(menu2.GameModel(), tea.Key{Code: 'p', Text: "p"})
	pressTab(menu2.GameModel())   // focus Enter code
	pressEnter(menu2.GameModel()) // open Enter code
	_, _ = menu2.Update(tea.PasteMsg{Content: saveCode})
	pressEnter(menu2.GameModel()) // submit Restore

	g2 := menu2.GameModel()
	if g2.Modal != "" {
		t.Fatalf("restore modal did not close cleanly: modal=%q view:\n%s", g2.Modal, ansi.Strip(menu2.View().Content))
	}
	frame2 := ansi.Strip(menu2.View().Content)
	if !strings.Contains(frame2, "P Profile · NORIN_1") || !strings.Contains(frame2, "Welcome back, NORIN_1") {
		t.Fatalf("restored frame missing header nickname or welcome banner:\n%s", frame2)
	}
	if g2.SelectedCollection != ui.CollectionGrandRivieraHotel {
		t.Fatalf("last collection not restored: got %q", g2.SelectedCollection)
	}
	cp := g2.Save.Character(progress.GrandRivieraHotel, "amy")
	if !cp.Completed || !slices.Equal(cp.EarnedImages, []int{2, 3, 4, 5}) {
		t.Fatalf("restored gallery mismatch: %+v", cp)
	}
	if best, ok := g2.Save.Best(progress.GrandRivieraHotel, "amy"); !ok || best != 10000 {
		t.Fatalf("restored Amy best = (%d, %v), want (10000, true)", best, ok)
	}
	// Open Profile Summary on Terminal 2 and check dynamic gallery counter 4/144 + 1/12.
	pressKey(g2, tea.Key{Code: 'p', Text: "p"})
	sumFrame := ansi.Strip(menu2.View().Content)
	for _, want := range []string{"PROFILE   /   NORIN_1", "Grand Riviera Hotel", "1/12", "10,000", "4/144"} {
		if !strings.Contains(sumFrame, want) {
			t.Fatalf("restored Summary missing %q:\n%s", want, sumFrame)
		}
	}
	if strings.Contains(sumFrame, saveCode) {
		t.Fatal("Save Code leaked into restored Summary screen")
	}
}

func extractSaveCodeFromFrame(frame string) string {
	for _, field := range strings.Fields(frame) {
		if len(field) == 34 && strings.Count(field, "-") == 6 {
			return field
		}
	}
	return ""
}
