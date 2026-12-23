// Package remote implements Midnight Royale's automatic desktop profile sync
// client over HTTPS using Go's standard library only (zero SQLite, zero SSH).
//
// Design goals for installed desktop play:
//   - Zero mandatory modals or startup stalls: background bootstrap auto-creates
//     a private Save Code on first online launch and stores it locally (0600).
//   - Offline-first: wins and earned images always persist locally to save.json
//     and queue in a durable local outbox (profile.outbox.json) whenever the
//     server is unreachable, flushing automatically and idempotently once online.
//   - Cross-device continuity: players can view their locally saved Save Code
//     under Profile -> Manage -> View Save Code (for PC reinstalls or SSH play),
//     or paste an existing SSH Save Code once to link their desktop install.
package remote

import (
	"bytes"
	"context"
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
	httpTimeout       = 4 * time.Second
	defaultStartDelay = 250 * time.Millisecond
)

// Config configures the installed desktop automatic profile sync session.
type Config struct {
	ServerURL    string                      // e.g. https://play.0xnorin.app
	DataDir      string                      // user appdata directory (stores 0600 profile.code + outbox)
	HTTPClient   *http.Client                // optional override for tests
	StartupDelay time.Duration               // optional delay before StartAutoSync dials the server (defaults to 250ms)
	OnSync       func(snap profile.Snapshot) // optional callback invoked after background sync succeeds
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
	Images []outboxImage `json:"images,omitempty"`
	Runs   []outboxRun   `json:"runs,omitempty"`
}

// Session implements profile.Session for the installed desktop client with
// automatic silent cloud sync, local Save Code persistence, and offline queue.
type Session struct {
	baseURL      string
	codePath     string
	outboxPath   string
	client       *http.Client
	startupDelay time.Duration
	onSync       func(profile.Snapshot)

	syncMu sync.Mutex // serializes SyncNow calls to avoid duplicate auto-creates

	mu        sync.Mutex
	closed    bool
	started   bool
	online    bool
	localCode string // formatted 34-char Save Code persisted locally at 0600
	snap      profile.Snapshot
	outbox    outboxData
	bgCtx     context.Context
	bgCancel  context.CancelFunc
	bgWG      sync.WaitGroup
}

// NewSession loads any locally saved Save Code and offline outbox from
// cfg.DataDir without performing blocking network I/O. Call StartAutoSync to
// launch silent background registration/synchronization.
func NewSession(cfg Config) *Session {
	base := strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	if base == "" {
		base = DefaultServerURL
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: httpTimeout}
	}
	delay := cfg.StartupDelay
	if delay == 0 {
		delay = defaultStartDelay
	}
	bgCtx, bgCancel := context.WithCancel(context.Background())
	s := &Session{
		baseURL:      base,
		codePath:     filepath.Join(cfg.DataDir, codeFilename),
		outboxPath:   filepath.Join(cfg.DataDir, outboxFilename),
		client:       httpClient,
		startupDelay: delay,
		onSync:       cfg.OnSync,
		online:       true, // optimistic until first network check; never blocks UI
		bgCtx:        bgCtx,
		bgCancel:     bgCancel,
		snap: profile.Snapshot{
			Data:               progress.NewData(),
			RetentionDays:      profile.DefaultRetentionDays,
			CanRevealLocalCode: true,
		},
	}
	s.loadLocalState()
	return s
}

func (s *Session) loadLocalState() {
	if raw, err := os.ReadFile(s.codePath); err == nil {
		if _, formatted, err := profile.NormalizeCode(strings.TrimSpace(string(raw))); err == nil {
			s.localCode = formatted
			s.snap.Attached = true
			s.snap.CanRevealLocalCode = true
		}
	}
	if raw, err := os.ReadFile(s.outboxPath); err == nil {
		var ob outboxData
		if json.Unmarshal(raw, &ob) == nil {
			s.outbox = ob
		}
	}
}

func (s *Session) saveLocalCodeLocked(formatted string) error {
	if err := os.MkdirAll(filepath.Dir(s.codePath), 0o700); err != nil {
		return err
	}
	tmp := s.codePath + ".tmp"
	if err := os.WriteFile(tmp, []byte(formatted+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.codePath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	s.localCode = formatted
	return nil
}

func (s *Session) removeLocalCodeLocked() {
	s.localCode = ""
	_ = os.Remove(s.codePath)
}

func (s *Session) saveOutboxLocked() {
	if len(s.outbox.Images) == 0 && len(s.outbox.Runs) == 0 {
		_ = os.Remove(s.outboxPath)
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.outboxPath), 0o700); err != nil {
		return
	}
	raw, err := json.Marshal(s.outbox)
	if err != nil {
		return
	}
	tmp := s.outboxPath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err == nil {
		_ = os.Chmod(tmp, 0o600)
		_ = os.Rename(tmp, s.outboxPath)
	}
}

// StartAutoSync kicks off silent background profile registration / sync.
// Never blocks startup or UI frames; offline errors degrade quietly to local
// save.json + durable outbox.
func (s *Session) StartAutoSync(parent context.Context) {
	s.mu.Lock()
	if s.closed || s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	delay := s.startupDelay
	bgCtx := s.bgCtx
	s.bgWG.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.bgWG.Done()
		ctx, cancelParent := context.WithCancel(bgCtx)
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
		syncCtx, cancelCall := context.WithTimeout(ctx, httpTimeout)
		defer cancelCall()
		_ = s.SyncNow(syncCtx)
	}()
}

// SyncNow performs one synchronous registration (if no local Save Code exists)
// or outbox flush + snapshot refresh against the profile server.
func (s *Session) SyncNow(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return profile.ErrSessionClosed
	}
	code := s.localCode
	ob := outboxData{
		Images: slices.Clone(s.outbox.Images),
		Runs:   slices.Clone(s.outbox.Runs),
	}
	s.mu.Unlock()

	if code == "" {
		// Auto-create a private cloud Save Code silently on first online run.
		reqPayload := struct {
			Images []outboxImage `json:"images,omitempty"`
			Runs   []outboxRun   `json:"runs,omitempty"`
		}{Images: ob.Images, Runs: ob.Runs}
		var resp struct {
			SaveCode string           `json:"save_code"`
			Snapshot profile.Snapshot `json:"snapshot"`
		}
		if err := s.doJSON(ctx, http.MethodPost, "/api/profile/create", "", reqPayload, &resp); err != nil {
			s.markReachability(err)
			return err
		}
		s.mu.Lock()
		if err := s.saveLocalCodeLocked(resp.SaveCode); err != nil {
			s.mu.Unlock()
			return err
		}
		resp.Snapshot.Attached = true
		resp.Snapshot.CanRevealLocalCode = true
		s.snap = resp.Snapshot.Clone()
		s.online = true
		s.removeSyncedOutboxLocked(ob)
		snapCopy := s.snap.Clone()
		cb := s.onSync
		s.mu.Unlock()
		if cb != nil {
			cb(snapCopy)
		}
		return nil
	}

	// Already have a local Save Code: flush outbox + pull authoritative snapshot.
	var resp struct {
		Snapshot profile.Snapshot `json:"snapshot"`
	}
	var err error
	if len(ob.Images) > 0 || len(ob.Runs) > 0 {
		err = s.doJSON(ctx, http.MethodPost, "/api/profile/sync", code, ob, &resp)
	} else {
		err = s.doJSON(ctx, http.MethodGet, "/api/profile/snapshot", code, nil, &resp)
	}
	if err != nil {
		s.markReachability(err)
		return err
	}

	s.mu.Lock()
	resp.Snapshot.Attached = true
	resp.Snapshot.CanRevealLocalCode = true
	s.snap = resp.Snapshot.Clone()
	s.online = true
	s.removeSyncedOutboxLocked(ob)
	snapCopy := s.snap.Clone()
	cb := s.onSync
	s.mu.Unlock()

	if cb != nil {
		cb(snapCopy)
	}
	return nil
}

func (s *Session) removeSyncedOutboxLocked(flushed outboxData) {
	if len(flushed.Images) > 0 && len(s.outbox.Images) > 0 {
		flushedSet := make(map[string]struct{}, len(flushed.Images))
		for _, img := range flushed.Images {
			flushedSet[fmt.Sprintf("%s/%s/%d", img.CollectionID, img.CharacterID, img.Image)] = struct{}{}
		}
		kept := s.outbox.Images[:0]
		for _, img := range s.outbox.Images {
			if _, done := flushedSet[fmt.Sprintf("%s/%s/%d", img.CollectionID, img.CharacterID, img.Image)]; !done {
				kept = append(kept, img)
			}
		}
		s.outbox.Images = kept
	}
	if len(flushed.Runs) > 0 && len(s.outbox.Runs) > 0 {
		flushedRuns := make(map[string]struct{}, len(flushed.Runs))
		for _, r := range flushed.Runs {
			flushedRuns[r.RunID] = struct{}{}
		}
		kept := s.outbox.Runs[:0]
		for _, r := range s.outbox.Runs {
			if _, done := flushedRuns[r.RunID]; !done {
				kept = append(kept, r)
			}
		}
		s.outbox.Runs = kept
	}
	s.saveOutboxLocked()
}

func (s *Session) markReachability(err error) {
	if errors.Is(err, profile.ErrStorageUnavailable) {
		s.mu.Lock()
		s.online = false
		s.mu.Unlock()
	}
}

// --- profile.Session implementation ---

func (s *Session) Available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.online || s.localCode != ""
}

func (s *Session) Attached() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.localCode != "" && s.snap.Attached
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
	nick, err := profile.NormalizeNickname(rawNickname)
	if err != nil {
		return profile.CreateResult{}, err
	}
	s.mu.Lock()
	ob := outboxData{
		Images: slices.Clone(s.outbox.Images),
		Runs:   slices.Clone(s.outbox.Runs),
	}
	s.mu.Unlock()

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
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.saveLocalCodeLocked(resp.SaveCode); err != nil {
		return profile.CreateResult{}, fmt.Errorf("%w: save local code: %v", profile.ErrStorageUnavailable, err)
	}
	resp.Snapshot.Attached = true
	resp.Snapshot.CanRevealLocalCode = true
	s.snap = resp.Snapshot.Clone()
	s.online = true
	s.removeSyncedOutboxLocked(ob)
	return profile.CreateResult{SaveCode: resp.SaveCode, Snapshot: s.snap.Clone()}, nil
}

func (s *Session) PrepareRestore(ctx context.Context, rawCode string) (profile.RestoreChallenge, error) {
	_, formatted, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return profile.RestoreChallenge{}, err
	}
	s.mu.Lock()
	ob := outboxData{
		Images: slices.Clone(s.outbox.Images),
		Runs:   slices.Clone(s.outbox.Runs),
	}
	s.mu.Unlock()

	var resp struct {
		Snapshot profile.Snapshot `json:"snapshot"`
	}
	if len(ob.Images) > 0 || len(ob.Runs) > 0 {
		err = s.doJSON(ctx, http.MethodPost, "/api/profile/sync", formatted, ob, &resp)
	} else {
		err = s.doJSON(ctx, http.MethodGet, "/api/profile/snapshot", formatted, nil, &resp)
	}
	if err != nil {
		return profile.RestoreChallenge{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.saveLocalCodeLocked(formatted); err != nil {
		return profile.RestoreChallenge{}, fmt.Errorf("%w: save local code: %v", profile.ErrStorageUnavailable, err)
	}
	resp.Snapshot.Attached = true
	resp.Snapshot.CanRevealLocalCode = true
	s.snap = resp.Snapshot.Clone()
	s.online = true
	s.removeSyncedOutboxLocked(ob)
	return profile.RestoreChallenge{
		Nickname:   s.snap.Nickname,
		NeedsMerge: false,
		Snapshot:   s.snap.Clone(),
	}, nil
}

func (s *Session) ConfirmRestore(context.Context, string) (profile.Snapshot, error) {
	return s.Snapshot(), nil
}
func (s *Session) CancelRestore(context.Context, string) error { return nil }

// RecordImage persists locally in the durable outbox and pushes automatically
// in the background. Offline failures never interrupt desktop play because the
// milestone is durably queued and saved in local save.json.
func (s *Session) RecordImage(_ context.Context, ev profile.ImageEvent) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	s.outbox.Images = append(s.outbox.Images, outboxImage{
		CollectionID: ev.CollectionID,
		CharacterID:  ev.CharacterID,
		Image:        ev.Image,
		EarnedAtUnix: ev.EarnedAt.UTC().Unix(),
	})
	s.saveOutboxLocked()
	s.snap.Data.Earn(ev.CollectionID, ev.CharacterID, ev.Image)
	s.snap.LastCollectionID = ev.CollectionID
	s.snap.LastCharacterID = ev.CharacterID
	s.mu.Unlock()

	s.triggerAsyncFlush()
	return nil
}

// RecordRun persists locally in the durable outbox and pushes automatically in
// the background. Offline failures never interrupt desktop play.
func (s *Session) RecordRun(_ context.Context, ev profile.RunEvent) error {
	score, err := ev.ValidateAndScore()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.outbox.Runs = append(s.outbox.Runs, outboxRun{
		RunID:           ev.RunID,
		CollectionID:    ev.CollectionID,
		CharacterID:     ev.CharacterID,
		ScoreVersion:    ev.ScoreVersion,
		LostHands:       ev.LostHands,
		LostStages:      ev.LostStages,
		CompletedAtUnix: ev.CompletedAt.UTC().Unix(),
	})
	s.saveOutboxLocked()
	s.snap.Data.Earn(ev.CollectionID, ev.CharacterID, progress.FinalArtworkImage)
	s.snap.Data.RecordBest(ev.CollectionID, ev.CharacterID, score)
	s.snap.LastCollectionID = ev.CollectionID
	s.snap.LastCharacterID = ev.CharacterID
	s.mu.Unlock()

	s.triggerAsyncFlush()
	return nil
}

func (s *Session) triggerAsyncFlush() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	bgCtx := s.bgCtx
	s.bgWG.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.bgWG.Done()
		ctx, cancel := context.WithTimeout(bgCtx, httpTimeout)
		defer cancel()
		_ = s.SyncNow(ctx)
	}()
}

func (s *Session) Rename(ctx context.Context, rawNickname string) (profile.Snapshot, error) {
	nick, err := profile.NormalizeNickname(rawNickname)
	if err != nil {
		return profile.Snapshot{}, err
	}
	code := s.LocalSaveCode()
	if code == "" {
		return profile.Snapshot{}, profile.ErrNotAttached
	}
	var resp struct {
		Snapshot profile.Snapshot `json:"snapshot"`
	}
	if err := s.doJSON(ctx, http.MethodPatch, "/api/profile/nickname", code, map[string]string{"nickname": nick}, &resp); err != nil {
		return profile.Snapshot{}, err
	}
	s.mu.Lock()
	resp.Snapshot.Attached = true
	resp.Snapshot.CanRevealLocalCode = true
	s.snap = resp.Snapshot.Clone()
	out := s.snap.Clone()
	s.mu.Unlock()
	return out, nil
}

func (s *Session) SetVisibility(ctx context.Context, public bool) (profile.Snapshot, error) {
	code := s.LocalSaveCode()
	if code == "" {
		return profile.Snapshot{}, profile.ErrNotAttached
	}
	var resp struct {
		Snapshot profile.Snapshot `json:"snapshot"`
	}
	if err := s.doJSON(ctx, http.MethodPatch, "/api/profile/visibility", code, map[string]bool{"public": public}, &resp); err != nil {
		return profile.Snapshot{}, err
	}
	s.mu.Lock()
	resp.Snapshot.Attached = true
	resp.Snapshot.CanRevealLocalCode = true
	s.snap = resp.Snapshot.Clone()
	out := s.snap.Clone()
	s.mu.Unlock()
	return out, nil
}

func (s *Session) BeginRotateCode(ctx context.Context) (profile.RotateChallenge, error) {
	code := s.LocalSaveCode()
	if code == "" {
		return profile.RotateChallenge{}, profile.ErrNotAttached
	}
	var resp struct {
		SaveCode string `json:"save_code"`
	}
	if err := s.doJSON(ctx, http.MethodPost, "/api/profile/rotate", code, nil, &resp); err != nil {
		return profile.RotateChallenge{}, err
	}
	s.mu.Lock()
	if err := s.saveLocalCodeLocked(resp.SaveCode); err != nil {
		s.mu.Unlock()
		return profile.RotateChallenge{}, err
	}
	s.mu.Unlock()
	return profile.RotateChallenge{Token: "rotated", NewSaveCode: resp.SaveCode}, nil
}

func (s *Session) ConfirmRotateCode(context.Context, string) error { return nil }
func (s *Session) CancelRotateCode(context.Context, string) error  { return nil }

func (s *Session) Delete(ctx context.Context, rawCode string) error {
	_, formatted, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return err
	}
	if err := s.doJSON(ctx, http.MethodDelete, "/api/profile", formatted, nil, nil); err != nil {
		return err
	}
	s.mu.Lock()
	s.removeLocalCodeLocked()
	s.outbox = outboxData{}
	s.saveOutboxLocked()
	s.snap = profile.Snapshot{
		Data:               progress.NewData(),
		RetentionDays:      profile.DefaultRetentionDays,
		CanRevealLocalCode: false,
	}
	s.mu.Unlock()
	return nil
}

func (s *Session) ListRuns(context.Context, int, time.Time, string) (profile.RunHistoryPage, error) {
	return profile.RunHistoryPage{}, nil
}

func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	cancel := s.bgCancel
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.bgWG.Wait()
	return nil
}

func (s *Session) doJSON(ctx context.Context, method, path, bearerCode string, body any, dst any) error {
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
