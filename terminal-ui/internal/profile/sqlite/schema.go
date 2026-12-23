// Package sqlite implements Midnight Royale's server-side SQLite player
// profile store behind the internal/profile interfaces. It uses modernc.org/sqlite
// (pure Go, CGO_ENABLED=0, zero purego dependency) and is imported exclusively
// by the SSH server binary, never by the offline desktop client.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"midnight-royale/internal/profile"
)

// CurrentSchemaVersion is the SQLite database schema version, independent of
// progress.CurrentVersion and progress.RoyalScoreVersion.
const CurrentSchemaVersion = 1

type migration struct {
	version int
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		sql: `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version    INTEGER PRIMARY KEY,
	applied_at INTEGER NOT NULL
) STRICT;

CREATE TABLE profiles (
	id                 BLOB PRIMARY KEY CHECK (length(id) = 16),
	code_digest        BLOB NOT NULL UNIQUE CHECK (length(code_digest) = 32),
	nickname           TEXT CHECK (nickname IS NULL OR (length(nickname) BETWEEN 1 AND 8)),
	visibility         TEXT NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'public')),
	created_at         INTEGER NOT NULL,
	last_active_at     INTEGER NOT NULL,
	last_collection_id TEXT,
	last_character_id  TEXT
) STRICT;

CREATE INDEX idx_profiles_last_active_at ON profiles (last_active_at);

CREATE TABLE roster_members (
	collection_id  TEXT NOT NULL,
	roster_version INTEGER NOT NULL CHECK (roster_version >= 1),
	character_id   TEXT NOT NULL,
	PRIMARY KEY (collection_id, roster_version, character_id)
) STRICT;

CREATE TABLE earned_images (
	profile_id    BLOB NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	collection_id TEXT NOT NULL,
	character_id  TEXT NOT NULL,
	image         INTEGER NOT NULL CHECK (image BETWEEN 2 AND 5),
	earned_at     INTEGER NOT NULL,
	PRIMARY KEY (profile_id, collection_id, character_id, image)
) STRICT;

CREATE TABLE runs (
	run_id         BLOB PRIMARY KEY CHECK (length(run_id) = 16),
	profile_id     BLOB NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
	collection_id  TEXT NOT NULL,
	character_id   TEXT NOT NULL,
	score_version  INTEGER NOT NULL CHECK (score_version >= 1),
	roster_version INTEGER NOT NULL CHECK (roster_version >= 1),
	lost_hands     INTEGER NOT NULL CHECK (lost_hands >= 0 AND lost_hands <= 100000),
	lost_stages    INTEGER NOT NULL CHECK (lost_stages >= 0 AND lost_stages <= 10000),
	score          INTEGER NOT NULL CHECK (score >= 0 AND score <= 10000 AND (score_version != 1 OR score % 250 = 0)),
	source         TEXT NOT NULL DEFAULT 'ssh' CHECK (source IN ('ssh', 'desktop')),
	completed_at   INTEGER NOT NULL,
	FOREIGN KEY (collection_id, roster_version, character_id)
		REFERENCES roster_members(collection_id, roster_version, character_id)
) STRICT;

CREATE INDEX idx_runs_profile_best ON runs (profile_id, score_version, collection_id, character_id, score DESC);
CREATE INDEX idx_runs_profile_history ON runs (profile_id, completed_at DESC, run_id);
`,
	},
}

func buildDSN(path string, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	if !readOnly {
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous(FULL)")
		q.Set("_txlock", "immediate")
	} else {
		q.Set("mode", "ro")
	}
	u := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(path),
		RawQuery: q.Encode(),
	}
	return u.String()
}

func openRawDB(path string, readOnly bool) (*sql.DB, error) {
	db, err := sql.Open("sqlite", buildDSN(path, readOnly))
	if err != nil {
		return nil, fmt.Errorf("profile/sqlite: open: %w", err)
	}
	// Single serialized writer connection per process as planned; short
	// transactions avoid SQLITE_BUSY storms and simplify backpressure metrics.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return db, nil
}

func currentSchemaVersion(ctx context.Context, db *sql.DB) (int, bool, error) {
	var name string
	err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	var maxVer sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&maxVer); err != nil {
		return 0, false, err
	}
	if !maxVer.Valid {
		return 0, true, nil
	}
	return int(maxVer.Int64), true, nil
}

func applyMigrations(ctx context.Context, db *sql.DB, now time.Time) error {
	ver, _, err := currentSchemaVersion(ctx, db)
	if err != nil {
		return fmt.Errorf("profile/sqlite: read schema version: %w", err)
	}
	if ver > CurrentSchemaVersion {
		return fmt.Errorf("%w: database version %d exceeds supported version %d", profile.ErrSchemaUnsupported, ver, CurrentSchemaVersion)
	}
	for _, m := range migrations {
		if m.version <= ver {
			continue
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("profile/sqlite: begin migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("profile/sqlite: apply migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, m.version, now.UTC().Unix()); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("profile/sqlite: record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("profile/sqlite: commit migration %d: %w", m.version, err)
		}
	}
	return nil
}

// ensureCatalogRosters reconciles the immutable catalog membership against
// roster_members. Display renames or reorders preserve the existing
// roster_version; adding or removing a character starts the next version.
func ensureCatalogRosters(ctx context.Context, db *sql.DB, catalog profile.Catalog) (map[string]int, error) {
	cols := catalog.Collections()
	versions := make(map[string]int, len(cols))

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("profile/sqlite: begin roster sync: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, col := range cols {
		want := catalog.SortedMembers(col.ID)
		if len(want) == 0 {
			continue
		}
		var maxVer sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT MAX(roster_version) FROM roster_members WHERE collection_id = ?`, col.ID).Scan(&maxVer); err != nil {
			return nil, fmt.Errorf("profile/sqlite: query roster version for %s: %w", col.ID, err)
		}
		if maxVer.Valid && maxVer.Int64 >= 1 {
			latest := int(maxVer.Int64)
			rows, err := tx.QueryContext(ctx, `SELECT character_id FROM roster_members WHERE collection_id = ? AND roster_version = ? ORDER BY character_id`, col.ID, latest)
			if err != nil {
				return nil, fmt.Errorf("profile/sqlite: query roster members for %s: %w", col.ID, err)
			}
			var existing []string
			for rows.Next() {
				var cid string
				if err := rows.Scan(&cid); err != nil {
					_ = rows.Close()
					return nil, err
				}
				existing = append(existing, cid)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return nil, err
			}
			_ = rows.Close()

			if slices.Equal(existing, want) {
				versions[col.ID] = latest
				continue
			}
			nextVer := latest + 1
			for _, cid := range want {
				if _, err := tx.ExecContext(ctx, `INSERT INTO roster_members (collection_id, roster_version, character_id) VALUES (?, ?, ?)`, col.ID, nextVer, cid); err != nil {
					return nil, fmt.Errorf("profile/sqlite: insert roster v%d for %s: %w", nextVer, col.ID, err)
				}
			}
			versions[col.ID] = nextVer
			continue
		}
		// Initial snapshot: roster_version = 1.
		for _, cid := range want {
			if _, err := tx.ExecContext(ctx, `INSERT INTO roster_members (collection_id, roster_version, character_id) VALUES (?, 1, ?)`, col.ID, cid); err != nil {
				return nil, fmt.Errorf("profile/sqlite: insert initial roster for %s: %w", col.ID, err)
			}
		}
		versions[col.ID] = 1
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("profile/sqlite: commit roster sync: %w", err)
	}
	return versions, nil
}

// InitDB performs the explicit one-time database creation/migration operation.
// Runtime server startup uses Open (with AllowCreate=false) so a missing
// previously initialized database never silently creates a fresh empty world.
func InitDB(ctx context.Context, cfg Config) error {
	if strings.TrimSpace(cfg.Path) == "" {
		return fmt.Errorf("%w: empty database path", profile.ErrStorageUnavailable)
	}
	dir := filepath.Dir(cfg.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("%w: create db dir: %v", profile.ErrStorageUnavailable, err)
	}
	// Pre-create file with strict 0600 permissions if absent so SQLite never
	// creates a world-readable database regardless of process umask.
	if _, err := os.Stat(cfg.Path); errors.Is(err, os.ErrNotExist) {
		f, err := os.OpenFile(cfg.Path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err != nil && !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: create db file: %v", profile.ErrStorageUnavailable, err)
		}
		if f != nil {
			_ = f.Close()
		}
	}
	db, err := openRawDB(cfg.Path, false)
	if err != nil {
		return err
	}
	defer db.Close()

	now := time.Now().UTC()
	if cfg.Now != nil {
		now = cfg.Now().UTC()
	}
	if err := applyMigrations(ctx, db, now); err != nil {
		return err
	}
	if len(cfg.Catalog.Collections()) > 0 {
		if _, err := ensureCatalogRosters(ctx, db, cfg.Catalog); err != nil {
			return err
		}
	}
	return nil
}
