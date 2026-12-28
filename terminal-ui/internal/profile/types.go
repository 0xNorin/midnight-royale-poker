// Package profile defines Midnight Royale's online player-profile domain,
// Save Code cryptography and validation, nickname sanitization, pure progress
// summaries, bounded guest journaling, throttling, and single-writer
// reservations. It deliberately imports no SQL, SSH, HTTP, or UI packages so
// both the SSH server and the desktop client can share the same contract.
package profile

import (
	"context"
	"errors"
	"fmt"
	"time"

	"midnight-royale/internal/progress"
	"midnight-royale/internal/run"
)

const (
	// DefaultRetentionDays is the inactivity expiry window disclosed before
	// profile creation. Configurable per server deployment.
	DefaultRetentionDays = 365

	// SourceSSH identifies a server-authoritative run played over Wish SSH.
	SourceSSH = "ssh"
	// SourceDesktop identifies a run synced from an installed desktop client.
	SourceDesktop = "desktop"

	// MaxReasonableLostHands / MaxReasonableLostStages bound deduction counts
	// before arithmetic to prevent overflow or absurd payloads.
	MaxReasonableLostHands  = 100_000
	MaxReasonableLostStages = 10_000
)

var (
	ErrInvalidCode        = errors.New("profile: invalid save code format")
	ErrInvalidNickname    = errors.New("profile: invalid nickname")
	ErrCodeNotRecognized  = errors.New("profile: code not recognized or expired")
	ErrProfileInUse       = errors.New("profile: profile already open in another session")
	ErrRateLimited        = errors.New("profile: too many attempts; please wait and try again")
	ErrNotAttached        = errors.New("profile: no profile attached to session")
	ErrAlreadyAttached    = errors.New("profile: session already attached to a profile")
	ErrInvalidOperation   = errors.New("profile: invalid or expired confirmation token")
	ErrStorageUnavailable = errors.New("profile: profile storage unavailable")
	ErrSchemaUnsupported  = errors.New("profile: database schema version unsupported")
	ErrIntegrityViolation = errors.New("profile: run integrity violation")
	ErrGuestCapReached    = errors.New("profile: guest session reward cap reached")
	ErrSessionClosed      = errors.New("profile: session closed")
	ErrOfflineMode        = errors.New("profile: offline mode active")
	ErrSyncDisabled       = errors.New("profile: online sync is disabled")
	ErrLocalStorage       = errors.New("profile: local sync storage write failed")
)

// ImageEvent records one proven intermediate earned image (2..4). Image 5 is
// granted atomically inside RecordRun, never as a standalone image event.
type ImageEvent struct {
	CollectionID string
	CharacterID  string
	Image        int
	EarnedAt     time.Time
}

// Validate checks bounds for an intermediate earned-image event.
func (e ImageEvent) Validate() error {
	if e.CollectionID == "" || e.CharacterID == "" {
		return fmt.Errorf("%w: missing collection or character id", ErrIntegrityViolation)
	}
	if e.Image < progress.FirstEarnedArtworkImage || e.Image >= progress.FinalArtworkImage {
		return fmt.Errorf("%w: intermediate image %d out of range [2..4]", ErrIntegrityViolation, e.Image)
	}
	return nil
}

// RunEvent records one genuine completed character run. The server computes the
// authoritative Royal Score from LostHands and LostStages; terminal-supplied
// scores are never accepted.
type RunEvent struct {
	RunID        string
	CollectionID string
	CharacterID  string
	ScoreVersion int
	LostHands    int
	LostStages   int
	CompletedAt  time.Time
	Source       string // SourceSSH or SourceDesktop (defaults to SourceSSH)
}

// NormalizedSource returns SourceSSH when Source is empty.
func (e RunEvent) NormalizedSource() string {
	if e.Source == "" {
		return SourceSSH
	}
	return e.Source
}

// ValidateAndScore verifies run invariants and computes the authoritative score
// using run.RoyalScore.
func (e RunEvent) ValidateAndScore() (int, error) {
	if e.RunID == "" || len(e.RunID) > 64 {
		return 0, fmt.Errorf("%w: invalid run_id", ErrIntegrityViolation)
	}
	if e.CollectionID == "" || e.CharacterID == "" {
		return 0, fmt.Errorf("%w: missing collection or character id", ErrIntegrityViolation)
	}
	if e.ScoreVersion != progress.RoyalScoreVersion {
		return 0, fmt.Errorf("%w: unsupported score_version %d", ErrIntegrityViolation, e.ScoreVersion)
	}
	src := e.NormalizedSource()
	if src != SourceSSH && src != SourceDesktop {
		return 0, fmt.Errorf("%w: invalid source %q", ErrIntegrityViolation, src)
	}
	if e.LostHands < 0 || e.LostHands > MaxReasonableLostHands {
		return 0, fmt.Errorf("%w: lost_hands %d out of bounds", ErrIntegrityViolation, e.LostHands)
	}
	if e.LostStages < 0 || e.LostStages > MaxReasonableLostStages {
		return 0, fmt.Errorf("%w: lost_stages %d out of bounds", ErrIntegrityViolation, e.LostStages)
	}
	score := run.RoyalScore(e.LostHands, e.LostStages)
	if score < 0 || score > run.RoyalScoreBase || score%run.RoyalScoreLostHand != 0 {
		return 0, fmt.Errorf("%w: computed score %d violates v1 contract", ErrIntegrityViolation, score)
	}
	return score, nil
}

// RunRecord is one immutable historical completed run returned by paged history
// queries.
type RunRecord struct {
	RunID         string
	CollectionID  string
	CharacterID   string
	ScoreVersion  int
	RosterVersion int
	LostHands     int
	LostStages    int
	Score         int
	CompletedAt   time.Time
	Source        string
}

// RunHistoryPage is a bounded cursor-paginated slice of completed runs.
type RunHistoryPage struct {
	Runs            []RunRecord
	HasMore         bool
	NextBeforeTime  time.Time
	NextBeforeRunID string
}

// Snapshot is an isolated, freshly copied view of a player's attached profile.
// Callers own the returned maps and slices; no state is shared between sessions.
type Snapshot struct {
	Attached           bool
	Nickname           string
	Public             bool
	Data               progress.Data
	LastCollectionID   string
	LastCharacterID    string
	RetentionDays      int
	CanRevealLocalCode bool
}

// Clone returns a deep copy of Snapshot with independent progress maps/slices.
func (s Snapshot) Clone() Snapshot {
	out := s
	out.Data = cloneProgressData(s.Data)
	return out
}

func cloneProgressData(in progress.Data) progress.Data {
	out := progress.NewData()
	out.Version = in.Version
	if out.Version == 0 {
		out.Version = progress.CurrentVersion
	}
	out.ScoreVersion = in.ScoreVersion
	out.Preferences = in.Preferences
	if in.Preferences.SoundEffects != nil {
		v := *in.Preferences.SoundEffects
		out.Preferences.SoundEffects = &v
	}
	for colID, col := range in.Collections {
		dstCol := progress.CollectionProgress{
			Characters: make(map[string]progress.CharacterProgress, len(col.Characters)),
		}
		for charID, cp := range col.Characters {
			dstCP := progress.CharacterProgress{
				Completed: cp.Completed,
			}
			if len(cp.EarnedImages) > 0 {
				dstCP.EarnedImages = append([]int(nil), cp.EarnedImages...)
			}
			if cp.BestScore != nil {
				v := *cp.BestScore
				dstCP.BestScore = &v
			}
			dstCol.Characters[charID] = dstCP
		}
		out.Collections[colID] = dstCol
	}
	return out
}

// CreateResult is returned after a new profile transaction commits. SaveCode is
// returned once in display format (XXXX-XXXX-...) and must never be logged.
type CreateResult struct {
	SaveCode string
	Snapshot Snapshot
}

// RestoreChallenge is returned by PrepareRestore. When NeedsMerge is false the
// profile is already attached and Snapshot is populated. When NeedsMerge is
// true the profile is atomically reserved pending ConfirmRestore or
// CancelRestore.
type RestoreChallenge struct {
	Token       string
	Nickname    string
	NeedsMerge  bool
	GuestWins   int
	GuestImages int
	Snapshot    Snapshot
}

// RotateChallenge holds an uncommitted replacement Save Code candidate. The
// previous Save Code stays active until ConfirmRotateCode succeeds.
type RotateChallenge struct {
	Token       string
	NewSaveCode string
}

// GuestStats summarizes unsaved guest rewards held in memory for the current
// session.
type GuestStats struct {
	Wins       int
	Images     int
	MaxWins    int
	NearCap    bool
	AtCap      bool
	HasRewards bool
}

// Session is the narrow per-connection interface consumed by the game UI.
// Every implementation must be safe for concurrent Close() against in-flight
// writes and must never share mutable state across sessions.
type Session interface {
	Available() bool
	Attached() bool
	RetentionDays() int
	Snapshot() Snapshot
	GuestStats() GuestStats

	Create(ctx context.Context, nickname string) (CreateResult, error)
	PrepareRestore(ctx context.Context, rawCode string) (RestoreChallenge, error)
	ConfirmRestore(ctx context.Context, token string) (Snapshot, error)
	CancelRestore(ctx context.Context, token string) error

	RecordImage(ctx context.Context, ev ImageEvent) error
	RecordRun(ctx context.Context, ev RunEvent) error

	Rename(ctx context.Context, nickname string) (Snapshot, error)
	SetVisibility(ctx context.Context, public bool) (Snapshot, error)
	LocalSaveCode() string
	BeginRotateCode(ctx context.Context) (RotateChallenge, error)
	ConfirmRotateCode(ctx context.Context, token string) error
	CancelRotateCode(ctx context.Context, token string) error
	Delete(ctx context.Context, rawCode string) error

	ListRuns(ctx context.Context, limit int, beforeTime time.Time, beforeRunID string) (RunHistoryPage, error)

	Close() error
}

// SwitchableSession is optionally implemented by hosted SSH sessions that
// support atomically switching from one attached Profile ID to another while
// preserving the current profile if validation fails.
type SwitchableSession interface {
	SwitchCode(ctx context.Context, rawCode string) (Snapshot, error)
}

// DesktopSyncState describes the current local/online sync state for the
// installed desktop client. Hosted SSH sessions do not implement
// DesktopSyncSession.
type DesktopSyncState struct {
	OfflineLocked     bool   // true when --offline or MR_OFFLINE is active
	SyncEnabled       bool   // true only after explicit user opt-in (and not offline-locked)
	Remembered        bool   // true when user explicitly opted to remember sync across launches
	ConfigCorrupt     bool   // true when profile.sync.json was corrupt/unsupported (failed closed to OFF)
	ServerURL         string // configured sync server origin (e.g. https://play.0xnorin.app)
	HasSavedCode      bool   // true when a valid profile.code exists locally on disk
	PendingOutboxRuns int    // unsynced runs waiting in profile.outbox.json
	PendingOutboxImgs int    // unsynced images waiting in profile.outbox.json
	RotateSavePending bool   // true when server rotated the Save Code but local persistence failed
}

// DesktopSyncSession is implemented by the installed desktop remote sync
// client so the Profile UI can drive explicit opt-in, remembered-sync
// preference, pre-upload outbox confirmation, and non-destructive sync
// disable without importing HTTP packages into internal/profile.
type DesktopSyncSession interface {
	Session
	DesktopSyncState() DesktopSyncState
	SyncEpoch() uint64

	CreateDesktop(ctx context.Context, nickname string, remember, includeOutbox bool) (CreateResult, error)
	ResumeDesktop(ctx context.Context, remember, includeOutbox bool) (Snapshot, error)
	VerifyExistingCode(ctx context.Context, rawCode string) (Snapshot, error)
	LinkExistingDesktop(ctx context.Context, rawCode string, remember, includeOutbox bool) (Snapshot, error)
	SetRememberSync(remember bool) error
	DisableSync() error
	RetrySaveRotatedCode() error
	ConfirmManualRotatedCodeBackup() error
}

// Provider mints one isolated Session per SSH connection (or desktop process).
type Provider interface {
	NewSession(remoteIP string) Session
	Available() bool
	RetentionDays() int
	Close() error
}

// UnavailableProvider returns sessions that report Available() == false while
// allowing pure in-memory guest play. Used when a previously initialized
// database is missing or fails health checks on startup.
type UnavailableProvider struct {
	retentionDays int
}

// NewUnavailableProvider builds a fail-closed provider that surfaces
// "Saves unavailable · Guest only" without touching storage.
func NewUnavailableProvider(retentionDays int) *UnavailableProvider {
	if retentionDays <= 0 {
		retentionDays = DefaultRetentionDays
	}
	return &UnavailableProvider{retentionDays: retentionDays}
}

func (p *UnavailableProvider) Available() bool    { return false }
func (p *UnavailableProvider) RetentionDays() int { return p.retentionDays }
func (p *UnavailableProvider) Close() error       { return nil }
func (p *UnavailableProvider) NewSession(string) Session {
	return &unavailableSession{retentionDays: p.retentionDays, journal: NewGuestJournal(DefaultMaxGuestWins)}
}

type unavailableSession struct {
	retentionDays int
	journal       *GuestJournal
}

func (s *unavailableSession) Available() bool    { return false }
func (s *unavailableSession) Attached() bool     { return false }
func (s *unavailableSession) RetentionDays() int { return s.retentionDays }
func (s *unavailableSession) Snapshot() Snapshot {
	return Snapshot{Data: progress.NewData(), RetentionDays: s.retentionDays}
}
func (s *unavailableSession) GuestStats() GuestStats { return s.journal.Stats() }
func (s *unavailableSession) Create(context.Context, string) (CreateResult, error) {
	return CreateResult{}, ErrStorageUnavailable
}
func (s *unavailableSession) PrepareRestore(context.Context, string) (RestoreChallenge, error) {
	return RestoreChallenge{}, ErrStorageUnavailable
}
func (s *unavailableSession) ConfirmRestore(context.Context, string) (Snapshot, error) {
	return Snapshot{}, ErrStorageUnavailable
}
func (s *unavailableSession) CancelRestore(context.Context, string) error { return nil }
func (s *unavailableSession) RecordImage(_ context.Context, ev ImageEvent) error {
	return s.journal.AddImage(ev)
}
func (s *unavailableSession) RecordRun(_ context.Context, ev RunEvent) error {
	return s.journal.AddRun(ev)
}
func (s *unavailableSession) Rename(context.Context, string) (Snapshot, error) {
	return Snapshot{}, ErrStorageUnavailable
}
func (s *unavailableSession) SetVisibility(context.Context, bool) (Snapshot, error) {
	return Snapshot{}, ErrStorageUnavailable
}
func (s *unavailableSession) LocalSaveCode() string { return "" }
func (s *unavailableSession) BeginRotateCode(context.Context) (RotateChallenge, error) {
	return RotateChallenge{}, ErrStorageUnavailable
}
func (s *unavailableSession) ConfirmRotateCode(context.Context, string) error {
	return ErrStorageUnavailable
}
func (s *unavailableSession) CancelRotateCode(context.Context, string) error { return nil }
func (s *unavailableSession) Delete(context.Context, string) error {
	return ErrStorageUnavailable
}
func (s *unavailableSession) ListRuns(context.Context, int, time.Time, string) (RunHistoryPage, error) {
	return RunHistoryPage{}, ErrStorageUnavailable
}
func (s *unavailableSession) Close() error {
	s.journal.Clear()
	return nil
}
