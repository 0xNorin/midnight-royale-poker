package remote

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"midnight-royale/internal/profile"
	profilesqlite "midnight-royale/internal/profile/sqlite"
	"midnight-royale/internal/profileapi"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/ui"
)

func testRunID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:])
}

func TestDesktopAutoSyncOfflineOutboxAndReinstallRestore(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")
	st, err := profilesqlite.Open(ctx, profilesqlite.Config{
		Path:            dbPath,
		DeletionLogPath: dbPath + ".deletions.log",
		Catalog:         ui.ProfileCatalog(),
		AllowCreate:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	api, err := profileapi.Start(st, profileapi.Options{Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Installed desktop PC #1 starts automatically -> creates local Save Code (0600) with zero popups!
	pc1Dir := t.TempDir()
	desk1 := NewSession(Config{ServerURL: api.BaseURL(), DataDir: pc1Dir})
	if err := desk1.SyncNow(ctx); err != nil {
		t.Fatalf("initial desktop auto-sync: %v", err)
	}
	code := desk1.LocalSaveCode()
	if code == "" || !desk1.Attached() || !desk1.Snapshot().CanRevealLocalCode {
		t.Fatalf("desktop did not auto-attach with revealable local code: code=%q attached=%v", code, desk1.Attached())
	}
	info, err := os.Stat(filepath.Join(pc1Dir, codeFilename))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("local Save Code file permissions = %v err=%v, want 0600", info, err)
	}

	// Rename & opt in to High Scores on PC #1.
	if _, err := desk1.Rename(ctx, "DESK_64"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, err := desk1.SetVisibility(ctx, true); err != nil {
		t.Fatalf("SetVisibility: %v", err)
	}

	// 2. Simulate going OFFLINE (shut down API temporarily): player wins a run -> saved quietly in outbox!
	_ = api.Shutdown(ctx)
	offlineRunID := testRunID(t)
	if err := desk1.RecordRun(ctx, profile.RunEvent{
		RunID:        offlineRunID,
		CollectionID: progress.GrandRivieraHotel,
		CharacterID:  "amy",
		ScoreVersion: progress.RoyalScoreVersion,
		LostHands:    1, // 9,750
		CompletedAt:  time.Now().UTC(),
	}); err != nil {
		t.Fatalf("offline RecordRun must not fail desktop play: %v", err)
	}
	_ = desk1.Close()

	// 3. Server comes back online; PC #1 relaunches -> automatically flushes offline outbox!
	api2, err := profileapi.Start(st, profileapi.Options{Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer api2.Shutdown(ctx)

	desk1Reloaded := NewSession(Config{ServerURL: api2.BaseURL(), DataDir: pc1Dir})
	defer desk1Reloaded.Close()
	if err := desk1Reloaded.SyncNow(ctx); err != nil {
		t.Fatalf("relaunch outbox flush failed: %v", err)
	}
	if best, ok := desk1Reloaded.Snapshot().Data.Best(progress.GrandRivieraHotel, "amy"); !ok || best != 9750 {
		t.Fatalf("offline queued run not flushed to server: best=%d ok=%v", best, ok)
	}

	// 4. Reinstalled PC #2 (clean directory!) pastes ONLY the Save Code -> restores everything automatically!
	pc2Dir := t.TempDir()
	desk2 := NewSession(Config{ServerURL: api2.BaseURL(), DataDir: pc2Dir})
	defer desk2.Close()
	ch, err := desk2.PrepareRestore(ctx, code)
	if err != nil {
		t.Fatalf("PC #2 restore with Save Code: %v", err)
	}
	if ch.Nickname != "DESK_64" || !ch.Snapshot.Public {
		t.Fatalf("PC #2 restored metadata mismatch: %+v", ch)
	}
	if best, ok := ch.Snapshot.Data.Best(progress.GrandRivieraHotel, "amy"); !ok || best != 9750 {
		t.Fatalf("PC #2 restored score = (%d, %v), want (9750, true)", best, ok)
	}
	// Verify PC #2 persisted the Save Code locally so next launch is automatic.
	if desk2.LocalSaveCode() != code {
		t.Fatalf("PC #2 did not save restored code locally: %q != %q", desk2.LocalSaveCode(), code)
	}
}
