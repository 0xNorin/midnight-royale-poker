package sqlite

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"midnight-royale/internal/profile"
	"midnight-royale/internal/progress"
)

func testCatalog() profile.Catalog {
	return profile.NewCatalog([]profile.CollectionSpec{
		{
			ID:   "grand-riviera-hotel",
			Name: "Grand Riviera Hotel",
			CharacterIDs: []string{
				"amy", "chloe", "ruby", "jenny", "sophie", "vanessa",
				"candy", "roxanne", "tiffany", "scarlett", "victoria", "electra",
			},
		},
		{
			ID:   "azure-palms-resort",
			Name: "Azure Palms Resort",
			CharacterIDs: []string{
				"amber", "bianca", "celeste", "elena", "leila", "maren",
				"marina", "nadia", "priya", "simone", "talia", "vivienne",
			},
		},
		{
			ID:   "starlight-lodge",
			Name: "Starlight Lodge",
			CharacterIDs: []string{
				"sora", "yasmin", "amara", "elise", "noura", "solveig",
				"leona", "valentina", "nadja", "imani", "samira", "lucia",
			},
		},
	})
}

func randRunID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:])
}

func openTestStore(t *testing.T, path string, clock *time.Time) *Store {
	t.Helper()
	ctx := context.Background()
	cfg := Config{
		Path:            path,
		DeletionLogPath: path + ".deletions.log",
		Catalog:         testCatalog(),
		AllowCreate:     true,
		Now: func() time.Time {
			if clock != nil {
				return *clock
			}
			return time.Unix(1750000000, 0).UTC()
		},
	}
	st, err := Open(ctx, cfg)
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	return st
}

func TestWorkedAcceptanceExamplePersistenceAndCohortRanking(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "profiles.sqlite")
	now := time.Unix(1750000000, 0).UTC()

	st := openTestStore(t, dbPath, &now)
	sess := st.NewSession("10.0.0.1")

	res, err := sess.Create(ctx, "nova_7")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if res.Snapshot.Nickname != "NOVA_7" {
		t.Fatalf("Nickname = %q, want NOVA_7", res.Snapshot.Nickname)
	}
	saveCode := res.SaveCode
	normCode, _, err := profile.NormalizeCode(saveCode)
	if err != nil {
		t.Fatalf("returned code invalid: %v", err)
	}

	// Amy wins 8,750 (5 lost hands), then 7,500 (10 lost hands), then 8,750 (5 lost hands).
	for i, lostHands := range []int{5, 10, 5} {
		now = now.Add(2 * time.Minute)
		if err := sess.RecordRun(ctx, profile.RunEvent{
			RunID:        randRunID(t),
			CollectionID: "grand-riviera-hotel",
			CharacterID:  "amy",
			ScoreVersion: progress.RoyalScoreVersion,
			LostHands:    lostHands,
			LostStages:   0,
			CompletedAt:  now,
			Source:       profile.SourceSSH,
		}); err != nil {
			t.Fatalf("amy run %d: %v", i, err)
		}
	}

	// Chloe wins with 0 (40 lost hands -> floored to 0) on Desktop: saved to personal bests
	// and gallery, but does not count toward SSH Verified Hall of Fame until beaten via SSH.
	now = now.Add(2 * time.Minute)
	if err := sess.RecordRun(ctx, profile.RunEvent{
		RunID:        randRunID(t),
		CollectionID: "grand-riviera-hotel",
		CharacterID:  "chloe",
		ScoreVersion: progress.RoyalScoreVersion,
		LostHands:    40,
		LostStages:   0,
		CompletedAt:  now,
		Source:       profile.SourceDesktop, // verify desktop source also accepted for personal progress
	}); err != nil {
		t.Fatalf("chloe zero run: %v", err)
	}

	// Partial Azure Palms image (no completion, no score).
	now = now.Add(2 * time.Minute)
	if err := sess.RecordImage(ctx, profile.ImageEvent{
		CollectionID: "azure-palms-resort",
		CharacterID:  "amber",
		Image:        2,
		EarnedAt:     now,
	}); err != nil {
		t.Fatalf("amber image 2: %v", err)
	}

	// Check intermediate summary: 2/12 recorded, 8,750 total, 9 gallery images.
	sum := profile.Summarize(sess.Snapshot().Data, testCatalog())
	if sum.Collections[0].Recorded != 2 || sum.Collections[0].Score != 8750 || sum.Collections[0].Complete {
		t.Fatalf("partial Grand Riviera = %+v, want 2/12 8750 incomplete", sum.Collections[0])
	}
	if sum.GalleryEarned != 9 || sum.GalleryTotal != 144 {
		t.Fatalf("Gallery = %d/%d, want 9/144", sum.GalleryEarned, sum.GalleryTotal)
	}

	// 10 more bests of 9,000 (4 lost hands each) -> complete at 98,750.
	others := []string{"ruby", "jenny", "sophie", "vanessa", "candy", "roxanne", "tiffany", "scarlett", "victoria", "electra"}
	for _, cid := range others {
		now = now.Add(2 * time.Minute)
		if err := sess.RecordRun(ctx, profile.RunEvent{
			RunID:        randRunID(t),
			CollectionID: "grand-riviera-hotel",
			CharacterID:  cid,
			ScoreVersion: progress.RoyalScoreVersion,
			LostHands:    4, // 9,000
			LostStages:   0,
			CompletedAt:  now,
		}); err != nil {
			t.Fatalf("%s run: %v", cid, err)
		}
	}
	sum = profile.Summarize(sess.Snapshot().Data, testCatalog())
	if sum.Collections[0].Recorded != 12 || sum.Collections[0].Score != 98750 || !sum.Collections[0].Complete {
		t.Fatalf("complete Grand Riviera = %+v, want 12/12 98750 complete", sum.Collections[0])
	}

	// Replay Amy for 9,500 (2 lost hands) -> raises collection total to 99,500.
	now = now.Add(2 * time.Minute)
	if err := sess.RecordRun(ctx, profile.RunEvent{
		RunID:        randRunID(t),
		CollectionID: "grand-riviera-hotel",
		CharacterID:  "amy",
		ScoreVersion: progress.RoyalScoreVersion,
		LostHands:    2,
		LostStages:   0,
		CompletedAt:  now,
	}); err != nil {
		t.Fatalf("amy 9500 replay: %v", err)
	}

	// Close session and DB completely, then reopen from disk (AllowCreate=false).
	if err := sess.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Verify no plaintext Save Code appears anywhere in the SQLite file bytes.
	rawDB, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawDB, []byte(saveCode)) || bytes.Contains(rawDB, []byte(normCode)) {
		t.Fatal("plaintext Save Code leaked into SQLite database bytes!")
	}

	// Reopen with AllowCreate=false (production path).
	st2, err := Open(ctx, Config{
		Path:        dbPath,
		Catalog:     testCatalog(),
		AllowCreate: false,
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()

	_, _, runCount, err := st2.CountRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if runCount != 15 { // 3 amy + 1 chloe + 10 others + 1 amy 9500
		t.Fatalf("runCount = %d, want 15", runCount)
	}

	sess2 := st2.NewSession("10.0.0.2")
	defer sess2.Close()
	ch, err := sess2.PrepareRestore(ctx, strings.ToLower(strings.ReplaceAll(saveCode, "-", " ")))
	if err != nil {
		t.Fatalf("PrepareRestore: %v", err)
	}
	if ch.NeedsMerge || !ch.Snapshot.Attached || ch.Snapshot.Nickname != "NOVA_7" {
		t.Fatalf("unexpected restore result: %+v", ch)
	}
	if ch.Snapshot.LastCollectionID != "grand-riviera-hotel" || ch.Snapshot.LastCharacterID != "amy" {
		t.Fatalf("last selection = %s/%s, want grand-riviera-hotel/amy", ch.Snapshot.LastCollectionID, ch.Snapshot.LastCharacterID)
	}
	sum2 := profile.Summarize(ch.Snapshot.Data, testCatalog())
	if sum2.Collections[0].Recorded != 12 || sum2.Collections[0].Score != 99500 || !sum2.Collections[0].Complete {
		t.Fatalf("reopened Grand Riviera = %+v, want 12/12 99500 complete", sum2.Collections[0])
	}
	if sum2.Collections[1].Recorded != 0 || sum2.Collections[2].Recorded != 0 {
		t.Fatalf("other collections polluted: %+v", sum2.Collections)
	}
	if chloeBest, ok := ch.Snapshot.Data.Best("grand-riviera-hotel", "chloe"); !ok || chloeBest != 0 {
		t.Fatalf("chloe best = (%d, %v), want (0, true)", chloeBest, ok)
	}
	if amberImgs := ch.Snapshot.Data.Character("azure-palms-resort", "amber").EarnedImages; !slices.Equal(amberImgs, []int{2}) {
		t.Fatalf("amber earned images = %v, want [2]", amberImgs)
	}

	// Verify paged run history returns all 15 immutable runs across pages.
	page1, err := sess2.ListRuns(ctx, 10, time.Time{}, "")
	if err != nil || len(page1.Runs) != 10 || !page1.HasMore {
		t.Fatalf("page1 len=%d hasMore=%v err=%v", len(page1.Runs), page1.HasMore, err)
	}
	page2, err := sess2.ListRuns(ctx, 10, page1.NextBeforeTime, page1.NextBeforeRunID)
	if err != nil || len(page2.Runs) != 5 || page2.HasMore {
		t.Fatalf("page2 len=%d hasMore=%v err=%v", len(page2.Runs), page2.HasMore, err)
	}

	// Because Chloe was recorded as SourceDesktop, NOVA_7 has 11/12 SSH runs and
	// must NOT appear on the SSH Verified Hall of Fame until Chloe is beaten over SSH.
	rv, _ := st2.RosterVersion("grand-riviera-hotel")
	beforeSSH, err := st2.QueryCohortRanking(ctx, "grand-riviera-hotel", rv, progress.RoyalScoreVersion, false)
	if err != nil || len(beforeSSH) != 0 {
		t.Fatalf("desktop-only Chloe qualified for SSH Verified cohort ranking: %+v err=%v", beforeSSH, err)
	}

	// Complete Chloe over SSH with 0 points -> now all 12/12 are SSH Verified (99,500).
	now = now.Add(2 * time.Minute)
	if err := sess2.RecordRun(ctx, profile.RunEvent{
		RunID:        randRunID(t),
		CollectionID: "grand-riviera-hotel",
		CharacterID:  "chloe",
		ScoreVersion: progress.RoyalScoreVersion,
		LostHands:    40,
		LostStages:   0,
		CompletedAt:  now,
		Source:       profile.SourceSSH,
	}); err != nil {
		t.Fatalf("chloe ssh run: %v", err)
	}

	// Verify leaderboard query reproduces 99,500 when Public (default with nickname),
	// and excludes the profile after explicitly switching to Private.
	pubRank, err := st2.QueryCohortRanking(ctx, "grand-riviera-hotel", rv, progress.RoyalScoreVersion, false)
	if err != nil || len(pubRank) != 1 || pubRank[0].Rank != 1 || pubRank[0].Nickname != "NOVA_7" || pubRank[0].Total != 99500 {
		t.Fatalf("public cohort ranking = %+v err=%v", pubRank, err)
	}
	if _, err := sess2.SetVisibility(ctx, false); err != nil {
		t.Fatalf("SetVisibility(false): %v", err)
	}
	privCheck, err := st2.QueryCohortRanking(ctx, "grand-riviera-hotel", rv, progress.RoyalScoreVersion, false)
	if err != nil || len(privCheck) != 0 {
		t.Fatalf("private profile leaked to public cohort ranking: %+v err=%v", privCheck, err)
	}
	allRank, err := st2.QueryCohortRanking(ctx, "grand-riviera-hotel", rv, progress.RoyalScoreVersion, true)
	if err != nil || len(allRank) != 1 || allRank[0].Rank != 1 || allRank[0].Nickname != "NOVA_7" || allRank[0].Total != 99500 {
		t.Fatalf("cohort ranking = %+v err=%v", allRank, err)
	}
}

func TestGuestIsolationMergeCancelAndNoOverwriteBest(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")
	now := time.Unix(1750000000, 0).UTC()
	st := openTestStore(t, dbPath, &now)
	defer st.Close()

	// Guest earns rewards and disconnects -> ZERO DB rows.
	g1 := st.NewSession("10.0.0.1")
	if err := g1.RecordImage(ctx, profile.ImageEvent{CollectionID: "grand-riviera-hotel", CharacterID: "amy", Image: 2, EarnedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := g1.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "amy",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 1, CompletedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	_ = g1.Close()

	pCount, imgCount, rCount, err := st.CountRows(ctx)
	if err != nil || pCount != 0 || imgCount != 0 || rCount != 0 {
		t.Fatalf("guest left durable rows: profiles=%d images=%d runs=%d err=%v", pCount, imgCount, rCount, err)
	}

	// Create an existing profile with Amy best = 9,500.
	owner := st.NewSession("10.0.0.2")
	created, err := owner.Create(ctx, "ACE-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "amy",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 2, CompletedAt: now, // 9,500
	}); err != nil {
		t.Fatal(err)
	}
	_ = owner.Close()

	// New guest wins Amy with weaker score (8,000) and Chloe with 9,000, then restores.
	g2 := st.NewSession("10.0.0.3")
	defer g2.Close()
	now = now.Add(2 * time.Minute)
	if err := g2.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "amy",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 8, CompletedAt: now, // 8,000
	}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if err := g2.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "chloe",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 4, CompletedAt: now, // 9,000
	}); err != nil {
		t.Fatal(err)
	}

	ch, err := g2.PrepareRestore(ctx, created.SaveCode)
	if err != nil || !ch.NeedsMerge || ch.GuestWins != 2 {
		t.Fatalf("PrepareRestore = %+v err=%v, want NeedsMerge with 2 guest wins", ch, err)
	}

	// While merge confirmation is pending, profile is reserved -> second session rejected.
	other := st.NewSession("10.0.0.4")
	defer other.Close()
	if _, err := other.PrepareRestore(ctx, created.SaveCode); !errors.Is(err, profile.ErrProfileInUse) {
		t.Fatalf("concurrent restore during pending merge = %v, want ErrProfileInUse", err)
	}

	// Cancel releases reservation and keeps guest data untouched.
	if err := g2.CancelRestore(ctx, ch.Token); err != nil {
		t.Fatal(err)
	}
	if g2.Attached() || g2.GuestStats().Wins != 2 {
		t.Fatalf("CancelRestore altered guest state: attached=%v stats=%+v", g2.Attached(), g2.GuestStats())
	}

	// Retry restore and confirm merge.
	ch2, err := g2.PrepareRestore(ctx, created.SaveCode)
	if err != nil || !ch2.NeedsMerge {
		t.Fatalf("second PrepareRestore = %+v err=%v", ch2, err)
	}
	snap, err := g2.ConfirmRestore(ctx, ch2.Token)
	if err != nil {
		t.Fatalf("ConfirmRestore: %v", err)
	}
	if !snap.Attached || g2.GuestStats().HasRewards {
		t.Fatalf("ConfirmRestore did not attach/clear guest journal: attached=%v stats=%+v", snap.Attached, g2.GuestStats())
	}
	// Existing Amy best 9,500 must NOT be overwritten by weaker 8,000 guest run!
	if amyBest, _ := snap.Data.Best("grand-riviera-hotel", "amy"); amyBest != 9500 {
		t.Fatalf("amy best = %d, want 9500", amyBest)
	}
	if chloeBest, _ := snap.Data.Best("grand-riviera-hotel", "chloe"); chloeBest != 9000 {
		t.Fatalf("chloe best = %d, want 9000", chloeBest)
	}
}

func TestFaultRollbackIdempotencyAndIntegrityAlarm(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")
	now := time.Unix(1750000000, 0).UTC()

	var alarms []string
	st, err := Open(ctx, Config{
		Path:        dbPath,
		Catalog:     testCatalog(),
		AllowCreate: true,
		Now:         func() time.Time { return now },
		Alarmf:      func(f string, args ...any) { alarms = append(alarms, f) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sess := st.NewSession("10.0.0.1")
	defer sess.Close()
	if _, err := sess.Create(ctx, "FAULT"); err != nil {
		t.Fatal(err)
	}

	// 1. Inject failure AFTER run insert and BEFORE earned_images update -> full rollback.
	st.testHookAfterRunInsert = func() error { return errors.New("injected disk fault") }
	rid := randRunID(t)
	ev := profile.RunEvent{
		RunID: rid, CollectionID: "grand-riviera-hotel", CharacterID: "amy",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 2, CompletedAt: now,
	}
	if err := sess.RecordRun(ctx, ev); !errors.Is(err, profile.ErrStorageUnavailable) {
		t.Fatalf("injected fault err = %v, want ErrStorageUnavailable", err)
	}
	st.testHookAfterRunInsert = nil

	_, imgs, runs, err := st.CountRows(ctx)
	if err != nil || imgs != 0 || runs != 0 {
		t.Fatalf("partial commit leaked after fault: images=%d runs=%d err=%v", imgs, runs, err)
	}

	// 2. Retrying exact same run_id succeeds and commits atomically.
	if err := sess.RecordRun(ctx, ev); err != nil {
		t.Fatalf("retry RecordRun: %v", err)
	}
	// Duplicate delivery with identical immutable payload succeeds idempotently (still 1 row).
	if err := sess.RecordRun(ctx, ev); err != nil {
		t.Fatalf("idempotent duplicate RecordRun: %v", err)
	}
	_, imgs, runs, _ = st.CountRows(ctx)
	if imgs != 4 || runs != 1 {
		t.Fatalf("after idempotent retry: images=%d runs=%d, want 4 and 1", imgs, runs)
	}

	// 3. Reusing same run_id with modified payload MUST reject and raise integrity alarm.
	tampered := ev
	tampered.LostHands = 0
	if err := sess.RecordRun(ctx, tampered); !errors.Is(err, profile.ErrIntegrityViolation) {
		t.Fatalf("tampered run_id err = %v, want ErrIntegrityViolation", err)
	}
	if len(alarms) != 1 || st.Metrics().IntegrityAlarms != 1 {
		t.Fatalf("integrity alarm not recorded: alarms=%d metric=%d", len(alarms), st.Metrics().IntegrityAlarms)
	}
}

func TestRotationDeletionBackupReplayAndExpiryBoundary(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "profiles.sqlite")
	delLog := dbPath + ".deletions.log"
	now := time.Unix(1750000000, 0).UTC()

	st := openTestStore(t, dbPath, &now)
	defer st.Close()

	// Create profile A (will rotate and later delete) and profile B (will test expiry boundary).
	sA := st.NewSession("10.0.0.1")
	resA, err := sA.Create(ctx, "ALPHA")
	if err != nil {
		t.Fatal(err)
	}
	oldCode := resA.SaveCode

	// Rotation: cancel leaves old code active; confirm switches atomically.
	rot1, err := sA.BeginRotateCode(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := sA.CancelRotateCode(ctx, rot1.Token); err != nil {
		t.Fatal(err)
	}
	rot2, err := sA.BeginRotateCode(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := sA.ConfirmRotateCode(ctx, rot2.Token); err != nil {
		t.Fatal(err)
	}
	newCode := rot2.NewSaveCode

	// Create profile B.
	sB := st.NewSession("10.0.0.2")
	resB, err := sB.Create(ctx, "BETA")
	if err != nil {
		t.Fatal(err)
	}
	_ = sB.Close()

	// Take online backup BEFORE deleting profile A.
	backupPath := filepath.Join(dir, "backup.sqlite")
	if err := st.Backup(ctx, backupPath); err != nil {
		t.Fatalf("OnlineBackup: %v", err)
	}
	if err := VerifyDatabase(ctx, backupPath); err != nil {
		t.Fatalf("VerifyDatabase(backup): %v", err)
	}

	// Wrong code (old code!) fails deletion; right (new) code succeeds.
	if err := sA.Delete(ctx, oldCode); !errors.Is(err, profile.ErrCodeNotRecognized) {
		t.Fatalf("Delete with old code = %v, want ErrCodeNotRecognized", err)
	}
	if err := sA.Delete(ctx, newCode); err != nil {
		t.Fatalf("Delete with current code: %v", err)
	}
	if sA.Attached() {
		t.Fatal("session stayed attached after Delete")
	}
	_ = sA.Close()

	// Deletion log must contain ONLY opaque hex ID + timestamp, never Save Code or nickname.
	rawLog, err := os.ReadFile(delLog)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawLog, []byte(newCode)) || bytes.Contains(rawLog, []byte("ALPHA")) {
		t.Fatalf("deletion recovery log leaked secret/nickname: %q", string(rawLog))
	}

	// Deleted code returns ErrCodeNotRecognized (same as unknown code).
	sCheck := st.NewSession("10.0.0.3")
	if _, err := sCheck.PrepareRestore(ctx, newCode); !errors.Is(err, profile.ErrCodeNotRecognized) {
		t.Fatalf("deleted code restore = %v, want ErrCodeNotRecognized", err)
	}
	_ = sCheck.Close()

	// Restore the pre-deletion backup and replay deletion log -> ALPHA cannot resurrect!
	restoredPath := filepath.Join(dir, "restored.sqlite")
	rawBackup, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(restoredPath, rawBackup, 0o600); err != nil {
		t.Fatal(err)
	}
	replayed, err := ReplayDeletionsAndExpiry(ctx, restoredPath, delLog, now, profile.DefaultRetentionDays)
	if err != nil || replayed != 1 {
		t.Fatalf("ReplayDeletionsAndExpiry = (%d, %v), want (1, nil)", replayed, err)
	}
	restoredStore, err := Open(ctx, Config{Path: restoredPath, Catalog: testCatalog(), AllowCreate: false, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	sRestA := restoredStore.NewSession("10.0.0.4")
	if _, err := sRestA.PrepareRestore(ctx, newCode); !errors.Is(err, profile.ErrCodeNotRecognized) {
		t.Fatalf("deleted profile resurrected after backup restore! err=%v", err)
	}
	_ = sRestA.Close()
	sRestB := restoredStore.NewSession("10.0.0.5")
	if chB, err := sRestB.PrepareRestore(ctx, resB.SaveCode); err != nil || chB.Nickname != "BETA" {
		t.Fatalf("surviving profile B missing after restore: %+v err=%v", chB, err)
	}
	_ = sRestB.Close()
	_ = restoredStore.Close()

	// Exact 365-day expiry boundary with fake clock:
	// 365 days - 1 second -> still valid; exact 365 days -> expired on BOTH lookup & purge.
	justBefore := now.Add(365*24*time.Hour - time.Second)
	now = justBefore
	repBefore, err := st.PurgeExpired(ctx, PurgeOptions{DryRun: true})
	if err != nil || repBefore.Eligible != 0 {
		t.Fatalf("purge at 365d-1s = %+v err=%v, want 0 eligible", repBefore, err)
	}
	// Attach B right before cutoff while testing active-reservation exclusion!
	// Wait: attaching renews last_active_at, so let's advance to exact 365d BEFORE attaching first:
	now = time.Unix(1750000000, 0).UTC().Add(365 * 24 * time.Hour)
	sExp := st.NewSession("10.0.0.6")
	if _, err := sExp.PrepareRestore(ctx, resB.SaveCode); !errors.Is(err, profile.ErrCodeNotRecognized) {
		t.Fatalf("restore at exact 365d cutoff = %v, want ErrCodeNotRecognized", err)
	}
	_ = sExp.Close()

	// Dry-run sees 1 eligible and deletes 0.
	repDry, err := st.PurgeExpired(ctx, PurgeOptions{DryRun: true})
	if err != nil || repDry.Eligible != 1 || repDry.Deleted != 0 {
		t.Fatalf("dry-run purge = %+v err=%v, want eligible=1 deleted=0", repDry, err)
	}
	// Active purge deletes B.
	repLive, err := st.PurgeExpired(ctx, PurgeOptions{DryRun: false})
	if err != nil || repLive.Deleted != 1 {
		t.Fatalf("live purge = %+v err=%v, want deleted=1", repLive, err)
	}
}

func TestFailClosedMissingDBUnsupportedSchemaAndRosterVersioning(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	// 1. Missing DB with AllowCreate=false fails closed without creating a file.
	missingPath := filepath.Join(dir, "does-not-exist.sqlite")
	if _, err := Open(ctx, Config{Path: missingPath, Catalog: testCatalog(), AllowCreate: false}); !errors.Is(err, profile.ErrStorageUnavailable) {
		t.Fatalf("missing DB err = %v, want ErrStorageUnavailable", err)
	}
	if _, err := os.Stat(missingPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing DB open silently created file: %v", err)
	}

	// 2. Explicit InitDB creates DB, Open succeeds, display rename/reorder keeps roster_version=1,
	//    membership change bumps roster_version=2 while retaining personal bests for unchanged characters.
	dbPath := filepath.Join(dir, "roster.sqlite")
	now := time.Unix(1750000000, 0).UTC()
	if err := InitDB(ctx, Config{Path: dbPath, Catalog: testCatalog(), Now: func() time.Time { return now }}); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	st, err := Open(ctx, Config{Path: dbPath, Catalog: testCatalog(), AllowCreate: false, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if rv, _ := st.RosterVersion("grand-riviera-hotel"); rv != 1 {
		t.Fatalf("initial roster_version = %d, want 1", rv)
	}
	sess := st.NewSession("10.0.0.1")
	created, err := sess.Create(ctx, "ROSTER")
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "amy",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 2, CompletedAt: now, // 9,500
	}); err != nil {
		t.Fatal(err)
	}
	_ = sess.Close()
	_ = st.Close()

	// Reorder & rename display name -> roster_version MUST stay 1.
	reordered := profile.NewCatalog([]profile.CollectionSpec{
		{
			ID:   "grand-riviera-hotel",
			Name: "Grand Riviera Hotel (Renamed)",
			CharacterIDs: []string{
				"electra", "victoria", "scarlett", "tiffany", "roxanne", "candy",
				"vanessa", "sophie", "jenny", "ruby", "chloe", "amy",
			},
		},
	})
	st2, err := Open(ctx, Config{Path: dbPath, Catalog: reordered, AllowCreate: false, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if rv, _ := st2.RosterVersion("grand-riviera-hotel"); rv != 1 {
		t.Fatalf("reordered roster_version = %d, want 1", rv)
	}
	_ = st2.Close()

	// Add a new member -> roster_version bumps to 2, Amy's personal best 9,500 stays preserved.
	expanded := profile.NewCatalog([]profile.CollectionSpec{
		{
			ID:   "grand-riviera-hotel",
			Name: "Grand Riviera Hotel",
			CharacterIDs: []string{
				"amy", "chloe", "ruby", "jenny", "sophie", "vanessa",
				"candy", "roxanne", "tiffany", "scarlett", "victoria", "electra", "zara",
			},
		},
	})
	st3, err := Open(ctx, Config{Path: dbPath, Catalog: expanded, AllowCreate: false, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if rv, _ := st3.RosterVersion("grand-riviera-hotel"); rv != 2 {
		t.Fatalf("expanded roster_version = %d, want 2", rv)
	}
	s3 := st3.NewSession("10.0.0.2")
	ch, err := s3.PrepareRestore(ctx, created.SaveCode)
	if err != nil {
		t.Fatal(err)
	}
	if best, ok := ch.Snapshot.Data.Best("grand-riviera-hotel", "amy"); !ok || best != 9500 {
		t.Fatalf("personal best lost across roster revision: (%d, %v)", best, ok)
	}
	_ = s3.Close()

	// 3. Newer unsupported schema version fails closed without overwriting.
	if _, err := st3.db.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (99, ?)`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	_ = st3.Close()

	if _, err := Open(ctx, Config{Path: dbPath, Catalog: expanded, AllowCreate: false}); !errors.Is(err, profile.ErrSchemaUnsupported) {
		t.Fatalf("newer schema err = %v, want ErrSchemaUnsupported", err)
	}
}

func TestActiveReservationSkippedByExpiryPurgeAndCohortTies(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")
	now := time.Unix(1750000000, 0).UTC()
	st := openTestStore(t, dbPath, &now)
	defer st.Close()

	// Create 3 profiles; p1 stays actively reserved across the expiry boundary.
	s1 := st.NewSession("10.0.0.1")
	defer s1.Close()
	if _, err := s1.Create(ctx, "P1"); err != nil {
		t.Fatal(err)
	}
	s2 := st.NewSession("10.0.0.2")
	if _, err := s2.Create(ctx, "P2"); err != nil {
		t.Fatal(err)
	}
	s3 := st.NewSession("10.0.0.3")
	if _, err := s3.Create(ctx, "P3"); err != nil {
		t.Fatal(err)
	}

	// Complete Grand Riviera for all 3: P1 and P2 tie at 120,000; P3 gets 119,750.
	gr := testCatalog().Roster("grand-riviera-hotel")
	for _, cid := range gr {
		now = now.Add(2 * time.Minute)
		if err := s1.RecordRun(ctx, profile.RunEvent{RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: cid, ScoreVersion: 1, LostHands: 0, CompletedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := s2.RecordRun(ctx, profile.RunEvent{RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: cid, ScoreVersion: 1, LostHands: 0, CompletedAt: now}); err != nil {
			t.Fatal(err)
		}
		lost := 0
		if cid == "amy" {
			lost = 1
		}
		if err := s3.RecordRun(ctx, profile.RunEvent{RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: cid, ScoreVersion: 1, LostHands: lost, CompletedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	_ = s2.Close()
	_ = s3.Close()

	rv, _ := st.RosterVersion("grand-riviera-hotel")
	ranks, err := st.QueryCohortRanking(ctx, "grand-riviera-hotel", rv, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(ranks) != 3 || ranks[0].Rank != 1 || ranks[1].Rank != 1 || ranks[2].Rank != 3 {
		t.Fatalf("unexpected tie rankings: %+v", ranks)
	}

	// Advance clock to 365 days; s1 is STILL open/reserved -> purge must skip s1 and delete s2 & s3.
	now = now.Add(365 * 24 * time.Hour)
	rep, err := st.PurgeExpired(ctx, PurgeOptions{DryRun: false})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Skipped != 1 || rep.Deleted != 2 {
		t.Fatalf("purge with active reservation = %+v, want Skipped=1 Deleted=2", rep)
	}
}

func TestConcurrentRecordAndCloseIsRaceClean(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")
	now := time.Unix(1750000000, 0).UTC()
	st := openTestStore(t, dbPath, &now)
	defer st.Close()

	s := st.NewSession("10.0.0.1")
	res, err := s.Create(ctx, "RACE")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 10; i++ {
			_ = s.RecordRun(ctx, profile.RunEvent{
				RunID:        randRunID(t),
				CollectionID: "grand-riviera-hotel",
				CharacterID:  "amy",
				ScoreVersion: progress.RoyalScoreVersion,
				LostHands:    i % 4,
				CompletedAt:  now,
			})
		}
	}()
	time.Sleep(2 * time.Millisecond)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil { // idempotent second close
		t.Fatal(err)
	}
	<-done

	// Reservation MUST be released after Close so a new session can attach immediately.
	s2 := st.NewSession("10.0.0.2")
	defer s2.Close()
	if _, err := s2.PrepareRestore(ctx, res.SaveCode); err != nil {
		t.Fatalf("restore after concurrent Close failed (leaked reservation?): %v", err)
	}
}

func TestQueryPublicLeaderboardsSSHVerifiedOnly(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")
	now := time.Unix(1750000000, 0).UTC()
	st := openTestStore(t, dbPath, &now)
	defer st.Close()

	gr := testCatalog().Roster("grand-riviera-hotel")

	// 1. Desktop-only public player with perfect 120,000 -> MUST NOT appear on leaderboard.
	desk := st.NewSession("10.0.0.1")
	if _, err := desk.Create(ctx, "DESK_120"); err != nil {
		t.Fatal(err)
	}
	for _, cid := range gr {
		now = now.Add(2 * time.Minute)
		if err := desk.RecordRun(ctx, profile.RunEvent{
			RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: cid,
			ScoreVersion: progress.RoyalScoreVersion, LostHands: 0, CompletedAt: now, Source: profile.SourceDesktop,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Personal progress & gallery still save cleanly for desktop runs.
	if sum := profile.Summarize(desk.Snapshot().Data, testCatalog()); !sum.Collections[0].Complete || sum.Collections[0].Score != 120000 {
		t.Fatalf("desktop personal progress missing: %+v", sum.Collections[0])
	}
	_ = desk.Close()

	// 2. Mixed player: 11 SSH + 1 Desktop -> MUST NOT qualify for SSH Verified leaderboard.
	mixed := st.NewSession("10.0.0.2")
	if _, err := mixed.Create(ctx, "MIXED_11"); err != nil {
		t.Fatal(err)
	}
	for i, cid := range gr {
		now = now.Add(2 * time.Minute)
		src := profile.SourceSSH
		if i == len(gr)-1 {
			src = profile.SourceDesktop
		}
		if err := mixed.RecordRun(ctx, profile.RunEvent{
			RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: cid,
			ScoreVersion: progress.RoyalScoreVersion, LostHands: 0, CompletedAt: now, Source: src,
		}); err != nil {
			t.Fatal(err)
		}
	}
	_ = mixed.Close()

	// 3. SSH-verified player: 12 SSH runs at 9,000 each (108,000) + a higher Desktop run
	//    on Amy (10,000) -> MUST rank at 108,000 (Desktop run must NOT inflate Hall of Fame!).
	sshOnly := st.NewSession("10.0.0.3")
	if _, err := sshOnly.Create(ctx, "SSH_PRO"); err != nil {
		t.Fatal(err)
	}
	for _, cid := range gr {
		now = now.Add(2 * time.Minute)
		if err := sshOnly.RecordRun(ctx, profile.RunEvent{
			RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: cid,
			ScoreVersion: progress.RoyalScoreVersion, LostHands: 4, CompletedAt: now, Source: profile.SourceSSH,
		}); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(2 * time.Minute)
	if err := sshOnly.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "amy",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 0, CompletedAt: now, Source: profile.SourceDesktop,
	}); err != nil {
		t.Fatal(err)
	}
	_ = sshOnly.Close()

	cols, err := st.QueryPublicLeaderboards(ctx, progress.RoyalScoreVersion, 25)
	if err != nil {
		t.Fatal(err)
	}
	if len(cols) == 0 || len(cols[0].Entries) != 1 {
		t.Fatalf("expected exactly 1 SSH-verified entry, got %+v", cols)
	}
	if cols[0].Entries[0].Nickname != "SSH_PRO" || cols[0].Entries[0].Total != 108000 {
		t.Fatalf("unexpected leaderboard entry: %+v, want SSH_PRO at 108000", cols[0].Entries[0])
	}
}

func TestRunPacing90SecondGuardSSHBatchAndIdempotency(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")
	now := time.Unix(1750000000, 0).UTC()
	st := openTestStore(t, dbPath, &now)

	s := st.NewSession("10.0.0.1")
	created, err := s.Create(ctx, "PACED")
	if err != nil {
		t.Fatal(err)
	}

	// 1. First SSH run commits cleanly.
	run1 := profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "amy",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 1, CompletedAt: now, Source: profile.SourceSSH,
	}
	if err := s.RecordRun(ctx, run1); err != nil {
		t.Fatalf("run1: %v", err)
	}

	// 2. Idempotent duplicate retry of exact same run_id 1s later MUST succeed.
	now = now.Add(time.Second)
	if err := s.RecordRun(ctx, run1); err != nil {
		t.Fatalf("idempotent duplicate retry should never be rate-limited: %v", err)
	}

	// 3. Distinct new run at +89s total MUST be rejected with ErrRateLimited + alarm.
	alarmsBefore := st.Metrics().IntegrityAlarms
	now = now.Add(88 * time.Second) // total 89s after run1
	if err := s.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "chloe",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 0, CompletedAt: now, Source: profile.SourceSSH,
	}); !errors.Is(err, profile.ErrRateLimited) {
		t.Fatalf("run at 89s err = %v, want ErrRateLimited", err)
	}
	if st.Metrics().IntegrityAlarms <= alarmsBefore {
		t.Fatal("expected sanitized integrity alarm counter increment on pacing reject")
	}

	// 4. Disconnect + reconnect + DB restart at 89s still cannot bypass pacing!
	_ = s.Close()
	_ = st.Close()

	st2, err := Open(ctx, Config{
		Path:        dbPath,
		Catalog:     testCatalog(),
		AllowCreate: false,
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	s2 := st2.NewSession("10.0.0.2")
	defer s2.Close()
	if _, err := s2.PrepareRestore(ctx, created.SaveCode); err != nil {
		t.Fatal(err)
	}
	if err := s2.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "chloe",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 0, CompletedAt: now, Source: profile.SourceSSH,
	}); !errors.Is(err, profile.ErrRateLimited) {
		t.Fatalf("run after restart at 89s err = %v, want ErrRateLimited", err)
	}

	// 5. At exactly +90s, new run succeeds cleanly!
	now = now.Add(time.Second)
	if err := s2.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "chloe",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 0, CompletedAt: now, Source: profile.SourceSSH,
	}); err != nil {
		t.Fatalf("run at 90s failed: %v", err)
	}

	// 6. Guest SSH session also enforces 90s spacing between consecutive SSH runs.
	g := st2.NewSession("10.0.0.3")
	defer g.Close()
	if err := g.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "amy",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 0, CompletedAt: now, Source: profile.SourceSSH,
	}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second)
	if err := g.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "chloe",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 0, CompletedAt: now, Source: profile.SourceSSH,
	}); !errors.Is(err, profile.ErrRateLimited) {
		t.Fatalf("guest ssh 2nd run at 30s err = %v, want ErrRateLimited", err)
	}
	now = now.Add(60 * time.Second)
	if err := g.RecordRun(ctx, profile.RunEvent{
		RunID: randRunID(t), CollectionID: "grand-riviera-hotel", CharacterID: "chloe",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 0, CompletedAt: now, Source: profile.SourceSSH,
	}); err != nil {
		t.Fatalf("guest ssh 2nd run at 90s failed: %v", err)
	}
}
