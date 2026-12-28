package sshaudio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"midnight-royale/internal/sfx"
	"midnight-royale/internal/sshserver"
)

func soundSourceDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "assets", "sound")
	if _, err := os.Stat(filepath.Join(dir, "blip.ogg")); err != nil {
		t.Fatalf("missing assets/sound: %v", err)
	}
	return dir
}

func buildTestPack(t *testing.T) (string, Manifest) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "sound-pack")
	m, err := BuildSoundPack(soundSourceDir(t), out, "2.1.1-test")
	if err != nil {
		t.Fatalf("BuildSoundPack: %v", err)
	}
	return out, m
}

func TestSoundPackReproducibleAndVerified(t *testing.T) {
	t.Parallel()
	src := soundSourceDir(t)
	dirA := filepath.Join(t.TempDir(), "pack-a")
	dirB := filepath.Join(t.TempDir(), "pack-b")

	mA, err := BuildSoundPack(src, dirA, "2.1.1")
	if err != nil {
		t.Fatalf("BuildSoundPack A: %v", err)
	}
	mB, err := BuildSoundPack(src, dirB, "2.1.1")
	if err != nil {
		t.Fatalf("BuildSoundPack B: %v", err)
	}
	if mA.PackHash != mB.PackHash {
		t.Fatalf("sound pack build not reproducible: %s != %s", mA.PackHash, mB.PackHash)
	}
	if len(mA.SFX) != len(sfx.Names) || len(mA.Music) != 1 {
		t.Fatalf("unexpected track counts: sfx=%d music=%d", len(mA.SFX), len(mA.Music))
	}
	if mA.TotalSFXBytes <= 0 || mA.TotalMusicBytes <= 0 || mA.TotalBytes != mA.TotalSFXBytes+mA.TotalMusicBytes {
		t.Fatalf("invalid byte totals: %+v", mA)
	}
	if _, err := VerifySoundPack(dirA); err != nil {
		t.Fatalf("VerifySoundPack: %v", err)
	}

	// Corrupt one byte -> must fail verification.
	blipPath := filepath.Join(dirA, "blip.ogg")
	raw, _ := os.ReadFile(blipPath)
	raw[len(raw)/2] ^= 0xff
	_ = os.WriteFile(blipPath, raw, 0o644)
	if _, err := VerifySoundPack(dirA); err == nil {
		t.Fatal("VerifySoundPack accepted corrupted blip.ogg")
	}

	// Path traversal in manifest -> must fail verification.
	badManifest := mB
	badManifest.SFX[0].Filename = "../blip.ogg"
	badJSON, _ := json.Marshal(badManifest)
	_ = os.WriteFile(filepath.Join(dirB, "manifest.json"), badJSON, 0o644)
	if _, err := VerifySoundPack(dirB); err == nil {
		t.Fatal("VerifySoundPack accepted path traversal filename")
	}

	// Failed rebuild must preserve an existing working pack intact.
	out := filepath.Join(t.TempDir(), "pack-atomic")
	orig, err := BuildSoundPack(src, out, "2.1.1")
	if err != nil {
		t.Fatalf("initial BuildSoundPack: %v", err)
	}
	if _, err := BuildSoundPack(filepath.Join(t.TempDir(), "missing-src"), out, "2.1.2"); err == nil {
		t.Fatal("expected failed build with missing source")
	}
	after, err := VerifySoundPack(out)
	if err != nil {
		t.Fatalf("failed rebuild corrupted previous pack: %v", err)
	}
	if after.PackHash != orig.PackHash {
		t.Fatalf("existing pack changed after failed rebuild: %s != %s", after.PackHash, orig.PackHash)
	}
}

type recordingSink struct {
	mu     sync.Mutex
	events []Event
	delays []time.Duration
	notify chan Event
}

func newRecordingSink() *recordingSink {
	return &recordingSink{notify: make(chan Event, 128)}
}

func (s *recordingSink) OnEvent(ev Event, d time.Duration) {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.delays = append(s.delays, d)
	s.mu.Unlock()
	select {
	case s.notify <- ev:
	default:
	}
}

func (s *recordingSink) waitFor(t *testing.T, timeout time.Duration, pred func(Event) bool) Event {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-s.notify:
			if pred(ev) {
				return ev
			}
		case <-deadline:
			s.mu.Lock()
			got := append([]Event(nil), s.events...)
			s.mu.Unlock()
			t.Fatalf("timed out waiting for audio event; received=%+v", got)
		}
	}
}

func (s *recordingSink) snapshot() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Event(nil), s.events...)
}

func TestSplitDownloadAndSecondConnectionZeroBytesCacheHit(t *testing.T) {
	t.Parallel()
	packDir, manifest := buildTestPack(t)
	bridge, err := StartBridge("127.0.0.1:0", packDir)
	if err != nil {
		t.Fatalf("StartBridge: %v", err)
	}
	defer bridge.Shutdown(context.Background())

	cacheDir := filepath.Join(t.TempDir(), "client-cache")
	recv1 := &Receiver{BaseURL: bridge.BaseURL(), CacheDir: cacheDir}

	// Step 1: SFX-only download first (fast startup).
	resSFX, err := recv1.SyncPack(context.Background(), false)
	if err != nil {
		t.Fatalf("SyncPack SFX: %v", err)
	}
	if resSFX.SFXBytesFetched != manifest.TotalSFXBytes || resSFX.MusicBytesFetch != 0 {
		t.Fatalf("SFX-first fetch mismatch: %+v want sfx=%d", resSFX, manifest.TotalSFXBytes)
	}

	// Step 2: Music fetched on demand while SFX hits cache (0 SFX bytes).
	resFull, err := recv1.SyncPack(context.Background(), true)
	if err != nil {
		t.Fatalf("SyncPack full: %v", err)
	}
	if resFull.SFXBytesFetched != 0 || resFull.MusicBytesFetch != manifest.TotalMusicBytes || resFull.CacheHits != len(manifest.SFX) {
		t.Fatalf("progressive music fetch mismatch: %+v", resFull)
	}

	// Step 3: Second independent connection reuses disk cache -> 0 audio bytes downloaded!
	recv2 := &Receiver{BaseURL: bridge.BaseURL(), CacheDir: cacheDir}
	resReuse, err := recv2.SyncPack(context.Background(), true)
	if err != nil {
		t.Fatalf("SyncPack 2nd connection: %v", err)
	}
	if resReuse.TotalFetched != 0 {
		t.Fatalf("2nd connection downloaded %d bytes, want 0", resReuse.TotalFetched)
	}
	if resReuse.CacheHits != len(manifest.SFX)+len(manifest.Music) {
		t.Fatalf("2nd connection cache hits=%d want %d", resReuse.CacheHits, len(manifest.SFX)+len(manifest.Music))
	}
}

func TestClientCacheResilienceCorruptTruncatedOfflineENOSPCAndVersionBump(t *testing.T) {
	t.Parallel()
	packDir, origManifest := buildTestPack(t)
	bridge, err := StartBridge("127.0.0.1:0", packDir)
	if err != nil {
		t.Fatalf("StartBridge: %v", err)
	}
	defer bridge.Shutdown(context.Background())

	cacheDir := filepath.Join(t.TempDir(), "cache")
	recv := &Receiver{BaseURL: bridge.BaseURL(), CacheDir: cacheDir}
	if _, err := recv.SyncPack(context.Background(), true); err != nil {
		t.Fatalf("initial SyncPack: %v", err)
	}
	manifestBefore, err := os.ReadFile(filepath.Join(cacheDir, "manifest.json"))
	if err != nil {
		t.Fatalf("read cached manifest: %v", err)
	}

	// 1. Corrupt file served on a version bump -> must fail AND keep old cache intact.
	corruptSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pack/manifest.json" {
			bumped := origManifest
			bumped.Version = "2.2.0-corrupt"
			bumped.SFX = append([]TrackEntry(nil), origManifest.SFX...)
			bumped.SFX[0].SHA256 = strings.Repeat("a", 64)
			_ = json.NewEncoder(w).Encode(bumped)
			return
		}
		_, _ = w.Write(make([]byte, origManifest.SFX[0].Bytes))
	}))
	defer corruptSrv.Close()
	if _, err := (&Receiver{BaseURL: corruptSrv.URL, CacheDir: cacheDir}).SyncPack(context.Background(), true); err == nil {
		t.Fatal("expected corrupt download error")
	}
	manifestAfterCorrupt, _ := os.ReadFile(filepath.Join(cacheDir, "manifest.json"))
	if !bytes.Equal(manifestBefore, manifestAfterCorrupt) {
		t.Fatal("corrupt download overwrote existing valid cached manifest")
	}

	// 2. Truncated / aborted download -> must fail AND preserve existing cache.
	truncSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pack/manifest.json" {
			bumped := origManifest
			bumped.Version = "2.2.0-trunc"
			bumped.SFX = append([]TrackEntry(nil), origManifest.SFX...)
			bumped.SFX[0].SHA256 = strings.Repeat("b", 64)
			_ = json.NewEncoder(w).Encode(bumped)
			return
		}
		_, _ = w.Write([]byte("short"))
	}))
	defer truncSrv.Close()
	if _, err := (&Receiver{BaseURL: truncSrv.URL, CacheDir: cacheDir}).SyncPack(context.Background(), true); err == nil {
		t.Fatal("expected truncated download error")
	}
	manifestAfterTrunc, _ := os.ReadFile(filepath.Join(cacheDir, "manifest.json"))
	if !bytes.Equal(manifestBefore, manifestAfterTrunc) {
		t.Fatal("truncated download overwrote existing valid cached manifest")
	}

	// 3. Offline / unreachable server -> returns error cleanly without touching cache.
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedURL := closedSrv.URL
	closedSrv.Close()
	offlineRecv := &Receiver{BaseURL: closedURL, CacheDir: cacheDir, HTTP: &http.Client{Timeout: 2 * time.Second}}
	if _, err := offlineRecv.SyncPack(context.Background(), true); err == nil {
		t.Fatal("expected offline error")
	}
	manifestAfterOffline, _ := os.ReadFile(filepath.Join(cacheDir, "manifest.json"))
	if !bytes.Equal(manifestBefore, manifestAfterOffline) {
		t.Fatal("offline failure altered existing valid cache")
	}

	// 4. Unwritable / colliding cache path (works reliably even when CI runs as root,
	// where POSIX chmod 0555 is bypassed by CAP_DAC_OVERRIDE):
	// 4a. Atomic rename collision (blocking directory at destination track path) ->
	// fails safely with EISDIR, removes temp file, and leaves manifest.json intact.
	blockedDir := filepath.Join(t.TempDir(), "blocked-cache")
	if err := os.MkdirAll(blockedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blockedDir, "manifest.json"), manifestBefore, 0o644); err != nil {
		t.Fatal(err)
	}
	collidePath := filepath.Join(blockedDir, origManifest.SFX[0].SHA256+"-"+origManifest.SFX[0].Filename)
	if err := os.MkdirAll(filepath.Join(collidePath, "keep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Receiver{BaseURL: bridge.BaseURL(), CacheDir: blockedDir}).SyncPack(context.Background(), false); err == nil {
		t.Fatal("expected error writing track over colliding directory path")
	}
	gotBlocked, _ := os.ReadFile(filepath.Join(blockedDir, "manifest.json"))
	if !bytes.Equal(manifestBefore, gotBlocked) {
		t.Fatal("failed write altered existing cache manifest")
	}
	if leftovers, _ := filepath.Glob(filepath.Join(blockedDir, ".track-*")); len(leftovers) != 0 {
		t.Fatalf("failed write left temporary track files behind: %v", leftovers)
	}

	// 4b. CacheDir underneath a regular file -> fails with ENOTDIR even as root.
	notADir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Receiver{BaseURL: bridge.BaseURL(), CacheDir: filepath.Join(notADir, "sub")}).SyncPack(context.Background(), false); err == nil {
		t.Fatal("expected error creating cache dir underneath a regular file")
	}

	// 4c. When running non-root, also assert POSIX read-only directory denial.
	if os.Geteuid() != 0 {
		roDir := filepath.Join(t.TempDir(), "readonly-cache")
		if err := os.MkdirAll(roDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(roDir, "manifest.json"), manifestBefore, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })
		if _, err := (&Receiver{BaseURL: bridge.BaseURL(), CacheDir: roDir}).SyncPack(context.Background(), false); err == nil {
			t.Fatal("expected error writing into read-only cache dir")
		}
		gotRO, _ := os.ReadFile(filepath.Join(roDir, "manifest.json"))
		if !bytes.Equal(manifestBefore, gotRO) {
			t.Fatal("failed write altered existing read-only cache manifest")
		}
	}
}

func TestPairingSecurityAndRevocation(t *testing.T) {
	t.Parallel()
	packDir, _ := buildTestPack(t)
	bridge, err := StartBridge("127.0.0.1:0", packDir)
	if err != nil {
		t.Fatalf("StartBridge: %v", err)
	}
	defer bridge.Shutdown(context.Background())

	// 1. Clean URL contains zero secrets and preserves explicit 127.0.0.1 loopback
	// (avoiding IPv6 ::1 blackholing of "localhost" on Windows 11 + WSL2).
	if strings.Contains(bridge.BaseURL(), "token") || strings.Contains(bridge.BaseURL(), "code") || strings.Contains(bridge.BaseURL(), "?") {
		t.Fatalf("BaseURL must not contain query/secrets: %s", bridge.BaseURL())
	}
	if !strings.HasPrefix(bridge.BaseURL(), "http://127.0.0.1:") {
		t.Fatalf("BaseURL should preserve explicit 127.0.0.1 loopback, got %s", bridge.BaseURL())
	}

	// 2. Unauthenticated event stream rejected.
	resp, err := http.Get(bridge.BaseURL() + "api/events")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/events HTTP %d want 401", resp.StatusCode)
	}

	// 3. Expired pairing code rejected.
	expSess := bridge.NewSession().(*Session)
	expCode := expSess.PairInfo().PairCode
	expSess.ForceExpirePairForTest()
	if _, err := (&Receiver{BaseURL: bridge.BaseURL()}).Pair(context.Background(), expCode); !errors.Is(err, ErrPairRejected) {
		t.Fatalf("expired pair code accepted: %v", err)
	}
	expSess.Close()

	// 4. Single-use pairing code: succeeds once, second attempt rejected.
	sess := bridge.NewSession().(*Session)
	code := sess.PairInfo().PairCode
	recv := &Receiver{BaseURL: bridge.BaseURL(), Sink: newRecordingSink()}
	if _, err := recv.Pair(context.Background(), code); err != nil {
		t.Fatalf("first pair failed: %v", err)
	}
	if _, err := (&Receiver{BaseURL: bridge.BaseURL()}).Pair(context.Background(), code); !errors.Is(err, ErrPairRejected) {
		t.Fatalf("reused pair code accepted: %v", err)
	}

	// 5. Revoke on SSH disconnect sends revoke event and invalidates token immediately.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- recv.StreamEvents(ctx) }()
	recv.Sink.(*recordingSink).waitFor(t, 2*time.Second, func(e Event) bool { return e.Type == "sync" })
	sess.Close()
	recv.Sink.(*recordingSink).waitFor(t, 2*time.Second, func(e Event) bool { return e.Type == "revoke" })
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("StreamEvents after revoke returned err: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("StreamEvents did not exit after revoke")
	}
	// Reconnecting with revoked token must return 401.
	if err := recv.StreamEvents(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("revoked token reconnected: %v", err)
	}

	// 6. Brute-force lockout after maxPairAttempts wrong codes.
	bfSess := bridge.NewSession().(*Session)
	defer bfSess.Close()
	bfCode := bfSess.PairInfo().PairCode
	for i := range maxPairAttempts {
		if _, err := (&Receiver{BaseURL: bridge.BaseURL()}).Pair(context.Background(), "ZZZZ-ZZZZ"); !errors.Is(err, ErrPairRejected) {
			t.Fatalf("wrong code #%d accepted: %v", i, err)
		}
	}
	if _, err := (&Receiver{BaseURL: bridge.BaseURL()}).Pair(context.Background(), bfCode); !errors.Is(err, ErrPairRejected) {
		t.Fatalf("locked session still accepted code after %d bad tries: %v", maxPairAttempts, err)
	}
}

func TestTwoSimultaneousPlayersIsolationMusicSyncMuteAndDedup(t *testing.T) {
	t.Parallel()
	packDir, _ := buildTestPack(t)
	bridge, err := StartBridge("127.0.0.1:0", packDir)
	if err != nil {
		t.Fatalf("StartBridge: %v", err)
	}
	defer bridge.Shutdown(context.Background())

	s1 := bridge.NewSession().(*Session)
	s2 := bridge.NewSession().(*Session)
	defer s1.Close()
	defer s2.Close()

	// Session 1 starts on title screen (music active), Session 2 at table (music off).
	s1.SetEnabled(true)
	s1.PlayMusic()
	s2.SetEnabled(true)

	sink1 := newRecordingSink()
	sink2 := newRecordingSink()
	r1 := &Receiver{BaseURL: bridge.BaseURL(), Sink: sink1}
	r2 := &Receiver{BaseURL: bridge.BaseURL(), Sink: sink2}

	state1, err := r1.Pair(context.Background(), s1.PairInfo().PairCode)
	if err != nil {
		t.Fatalf("pair s1: %v", err)
	}
	state2, err := r2.Pair(context.Background(), s2.PairInfo().PairCode)
	if err != nil {
		t.Fatalf("pair s2: %v", err)
	}
	if !state1.MusicActive || state2.MusicActive {
		t.Fatalf("music sync mismatch on pair: s1=%+v s2=%+v", state1, state2)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = r1.StreamEvents(ctx) }()
	go func() { _ = r2.StreamEvents(ctx) }()

	sync1 := sink1.waitFor(t, 2*time.Second, func(e Event) bool { return e.Type == "sync" })
	sync2 := sink2.waitFor(t, 2*time.Second, func(e Event) bool { return e.Type == "sync" })
	if !sync1.MusicActive || sync2.MusicActive {
		t.Fatalf("music sync mismatch on stream connect: s1=%+v s2=%+v", sync1, sync2)
	}

	// Send distinct SFX to each session — verify zero cross-session bleed.
	s1.Play(sfx.Win)
	s2.Play(sfx.CardPlace)
	s1.FadeMusic(3500 * time.Millisecond)
	s2.Play(sfx.ChipLay)
	s1.SetEnabled(false) // mute mid-effect / mid-music
	s1.Play(sfx.Blip)    // must NOT be emitted while muted
	s2.Play(sfx.Lost)

	sink1.waitFor(t, 2*time.Second, func(e Event) bool { return e.Type == "mute" })
	sink2.waitFor(t, 2*time.Second, func(e Event) bool { return e.Type == "play" && e.ID == sfx.Lost })

	ev1 := sink1.snapshot()
	ev2 := sink2.snapshot()
	for _, e := range ev1 {
		if e.ID == sfx.CardPlace || e.ID == sfx.ChipLay || e.ID == sfx.Lost {
			t.Fatalf("session 1 received session 2 event: %+v", e)
		}
		if e.ID == sfx.Blip {
			t.Fatalf("session 1 emitted blip while muted: %+v", e)
		}
	}
	for _, e := range ev2 {
		if e.ID == sfx.Win || e.Type == "music_fade" || e.Type == "mute" {
			t.Fatalf("session 2 received session 1 event: %+v", e)
		}
	}

	// Sequence deduplication & invalid ID rejection on receiver.
	beforeCount := len(sink2.snapshot())
	if r2.DeliverEvent(Event{Seq: 1, Type: "play", ID: sfx.CardPlace, Enabled: true}) {
		t.Fatal("receiver accepted duplicate/stale sequence number")
	}
	if r2.DeliverEvent(Event{Seq: 999999, Type: "play", ID: "../../etc/passwd", Enabled: true}) {
		t.Fatal("receiver accepted non-allowlisted sound ID")
	}
	if len(sink2.snapshot()) != beforeCount {
		t.Fatal("rejected events reached sink")
	}
}

func TestNonBlockingGameplayWithStalledOrAbsentClient(t *testing.T) {
	t.Parallel()
	packDir, _ := buildTestPack(t)
	bridge, err := StartBridge("127.0.0.1:0", packDir)
	if err != nil {
		t.Fatalf("StartBridge: %v", err)
	}
	defer bridge.Shutdown(context.Background())

	sess := bridge.NewSession().(*Session)
	defer sess.Close()
	sess.SetEnabled(true)

	// No client connected at all: burst 1000 events including win + mute.
	start := time.Now()
	sess.Play(sfx.Win)
	for range 1000 {
		sess.Play(sfx.CardSlide)
	}
	sess.SetEnabled(false)
	elapsed := time.Since(start)
	if elapsed > 100*time.Millisecond {
		t.Fatalf("1000 audio events blocked gameplay for %v", elapsed)
	}
	if sess.DroppedCount() == 0 {
		t.Fatal("expected bounded queue to drop overflow events when no client reads")
	}

	// Verify queued events contain both preserved win and final mute.
	var foundWin, foundMute bool
	for {
		select {
		case ev := <-sess.queue:
			if ev.Type == "play" && ev.ID == sfx.Win {
				foundWin = true
			}
			if ev.Type == "mute" {
				foundMute = true
			}
		default:
			goto done
		}
	}
done:
	if !foundWin || !foundMute {
		t.Fatalf("bounded queue lost critical events: win=%v mute=%v", foundWin, foundMute)
	}
}

func TestEndToEndSSHAudioLatencyAndMenuIntegration(t *testing.T) {
	t.Parallel()
	packDir, _ := buildTestPack(t)
	bridge, err := StartBridge("127.0.0.1:0", packDir)
	if err != nil {
		t.Fatalf("StartBridge: %v", err)
	}
	defer bridge.Shutdown(context.Background())

	// Verify Bridge implements sshserver.AudioSessionProvider cleanly.
	var provider sshserver.AudioSessionProvider = bridge
	sess := provider.NewSession()
	defer sess.Close()
	sess.SetEnabled(true)

	sink := newRecordingSink()
	recv := &Receiver{BaseURL: bridge.BaseURL(), CacheDir: filepath.Join(t.TempDir(), "cache"), Sink: sink}
	if _, err := recv.SyncPack(context.Background(), true); err != nil {
		t.Fatalf("SyncPack: %v", err)
	}
	if _, err := recv.Pair(context.Background(), sess.PairInfo().PairCode); err != nil {
		t.Fatalf("Pair: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = recv.StreamEvents(ctx) }()
	sink.waitFor(t, 2*time.Second, func(e Event) bool { return e.Type == "sync" })

	// Measure event-to-scheduled-playback latency over 30 rapid gameplay events.
	const samples = 30
	latencies := make([]time.Duration, 0, samples)
	for i := range samples {
		t0 := time.Now()
		id := sfx.Names[i%len(sfx.Names)]
		sess.Play(id)
		sink.waitFor(t, 2*time.Second, func(e Event) bool { return e.Type == "play" && e.ID == id })
		latencies = append(latencies, time.Since(t0))
	}
	slices.Sort(latencies)
	p50 := latencies[len(latencies)/2]
	p95 := latencies[(len(latencies)*95)/100]
	p99 := latencies[len(latencies)-1]
	t.Logf("loopback event->schedule latency (excluding speaker output): p50=%v p95=%v p99=%v", p50, p95, p99)
	if p95 > 50*time.Millisecond {
		t.Fatalf("loopback audio scheduling latency too high: p95=%v", p95)
	}

	// Verify receiver HTML page serves cleanly with CSP and zero secrets.
	resp, err := http.Get(bridge.BaseURL())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "MIDNIGHT ROYALE") {
		t.Fatalf("unexpected page response: HTTP %d", resp.StatusCode)
	}
	if resp.Header.Get("Content-Security-Policy") == "" {
		t.Fatal("missing CSP header on audio receiver page")
	}
	// Verify simplified single-CTA audio page, collapsible technical details, and #pair= fragment support.
	page := string(body)
	for _, want := range []string{"Enable Audio", "consumeHashPairCode", "history.replaceState", "<details", "testBtn", "muteBtn"} {
		if !strings.Contains(page, want) {
			t.Fatalf("page.html missing %q", want)
		}
	}
	for _, forbidden := range []string{"Terminal helper", "mraudio", "copyHelperBtn", "copyLinkBtn", "skipBtn", "Copy browser link"} {
		if strings.Contains(page, forbidden) {
			t.Fatalf("page.html should not contain removed UI %q", forbidden)
		}
	}
}

func TestBridgeOptionsPublicHelperInfoAndLoadCachedTracks(t *testing.T) {
	t.Parallel()
	packDir, manifest := buildTestPack(t)

	// Reject dirty public URL with query/fragment.
	if _, err := StartBridgeWithOptions("127.0.0.1:0", packDir, BridgeOptions{
		PublicURL: "https://play.example.com/audio?secret=1",
	}); err == nil {
		t.Fatal("expected StartBridgeWithOptions to reject query string in PublicURL")
	}

	bridge, err := StartBridgeWithOptions("127.0.0.1:0", packDir, BridgeOptions{
		PublicURL: "https://play.example.com/audio",
	})
	if err != nil {
		t.Fatalf("StartBridgeWithOptions: %v", err)
	}
	defer bridge.Shutdown(context.Background())

	if bridge.BaseURL() != "https://play.example.com/audio/" {
		t.Fatalf("BaseURL = %q want normalized public URL", bridge.BaseURL())
	}
	sess := bridge.NewSession()
	defer sess.Close()
	info := sess.PairInfo()
	if info.PageURL != "https://play.example.com/audio/" {
		t.Fatalf("unexpected PairInfo: %+v", info)
	}

	// Verify /api/info returns public metadata.
	localBase := "http://" + bridge.Addr()
	resp, err := http.Get(localBase + "/api/info")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var apiInfo map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&apiInfo); err != nil {
		t.Fatal(err)
	}
	if apiInfo["base_url"] != "https://play.example.com/audio/" {
		t.Fatalf("unexpected /api/info payload: %+v", apiInfo)
	}

	// Verify FetchManifest + SyncPack + LoadCachedTracks round-trip.
	cacheDir := filepath.Join(t.TempDir(), "cache")
	recv := &Receiver{BaseURL: localBase, CacheDir: cacheDir}
	fm, err := recv.FetchManifest(context.Background())
	if err != nil {
		t.Fatalf("FetchManifest: %v", err)
	}
	if fm.PackHash != manifest.PackHash {
		t.Fatalf("FetchManifest hash mismatch")
	}
	if _, err := recv.SyncPack(context.Background(), true); err != nil {
		t.Fatalf("SyncPack: %v", err)
	}
	tracks, loadedM, err := recv.LoadCachedTracks()
	if err != nil {
		t.Fatalf("LoadCachedTracks: %v", err)
	}
	if loadedM.PackHash != manifest.PackHash || len(tracks) != len(sfx.Names)+1 {
		t.Fatalf("LoadCachedTracks mismatch: count=%d hash=%s", len(tracks), loadedM.PackHash)
	}
	if len(tracks[sfx.Blip]) == 0 || len(tracks[sfx.Music]) == 0 {
		t.Fatal("cached tracks missing blip or intro-music bytes")
	}
}

func TestPublicBridgeIsolationOriginAndSecureCookie(t *testing.T) {
	t.Parallel()
	packDir, _ := buildTestPack(t)
	bridge, err := StartBridgeWithOptions("127.0.0.1:0", packDir, BridgeOptions{
		PublicURL: "https://play.example.com/",
	})
	if err != nil {
		t.Fatalf("StartBridgeWithOptions: %v", err)
	}
	defer bridge.Shutdown(context.Background())

	localBase := "http://" + bridge.Addr()
	sess := bridge.NewSession().(*Session)
	defer sess.Close()
	validCode := sess.PairInfo().PairCode

	postPair := func(code, xff, origin string) *http.Response {
		t.Helper()
		body := strings.NewReader(`{"code":"` + code + `"}`)
		req, err := http.NewRequest(http.MethodPost, localBase+"/api/pair", body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. Cross-origin browser request must be rejected with 403 Forbidden.
	badOrigin := postPair(validCode, "198.51.100.7", "https://evil.example")
	_ = badOrigin.Body.Close()
	if badOrigin.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin POST /api/pair HTTP %d want 403", badOrigin.StatusCode)
	}

	// 2. Five wrong codes from attacker IP lock out ONLY that IP, NOT other players.
	for i := range maxPairAttempts {
		resp := postPair("ZZZZ-ZZZZ", "203.0.113.9", "https://play.example.com")
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attacker try #%d HTTP %d want 401", i, resp.StatusCode)
		}
	}
	lockedResp := postPair(validCode, "203.0.113.9", "https://play.example.com")
	_ = lockedResp.Body.Close()
	if lockedResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("locked attacker IP accepted valid code: HTTP %d", lockedResp.StatusCode)
	}

	// 3. Legitimate player from another IP pairs cleanly and gets a Secure cookie.
	okResp := postPair(validCode, "198.51.100.7", "https://play.example.com")
	defer okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("legitimate player pair HTTP %d want 200", okResp.StatusCode)
	}
	var foundSecure bool
	for _, c := range okResp.Cookies() {
		if c.Name == sessionCookieName {
			if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Fatalf("expected Secure+HttpOnly+SameSiteStrict cookie, got %+v", c)
			}
			foundSecure = true
		}
	}
	if !foundSecure {
		t.Fatalf("missing %s cookie in pair response", sessionCookieName)
	}
}

func TestGiggleSoundPackAndSinglePlayEvent(t *testing.T) {
	t.Parallel()
	packDir, manifest := buildTestPack(t)
	if len(sfx.Giggles) != 18 {
		t.Fatalf("len(sfx.Giggles) = %d, want 18", len(sfx.Giggles))
	}
	inManifest := map[string]bool{}
	for _, tr := range manifest.SFX {
		inManifest[tr.ID] = true
	}
	for _, id := range sfx.Giggles {
		if !AllowedID(id) {
			t.Fatalf("AllowedID(%q) = false", id)
		}
		if !inManifest[id] {
			t.Fatalf("sound pack missing giggle %q", id)
		}
	}

	bridge, err := StartBridge("127.0.0.1:0", packDir)
	if err != nil {
		t.Fatalf("StartBridge: %v", err)
	}
	defer bridge.Shutdown(context.Background())

	sess := bridge.NewSession().(*Session)
	defer sess.Close()
	sess.SetEnabled(true)
	// Drain the initial enable sync event before testing playback.
	<-sess.queue

	// Playing one giggle enqueues exactly one play event carrying only the ID.
	sess.Play(sfx.Giggles[7])
	select {
	case ev := <-sess.queue:
		if ev.Type != "play" || ev.ID != sfx.Giggles[7] {
			t.Fatalf("unexpected giggle event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("missing giggle play event")
	}
	select {
	case extra := <-sess.queue:
		t.Fatalf("unexpected extra event after single giggle: %+v", extra)
	default:
	}
}
