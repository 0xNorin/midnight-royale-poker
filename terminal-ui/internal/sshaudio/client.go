package sshaudio

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Sink receives verified, deduplicated playback commands on the client side.
// Tests plug in a silent/virtual sink; a local desktop helper plugs in an
// audio engine without ever embedding SSH transport inside it.
type Sink interface {
	OnEvent(ev Event, scheduleDelay time.Duration)
}

// Receiver is a small, zero-external-dep local audio client implementing the
// exact same pairing, SHA-256 cached pack sync, SSE streaming, sequence
// deduplication, and atomic cache preservation as the browser Web Audio page.
type Receiver struct {
	BaseURL  string
	CacheDir string
	HTTP     *http.Client
	Sink     Sink

	mu              sync.Mutex
	token           string
	lastSeq         uint64
	bytesDownloaded int64
	cacheHits       int
	manifest        Manifest
	hasManifest     bool
}

// SyncResult summarizes one sound pack sync run (split SFX then Music).
type SyncResult struct {
	Manifest        Manifest
	SFXBytesFetched int64
	MusicBytesFetch int64
	TotalFetched    int64
	CacheHits       int
}

// FetchManifest retrieves the remote sound pack manifest without downloading
// any audio tracks so a local helper can show exact size and ask permission
// before writing to disk.
func (r *Receiver) FetchManifest(ctx context.Context) (Manifest, error) {
	cli := r.httpClient()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(r.BaseURL, "/")+"/pack/manifest.json", nil)
	if err != nil {
		return Manifest{}, err
	}
	resp, err := cli.Do(req)
	if err != nil {
		return Manifest{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Manifest{}, fmt.Errorf("fetch manifest: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse manifest: %w", err)
	}
	if m.SchemaVersion != 1 {
		return Manifest{}, fmt.Errorf("unsupported schema %d", m.SchemaVersion)
	}
	return m, nil
}

// LoadCachedTracks reads and SHA-256 verifies all tracks listed in CacheDir's
// active manifest.json into memory, keyed by track ID (for audio.NewFromMap).
func (r *Receiver) LoadCachedTracks() (map[string][]byte, Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(r.CacheDir, "manifest.json"))
	if err != nil {
		return nil, Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, Manifest{}, fmt.Errorf("parse cached manifest: %w", err)
	}
	if m.SchemaVersion != 1 {
		return nil, Manifest{}, fmt.Errorf("unsupported cached schema %d", m.SchemaVersion)
	}
	all := make([]TrackEntry, 0, len(m.SFX)+len(m.Music))
	all = append(all, m.SFX...)
	all = append(all, m.Music...)
	out := make(map[string][]byte, len(all))
	for _, tr := range all {
		if !AllowedID(tr.ID) || strings.Contains(tr.Filename, "/") || strings.Contains(tr.Filename, "\\") || strings.Contains(tr.Filename, "..") {
			return nil, Manifest{}, fmt.Errorf("unsafe cached track %q", tr.Filename)
		}
		p := filepath.Join(r.CacheDir, tr.SHA256+"-"+tr.Filename)
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, Manifest{}, fmt.Errorf("read cached %s: %w", tr.ID, err)
		}
		if int64(len(data)) != tr.Bytes {
			return nil, Manifest{}, fmt.Errorf("cached %s size mismatch", tr.ID)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != tr.SHA256 {
			return nil, Manifest{}, fmt.Errorf("cached %s sha256 mismatch", tr.ID)
		}
		out[tr.ID] = data
	}
	return out, m, nil
}

// Pair exchanges the one-time pairing code with the bridge. The code is sent in
// the JSON POST body and never appears in any URL.
func (r *Receiver) Pair(ctx context.Context, code string) (Event, error) {
	cli := r.httpClient()
	body, _ := json.Marshal(map[string]string{"code": code})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(r.BaseURL, "/")+"/api/pair", bytes.NewReader(body))
	if err != nil {
		return Event{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := cli.Do(req)
	if err != nil {
		return Event{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Event{}, fmt.Errorf("%w: HTTP %d", ErrPairRejected, resp.StatusCode)
	}
	var out struct {
		Paired bool   `json:"paired"`
		Token  string `json:"token"`
		State  Event  `json:"state"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Event{}, err
	}
	if !out.Paired || out.Token == "" {
		return Event{}, ErrPairRejected
	}
	r.mu.Lock()
	r.token = out.Token
	r.mu.Unlock()
	return out.State, nil
}

// SyncPack downloads and SHA-256-verifies the manifest and tracks (SFX first,
// then optionally Music) into CacheDir using atomic temp-file writes. If a
// download fails, is truncated, corrupt, offline, or hits ENOSPC, any existing
// verified cached pack in CacheDir is left completely intact.
func (r *Receiver) SyncPack(ctx context.Context, includeMusic bool) (SyncResult, error) {
	var res SyncResult
	cli := r.httpClient()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(r.BaseURL, "/")+"/pack/manifest.json", nil)
	if err != nil {
		return res, err
	}
	resp, err := cli.Do(req)
	if err != nil {
		return res, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return res, fmt.Errorf("fetch manifest: HTTP %d", resp.StatusCode)
	}
	manifestBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return res, err
	}
	var m Manifest
	if err := json.Unmarshal(manifestBytes, &m); err != nil {
		return res, fmt.Errorf("parse manifest: %w", err)
	}
	if m.SchemaVersion != 1 {
		return res, fmt.Errorf("unsupported schema %d", m.SchemaVersion)
	}

	if err := os.MkdirAll(r.CacheDir, 0o755); err != nil {
		return res, fmt.Errorf("cache mkdir: %w", err)
	}

	fetchOne := func(tr TrackEntry) (int64, bool, error) {
		if !AllowedID(tr.ID) || strings.Contains(tr.Filename, "/") || strings.Contains(tr.Filename, "..") {
			return 0, false, fmt.Errorf("unsafe track %q", tr.Filename)
		}
		cachedPath := filepath.Join(r.CacheDir, tr.SHA256+"-"+tr.Filename)
		if gotSum, gotSize, err := sha256File(cachedPath); err == nil && gotSize == tr.Bytes && gotSum == tr.SHA256 {
			return 0, true, nil
		}
		treq, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(r.BaseURL, "/")+"/pack/"+tr.Filename, nil)
		if err != nil {
			return 0, false, err
		}
		tresp, err := cli.Do(treq)
		if err != nil {
			return 0, false, err
		}
		defer tresp.Body.Close()
		if tresp.StatusCode != http.StatusOK {
			return 0, false, fmt.Errorf("fetch %s: HTTP %d", tr.Filename, tresp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(tresp.Body, tr.Bytes+1024))
		if err != nil {
			return 0, false, fmt.Errorf("read %s: %w", tr.Filename, err)
		}
		if int64(len(data)) != tr.Bytes {
			return 0, false, fmt.Errorf("truncated/size mismatch %s: got %d want %d", tr.Filename, len(data), tr.Bytes)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != tr.SHA256 {
			return 0, false, fmt.Errorf("corrupt %s: sha256 mismatch", tr.Filename)
		}
		// Write to temp file and rename atomically so partial writes never
		// corrupt an existing cached file.
		tmp, err := os.CreateTemp(r.CacheDir, ".track-*")
		if err != nil {
			return 0, false, err
		}
		tmpName := tmp.Name()
		if _, werr := tmp.Write(data); werr != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return 0, false, werr
		}
		if cerr := tmp.Close(); cerr != nil {
			_ = os.Remove(tmpName)
			return 0, false, cerr
		}
		if rerr := os.Rename(tmpName, cachedPath); rerr != nil {
			_ = os.Remove(tmpName)
			return 0, false, rerr
		}
		return int64(len(data)), false, nil
	}

	// Stage SFX first for minimal initial startup transfer.
	for _, tr := range m.SFX {
		n, hit, err := fetchOne(tr)
		if err != nil {
			return res, err
		}
		res.SFXBytesFetched += n
		if hit {
			res.CacheHits++
		}
	}
	if includeMusic {
		for _, tr := range m.Music {
			n, hit, err := fetchOne(tr)
			if err != nil {
				return res, err
			}
			res.MusicBytesFetch += n
			if hit {
				res.CacheHits++
			}
		}
	}

	// Atomically update active manifest.json ONLY after all requested tracks
	// verified cleanly.
	tmpM, err := os.CreateTemp(r.CacheDir, ".manifest-*")
	if err != nil {
		return res, err
	}
	tmpMName := tmpM.Name()
	if _, err := tmpM.Write(manifestBytes); err != nil {
		_ = tmpM.Close()
		_ = os.Remove(tmpMName)
		return res, err
	}
	if err := tmpM.Close(); err != nil {
		_ = os.Remove(tmpMName)
		return res, err
	}
	if err := os.Rename(tmpMName, filepath.Join(r.CacheDir, "manifest.json")); err != nil {
		_ = os.Remove(tmpMName)
		return res, err
	}

	res.Manifest = m
	res.TotalFetched = res.SFXBytesFetched + res.MusicBytesFetch
	r.mu.Lock()
	r.bytesDownloaded += res.TotalFetched
	r.cacheHits += res.CacheHits
	r.manifest = m
	r.hasManifest = true
	r.mu.Unlock()
	return res, nil
}

// StreamEvents connects to /api/events and dispatches verified, sequence-
// deduplicated events to Sink until ctx is cancelled or the session is revoked.
func (r *Receiver) StreamEvents(ctx context.Context) error {
	r.mu.Lock()
	tok := r.token
	r.mu.Unlock()
	if tok == "" {
		return errors.New("sshaudio: not paired")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(r.BaseURL, "/")+"/api/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := r.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("events stream: HTTP %d", resp.StatusCode)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 64*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev Event
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			continue
		}
		r.DeliverEvent(ev)
		if ev.Type == "revoke" {
			return nil
		}
	}
	return scanner.Err()
}

// DeliverEvent applies sequence deduplication and forwards valid events to Sink.
func (r *Receiver) DeliverEvent(ev Event) bool {
	if ev.ID != "" {
		if ev.Type == "ambience_play" || ev.Type == "ambience_stop" {
			if !AllowedAmbienceID(ev.ID) {
				return false
			}
		} else if !AllowedID(ev.ID) {
			return false
		}
	}
	r.mu.Lock()
	if ev.Seq > 0 && ev.Seq <= r.lastSeq && ev.Type != "sync" && ev.Type != "revoke" {
		r.mu.Unlock()
		return false
	}
	if ev.Seq > r.lastSeq {
		r.lastSeq = ev.Seq
	}
	sink := r.Sink
	r.mu.Unlock()
	if sink != nil {
		delay := time.Duration(0)
		if ev.ServerUnixMS > 0 {
			if d := time.Since(time.UnixMilli(ev.ServerUnixMS)); d > 0 {
				delay = d
			}
		}
		sink.OnEvent(ev, delay)
	}
	return true
}

func (r *Receiver) httpClient() *http.Client {
	if r.HTTP != nil {
		return r.HTTP
	}
	return &http.Client{Timeout: 0}
}
