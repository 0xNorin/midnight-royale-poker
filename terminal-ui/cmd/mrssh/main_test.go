package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMrsshProfileCLIFlagsAndIndependentInfoFlags(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "profiles.sqlite")
	backupPath := filepath.Join(dir, "backup.sqlite")

	// 1. -version, -build-info, -validate-assets must work even when MR_PROFILE_DB
	//    points to a missing database (never creating or reading DB).
	t.Setenv("MR_PROFILE_DB", dbPath)
	if err := run([]string{"-version"}); err != nil {
		t.Fatalf("-version failed with missing MR_PROFILE_DB: %v", err)
	}
	if err := run([]string{"-build-info"}); err != nil {
		t.Fatalf("-build-info failed with missing MR_PROFILE_DB: %v", err)
	}
	if err := run([]string{"-validate-assets"}); err != nil {
		t.Fatalf("-validate-assets failed with missing MR_PROFILE_DB: %v", err)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("info flags unexpectedly created MR_PROFILE_DB: %v", err)
	}

	// 2. Explicit -init-profile-db creates and migrates the database.
	if err := run([]string{"-init-profile-db"}); err != nil {
		t.Fatalf("-init-profile-db: %v", err)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("initialized DB missing: %v", err)
	}

	// 3. Online backup + verification works cleanly.
	if err := run([]string{"-backup-profile-db", backupPath}); err != nil {
		t.Fatalf("-backup-profile-db: %v", err)
	}
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("backup DB missing: %v", err)
	}

	// 4. Dry-run expiry purge runs cleanly.
	if err := run([]string{"-purge-expired-profiles", "-purge-dry-run=true"}); err != nil {
		t.Fatalf("-purge-expired-profiles: %v", err)
	}

	// 5. Restore rehearsal deletion/expiry replay + integrity verification works cleanly.
	t.Setenv("MR_PROFILE_DB", backupPath)
	t.Setenv("MR_PROFILE_DELETION_LOG", dbPath+".deletions.log")
	if err := run([]string{"-replay-profile-deletions"}); err != nil {
		t.Fatalf("-replay-profile-deletions: %v", err)
	}
}
