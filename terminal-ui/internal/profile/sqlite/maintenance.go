package sqlite

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	msqlite "modernc.org/sqlite"

	"midnight-royale/internal/profile"
)

// PurgeOptions controls bounded inactivity expiry sweeps.
type PurgeOptions struct {
	DryRun bool
	Limit  int // bounded batch size per sweep (defaults to 500)
}

// PurgeReport summarizes one inactivity expiry sweep.
type PurgeReport struct {
	CutoffUnix int64
	Eligible   int
	Deleted    int
	Skipped    int // active reservations excluded
	DryRun     bool
}

// PurgeExpired scans for inactive profiles strictly using the same clock and
// exact cutoff as Save Code lookup (last_active_at <= now - RetentionDays),
// excluding every currently reserved live session.
func (s *Store) PurgeExpired(ctx context.Context, opts PurgeOptions) (PurgeReport, error) {
	if opts.Limit <= 0 {
		opts.Limit = 500
	}
	now := s.nowUTC()
	cutoff := s.expiryCutoff(now)
	report := PurgeReport{
		CutoffUnix: cutoff,
		DryRun:     opts.DryRun,
	}

	err := s.withReadLock(ctx, func(wctx context.Context) error {
		tx, err := s.db.BeginTx(wctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		rows, err := tx.QueryContext(wctx, `
			SELECT id FROM profiles
			WHERE last_active_at <= ?
			ORDER BY last_active_at ASC
			LIMIT ?`, cutoff, opts.Limit)
		if err != nil {
			return err
		}
		var candidates [][]byte
		for rows.Next() {
			var id []byte
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return err
			}
			candidates = append(candidates, append([]byte(nil), id...))
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()

		for _, id := range candidates {
			hx := hex.EncodeToString(id)
			if s.reservations.IsReserved(hx) {
				report.Skipped++
				continue
			}
			report.Eligible++
			if opts.DryRun {
				continue
			}
			res, err := tx.ExecContext(wctx, `DELETE FROM profiles WHERE id = ? AND last_active_at <= ?`, id, cutoff)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				report.Deleted++
			}
		}
		return tx.Commit()
	})
	return report, err
}

// Backup writes a transactionally consistent snapshot of the live SQLite
// database to dstPath using SQLite's online backup API. It never copies raw
// live files directly and never holds the gameplay write mutex across the whole
// copy (uses an independent read connection stepped in small page batches).
func (s *Store) Backup(ctx context.Context, dstPath string) error {
	if !s.Available() {
		return profile.ErrStorageUnavailable
	}
	return OnlineBackup(ctx, s.cfg.Path, dstPath)
}

// OnlineBackup creates a consistent SQLite online backup from srcPath to
// dstPath using sqlite3_backup_step in bounded chunks, then verifies the backup.
func OnlineBackup(ctx context.Context, srcPath, dstPath string) error {
	if strings.TrimSpace(srcPath) == "" || strings.TrimSpace(dstPath) == "" {
		return errors.New("profile/sqlite: backup paths must not be empty")
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return fmt.Errorf("profile/sqlite: create backup dir: %w", err)
	}
	tmpDst := dstPath + ".tmp"
	_ = os.Remove(tmpDst)
	if f, err := os.OpenFile(tmpDst, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600); err == nil {
		_ = f.Close()
	} else {
		return fmt.Errorf("profile/sqlite: create temp backup: %w", err)
	}
	defer func() {
		if _, err := os.Stat(tmpDst); err == nil {
			_ = os.Remove(tmpDst)
		}
	}()

	srcDB, err := openRawDB(srcPath, true)
	if err != nil {
		return err
	}
	defer srcDB.Close()

	conn, err := srcDB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("profile/sqlite: acquire backup conn: %w", err)
	}
	defer conn.Close()

	type backuper interface {
		NewBackup(string) (*msqlite.Backup, error)
	}

	err = conn.Raw(func(driverConn any) error {
		b, ok := driverConn.(backuper)
		if !ok {
			return errors.New("profile/sqlite: driver connection does not support online backup")
		}
		bck, err := b.NewBackup(tmpDst)
		if err != nil {
			return fmt.Errorf("profile/sqlite: init backup: %w", err)
		}
		for {
			if err := ctx.Err(); err != nil {
				_ = bck.Finish()
				return err
			}
			more, stepErr := bck.Step(100)
			if stepErr != nil {
				_ = bck.Finish()
				return fmt.Errorf("profile/sqlite: backup step: %w", stepErr)
			}
			if !more {
				break
			}
		}
		return bck.Finish()
	})
	if err != nil {
		return err
	}

	if err := os.Chmod(tmpDst, 0o600); err != nil {
		return fmt.Errorf("profile/sqlite: chmod backup: %w", err)
	}
	if err := VerifyDatabase(ctx, tmpDst); err != nil {
		return fmt.Errorf("profile/sqlite: backup verification failed: %w", err)
	}
	if err := os.Rename(tmpDst, dstPath); err != nil {
		return fmt.Errorf("profile/sqlite: finalize backup: %w", err)
	}
	return nil
}

// VerifyDatabase runs PRAGMA integrity_check and PRAGMA foreign_key_check on
// path and returns an error if any inconsistency is reported.
func VerifyDatabase(ctx context.Context, path string) error {
	db, err := openRawDB(path, true)
	if err != nil {
		return err
	}
	defer db.Close()

	var integrity string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return fmt.Errorf("profile/sqlite: integrity_check: %w", err)
	}
	if integrity != "ok" {
		return fmt.Errorf("profile/sqlite: integrity_check failed: %s", integrity)
	}

	rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("profile/sqlite: foreign_key_check: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("profile/sqlite: foreign_key_check found orphaned rows")
	}
	return rows.Err()
}

// AppendDeletionMarker records only the minimum opaque 16-byte profile ID and
// UTC Unix deletion timestamp in a separate protected recovery log (0600) so
// deleted accounts cannot resurrect after restoring a backup.
func AppendDeletionMarker(logPath string, profileID []byte, deletedAt time.Time) error {
	if len(profileID) != 16 {
		return errors.New("profile/sqlite: invalid profile id length for deletion log")
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	line := fmt.Sprintf("%s %d\n", hex.EncodeToString(profileID), deletedAt.UTC().Unix())
	_, writeErr := f.WriteString(line)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	return errors.Join(writeErr, closeErr)
}

// ReplayDeletionsAndExpiry applies the separate deletion recovery log and
// inactivity expiry cutoff onto a restored database before serving traffic,
// ensuring deleted or expired profiles cannot return from backup.
func ReplayDeletionsAndExpiry(ctx context.Context, dbPath, deletionLogPath string, now time.Time, retentionDays int) (deleted int, err error) {
	if retentionDays <= 0 {
		retentionDays = profile.DefaultRetentionDays
	}
	var ids [][]byte
	if deletionLogPath != "" {
		f, openErr := os.Open(deletionLogPath)
		if openErr != nil && !errors.Is(openErr, os.ErrNotExist) {
			return 0, fmt.Errorf("profile/sqlite: open deletion log: %w", openErr)
		}
		if f != nil {
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				fields := strings.Fields(sc.Text())
				if len(fields) < 1 {
					continue
				}
				b, decErr := hex.DecodeString(fields[0])
				if decErr != nil || len(b) != 16 {
					continue
				}
				ids = append(ids, b)
			}
			scanErr := sc.Err()
			_ = f.Close()
			if scanErr != nil {
				return 0, fmt.Errorf("profile/sqlite: read deletion log: %w", scanErr)
			}
		}
	}

	db, err := openRawDB(dbPath, false)
	if err != nil {
		return 0, err
	}
	defer db.Close()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	for _, id := range ids {
		res, err := tx.ExecContext(ctx, `DELETE FROM profiles WHERE id = ?`, id)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deleted += int(n)
		}
	}

	cutoff := now.UTC().Add(-time.Duration(retentionDays) * 24 * time.Hour).Unix()
	res, err := tx.ExecContext(ctx, `DELETE FROM profiles WHERE last_active_at <= ?`, cutoff)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		deleted += int(n)
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

// PruneDeletionLog rewrites logPath keeping only deletion markers newer than
// horizonDays (e.g. 30 days, matching the encrypted backup retention window).
func PruneDeletionLog(logPath string, now time.Time, horizonDays int) error {
	if horizonDays <= 0 {
		horizonDays = 30
	}
	f, err := os.Open(logPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	cutoff := now.UTC().Add(-time.Duration(horizonDays) * 24 * time.Hour).Unix()
	var kept []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 {
			continue
		}
		ts, parseErr := strconv.ParseInt(fields[1], 10, 64)
		if parseErr != nil {
			continue
		}
		if ts > cutoff {
			kept = append(kept, fields[0]+" "+fields[1])
		}
	}
	scanErr := sc.Err()
	_ = f.Close()
	if scanErr != nil {
		return scanErr
	}

	tmp := logPath + ".tmp"
	payload := strings.Join(kept, "\n")
	if len(kept) > 0 {
		payload += "\n"
	}
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := out.WriteString(payload)
	if writeErr == nil {
		writeErr = out.Sync()
	}
	closeErr := out.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		return errors.Join(writeErr, closeErr)
	}
	return os.Rename(tmp, logPath)
}

// CohortRankingEntry represents one completed-collection cohort ranking row
// computed strictly from runs intersected with one exact roster_version and
// score_version. Never exposes code, digest, internal ID, gallery, or history.
type CohortRankingEntry struct {
	Rank     int    `json:"rank"`
	Nickname string `json:"nickname"`
	Total    int    `json:"total"`
}

// CollectionLeaderboard summarizes one collection's active public cohort
// ranking for the read-only High Scores API.
type CollectionLeaderboard struct {
	ID            string               `json:"id"`
	Name          string               `json:"name"`
	RosterVersion int                  `json:"roster_version"`
	RosterSize    int                  `json:"roster_size"`
	MaxScore      int                  `json:"max_score"`
	Entries       []CohortRankingEntry `json:"entries"`
}

// QueryPublicLeaderboards returns the current public SSH-verified cohort high
// scores for every collection in Catalog, capped to topN entries per collection.
func (s *Store) QueryPublicLeaderboards(ctx context.Context, scoreVersion, topN int) ([]CollectionLeaderboard, error) {
	if topN <= 0 {
		topN = 25
	}
	cols := s.catalog.Collections()
	out := make([]CollectionLeaderboard, 0, len(cols))
	for _, col := range cols {
		rv, ok := s.RosterVersion(col.ID)
		if !ok || len(col.CharacterIDs) == 0 {
			continue
		}
		entries, err := s.QueryCohortRanking(ctx, col.ID, rv, scoreVersion, false)
		if err != nil {
			return nil, err
		}
		if len(entries) > topN {
			entries = entries[:topN]
		}
		if entries == nil {
			entries = []CohortRankingEntry{}
		}
		for i := range entries {
			if entries[i].Nickname == "" {
				entries[i].Nickname = "PLAYER"
			}
		}
		out = append(out, CollectionLeaderboard{
			ID:            col.ID,
			Name:          col.Name,
			RosterVersion: rv,
			RosterSize:    len(col.CharacterIDs),
			MaxScore:      len(col.CharacterIDs) * 10000,
			Entries:       entries,
		})
	}
	return out, nil
}

// QueryCohortRanking evaluates the Hall of Fame leaderboard query for one
// collection, roster version, and score version:
//   - restricts to server-authoritative Wish SSH runs (r.source = 'ssh')
//   - intersects runs with roster_members
//   - takes MAX(score) per (profile_id, character_id)
//   - requires a nonempty roster and a result for every distinct member (0 counts)
//   - ranks equal totals equally (standard competition ranking: 1, 1, 3)
//   - returns ONLY rank, sanitized display nickname, and total (no secret/digest/id).
func (s *Store) QueryCohortRanking(ctx context.Context, collectionID string, rosterVersion, scoreVersion int, includePrivate bool) ([]CohortRankingEntry, error) {
	var out []CohortRankingEntry
	err := s.withReadLock(ctx, func(wctx context.Context) error {
		visFilter := "p.visibility = 'public'"
		if includePrivate {
			visFilter = "1 = 1"
		}
		query := fmt.Sprintf(`
			WITH roster AS (
				SELECT character_id FROM roster_members
				WHERE collection_id = ? AND roster_version = ?
			),
			roster_size AS (
				SELECT COUNT(*) AS n FROM roster
			),
			bests AS (
				SELECT r.profile_id, r.character_id, MAX(r.score) AS best_score
				FROM runs r
				INNER JOIN roster rm ON rm.character_id = r.character_id
				WHERE r.collection_id = ? AND r.roster_version = ? AND r.score_version = ? AND r.source = ?
				GROUP BY r.profile_id, r.character_id
			),
			totals AS (
				SELECT b.profile_id, SUM(b.best_score) AS total_score, COUNT(*) AS recorded
				FROM bests b
				GROUP BY b.profile_id
				HAVING recorded = (SELECT n FROM roster_size) AND recorded > 0
			)
			SELECT COALESCE(p.nickname, ''), t.total_score
			FROM totals t
			INNER JOIN profiles p ON p.id = t.profile_id
			WHERE %s
			ORDER BY t.total_score DESC, COALESCE(p.nickname, '') ASC`, visFilter)

		rows, err := s.db.QueryContext(wctx, query, collectionID, rosterVersion, collectionID, rosterVersion, scoreVersion, profile.SourceSSH)
		if err != nil {
			return err
		}
		defer rows.Close()

		pos := 0
		lastRank := 0
		lastTotal := -1
		for rows.Next() {
			var rawNick string
			var total int
			if err := rows.Scan(&rawNick, &total); err != nil {
				return err
			}
			pos++
			rank := pos
			if pos > 1 && total == lastTotal {
				rank = lastRank
			}
			lastRank = rank
			lastTotal = total
			out = append(out, CohortRankingEntry{
				Rank:     rank,
				Nickname: profile.SanitizeNicknameForRender(rawNick),
				Total:    total,
			})
		}
		return rows.Err()
	})
	return out, err
}

// CountRows returns table row counts for tests and operational telemetry.
func (s *Store) CountRows(ctx context.Context) (profiles, earnedImages, runs int, err error) {
	err = s.withReadLock(ctx, func(wctx context.Context) error {
		if err := s.db.QueryRowContext(wctx, `SELECT COUNT(*) FROM profiles`).Scan(&profiles); err != nil {
			return err
		}
		if err := s.db.QueryRowContext(wctx, `SELECT COUNT(*) FROM earned_images`).Scan(&earnedImages); err != nil {
			return err
		}
		if err := s.db.QueryRowContext(wctx, `SELECT COUNT(*) FROM runs`).Scan(&runs); err != nil {
			return err
		}
		return nil
	})
	return profiles, earnedImages, runs, err
}
