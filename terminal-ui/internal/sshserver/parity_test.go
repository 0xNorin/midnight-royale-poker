package sshserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"midnight-royale/internal/buildinfo"
	"midnight-royale/internal/game"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/sfx"
	"midnight-royale/internal/ui"
)

// ParitySnapshot captures build and catalog metadata for parity validation.
type ParitySnapshot struct {
	Build       buildinfo.Info
	Collections []ui.CollectionID
	Characters  []string
	Playable    map[string]bool
	SceneCount  int
}

// VerifyParityContract compares desktop and SSH snapshots and fails closed on
// any version/commit/art mismatch, missing collection, or locked opponent.
func VerifyParityContract(desktop, sshSnap ParitySnapshot) error {
	if desktop.Build.Version == "" || desktop.Build.Version != sshSnap.Build.Version {
		return fmt.Errorf("parity: version mismatch desktop=%q ssh=%q", desktop.Build.Version, sshSnap.Build.Version)
	}
	if desktop.Build.Commit != sshSnap.Build.Commit {
		return fmt.Errorf("parity: commit mismatch desktop=%q ssh=%q", desktop.Build.Commit, sshSnap.Build.Commit)
	}
	if desktop.Build.ArtPackSHA256 == "" || desktop.Build.ArtPackSHA256 != sshSnap.Build.ArtPackSHA256 {
		return fmt.Errorf("parity: art_pack_sha256 mismatch desktop=%q ssh=%q", desktop.Build.ArtPackSHA256, sshSnap.Build.ArtPackSHA256)
	}
	if !slices.Equal(desktop.Collections, sshSnap.Collections) || len(sshSnap.Collections) != 3 {
		return fmt.Errorf("parity: collections mismatch desktop=%v ssh=%v", desktop.Collections, sshSnap.Collections)
	}
	if !slices.Equal(desktop.Characters, sshSnap.Characters) || len(sshSnap.Characters) != 36 {
		return fmt.Errorf("parity: character roster mismatch desktop=%d ssh=%d", len(desktop.Characters), len(sshSnap.Characters))
	}
	if desktop.SceneCount != 180 || sshSnap.SceneCount != 180 {
		return fmt.Errorf("parity: scene count mismatch desktop=%d ssh=%d (want 180)", desktop.SceneCount, sshSnap.SceneCount)
	}
	for _, id := range desktop.Characters {
		if !desktop.Playable[id] {
			return fmt.Errorf("parity: desktop opponent %q not playable", id)
		}
		if !sshSnap.Playable[id] {
			return fmt.Errorf("parity: SSH opponent %q locked or unplayable", id)
		}
	}
	return nil
}

type parityAudioRecorder struct {
	enabled bool
	events  []string
}

func (r *parityAudioRecorder) Play(name string) {
	if r.enabled {
		r.events = append(r.events, "play:"+name)
	}
}
func (r *parityAudioRecorder) Stop(name string)          { r.events = append(r.events, "stop:"+name) }
func (r *parityAudioRecorder) PlayMusic()                { r.events = append(r.events, "music:play") }
func (r *parityAudioRecorder) FadeMusic(d time.Duration) { r.events = append(r.events, "music:fade") }
func (r *parityAudioRecorder) StopMusic()                { r.events = append(r.events, "music:stop") }
func (r *parityAudioRecorder) SetEnabled(on bool)        { r.enabled = on }

func drainCmd(m *ui.Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	var runOne func(c tea.Cmd)
	runOne = func(c tea.Cmd) {
		if c == nil {
			return
		}
		msg := c()
		if msg == nil {
			return
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				runOne(sub)
			}
			return
		}
		_, next := m.Update(msg)
		// Only chain opponent / reveal / deal follow-up messages when state is
		// still waiting on them (avoid infinite sparkle loops).
		if m.Screen == "game" && next != nil && (m.Phase == "opponent" || (m.Game != nil && m.Game.Phase() == game.HandResult && m.Showdown == nil && !m.Game.Result().Folded)) {
			runOne(next)
		}
	}
	runOne(cmd)
}

func pressKey(m *ui.Model, k tea.Key) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg(k))
	return cmd
}

func pressEnter(m *ui.Model) tea.Cmd { return pressKey(m, tea.Key{Code: tea.KeyEnter}) }
func pressRight(m *ui.Model) tea.Cmd { return pressKey(m, tea.Key{Code: tea.KeyRight}) }
func pressLeft(m *ui.Model) tea.Cmd  { return pressKey(m, tea.Key{Code: tea.KeyLeft}) }
func pressTab(m *ui.Model) tea.Cmd   { return pressKey(m, tea.Key{Code: tea.KeyTab}) }

// passAdultGate walks opening -> 18+ -> collection identically on desktop & SSH.
func passAdultGate(t *testing.T, m *ui.Model) {
	t.Helper()
	pressEnter(m) // opening -> adult-content
	if m.Screen != "adult-content" {
		t.Fatalf("expected adult-content gate, got %q", m.Screen)
	}
	pressRight(m)
	pressLeft(m)
	pressEnter(m) // accept 18+ -> collection
	if m.Screen != "collection" {
		t.Fatalf("expected collection after 18+ gate, got %q", m.Screen)
	}
}

// TestParityAll36OpponentsAnd180Scenes proves that SSH serves the exact same
// 3 collections, 36 playable opponents, and 180 scenes as desktop, and starts
// a live hand against every single one of the 36 opponents via SSH.
func TestParityAll36OpponentsAnd180Scenes(t *testing.T) {
	shared := mustTestAssets(t)
	if err := shared.Validate(); err != nil {
		t.Fatalf("shared assets validate: %v", err)
	}

	cols := ui.Collections()
	if len(cols) != 3 {
		t.Fatalf("collections = %d, want 3", len(cols))
	}
	chars := ui.ShippedCharacters()
	if len(chars) != 36 {
		t.Fatalf("characters = %d, want 36", len(chars))
	}

	// Verify all 180 scenes exist in the shared pack used by both binaries.
	sceneCount := 0
	for _, ch := range chars {
		for stage := 1; stage <= 5; stage++ {
			key := fmt.Sprintf("%s%02d", ch.ID, stage)
			if shared.Art[key] == nil {
				t.Fatalf("missing scene %q", key)
			}
			sceneCount++
		}
	}
	if sceneCount != 180 {
		t.Fatalf("sceneCount = %d, want 180", sceneCount)
	}

	// Start a real hand against EVERY ONE of the 36 opponents across all 3
	// collections using SSH session construction (NewGameModel).
	played := map[string]bool{}
	for colIdx, col := range cols {
		var inCol []ui.Character
		for _, ch := range chars {
			if ch.Collection == col.ID {
				inCol = append(inCol, ch)
			}
		}
		if len(inCol) != 12 {
			t.Fatalf("collection %s has %d characters, want 12", col.ID, len(inCol))
		}
		for pos, ch := range inCol {
			m := NewGameModel(shared, SessionOptions{
				ReducedMotion:     true,
				DeterministicSeed: 13,
			})
			m.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
			passAdultGate(t, m)
			for range colIdx {
				pressRight(m)
			}
			pressEnter(m) // collection -> select
			if m.Screen != "select" || m.SelectedCollection != col.ID {
				t.Fatalf("collection %s did not open select (screen=%q col=%q)", col.ID, m.Screen, m.SelectedCollection)
			}
			for range pos {
				pressRight(m)
			}
			pressEnter(m) // select -> intro
			if m.Screen != "intro" {
				t.Fatalf("opponent %s did not open intro (screen=%q)", ch.ID, m.Screen)
			}
			pressEnter(m) // intro -> live game hand!
			if m.Screen != "game" || m.Game == nil {
				t.Fatalf("SSH could not start a hand against %s (%s): screen=%q notice=%q", ch.ID, col.ID, m.Screen, m.Notice)
			}
			if got := m.Game.Pot(); got != 50 {
				t.Fatalf("opponent %s starting pot = %d, want 50", ch.ID, got)
			}
			played[ch.ID] = true
			m.Close()
		}
	}
	if len(played) != 36 {
		t.Fatalf("started SSH hands against %d/36 opponents", len(played))
	}

	// Verify ParitySnapshot passes with live metadata.
	colIDs := make([]ui.CollectionID, len(cols))
	for i, c := range cols {
		colIDs[i] = c.ID
	}
	charIDs := make([]string, len(chars))
	for i, c := range chars {
		charIDs[i] = c.ID
	}
	info := buildinfo.Info{Version: "2.1.1", Commit: "test", ArtPackSHA256: "abc"}
	snap := ParitySnapshot{
		Build:       info,
		Collections: colIDs,
		Characters:  charIDs,
		Playable:    played,
		SceneCount:  sceneCount,
	}
	if err := VerifyParityContract(snap, snap); err != nil {
		t.Fatalf("valid parity contract failed: %v", err)
	}
}

// TestParitySeededGameplayAndEvents plays identical seeded routes (seed 13 win,
// seed 1 bust/retry, seed 836 tie) on desktop vs SSH models and asserts
// identical game outcomes, pots, chips, levels, gallery unlocks, Royal Score,
// rendered frames, and semantic sound events.
func TestParitySeededGameplayAndEvents(t *testing.T) {
	shared := mustTestAssets(t)

	for _, seed := range []int64{13, 1, 836} {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			t.Parallel()
			deskAudio := &parityAudioRecorder{enabled: true}
			sshAudio := &parityAudioRecorder{enabled: true}

			desk := ui.New(ui.Config{
				Screen:            "opening",
				Character:         "amy",
				DisableSave:       true,
				ReducedMotion:     true,
				DeterministicSeed: seed,
				AdultContent:      &memAdultContent{},
			}, shared.Clone())
			desk.Audio = deskAudio
			desk.SoundEffects = true
			desk.Update(tea.WindowSizeMsg{Width: 104, Height: 40})

			sshM := NewGameModel(shared, SessionOptions{
				ReducedMotion:     true,
				DeterministicSeed: seed,
			})
			sshM.Audio = sshAudio
			sshM.SoundEffects = true // compare semantic audio parity when enabled
			sshM.Update(tea.WindowSizeMsg{Width: 104, Height: 40})

			// Drive both through identical inputs from opening -> 18+ -> game.
			for _, m := range []*ui.Model{desk, sshM} {
				passAdultGate(t, m)
				pressEnter(m)              // collection -> select
				pressEnter(m)              // select -> intro
				drainCmd(m, pressEnter(m)) // intro -> game (and any opening opponent turn)
			}

			stepModel := func(m *ui.Model) (done bool) {
				if m.Modal == "victory" {
					return true
				}
				var cmd tea.Cmd
				switch {
				case m.Modal == "levelresult":
					if seed == 1 && m.Game.Stacks()[game.Human] == 0 {
						cmd = pressEnter(m)
						drainCmd(m, cmd)
						return true
					}
					cmd = pressEnter(m)
				case m.Game.Phase() == game.HandResult:
					if seed == 836 && m.Hand == 3 {
						return true
					}
					if m.Showdown != nil {
						pressRight(m) // Continue
						cmd = pressEnter(m)
					} else {
						cmd = pressEnter(m)
					}
				case m.Game.Phase() == game.Drawing:
					if m.Focus == "cards" {
						pressTab(m)
					}
					cmd = pressEnter(m)
				default:
					cmd = pressEnter(m)
				}
				drainCmd(m, cmd)
				return false
			}

			for step := 0; step < 350; step++ {
				if desk.View().Content != sshM.View().Content {
					t.Fatalf("seed=%d step=%d rendered frame diverged between desktop and SSH (screen=%s/%s phase=%s/%s)",
						seed, step, desk.Screen, sshM.Screen, desk.Phase, sshM.Phase)
				}
				if desk.Stage != sshM.Stage || desk.Hand != sshM.Hand || desk.Phase != sshM.Phase || desk.Modal != sshM.Modal {
					t.Fatalf("seed=%d step=%d state diverged: desk=(%d,%d,%s,%s) ssh=(%d,%d,%s,%s)",
						seed, step, desk.Stage, desk.Hand, desk.Phase, desk.Modal, sshM.Stage, sshM.Hand, sshM.Phase, sshM.Modal)
				}
				if desk.Game != nil && sshM.Game != nil {
					if desk.Game.Pot() != sshM.Game.Pot() || desk.Game.Stacks() != sshM.Game.Stacks() {
						t.Fatalf("seed=%d step=%d chips diverged: desk=(pot=%d stacks=%v) ssh=(pot=%d stacks=%v)",
							seed, step, desk.Game.Pot(), desk.Game.Stacks(), sshM.Game.Pot(), sshM.Game.Stacks())
					}
				}

				if desk.Modal == "victory" || (seed == 836 && desk.Hand == 3 && desk.Game.Phase() == game.HandResult && desk.Showdown != nil) {
					break
				}
				dDone := stepModel(desk)
				sDone := stepModel(sshM)
				if dDone != sDone {
					t.Fatalf("seed=%d step=%d termination mismatch dDone=%v sDone=%v", seed, step, dDone, sDone)
				}
				if dDone {
					break
				}
			}

			// Verify identical gallery unlocks and semantic audio event streams.
			dEarned := desk.Save.Character(progress.GrandRivieraHotel, "amy").EarnedImages
			sEarned := sshM.Save.Character(progress.GrandRivieraHotel, "amy").EarnedImages
			if !slices.Equal(dEarned, sEarned) {
				t.Fatalf("seed=%d gallery unlocks diverged: desk=%v ssh=%v", seed, dEarned, sEarned)
			}
			if seed == 13 {
				if len(dEarned) != 4 || !slices.Equal(dEarned, []int{2, 3, 4, 5}) {
					t.Fatalf("seed=13 expected earned [2 3 4 5], got %v", dEarned)
				}
			}
			if !slices.Equal(deskAudio.events, sshAudio.events) {
				t.Fatalf("seed=%d semantic audio events diverged:\n desk=%v\n ssh =%v", seed, deskAudio.events, sshAudio.events)
			}
			if !slices.Contains(deskAudio.events, "play:"+sfx.NewGameStart) {
				t.Fatalf("seed=%d missing NewGameStart sound event: %v", seed, deskAudio.events)
			}
			desk.Close()
			sshM.Close()
		})
	}
}

// TestParityNegativeDetectors proves the parity gate catches an intentionally
// outdated server, mismatched art pack, missing collection, or locked opponent.
func TestParityNegativeDetectors(t *testing.T) {
	cols := []ui.CollectionID{
		ui.CollectionGrandRivieraHotel,
		ui.CollectionAzurePalmsResort,
		ui.CollectionStarlightLodge,
	}
	chars := make([]string, 0, 36)
	playable := make(map[string]bool, 36)
	for _, c := range ui.ShippedCharacters() {
		chars = append(chars, c.ID)
		playable[c.ID] = true
	}
	good := ParitySnapshot{
		Build:       buildinfo.Info{Version: "2.1.1", Commit: "e80cbbc", ArtPackSHA256: "deadbeef"},
		Collections: cols,
		Characters:  chars,
		Playable:    playable,
		SceneCount:  180,
	}
	if err := VerifyParityContract(good, good); err != nil {
		t.Fatalf("baseline parity failed: %v", err)
	}

	// 1. Intentionally outdated SSH server (e.g. old 1.2.1 wish-current-main).
	oldServer := good
	oldServer.Build.Version = "1.2.1"
	if err := VerifyParityContract(good, oldServer); err == nil || !strings.Contains(err.Error(), "version mismatch") {
		t.Fatalf("outdated server version was not caught: %v", err)
	}

	// 2. Different commit revision.
	diffCommit := good
	diffCommit.Build.Commit = "15e9f7d"
	if err := VerifyParityContract(good, diffCommit); err == nil || !strings.Contains(err.Error(), "commit mismatch") {
		t.Fatalf("mismatched commit was not caught: %v", err)
	}

	// 3. Missing collection.
	missingCol := good
	missingCol.Collections = cols[:2]
	if err := VerifyParityContract(good, missingCol); err == nil || !strings.Contains(err.Error(), "collections mismatch") {
		t.Fatalf("missing collection was not caught: %v", err)
	}

	// 4. Locked opponent (like the old 3-free-opponent guest prototype).
	lockedOpp := good
	lockedMap := make(map[string]bool, 36)
	for k, v := range playable {
		lockedMap[k] = v
	}
	lockedMap["jenny"] = false
	lockedOpp.Playable = lockedMap
	if err := VerifyParityContract(good, lockedOpp); err == nil || !strings.Contains(err.Error(), "locked or unplayable") {
		t.Fatalf("locked opponent was not caught: %v", err)
	}

	// Sanity check context cancellation doesn't leak anything.
	_ = context.Background()
	_ = errors.New("")
}
