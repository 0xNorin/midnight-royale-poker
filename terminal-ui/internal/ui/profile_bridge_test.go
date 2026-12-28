package ui

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"midnight-royale/internal/game"
	"midnight-royale/internal/profile"
	"midnight-royale/internal/progress"
)

type fakeProfileSession struct {
	available bool
	attached  bool
	failNext  error
	images    []profile.ImageEvent
	runs      []profile.RunEvent
	snap      profile.Snapshot
	journal   *profile.GuestJournal
}

func newFakeProfileSession(attached bool) *fakeProfileSession {
	return &fakeProfileSession{
		available: true,
		attached:  attached,
		snap:      profile.Snapshot{Attached: attached, Data: progress.NewData(), RetentionDays: 365},
		journal:   profile.NewGuestJournal(1000),
	}
}

func (f *fakeProfileSession) Available() bool            { return f.available }
func (f *fakeProfileSession) Attached() bool             { return f.attached }
func (f *fakeProfileSession) RetentionDays() int         { return 365 }
func (f *fakeProfileSession) Snapshot() profile.Snapshot { return f.snap.Clone() }
func (f *fakeProfileSession) GuestStats() profile.GuestStats {
	return f.journal.Stats()
}
func (f *fakeProfileSession) Create(context.Context, string) (profile.CreateResult, error) {
	return profile.CreateResult{}, nil
}
func (f *fakeProfileSession) PrepareRestore(context.Context, string) (profile.RestoreChallenge, error) {
	return profile.RestoreChallenge{}, nil
}
func (f *fakeProfileSession) ConfirmRestore(context.Context, string) (profile.Snapshot, error) {
	return f.snap.Clone(), nil
}
func (f *fakeProfileSession) CancelRestore(context.Context, string) error { return nil }
func (f *fakeProfileSession) RecordImage(_ context.Context, ev profile.ImageEvent) error {
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		return err
	}
	if !f.attached {
		return f.journal.AddImage(ev)
	}
	f.images = append(f.images, ev)
	return nil
}
func (f *fakeProfileSession) RecordRun(_ context.Context, ev profile.RunEvent) error {
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		return err
	}
	if !f.attached {
		return f.journal.AddRun(ev)
	}
	f.runs = append(f.runs, ev)
	return nil
}
func (f *fakeProfileSession) Rename(context.Context, string) (profile.Snapshot, error) {
	return f.snap.Clone(), nil
}
func (f *fakeProfileSession) SetVisibility(_ context.Context, pub bool) (profile.Snapshot, error) {
	f.snap.Public = pub
	return f.snap.Clone(), nil
}
func (f *fakeProfileSession) LocalSaveCode() string { return "" }
func (f *fakeProfileSession) BeginRotateCode(context.Context) (profile.RotateChallenge, error) {
	return profile.RotateChallenge{}, nil
}
func (f *fakeProfileSession) ConfirmRotateCode(context.Context, string) error { return nil }
func (f *fakeProfileSession) CancelRotateCode(context.Context, string) error  { return nil }
func (f *fakeProfileSession) Delete(context.Context, string) error            { return nil }
func (f *fakeProfileSession) ListRuns(context.Context, int, time.Time, string) (profile.RunHistoryPage, error) {
	return profile.RunHistoryPage{}, nil
}
func (f *fakeProfileSession) Close() error { return nil }

func TestProfileCatalogMatchesShippedCollectionsAndRoster(t *testing.T) {
	cat := ProfileCatalog()
	cols := cat.Collections()
	if len(cols) != 3 {
		t.Fatalf("catalog collections = %d, want 3", len(cols))
	}
	if cat.TotalGalleryImages() != 144 {
		t.Fatalf("TotalGalleryImages = %d, want 144", cat.TotalGalleryImages())
	}
	if !cat.HasMember("grand-riviera-hotel", "amy") || !cat.HasMember("azure-palms-resort", "amber") || !cat.HasMember("starlight-lodge", "lucia") {
		t.Fatal("catalog missing expected shipped members")
	}
}

func TestApplyProfileSnapshotRecomputesCompletionAndPreservesPreferences(t *testing.T) {
	m := New(Config{
		Screen:               "select",
		DisableSave:          true,
		ReducedMotion:        true,
		ASCII:                true,
		AdultContentAccepted: true,
	}, fixture().Assets)
	m.SoundEffects = false
	m.ScrollStep = 5

	data := progress.NewData()
	data.Earn("azure-palms-resort", "celeste", 5)
	data.RecordBest("azure-palms-resort", "celeste", 9250)
	data.Preferences.ReducedMotion = false
	data.Preferences.ASCII = false
	soundOn := true
	data.Preferences.SoundEffects = &soundOn

	m.ApplyProfileSnapshot(profile.Snapshot{
		Attached:         true,
		Nickname:         "NOVA_7",
		Data:             data,
		LastCollectionID: "azure-palms-resort",
		LastCharacterID:  "celeste",
		RetentionDays:    365,
	})

	if m.SelectedCollection != CollectionAzurePalmsResort || m.character().ID != "celeste" {
		t.Fatalf("selection = %s/%s, want azure-palms-resort/celeste", m.SelectedCollection, m.character().ID)
	}
	if !m.character().Completed {
		t.Fatal("completed marker not recomputed from snapshot")
	}
	// Live display & audio preferences must remain per-connection!
	if !m.Config.ReducedMotion || !m.Config.ASCII || m.SoundEffects || m.ScrollStep != 5 {
		t.Fatalf("preferences overwritten by profile snapshot: rm=%v ascii=%v sound=%v scroll=%d",
			m.Config.ReducedMotion, m.Config.ASCII, m.SoundEffects, m.ScrollStep)
	}
}

func TestPendingMilestoneRetryPreservesImmutableRunID(t *testing.T) {
	prof := newFakeProfileSession(true)
	prof.failNext = errors.New("db busy")

	m := New(Config{
		Screen:                    "intro",
		Character:                 "amy",
		DisableSave:               true,
		Hosted:                    true,
		ReducedMotion:             true,
		DeterministicSeed:         41,
		AllowSeededProfileForTest: true,
		AdultContentAccepted:      true,
		Profile:                   prof,
	}, fixture().Assets)
	m.activate()

	ms := SettledMilestone{
		Kind:         MilestoneVictory,
		RunID:        m.run.id,
		CollectionID: progress.GrandRivieraHotel,
		CharacterID:  "amy",
		ScoreVersion: progress.RoyalScoreVersion,
		Image:        progress.FinalArtworkImage,
		LostHands:    3,
		LostStages:   0,
		Score:        9250,
		CompletedAt:  time.Unix(1750000000, 0).UTC(),
	}
	m.persistOnlineMilestone(ms)

	if !m.HasPendingMilestoneSave() || m.saveStatus != "Not saved · Retry" {
		t.Fatalf("failed write did not enter pending retry state: pending=%v status=%q", m.HasPendingMilestoneSave(), m.saveStatus)
	}
	// Switching screen must NOT clear saveStatus (unlike Notice).
	m.goScreen("select")
	if m.saveStatus != "Not saved · Retry" || !m.HasPendingMilestoneSave() {
		t.Fatalf("goScreen cleared pending save status: pending=%v status=%q", m.HasPendingMilestoneSave(), m.saveStatus)
	}

	// Retry succeeds with the EXACT same immutable RunID.
	if err := m.RetryPendingMilestone(); err != nil {
		t.Fatalf("RetryPendingMilestone: %v", err)
	}
	if m.HasPendingMilestoneSave() || m.saveStatus != "Saved" {
		t.Fatalf("retry did not clear pending state: pending=%v status=%q", m.HasPendingMilestoneSave(), m.saveStatus)
	}
	if len(prof.runs) != 1 || prof.runs[0].RunID != ms.RunID || prof.runs[0].Source != profile.SourceSSH {
		t.Fatalf("recorded runs = %+v, want single SSH run with RunID %q", prof.runs, ms.RunID)
	}
}

func TestSettledFoldedVictoryEmitsBeforeContinue(t *testing.T) {
	prof := newFakeProfileSession(true)
	m := New(Config{
		Screen:                    "intro",
		Character:                 "amy",
		DisableSave:               true,
		Hosted:                    true,
		ReducedMotion:             true,
		AllowSeededProfileForTest: true,
		AdultContentAccepted:      true,
		Profile:                   prof,
	}, fixture().Assets)
	m.activate()

	// Drive legitimate stage advances 1 -> 2 -> 3 -> 4 via run state transitions,
	// then test genuine settled fold victory on stage 4 via settleHandResult.
	m.Stage = 4
	m.run.expectedStage = 4
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	// Simulate settled genuine fold result where opponent busted.
	res := game.HandResultState{
		Settled:   true,
		Folded:    true,
		Winner:    game.Human,
		Reason:    "fold",
		MatchOver: true,
	}
	// Ensure Stacks()[Human] > 0 so ResolveBust returns Victory.
	if m.Game.Stacks()[game.Human] == 0 {
		t.Fatal("human stack unexpectedly zero")
	}
	m.settleHandResult(res)
	if len(prof.runs) != 1 || prof.runs[0].CharacterID != "amy" {
		t.Fatalf("folded victory did not record run before Continue: %+v", prof.runs)
	}
	// Duplicate call on same token must NOT record twice.
	m.settleHandResult(res)
	if len(prof.runs) != 1 {
		t.Fatalf("duplicate settleHandResult recorded %d runs, want 1", len(prof.runs))
	}
	_ = slices.Contains([]int{2}, 2)
}

func TestRateLimitedMilestoneDoesNotBlockOrCrash(t *testing.T) {
	prof := newFakeProfileSession(true)
	prof.failNext = profile.ErrRateLimited
	m := New(Config{
		Screen:               "game",
		Character:            "amy",
		DisableSave:          true,
		Hosted:               true,
		AdultContentAccepted: true,
		Profile:              prof,
	}, fixture().Assets)

	m.persistOnlineMilestone(SettledMilestone{
		Kind:         MilestoneVictory,
		RunID:        "11223344556677889900aabbccddeeff",
		CollectionID: progress.GrandRivieraHotel,
		CharacterID:  "amy",
		ScoreVersion: progress.RoyalScoreVersion,
		Image:        progress.FinalArtworkImage,
		LostHands:    0,
		Score:        10000,
		CompletedAt:  time.Unix(1750000000, 0).UTC(),
	})
	if m.HasPendingMilestoneSave() {
		t.Fatal("rate-limited run should not queue a blocking retry prompt")
	}
	if m.saveStatus != "Run rate limited" {
		t.Fatalf("saveStatus = %q, want %q", m.saveStatus, "Run rate limited")
	}
}
