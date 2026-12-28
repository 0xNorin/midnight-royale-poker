// Package profileapi serves Midnight Royale's private desktop-sync Profile API,
// the public read-only High Scores JSON API (for 0xnorin.app EmDash and web
// clients), and the standalone retro C64/arcade-hall High Scores page.
//
// It lives on a dedicated loopback HTTP server completely separate from the
// sshaudio bridge so audio pairing routes never see Save Codes or auth headers.
package profileapi

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"midnight-royale/internal/profile"
	profilesqlite "midnight-royale/internal/profile/sqlite"
	"midnight-royale/internal/progress"
)

//go:embed highscores.html
var highscoresHTML []byte

//go:embed fonts/ibm-plex-mono-*.woff2
var highscoresFonts embed.FS

var allowedHighScoresFonts = map[string]string{
	"ibm-plex-mono-400.woff2": "fonts/ibm-plex-mono-400.woff2",
	"ibm-plex-mono-500.woff2": "fonts/ibm-plex-mono-500.woff2",
	"ibm-plex-mono-600.woff2": "fonts/ibm-plex-mono-600.woff2",
}

const (
	maxJSONBodyBytes     = 16 << 10  // 16 KiB for single-item profile calls
	maxSyncBodyBytes     = 256 << 10 // 256 KiB for offline desktop outbox batch sync
	defaultCacheTTL      = 15 * time.Second
	defaultLeaderboardN  = 25
	defaultCORSOrigin    = "https://0xnorin.app"
	maxOutboxImagesBatch = 200
	maxOutboxRunsBatch   = 200
)

// Options configures the HTTP server for profiles and read-only high scores.
type Options struct {
	Listen        string // e.g. "127.0.0.1:22224" or "127.0.0.1:0" in tests
	CORSOrigin    string // e.g. "https://0xnorin.app" (empty uses defaultCORSOrigin)
	LeaderboardN  int    // max ranked players per collection (default 25)
	CacheTTL      time.Duration
	DisablePublic bool // when true, disables /api/highscores and /highscores
	Logf          func(string, ...any)
}

// Server wraps a loopback http.Server backed by the shared SQLite profile Store.
type Server struct {
	store      *profilesqlite.Store
	opts       Options
	ln         net.Listener
	httpSrv    *http.Server
	corsOrigin string

	cacheMu    sync.Mutex
	cacheUntil time.Time
	cacheBody  []byte
}

// Start binds opts.Listen and serves the private Profile API plus optional
// read-only High Scores JSON API & retro arcade page.
func Start(store *profilesqlite.Store, opts Options) (*Server, error) {
	if store == nil {
		return nil, errors.New("profileapi: store must not be nil")
	}
	if strings.TrimSpace(opts.Listen) == "" {
		opts.Listen = "127.0.0.1:22224"
	}
	if opts.LeaderboardN <= 0 {
		opts.LeaderboardN = defaultLeaderboardN
	}
	if opts.CacheTTL <= 0 {
		opts.CacheTTL = defaultCacheTTL
	}
	cors := strings.TrimSpace(opts.CORSOrigin)
	if cors == "" {
		cors = defaultCORSOrigin
	}
	ln, err := net.Listen("tcp", opts.Listen)
	if err != nil {
		return nil, fmt.Errorf("profileapi: listen %s: %w", opts.Listen, err)
	}
	s := &Server{
		store:      store,
		opts:       opts,
		ln:         ln,
		corsOrigin: cors,
	}

	mux := http.NewServeMux()
	// Private desktop-sync profile API (Save Code in Authorization: Bearer header only).
	mux.HandleFunc("POST /api/profile/create", s.handleCreate)
	mux.HandleFunc("GET /api/profile/snapshot", s.handleSnapshot)
	mux.HandleFunc("POST /api/profile/image", s.handleRecordImage)
	mux.HandleFunc("POST /api/profile/run", s.handleRecordRun)
	mux.HandleFunc("POST /api/profile/sync", s.handleSync)
	mux.HandleFunc("PATCH /api/profile/nickname", s.handleRename)
	mux.HandleFunc("PATCH /api/profile/visibility", s.handleVisibility)
	mux.HandleFunc("POST /api/profile/rotate", s.handleRotate)
	mux.HandleFunc("DELETE /api/profile", s.handleDelete)

	// Public read-only High Scores API & C64/arcade Hall of Fame web page.
	if !opts.DisablePublic {
		mux.HandleFunc("GET /api/highscores", s.handleHighScores)
		mux.HandleFunc("OPTIONS /api/highscores", s.handleHighScoresOptions)
		mux.HandleFunc("GET /api/highscores/{collection}", s.handleCollectionHighScores)
		mux.HandleFunc("OPTIONS /api/highscores/{collection}", s.handleHighScoresOptions)
		mux.HandleFunc("GET /highscores", s.handleHighScoresPage)
		mux.HandleFunc("GET /highscores/", s.handleHighScoresPage)
		mux.HandleFunc("GET /highscores/fonts/{file}", s.handleHighScoresFont)
	}

	s.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return s, nil
}

// Addr returns the bound TCP listen address.
func (s *Server) Addr() string { return s.ln.Addr().String() }

// BaseURL returns the loopback HTTP base URL (useful for tests & local desktop sync).
func (s *Server) BaseURL() string { return "http://" + s.ln.Addr().String() }

// Shutdown gracefully drains active HTTP requests.
func (s *Server) Shutdown(ctx context.Context) error {
	if s == nil || s.httpSrv == nil {
		return nil
	}
	return s.httpSrv.Shutdown(ctx)
}

func (s *Server) invalidateLeaderboardCache() {
	s.cacheMu.Lock()
	s.cacheUntil = time.Time{}
	s.cacheBody = nil
	s.cacheMu.Unlock()
}

// --- JSON wire contracts ---

type imagePayload struct {
	CollectionID string `json:"collection_id"`
	CharacterID  string `json:"character_id"`
	Image        int    `json:"image"`
	EarnedAtUnix int64  `json:"earned_at_unix,omitempty"`
}

type runPayload struct {
	RunID           string `json:"run_id"`
	CollectionID    string `json:"collection_id"`
	CharacterID     string `json:"character_id"`
	ScoreVersion    int    `json:"score_version"`
	LostHands       int    `json:"lost_hands"`
	LostStages      int    `json:"lost_stages"`
	CompletedAtUnix int64  `json:"completed_at_unix,omitempty"`
}

type createRequest struct {
	Nickname string         `json:"nickname,omitempty"`
	Public   *bool          `json:"public,omitempty"`
	Images   []imagePayload `json:"images,omitempty"`
	Runs     []runPayload   `json:"runs,omitempty"`
}

type createResponse struct {
	SaveCode string           `json:"save_code"`
	Snapshot profile.Snapshot `json:"snapshot"`
}

type snapshotResponse struct {
	Snapshot profile.Snapshot `json:"snapshot"`
}

type syncRequest struct {
	Images []imagePayload `json:"images,omitempty"`
	Runs   []runPayload   `json:"runs,omitempty"`
}

type renameRequest struct {
	Nickname string `json:"nickname"`
}

type visibilityRequest struct {
	Public bool `json:"public"`
}

type rotateResponse struct {
	SaveCode string `json:"save_code"`
}

type highScoresResponse struct {
	GeneratedAtUnix int64                                 `json:"generated_at_unix"`
	ScoreVersion    int                                   `json:"score_version"`
	Collections     []profilesqlite.CollectionLeaderboard `json:"collections"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// --- Helpers ---

func clientIP(r *http.Request) string {
	// Trust X-Real-IP only when arriving from loopback reverse proxy (Caddy).
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
			if parsed := net.ParseIP(realIP); parsed != nil {
				return parsed.String()
			}
		}
	}
	return host
}

func bearerSaveCode(r *http.Request) (string, bool) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) < 8 || !strings.EqualFold(auth[:7], "Bearer ") {
		return "", false
	}
	code := strings.TrimSpace(auth[7:])
	if code == "" {
		return "", false
	}
	return code, true
}

func setPrivateHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeLimitedJSON(w http.ResponseWriter, r *http.Request, limit int64, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	return nil
}

func writeProfileErr(w http.ResponseWriter, err error) {
	setPrivateHeaders(w)
	switch {
	case errors.Is(err, profile.ErrInvalidCode):
		writeJSON(w, http.StatusBadRequest, apiError{Code: "invalid_code", Message: "Invalid Profile ID format."})
	case errors.Is(err, profile.ErrInvalidNickname):
		writeJSON(w, http.StatusBadRequest, apiError{Code: "invalid_nickname", Message: "Invalid nickname."})
	case errors.Is(err, profile.ErrIntegrityViolation):
		writeJSON(w, http.StatusBadRequest, apiError{Code: "integrity_violation", Message: "Invalid run or image payload."})
	case errors.Is(err, profile.ErrCodeNotRecognized):
		writeJSON(w, http.StatusUnauthorized, apiError{Code: "code_not_recognized", Message: "Code not recognized or expired."})
	case errors.Is(err, profile.ErrProfileInUse):
		writeJSON(w, http.StatusConflict, apiError{Code: "profile_in_use", Message: "Profile already open in another session."})
	case errors.Is(err, profile.ErrRateLimited):
		writeJSON(w, http.StatusTooManyRequests, apiError{Code: "rate_limited", Message: "Too many attempts; please wait."})
	case errors.Is(err, profile.ErrSchemaUnsupported), errors.Is(err, profile.ErrStorageUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "storage_unavailable", Message: "Profile storage unavailable."})
	default:
		writeJSON(w, http.StatusInternalServerError, apiError{Code: "internal_error", Message: "Request failed."})
	}
}

func toImageEvent(p imagePayload) profile.ImageEvent {
	var ts time.Time
	if p.EarnedAtUnix > 0 {
		ts = time.Unix(p.EarnedAtUnix, 0).UTC()
	}
	return profile.ImageEvent{
		CollectionID: p.CollectionID,
		CharacterID:  p.CharacterID,
		Image:        p.Image,
		EarnedAt:     ts,
	}
}

func toDesktopRunEvent(p runPayload) profile.RunEvent {
	var ts time.Time
	if p.CompletedAtUnix > 0 {
		ts = time.Unix(p.CompletedAtUnix, 0).UTC()
	}
	return profile.RunEvent{
		RunID:        p.RunID,
		CollectionID: p.CollectionID,
		CharacterID:  p.CharacterID,
		ScoreVersion: p.ScoreVersion,
		LostHands:    p.LostHands,
		LostStages:   p.LostStages,
		CompletedAt:  ts,
		// Always force SourceDesktop server-side on HTTP endpoints; clients
		// can never self-attest SourceSSH.
		Source: profile.SourceDesktop,
	}
}

func (s *Server) stageGuestBatch(ctx context.Context, sess profile.Session, imgs []imagePayload, runs []runPayload) error {
	if len(imgs) > maxOutboxImagesBatch || len(runs) > maxOutboxRunsBatch {
		return fmt.Errorf("%w: batch size exceeds limit", profile.ErrIntegrityViolation)
	}
	for _, img := range imgs {
		if err := sess.RecordImage(ctx, toImageEvent(img)); err != nil {
			return err
		}
	}
	for _, r := range runs {
		if err := sess.RecordRun(ctx, toDesktopRunEvent(r)); err != nil {
			return err
		}
	}
	return nil
}

// --- Private Profile API handlers ---

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	setPrivateHeaders(w)
	var req createRequest
	if err := decodeLimitedJSON(w, r, maxSyncBodyBytes, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Code: "bad_json", Message: "Malformed JSON request."})
		return
	}
	sess := s.store.NewSession(clientIP(r))
	defer sess.Close()

	if err := s.stageGuestBatch(r.Context(), sess, req.Images, req.Runs); err != nil {
		writeProfileErr(w, err)
		return
	}
	res, err := sess.Create(r.Context(), req.Nickname)
	if err != nil {
		writeProfileErr(w, err)
		return
	}
	if req.Public != nil && *req.Public != res.Snapshot.Public {
		if snap, err := sess.SetVisibility(r.Context(), *req.Public); err == nil {
			res.Snapshot = snap
		}
	}
	if res.Snapshot.Public {
		s.invalidateLeaderboardCache()
	}
	writeJSON(w, http.StatusCreated, createResponse{SaveCode: res.SaveCode, Snapshot: res.Snapshot})
}

func (s *Server) openAuthenticatedSession(w http.ResponseWriter, r *http.Request) (profile.Session, string, bool) {
	code, ok := bearerSaveCode(r)
	if !ok {
		setPrivateHeaders(w)
		writeJSON(w, http.StatusUnauthorized, apiError{Code: "missing_code", Message: "Authorization Bearer Profile ID required."})
		return nil, "", false
	}
	sess := s.store.NewSession(clientIP(r))
	ch, err := sess.PrepareRestore(r.Context(), code)
	if err != nil {
		_ = sess.Close()
		writeProfileErr(w, err)
		return nil, "", false
	}
	if ch.NeedsMerge {
		// Fresh session has empty guest journal; NeedsMerge should never trigger here.
		_ = sess.CancelRestore(r.Context(), ch.Token)
		_ = sess.Close()
		writeProfileErr(w, profile.ErrStorageUnavailable)
		return nil, "", false
	}
	return sess, code, true
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	sess, _, ok := s.openAuthenticatedSession(w, r)
	if !ok {
		return
	}
	defer sess.Close()
	setPrivateHeaders(w)
	writeJSON(w, http.StatusOK, snapshotResponse{Snapshot: sess.Snapshot()})
}

func (s *Server) handleRecordImage(w http.ResponseWriter, r *http.Request) {
	var req imagePayload
	if err := decodeLimitedJSON(w, r, maxJSONBodyBytes, &req); err != nil {
		setPrivateHeaders(w)
		writeJSON(w, http.StatusBadRequest, apiError{Code: "bad_json", Message: "Malformed JSON request."})
		return
	}
	sess, _, ok := s.openAuthenticatedSession(w, r)
	if !ok {
		return
	}
	defer sess.Close()
	if err := sess.RecordImage(r.Context(), toImageEvent(req)); err != nil {
		writeProfileErr(w, err)
		return
	}
	setPrivateHeaders(w)
	writeJSON(w, http.StatusOK, snapshotResponse{Snapshot: sess.Snapshot()})
}

func (s *Server) handleRecordRun(w http.ResponseWriter, r *http.Request) {
	var req runPayload
	if err := decodeLimitedJSON(w, r, maxJSONBodyBytes, &req); err != nil {
		setPrivateHeaders(w)
		writeJSON(w, http.StatusBadRequest, apiError{Code: "bad_json", Message: "Malformed JSON request."})
		return
	}
	sess, _, ok := s.openAuthenticatedSession(w, r)
	if !ok {
		return
	}
	defer sess.Close()
	if err := sess.RecordRun(r.Context(), toDesktopRunEvent(req)); err != nil {
		writeProfileErr(w, err)
		return
	}
	s.invalidateLeaderboardCache()
	setPrivateHeaders(w)
	writeJSON(w, http.StatusOK, snapshotResponse{Snapshot: sess.Snapshot()})
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	code, ok := bearerSaveCode(r)
	if !ok {
		setPrivateHeaders(w)
		writeJSON(w, http.StatusUnauthorized, apiError{Code: "missing_code", Message: "Authorization Bearer Profile ID required."})
		return
	}
	var req syncRequest
	if err := decodeLimitedJSON(w, r, maxSyncBodyBytes, &req); err != nil {
		setPrivateHeaders(w)
		writeJSON(w, http.StatusBadRequest, apiError{Code: "bad_json", Message: "Malformed JSON request."})
		return
	}
	sess := s.store.NewSession(clientIP(r))
	defer sess.Close()

	if err := s.stageGuestBatch(r.Context(), sess, req.Images, req.Runs); err != nil {
		writeProfileErr(w, err)
		return
	}
	ch, err := sess.PrepareRestore(r.Context(), code)
	if err != nil {
		writeProfileErr(w, err)
		return
	}
	var snap profile.Snapshot
	if ch.NeedsMerge {
		snap, err = sess.ConfirmRestore(r.Context(), ch.Token)
		if err != nil {
			_ = sess.CancelRestore(r.Context(), ch.Token)
			writeProfileErr(w, err)
			return
		}
		s.invalidateLeaderboardCache()
	} else {
		snap = ch.Snapshot
	}
	setPrivateHeaders(w)
	writeJSON(w, http.StatusOK, snapshotResponse{Snapshot: snap})
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	var req renameRequest
	if err := decodeLimitedJSON(w, r, maxJSONBodyBytes, &req); err != nil {
		setPrivateHeaders(w)
		writeJSON(w, http.StatusBadRequest, apiError{Code: "bad_json", Message: "Malformed JSON request."})
		return
	}
	sess, _, ok := s.openAuthenticatedSession(w, r)
	if !ok {
		return
	}
	defer sess.Close()
	snap, err := sess.Rename(r.Context(), req.Nickname)
	if err != nil {
		writeProfileErr(w, err)
		return
	}
	s.invalidateLeaderboardCache()
	setPrivateHeaders(w)
	writeJSON(w, http.StatusOK, snapshotResponse{Snapshot: snap})
}

func (s *Server) handleVisibility(w http.ResponseWriter, r *http.Request) {
	var req visibilityRequest
	if err := decodeLimitedJSON(w, r, maxJSONBodyBytes, &req); err != nil {
		setPrivateHeaders(w)
		writeJSON(w, http.StatusBadRequest, apiError{Code: "bad_json", Message: "Malformed JSON request."})
		return
	}
	sess, _, ok := s.openAuthenticatedSession(w, r)
	if !ok {
		return
	}
	defer sess.Close()
	snap, err := sess.SetVisibility(r.Context(), req.Public)
	if err != nil {
		writeProfileErr(w, err)
		return
	}
	s.invalidateLeaderboardCache()
	setPrivateHeaders(w)
	writeJSON(w, http.StatusOK, snapshotResponse{Snapshot: snap})
}

func (s *Server) handleRotate(w http.ResponseWriter, r *http.Request) {
	sess, _, ok := s.openAuthenticatedSession(w, r)
	if !ok {
		return
	}
	defer sess.Close()
	ch, err := sess.BeginRotateCode(r.Context())
	if err != nil {
		writeProfileErr(w, err)
		return
	}
	if err := sess.ConfirmRotateCode(r.Context(), ch.Token); err != nil {
		_ = sess.CancelRotateCode(r.Context(), ch.Token)
		writeProfileErr(w, err)
		return
	}
	setPrivateHeaders(w)
	writeJSON(w, http.StatusOK, rotateResponse{SaveCode: ch.NewSaveCode})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	sess, code, ok := s.openAuthenticatedSession(w, r)
	if !ok {
		return
	}
	defer sess.Close()
	if err := sess.Delete(r.Context(), code); err != nil {
		writeProfileErr(w, err)
		return
	}
	s.invalidateLeaderboardCache()
	setPrivateHeaders(w)
	w.WriteHeader(http.StatusNoContent)
}

// --- Public Read-Only High Scores API & C64/Arcade Web Page ---

func (s *Server) applyPublicCORS(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin != "" && (s.corsOrigin == "*" || strings.EqualFold(origin, s.corsOrigin)) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
	} else if s.corsOrigin != "" {
		w.Header().Set("Access-Control-Allow-Origin", s.corsOrigin)
	}
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Accept")
}

func (s *Server) handleHighScoresOptions(w http.ResponseWriter, r *http.Request) {
	s.applyPublicCORS(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getHighScoresJSON(ctx context.Context) ([]byte, error) {
	s.cacheMu.Lock()
	if len(s.cacheBody) > 0 && time.Now().Before(s.cacheUntil) {
		body := s.cacheBody
		s.cacheMu.Unlock()
		return body, nil
	}
	s.cacheMu.Unlock()

	cols, err := s.store.QueryPublicLeaderboards(ctx, progress.RoyalScoreVersion, s.opts.LeaderboardN)
	if err != nil {
		return nil, err
	}
	payload := highScoresResponse{
		GeneratedAtUnix: time.Now().UTC().Unix(),
		ScoreVersion:    progress.RoyalScoreVersion,
		Collections:     cols,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	s.cacheMu.Lock()
	s.cacheBody = raw
	s.cacheUntil = time.Now().Add(s.opts.CacheTTL)
	s.cacheMu.Unlock()
	return raw, nil
}

func (s *Server) handleHighScores(w http.ResponseWriter, r *http.Request) {
	s.applyPublicCORS(w, r)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=15")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	raw, err := s.getHighScoresJSON(r.Context())
	if err != nil {
		writeProfileErr(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) handleCollectionHighScores(w http.ResponseWriter, r *http.Request) {
	s.applyPublicCORS(w, r)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=15")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	colID := r.PathValue("collection")
	raw, err := s.getHighScoresJSON(r.Context())
	if err != nil {
		writeProfileErr(w, err)
		return
	}
	var all highScoresResponse
	if err := json.Unmarshal(raw, &all); err != nil {
		writeProfileErr(w, err)
		return
	}
	for _, col := range all.Collections {
		if col.ID == colID {
			writeJSON(w, http.StatusOK, struct {
				GeneratedAtUnix int64                               `json:"generated_at_unix"`
				ScoreVersion    int                                 `json:"score_version"`
				Collection      profilesqlite.CollectionLeaderboard `json:"collection"`
			}{
				GeneratedAtUnix: all.GeneratedAtUnix,
				ScoreVersion:    all.ScoreVersion,
				Collection:      col,
			})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, apiError{Code: "unknown_collection", Message: "Collection not found."})
}

func (s *Server) handleHighScoresPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(highscoresHTML)
}

func (s *Server) handleHighScoresFont(w http.ResponseWriter, r *http.Request) {
	path, ok := allowedHighScoresFonts[r.PathValue("file")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	data, err := highscoresFonts.ReadFile(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "font/woff2")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
