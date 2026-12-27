package sshaudio

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"midnight-royale/internal/sfx"
)

//go:embed page.html
var receiverHTML []byte

const (
	pairCodeTTL        = 5 * time.Minute
	maxPairAttempts    = 5
	eventQueueCapacity = 64
	sessionCookieName  = "mr_audio_session"
)

// Event is one bounded, semantic audio instruction sent from server to a single
// paired local receiver. No game state, cards, or executable payloads ever
// cross this boundary.
type Event struct {
	Seq            uint64  `json:"seq"`
	Type           string  `json:"type"` // play, stop, music_play, music_fade, music_stop, ambience_play, ambience_stop, mute, sync, revoke
	ID             string  `json:"id,omitempty"`
	FadeMS         int64   `json:"fade_ms,omitempty"`
	GainDB         float64 `json:"gain_db,omitempty"`
	Enabled        bool    `json:"enabled"`
	MusicActive    bool    `json:"music_active"`
	AmbienceID     string  `json:"ambience_id,omitempty"`
	AmbienceGainDB float64 `json:"ambience_gain_db,omitempty"`
	ServerUnixMS   int64   `json:"server_unix_ms"`
}

// BridgeOptions configures optional public-facing metadata on the audio bridge.
type BridgeOptions struct {
	// PublicURL overrides the URL printed in SSH menus when mrssh sits behind
	// an HTTPS reverse proxy (must be a clean base URL with no query/secrets).
	PublicURL string
}

type ipPairGuard struct {
	failures    int
	lockedUntil time.Time
	lastSeen    time.Time
}

// Bridge serves the optional local web-audio receiver page, static SHA-256
// verified sound pack files, one-time session pairing, and authenticated SSE
// event streams. Bound to loopback by default.
type Bridge struct {
	packDir    string
	manifest   Manifest
	byFile     map[string]TrackEntry
	ln         net.Listener
	httpSrv    *http.Server
	baseURL    string
	publicHost string
	secure     bool

	mu            sync.Mutex
	sessionsByID  map[string]*Session
	codeToSession map[string]*Session
	tokenToSess   map[string]*Session
	ipGuards      map[string]*ipPairGuard
	failedGlobal  atomic.Int64
	nowFunc       func() time.Time
}

// StartBridge verifies packDir and starts the optional audio HTTP/SSE bridge on
// listenAddr (e.g. "127.0.0.1:22223" or "127.0.0.1:0" in tests).
func StartBridge(listenAddr, packDir string) (*Bridge, error) {
	return StartBridgeWithOptions(listenAddr, packDir, BridgeOptions{})
}

// StartBridgeWithOptions starts the audio bridge with optional public URL metadata.
func StartBridgeWithOptions(listenAddr, packDir string, opts BridgeOptions) (*Bridge, error) {
	if listenAddr == "" {
		listenAddr = "127.0.0.1:22223"
	}
	manifest, err := VerifySoundPack(packDir)
	if err != nil {
		return nil, fmt.Errorf("sshaudio: %w", err)
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("sshaudio listen %s: %w", listenAddr, err)
	}
	byFile := make(map[string]TrackEntry, len(manifest.SFX)+len(manifest.Music)+len(manifest.Ambience))
	for _, tr := range append(append(append([]TrackEntry(nil), manifest.SFX...), manifest.Music...), manifest.Ambience...) {
		byFile[tr.Filename] = tr
	}
	// Keep explicit IPv4 loopback (http://127.0.0.1:<port>/) rather than
	// rewriting to "localhost": browsers on Windows 11 + WSL2 mirrored
	// networking try IPv6 [::1] first and time out, whereas 127.0.0.1 connects
	// directly and is still a W3C Secure Context (crypto.subtle + Cache API).
	baseURL := "http://" + ln.Addr().String() + "/"
	if pub := strings.TrimSpace(opts.PublicURL); pub != "" {
		if strings.ContainsAny(pub, "?#") {
			_ = ln.Close()
			return nil, errors.New("sshaudio: public URL must not contain query or fragment")
		}
		if !strings.HasSuffix(pub, "/") {
			pub += "/"
		}
		baseURL = pub
	}
	var publicHost string
	if u, err := url.Parse(baseURL); err == nil {
		publicHost = strings.ToLower(u.Host)
	}
	b := &Bridge{
		packDir:       packDir,
		manifest:      manifest,
		byFile:        byFile,
		ln:            ln,
		baseURL:       baseURL,
		publicHost:    publicHost,
		secure:        strings.HasPrefix(strings.ToLower(baseURL), "https://"),
		sessionsByID:  map[string]*Session{},
		codeToSession: map[string]*Session{},
		tokenToSess:   map[string]*Session{},
		ipGuards:      map[string]*ipPairGuard{},
		nowFunc:       time.Now,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", b.handlePage)
	mux.HandleFunc("GET /api/info", b.handleInfo)
	mux.HandleFunc("POST /api/pair", b.handlePair)
	mux.HandleFunc("GET /api/events", b.handleEvents)
	mux.HandleFunc("GET /pack/manifest.json", b.handleManifest)
	mux.HandleFunc("GET /pack/{file}", b.handlePackFile)

	b.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = b.httpSrv.Serve(ln)
	}()
	return b, nil
}

// Addr returns the bound TCP address.
func (b *Bridge) Addr() string { return b.ln.Addr().String() }

// BaseURL returns the clean receiver page URL (contains zero secrets).
func (b *Bridge) BaseURL() string { return b.baseURL }

// Manifest returns the verified sound pack manifest.
func (b *Bridge) Manifest() Manifest { return b.manifest }

// Shutdown gracefully stops the HTTP/SSE bridge and revokes all sessions.
func (b *Bridge) Shutdown(ctx context.Context) error {
	b.mu.Lock()
	sessions := make([]*Session, 0, len(b.sessionsByID))
	for _, s := range b.sessionsByID {
		sessions = append(sessions, s)
	}
	b.mu.Unlock()
	for _, s := range sessions {
		s.Close()
	}
	return b.httpSrv.Shutdown(ctx)
}

// NewSession allocates one isolated AudioSession bound to a single SSH session.
func (b *Bridge) NewSession() sfx.AudioSession {
	code := generatePairCode()
	id := generateToken(12)
	s := &Session{
		bridge:      b,
		id:          id,
		pairCode:    code,
		pairExpires: b.nowFunc().Add(pairCodeTTL),
		queue:       make(chan Event, eventQueueCapacity),
		closedCh:    make(chan struct{}),
	}
	b.mu.Lock()
	b.sessionsByID[id] = s
	b.codeToSession[code] = s
	b.mu.Unlock()
	return s
}

func (b *Bridge) handlePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; media-src 'self' blob:; frame-ancestors 'none'")
	_, _ = w.Write(receiverHTML)
}

func (b *Bridge) handleInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"base_url":    b.baseURL,
		"version":     b.manifest.Version,
		"total_bytes": b.manifest.TotalBytes,
	})
}

func (b *Bridge) handleManifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", `"`+b.manifest.PackHash+`"`)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == `"`+b.manifest.PackHash+`"` {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	raw, err := os.ReadFile(filepath.Join(b.packDir, "manifest.json"))
	if err != nil {
		http.Error(w, "manifest unavailable", http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(raw)
}

func (b *Bridge) handlePackFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	entry, ok := b.byFile[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	etag := `"` + entry.SHA256 + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", entry.Codec)
	http.ServeFile(w, r, filepath.Join(b.packDir, entry.Filename))
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	ip := net.ParseIP(host)
	// Trust reverse-proxy forwarded IP headers ONLY when the direct TCP peer is
	// loopback (e.g. local Caddy/nginx in front of mrssh). Direct clients cannot
	// spoof their IP via X-Forwarded-For.
	if ip != nil && ip.IsLoopback() {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if first, _, _ := strings.Cut(xff, ","); strings.TrimSpace(first) != "" {
				if parsed := net.ParseIP(strings.TrimSpace(first)); parsed != nil {
					return parsed.String()
				}
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			if parsed := net.ParseIP(xri); parsed != nil {
				return parsed.String()
			}
		}
	}
	if ip != nil {
		return ip.String()
	}
	return host
}

func (b *Bridge) originAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true // non-browser clients (e.g. curl) omit Origin
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	oh := strings.ToLower(u.Host)
	if b.publicHost != "" && oh == b.publicHost {
		return true
	}
	if rh := strings.ToLower(strings.TrimSpace(r.Host)); rh != "" && oh == rh {
		return true
	}
	return false
}

func (b *Bridge) handlePair(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !b.originAllowed(r) {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	norm := normalizePairCode(req.Code)
	if len(norm) < 4 {
		http.Error(w, "invalid pairing code", http.StatusUnauthorized)
		return
	}

	now := b.nowFunc()
	ip := clientIP(r)
	b.mu.Lock()
	// Evict stale IP guard entries opportunistically so memory stays bounded.
	if len(b.ipGuards) > 4096 {
		for k, g := range b.ipGuards {
			if now.Sub(g.lastSeen) > 10*time.Minute && now.After(g.lockedUntil) {
				delete(b.ipGuards, k)
			}
		}
	}
	guard := b.ipGuards[ip]
	if guard != nil && now.Before(guard.lockedUntil) {
		guard.lastSeen = now
		b.failedGlobal.Add(1)
		b.mu.Unlock()
		http.Error(w, "too many failed pairing attempts; try again later", http.StatusUnauthorized)
		return
	}

	var matched *Session
	for code, s := range b.codeToSession {
		if subtle.ConstantTimeCompare([]byte(code), []byte(norm)) == 1 {
			matched = s
			break
		}
	}
	if matched == nil {
		// Lock out ONLY the offending client IP after maxPairAttempts wrong codes
		// so one remote attacker cannot DoS other legitimate players' pairing codes.
		if guard == nil {
			guard = &ipPairGuard{}
			b.ipGuards[ip] = guard
		}
		if now.Sub(guard.lastSeen) > pairCodeTTL {
			guard.failures = 0
		}
		guard.failures++
		guard.lastSeen = now
		if guard.failures >= maxPairAttempts {
			guard.lockedUntil = now.Add(pairCodeTTL)
		}
		b.failedGlobal.Add(1)
		b.mu.Unlock()
		http.Error(w, "invalid, expired, or locked pairing code", http.StatusUnauthorized)
		return
	}
	if guard != nil {
		delete(b.ipGuards, ip)
	}

	matched.mu.Lock()
	if matched.closed || matched.paired || matched.pairLocked || now.After(matched.pairExpires) {
		delete(b.codeToSession, matched.pairCode)
		matched.mu.Unlock()
		b.mu.Unlock()
		http.Error(w, "pairing code expired or already used", http.StatusUnauthorized)
		return
	}
	// Single-use pairing code consumed immediately; mint a session token bound
	// strictly to this one SSH session.
	delete(b.codeToSession, matched.pairCode)
	token := generateToken(32)
	matched.paired = true
	matched.token = token
	b.tokenToSess[token] = matched
	syncEv := matched.syncEventLocked()
	onPaired := matched.onPaired
	matched.mu.Unlock()
	b.mu.Unlock()
	if onPaired != nil {
		onPaired()
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/api/",
		HttpOnly: true,
		Secure:   b.secure,
		SameSite: http.SameSiteStrictMode,
	})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"paired":       true,
		"token":        token, // for non-cookie local helper clients; never placed in URLs
		"manifest_url": "/pack/manifest.json",
		"events_url":   "/api/events",
		"state":        syncEv,
	})
}

func (b *Bridge) authenticateEventStream(r *http.Request) *Session {
	var token string
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		token = c.Value
	}
	if h := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); h != "" && h != r.Header.Get("Authorization") {
		token = strings.TrimSpace(h)
	}
	if token == "" {
		return nil
	}
	b.mu.Lock()
	sess := b.tokenToSess[token]
	b.mu.Unlock()
	if sess == nil {
		return nil
	}
	sess.mu.Lock()
	closed := sess.closed
	sess.mu.Unlock()
	if closed {
		return nil
	}
	return sess
}

func (b *Bridge) handleEvents(w http.ResponseWriter, r *http.Request) {
	sess := b.authenticateEventStream(r)
	if sess == nil {
		http.Error(w, "unauthorized or revoked audio session", http.StatusUnauthorized)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// Mark receiver connected and send immediate authoritative sync snapshot.
	sess.mu.Lock()
	sess.connectedCount++
	syncEv := sess.syncEventLocked()
	sess.mu.Unlock()
	defer func() {
		sess.mu.Lock()
		if sess.connectedCount > 0 {
			sess.connectedCount--
		}
		sess.mu.Unlock()
	}()

	writeEvent := func(ev Event) error {
		payload, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", ev.Seq, payload); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	if err := writeEvent(syncEv); err != nil {
		return
	}

	keepalive := time.NewTicker(20 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-sess.closedCh:
			_ = writeEvent(Event{
				Seq:          sess.nextSeq(),
				Type:         "revoke",
				Enabled:      false,
				MusicActive:  false,
				ServerUnixMS: b.nowFunc().UnixMilli(),
			})
			return
		case ev := <-sess.queue:
			if err := writeEvent(ev); err != nil {
				return
			}
		case <-keepalive.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// Session implements sshserver.AudioSession and sfx.Player for one SSH session.
type Session struct {
	bridge         *Bridge
	id             string
	pairCode       string
	pairExpires    time.Time
	mu             sync.Mutex
	paired         bool
	pairLocked     bool
	pairAttempts   int
	token          string
	connectedCount int
	enabled        bool
	musicDesired   bool
	musicPlaying   bool
	ambDesiredID   string
	ambDesiredGain float64
	ambPlayingID   string
	seq            uint64
	dropped        uint64
	closed         bool
	closedCh       chan struct{}
	queue          chan Event
	onPaired       func()
}

var _ sfx.AudioSession = (*Session)(nil)
var _ sfx.Player = (*Session)(nil)
var _ sfx.AmbiencePlayer = (*Session)(nil)

func (s *Session) nextSeq() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	return s.seq
}

func (s *Session) syncEventLocked() Event {
	// Seq 0 marks an out-of-band state snapshot so sending sync on SSE connect
	// never advances the receiver's high-water mark past already-queued play
	// events waiting in s.queue.
	ambID := ""
	ambGain := 0.0
	if s.enabled && s.ambDesiredID != "" {
		ambID = s.ambDesiredID
		ambGain = s.ambDesiredGain
	}
	return Event{
		Seq:            0,
		Type:           "sync",
		Enabled:        s.enabled,
		MusicActive:    s.enabled && s.musicDesired,
		AmbienceID:     ambID,
		AmbienceGainDB: ambGain,
		ServerUnixMS:   s.bridge.nowFunc().UnixMilli(),
	}
}

func (s *Session) enqueueLocked(ev Event) {
	if s.closed {
		return
	}
	select {
	case s.queue <- ev:
		return
	default:
	}
	// Bounded queue full (slow or absent client): drop oldest non-win event so
	// gameplay NEVER blocks on audio delivery. Critical state transitions
	// (mute/music_stop) always succeed by dropping stale queued events.
	select {
	case old := <-s.queue:
		if old.Type == "play" && old.ID == sfx.Win && ev.Type != "mute" && ev.Type != "music_stop" {
			// Preserve victory fanfare if possible when a lower-priority SFX arrives.
			select {
			case s.queue <- old:
			default:
			}
			s.dropped++
			return
		}
		s.dropped++
	default:
	}
	select {
	case s.queue <- ev:
	default:
		s.dropped++
	}
}

func (s *Session) PairInfo() sfx.AudioPairInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.bridge.manifest
	return sfx.AudioPairInfo{
		Enabled:         true,
		PageURL:         s.bridge.baseURL,
		PairCode:        formatPairCode(s.pairCode),
		SFXPackBytes:    m.TotalSFXBytes,
		MusicPackBytes:  m.TotalMusicBytes,
		TotalPackBytes:  m.TotalBytes,
		CodecSummary:    m.CodecSummary,
		ClientConnected: s.paired || s.connectedCount > 0,
	}
}

func (s *Session) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.paired || s.connectedCount > 0
}

func (s *Session) SetOnPaired(fn func()) {
	s.mu.Lock()
	s.onPaired = fn
	s.mu.Unlock()
}

func (s *Session) DroppedCount() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropped
}

func (s *Session) Play(name string) {
	if !AllowedID(name) || name == sfx.Music {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.enabled || s.closed {
		return
	}
	s.seq++
	s.enqueueLocked(Event{
		Seq:          s.seq,
		Type:         "play",
		ID:           name,
		Enabled:      true,
		MusicActive:  s.musicPlaying,
		ServerUnixMS: s.bridge.nowFunc().UnixMilli(),
	})
}

func (s *Session) Stop(name string) {
	if !AllowedID(name) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.seq++
	s.enqueueLocked(Event{
		Seq:          s.seq,
		Type:         "stop",
		ID:           name,
		Enabled:      s.enabled,
		MusicActive:  s.musicPlaying,
		ServerUnixMS: s.bridge.nowFunc().UnixMilli(),
	})
}

func (s *Session) PlayMusic() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.musicDesired = true
	if !s.enabled || s.musicPlaying {
		return
	}
	s.musicPlaying = true
	s.seq++
	s.enqueueLocked(Event{
		Seq:          s.seq,
		Type:         "music_play",
		ID:           sfx.Music,
		Enabled:      true,
		MusicActive:  true,
		ServerUnixMS: s.bridge.nowFunc().UnixMilli(),
	})
}

func (s *Session) FadeMusic(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.musicDesired = false
	if !s.musicPlaying {
		return
	}
	s.musicPlaying = false
	s.seq++
	s.enqueueLocked(Event{
		Seq:          s.seq,
		Type:         "music_fade",
		ID:           sfx.Music,
		FadeMS:       d.Milliseconds(),
		Enabled:      s.enabled,
		MusicActive:  false,
		ServerUnixMS: s.bridge.nowFunc().UnixMilli(),
	})
}

func (s *Session) StopMusic() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.musicDesired = false
	if !s.musicPlaying {
		return
	}
	s.musicPlaying = false
	s.seq++
	s.enqueueLocked(Event{
		Seq:          s.seq,
		Type:         "music_stop",
		ID:           sfx.Music,
		Enabled:      s.enabled,
		MusicActive:  false,
		ServerUnixMS: s.bridge.nowFunc().UnixMilli(),
	})
}

func (s *Session) PlayAmbience(id string, gainDB float64) {
	if !AllowedAmbienceID(id) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.ambDesiredID = id
	s.ambDesiredGain = gainDB
	if !s.enabled {
		return
	}
	s.ambPlayingID = id
	s.seq++
	s.enqueueLocked(Event{
		Seq:            s.seq,
		Type:           "ambience_play",
		ID:             id,
		GainDB:         gainDB,
		Enabled:        true,
		MusicActive:    s.musicPlaying,
		AmbienceID:     id,
		AmbienceGainDB: gainDB,
		ServerUnixMS:   s.bridge.nowFunc().UnixMilli(),
	})
}

func (s *Session) StopAmbience(fade time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.ambDesiredID = ""
	s.ambDesiredGain = 0
	if s.ambPlayingID == "" {
		return
	}
	s.ambPlayingID = ""
	s.seq++
	s.enqueueLocked(Event{
		Seq:          s.seq,
		Type:         "ambience_stop",
		FadeMS:       fade.Milliseconds(),
		Enabled:      s.enabled,
		MusicActive:  s.musicPlaying,
		ServerUnixMS: s.bridge.nowFunc().UnixMilli(),
	})
}

func (s *Session) SetEnabled(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.enabled == on {
		return
	}
	s.enabled = on
	if !on {
		s.musicPlaying = false
		s.ambPlayingID = ""
		s.seq++
		s.enqueueLocked(Event{
			Seq:          s.seq,
			Type:         "mute",
			Enabled:      false,
			MusicActive:  false,
			ServerUnixMS: s.bridge.nowFunc().UnixMilli(),
		})
		return
	}
	// Turning sound back on: resume desired intro music and/or scene ambience cleanly.
	sent := false
	if s.musicDesired && !s.musicPlaying {
		s.musicPlaying = true
		s.seq++
		s.enqueueLocked(Event{
			Seq:          s.seq,
			Type:         "music_play",
			ID:           sfx.Music,
			Enabled:      true,
			MusicActive:  true,
			ServerUnixMS: s.bridge.nowFunc().UnixMilli(),
		})
		sent = true
	}
	if s.ambDesiredID != "" && s.ambPlayingID != s.ambDesiredID {
		s.ambPlayingID = s.ambDesiredID
		s.seq++
		s.enqueueLocked(Event{
			Seq:            s.seq,
			Type:           "ambience_play",
			ID:             s.ambDesiredID,
			GainDB:         s.ambDesiredGain,
			Enabled:        true,
			MusicActive:    s.musicPlaying,
			AmbienceID:     s.ambDesiredID,
			AmbienceGainDB: s.ambDesiredGain,
			ServerUnixMS:   s.bridge.nowFunc().UnixMilli(),
		})
		sent = true
	}
	if !sent {
		s.enqueueLocked(s.syncEventLocked())
	}
}

// Close revokes the pairing code and active token immediately and closes any
// connected SSE stream.
func (s *Session) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	code := s.pairCode
	token := s.token
	close(s.closedCh)
	s.mu.Unlock()

	s.bridge.mu.Lock()
	delete(s.bridge.sessionsByID, s.id)
	delete(s.bridge.codeToSession, code)
	if token != "" {
		delete(s.bridge.tokenToSess, token)
	}
	s.bridge.mu.Unlock()
}

// ForceExpirePairForTest moves the pairing deadline into the past for tests.
func (s *Session) ForceExpirePairForTest() {
	s.mu.Lock()
	s.pairExpires = s.bridge.nowFunc().Add(-time.Second)
	s.mu.Unlock()
}

const pairAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ" // unambiguous Crockford-like 32-char set

func generatePairCode() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	var out [8]byte
	for i, b := range raw {
		out[i] = pairAlphabet[int(b)%len(pairAlphabet)]
	}
	return string(out[:])
}

func formatPairCode(raw string) string {
	if len(raw) == 8 {
		return raw[:4] + "-" + raw[4:]
	}
	return raw
}

func normalizePairCode(in string) string {
	in = strings.ToUpper(strings.TrimSpace(in))
	return strings.ReplaceAll(strings.ReplaceAll(in, "-", ""), " ", "")
}

func generateToken(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

var ErrPairRejected = errors.New("sshaudio: pairing rejected")
