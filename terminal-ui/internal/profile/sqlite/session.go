package sqlite

import (
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"midnight-royale/internal/profile"
	"midnight-royale/internal/progress"
)

type pendingRestore struct {
	token     string
	profileID []byte
	profileHx string
	digest    [32]byte
	formatted string
	nickname  string
}

type pendingRotate struct {
	token     string
	formatted string
	digest    [32]byte
}

type pendingCreate struct {
	profileID []byte
	profileHx string
	formatted string
	digest    [32]byte
	nickname  string
}

// Session is one isolated per-connection profile handle backed by Store.
// All operations serialize under opMu so Close drains any in-flight write
// cleanly before releasing reservations.
type Session struct {
	store     *Store
	sessionID string
	remoteIP  string
	journal   *profile.GuestJournal

	opMu              sync.Mutex
	closed            bool
	attached          bool
	profileID         []byte
	profileHx         string
	digest            [32]byte
	activeCode        string // live in-memory lowercase Profile ID for Copy SSH / Show ID; never persisted in DB
	snapshot          profile.Snapshot
	lastGuestSSHRunAt time.Time

	pendingRestore *pendingRestore
	pendingRotate  *pendingRotate
	pendingCreate  *pendingCreate
}

func (s *Session) Available() bool    { return s.store.Available() }
func (s *Session) RetentionDays() int { return s.store.RetentionDays() }

func (s *Session) Attached() bool {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.attached
}

func (s *Session) Snapshot() profile.Snapshot {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if !s.attached {
		return profile.Snapshot{
			Attached:      false,
			Data:          progress.NewData(),
			RetentionDays: s.store.RetentionDays(),
		}
	}
	snap := s.snapshot.Clone()
	snap.CanRevealLocalCode = s.activeCode != ""
	return snap
}

func (s *Session) GuestStats() profile.GuestStats {
	return s.journal.Stats()
}

// Create validates nickname, reserves a new profile, inserts its Save Code
// digest, imports all eligible guest rewards in one atomic transaction, and
// returns the formatted Save Code once upon commit.
func (s *Session) Create(ctx context.Context, rawNickname string) (profile.CreateResult, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.CreateResult{}, profile.ErrSessionClosed
	}
	if s.attached {
		return profile.CreateResult{}, profile.ErrAlreadyAttached
	}
	if !s.store.Available() {
		return profile.CreateResult{}, profile.ErrStorageUnavailable
	}
	nick, err := profile.NormalizeNickname(rawNickname)
	if err != nil {
		return profile.CreateResult{}, err
	}
	if err := s.store.limiter.AllowCreate(s.remoteIP); err != nil {
		return profile.CreateResult{}, err
	}

	// Cancel any dangling restore reservation before creating a brand-new profile.
	s.clearPendingRestoreLocked()

	guestImages, guestRuns := s.journal.Snapshot()
	now := s.store.nowUTC()

	// Preserve candidate across retries after uncertain failure if nickname matches;
	// otherwise mint a fresh candidate.
	var cand *pendingCreate
	if s.pendingCreate != nil && s.pendingCreate.nickname == nick {
		cand = s.pendingCreate
	}

	var committedSnap profile.Snapshot
	var committedCode string
	var committedID []byte
	var committedHx string
	var committedDigest [32]byte

	const maxCollisionRetries = 5
	for attempt := 0; attempt < maxCollisionRetries; attempt++ {
		if cand == nil {
			pid, err := s.store.randomBytes16()
			if err != nil {
				s.store.limiter.RefundCreate(s.remoteIP)
				return profile.CreateResult{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, err)
			}
			_, formatted, digest, err := profile.GenerateCode(s.store.cfg.Rand)
			if err != nil {
				s.store.limiter.RefundCreate(s.remoteIP)
				return profile.CreateResult{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, err)
			}
			cand = &pendingCreate{
				profileID: pid,
				profileHx: hex.EncodeToString(pid),
				formatted: formatted,
				digest:    digest,
				nickname:  nick,
			}
			s.pendingCreate = cand
		}

		if !s.store.reservations.TryAcquire(cand.profileHx, s.sessionID) {
			cand = nil
			s.pendingCreate = nil
			continue
		}

		var lastCol, lastChar sql.NullString
		var snap profile.Snapshot
		var collision bool
		var insertedSources map[string]bool

		txErr := s.store.withWriteLock(ctx, func(wctx context.Context) error {
			insertedSources = nil
			tx, err := s.store.db.BeginTx(wctx, nil)
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback() }()

			// If retrying after an uncertain error, check whether this exact
			// candidate already committed with matching id + code_digest.
			var existingID []byte
			checkErr := tx.QueryRowContext(wctx, `SELECT id FROM profiles WHERE code_digest = ?`, cand.digest[:]).Scan(&existingID)
			if checkErr == nil {
				if !bytes.Equal(existingID, cand.profileID) {
					collision = true
					return nil
				}
				// Already committed by this candidate earlier; ensure guest
				// events are imported idempotently and load snapshot.
			} else if !errors.Is(checkErr, sql.ErrNoRows) {
				return checkErr
			} else {
				var nickArg any
				visibility := "private"
				if nick != "" {
					nickArg = nick
					visibility = "public"
				}
				if _, err := tx.ExecContext(wctx,
					`INSERT INTO profiles (id, code_digest, nickname, visibility, created_at, last_active_at) VALUES (?, ?, ?, ?, ?, ?)`,
					cand.profileID, cand.digest[:], nickArg, visibility, now.Unix(), now.Unix(),
				); err != nil {
					if isUniqueConstraintError(err) {
						collision = true
						return nil
					}
					return err
				}
			}

			for _, img := range guestImages {
				if !s.store.catalog.HasMember(img.CollectionID, img.CharacterID) {
					continue
				}
				earnedAt := img.EarnedAt
				if earnedAt.IsZero() {
					earnedAt = now
				}
				if _, err := tx.ExecContext(wctx,
					`INSERT OR IGNORE INTO earned_images (profile_id, collection_id, character_id, image, earned_at) VALUES (?, ?, ?, ?, ?)`,
					cand.profileID, img.CollectionID, img.CharacterID, img.Image, earnedAt.UTC().Unix(),
				); err != nil {
					return err
				}
				lastCol = sql.NullString{String: img.CollectionID, Valid: true}
				lastChar = sql.NullString{String: img.CharacterID, Valid: true}
			}

			insertedSources = make(map[string]bool)
			for _, r := range sortedRunsChronological(guestRuns, now) {
				if !s.store.catalog.HasMember(r.CollectionID, r.CharacterID) {
					continue
				}
				inserted, err := s.store.insertRunTx(wctx, tx, cand.profileID, r, now, true, insertedSources)
				if err != nil {
					return err
				}
				if inserted {
					insertedSources[r.NormalizedSource()] = true
				}
				lastCol = sql.NullString{String: r.CollectionID, Valid: true}
				lastChar = sql.NullString{String: r.CharacterID, Valid: true}
			}

			if lastCol.Valid && lastChar.Valid {
				if _, err := tx.ExecContext(wctx,
					`UPDATE profiles SET last_active_at = ?, last_collection_id = ?, last_character_id = ? WHERE id = ?`,
					now.Unix(), lastCol.String, lastChar.String, cand.profileID,
				); err != nil {
					return err
				}
			}

			snap, err = s.store.loadSnapshotTx(wctx, tx, cand.profileID)
			if err != nil {
				return err
			}
			return tx.Commit()
		})

		if collision {
			s.store.reservations.Release(cand.profileHx, s.sessionID)
			cand = nil
			s.pendingCreate = nil
			continue
		}
		if txErr != nil {
			s.store.reservations.Release(cand.profileHx, s.sessionID)
			s.store.limiter.RefundCreate(s.remoteIP)
			if errors.Is(txErr, profile.ErrIntegrityViolation) || errors.Is(txErr, profile.ErrRateLimited) {
				s.pendingCreate = nil
				return profile.CreateResult{}, txErr
			}
			// Keep pendingCreate for retry on uncertain storage failure.
			return profile.CreateResult{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, txErr)
		}

		for src := range insertedSources {
			s.store.limiter.RecordRun(runPacingKey(cand.profileHx, src), now)
		}
		committedSnap = snap
		committedCode = cand.formatted
		committedID = cand.profileID
		committedHx = cand.profileHx
		committedDigest = cand.digest
		s.pendingCreate = nil
		break
	}

	if committedCode == "" {
		s.store.limiter.RefundCreate(s.remoteIP)
		return profile.CreateResult{}, fmt.Errorf("%w: exhausted code collision retries", profile.ErrStorageUnavailable)
	}

	s.attached = true
	s.profileID = committedID
	s.profileHx = committedHx
	s.digest = committedDigest
	s.activeCode = committedCode
	committedSnap.CanRevealLocalCode = true
	s.snapshot = committedSnap
	s.journal.Clear()

	return profile.CreateResult{
		SaveCode: committedCode,
		Snapshot: committedSnap.Clone(),
	}, nil
}

// PrepareRestore validates rawCode, enforces rate limits and expiry, acquires
// the single-writer reservation, revalidates the digest after reservation, and
// either attaches immediately (when guest has no rewards) or returns a merge
// confirmation challenge while holding the reservation.
func (s *Session) PrepareRestore(ctx context.Context, rawCode string) (profile.RestoreChallenge, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.RestoreChallenge{}, profile.ErrSessionClosed
	}
	if s.attached {
		return profile.RestoreChallenge{}, profile.ErrAlreadyAttached
	}
	if !s.store.Available() {
		return profile.RestoreChallenge{}, profile.ErrStorageUnavailable
	}
	if err := s.store.limiter.AllowVerify(s.sessionID, s.remoteIP); err != nil {
		return profile.RestoreChallenge{}, err
	}
	norm, formatted, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return profile.RestoreChallenge{}, err
	}
	digest, err := profile.HashCode(norm)
	if err != nil {
		return profile.RestoreChallenge{}, err
	}

	// Release any previous unconfirmed restore reservation for this session.
	s.clearPendingRestoreLocked()

	now := s.store.nowUTC()

	// Step 1: Lookup profile ID and expiry by digest.
	var pid []byte
	var lastActive int64
	var nick sql.NullString
	lookupErr := s.store.withReadLock(ctx, func(wctx context.Context) error {
		return s.store.db.QueryRowContext(wctx,
			`SELECT id, nickname, last_active_at FROM profiles WHERE code_digest = ?`,
			digest[:],
		).Scan(&pid, &nick, &lastActive)
	})
	if errors.Is(lookupErr, sql.ErrNoRows) {
		s.store.limiter.RecordVerifyFailure(s.sessionID, s.remoteIP)
		return profile.RestoreChallenge{}, profile.ErrCodeNotRecognized
	}
	if lookupErr != nil {
		return profile.RestoreChallenge{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, lookupErr)
	}
	if s.store.isExpired(lastActive, now) {
		s.store.limiter.RecordVerifyFailure(s.sessionID, s.remoteIP)
		return profile.RestoreChallenge{}, profile.ErrCodeNotRecognized
	}

	pidHex := hex.EncodeToString(pid)

	// Step 2: Atomically acquire single-writer reservation before attaching.
	if !s.store.reservations.TryAcquire(pidHex, s.sessionID) {
		return profile.RestoreChallenge{}, profile.ErrProfileInUse
	}

	// Step 3: Revalidate digest + expiry AFTER acquiring the reservation to
	// guard against concurrent code rotation, deletion, or expiry purge.
	stats := s.journal.Stats()
	if stats.HasRewards {
		var recheckNick sql.NullString
		var recheckActive int64
		reErr := s.store.withReadLock(ctx, func(wctx context.Context) error {
			return s.store.db.QueryRowContext(wctx,
				`SELECT nickname, last_active_at FROM profiles WHERE id = ? AND code_digest = ?`,
				pid, digest[:],
			).Scan(&recheckNick, &recheckActive)
		})
		if errors.Is(reErr, sql.ErrNoRows) || (reErr == nil && s.store.isExpired(recheckActive, now)) {
			s.store.reservations.Release(pidHex, s.sessionID)
			s.store.limiter.RecordVerifyFailure(s.sessionID, s.remoteIP)
			return profile.RestoreChallenge{}, profile.ErrCodeNotRecognized
		}
		if reErr != nil {
			s.store.reservations.Release(pidHex, s.sessionID)
			return profile.RestoreChallenge{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, reErr)
		}
		sanitizedNick := ""
		if recheckNick.Valid {
			sanitizedNick = profile.SanitizeNicknameForRender(recheckNick.String)
		}
		tok := s.store.randomHex16()
		s.pendingRestore = &pendingRestore{
			token:     tok,
			profileID: bytes.Clone(pid),
			profileHx: pidHex,
			digest:    digest,
			formatted: formatted,
			nickname:  sanitizedNick,
		}
		return profile.RestoreChallenge{
			Token:       tok,
			Nickname:    sanitizedNick,
			NeedsMerge:  true,
			GuestWins:   stats.Wins,
			GuestImages: stats.Images,
		}, nil
	}

	// No guest rewards: revalidate, renew activity, and load snapshot in one tx.
	var snap profile.Snapshot
	var notFoundOrExpired bool
	attachErr := s.store.withWriteLock(ctx, func(wctx context.Context) error {
		tx, err := s.store.db.BeginTx(wctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		var recheckActive int64
		err = tx.QueryRowContext(wctx,
			`SELECT last_active_at FROM profiles WHERE id = ? AND code_digest = ?`,
			pid, digest[:],
		).Scan(&recheckActive)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && s.store.isExpired(recheckActive, now)) {
			notFoundOrExpired = true
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(wctx, `UPDATE profiles SET last_active_at = ? WHERE id = ?`, now.Unix(), pid); err != nil {
			return err
		}
		snap, err = s.store.loadSnapshotTx(wctx, tx, pid)
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	if attachErr != nil {
		s.store.reservations.Release(pidHex, s.sessionID)
		return profile.RestoreChallenge{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, attachErr)
	}
	if notFoundOrExpired {
		s.store.reservations.Release(pidHex, s.sessionID)
		s.store.limiter.RecordVerifyFailure(s.sessionID, s.remoteIP)
		return profile.RestoreChallenge{}, profile.ErrCodeNotRecognized
	}

	s.attached = true
	s.profileID = bytes.Clone(pid)
	s.profileHx = pidHex
	s.digest = digest
	s.activeCode = formatted
	snap.CanRevealLocalCode = true
	s.snapshot = snap

	return profile.RestoreChallenge{
		Nickname:   snap.Nickname,
		NeedsMerge: false,
		Snapshot:   snap.Clone(),
	}, nil
}

// ConfirmRestore merges this session's in-memory guest rewards into the
// reserved profile in one atomic transaction and attaches the session.
func (s *Session) ConfirmRestore(ctx context.Context, token string) (profile.Snapshot, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.Snapshot{}, profile.ErrSessionClosed
	}
	if s.attached {
		return profile.Snapshot{}, profile.ErrAlreadyAttached
	}
	pr := s.pendingRestore
	if pr == nil || token == "" || subtle.ConstantTimeCompare([]byte(pr.token), []byte(token)) != 1 {
		return profile.Snapshot{}, profile.ErrInvalidOperation
	}

	guestImages, guestRuns := s.journal.Snapshot()
	now := s.store.nowUTC()

	var snap profile.Snapshot
	var gone bool
	var insertedSources map[string]bool

	txErr := s.store.withWriteLock(ctx, func(wctx context.Context) error {
		insertedSources = make(map[string]bool)
		tx, err := s.store.db.BeginTx(wctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		var lastActive int64
		err = tx.QueryRowContext(wctx,
			`SELECT last_active_at FROM profiles WHERE id = ? AND code_digest = ?`,
			pr.profileID, pr.digest[:],
		).Scan(&lastActive)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && s.store.isExpired(lastActive, now)) {
			gone = true
			return nil
		}
		if err != nil {
			return err
		}

		var lastCol, lastChar sql.NullString
		for _, img := range guestImages {
			if !s.store.catalog.HasMember(img.CollectionID, img.CharacterID) {
				continue
			}
			earnedAt := img.EarnedAt
			if earnedAt.IsZero() {
				earnedAt = now
			}
			if _, err := tx.ExecContext(wctx,
				`INSERT OR IGNORE INTO earned_images (profile_id, collection_id, character_id, image, earned_at) VALUES (?, ?, ?, ?, ?)`,
				pr.profileID, img.CollectionID, img.CharacterID, img.Image, earnedAt.UTC().Unix(),
			); err != nil {
				return err
			}
			lastCol = sql.NullString{String: img.CollectionID, Valid: true}
			lastChar = sql.NullString{String: img.CharacterID, Valid: true}
		}

		for _, r := range sortedRunsChronological(guestRuns, now) {
			if !s.store.catalog.HasMember(r.CollectionID, r.CharacterID) {
				continue
			}
			inserted, err := s.store.insertRunTx(wctx, tx, pr.profileID, r, now, true, insertedSources)
			if err != nil {
				return err
			}
			if inserted {
				insertedSources[r.NormalizedSource()] = true
			}
			lastCol = sql.NullString{String: r.CollectionID, Valid: true}
			lastChar = sql.NullString{String: r.CharacterID, Valid: true}
		}

		if lastCol.Valid && lastChar.Valid {
			if _, err := tx.ExecContext(wctx,
				`UPDATE profiles SET last_active_at = ?, last_collection_id = ?, last_character_id = ? WHERE id = ?`,
				now.Unix(), lastCol.String, lastChar.String, pr.profileID,
			); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(wctx, `UPDATE profiles SET last_active_at = ? WHERE id = ?`, now.Unix(), pr.profileID); err != nil {
				return err
			}
		}

		snap, err = s.store.loadSnapshotTx(wctx, tx, pr.profileID)
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	if gone {
		s.clearPendingRestoreLocked()
		return profile.Snapshot{}, profile.ErrCodeNotRecognized
	}
	if txErr != nil {
		if errors.Is(txErr, profile.ErrIntegrityViolation) || errors.Is(txErr, profile.ErrRateLimited) {
			return profile.Snapshot{}, txErr
		}
		return profile.Snapshot{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, txErr)
	}

	for src := range insertedSources {
		s.store.limiter.RecordRun(runPacingKey(pr.profileHx, src), now)
	}
	s.attached = true
	s.profileID = pr.profileID
	s.profileHx = pr.profileHx
	s.digest = pr.digest
	s.activeCode = pr.formatted
	snap.CanRevealLocalCode = s.activeCode != ""
	s.snapshot = snap
	s.pendingRestore = nil
	s.journal.Clear()

	return snap.Clone(), nil
}

// CancelRestore releases the pending reservation and leaves guest rewards intact.
func (s *Session) CancelRestore(_ context.Context, token string) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.pendingRestore == nil {
		return nil
	}
	if token != "" && subtle.ConstantTimeCompare([]byte(s.pendingRestore.token), []byte(token)) != 1 {
		return profile.ErrInvalidOperation
	}
	s.clearPendingRestoreLocked()
	return nil
}

func (s *Session) clearPendingRestoreLocked() {
	if s.pendingRestore != nil {
		s.store.reservations.Release(s.pendingRestore.profileHx, s.sessionID)
		s.pendingRestore = nil
	}
}

// RecordImage records one proven intermediate earned image (2..4). For guests
// it records purely in memory (zero DB rows); for attached profiles it commits
// atomically in SQLite.
func (s *Session) RecordImage(ctx context.Context, ev profile.ImageEvent) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	if !s.store.catalog.HasMember(ev.CollectionID, ev.CharacterID) {
		return fmt.Errorf("%w: unknown character %s/%s", profile.ErrIntegrityViolation, ev.CollectionID, ev.CharacterID)
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.ErrSessionClosed
	}
	if !s.attached {
		return s.journal.AddImage(ev)
	}

	now := s.store.nowUTC()
	earnedAt := ev.EarnedAt
	if earnedAt.IsZero() {
		earnedAt = now
	}

	var freshMilestone bool
	txErr := s.store.withWriteLock(ctx, func(wctx context.Context) error {
		tx, err := s.store.db.BeginTx(wctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		var exists int
		if err := tx.QueryRowContext(wctx, `SELECT 1 FROM profiles WHERE id = ?`, s.profileID).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return profile.ErrNotAttached
			}
			return err
		}
		res, err := tx.ExecContext(wctx,
			`INSERT OR IGNORE INTO earned_images (profile_id, collection_id, character_id, image, earned_at) VALUES (?, ?, ?, ?, ?)`,
			s.profileID, ev.CollectionID, ev.CharacterID, ev.Image, earnedAt.UTC().Unix(),
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			freshMilestone = true
			if _, err := tx.ExecContext(wctx,
				`UPDATE profiles SET last_active_at = ?, last_collection_id = ?, last_character_id = ? WHERE id = ?`,
				now.Unix(), ev.CollectionID, ev.CharacterID, s.profileID,
			); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(wctx, `UPDATE profiles SET last_active_at = ? WHERE id = ?`, now.Unix(), s.profileID); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
	if txErr != nil {
		if errors.Is(txErr, profile.ErrNotAttached) {
			return txErr
		}
		return fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, txErr)
	}

	s.snapshot.Data.Earn(ev.CollectionID, ev.CharacterID, ev.Image)
	if freshMilestone {
		s.snapshot.LastCollectionID = ev.CollectionID
		s.snapshot.LastCharacterID = ev.CharacterID
	}
	return nil
}

// RecordRun persists one genuine completed character run atomically along with
// earned images 2..5 and last selection. For guests it appends to the bounded
// in-memory guest journal without touching SQLite.
func (s *Session) RecordRun(ctx context.Context, ev profile.RunEvent) error {
	score, err := ev.ValidateAndScore()
	if err != nil {
		return err
	}
	if !s.store.catalog.HasMember(ev.CollectionID, ev.CharacterID) {
		return fmt.Errorf("%w: unknown character %s/%s", profile.ErrIntegrityViolation, ev.CollectionID, ev.CharacterID)
	}
	if _, err := decodeRunID(ev.RunID); err != nil {
		return err
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.ErrSessionClosed
	}
	now := s.store.nowUTC()
	if !s.attached {
		if ev.NormalizedSource() == profile.SourceSSH && !s.journal.HasRun(ev.RunID) {
			if minInterval := s.store.limiter.MinRunInterval(); minInterval > 0 && !s.lastGuestSSHRunAt.IsZero() {
				if elapsed := now.Sub(s.lastGuestSSHRunAt); elapsed < minInterval {
					s.store.alarm("guest run pacing rejected (source=%s collection=%s character=%s elapsed=%ds min=%ds)",
						ev.NormalizedSource(), ev.CollectionID, ev.CharacterID, int64(elapsed/time.Second), int64(minInterval/time.Second))
					return profile.ErrRateLimited
				}
			}
		}
		if err := s.journal.AddRun(ev); err != nil {
			return err
		}
		if ev.NormalizedSource() == profile.SourceSSH {
			s.lastGuestSSHRunAt = now
		}
		return nil
	}

	var inserted bool
	txErr := s.store.withWriteLock(ctx, func(wctx context.Context) error {
		tx, err := s.store.db.BeginTx(wctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		var exists int
		if err := tx.QueryRowContext(wctx, `SELECT 1 FROM profiles WHERE id = ?`, s.profileID).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return profile.ErrNotAttached
			}
			return err
		}
		ins, err := s.store.insertRunTx(wctx, tx, s.profileID, ev, now, false, nil)
		if err != nil {
			return err
		}
		inserted = ins
		if _, err := tx.ExecContext(wctx,
			`UPDATE profiles SET last_active_at = ?, last_collection_id = ?, last_character_id = ? WHERE id = ?`,
			now.Unix(), ev.CollectionID, ev.CharacterID, s.profileID,
		); err != nil {
			return err
		}
		return tx.Commit()
	})
	if txErr != nil {
		if errors.Is(txErr, profile.ErrIntegrityViolation) || errors.Is(txErr, profile.ErrNotAttached) || errors.Is(txErr, profile.ErrRateLimited) {
			return txErr
		}
		return fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, txErr)
	}

	if inserted {
		s.store.limiter.RecordRun(runPacingKey(s.profileHx, ev.NormalizedSource()), now)
	}
	s.snapshot.Data.Earn(ev.CollectionID, ev.CharacterID, progress.FinalArtworkImage)
	s.snapshot.Data.RecordBest(ev.CollectionID, ev.CharacterID, score)
	s.snapshot.LastCollectionID = ev.CollectionID
	s.snapshot.LastCharacterID = ev.CharacterID
	return nil
}

// Rename updates only the authenticated profile's nickname (NULL when cleared).
func (s *Session) Rename(ctx context.Context, rawNickname string) (profile.Snapshot, error) {
	nick, err := profile.NormalizeNickname(rawNickname)
	if err != nil {
		return profile.Snapshot{}, err
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.Snapshot{}, profile.ErrSessionClosed
	}
	if !s.attached {
		return profile.Snapshot{}, profile.ErrNotAttached
	}
	now := s.store.nowUTC()
	txErr := s.store.withWriteLock(ctx, func(wctx context.Context) error {
		tx, err := s.store.db.BeginTx(wctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		var nickArg any
		if nick != "" {
			nickArg = nick
		}
		res, err := tx.ExecContext(wctx,
			`UPDATE profiles SET nickname = ?, last_active_at = ? WHERE id = ?`,
			nickArg, now.Unix(), s.profileID,
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return profile.ErrNotAttached
		}
		return tx.Commit()
	})
	if txErr != nil {
		if errors.Is(txErr, profile.ErrNotAttached) {
			return profile.Snapshot{}, txErr
		}
		return profile.Snapshot{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, txErr)
	}

	s.snapshot.Nickname = nick
	return s.snapshot.Clone(), nil
}

// SetVisibility toggles whether this profile's completed collection scores are
// eligible for the public read-only High Scores leaderboard (default private).
func (s *Session) SetVisibility(ctx context.Context, public bool) (profile.Snapshot, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.Snapshot{}, profile.ErrSessionClosed
	}
	if !s.attached {
		return profile.Snapshot{}, profile.ErrNotAttached
	}
	vis := "private"
	if public {
		vis = "public"
	}
	now := s.store.nowUTC()
	txErr := s.store.withWriteLock(ctx, func(wctx context.Context) error {
		tx, err := s.store.db.BeginTx(wctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		res, err := tx.ExecContext(wctx,
			`UPDATE profiles SET visibility = ?, last_active_at = ? WHERE id = ?`,
			vis, now.Unix(), s.profileID,
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return profile.ErrNotAttached
		}
		return tx.Commit()
	})
	if txErr != nil {
		if errors.Is(txErr, profile.ErrNotAttached) {
			return profile.Snapshot{}, txErr
		}
		return profile.Snapshot{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, txErr)
	}
	s.snapshot.Public = public
	return s.snapshot.Clone(), nil
}

// LocalSaveCode returns the active session's lowercase Profile ID in memory so
// SSH sessions support Copy SSH / Show ID without storing plaintext codes in DB.
func (s *Session) LocalSaveCode() string {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.activeCode
}

// SwitchCode atomically switches an attached session to another Profile ID,
// keeping the current profile intact if validation, lookup, or reservation fails.
func (s *Session) SwitchCode(ctx context.Context, rawCode string) (profile.Snapshot, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.Snapshot{}, profile.ErrSessionClosed
	}
	if !s.store.Available() {
		return profile.Snapshot{}, profile.ErrStorageUnavailable
	}
	if err := s.store.limiter.AllowVerify(s.sessionID, s.remoteIP); err != nil {
		return profile.Snapshot{}, err
	}
	norm, formatted, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return profile.Snapshot{}, err
	}
	digest, err := profile.HashCode(norm)
	if err != nil {
		return profile.Snapshot{}, err
	}
	if s.attached && subtle.ConstantTimeCompare(digest[:], s.digest[:]) == 1 {
		s.activeCode = formatted
		snap := s.snapshot.Clone()
		snap.CanRevealLocalCode = true
		return snap, nil
	}

	now := s.store.nowUTC()
	var pid []byte
	var lastActive int64
	lookupErr := s.store.withReadLock(ctx, func(wctx context.Context) error {
		return s.store.db.QueryRowContext(wctx,
			`SELECT id, last_active_at FROM profiles WHERE code_digest = ?`,
			digest[:],
		).Scan(&pid, &lastActive)
	})
	if errors.Is(lookupErr, sql.ErrNoRows) {
		s.store.limiter.RecordVerifyFailure(s.sessionID, s.remoteIP)
		return profile.Snapshot{}, profile.ErrCodeNotRecognized
	}
	if lookupErr != nil {
		return profile.Snapshot{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, lookupErr)
	}
	if s.store.isExpired(lastActive, now) {
		s.store.limiter.RecordVerifyFailure(s.sessionID, s.remoteIP)
		return profile.Snapshot{}, profile.ErrCodeNotRecognized
	}

	pidHex := hex.EncodeToString(pid)
	if !s.store.reservations.TryAcquire(pidHex, s.sessionID) {
		return profile.Snapshot{}, profile.ErrProfileInUse
	}

	var snap profile.Snapshot
	var gone bool
	attachErr := s.store.withWriteLock(ctx, func(wctx context.Context) error {
		tx, err := s.store.db.BeginTx(wctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		var recheckActive int64
		err = tx.QueryRowContext(wctx,
			`SELECT last_active_at FROM profiles WHERE id = ? AND code_digest = ?`,
			pid, digest[:],
		).Scan(&recheckActive)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && s.store.isExpired(recheckActive, now)) {
			gone = true
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(wctx, `UPDATE profiles SET last_active_at = ? WHERE id = ?`, now.Unix(), pid); err != nil {
			return err
		}
		snap, err = s.store.loadSnapshotTx(wctx, tx, pid)
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	if attachErr != nil {
		s.store.reservations.Release(pidHex, s.sessionID)
		return profile.Snapshot{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, attachErr)
	}
	if gone {
		s.store.reservations.Release(pidHex, s.sessionID)
		s.store.limiter.RecordVerifyFailure(s.sessionID, s.remoteIP)
		return profile.Snapshot{}, profile.ErrCodeNotRecognized
	}

	if s.attached && s.profileHx != "" && s.profileHx != pidHex {
		s.store.reservations.Release(s.profileHx, s.sessionID)
	}
	s.clearPendingRestoreLocked()
	s.pendingRotate = nil
	s.pendingCreate = nil
	s.attached = true
	s.profileID = bytes.Clone(pid)
	s.profileHx = pidHex
	s.digest = digest
	s.activeCode = formatted
	snap.CanRevealLocalCode = true
	s.snapshot = snap
	s.journal.Clear()
	return snap.Clone(), nil
}

// BeginRotateCode generates a replacement Save Code candidate while keeping the
// existing Save Code active until ConfirmRotateCode commits.
func (s *Session) BeginRotateCode(_ context.Context) (profile.RotateChallenge, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.RotateChallenge{}, profile.ErrSessionClosed
	}
	if !s.attached {
		return profile.RotateChallenge{}, profile.ErrNotAttached
	}
	_, formatted, digest, err := profile.GenerateCode(s.store.cfg.Rand)
	if err != nil {
		return profile.RotateChallenge{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, err)
	}
	tok := s.store.randomHex16()
	s.pendingRotate = &pendingRotate{
		token:     tok,
		formatted: formatted,
		digest:    digest,
	}
	return profile.RotateChallenge{
		Token:       tok,
		NewSaveCode: formatted,
	}, nil
}

// ConfirmRotateCode atomically replaces the attached profile's code_digest with
// the pending candidate.
func (s *Session) ConfirmRotateCode(ctx context.Context, token string) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.ErrSessionClosed
	}
	if !s.attached {
		return profile.ErrNotAttached
	}
	pr := s.pendingRotate
	if pr == nil || token == "" || subtle.ConstantTimeCompare([]byte(pr.token), []byte(token)) != 1 {
		return profile.ErrInvalidOperation
	}
	now := s.store.nowUTC()
	txErr := s.store.withWriteLock(ctx, func(wctx context.Context) error {
		tx, err := s.store.db.BeginTx(wctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		res, err := tx.ExecContext(wctx,
			`UPDATE profiles SET code_digest = ?, last_active_at = ? WHERE id = ? AND code_digest = ?`,
			pr.digest[:], now.Unix(), s.profileID, s.digest[:],
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return profile.ErrNotAttached
		}
		return tx.Commit()
	})
	if txErr != nil {
		if errors.Is(txErr, profile.ErrNotAttached) {
			return txErr
		}
		return fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, txErr)
	}
	s.digest = pr.digest
	s.activeCode = pr.formatted
	s.pendingRotate = nil
	return nil
}

// CancelRotateCode discards the uncommitted replacement candidate; the existing
// Save Code continues working unchanged.
func (s *Session) CancelRotateCode(_ context.Context, token string) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.pendingRotate == nil {
		return nil
	}
	if token != "" && subtle.ConstantTimeCompare([]byte(s.pendingRotate.token), []byte(token)) != 1 {
		return profile.ErrInvalidOperation
	}
	s.pendingRotate = nil
	return nil
}

// Delete requires re-entering the current Save Code, deletes the profile (and
// cascading earned_images and runs), appends an opaque deletion marker to the
// recovery log if configured, releases the reservation, and resets the session
// to a fresh guest.
func (s *Session) Delete(ctx context.Context, rawCode string) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.ErrSessionClosed
	}
	if !s.attached {
		return profile.ErrNotAttached
	}
	if err := s.store.limiter.AllowVerify(s.sessionID, s.remoteIP); err != nil {
		return err
	}
	norm, _, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return err
	}
	digest, err := profile.HashCode(norm)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(digest[:], s.digest[:]) != 1 {
		s.store.limiter.RecordVerifyFailure(s.sessionID, s.remoteIP)
		return profile.ErrCodeNotRecognized
	}

	now := s.store.nowUTC()
	var notFound bool
	txErr := s.store.withWriteLock(ctx, func(wctx context.Context) error {
		tx, err := s.store.db.BeginTx(wctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		res, err := tx.ExecContext(wctx, `DELETE FROM profiles WHERE id = ? AND code_digest = ?`, s.profileID, digest[:])
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			notFound = true
			return nil
		}
		return tx.Commit()
	})
	if txErr != nil {
		return fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, txErr)
	}
	if notFound {
		s.store.limiter.RecordVerifyFailure(s.sessionID, s.remoteIP)
		return profile.ErrCodeNotRecognized
	}

	if s.store.cfg.DeletionLogPath != "" {
		if err := AppendDeletionMarker(s.store.cfg.DeletionLogPath, s.profileID, now); err != nil {
			// Profile is already deleted from live DB; raise an operational alarm
			// without exposing secrets so operators can inspect the recovery log.
			s.store.alarm("deletion log append failed: %v", err)
		}
	}

	s.store.reservations.Release(s.profileHx, s.sessionID)
	s.attached = false
	s.profileID = nil
	s.profileHx = ""
	s.digest = [32]byte{}
	s.activeCode = ""
	s.snapshot = profile.Snapshot{}
	s.pendingRotate = nil
	s.pendingCreate = nil
	s.journal.Clear()
	return nil
}

// ListRuns returns a cursor-paginated page of immutable completed runs ordered
// newest first by (completed_at DESC, run_id DESC).
func (s *Session) ListRuns(ctx context.Context, limit int, beforeTime time.Time, beforeRunID string) (profile.RunHistoryPage, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return profile.RunHistoryPage{}, profile.ErrSessionClosed
	}
	if !s.attached {
		return profile.RunHistoryPage{}, profile.ErrNotAttached
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	var page profile.RunHistoryPage
	err := s.store.withReadLock(ctx, func(wctx context.Context) error {
		var rows *sql.Rows
		var err error
		fetch := limit + 1
		if beforeTime.IsZero() {
			rows, err = s.store.db.QueryContext(wctx, `
				SELECT run_id, collection_id, character_id, score_version, roster_version,
				       lost_hands, lost_stages, score, source, completed_at
				FROM runs
				WHERE profile_id = ?
				ORDER BY completed_at DESC, run_id DESC
				LIMIT ?`,
				s.profileID, fetch,
			)
		} else {
			curID, errDec := decodeRunID(beforeRunID)
			if errDec != nil {
				return errDec
			}
			rows, err = s.store.db.QueryContext(wctx, `
				SELECT run_id, collection_id, character_id, score_version, roster_version,
				       lost_hands, lost_stages, score, source, completed_at
				FROM runs
				WHERE profile_id = ?
				  AND (completed_at < ? OR (completed_at = ? AND run_id < ?))
				ORDER BY completed_at DESC, run_id DESC
				LIMIT ?`,
				s.profileID, beforeTime.UTC().Unix(), beforeTime.UTC().Unix(), curID, fetch,
			)
		}
		if err != nil {
			return err
		}
		defer rows.Close()

		for rows.Next() {
			var rid []byte
			var rec profile.RunRecord
			var completedUnix int64
			if err := rows.Scan(
				&rid, &rec.CollectionID, &rec.CharacterID, &rec.ScoreVersion, &rec.RosterVersion,
				&rec.LostHands, &rec.LostStages, &rec.Score, &rec.Source, &completedUnix,
			); err != nil {
				return err
			}
			rec.RunID = hex.EncodeToString(rid)
			rec.CompletedAt = time.Unix(completedUnix, 0).UTC()
			page.Runs = append(page.Runs, rec)
		}
		return rows.Err()
	})
	if err != nil {
		if errors.Is(err, profile.ErrIntegrityViolation) {
			return profile.RunHistoryPage{}, err
		}
		return profile.RunHistoryPage{}, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, err)
	}
	if len(page.Runs) > limit {
		page.HasMore = true
		page.Runs = page.Runs[:limit]
		last := page.Runs[len(page.Runs)-1]
		page.NextBeforeTime = last.CompletedAt
		page.NextBeforeRunID = last.RunID
	}
	return page, nil
}

// Close serializes against any in-flight write on this session, releases active
// and pending reservations, wipes transient secrets/challenges, and clears
// guest state. Safe to call multiple times from any shutdown path.
func (s *Session) Close() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.attached && s.profileHx != "" {
		s.store.reservations.Release(s.profileHx, s.sessionID)
	}
	s.clearPendingRestoreLocked()
	s.attached = false
	s.profileID = nil
	s.profileHx = ""
	s.digest = [32]byte{}
	s.activeCode = ""
	s.pendingRotate = nil
	s.pendingCreate = nil
	s.snapshot = profile.Snapshot{}
	s.journal.Clear()
	s.store.limiter.ForgetSession(s.sessionID)
	return nil
}

func runPacingKey(profileHx, source string) string {
	return profileHx + ":" + source
}

func sortedRunsChronological(runs []profile.RunEvent, fallbackNow time.Time) []profile.RunEvent {
	if len(runs) <= 1 {
		return runs
	}
	out := slices.Clone(runs)
	slices.SortStableFunc(out, func(a, b profile.RunEvent) int {
		ta, tb := a.CompletedAt, b.CompletedAt
		if ta.IsZero() {
			ta = fallbackNow
		}
		if tb.IsZero() {
			tb = fallbackNow
		}
		if ta.Before(tb) {
			return -1
		}
		if ta.After(tb) {
			return 1
		}
		return 0
	})
	return out
}

func (s *Store) insertRunTx(ctx context.Context, tx *sql.Tx, profileID []byte, ev profile.RunEvent, now time.Time, batchMode bool, batchSeenSources map[string]bool) (bool, error) {
	score, err := ev.ValidateAndScore()
	if err != nil {
		return false, err
	}
	rid, err := decodeRunID(ev.RunID)
	if err != nil {
		return false, err
	}
	rosterVer, ok := s.rosterVersions[ev.CollectionID]
	if !ok {
		return false, fmt.Errorf("%w: unknown collection %q", profile.ErrIntegrityViolation, ev.CollectionID)
	}
	completedAt := ev.CompletedAt
	if completedAt.IsZero() || completedAt.After(now) {
		completedAt = now
	}
	src := ev.NormalizedSource()

	// Check existing run_id for strict idempotency vs tampering alarm.
	// Idempotent retries of an already-committed run_id are never rate-limited.
	var (
		exProfileID    []byte
		exCollectionID string
		exCharacterID  string
		exScoreVer     int
		exRosterVer    int
		exLostHands    int
		exLostStages   int
		exScore        int
		exSource       string
	)
	checkErr := tx.QueryRowContext(ctx, `
		SELECT profile_id, collection_id, character_id, score_version, roster_version,
		       lost_hands, lost_stages, score, source
		FROM runs WHERE run_id = ?`, rid,
	).Scan(&exProfileID, &exCollectionID, &exCharacterID, &exScoreVer, &exRosterVer, &exLostHands, &exLostStages, &exScore, &exSource)
	if checkErr == nil {
		if bytes.Equal(exProfileID, profileID) &&
			exCollectionID == ev.CollectionID &&
			exCharacterID == ev.CharacterID &&
			exScoreVer == ev.ScoreVersion &&
			exRosterVer == rosterVer &&
			exLostHands == ev.LostHands &&
			exLostStages == ev.LostStages &&
			exScore == score &&
			exSource == src {
			// Identical duplicate delivery (e.g. retry after lost ack): ensure
			// images 2..5 exist and succeed idempotently.
			return false, ensureVictoryImagesTx(ctx, tx, profileID, ev.CollectionID, ev.CharacterID, completedAt.UTC().Unix())
		}
		s.alarm("run_id conflict rejected (collection=%s character=%s)", ev.CollectionID, ev.CharacterID)
		return false, fmt.Errorf("%w: conflicting immutable run_id", profile.ErrIntegrityViolation)
	}
	if !errors.Is(checkErr, sql.ErrNoRows) {
		return false, checkErr
	}

	// Enforce minimum pacing between distinct new completed runs per profile+source.
	if minInterval := s.limiter.MinRunInterval(); minInterval > 0 {
		minSec := int64(minInterval / time.Second)
		profileHx := hex.EncodeToString(profileID)
		paceKey := runPacingKey(profileHx, src)

		// Live single-run calls (and the first new run per source in a batch sync)
		// check the server wall-clock limiter to prevent rapid submission bursts.
		if !batchMode || !batchSeenSources[src] {
			if elapsed, err := s.limiter.AllowRun(paceKey, now); err != nil {
				s.alarm("run pacing rejected (source=%s collection=%s character=%s elapsed=%ds min=%ds)",
					src, ev.CollectionID, ev.CharacterID, int64(elapsed/time.Second), minSec)
				return false, err
			}
		}

		// Also verify against committed/in-tx DB history so reconnects, server
		// restarts, and crammed batch payloads cannot bypass the 90s interval.
		if batchMode {
			// Offline batches carry chronological historical timestamps (which may
			// arrive from another device with older timestamps than already-synced
			// runs). Reject only when another run for the same source falls within
			// +/- minSec of completedAt.
			cUnix := completedAt.UTC().Unix()
			var conflictUnix int64
			prevErr := tx.QueryRowContext(ctx,
				`SELECT completed_at FROM runs WHERE profile_id = ? AND source = ? AND completed_at > ? AND completed_at < ? LIMIT 1`,
				profileID, src, cUnix-minSec, cUnix+minSec,
			).Scan(&conflictUnix)
			if prevErr == nil {
				diff := cUnix - conflictUnix
				if diff < 0 {
					diff = -diff
				}
				s.alarm("run pacing rejected by batch history (source=%s collection=%s character=%s gap=%ds min=%ds)",
					src, ev.CollectionID, ev.CharacterID, diff, minSec)
				return false, profile.ErrRateLimited
			} else if !errors.Is(prevErr, sql.ErrNoRows) {
				return false, prevErr
			}
		} else {
			var prevUnix int64
			prevErr := tx.QueryRowContext(ctx,
				`SELECT completed_at FROM runs WHERE profile_id = ? AND source = ? ORDER BY completed_at DESC LIMIT 1`,
				profileID, src,
			).Scan(&prevUnix)
			if prevErr == nil {
				elapsedSec := now.UTC().Unix() - prevUnix
				if elapsedSec < minSec {
					s.alarm("run pacing rejected by history (source=%s collection=%s character=%s elapsed=%ds min=%ds)",
						src, ev.CollectionID, ev.CharacterID, elapsedSec, minSec)
					return false, profile.ErrRateLimited
				}
			} else if !errors.Is(prevErr, sql.ErrNoRows) {
				return false, prevErr
			}
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO runs (
			run_id, profile_id, collection_id, character_id,
			score_version, roster_version, lost_hands, lost_stages,
			score, source, completed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rid, profileID, ev.CollectionID, ev.CharacterID,
		ev.ScoreVersion, rosterVer, ev.LostHands, ev.LostStages,
		score, src, completedAt.UTC().Unix(),
	); err != nil {
		return false, err
	}

	if s.testHookAfterRunInsert != nil {
		if err := s.testHookAfterRunInsert(); err != nil {
			return false, err
		}
	}

	if err := ensureVictoryImagesTx(ctx, tx, profileID, ev.CollectionID, ev.CharacterID, completedAt.UTC().Unix()); err != nil {
		return false, err
	}
	return true, nil
}

func ensureVictoryImagesTx(ctx context.Context, tx *sql.Tx, profileID []byte, collectionID, characterID string, earnedUnix int64) error {
	for img := progress.FirstEarnedArtworkImage; img <= progress.FinalArtworkImage; img++ {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO earned_images (profile_id, collection_id, character_id, image, earned_at) VALUES (?, ?, ?, ?, ?)`,
			profileID, collectionID, characterID, img, earnedUnix,
		); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) loadSnapshotTx(ctx context.Context, tx *sql.Tx, profileID []byte) (profile.Snapshot, error) {
	var nick, lastCol, lastChar sql.NullString
	var visibility string
	if err := tx.QueryRowContext(ctx,
		`SELECT nickname, visibility, last_collection_id, last_character_id FROM profiles WHERE id = ?`,
		profileID,
	).Scan(&nick, &visibility, &lastCol, &lastChar); err != nil {
		return profile.Snapshot{}, err
	}

	data := progress.NewData()

	// 1. Load earned gallery images (2..5) — preserved across rule changes.
	imgRows, err := tx.QueryContext(ctx,
		`SELECT collection_id, character_id, image FROM earned_images WHERE profile_id = ?`,
		profileID,
	)
	if err != nil {
		return profile.Snapshot{}, err
	}
	for imgRows.Next() {
		var colID, charID string
		var img int
		if err := imgRows.Scan(&colID, &charID, &img); err != nil {
			_ = imgRows.Close()
			return profile.Snapshot{}, err
		}
		if s.catalog.HasMember(colID, charID) {
			data.Earn(colID, charID, img)
		}
	}
	if err := imgRows.Err(); err != nil {
		_ = imgRows.Close()
		return profile.Snapshot{}, err
	}
	_ = imgRows.Close()

	// 2. Rebuild personal bests with a grouped MAX query over the active score
	// version. Ignores removed IDs; retains unchanged characters across roster
	// revisions under the same scoring rules.
	bestRows, err := tx.QueryContext(ctx, `
		SELECT collection_id, character_id, MAX(score)
		FROM runs
		WHERE profile_id = ? AND score_version = ?
		GROUP BY collection_id, character_id`,
		profileID, progress.RoyalScoreVersion,
	)
	if err != nil {
		return profile.Snapshot{}, err
	}
	for bestRows.Next() {
		var colID, charID string
		var best int
		if err := bestRows.Scan(&colID, &charID, &best); err != nil {
			_ = bestRows.Close()
			return profile.Snapshot{}, err
		}
		if s.catalog.HasMember(colID, charID) {
			data.RecordBest(colID, charID, best)
		}
	}
	if err := bestRows.Err(); err != nil {
		_ = bestRows.Close()
		return profile.Snapshot{}, err
	}
	_ = bestRows.Close()

	sanitizedNick := ""
	if nick.Valid {
		sanitizedNick = profile.SanitizeNicknameForRender(nick.String)
	}
	return profile.Snapshot{
		Attached:         true,
		Nickname:         sanitizedNick,
		Public:           visibility == "public",
		Data:             data,
		LastCollectionID: lastCol.String,
		LastCharacterID:  lastChar.String,
		RetentionDays:    s.cfg.RetentionDays,
	}, nil
}
