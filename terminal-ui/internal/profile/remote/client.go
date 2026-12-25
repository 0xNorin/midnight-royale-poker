// Package remote implements Midnight Royale's opt-in desktop profile sync
// client over HTTPS using Go's standard library only (zero SQLite, zero SSH).
//
// Design goals for installed desktop play:
//   - Offline-first by default: zero DNS lookups, zero HTTP requests, zero
//     profile creation, zero background goroutines, and zero upload queueing
//     until the player explicitly opts into online sync under Profile.
//   - Fail-closed upgrades & settings: existing profile.code / outbox files
//     from earlier versions or an ambiguous/corrupt profile.sync.json always
//     default to local-only mode while preserving local saves, codes, and old
//     queues.
//   - Coherent local persistence: updates to outbox, sync consent, and local
//     Save Code are persisted with strict error checking, profile-digest
//     binding (never storing plaintext codes in JSON), and rollback on partial
//     write failures so declined queues or previous-user queues can never be
//     uploaded automatically and failed switches never replace the old code.
//   - Hard offline override: OfflineLocked (--offline or MR_OFFLINE) blocks
//     every network path, including remembered sync and manual online actions.
//   - Non-destructive disable: turning off sync immediately cancels in-flight
//     work, bumps the sync epoch so late responses cannot overwrite local
//     progress, stops exit/background attempts, and keeps local saves intact.
package remote

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"midnight-royale/internal/profile"
	"midnight-royale/internal/progress"
)

const (
	// DefaultServerURL is the hosted Midnight Royale profile & high scores origin.
	DefaultServerURL = "https://play.0xnorin.app"

	codeFilename      = "profile.code"
	outboxFilename    = "profile.outbox.json"
	syncPrefFilename  = "profile.sync.json"
	syncPrefVersion   = 1
	maxSyncPrefBytes  = 4096
	httpTimeout       = 4 * time.Second
	defaultStartDelay = 250 * time.Millisecond
)

// Config configures the installed desktop profile sync session.
type Config struct {
	ServerURL     string                                    // e.g. https://play.0xnorin.app
	DataDir       string                                    // user appdata directory (stores 0600 profile files)
	OfflineLocked bool                                      // true when --offline or MR_OFFLINE blocks all network access
	HTTPClient    *http.Client                              // optional override for tests
	StartupDelay  time.Duration                             // optional delay before StartAutoSync dials the server (defaults to 250ms)
	OnSync        func(epoch uint64, snap profile.Snapshot) // optional callback invoked after remembered/background sync succeeds
}

type syncPrefRecord struct {
	Version     int    `json:"version"`
	SyncEnabled *bool  `json:"sync_enabled"`
	CodeDigest  string `json:"code_digest,omitempty"`
}

type outboxImage struct {
	CollectionID string `json:"collection_id"`
	CharacterID  string `json:"character_id"`
	Image        int    `json:"image"`
	EarnedAtUnix int64  `json:"earned_at_unix,omitempty"`
}

type outboxRun struct {
	RunID           string `json:"run_id"`
	CollectionID    string `json:"collection_id"`
	CharacterID     string `json:"character_id"`
	ScoreVersion    int    `json:"score_version"`
	LostHands       int    `json:"lost_hands"`
	LostStages      int    `json:"lost_stages"`
	CompletedAtUnix int64  `json:"completed_at_unix,omitempty"`
}

type outboxData struct {
	// CodeDigest binds active Images/Runs to the SHA-256 digest of the Save
	// Code that owns them. Active items lacking a matching digest (for example,
	// legacy 2.4.0 queues or another profile's queue) are never auto-uploaded
	// by StartAutoSync or SyncNow.
	CodeDigest     string        `json:"code_digest,omitempty"`
	Images         []outboxImage `json:"images,omitempty"`
	Runs           []outboxRun   `json:"runs,omitempty"`
	DeferredImages []outboxImage `json:"deferred_images,omitempty"`
	DeferredRuns   []outboxRun   `json:"deferred_runs,omitempty"`
}

func (o outboxData) clone() outboxData {
	return outboxData{
		CodeDigest:     o.CodeDigest,
		Images:         slices.Clone(o.Images),
		Runs:           slices.Clone(o.Runs),
		DeferredImages: slices.Clone(o.DeferredImages),
		DeferredRuns:   slices.Clone(o.DeferredRuns),
	}
}

func (o outboxData) isCompletelyEmpty() bool {
	return len(o.Images) == 0 && len(o.Runs) == 0 &&
		len(o.DeferredImages) == 0 && len(o.DeferredRuns) == 0
}

// Session implements profile.DesktopSyncSession for the installed desktop
// client with strictly opt-in online sync, local Save Code preservation, and
// fail-closed offline behavior.
type Session struct {
	baseURL       string
	codePath      string
	outboxPath    string
	syncPrefPath  string
	offlineLocked bool
	client        *http.Client
	startupDelay  time.Duration
	onSync        func(uint64, profile.Snapshot)

	syncMu sync.Mutex // serializes state-changing sync / enable / link calls

	mu                     sync.Mutex
	closed                 bool
	autoStarted            bool
	syncEnabled            bool
	remembered             bool
	configCorrupt          bool
	outboxCorrupt          bool
	online                 bool
	syncEpoch              uint64
	localCode              string // formatted 34-char Save Code persisted locally at 0600
	pendingRotatedCode     string // valid new Save Code confirmed by server awaiting local save or manual backup
	pendingRotatedRemember bool   // original Remember preference preserved across local save retries
	snap                   profile.Snapshot
	outbox                 outboxData
	syncCtx                context.Context
	syncCancel             context.CancelFunc
	bgWG                   sync.WaitGroup

	// testWriteHook optionally injects deterministic per-step local storage
	// errors in tests (steps: "outbox", "sync_pref", "code"). Nil in production.
	testWriteHook func(step, path string) error
}

var _ profile.DesktopSyncSession = (*Session)(nil)

// NewSession loads any locally saved Save Code, offline outbox, and explicit
// sync preference from cfg.DataDir without performing any network I/O, writing
// any files, or starting any background goroutines.
func NewSession(cfg Config) *Session {
	base := strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	if base == "" {
		base = DefaultServerURL
	}
	var httpClient *http.Client
	if !cfg.OfflineLocked {
		httpClient = cfg.HTTPClient
		if httpClient == nil {
			httpClient = &http.Client{Timeout: httpTimeout}
		}
	}
	delay := cfg.StartupDelay
	if delay == 0 {
		delay = defaultStartDelay
	}
	syncCtx, syncCancel := context.WithCancel(context.Background())
	s := &Session{
		baseURL:       base,
		codePath:      filepath.Join(cfg.DataDir, codeFilename),
		outboxPath:    filepath.Join(cfg.DataDir, outboxFilename),
		syncPrefPath:  filepath.Join(cfg.DataDir, syncPrefFilename),
		offlineLocked: cfg.OfflineLocked,
		client:        httpClient,
		startupDelay:  delay,
		onSync:        cfg.OnSync,
		syncEpoch:     1,
		online:        !cfg.OfflineLocked,
		syncCtx:       syncCtx,
		syncCancel:    syncCancel,
		snap: profile.Snapshot{
			Data:               progress.NewData(),
			RetentionDays:      profile.DefaultRetentionDays,
			CanRevealLocalCode: false,
		},
	}
	s.loadLocalState()
	return s
}

func codeDigestHex(code string) string {
	norm, _, err := profile.NormalizeCode(code)
	if err != nil {
		return ""
	}
	digest, err := profile.HashCode(norm)
	if err != nil {
		return ""
	}
	return hex.EncodeToString(digest[:])
}

func isValidDigestHex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (s *Session) loadLocalState() {
	if raw, err := os.ReadFile(s.codePath); err == nil {
		if _, formatted, err := profile.NormalizeCode(strings.TrimSpace(string(raw))); err == nil {
			s.localCode = formatted
			s.snap.CanRevealLocalCode = true
		}
	}
	if raw, err := os.ReadFile(s.outboxPath); err == nil {
		var ob outboxData
		if err := json.Unmarshal(raw, &ob); err == nil {
			s.outbox = ob
		} else {
			s.outboxCorrupt = true
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		s.outboxCorrupt = true
	}

	remembered, prefDigest, corrupt := loadSyncPref(s.syncPrefPath)
	s.remembered = remembered
	s.configCorrupt = corrupt
	if corrupt || !remembered {
		return
	}
	// Only an explicit persisted opt-in paired with a matching local Save Code
	// (and no offline lock) may arm remembered sync. Missing code, digest
	// mismatch (e.g. interrupted switch), or corrupt settings always fail
	// closed to local-only mode and never auto-create.
	if s.localCode == "" {
		return
	}
	localDigest := codeDigestHex(s.localCode)
	if prefDigest != "" && prefDigest != localDigest {
		s.remembered = false
		s.configCorrupt = true
		return
	}
	if !s.offlineLocked {
		s.syncEnabled = true
		s.snap.Attached = true
		s.snap.CanRevealLocalCode = true
	}
}

// loadSyncPref parses profile.sync.json strictly token-by-token. It requires
// exact-case field names, exact JSON types, exactly one "version" (integer 1)
// and one "sync_enabled" (boolean), optional single "code_digest" (64-char
// lowercase hex), no duplicate keys in any order, no unknown fields, and no
// trailing tokens. Any ambiguity fails closed with (false, "", true).
func loadSyncPref(path string) (enabled bool, codeDigest string, corrupt bool) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, "", false
	}
	if err != nil {
		return false, "", true
	}
	defer f.Close()
	payload, err := io.ReadAll(io.LimitReader(f, maxSyncPrefBytes+1))
	if err != nil || len(payload) > maxSyncPrefBytes {
		return false, "", true
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil {
		return false, "", true
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return false, "", true
	}

	var (
		seenVersion     bool
		seenSyncEnabled bool
		seenCodeDigest  bool
		versionOK       bool
		syncVal         bool
		digestVal       string
	)

	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return false, "", true
		}
		key, ok := keyTok.(string)
		if !ok {
			return false, "", true
		}
		switch key {
		case "version":
			if seenVersion {
				return false, "", true
			}
			seenVersion = true
			valTok, err := dec.Token()
			if err != nil {
				return false, "", true
			}
			num, ok := valTok.(json.Number)
			if !ok || string(num) != fmt.Sprintf("%d", syncPrefVersion) {
				return false, "", true
			}
			versionOK = true
		case "sync_enabled":
			if seenSyncEnabled {
				return false, "", true
			}
			seenSyncEnabled = true
			valTok, err := dec.Token()
			if err != nil {
				return false, "", true
			}
			b, ok := valTok.(bool)
			if !ok {
				return false, "", true
			}
			syncVal = b
		case "code_digest":
			if seenCodeDigest {
				return false, "", true
			}
			seenCodeDigest = true
			valTok, err := dec.Token()
			if err != nil {
				return false, "", true
			}
			str, ok := valTok.(string)
			if !ok || !isValidDigestHex(str) {
				return false, "", true
			}
			digestVal = str
		default:
			// Unknown key or wrong casing.
			return false, "", true
		}
	}

	endTok, err := dec.Token()
	if err != nil {
		return false, "", true
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return false, "", true
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return false, "", true
	}
	if !seenVersion || !versionOK || !seenSyncEnabled {
		return false, "", true
	}
	return syncVal, digestVal, false
}

type fileSnapshot struct {
	existed bool
	data    []byte
}

func captureFile(path string) (fileSnapshot, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fileSnapshot{existed: false}, nil
	}
	if err != nil {
		return fileSnapshot{}, fmt.Errorf("%w: read %s: %v", profile.ErrLocalStorage, filepath.Base(path), err)
	}
	return fileSnapshot{existed: true, data: b}, nil
}

func restoreFile(path string, snap fileSnapshot) {
	if !snap.existed {
		_ = os.Remove(path)
		return
	}
	_ = writeAtomic0600(path, snap.data)
}

func writeAtomic0600(path string, payload []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("%w: mkdir: %v", profile.ErrLocalStorage, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return fmt.Errorf("%w: create temp: %v", profile.ErrLocalStorage, err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("%w: chmod: %v", profile.ErrLocalStorage, err)
	}
	if _, err := tmp.Write(payload); err != nil {
		return fmt.Errorf("%w: write: %v", profile.ErrLocalStorage, err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("%w: sync: %v", profile.ErrLocalStorage, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("%w: close: %v", profile.ErrLocalStorage, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("%w: rename: %v", profile.ErrLocalStorage, err)
	}
	committed = true
	return nil
}

func writeSyncPrefFile(path string, enabled bool, digest string) error {
	v := enabled
	rec := syncPrefRecord{
		Version:     syncPrefVersion,
		SyncEnabled: &v,
	}
	if enabled && isValidDigestHex(digest) {
		rec.CodeDigest = digest
	}
	payload, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: marshal sync pref: %v", profile.ErrLocalStorage, err)
	}
	payload = append(payload, '\n')
	return writeAtomic0600(path, payload)
}

func writeOutboxFile(path string, ob outboxData) error {
	if ob.isCompletelyEmpty() {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w: remove outbox: %v", profile.ErrLocalStorage, err)
		}
		return nil
	}
	raw, err := json.Marshal(ob)
	if err != nil {
		return fmt.Errorf("%w: marshal outbox: %v", profile.ErrLocalStorage, err)
	}
	return writeAtomic0600(path, raw)
}

func deferOutboxItems(in outboxData) outboxData {
	out := in.clone()
	if len(out.Images) == 0 && len(out.Runs) == 0 {
		out.CodeDigest = ""
		return out
	}
	seenImg := make(map[string]struct{}, len(out.DeferredImages))
	for _, img := range out.DeferredImages {
		seenImg[fmt.Sprintf("%s/%s/%d", img.CollectionID, img.CharacterID, img.Image)] = struct{}{}
	}
	for _, img := range out.Images {
		k := fmt.Sprintf("%s/%s/%d", img.CollectionID, img.CharacterID, img.Image)
		if _, dup := seenImg[k]; !dup {
			seenImg[k] = struct{}{}
			out.DeferredImages = append(out.DeferredImages, img)
		}
	}
	seenRun := make(map[string]struct{}, len(out.DeferredRuns))
	for _, r := range out.DeferredRuns {
		seenRun[r.RunID] = struct{}{}
	}
	for _, r := range out.Runs {
		if _, dup := seenRun[r.RunID]; !dup {
			seenRun[r.RunID] = struct{}{}
			out.DeferredRuns = append(out.DeferredRuns, r)
		}
	}
	out.Images = nil
	out.Runs = nil
	out.CodeDigest = ""
	return out
}

func subtractFlushedOutbox(cur, flushed outboxData, ownerDigest string) outboxData {
	out := cur.clone()
	if len(flushed.Images) > 0 && len(out.Images) > 0 {
		flushedSet := make(map[string]struct{}, len(flushed.Images))
		for _, img := range flushed.Images {
			flushedSet[fmt.Sprintf("%s/%s/%d", img.CollectionID, img.CharacterID, img.Image)] = struct{}{}
		}
		kept := out.Images[:0]
		for _, img := range out.Images {
			if _, done := flushedSet[fmt.Sprintf("%s/%s/%d", img.CollectionID, img.CharacterID, img.Image)]; !done {
				kept = append(kept, img)
			}
		}
		out.Images = kept
	}
	if len(flushed.Runs) > 0 && len(out.Runs) > 0 {
		flushedRuns := make(map[string]struct{}, len(flushed.Runs))
		for _, r := range flushed.Runs {
			flushedRuns[r.RunID] = struct{}{}
		}
		kept := out.Runs[:0]
		for _, r := range out.Runs {
			if _, done := flushedRuns[r.RunID]; !done {
				kept = append(kept, r)
			}
		}
		out.Runs = kept
	}
	if len(out.Images) == 0 && len(out.Runs) == 0 {
		out.CodeDigest = ""
	} else if ownerDigest != "" {
		out.CodeDigest = ownerDigest
	}
	return out
}

// commitFilesLocked persists outbox -> syncPref (digest-bound) -> code in a
// crash-safe order with rollback on any partial write/rename/remove failure.
// In-memory state is never mutated unless every required file succeeds.
func (s *Session) commitFilesLocked(writeCode bool, newCode string, remember bool, nextOutbox outboxData) error {
	if s.outboxCorrupt {
		return fmt.Errorf("%w: existing outbox file is unreadable", profile.ErrLocalStorage)
	}
	targetCode := s.localCode
	if writeCode {
		targetCode = newCode
	}
	targetDigest := codeDigestHex(targetCode)

	oldOutboxSnap, err := captureFile(s.outboxPath)
	if err != nil {
		return err
	}
	oldSyncSnap, err := captureFile(s.syncPrefPath)
	if err != nil {
		return err
	}
	var oldCodeSnap fileSnapshot
	if writeCode {
		oldCodeSnap, err = captureFile(s.codePath)
		if err != nil {
			return err
		}
	}

	// 1. Outbox MUST be persisted first so a declined or previous-profile queue
	// can never survive as active after consent/code is written.
	if s.testWriteHook != nil {
		if err := s.testWriteHook("outbox", s.outboxPath); err != nil {
			return err
		}
	}
	if err := writeOutboxFile(s.outboxPath, nextOutbox); err != nil {
		return err
	}
	// 2. Consent preference (bound to targetDigest when enabled) is written
	// before replacing profile.code; failure rolls back outbox and never touches
	// the existing local Save Code.
	if s.testWriteHook != nil {
		if err := s.testWriteHook("sync_pref", s.syncPrefPath); err != nil {
			restoreFile(s.outboxPath, oldOutboxSnap)
			return err
		}
	}
	if err := writeSyncPrefFile(s.syncPrefPath, remember, targetDigest); err != nil {
		restoreFile(s.outboxPath, oldOutboxSnap)
		return err
	}
	// 3. Local Save Code is written last; failure rolls back both syncPref and
	// outbox so on-disk state remains coherent with the original code.
	if writeCode {
		if s.testWriteHook != nil {
			if err := s.testWriteHook("code", s.codePath); err != nil {
				restoreFile(s.syncPrefPath, oldSyncSnap)
				restoreFile(s.outboxPath, oldOutboxSnap)
				return err
			}
		}
		if err := writeAtomic0600(s.codePath, []byte(newCode+"\n")); err != nil {
			restoreFile(s.syncPrefPath, oldSyncSnap)
			restoreFile(s.outboxPath, oldOutboxSnap)
			_ = oldCodeSnap // original code file remained untouched on failure
			return err
		}
	}
	return nil
}

func (s *Session) preflightCommitPathsLocked(writeCode bool) error {
	if s.outboxCorrupt {
		return fmt.Errorf("%w: existing outbox file is unreadable", profile.ErrLocalStorage)
	}
	if _, err := captureFile(s.outboxPath); err != nil {
		return err
	}
	if _, err := captureFile(s.syncPrefPath); err != nil {
		return err
	}
	if writeCode {
		if _, err := captureFile(s.codePath); err != nil {
			return err
		}
	}
	return nil
}

func (s *Session) disarmSyncPrefBestEffortLocked() {
	if s.offlineLocked {
		return
	}
	if s.testWriteHook != nil {
		if err := s.testWriteHook("sync_pref", s.syncPrefPath); err != nil {
			return
		}
	}
	_ = writeSyncPrefFile(s.syncPrefPath, false, "")
}

func (s *Session) saveSyncPrefLocked(enabled bool) error {
	digest := ""
	if enabled {
		digest = codeDigestHex(s.localCode)
	}
	if err := writeSyncPrefFile(s.syncPrefPath, enabled, digest); err != nil {
		return err
	}
	s.remembered = enabled
	s.configCorrupt = false
	return nil
}

func (s *Session) resetSyncContextLocked() context.CancelFunc {
	oldCancel := s.syncCancel
	s.syncEpoch++
	if !s.closed {
		s.syncCtx, s.syncCancel = context.WithCancel(context.Background())
	} else {
		s.syncCancel = nil
	}
	return oldCancel
}

// StartAutoSync kicks off background synchronization ONLY when the player has
// explicitly opted into remembered sync, a valid local Save Code exists, and
// offline mode is not active. It must be invoked only after the startup flow
// (opening + 18+ / future Check-in gate) has completed. It never creates a new
// profile and never uploads unbound/declined outbox items.
func (s *Session) StartAutoSync(parent context.Context) {
	s.mu.Lock()
	if s.closed || s.offlineLocked || !s.syncEnabled || !s.remembered || s.localCode == "" || s.autoStarted {
		s.mu.Unlock()
		return
	}
	s.autoStarted = true
	delay := s.startupDelay
	syncCtx := s.syncCtx
	epoch := s.syncEpoch
	s.bgWG.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.bgWG.Done()
		ctx, cancelParent := context.WithCancel(syncCtx)
		defer cancelParent()
		if parent != nil && parent.Done() != nil {
			go func() {
				select {
				case <-parent.Done():
					cancelParent()
				case <-ctx.Done():
				}
			}()
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		syncCallCtx, cancelCall := context.WithTimeout(ctx, httpTimeout)
		defer cancelCall()
		_ = s.syncForEpoch(syncCallCtx, epoch)
	}()
}

// SyncNow performs one synchronous outbox flush + snapshot refresh for an
// explicitly enabled, linked desktop profile. It never auto-creates a profile,
// never uploads unbound/other-profile queues, and refuses to dial when sync is
// disabled or offline mode is active.
func (s *Session) SyncNow(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.ErrSessionClosed
	}
	if s.offlineLocked {
		s.mu.Unlock()
		return profile.ErrOfflineMode
	}
	if !s.syncEnabled {
		s.mu.Unlock()
		return profile.ErrSyncDisabled
	}
	if s.localCode == "" {
		s.mu.Unlock()
		return profile.ErrNotAttached
	}
	epoch := s.syncEpoch
	s.mu.Unlock()
	return s.syncForEpoch(ctx, epoch)
}

func (s *Session) syncForEpoch(ctx context.Context, epoch uint64) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.ErrSessionClosed
	}
	if s.offlineLocked {
		s.mu.Unlock()
		return profile.ErrOfflineMode
	}
	if !s.syncEnabled || s.syncEpoch != epoch {
		s.mu.Unlock()
		return profile.ErrSyncDisabled
	}
	code := s.localCode
	if code == "" {
		s.mu.Unlock()
		return profile.ErrNotAttached
	}
	curDigest := codeDigestHex(code)
	var ob outboxData
	// Only flush active outbox items explicitly bound to the active Save Code.
	// Legacy (empty digest) or other-profile items are never uploaded here.
	if curDigest != "" && s.outbox.CodeDigest == curDigest {
		ob = outboxData{
			Images: slices.Clone(s.outbox.Images),
			Runs:   slices.Clone(s.outbox.Runs),
		}
	}
	s.mu.Unlock()

	var resp struct {
		Snapshot profile.Snapshot `json:"snapshot"`
	}
	var err error
	if len(ob.Images) > 0 || len(ob.Runs) > 0 {
		err = s.doJSON(ctx, http.MethodPost, "/api/profile/sync", code, struct {
			Images []outboxImage `json:"images,omitempty"`
			Runs   []outboxRun   `json:"runs,omitempty"`
		}{Images: ob.Images, Runs: ob.Runs}, &resp)
	} else {
		err = s.doJSON(ctx, http.MethodGet, "/api/profile/snapshot", code, nil, &resp)
	}
	if err != nil {
		if errors.Is(err, profile.ErrCodeNotRecognized) {
			// Never keep auto-syncing with a code the server already invalidated.
			s.mu.Lock()
			if !s.closed && s.syncEnabled && s.syncEpoch == epoch {
				oldCancel := s.resetSyncContextLocked()
				s.syncEnabled = false
				s.remembered = false
				s.autoStarted = false
				s.snap.Attached = false
				s.disarmSyncPrefBestEffortLocked()
				s.mu.Unlock()
				if oldCancel != nil {
					oldCancel()
				}
				return err
			}
			s.mu.Unlock()
			return err
		}
		s.markReachability(err, epoch)
		return err
	}

	s.mu.Lock()
	// Discard late responses if sync was turned off, switched, or closed while
	// the HTTP request was in flight so local progress is never overwritten.
	if s.closed || s.offlineLocked || !s.syncEnabled || s.syncEpoch != epoch {
		s.mu.Unlock()
		return profile.ErrSyncDisabled
	}
	if len(ob.Images) > 0 || len(ob.Runs) > 0 {
		nextOB := subtractFlushedOutbox(s.outbox, ob, curDigest)
		if err := writeOutboxFile(s.outboxPath, nextOB); err != nil {
			s.mu.Unlock()
			return err
		}
		s.outbox = nextOB
	}
	resp.Snapshot.Attached = true
	resp.Snapshot.CanRevealLocalCode = true
	s.snap = resp.Snapshot.Clone()
	s.online = true
	snapCopy := s.snap.Clone()
	cb := s.onSync
	s.mu.Unlock()

	if cb != nil {
		cb(epoch, snapCopy)
	}
	return nil
}

func (s *Session) markReachability(err error, epoch uint64) {
	if errors.Is(err, profile.ErrStorageUnavailable) {
		s.mu.Lock()
		if !s.closed && s.syncEnabled && s.syncEpoch == epoch {
			s.online = false
		}
		s.mu.Unlock()
	}
}

// --- profile.DesktopSyncSession implementation ---

func (s *Session) DesktopSyncState() profile.DesktopSyncState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return profile.DesktopSyncState{
		OfflineLocked:     s.offlineLocked,
		SyncEnabled:       s.syncEnabled && !s.offlineLocked && s.pendingRotatedCode == "",
		Remembered:        s.remembered,
		ConfigCorrupt:     s.configCorrupt,
		ServerURL:         s.baseURL,
		HasSavedCode:      s.localCode != "",
		PendingOutboxRuns: len(s.outbox.Runs),
		PendingOutboxImgs: len(s.outbox.Images),
		RotateSavePending: s.pendingRotatedCode != "",
	}
}

func (s *Session) SyncEpoch() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.syncEpoch
}

func (s *Session) CreateDesktop(ctx context.Context, rawNickname string, remember, includeOutbox bool) (profile.CreateResult, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.CreateResult{}, profile.ErrSessionClosed
	}
	if s.offlineLocked {
		s.mu.Unlock()
		return profile.CreateResult{}, profile.ErrOfflineMode
	}
	if s.outboxCorrupt {
		s.mu.Unlock()
		return profile.CreateResult{}, fmt.Errorf("%w: existing outbox file is unreadable", profile.ErrLocalStorage)
	}
	var ob outboxData
	if includeOutbox {
		ob = outboxData{
			Images: slices.Clone(s.outbox.Images),
			Runs:   slices.Clone(s.outbox.Runs),
		}
	}
	s.mu.Unlock()

	nick, err := profile.NormalizeNickname(rawNickname)
	if err != nil {
		return profile.CreateResult{}, err
	}

	reqPayload := struct {
		Nickname string        `json:"nickname,omitempty"`
		Images   []outboxImage `json:"images,omitempty"`
		Runs     []outboxRun   `json:"runs,omitempty"`
	}{Nickname: nick, Images: ob.Images, Runs: ob.Runs}

	var resp struct {
		SaveCode string           `json:"save_code"`
		Snapshot profile.Snapshot `json:"snapshot"`
	}
	if err := s.doJSON(ctx, http.MethodPost, "/api/profile/create", "", reqPayload, &resp); err != nil {
		return profile.CreateResult{}, err
	}
	_, formatted, err := profile.NormalizeCode(resp.SaveCode)
	if err != nil {
		return profile.CreateResult{}, fmt.Errorf("%w: invalid save code from server", profile.ErrStorageUnavailable)
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.CreateResult{}, profile.ErrSessionClosed
	}
	if s.offlineLocked {
		s.mu.Unlock()
		return profile.CreateResult{}, profile.ErrOfflineMode
	}
	newDigest := codeDigestHex(formatted)
	var nextOB outboxData
	if includeOutbox {
		nextOB = subtractFlushedOutbox(s.outbox, ob, newDigest)
	} else {
		nextOB = deferOutboxItems(s.outbox)
	}
	if err := s.commitFilesLocked(true, formatted, remember, nextOB); err != nil {
		s.mu.Unlock()
		return profile.CreateResult{}, err
	}
	oldCancel := s.resetSyncContextLocked()
	s.localCode = formatted
	s.remembered = remember
	s.configCorrupt = false
	s.syncEnabled = true
	s.autoStarted = true
	s.online = true
	s.outbox = nextOB
	resp.Snapshot.Attached = true
	resp.Snapshot.CanRevealLocalCode = true
	s.snap = resp.Snapshot.Clone()
	out := profile.CreateResult{SaveCode: formatted, Snapshot: s.snap.Clone()}
	s.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	return out, nil
}

func (s *Session) ResumeDesktop(ctx context.Context, remember, includeOutbox bool) (profile.Snapshot, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.Snapshot{}, profile.ErrSessionClosed
	}
	if s.offlineLocked {
		s.mu.Unlock()
		return profile.Snapshot{}, profile.ErrOfflineMode
	}
	if s.outboxCorrupt {
		s.mu.Unlock()
		return profile.Snapshot{}, fmt.Errorf("%w: existing outbox file is unreadable", profile.ErrLocalStorage)
	}
	code := s.localCode
	if code == "" {
		s.mu.Unlock()
		return profile.Snapshot{}, profile.ErrNotAttached
	}
	var ob outboxData
	if includeOutbox {
		ob = outboxData{
			Images: slices.Clone(s.outbox.Images),
			Runs:   slices.Clone(s.outbox.Runs),
		}
	}
	s.mu.Unlock()

	var resp struct {
		Snapshot profile.Snapshot `json:"snapshot"`
	}
	var err error
	if len(ob.Images) > 0 || len(ob.Runs) > 0 {
		err = s.doJSON(ctx, http.MethodPost, "/api/profile/sync", code, struct {
			Images []outboxImage `json:"images,omitempty"`
			Runs   []outboxRun   `json:"runs,omitempty"`
		}{Images: ob.Images, Runs: ob.Runs}, &resp)
	} else {
		err = s.doJSON(ctx, http.MethodGet, "/api/profile/snapshot", code, nil, &resp)
	}
	if err != nil {
		return profile.Snapshot{}, err
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.Snapshot{}, profile.ErrSessionClosed
	}
	if s.offlineLocked {
		s.mu.Unlock()
		return profile.Snapshot{}, profile.ErrOfflineMode
	}
	curDigest := codeDigestHex(code)
	var nextOB outboxData
	if includeOutbox {
		nextOB = subtractFlushedOutbox(s.outbox, ob, curDigest)
	} else {
		nextOB = deferOutboxItems(s.outbox)
	}
	if err := s.commitFilesLocked(false, code, remember, nextOB); err != nil {
		s.mu.Unlock()
		return profile.Snapshot{}, err
	}
	oldCancel := s.resetSyncContextLocked()
	s.remembered = remember
	s.configCorrupt = false
	s.syncEnabled = true
	s.autoStarted = true
	s.online = true
	s.outbox = nextOB
	resp.Snapshot.Attached = true
	resp.Snapshot.CanRevealLocalCode = true
	s.snap = resp.Snapshot.Clone()
	out := s.snap.Clone()
	s.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	return out, nil
}

func (s *Session) VerifyExistingCode(ctx context.Context, rawCode string) (profile.Snapshot, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.Snapshot{}, profile.ErrSessionClosed
	}
	if s.offlineLocked {
		s.mu.Unlock()
		return profile.Snapshot{}, profile.ErrOfflineMode
	}
	s.mu.Unlock()

	_, formatted, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return profile.Snapshot{}, err
	}
	var resp struct {
		Snapshot profile.Snapshot `json:"snapshot"`
	}
	if err := s.doJSON(ctx, http.MethodGet, "/api/profile/snapshot", formatted, nil, &resp); err != nil {
		return profile.Snapshot{}, err
	}
	return resp.Snapshot.Clone(), nil
}

func (s *Session) LinkExistingDesktop(ctx context.Context, rawCode string, remember, includeOutbox bool) (profile.Snapshot, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.Snapshot{}, profile.ErrSessionClosed
	}
	if s.offlineLocked {
		s.mu.Unlock()
		return profile.Snapshot{}, profile.ErrOfflineMode
	}
	if s.outboxCorrupt {
		s.mu.Unlock()
		return profile.Snapshot{}, fmt.Errorf("%w: existing outbox file is unreadable", profile.ErrLocalStorage)
	}
	var ob outboxData
	if includeOutbox {
		ob = outboxData{
			Images: slices.Clone(s.outbox.Images),
			Runs:   slices.Clone(s.outbox.Runs),
		}
	}
	s.mu.Unlock()

	_, formatted, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return profile.Snapshot{}, err
	}

	var resp struct {
		Snapshot profile.Snapshot `json:"snapshot"`
	}
	if len(ob.Images) > 0 || len(ob.Runs) > 0 {
		err = s.doJSON(ctx, http.MethodPost, "/api/profile/sync", formatted, struct {
			Images []outboxImage `json:"images,omitempty"`
			Runs   []outboxRun   `json:"runs,omitempty"`
		}{Images: ob.Images, Runs: ob.Runs}, &resp)
	} else {
		err = s.doJSON(ctx, http.MethodGet, "/api/profile/snapshot", formatted, nil, &resp)
	}
	if err != nil {
		return profile.Snapshot{}, err
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.Snapshot{}, profile.ErrSessionClosed
	}
	if s.offlineLocked {
		s.mu.Unlock()
		return profile.Snapshot{}, profile.ErrOfflineMode
	}
	newDigest := codeDigestHex(formatted)
	var nextOB outboxData
	if includeOutbox {
		nextOB = subtractFlushedOutbox(s.outbox, ob, newDigest)
	} else {
		nextOB = deferOutboxItems(s.outbox)
	}
	if err := s.commitFilesLocked(true, formatted, remember, nextOB); err != nil {
		s.mu.Unlock()
		return profile.Snapshot{}, err
	}
	oldCancel := s.resetSyncContextLocked()
	s.localCode = formatted
	s.remembered = remember
	s.configCorrupt = false
	s.syncEnabled = true
	s.autoStarted = true
	s.online = true
	s.outbox = nextOB
	resp.Snapshot.Attached = true
	resp.Snapshot.CanRevealLocalCode = true
	s.snap = resp.Snapshot.Clone()
	out := s.snap.Clone()
	s.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	return out, nil
}

func (s *Session) SetRememberSync(remember bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return profile.ErrSessionClosed
	}
	if s.offlineLocked {
		return profile.ErrOfflineMode
	}
	if !s.syncEnabled {
		return profile.ErrSyncDisabled
	}
	return s.saveSyncPrefLocked(remember)
}

func (s *Session) DisableSync() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	oldCancel := s.resetSyncContextLocked()
	s.syncEnabled = false
	s.autoStarted = false
	s.snap.Attached = false
	var err error
	if !s.offlineLocked {
		err = s.saveSyncPrefLocked(false)
	} else {
		s.remembered = false
	}
	s.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	return err
}

// RetrySaveRotatedCode retries local persistence of a replacement Save Code
// that the server already committed, without issuing another rotation request.
// It restores the player's original Remember preference and active/deferred
// outbox state once local saving succeeds.
func (s *Session) RetrySaveRotatedCode() error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.ErrSessionClosed
	}
	if s.offlineLocked {
		s.mu.Unlock()
		return profile.ErrOfflineMode
	}
	if s.pendingRotatedCode == "" {
		s.mu.Unlock()
		return nil
	}
	code := s.pendingRotatedCode
	remember := s.pendingRotatedRemember
	nextOB := s.outbox.clone()
	if err := s.commitFilesLocked(true, code, remember, nextOB); err != nil {
		s.mu.Unlock()
		return err
	}
	oldCancel := s.resetSyncContextLocked()
	s.localCode = code
	s.pendingRotatedCode = ""
	s.pendingRotatedRemember = false
	s.remembered = remember
	s.configCorrupt = false
	s.syncEnabled = true
	s.autoStarted = true
	s.online = true
	s.snap.Attached = true
	s.snap.CanRevealLocalCode = true
	s.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	return nil
}

// ConfirmManualRotatedCodeBackup clears an unsaved rotation recovery state
// after the player explicitly confirms they backed up the replacement Save Code
// manually. It pauses online sync and disarms remembered auto-sync on disk
// (best effort) so the invalidated on-disk code is never auto-synced.
func (s *Session) ConfirmManualRotatedCodeBackup() error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	oldCancel := s.resetSyncContextLocked()
	s.pendingRotatedCode = ""
	s.pendingRotatedRemember = false
	s.syncEnabled = false
	s.remembered = false
	s.autoStarted = false
	s.snap.Attached = false
	s.disarmSyncPrefBestEffortLocked()
	s.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	return nil
}

// --- profile.Session implementation ---

func (s *Session) Available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.offlineLocked
}

func (s *Session) Attached() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.offlineLocked && s.syncEnabled && s.localCode != ""
}

func (s *Session) RetentionDays() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snap.RetentionDays > 0 {
		return s.snap.RetentionDays
	}
	return profile.DefaultRetentionDays
}

func (s *Session) Snapshot() profile.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.snap.Clone()
	out.Attached = !s.offlineLocked && s.syncEnabled && s.localCode != ""
	out.CanRevealLocalCode = s.localCode != ""
	return out
}

func (s *Session) LocalSaveCode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.localCode
}

func (s *Session) GuestStats() profile.GuestStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return profile.GuestStats{
		Wins:       len(s.outbox.Runs),
		Images:     len(s.outbox.Images),
		MaxWins:    profile.DefaultMaxGuestWins,
		HasRewards: len(s.outbox.Runs) > 0 || len(s.outbox.Images) > 0,
	}
}

func (s *Session) Create(ctx context.Context, rawNickname string) (profile.CreateResult, error) {
	return s.CreateDesktop(ctx, rawNickname, false, false)
}

func (s *Session) PrepareRestore(ctx context.Context, rawCode string) (profile.RestoreChallenge, error) {
	snap, err := s.LinkExistingDesktop(ctx, rawCode, false, false)
	if err != nil {
		return profile.RestoreChallenge{}, err
	}
	return profile.RestoreChallenge{
		Nickname:   snap.Nickname,
		NeedsMerge: false,
		Snapshot:   snap,
	}, nil
}

func (s *Session) ConfirmRestore(context.Context, string) (profile.Snapshot, error) {
	return s.Snapshot(), nil
}
func (s *Session) CancelRestore(context.Context, string) error { return nil }

func (s *Session) prepareOwnedOutboxLocked(curDigest string) outboxData {
	nextOB := s.outbox.clone()
	// Never adopt unbound/other-profile active items when appending a newly
	// approved milestone; move any mismatched items to Deferred first.
	if (len(nextOB.Images) > 0 || len(nextOB.Runs) > 0) && nextOB.CodeDigest != curDigest {
		nextOB = deferOutboxItems(nextOB)
	}
	nextOB.CodeDigest = curDigest
	return nextOB
}

// RecordImage persists locally in the durable outbox and pushes automatically
// in the background ONLY when the player has explicitly opted into online sync.
// When sync is off or offline mode is active, this is a strict no-op (no queue
// writes, no goroutines, no network calls).
func (s *Session) RecordImage(_ context.Context, ev profile.ImageEvent) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed || s.offlineLocked || !s.syncEnabled || s.localCode == "" {
		s.mu.Unlock()
		return nil
	}
	if s.outboxCorrupt {
		s.mu.Unlock()
		return fmt.Errorf("%w: existing outbox file is unreadable", profile.ErrLocalStorage)
	}
	curDigest := codeDigestHex(s.localCode)
	nextOB := s.prepareOwnedOutboxLocked(curDigest)
	nextOB.Images = append(nextOB.Images, outboxImage{
		CollectionID: ev.CollectionID,
		CharacterID:  ev.CharacterID,
		Image:        ev.Image,
		EarnedAtUnix: ev.EarnedAt.UTC().Unix(),
	})
	if err := writeOutboxFile(s.outboxPath, nextOB); err != nil {
		s.mu.Unlock()
		return err
	}
	s.outbox = nextOB
	s.snap.Data.Earn(ev.CollectionID, ev.CharacterID, ev.Image)
	s.snap.LastCollectionID = ev.CollectionID
	s.snap.LastCharacterID = ev.CharacterID
	epoch := s.syncEpoch
	syncCtx := s.syncCtx
	s.mu.Unlock()

	s.triggerAsyncFlush(syncCtx, epoch)
	return nil
}

// RecordRun persists locally in the durable outbox and pushes automatically in
// the background ONLY when the player has explicitly opted into online sync.
// When sync is off or offline mode is active, this is a strict no-op (no queue
// writes, no goroutines, no network calls).
func (s *Session) RecordRun(_ context.Context, ev profile.RunEvent) error {
	score, err := ev.ValidateAndScore()
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed || s.offlineLocked || !s.syncEnabled || s.localCode == "" {
		s.mu.Unlock()
		return nil
	}
	if s.outboxCorrupt {
		s.mu.Unlock()
		return fmt.Errorf("%w: existing outbox file is unreadable", profile.ErrLocalStorage)
	}
	curDigest := codeDigestHex(s.localCode)
	nextOB := s.prepareOwnedOutboxLocked(curDigest)
	nextOB.Runs = append(nextOB.Runs, outboxRun{
		RunID:           ev.RunID,
		CollectionID:    ev.CollectionID,
		CharacterID:     ev.CharacterID,
		ScoreVersion:    ev.ScoreVersion,
		LostHands:       ev.LostHands,
		LostStages:      ev.LostStages,
		CompletedAtUnix: ev.CompletedAt.UTC().Unix(),
	})
	if err := writeOutboxFile(s.outboxPath, nextOB); err != nil {
		s.mu.Unlock()
		return err
	}
	s.outbox = nextOB
	s.snap.Data.Earn(ev.CollectionID, ev.CharacterID, progress.FinalArtworkImage)
	s.snap.Data.RecordBest(ev.CollectionID, ev.CharacterID, score)
	s.snap.LastCollectionID = ev.CollectionID
	s.snap.LastCharacterID = ev.CharacterID
	epoch := s.syncEpoch
	syncCtx := s.syncCtx
	s.mu.Unlock()

	s.triggerAsyncFlush(syncCtx, epoch)
	return nil
}

func (s *Session) triggerAsyncFlush(syncCtx context.Context, epoch uint64) {
	s.mu.Lock()
	if s.closed || s.offlineLocked || !s.syncEnabled || s.syncEpoch != epoch {
		s.mu.Unlock()
		return
	}
	s.bgWG.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.bgWG.Done()
		ctx, cancel := context.WithTimeout(syncCtx, httpTimeout)
		defer cancel()
		_ = s.syncForEpoch(ctx, epoch)
	}()
}

func (s *Session) activeCodeForMutation() (string, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", 0, profile.ErrSessionClosed
	}
	if s.offlineLocked {
		return "", 0, profile.ErrOfflineMode
	}
	if !s.syncEnabled {
		return "", 0, profile.ErrSyncDisabled
	}
	if s.localCode == "" {
		return "", 0, profile.ErrNotAttached
	}
	return s.localCode, s.syncEpoch, nil
}

func (s *Session) Rename(ctx context.Context, rawNickname string) (profile.Snapshot, error) {
	nick, err := profile.NormalizeNickname(rawNickname)
	if err != nil {
		return profile.Snapshot{}, err
	}
	code, epoch, err := s.activeCodeForMutation()
	if err != nil {
		return profile.Snapshot{}, err
	}
	var resp struct {
		Snapshot profile.Snapshot `json:"snapshot"`
	}
	if err := s.doJSON(ctx, http.MethodPatch, "/api/profile/nickname", code, map[string]string{"nickname": nick}, &resp); err != nil {
		return profile.Snapshot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.syncEnabled || s.syncEpoch != epoch {
		return profile.Snapshot{}, profile.ErrSyncDisabled
	}
	resp.Snapshot.Attached = true
	resp.Snapshot.CanRevealLocalCode = true
	s.snap = resp.Snapshot.Clone()
	return s.snap.Clone(), nil
}

func (s *Session) SetVisibility(ctx context.Context, public bool) (profile.Snapshot, error) {
	code, epoch, err := s.activeCodeForMutation()
	if err != nil {
		return profile.Snapshot{}, err
	}
	var resp struct {
		Snapshot profile.Snapshot `json:"snapshot"`
	}
	if err := s.doJSON(ctx, http.MethodPatch, "/api/profile/visibility", code, map[string]bool{"public": public}, &resp); err != nil {
		return profile.Snapshot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.syncEnabled || s.syncEpoch != epoch {
		return profile.Snapshot{}, profile.ErrSyncDisabled
	}
	resp.Snapshot.Attached = true
	resp.Snapshot.CanRevealLocalCode = true
	s.snap = resp.Snapshot.Clone()
	return s.snap.Clone(), nil
}

func (s *Session) BeginRotateCode(ctx context.Context) (profile.RotateChallenge, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.RotateChallenge{}, profile.ErrSessionClosed
	}
	if s.offlineLocked {
		s.mu.Unlock()
		return profile.RotateChallenge{}, profile.ErrOfflineMode
	}
	// If a server-confirmed rotated code is already awaiting local save, never
	// issue a second rotation request; return the held code for recovery.
	if s.pendingRotatedCode != "" {
		held := s.pendingRotatedCode
		s.mu.Unlock()
		return profile.RotateChallenge{Token: "rotate-unsaved", NewSaveCode: held}, profile.ErrLocalStorage
	}
	if !s.syncEnabled {
		s.mu.Unlock()
		return profile.RotateChallenge{}, profile.ErrSyncDisabled
	}
	if s.localCode == "" {
		s.mu.Unlock()
		return profile.RotateChallenge{}, profile.ErrNotAttached
	}
	// Stop BEFORE POST /api/profile/rotate when a known local storage problem
	// (such as corrupt profile.outbox.json or unreadable target path) already
	// prevents saving, keeping the existing Save Code valid on the server.
	if err := s.preflightCommitPathsLocked(true); err != nil {
		s.mu.Unlock()
		return profile.RotateChallenge{}, err
	}
	rememberPref := s.remembered
	disarmedRemember := false
	// When remembered auto-sync is enabled, disarm profile.sync.json BEFORE
	// POST /api/profile/rotate so a subsequent persistent write error (even on
	// sync_pref itself) or uncertain server error can never leave the old code
	// armed for automatic sync on restart.
	if rememberPref {
		if s.testWriteHook != nil {
			if err := s.testWriteHook("rotate_disarm", s.syncPrefPath); err != nil {
				s.mu.Unlock()
				return profile.RotateChallenge{}, err
			}
		}
		if err := writeSyncPrefFile(s.syncPrefPath, false, ""); err != nil {
			s.mu.Unlock()
			return profile.RotateChallenge{}, err
		}
		s.remembered = false
		disarmedRemember = true
	}
	code := s.localCode
	epoch := s.syncEpoch
	s.mu.Unlock()

	var resp struct {
		SaveCode string `json:"save_code"`
	}
	if err := s.doJSON(ctx, http.MethodPost, "/api/profile/rotate", code, nil, &resp); err != nil {
		s.finishFailedRotate(epoch, disarmedRemember, err)
		return profile.RotateChallenge{}, err
	}
	_, formatted, err := profile.NormalizeCode(resp.SaveCode)
	if err != nil {
		normErr := fmt.Errorf("%w: invalid rotated code", profile.ErrStorageUnavailable)
		s.finishFailedRotate(epoch, disarmedRemember, normErr)
		return profile.RotateChallenge{}, normErr
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.RotateChallenge{Token: "rotate-unsaved", NewSaveCode: formatted}, profile.ErrSessionClosed
	}
	if s.syncEpoch != epoch {
		// Server already committed the replacement code; retain it in memory so
		// the player cannot lose access even if sync was toggled concurrently.
		oldCancel := s.resetSyncContextLocked()
		s.localCode = formatted
		s.pendingRotatedCode = formatted
		s.pendingRotatedRemember = false
		s.syncEnabled = false
		s.remembered = false
		s.autoStarted = false
		s.snap.Attached = false
		s.disarmSyncPrefBestEffortLocked()
		s.mu.Unlock()
		if oldCancel != nil {
			oldCancel()
		}
		return profile.RotateChallenge{Token: "rotate-unsaved", NewSaveCode: formatted}, profile.ErrLocalStorage
	}
	oldDigest := codeDigestHex(s.localCode)
	newDigest := codeDigestHex(formatted)
	nextOB := s.outbox.clone()
	if nextOB.CodeDigest != "" && nextOB.CodeDigest == oldDigest {
		nextOB.CodeDigest = newDigest
	}
	if err := s.commitFilesLocked(true, formatted, rememberPref, nextOB); err != nil {
		// Server already invalidated the old code and activated formatted.
		// Keep formatted and re-bound outbox/remember choice in memory for safe
		// UI reveal, copy, and local retry without rotating again, and stop
		// any auto-sync from using the invalidated on-disk code.
		oldCancel := s.resetSyncContextLocked()
		s.localCode = formatted
		s.outbox = nextOB
		s.pendingRotatedCode = formatted
		s.pendingRotatedRemember = rememberPref
		s.syncEnabled = false
		s.remembered = false
		s.autoStarted = false
		s.snap.Attached = false
		s.disarmSyncPrefBestEffortLocked()
		s.mu.Unlock()
		if oldCancel != nil {
			oldCancel()
		}
		return profile.RotateChallenge{Token: "rotate-unsaved", NewSaveCode: formatted}, err
	}
	s.localCode = formatted
	s.outbox = nextOB
	s.remembered = rememberPref
	s.pendingRotatedCode = ""
	s.pendingRotatedRemember = false
	s.mu.Unlock()
	return profile.RotateChallenge{Token: "rotated", NewSaveCode: formatted}, nil
}

func isDefiniteNonMutatingRotateErr(err error) bool {
	return errors.Is(err, profile.ErrRateLimited) ||
		errors.Is(err, profile.ErrProfileInUse) ||
		errors.Is(err, profile.ErrInvalidCode) ||
		errors.Is(err, profile.ErrIntegrityViolation)
}

func (s *Session) finishFailedRotate(epoch uint64, disarmedRemember bool, err error) {
	s.mu.Lock()
	if s.closed || s.syncEpoch != epoch {
		s.mu.Unlock()
		return
	}
	if disarmedRemember {
		// Disk profile.sync.json was already paused before POST /api/profile/rotate;
		// keep in-memory Remember aligned with disk and never auto-re-enable an old
		// code after a failed rotation attempt.
		s.remembered = false
	}
	if isDefiniteNonMutatingRotateErr(err) {
		s.mu.Unlock()
		return
	}
	// Uncertain server outcome (network/timeout/5xx/bad response) or 401:
	// server may have already invalidated the old code. Pause online sync for
	// safety and keep profile.sync.json disarmed on disk.
	oldCancel := s.resetSyncContextLocked()
	s.syncEnabled = false
	s.remembered = false
	s.autoStarted = false
	s.snap.Attached = false
	if !disarmedRemember {
		s.disarmSyncPrefBestEffortLocked()
	}
	s.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
}

func (s *Session) ConfirmRotateCode(context.Context, string) error { return nil }
func (s *Session) CancelRotateCode(context.Context, string) error  { return nil }

func (s *Session) Delete(ctx context.Context, rawCode string) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	_, _, err := s.activeCodeForMutation()
	if err != nil {
		return err
	}
	_, formatted, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return err
	}
	if err := s.doJSON(ctx, http.MethodDelete, "/api/profile", formatted, nil, nil); err != nil {
		return err
	}
	s.mu.Lock()
	oldCancel := s.resetSyncContextLocked()
	s.syncEnabled = false
	s.autoStarted = false
	syncErr := s.saveSyncPrefLocked(false)
	codeErr := os.Remove(s.codePath)
	if errors.Is(codeErr, os.ErrNotExist) {
		codeErr = nil
	}
	s.localCode = ""
	s.snap = profile.Snapshot{
		Data:               progress.NewData(),
		RetentionDays:      profile.DefaultRetentionDays,
		CanRevealLocalCode: false,
	}
	s.outbox = outboxData{}
	outboxErr := writeOutboxFile(s.outboxPath, s.outbox)
	s.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	if syncErr != nil {
		return syncErr
	}
	if codeErr != nil {
		return fmt.Errorf("%w: remove local code: %v", profile.ErrLocalStorage, codeErr)
	}
	return outboxErr
}

func (s *Session) ListRuns(context.Context, int, time.Time, string) (profile.RunHistoryPage, error) {
	return profile.RunHistoryPage{}, nil
}

// Close cancels any active background sync goroutines and waits for them to
// stop. It never initiates a new network call or flushes the outbox on exit.
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.syncEpoch++
	cancel := s.syncCancel
	s.syncCancel = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.bgWG.Wait()
	return nil
}

func (s *Session) doJSON(ctx context.Context, method, path, bearerCode string, body any, dst any) error {
	if s.offlineLocked || s.client == nil {
		return profile.ErrOfflineMode
	}
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, bodyReader)
	if err != nil {
		return fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearerCode != "" {
		req.Header.Set("Authorization", "Bearer "+bearerCode)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", profile.ErrStorageUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if dst == nil || resp.StatusCode == http.StatusNoContent {
			return nil
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(dst); err != nil {
			return fmt.Errorf("%w: decode response: %v", profile.ErrStorageUnavailable, err)
		}
		return nil
	}

	var apiErr struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 8<<10)).Decode(&apiErr)
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return profile.ErrCodeNotRecognized
	case http.StatusConflict:
		return profile.ErrProfileInUse
	case http.StatusTooManyRequests:
		return profile.ErrRateLimited
	case http.StatusBadRequest:
		switch apiErr.Code {
		case "invalid_code":
			return profile.ErrInvalidCode
		case "invalid_nickname":
			return profile.ErrInvalidNickname
		default:
			return profile.ErrIntegrityViolation
		}
	default:
		return profile.ErrStorageUnavailable
	}
}
