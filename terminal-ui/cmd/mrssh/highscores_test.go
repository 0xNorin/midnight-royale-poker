package main

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"midnight-royale/internal/profile"
	profilesqlite "midnight-royale/internal/profile/sqlite"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/ui"
)

func TestSQLiteHighScoresAdapterReturnsPublicTopTen(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "profiles.db")
	now := time.Unix(1750000000, 0).UTC()
	st, err := profilesqlite.Open(ctx, profilesqlite.Config{
		Path:        dbPath,
		Catalog:     ui.ProfileCatalog(),
		AllowCreate: true,
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// Seed one completed public SSH profile and one completed public desktop profile.
	sess := st.NewSession("127.0.0.1")
	defer sess.Close()
	if _, err := sess.Create(ctx, "NORIN"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := sess.SetVisibility(ctx, true); err != nil {
		t.Fatalf("SetVisibility: %v", err)
	}
	deskSess := st.NewSession("127.0.0.2")
	defer deskSess.Close()
	if _, err := deskSess.Create(ctx, "DESK_99"); err != nil {
		t.Fatalf("Create desktop: %v", err)
	}
	if _, err := deskSess.SetVisibility(ctx, true); err != nil {
		t.Fatalf("SetVisibility desktop: %v", err)
	}
	var grChars []string
	for _, ch := range ui.ShippedCharacters() {
		if ch.Collection == ui.CollectionGrandRivieraHotel {
			grChars = append(grChars, ch.ID)
		}
	}
	for i, charID := range grChars {
		now = now.Add(2 * time.Minute)
		if err := sess.RecordRun(ctx, profile.RunEvent{
			RunID:        fmt.Sprintf("%032x", i+1),
			CollectionID: string(ui.CollectionGrandRivieraHotel),
			CharacterID:  charID,
			ScoreVersion: progress.RoyalScoreVersion,
			LostHands:    1,
			CompletedAt:  now,
			Source:       profile.SourceSSH,
		}); err != nil {
			t.Fatalf("RecordRun(%s): %v", charID, err)
		}
		if err := deskSess.RecordRun(ctx, profile.RunEvent{
			RunID:        fmt.Sprintf("%032x", 1000+i+1),
			CollectionID: string(ui.CollectionGrandRivieraHotel),
			CharacterID:  charID,
			ScoreVersion: progress.RoyalScoreVersion,
			LostHands:    0,
			CompletedAt:  now,
			Source:       profile.SourceDesktop,
		}); err != nil {
			t.Fatalf("desktop RecordRun(%s): %v", charID, err)
		}
	}

	adapter := newSQLiteHighScoresAdapter(st)
	res, err := adapter.FetchHighScores(ctx)
	if err != nil {
		t.Fatalf("FetchHighScores: %v", err)
	}
	board, ok := res.Collections[ui.CollectionGrandRivieraHotel]
	if !ok {
		t.Fatal("Grand Riviera board missing")
	}
	if len(board.Entries) != 1 {
		t.Fatalf("Grand Riviera entries = %d, want 1 (SSH Verified only)", len(board.Entries))
	}
	if board.Entries[0].Nickname != "NORIN" || board.Entries[0].Rank != 1 || board.Entries[0].Total <= 0 {
		t.Fatalf("unexpected top entry: %+v", board.Entries[0])
	}
}
