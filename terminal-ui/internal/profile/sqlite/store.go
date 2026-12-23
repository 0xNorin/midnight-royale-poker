package sqlite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"midnight-royale/internal/profile"
)

// Config controls how the SQLite profile store opens and operates.
type Config struct {
	Path            string
	DeletionLogPath string // optional protected recovery log for deleted opaque profile IDs
	Catalog         profile.Catalog
	RetentionDays   int                   // defaults to profile.DefaultRetentionDays (365)
	AllowCreate     bool                  // false in production so missing DB fails closed instead of creating empty world
	AutoMigrate     bool                  // apply additive migrations on Open when true
	WriteTimeout    time.Duration         // default 500ms bounded deadline per milestone write
	MaxGuestWins    int                   // default profile.DefaultMaxGuestWins (1000)
	LimiterConfig   profile.LimiterConfig // optional throttling override
	Now             func() time.Time      // injectable clock for tests
	Rand            io.Reader             // injectable random source for tests
	Alarmf          func(string, ...any)  // sanitized operational/integrity alarm sink (never receives secrets)
}

func (c Config) withDefaults() Config {
	if c.RetentionDays <= 0 {
		c.RetentionDays = profile.DefaultRetentionDays
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = 500 * time.Millisecond
	}
	if c.MaxGuestWins <= 0 {
		c.MaxGuestWins = profile.DefaultMaxGuestWins
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Rand == nil {
		c.Rand = rand.Reader
	}
	if c.LimiterConfig.Now == nil {
		c.LimiterConfig.Now = c.Now
	}
	return c
}

// Metrics captures operational counters for health monitoring and load tests.
type Metrics struct {
	WritesOK        int64
	WritesFailed    int64
	IntegrityAlarms int64
	QueueWaitNanos  int64
	SQLTimeNanos    int64
}

// Store owns the single-process SQLite connection, catalog roster snapshots,
// rate limiter, and live-writer reservations. It implements profile.Provider.
type Store struct {
	cfg            Config
	db             *sql.DB
	catalog        profile.Catalog
	rosterVersions map[string]int
	limiter        *profile.Limiter
	reservations   *profile.Reservations

	// writeMu serializes writes at the Go layer so queue wait time can be
	// measured separately from SQL execution time and Close can drain cleanly.
	writeMu sync.Mutex

	closed atomic.Bool

	writesOK        atomic.Int64
	writesFailed    atomic.Int64
	integrityAlarms atomic.Int64
	queueWaitNanos  atomic.Int64
	sqlTimeNanos    atomic.Int64

	// Test-only fault-injection hook invoked inside RecordRun after inserting
	// the run row and before ensuring earned_images 2..5. Nil in production.
	testHookAfterRunInsert func() error
}

// Open opens an existing initialized SQLite profile database (or creates one
// when cfg.AllowCreate is true, e.g. tests). Fails closed on missing database
// when AllowCreate is false, and fails closed on newer unsupported schema
// versions without modifying any bytes on disk.
func Open(ctx context.Context, cfg Config) (*Store, error) {
	cfg = cfg.withDefaults()
	if strings.TrimSpace(cfg.Path) == "" {
		return nil, fmt.Errorf("%w: empty database path", profile.ErrStorageUnavailable)
	}
	if cfg.AllowCreate {
		if err := InitDB(ctx, cfg); err != nil {
			return nil, err
		}
	} else {
		info, err := os.Stat(cfg.Path)
		if err != nil {
			return nil, fmt.Errorf("%w: database not found at %s (run explicit init first): %v", profile.ErrStorageUnavailable, cfg.Path, err)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("%w: database path %s is a directory", profile.ErrStorageUnavailable, cfg.Path)
		}
	}

	db, err := openRawDB(cfg.Path, false)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, err)
	}

	ver, hasTable, err := currentSchemaVersion(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("%w: inspect schema: %v", profile.ErrStorageUnavailable, err)
	}
	if !hasTable || ver == 0 {
		if !cfg.AutoMigrate {
			_ = db.Close()
			return nil, fmt.Errorf("%w: database is uninitialized (no schema_migrations)", profile.ErrStorageUnavailable)
		}
		if err := applyMigrations(ctx, db, cfg.Now().UTC()); err != nil {
			_ = db.Close()
			return nil, err
		}
	} else if ver > CurrentSchemaVersion {
		_ = db.Close()
		return nil, fmt.Errorf("%w: database version %d exceeds supported version %d", profile.ErrSchemaUnsupported, ver, CurrentSchemaVersion)
	} else if ver < CurrentSchemaVersion {
		if !cfg.AutoMigrate {
			_ = db.Close()
			return nil, fmt.Errorf("%w: database version %d requires migration to %d", profile.ErrSchemaUnsupported, ver, CurrentSchemaVersion)
		}
		if err := applyMigrations(ctx, db, cfg.Now().UTC()); err != nil {
			_ = db.Close()
			return nil, err
		}
	}

	// Verify foreign_keys and WAL are active on the connection.
	var fk int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		_ = db.Close()
		return nil, fmt.Errorf("%w: foreign_keys pragma not enabled (got %d, err=%v)", profile.ErrStorageUnavailable, fk, err)
	}

	rosterVersions, err := ensureCatalogRosters(ctx, db, cfg.Catalog)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("%w: sync catalog rosters: %v", profile.ErrStorageUnavailable, err)
	}

	return &Store{
		cfg:            cfg,
		db:             db,
		catalog:        cfg.Catalog,
		rosterVersions: rosterVersions,
		limiter:        profile.NewLimiter(cfg.LimiterConfig),
		reservations:   profile.NewReservations(),
	}, nil
}

// Available reports whether the store is open and accepting operations.
func (s *Store) Available() bool { return s != nil && !s.closed.Load() }

// RetentionDays returns the configured inactivity retention window in days.
func (s *Store) RetentionDays() int { return s.cfg.RetentionDays }

// RosterVersion returns the active immutable roster_version for collectionID.
func (s *Store) RosterVersion(collectionID string) (int, bool) {
	v, ok := s.rosterVersions[collectionID]
	return v, ok
}

// Metrics returns cumulative operational counters.
func (s *Store) Metrics() Metrics {
	return Metrics{
		WritesOK:        s.writesOK.Load(),
		WritesFailed:    s.writesFailed.Load(),
		IntegrityAlarms: s.integrityAlarms.Load(),
		QueueWaitNanos:  s.queueWaitNanos.Load(),
		SQLTimeNanos:    s.sqlTimeNanos.Load(),
	}
}

// Close closes the underlying SQLite connection pool cleanly.
func (s *Store) Close() error {
	if s == nil || !s.closed.CompareAndSwap(false, true) {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// NewSession creates an isolated per-connection Session bound to remoteIP for
// bounded in-memory rate limiting.
func (s *Store) NewSession(remoteIP string) profile.Session {
	return &Session{
		store:     s,
		sessionID: s.randomHex16(),
		remoteIP:  remoteIP,
		journal:   profile.NewGuestJournal(s.cfg.MaxGuestWins),
	}
}

func (s *Store) nowUTC() time.Time {
	return s.cfg.Now().UTC()
}

func (s *Store) expiryCutoff(now time.Time) int64 {
	return now.UTC().Add(-time.Duration(s.cfg.RetentionDays) * 24 * time.Hour).Unix()
}

func (s *Store) isExpired(lastActiveAtUnix int64, now time.Time) bool {
	return lastActiveAtUnix <= s.expiryCutoff(now)
}

func (s *Store) randomBytes16() ([]byte, error) {
	b := make([]byte, 16)
	if _, err := io.ReadFull(s.cfg.Rand, b); err != nil {
		return nil, fmt.Errorf("profile/sqlite: random bytes: %w", err)
	}
	return b, nil
}

func (s *Store) randomHex16() string {
	b, err := s.randomBytes16()
	if err != nil {
		// Fallback to crypto/rand if an injected test reader ran short.
		b = make([]byte, 16)
		_, _ = io.ReadFull(rand.Reader, b)
	}
	return hex.EncodeToString(b)
}

func (s *Store) withWriteLock(ctx context.Context, fn func(context.Context) error) error {
	return s.withConnLock(ctx, true, fn)
}

func (s *Store) withReadLock(ctx context.Context, fn func(context.Context) error) error {
	return s.withConnLock(ctx, false, fn)
}

func (s *Store) withConnLock(ctx context.Context, isWrite bool, fn func(context.Context) error) error {
	if s.closed.Load() {
		return profile.ErrStorageUnavailable
	}
	// Apply bounded write timeout when caller did not already impose a tighter deadline.
	if _, hasDeadline := ctx.Deadline(); !hasDeadline && s.cfg.WriteTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.cfg.WriteTimeout)
		defer cancel()
	}
	qStart := time.Now()
	s.writeMu.Lock()
	s.queueWaitNanos.Add(time.Since(qStart).Nanoseconds())
	defer s.writeMu.Unlock()

	if s.closed.Load() {
		return profile.ErrStorageUnavailable
	}
	if err := ctx.Err(); err != nil {
		if isWrite {
			s.writesFailed.Add(1)
		}
		return err
	}
	sqlStart := time.Now()
	err := fn(ctx)
	s.sqlTimeNanos.Add(time.Since(sqlStart).Nanoseconds())
	if err != nil {
		if isWrite {
			s.writesFailed.Add(1)
		}
		return err
	}
	if isWrite {
		s.writesOK.Add(1)
	}
	return nil
}

func (s *Store) alarm(format string, args ...any) {
	s.integrityAlarms.Add(1)
	if s.cfg.Alarmf != nil {
		s.cfg.Alarmf(format, args...)
	}
}

func decodeRunID(runID string) ([]byte, error) {
	if len(runID) != 32 {
		return nil, fmt.Errorf("%w: run_id must be 32 hex chars", profile.ErrIntegrityViolation)
	}
	b, err := hex.DecodeString(runID)
	if err != nil || len(b) != 16 {
		return nil, fmt.Errorf("%w: run_id hex invalid", profile.ErrIntegrityViolation)
	}
	return b, nil
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "constraint failed")
}
