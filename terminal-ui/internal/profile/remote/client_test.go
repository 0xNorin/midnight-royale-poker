package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/profile"
	profilesqlite "midnight-royale/internal/profile/sqlite"
	"midnight-royale/internal/profileapi"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/ui"
)

func testRunID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:])
}

func startTestProfileAPI(t *testing.T) (*profilesqlite.Store, *profileapi.Server) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")
	st, err := profilesqlite.Open(ctx, profilesqlite.Config{
		Path:            dbPath,
		DeletionLogPath: dbPath + ".deletions.log",
		Catalog:         ui.ProfileCatalog(),
		AllowCreate:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	api, err := profileapi.Start(st, profileapi.Options{Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = api.Shutdown(context.Background()) })
	return st, api
}

type countingProxy struct {
	mu     sync.Mutex
	counts map[string]int
	total  atomic.Int32
	srv    *httptest.Server
}

func newCountingProxy(t *testing.T, handler http.Handler) *countingProxy {
	t.Helper()
	cp := &countingProxy{counts: map[string]int{}}
	cp.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		cp.mu.Lock()
		cp.counts[key]++
		cp.mu.Unlock()
		cp.total.Add(1)
		if handler != nil {
			handler.ServeHTTP(w, r)
			return
		}
		http.Error(w, `{"code":"storage_unavailable"}`, http.StatusServiceUnavailable)
	}))
	t.Cleanup(cp.srv.Close)
	return cp
}

func (c *countingProxy) Total() int { return int(c.total.Load()) }

func (c *countingProxy) Count(methodPath string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[methodPath]
}

func TestOfflineFirstDefaultZeroNetworkAndNoQueue(t *testing.T) {
	ctx := context.Background()
	proxy := newCountingProxy(t, nil)
	dir := t.TempDir()

	sess := NewSession(Config{
		ServerURL:    proxy.srv.URL,
		DataDir:      dir,
		StartupDelay: 5 * time.Millisecond,
	})
	defer sess.Close()

	st := sess.DesktopSyncState()
	if st.SyncEnabled || st.Remembered || st.OfflineLocked || st.ConfigCorrupt || st.HasSavedCode {
		t.Fatalf("fresh DesktopSyncState = %+v, want all false", st)
	}
	if sess.Attached() {
		t.Fatal("fresh session must not report Attached")
	}

	// StartAutoSync must be a strict no-op without opt-in.
	sess.StartAutoSync(ctx)
	time.Sleep(40 * time.Millisecond)

	// Local milestones while sync is off must NOT queue outbox or dial.
	if err := sess.RecordImage(ctx, profile.ImageEvent{
		CollectionID: progress.GrandRivieraHotel,
		CharacterID:  "amy",
		Image:        2,
		EarnedAt:     time.Now().UTC(),
	}); err != nil {
		t.Fatalf("RecordImage while local: %v", err)
	}
	if err := sess.RecordRun(ctx, profile.RunEvent{
		RunID:        testRunID(t),
		CollectionID: progress.GrandRivieraHotel,
		CharacterID:  "amy",
		ScoreVersion: progress.RoyalScoreVersion,
		LostHands:    1,
		CompletedAt:  time.Now().UTC(),
	}); err != nil {
		t.Fatalf("RecordRun while local: %v", err)
	}
	if err := sess.SyncNow(ctx); !errors.Is(err, profile.ErrSyncDisabled) {
		t.Fatalf("SyncNow while disabled = %v, want ErrSyncDisabled", err)
	}
	if err := sess.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if proxy.Total() != 0 {
		t.Fatalf("expected 0 HTTP calls without opt-in, got %d (%v)", proxy.Total(), proxy.counts)
	}
	for _, fn := range []string{codeFilename, outboxFilename, syncPrefFilename} {
		if _, err := os.Stat(filepath.Join(dir, fn)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("file %s should not exist without opt-in (err=%v)", fn, err)
		}
	}
}

func TestUpgradePreservesExistingCodeAndOutboxWithZeroNetwork(t *testing.T) {
	ctx := context.Background()
	proxy := newCountingProxy(t, nil)
	dir := t.TempDir()

	_, code, _, err := profile.GenerateCode(nil)
	if err != nil {
		t.Fatal(err)
	}
	codeBytes := []byte(code + "\n")
	outboxBytes := []byte(`{"images":[{"collection_id":"grand-riviera-hotel","character_id":"amy","image":2,"earned_at_unix":1750000000}],"runs":[{"run_id":"` + testRunID(t) + `","collection_id":"grand-riviera-hotel","character_id":"amy","score_version":1,"lost_hands":2,"lost_stages":0,"completed_at_unix":1750000001}]}`)
	if err := os.WriteFile(filepath.Join(dir, codeFilename), codeBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, outboxFilename), outboxBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// Upgraded install has profile.code + profile.outbox.json, NO profile.sync.json.
	sess := NewSession(Config{
		ServerURL:    proxy.srv.URL,
		DataDir:      dir,
		StartupDelay: 5 * time.Millisecond,
	})
	st := sess.DesktopSyncState()
	if st.SyncEnabled || st.Remembered || !st.HasSavedCode || st.PendingOutboxImgs != 1 || st.PendingOutboxRuns != 1 {
		t.Fatalf("upgraded DesktopSyncState = %+v", st)
	}
	if sess.Attached() {
		t.Fatal("upgraded session must not attach without opt-in")
	}
	if sess.LocalSaveCode() != code {
		t.Fatalf("local code not preserved: got %q want %q", sess.LocalSaveCode(), code)
	}

	sess.StartAutoSync(ctx)
	time.Sleep(40 * time.Millisecond)
	_ = sess.RecordRun(ctx, profile.RunEvent{
		RunID:        testRunID(t),
		CollectionID: progress.GrandRivieraHotel,
		CharacterID:  "chloe",
		ScoreVersion: progress.RoyalScoreVersion,
		LostHands:    0,
		CompletedAt:  time.Now().UTC(),
	})
	_ = sess.Close()

	if proxy.Total() != 0 {
		t.Fatalf("upgraded client made %d HTTP calls without opt-in", proxy.Total())
	}
	gotCode, err := os.ReadFile(filepath.Join(dir, codeFilename))
	if err != nil || !bytes.Equal(gotCode, codeBytes) {
		t.Fatalf("profile.code modified during local upgrade run")
	}
	gotOutbox, err := os.ReadFile(filepath.Join(dir, outboxFilename))
	if err != nil || !bytes.Equal(gotOutbox, outboxBytes) {
		t.Fatalf("profile.outbox.json modified during local upgrade run: got=%s", string(gotOutbox))
	}
}

func TestCorruptSyncPrefAndMissingCodeFailClosed(t *testing.T) {
	ctx := context.Background()
	proxy := newCountingProxy(t, nil)

	cases := []struct {
		name    string
		content string
	}{
		{"malformed", `{not-json`},
		{"unknown-field", `{"version":1,"sync_enabled":true,"extra":1}`},
		{"missing-bool", `{"version":1}`},
		{"future-version", `{"version":99,"sync_enabled":true}`},
		{"trailing-json", `{"version":1,"sync_enabled":true}{}`},
		{"oversized", `{"version":1,"sync_enabled":true,"pad":"` + string(bytes.Repeat([]byte("a"), maxSyncPrefBytes+10)) + `"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			_, code, _, err := profile.GenerateCode(nil)
			if err != nil {
				t.Fatal(err)
			}
			_ = os.WriteFile(filepath.Join(dir, codeFilename), []byte(code+"\n"), 0o600)
			_ = os.WriteFile(filepath.Join(dir, syncPrefFilename), []byte(tc.content), 0o600)

			sess := NewSession(Config{ServerURL: proxy.srv.URL, DataDir: dir, StartupDelay: 5 * time.Millisecond})
			defer sess.Close()
			st := sess.DesktopSyncState()
			if st.SyncEnabled || st.Remembered || !st.ConfigCorrupt {
				t.Fatalf("corrupt case %s: state=%+v, want SyncEnabled=false ConfigCorrupt=true", tc.name, st)
			}
			sess.StartAutoSync(ctx)
			time.Sleep(30 * time.Millisecond)
		})
	}

	// Valid sync_enabled=true WITHOUT profile.code must NEVER auto-create a profile.
	noCodeDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(noCodeDir, syncPrefFilename), []byte(`{"version":1,"sync_enabled":true}`), 0o600)
	noCodeSess := NewSession(Config{ServerURL: proxy.srv.URL, DataDir: noCodeDir, StartupDelay: 5 * time.Millisecond})
	defer noCodeSess.Close()
	if noCodeSess.DesktopSyncState().SyncEnabled {
		t.Fatal("remembered sync without local code must fail closed to disabled")
	}
	noCodeSess.StartAutoSync(ctx)
	time.Sleep(30 * time.Millisecond)

	if proxy.Total() != 0 {
		t.Fatalf("expected 0 HTTP calls across corrupt/missing-code cases, got %d", proxy.Total())
	}
}

func TestDesktopOptInCreateResumeLinkOutboxChoiceAndRestart(t *testing.T) {
	ctx := context.Background()
	st, api := startTestProfileAPI(t)
	_ = st

	// 1. Seed a legacy outbox on PC #1 before opt-in.
	pc1Dir := t.TempDir()
	legacyRunID := testRunID(t)
	legacyOutbox := outboxData{
		Images: []outboxImage{{CollectionID: progress.GrandRivieraHotel, CharacterID: "amy", Image: 2, EarnedAtUnix: 1750000000}},
		Runs: []outboxRun{{
			RunID:           legacyRunID,
			CollectionID:    progress.GrandRivieraHotel,
			CharacterID:     "amy",
			ScoreVersion:    progress.RoyalScoreVersion,
			LostHands:       2, // 9,500
			CompletedAtUnix: 1750000001,
		}},
	}
	rawOB, _ := json.Marshal(legacyOutbox)
	if err := os.WriteFile(filepath.Join(pc1Dir, outboxFilename), rawOB, 0o600); err != nil {
		t.Fatal(err)
	}

	// Explicit opt-in: Create new profile, remember=true, includeOutbox=false (skip old queue!).
	desk1 := NewSession(Config{ServerURL: api.BaseURL(), DataDir: pc1Dir, StartupDelay: 5 * time.Millisecond})
	res, err := desk1.CreateDesktop(ctx, "DESK_64", true, false)
	if err != nil {
		t.Fatalf("CreateDesktop: %v", err)
	}
	code := res.SaveCode
	if code == "" || !desk1.Attached() || !desk1.DesktopSyncState().SyncEnabled || !desk1.DesktopSyncState().Remembered {
		t.Fatalf("CreateDesktop state invalid: code=%q state=%+v", code, desk1.DesktopSyncState())
	}
	if res.Snapshot.Public {
		t.Fatal("newly created profile must start Private")
	}
	// Because includeOutbox was false, legacy run MUST NOT have been uploaded!
	if _, ok := res.Snapshot.Data.Best(progress.GrandRivieraHotel, "amy"); ok {
		t.Fatal("skipped legacy outbox was unexpectedly uploaded during CreateDesktop")
	}
	// Check 0600 permissions on both profile.code and profile.sync.json.
	for _, fn := range []string{codeFilename, syncPrefFilename} {
		info, err := os.Stat(filepath.Join(pc1Dir, fn))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s permissions = %v err=%v, want 0600", fn, info, err)
		}
	}
	// Subsequent SyncNow must STILL not upload deferred legacy outbox.
	if err := desk1.SyncNow(ctx); err != nil {
		t.Fatalf("SyncNow after skip: %v", err)
	}
	if _, ok := desk1.Snapshot().Data.Best(progress.GrandRivieraHotel, "amy"); ok {
		t.Fatal("deferred legacy outbox leaked on subsequent SyncNow")
	}
	// Verify deferred outbox stayed preserved on disk.
	diskOBRaw, err := os.ReadFile(filepath.Join(pc1Dir, outboxFilename))
	if err != nil {
		t.Fatalf("deferred outbox file lost: %v", err)
	}
	var diskOB outboxData
	if err := json.Unmarshal(diskOBRaw, &diskOB); err != nil || len(diskOB.DeferredRuns) != 1 || diskOB.DeferredRuns[0].RunID != legacyRunID {
		t.Fatalf("deferred outbox not preserved cleanly: %+v err=%v", diskOB, err)
	}

	// Opt into Public visibility explicitly.
	if _, err := desk1.SetVisibility(ctx, true); err != nil {
		t.Fatalf("SetVisibility: %v", err)
	}

	// 2. Record a new post-opt-in run while API is temporarily offline -> queues & flushes on relaunch after StartAutoSync.
	_ = api.Shutdown(ctx)
	postOptInRun := testRunID(t)
	if err := desk1.RecordRun(ctx, profile.RunEvent{
		RunID:        postOptInRun,
		CollectionID: progress.GrandRivieraHotel,
		CharacterID:  "chloe",
		ScoreVersion: progress.RoyalScoreVersion,
		LostHands:    1, // 9,750
		CompletedAt:  time.Now().UTC(),
	}); err != nil {
		t.Fatalf("offline RecordRun while sync enabled: %v", err)
	}
	_ = desk1.Close()

	// Bring server back online; relaunch with remembered sync.
	api2, err := profileapi.Start(st, profileapi.Options{Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer api2.Shutdown(ctx)

	var syncedCh = make(chan profile.Snapshot, 1)
	desk1Rel := NewSession(Config{
		ServerURL:    api2.BaseURL(),
		DataDir:      pc1Dir,
		StartupDelay: 5 * time.Millisecond,
		OnSync: func(_ uint64, snap profile.Snapshot) {
			select {
			case syncedCh <- snap:
			default:
			}
		},
	})
	defer desk1Rel.Close()
	if !desk1Rel.DesktopSyncState().SyncEnabled || !desk1Rel.DesktopSyncState().Remembered {
		t.Fatalf("relaunch did not arm remembered sync: %+v", desk1Rel.DesktopSyncState())
	}
	// Simulate clearing startup gate -> StartAutoSync runs.
	desk1Rel.StartAutoSync(ctx)
	select {
	case snap := <-syncedCh:
		if best, ok := snap.Data.Best(progress.GrandRivieraHotel, "chloe"); !ok || best != 9750 {
			t.Fatalf("post-opt-in queued run not flushed: (%d, %v)", best, ok)
		}
		if _, ok := snap.Data.Best(progress.GrandRivieraHotel, "amy"); ok {
			t.Fatal("deferred legacy run leaked on remembered restart")
		}
		if !snap.Public {
			t.Fatal("existing Public visibility was altered on restart")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for remembered StartAutoSync")
	}

	// 3. Turn off sync, relaunch -> stays local; then ResumeDesktop(remember=false, includeOutbox=false) preserves Public visibility.
	if err := desk1Rel.DisableSync(); err != nil {
		t.Fatalf("DisableSync: %v", err)
	}
	_ = desk1Rel.Close()

	desk1Paused := NewSession(Config{ServerURL: api2.BaseURL(), DataDir: pc1Dir, StartupDelay: 5 * time.Millisecond})
	defer desk1Paused.Close()
	if desk1Paused.DesktopSyncState().SyncEnabled || desk1Paused.DesktopSyncState().Remembered {
		t.Fatalf("relaunch after DisableSync must stay local: %+v", desk1Paused.DesktopSyncState())
	}
	resumedSnap, err := desk1Paused.ResumeDesktop(ctx, false, false)
	if err != nil {
		t.Fatalf("ResumeDesktop: %v", err)
	}
	if !resumedSnap.Public || resumedSnap.Nickname != "DESK_64" {
		t.Fatalf("ResumeDesktop altered existing profile metadata: %+v", resumedSnap)
	}

	// 4. PC #2 verifies existing code WITHOUT mutating local files, then links with an old outbox uploaded explicitly.
	pc2Dir := t.TempDir()
	pc2RunID := testRunID(t)
	pc2OB, _ := json.Marshal(outboxData{
		Runs: []outboxRun{{
			RunID:           pc2RunID,
			CollectionID:    progress.GrandRivieraHotel,
			CharacterID:     "ruby",
			ScoreVersion:    progress.RoyalScoreVersion,
			LostHands:       0, // 10,000
			CompletedAtUnix: 1750000010,
		}},
	})
	_ = os.WriteFile(filepath.Join(pc2Dir, outboxFilename), pc2OB, 0o600)

	desk2 := NewSession(Config{ServerURL: api2.BaseURL(), DataDir: pc2Dir})
	defer desk2.Close()
	verified, err := desk2.VerifyExistingCode(ctx, code)
	if err != nil {
		t.Fatalf("VerifyExistingCode: %v", err)
	}
	if verified.Nickname != "DESK_64" {
		t.Fatalf("verified nickname = %q, want DESK_64", verified.Nickname)
	}
	if desk2.DesktopSyncState().SyncEnabled || desk2.LocalSaveCode() != "" {
		t.Fatalf("VerifyExistingCode mutated local state: state=%+v code=%q", desk2.DesktopSyncState(), desk2.LocalSaveCode())
	}
	linked, err := desk2.LinkExistingDesktop(ctx, code, false, true)
	if err != nil {
		t.Fatalf("LinkExistingDesktop(includeOutbox=true): %v", err)
	}
	if best, ok := linked.Data.Best(progress.GrandRivieraHotel, "ruby"); !ok || best != 10000 {
		t.Fatalf("explicitly approved outbox not uploaded on LinkExistingDesktop: (%d, %v)", best, ok)
	}
	if !linked.Public {
		t.Fatal("LinkExistingDesktop altered existing Public visibility")
	}
}

type delayedRoundTripper struct {
	started chan struct{}
	release chan struct{}
	body    string
}

func (d *delayedRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	select {
	case d.started <- struct{}{}:
	default:
	}
	// Deliberately ignore req.Context().Done() to simulate a late HTTP response
	// completing right as DisableSync() runs.
	<-d.release
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(d.body)),
		Request:    req,
	}, nil
}

func TestDisableSyncStopsTimersDropsLateResponseAndPreventsExitCalls(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	_, code, _, err := profile.GenerateCode(nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, codeFilename), []byte(code+"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, syncPrefFilename), []byte(`{"version":1,"sync_enabled":true}`), 0o600)

	staleData := progress.NewData()
	staleData.Earn(progress.GrandRivieraHotel, "amy", 5)
	staleData.RecordBest(progress.GrandRivieraHotel, "amy", 10000)
	respPayload, _ := json.Marshal(map[string]any{
		"snapshot": profile.Snapshot{
			Attached: true,
			Nickname: "STALE",
			Data:     staleData,
		},
	})

	rt := &delayedRoundTripper{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
		body:    string(respPayload),
	}
	var onSyncCalls atomic.Int32
	sess := NewSession(Config{
		ServerURL:    "http://127.0.0.1:1",
		DataDir:      dir,
		HTTPClient:   &http.Client{Transport: rt, Timeout: 5 * time.Second},
		StartupDelay: 5 * time.Millisecond,
		OnSync: func(_ uint64, _ profile.Snapshot) {
			onSyncCalls.Add(1)
		},
	})

	sess.StartAutoSync(ctx)
	select {
	case <-rt.started:
	case <-time.After(2 * time.Second):
		t.Fatal("background sync never started")
	}

	// Disable sync while HTTP request is in flight!
	if err := sess.DisableSync(); err != nil {
		t.Fatalf("DisableSync: %v", err)
	}
	// Release the late response after DisableSync().
	close(rt.release)

	// Wait cleanly via Close() to ensure background goroutine exited.
	if err := sess.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if onSyncCalls.Load() != 0 {
		t.Fatalf("late sync response invoked OnSync %d times after DisableSync", onSyncCalls.Load())
	}
	if _, ok := sess.Snapshot().Data.Best(progress.GrandRivieraHotel, "amy"); ok {
		t.Fatal("late sync response overwrote local snapshot after DisableSync")
	}
	// Local Save Code must still exist (Disable != Delete).
	if _, err := os.Stat(filepath.Join(dir, codeFilename)); err != nil {
		t.Fatalf("DisableSync deleted profile.code: %v", err)
	}
	// Persisted sync pref must now be false.
	enabled, _, corrupt := loadSyncPref(filepath.Join(dir, syncPrefFilename))
	if enabled || corrupt {
		t.Fatalf("after DisableSync: enabled=%v corrupt=%v, want false, false", enabled, corrupt)
	}
}

func TestOptInServerErrorAndOfflineLock(t *testing.T) {
	ctx := context.Background()
	errProxy := newCountingProxy(t, nil) // returns 503
	dir := t.TempDir()

	// 1. Server 503 during opt-in leaves session strictly local.
	sess := NewSession(Config{ServerURL: errProxy.srv.URL, DataDir: dir})
	defer sess.Close()
	if _, err := sess.CreateDesktop(ctx, "ERRTEST", true, false); !errors.Is(err, profile.ErrStorageUnavailable) {
		t.Fatalf("CreateDesktop on 503 = %v, want ErrStorageUnavailable", err)
	}
	if sess.DesktopSyncState().SyncEnabled || sess.LocalSaveCode() != "" {
		t.Fatalf("failed CreateDesktop mutated state: %+v", sess.DesktopSyncState())
	}
	if _, err := os.Stat(filepath.Join(dir, syncPrefFilename)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed CreateDesktop wrote sync pref: %v", err)
	}

	// 2. OfflineLocked overrides even an existing remembered opt-in + code + outbox.
	offProxy := newCountingProxy(t, nil)
	offDir := t.TempDir()
	_, code, _, _ := profile.GenerateCode(nil)
	_ = os.WriteFile(filepath.Join(offDir, codeFilename), []byte(code+"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(offDir, syncPrefFilename), []byte(`{"version":1,"sync_enabled":true}`), 0o600)

	offSess := NewSession(Config{
		ServerURL:     offProxy.srv.URL,
		DataDir:       offDir,
		OfflineLocked: true,
		StartupDelay:  5 * time.Millisecond,
	})
	defer offSess.Close()
	if offSess.DesktopSyncState().SyncEnabled || !offSess.DesktopSyncState().OfflineLocked {
		t.Fatalf("OfflineLocked state = %+v", offSess.DesktopSyncState())
	}
	offSess.StartAutoSync(ctx)
	time.Sleep(30 * time.Millisecond)
	if err := offSess.SyncNow(ctx); !errors.Is(err, profile.ErrOfflineMode) {
		t.Fatalf("OfflineLocked SyncNow = %v, want ErrOfflineMode", err)
	}
	if _, err := offSess.CreateDesktop(ctx, "X", true, false); !errors.Is(err, profile.ErrOfflineMode) {
		t.Fatalf("OfflineLocked CreateDesktop = %v, want ErrOfflineMode", err)
	}
	if _, err := offSess.ResumeDesktop(ctx, true, false); !errors.Is(err, profile.ErrOfflineMode) {
		t.Fatalf("OfflineLocked ResumeDesktop = %v, want ErrOfflineMode", err)
	}
	if _, err := offSess.VerifyExistingCode(ctx, code); !errors.Is(err, profile.ErrOfflineMode) {
		t.Fatalf("OfflineLocked VerifyExistingCode = %v, want ErrOfflineMode", err)
	}
	if _, err := offSess.LinkExistingDesktop(ctx, code, true, false); !errors.Is(err, profile.ErrOfflineMode) {
		t.Fatalf("OfflineLocked LinkExistingDesktop = %v, want ErrOfflineMode", err)
	}
	if _, err := offSess.Rename(ctx, "X"); !errors.Is(err, profile.ErrOfflineMode) {
		t.Fatalf("OfflineLocked Rename = %v, want ErrOfflineMode", err)
	}
	if _, err := offSess.SetVisibility(ctx, true); !errors.Is(err, profile.ErrOfflineMode) {
		t.Fatalf("OfflineLocked SetVisibility = %v, want ErrOfflineMode", err)
	}
	if _, err := offSess.BeginRotateCode(ctx); !errors.Is(err, profile.ErrOfflineMode) {
		t.Fatalf("OfflineLocked BeginRotateCode = %v, want ErrOfflineMode", err)
	}
	if err := offSess.Delete(ctx, code); !errors.Is(err, profile.ErrOfflineMode) {
		t.Fatalf("OfflineLocked Delete = %v, want ErrOfflineMode", err)
	}
	_ = offSess.Close()

	if offProxy.Total() != 0 {
		t.Fatalf("OfflineLocked session made %d HTTP calls, want 0", offProxy.Total())
	}
}

func TestStrictSyncPrefDuplicateCaseTypeAndOrder(t *testing.T) {
	ctx := context.Background()
	_, validCode, _, err := profile.GenerateCode(nil)
	if err != nil {
		t.Fatal(err)
	}
	validDigest := codeDigestHex(validCode)
	_, otherCode, _, err := profile.GenerateCode(nil)
	if err != nil {
		t.Fatal(err)
	}
	otherDigest := codeDigestHex(otherCode)

	// Valid files in any field order MUST be accepted.
	validCases := []struct {
		name        string
		content     string
		wantEnabled bool
	}{
		{"version-first-true", `{"version":1,"sync_enabled":true}`, true},
		{"sync-first-true", `{"sync_enabled":true,"version":1}`, true},
		{"version-first-false", `{"version":1,"sync_enabled":false}`, false},
		{"sync-first-false", `{"sync_enabled":false,"version":1}`, false},
		{"with-matching-digest", `{"code_digest":"` + validDigest + `","sync_enabled":true,"version":1}`, true},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), syncPrefFilename)
			if err := os.WriteFile(p, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			gotEnabled, _, corrupt := loadSyncPref(p)
			if corrupt || gotEnabled != tc.wantEnabled {
				t.Fatalf("loadSyncPref(%s) = (enabled=%v, corrupt=%v), want (%v, false)", tc.name, gotEnabled, corrupt, tc.wantEnabled)
			}
		})
	}

	// Ambiguous, duplicate-key, wrong-case, wrong-type, or mismatched-digest files
	// MUST fail closed to Local mode with warning and 0 HTTP calls.
	proxy := newCountingProxy(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"snapshot":{}}`))
	}))

	invalidCases := []struct {
		name    string
		content string
	}{
		{"dup-sync-false-true", `{"version":1,"sync_enabled":false,"sync_enabled":true}`},
		{"dup-sync-true-false", `{"version":1,"sync_enabled":true,"sync_enabled":false}`},
		{"dup-sync-true-true", `{"version":1,"sync_enabled":true,"sync_enabled":true}`},
		{"dup-version", `{"version":1,"version":1,"sync_enabled":true}`},
		{"dup-digest", `{"version":1,"sync_enabled":true,"code_digest":"` + validDigest + `","code_digest":"` + validDigest + `"}`},
		{"wrong-case-version", `{"Version":1,"sync_enabled":true}`},
		{"wrong-case-sync", `{"version":1,"Sync_Enabled":true}`},
		{"upper-case-sync", `{"version":1,"SYNC_ENABLED":true}`},
		{"float-version", `{"version":1.0,"sync_enabled":true}`},
		{"string-version", `{"version":"1","sync_enabled":true}`},
		{"string-sync", `{"version":1,"sync_enabled":"true"}`},
		{"int-sync", `{"version":1,"sync_enabled":1}`},
		{"null-sync", `{"version":1,"sync_enabled":null}`},
		{"bad-digest-hex", `{"version":1,"sync_enabled":true,"code_digest":"not-a-hex-digest"}`},
		{"array-root", `[1,true]`},
		{"null-root", `null`},
		{"missing-version", `{"sync_enabled":true}`},
		{"missing-sync", `{"version":1}`},
		{"mismatched-digest", `{"version":1,"sync_enabled":true,"code_digest":"` + otherDigest + `"}`},
	}

	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, codeFilename), []byte(validCode+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, syncPrefFilename), []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			s := NewSession(Config{ServerURL: proxy.srv.URL, DataDir: dir, StartupDelay: time.Millisecond})
			st := s.DesktopSyncState()
			if st.SyncEnabled || st.Remembered || !st.ConfigCorrupt {
				t.Fatalf("%s: DesktopSyncState = %+v, want SyncEnabled=false Remembered=false ConfigCorrupt=true", tc.name, st)
			}
			s.StartAutoSync(ctx)
			s.bgWG.Wait()
			_ = s.Close()
		})
	}
	if proxy.Total() != 0 {
		t.Fatalf("ambiguous/invalid consent files triggered %d HTTP calls, want 0", proxy.Total())
	}
}

func TestDeclinedQueueWriteFailureAndSeparateNewProgress(t *testing.T) {
	ctx := context.Background()

	// 1. Declined outbox rename failure on ResumeDesktop, CreateDesktop, and LinkExistingDesktop
	// MUST return ErrLocalStorage, keep previous state, and NEVER upload on restart.
	for _, op := range []string{"resume", "create", "link"} {
		t.Run("outbox-fail/"+op, func(t *testing.T) {
			dir := t.TempDir()
			_, oldCode, _, err := profile.GenerateCode(nil)
			if err != nil {
				t.Fatal(err)
			}
			_, otherCode, _, err := profile.GenerateCode(nil)
			if err != nil {
				t.Fatal(err)
			}
			outboxBytes := []byte(`{"images":[{"collection_id":"grand-riviera-hotel","character_id":"amy","image":2,"earned_at_unix":1750000000}]}`)
			if err := os.WriteFile(filepath.Join(dir, codeFilename), []byte(oldCode+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, outboxFilename), outboxBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			srv := newCountingProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/profile/create" {
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"save_code":"` + otherCode + `","snapshot":{}}`))
					return
				}
				_, _ = w.Write([]byte(`{"snapshot":{}}`))
			}))
			cfg := Config{DataDir: dir, ServerURL: srv.srv.URL, StartupDelay: time.Millisecond}
			s := NewSession(cfg)
			s.outboxPath = t.TempDir() // force outbox persistence error while keeping original file untouched

			switch op {
			case "resume":
				_, err = s.ResumeDesktop(ctx, true, false)
			case "create":
				_, err = s.CreateDesktop(ctx, "NEW1", true, false)
			case "link":
				_, err = s.LinkExistingDesktop(ctx, otherCode, true, false)
			}
			if !errors.Is(err, profile.ErrLocalStorage) {
				t.Fatalf("%s with outbox write failure: err=%v, want ErrLocalStorage", op, err)
			}
			if s.DesktopSyncState().SyncEnabled || s.LocalSaveCode() != oldCode {
				t.Fatalf("%s mutated in-memory state after failure: state=%+v codeMatch=%v", op, s.DesktopSyncState(), s.LocalSaveCode() == oldCode)
			}
			_ = s.Close()

			// Restart with original files: zero POST /api/profile/sync and original code intact!
			beforeRestart := srv.Total()
			next := NewSession(cfg)
			next.StartAutoSync(ctx)
			next.bgWG.Wait()
			if srv.Total() != beforeRestart || srv.Count("POST /api/profile/sync") != 0 {
				t.Fatalf("%s restart unexpectedly synced declined queue: total=%d->%d syncPosts=%d", op, beforeRestart, srv.Total(), srv.Count("POST /api/profile/sync"))
			}
			if next.LocalSaveCode() != oldCode {
				t.Fatalf("%s restart lost original local Save Code", op)
			}
			_ = next.Close()
		})
	}

	// 2. Profile switch from an old Remember=On profile with an old queue:
	// decline old queue, record a NEW approved run under the new profile while offline,
	// restart -> ONLY the new approved run uploads to the new profile, NEVER the old declined queue!
	st, api := startTestProfileAPI(t)
	dir := t.TempDir()

	oldSess := NewSession(Config{ServerURL: api.BaseURL(), DataDir: dir, StartupDelay: time.Millisecond})
	oldCreated, err := oldSess.CreateDesktop(ctx, "OLD1", true, false)
	if err != nil {
		t.Fatalf("create old: %v", err)
	}
	// Create a second profile on server to switch to.
	otherDir := t.TempDir()
	otherSess := NewSession(Config{ServerURL: api.BaseURL(), DataDir: otherDir})
	otherCreated, err := otherSess.CreateDesktop(ctx, "NEW2", false, false)
	if err != nil {
		t.Fatalf("create other: %v", err)
	}
	_ = otherSess.Close()

	// Queue an unsynced image under OLD1 while server is down.
	_ = api.Shutdown(ctx)
	if err := oldSess.RecordImage(ctx, profile.ImageEvent{
		CollectionID: progress.GrandRivieraHotel,
		CharacterID:  "amy",
		Image:        2,
		EarnedAt:     time.Now().UTC(),
	}); err != nil {
		t.Fatalf("old RecordImage: %v", err)
	}
	_ = oldSess.Close()

	// Bring server back; switch from OLD1 (Remember=On) to NEW2 with Remember=On, includeOutbox=false.
	api2, err := profileapi.Start(st, profileapi.Options{Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	switched := NewSession(Config{ServerURL: api2.BaseURL(), DataDir: dir, StartupDelay: time.Millisecond})
	if switched.LocalSaveCode() != oldCreated.SaveCode || !switched.DesktopSyncState().Remembered {
		t.Fatalf("pre-switch state unexpected: %+v", switched.DesktopSyncState())
	}
	if _, err := switched.LinkExistingDesktop(ctx, otherCreated.SaveCode, true, false); err != nil {
		t.Fatalf("LinkExistingDesktop(remember=true, includeOutbox=false): %v", err)
	}

	// Now go offline again and earn a NEW approved run under NEW2.
	_ = api2.Shutdown(ctx)
	newRunID := testRunID(t)
	if err := switched.RecordRun(ctx, profile.RunEvent{
		RunID:        newRunID,
		CollectionID: progress.GrandRivieraHotel,
		CharacterID:  "chloe",
		ScoreVersion: progress.RoyalScoreVersion,
		LostHands:    1, // 9,750
		CompletedAt:  time.Now().UTC(),
	}); err != nil {
		t.Fatalf("new RecordRun: %v", err)
	}
	_ = switched.Close()

	// Restart with server online -> StartAutoSync must flush ONLY the new approved chloe run,
	// and NEVER upload OLD1's declined amy image 2!
	api3, err := profileapi.Start(st, profileapi.Options{Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer api3.Shutdown(ctx)

	syncedCh := make(chan profile.Snapshot, 1)
	restarted := NewSession(Config{
		ServerURL:    api3.BaseURL(),
		DataDir:      dir,
		StartupDelay: time.Millisecond,
		OnSync: func(_ uint64, snap profile.Snapshot) {
			select {
			case syncedCh <- snap:
			default:
			}
		},
	})
	defer restarted.Close()
	restarted.StartAutoSync(ctx)
	restarted.bgWG.Wait()

	select {
	case snap := <-syncedCh:
		if best, ok := snap.Data.Best(progress.GrandRivieraHotel, "chloe"); !ok || best != 9750 {
			t.Fatalf("new approved run not synced separately on restart: (%d, %v)", best, ok)
		}
		if amy := snap.Data.Character(progress.GrandRivieraHotel, "amy"); len(amy.EarnedImages) != 0 {
			t.Fatalf("OLD1 declined image leaked into NEW2 profile on restart: %+v", amy)
		}
	default:
		t.Fatal("expected deterministic OnSync callback after bgWG.Wait()")
	}
}

func TestProfileSwitchAndCreatePartialWriteRollbackAndCrashSafety(t *testing.T) {
	ctx := context.Background()

	// Test injected write failure at EVERY step ("outbox", "sync_pref", "code") for
	// BOTH LinkExistingDesktop AND CreateDesktop, starting from an existing Remember=On
	// profile with a pending outbox.
	for _, op := range []string{"link", "create"} {
		for _, failStep := range []string{"outbox", "sync_pref", "code"} {
			t.Run(op+"/fail-"+failStep, func(t *testing.T) {
				dir := t.TempDir()
				_, oldCode, _, err := profile.GenerateCode(nil)
				if err != nil {
					t.Fatal(err)
				}
				_, newCode, _, err := profile.GenerateCode(nil)
				if err != nil {
					t.Fatal(err)
				}
				oldDigest := codeDigestHex(oldCode)
				origCodeBytes := []byte(oldCode + "\n")
				origSyncBytes := []byte(`{"version":1,"sync_enabled":true,"code_digest":"` + oldDigest + `"}` + "\n")
				origOutboxBytes := []byte(`{"code_digest":"` + oldDigest + `","images":[{"collection_id":"grand-riviera-hotel","character_id":"amy","image":2,"earned_at_unix":1750000000}]}`)
				if err := os.WriteFile(filepath.Join(dir, codeFilename), origCodeBytes, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, syncPrefFilename), origSyncBytes, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, outboxFilename), origOutboxBytes, 0o600); err != nil {
					t.Fatal(err)
				}

				srv := newCountingProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/api/profile/create" {
						w.WriteHeader(http.StatusCreated)
						_, _ = w.Write([]byte(`{"save_code":"` + newCode + `","snapshot":{"nickname":"NEW"}}`))
						return
					}
					_, _ = w.Write([]byte(`{"snapshot":{"nickname":"NEW"}}`))
				}))

				cfg := Config{DataDir: dir, ServerURL: srv.srv.URL, StartupDelay: time.Millisecond}
				s := NewSession(cfg)
				s.testWriteHook = func(step, _ string) error {
					if step == failStep {
						return profile.ErrLocalStorage
					}
					return nil
				}

				switch op {
				case "link":
					_, err = s.LinkExistingDesktop(ctx, newCode, false, false)
				case "create":
					_, err = s.CreateDesktop(ctx, "NEW", false, false)
				}
				if !errors.Is(err, profile.ErrLocalStorage) {
					t.Fatalf("%s fail-%s: err=%v, want ErrLocalStorage", op, failStep, err)
				}
				// In-memory state must still hold oldCode & original Remember=On + outbox!
				stMem := s.DesktopSyncState()
				if s.LocalSaveCode() != oldCode || !stMem.SyncEnabled || !stMem.Remembered || stMem.PendingOutboxImgs != 1 {
					t.Fatalf("%s fail-%s corrupted in-memory state: codeMatch=%v state=%+v", op, failStep, s.LocalSaveCode() == oldCode, stMem)
				}
				_ = s.Close()

				// On-disk files must match original bytes exactly (full rollback).
				if got, err := os.ReadFile(filepath.Join(dir, codeFilename)); err != nil || !bytes.Equal(got, origCodeBytes) {
					t.Fatalf("%s fail-%s altered profile.code on disk", op, failStep)
				}
				if got, err := os.ReadFile(filepath.Join(dir, syncPrefFilename)); err != nil || !bytes.Equal(got, origSyncBytes) {
					t.Fatalf("%s fail-%s did not roll back profile.sync.json", op, failStep)
				}
				if got, err := os.ReadFile(filepath.Join(dir, outboxFilename)); err != nil || !bytes.Equal(got, origOutboxBytes) {
					t.Fatalf("%s fail-%s did not roll back profile.outbox.json", op, failStep)
				}

				// Restart must load original oldCode cleanly.
				reloaded := NewSession(cfg)
				defer reloaded.Close()
				if reloaded.LocalSaveCode() != oldCode || !reloaded.DesktopSyncState().Remembered {
					t.Fatalf("%s fail-%s restart state broken: codeMatch=%v state=%+v", op, failStep, reloaded.LocalSaveCode() == oldCode, reloaded.DesktopSyncState())
				}
			})
		}
	}

	// Simulate an unrolled-back crash: legacy unbound outbox (no code_digest) sits alongside
	// sync_enabled=true. On restart, StartAutoSync MUST NEVER send POST /api/profile/sync!
	t.Run("crash-legacy-unbound-outbox-never-autosynced", func(t *testing.T) {
		dir := t.TempDir()
		_, code, _, err := profile.GenerateCode(nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, codeFilename), []byte(code+"\n"), 0o600)
		_ = os.WriteFile(filepath.Join(dir, syncPrefFilename), []byte(`{"version":1,"sync_enabled":true}`+"\n"), 0o600)
		_ = os.WriteFile(filepath.Join(dir, outboxFilename), []byte(`{"images":[{"collection_id":"grand-riviera-hotel","character_id":"amy","image":2,"earned_at_unix":1750000000}]}`), 0o600)

		srv := newCountingProxy(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"snapshot":{}}`))
		}))
		s := NewSession(Config{DataDir: dir, ServerURL: srv.srv.URL, StartupDelay: time.Millisecond})
		s.StartAutoSync(ctx)
		s.bgWG.Wait()
		_ = s.Close()
		if srv.Count("POST /api/profile/sync") != 0 {
			t.Fatalf("unbound legacy outbox was auto-posted on restart: count=%d", srv.Count("POST /api/profile/sync"))
		}
	})

	// Code rotation while Remember=On updates sync_pref code_digest so restart stays consistent.
	t.Run("rotate-preserves-remembered-binding", func(t *testing.T) {
		_, api := startTestProfileAPI(t)
		dir := t.TempDir()
		s := NewSession(Config{DataDir: dir, ServerURL: api.BaseURL(), StartupDelay: time.Millisecond})
		created, err := s.CreateDesktop(ctx, "ROT1", true, false)
		if err != nil {
			t.Fatal(err)
		}
		rot, err := s.BeginRotateCode(ctx)
		if err != nil {
			t.Fatalf("BeginRotateCode: %v", err)
		}
		if rot.NewSaveCode == "" || rot.NewSaveCode == created.SaveCode {
			t.Fatal("rotated code did not change")
		}
		_ = s.Close()

		reloaded := NewSession(Config{DataDir: dir, ServerURL: api.BaseURL(), StartupDelay: time.Millisecond})
		defer reloaded.Close()
		st := reloaded.DesktopSyncState()
		if !st.SyncEnabled || !st.Remembered || st.ConfigCorrupt || reloaded.LocalSaveCode() != rot.NewSaveCode {
			t.Fatalf("relaunch after rotate failed binding: state=%+v codeMatch=%v", st, reloaded.LocalSaveCode() == rot.NewSaveCode)
		}
	})

	// Explicit rename and remove error handling on local persistence helpers (zero leftover temp files).
	t.Run("rename-and-remove-errors-handled", func(t *testing.T) {
		parent := t.TempDir()
		dirTarget := filepath.Join(parent, "blocked")
		if err := os.Mkdir(dirTarget, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirTarget, "keep"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := writeAtomic0600(dirTarget, []byte("hello")); !errors.Is(err, profile.ErrLocalStorage) {
			t.Fatalf("writeAtomic0600 onto directory = %v, want ErrLocalStorage", err)
		}
		// Verify temp file was cleaned up on rename failure.
		entries, err := os.ReadDir(parent)
		if err != nil || len(entries) != 1 || entries[0].Name() != "blocked" {
			t.Fatalf("leftover temp files after failed rename: %v (err=%v)", entries, err)
		}
		if err := writeOutboxFile(dirTarget, outboxData{}); !errors.Is(err, profile.ErrLocalStorage) {
			t.Fatalf("writeOutboxFile remove non-empty directory = %v, want ErrLocalStorage", err)
		}
	})
}

func newCountingAPIProxy(t *testing.T, targetBaseURL string) *countingProxy {
	t.Helper()
	u, err := url.Parse(targetBaseURL)
	if err != nil {
		t.Fatal(err)
	}
	rp := httputil.NewSingleHostReverseProxy(u)
	return newCountingProxy(t, rp)
}

func TestRotatePreflightCorruptOutboxZeroServerCalls(t *testing.T) {
	ctx := context.Background()
	_, api := startTestProfileAPI(t)
	proxy := newCountingAPIProxy(t, api.BaseURL())
	dir := t.TempDir()

	s := NewSession(Config{DataDir: dir, ServerURL: proxy.srv.URL, StartupDelay: time.Millisecond})
	created, err := s.CreateDesktop(ctx, "PRE1", true, false)
	if err != nil {
		t.Fatal("failed to create test profile")
	}
	_ = s.Close()

	// Write corrupt profile.outbox.json before relaunch (no write hook injected).
	corruptBytes := []byte("{")
	if err := os.WriteFile(filepath.Join(dir, outboxFilename), corruptBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	s2 := NewSession(Config{DataDir: dir, ServerURL: proxy.srv.URL, StartupDelay: time.Millisecond})
	defer s2.Close()
	if _, err := s2.VerifyExistingCode(ctx, created.SaveCode); err != nil {
		t.Fatal("original code should verify before rotation attempt")
	}
	beforeRotates := proxy.Count("POST /api/profile/rotate")

	res, err := s2.BeginRotateCode(ctx)
	if !errors.Is(err, profile.ErrLocalStorage) {
		t.Fatalf("BeginRotateCode with corrupt outbox: err=%v, want ErrLocalStorage", err)
	}
	if res.NewSaveCode != "" || res.Token != "" {
		t.Fatal("pre-flight failure must not return a rotated code")
	}
	if got := proxy.Count("POST /api/profile/rotate"); got != beforeRotates {
		t.Fatalf("pre-flight corrupt outbox sent %d rotate requests, want 0", got-beforeRotates)
	}
	if s2.DesktopSyncState().RotateSavePending {
		t.Fatal("pre-flight failure must not arm RotateSavePending")
	}
	// Existing files untouched and old Save Code remains valid on server.
	if got, rerr := os.ReadFile(filepath.Join(dir, outboxFilename)); rerr != nil || !bytes.Equal(got, corruptBytes) {
		t.Fatal("corrupt outbox file was unexpectedly modified")
	}
	if s2.LocalSaveCode() != created.SaveCode {
		t.Fatal("local Save Code in memory changed after pre-flight refusal")
	}
	if _, err := s2.VerifyExistingCode(ctx, created.SaveCode); err != nil {
		t.Fatal("original Save Code was unexpectedly invalidated on server")
	}
}

func TestRotateRecoveryRetryRestartManualBackupAndQueuePreservation(t *testing.T) {
	ctx := context.Background()

	// 1. Post-response failures at every local persistence step for BOTH Remember=On and Remember=Off,
	// with both an active owned queue AND a deferred legacy queue present.
	for _, remember := range []bool{true, false} {
		for _, failStep := range []string{"outbox", "sync_pref", "code"} {
			name := fmt.Sprintf("remember=%t/fail-%s", remember, failStep)
			t.Run(name, func(t *testing.T) {
				st, api := startTestProfileAPI(t)
				proxy := newCountingAPIProxy(t, api.BaseURL())
				dir := t.TempDir()

				// Seed a declined legacy queue before creating profile so DeferredImages is populated.
				legacyOB := []byte(`{"images":[{"collection_id":"grand-riviera-hotel","character_id":"amy","image":2,"earned_at_unix":1750000000}]}`)
				if err := os.WriteFile(filepath.Join(dir, outboxFilename), legacyOB, 0o600); err != nil {
					t.Fatal(err)
				}

				s := NewSession(Config{DataDir: dir, ServerURL: proxy.srv.URL, StartupDelay: time.Millisecond})
				created, err := s.CreateDesktop(ctx, "REC1", remember, false)
				if err != nil {
					t.Fatal("failed to create test profile")
				}

				// Queue one approved post-opt-in run while API is temporarily offline.
				_ = api.Shutdown(ctx)
				approvedRunID := testRunID(t)
				if err := s.RecordRun(ctx, profile.RunEvent{
					RunID:        approvedRunID,
					CollectionID: progress.GrandRivieraHotel,
					CharacterID:  "chloe",
					ScoreVersion: progress.RoyalScoreVersion,
					LostHands:    1, // 9,750
					CompletedAt:  time.Now().UTC(),
				}); err != nil {
					t.Fatalf("offline RecordRun failed: %v", err)
				}
				_ = s.Close()

				// Bring API back online on a fresh counting proxy.
				api2, err := profileapi.Start(st, profileapi.Options{Listen: "127.0.0.1:0"})
				if err != nil {
					t.Fatal(err)
				}
				defer api2.Shutdown(ctx)
				proxy2 := newCountingAPIProxy(t, api2.BaseURL())

				s2 := NewSession(Config{DataDir: dir, ServerURL: proxy2.srv.URL, StartupDelay: time.Millisecond})
				defer s2.Close()
				if !remember {
					// Session-only profile starts local; explicitly resume with remember=false, includeOutbox=false
					// then queue a fresh approved run for this session.
					if _, err := s2.ResumeDesktop(ctx, false, false); err != nil {
						t.Fatalf("ResumeDesktop: %v", err)
					}
					s2.mu.Lock()
					s2.outbox.CodeDigest = codeDigestHex(created.SaveCode)
					s2.outbox.Runs = []outboxRun{{
						RunID:           testRunID(t),
						CollectionID:    progress.GrandRivieraHotel,
						CharacterID:     "chloe",
						ScoreVersion:    progress.RoyalScoreVersion,
						LostHands:       1,
						CompletedAtUnix: time.Now().UTC().Unix(),
					}}
					s2.mu.Unlock()
				}

				// Inject local write error AFTER server confirms rotation.
				failActive := true
				s2.testWriteHook = func(step, _ string) error {
					if failActive && step == failStep {
						return profile.ErrLocalStorage
					}
					return nil
				}

				res, err := s2.BeginRotateCode(ctx)
				if !errors.Is(err, profile.ErrLocalStorage) {
					t.Fatalf("BeginRotateCode: err=%v, want ErrLocalStorage", err)
				}
				if res.Token != "rotate-unsaved" || res.NewSaveCode == "" || res.NewSaveCode == created.SaveCode {
					t.Fatal("BeginRotateCode did not return valid unsaved replacement code")
				}
				if proxy2.Count("POST /api/profile/rotate") != 1 {
					t.Fatalf("rotate count = %d, want 1", proxy2.Count("POST /api/profile/rotate"))
				}
				if s2.LocalSaveCode() != res.NewSaveCode || !s2.DesktopSyncState().RotateSavePending || s2.DesktopSyncState().SyncEnabled {
					t.Fatalf("unexpected recovery state: pending=%v enabled=%v codeMatch=%v",
						s2.DesktopSyncState().RotateSavePending, s2.DesktopSyncState().SyncEnabled, s2.LocalSaveCode() == res.NewSaveCode)
				}

				// New code works against the same server profile; old code is rejected.
				snapCheck, err := s2.VerifyExistingCode(ctx, res.NewSaveCode)
				if err != nil || snapCheck.Nickname != "REC1" {
					t.Fatalf("replacement code failed verification against server: err=%v nick=%q", err, snapCheck.Nickname)
				}
				if _, err := s2.VerifyExistingCode(ctx, created.SaveCode); !errors.Is(err, profile.ErrCodeNotRecognized) {
					t.Fatalf("old code should be rejected after server rotation, got err=%v", err)
				}

				// Calling BeginRotateCode again or retrying while error persists MUST NOT rotate again.
				resAgain, errAgain := s2.BeginRotateCode(ctx)
				if !errors.Is(errAgain, profile.ErrLocalStorage) || resAgain.NewSaveCode != res.NewSaveCode {
					t.Fatal("repeated BeginRotateCode did not return held replacement code")
				}
				if err := s2.RetrySaveRotatedCode(); !errors.Is(err, profile.ErrLocalStorage) {
					t.Fatalf("RetrySaveRotatedCode while failing = %v, want ErrLocalStorage", err)
				}
				if proxy2.Count("POST /api/profile/rotate") != 1 {
					t.Fatalf("rotate count after failed retries = %d, want 1", proxy2.Count("POST /api/profile/rotate"))
				}

				// Clear injected fault -> RetrySaveRotatedCode succeeds with ZERO extra rotate calls!
				failActive = false
				if err := s2.RetrySaveRotatedCode(); err != nil {
					t.Fatalf("RetrySaveRotatedCode after fault cleared: %v", err)
				}
				if proxy2.Count("POST /api/profile/rotate") != 1 {
					t.Fatalf("rotate count after successful retry = %d, want 1", proxy2.Count("POST /api/profile/rotate"))
				}
				stAfter := s2.DesktopSyncState()
				if stAfter.RotateSavePending || !stAfter.SyncEnabled || stAfter.Remembered != remember {
					t.Fatalf("state after retry mismatch: %+v want remember=%v", stAfter, remember)
				}
				_ = s2.Close()

				// Restart: verify saved code, Remember preference, active queue flush (when Remember=On),
				// and zero leak of deferred legacy amy image!
				syncedCh := make(chan profile.Snapshot, 1)
				restarted := NewSession(Config{
					DataDir:      dir,
					ServerURL:    proxy2.srv.URL,
					StartupDelay: time.Millisecond,
					OnSync: func(_ uint64, snap profile.Snapshot) {
						select {
						case syncedCh <- snap:
						default:
						}
					},
				})
				defer restarted.Close()
				if restarted.LocalSaveCode() != res.NewSaveCode {
					t.Fatal("restarted session did not load retried replacement Save Code")
				}
				beforeStart := proxy2.Total()
				restarted.StartAutoSync(ctx)
				restarted.bgWG.Wait()
				if remember {
					if !restarted.DesktopSyncState().Remembered || !restarted.DesktopSyncState().SyncEnabled {
						t.Fatalf("restarted remembered state lost: %+v", restarted.DesktopSyncState())
					}
					select {
					case snap := <-syncedCh:
						if best, ok := snap.Data.Best(progress.GrandRivieraHotel, "chloe"); !ok || best != 9750 {
							t.Fatalf("preserved active run not synced after rotate recovery: (%d, %v)", best, ok)
						}
						if amy := snap.Data.Character(progress.GrandRivieraHotel, "amy"); len(amy.EarnedImages) != 0 {
							t.Fatalf("deferred legacy image leaked after rotate recovery: %+v", amy)
						}
					default:
						t.Fatal("expected remembered StartAutoSync to succeed after rotate recovery")
					}
				} else {
					if restarted.DesktopSyncState().Remembered || restarted.DesktopSyncState().SyncEnabled {
						t.Fatalf("remember=false unexpectedly became remembered after rotate recovery: %+v", restarted.DesktopSyncState())
					}
					if proxy2.Total() != beforeStart {
						t.Fatalf("remember=false restart made %d unexpected HTTP calls", proxy2.Total()-beforeStart)
					}
				}
			})
		}
	}

	// 2. Persistent local failure + manual backup confirmation:
	// - No extra plaintext files created
	// - Broken device restart makes 0 auto-sync requests (never dials with invalidated old code)
	// - Manual backup works on a brand-new client to restore the same profile!
	t.Run("persistent-failure-manual-backup-and-new-client-restore", func(t *testing.T) {
		_, api := startTestProfileAPI(t)
		proxy := newCountingAPIProxy(t, api.BaseURL())
		dir := t.TempDir()

		s := NewSession(Config{DataDir: dir, ServerURL: proxy.srv.URL, StartupDelay: time.Millisecond})
		created, err := s.CreateDesktop(ctx, "MAN1", true, false)
		if err != nil {
			t.Fatal("failed to create test profile")
		}
		// Inject permanent failure on code step.
		s.testWriteHook = func(step, _ string) error {
			if step == "code" {
				return profile.ErrLocalStorage
			}
			return nil
		}
		res, err := s.BeginRotateCode(ctx)
		if !errors.Is(err, profile.ErrLocalStorage) || res.NewSaveCode == "" || res.NewSaveCode == created.SaveCode {
			t.Fatal("expected rotate-unsaved recovery challenge")
		}
		if err := s.ConfirmManualRotatedCodeBackup(); err != nil {
			t.Fatalf("ConfirmManualRotatedCodeBackup: %v", err)
		}
		if s.DesktopSyncState().RotateSavePending || s.DesktopSyncState().SyncEnabled {
			t.Fatalf("unexpected state after manual backup confirm: %+v", s.DesktopSyncState())
		}
		_ = s.Close()

		// Ensure no extra plaintext code files were written in DataDir.
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Name() != codeFilename && e.Name() != syncPrefFilename && e.Name() != outboxFilename {
				t.Fatalf("unexpected extra file created in DataDir: %s", e.Name())
			}
		}

		// Restart on broken device: StartAutoSync must make ZERO calls (old code is invalidated).
		beforeRestart := proxy.Total()
		brokenRestart := NewSession(Config{DataDir: dir, ServerURL: proxy.srv.URL, StartupDelay: time.Millisecond})
		brokenRestart.StartAutoSync(ctx)
		brokenRestart.bgWG.Wait()
		_ = brokenRestart.Close()
		if proxy.Total() != beforeRestart {
			t.Fatalf("restart after manual backup confirm made %d calls with dead old code", proxy.Total()-beforeRestart)
		}

		// Brand-new client restores profile cleanly using the manually backed-up code!
		pc2Dir := t.TempDir()
		pc2 := NewSession(Config{DataDir: pc2Dir, ServerURL: proxy.srv.URL, StartupDelay: time.Millisecond})
		defer pc2.Close()
		linked, err := pc2.LinkExistingDesktop(ctx, res.NewSaveCode, true, false)
		if err != nil || linked.Nickname != "MAN1" {
			t.Fatalf("new client restore with manual backup failed: err=%v nick=%q", err, linked.Nickname)
		}
		if proxy.Count("POST /api/profile/rotate") != 1 {
			t.Fatalf("total rotate count = %d, want 1", proxy.Count("POST /api/profile/rotate"))
		}
	})

	// 3. End-to-end through real ui.Model + real remote.Session + real SQLite API:
	// code exposed in the UI after local write failure works on the server, Esc cannot lose it,
	// and Retry local save succeeds with exactly 1 rotation total.
	t.Run("end-to-end-ui-and-real-remote-session", func(t *testing.T) {
		_, api := startTestProfileAPI(t)
		proxy := newCountingAPIProxy(t, api.BaseURL())
		dir := t.TempDir()

		s := NewSession(Config{DataDir: dir, ServerURL: proxy.srv.URL, StartupDelay: time.Millisecond})
		defer s.Close()
		created, err := s.CreateDesktop(ctx, "UIROT", true, false)
		if err != nil {
			t.Fatal("failed to create test profile")
		}
		failCode := true
		s.testWriteHook = func(step, _ string) error {
			if failCode && step == "code" {
				return profile.ErrLocalStorage
			}
			return nil
		}

		m := ui.New(ui.Config{
			Screen:               "collection",
			DisableSave:          true,
			Hosted:               false,
			ReducedMotion:        true,
			AdultContentAccepted: true,
			Profile:              s,
		}, &ui.Assets{})
		m.Update(tea.WindowSizeMsg{Width: 104, Height: 40})

		// Open Profile -> Manage -> Replace code via keyboard.
		m.Update(tea.KeyPressMsg(tea.Key{Code: 'p', Text: "p"})) // Summary
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))     // Manage
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))   // open Manage
		// Manage buttons: 0=High scores, 1=Remember, 2=Turn off sync, 3=View Save Code, 4=Switch code, 5=Replace code.
		for range 5 {
			m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
		}
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})) // Replace code -> fails local save, shows recovery UI!

		frame := ansi.Strip(m.View().Content)
		if !strings.Contains(frame, "SAVE YOUR NEW CODE NOW") || !strings.Contains(frame, "old code is invalid") {
			t.Fatal("UI did not enter SAVE YOUR NEW CODE NOW recovery view")
		}
		// Verify the code actually visible in the UI frame is the valid replacement code!
		uiCode := s.LocalSaveCode()
		if uiCode == "" || uiCode == created.SaveCode || !strings.Contains(frame, uiCode) {
			t.Fatal("replacement code is not visibly accessible in UI recovery frame")
		}
		if _, err := s.VerifyExistingCode(ctx, uiCode); err != nil {
			t.Fatal("code visible in UI failed verification against server")
		}
		if _, err := s.VerifyExistingCode(ctx, created.SaveCode); !errors.Is(err, profile.ErrCodeNotRecognized) {
			t.Fatal("old code still accepted after server rotation")
		}

		// Esc MUST NOT dismiss recovery view or hide the code!
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
		if !strings.Contains(ansi.Strip(m.View().Content), uiCode) {
			t.Fatal("Esc dismissed unsaved replacement code from UI")
		}

		// Clear fault and trigger Retry local save via Tab -> Enter after quiet gap.
		failCode = false
		time.Sleep(300 * time.Millisecond)
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab})) // focus Retry local save
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
		afterRetry := ansi.Strip(m.View().Content)
		if !strings.Contains(afterRetry, "Saved locally on this device.") {
			t.Fatal("UI did not report local save success after Retry local save")
		}
		if proxy.Count("POST /api/profile/rotate") != 1 {
			t.Fatalf("UI retry issued extra server rotation: count=%d", proxy.Count("POST /api/profile/rotate"))
		}
	})
}

func TestRotatePreDisarmManualBackupZeroRestartCallsAndQueueSafety(t *testing.T) {
	ctx := context.Background()

	// Covers all three post-response local persistence failures (outbox, sync_pref, code)
	// PLUS the pre-POST rotate_disarm failure, both without a pending queue and with an
	// active owned queue bound to the old code (verifying the queue is NEVER sent with
	// the invalidated old code on restart).
	for _, withQueue := range []bool{false, true} {
		for _, fail := range []string{"outbox", "sync_pref", "code", "rotate_disarm"} {
			name := fmt.Sprintf("queue=%t/fail=%s", withQueue, fail)
			t.Run(name, func(t *testing.T) {
				st, api := startTestProfileAPI(t)
				proxy := newCountingAPIProxy(t, api.BaseURL())
				dir := t.TempDir()
				cfg := Config{DataDir: dir, ServerURL: proxy.srv.URL, StartupDelay: time.Millisecond}

				s := NewSession(cfg)
				created, err := s.CreateDesktop(ctx, "CHECK", true, false)
				if err != nil {
					t.Fatal("setup failed")
				}

				activeProxy := proxy
				activeCfg := cfg
				if withQueue {
					// Record an approved run while API is temporarily offline so an active
					// owned outbox bound to the old Save Code exists on disk.
					_ = api.Shutdown(ctx)
					if err := s.RecordRun(ctx, profile.RunEvent{
						RunID:        testRunID(t),
						CollectionID: progress.GrandRivieraHotel,
						CharacterID:  "chloe",
						ScoreVersion: progress.RoyalScoreVersion,
						LostHands:    1, // 9,750
						CompletedAt:  time.Now().UTC(),
					}); err != nil {
						t.Fatalf("offline RecordRun failed: %v", err)
					}
					_ = s.Close()

					api2, err := profileapi.Start(st, profileapi.Options{Listen: "127.0.0.1:0"})
					if err != nil {
						t.Fatal(err)
					}
					defer api2.Shutdown(ctx)
					activeProxy = newCountingAPIProxy(t, api2.BaseURL())
					activeCfg = Config{DataDir: dir, ServerURL: activeProxy.srv.URL, StartupDelay: time.Millisecond}
					s = NewSession(activeCfg)
					if !s.DesktopSyncState().SyncEnabled || !s.DesktopSyncState().Remembered || s.DesktopSyncState().PendingOutboxRuns != 1 {
						t.Fatalf("unexpected pre-rotate queued state: %+v", s.DesktopSyncState())
					}
				}

				s.testWriteHook = func(step, _ string) error {
					if step == fail {
						return profile.ErrLocalStorage
					}
					return nil
				}
				result, err := s.BeginRotateCode(ctx)
				if fail == "rotate_disarm" {
					defer s.Close()
					if activeProxy.Count("POST /api/profile/rotate") != 0 || !errors.Is(err, profile.ErrLocalStorage) {
						t.Fatalf("rotate_disarm failure must abort before POST: rotates=%d err=%v",
							activeProxy.Count("POST /api/profile/rotate"), err)
					}
					if result.NewSaveCode != "" || !s.DesktopSyncState().SyncEnabled || !s.DesktopSyncState().Remembered {
						t.Fatalf("rotate_disarm failure mutated session state: %+v", s.DesktopSyncState())
					}
					if _, err := s.VerifyExistingCode(ctx, created.SaveCode); err != nil {
						t.Fatal("original code rejected despite rotate_disarm pre-flight failure")
					}
					return
				}

				if !errors.Is(err, profile.ErrLocalStorage) || result.NewSaveCode == "" || result.NewSaveCode == created.SaveCode {
					t.Fatalf("replacement unavailable after post-response %s failure: err=%v", fail, err)
				}
				if s.DesktopSyncState().Remembered || s.DesktopSyncState().SyncEnabled || !s.DesktopSyncState().RotateSavePending {
					t.Fatalf("unexpected recovery state after %s failure: %+v", fail, s.DesktopSyncState())
				}
				backup := result.NewSaveCode
				if err := s.ConfirmManualRotatedCodeBackup(); err != nil {
					t.Fatalf("ConfirmManualRotatedCodeBackup: %v", err)
				}
				_ = s.Close()

				// Restart on the same machine: MUST make ZERO automatic network calls
				// (neither GET /api/profile/snapshot nor POST /api/profile/sync with old code!).
				beforeRestart := activeProxy.Total()
				beforeSync := activeProxy.Count("POST /api/profile/sync")
				beforeSnap := activeProxy.Count("GET /api/profile/snapshot")
				next := NewSession(activeCfg)
				next.StartAutoSync(ctx)
				next.bgWG.Wait()
				if activeProxy.Total() != beforeRestart ||
					activeProxy.Count("POST /api/profile/sync") != beforeSync ||
					activeProxy.Count("GET /api/profile/snapshot") != beforeSnap {
					t.Fatalf("restart after %s manual backup made unexpected calls: total=%d sync=%d snap=%d",
						fail,
						activeProxy.Total()-beforeRestart,
						activeProxy.Count("POST /api/profile/sync")-beforeSync,
						activeProxy.Count("GET /api/profile/snapshot")-beforeSnap)
				}
				if next.DesktopSyncState().SyncEnabled || next.DesktopSyncState().Remembered {
					t.Fatalf("restart unexpectedly enabled sync: %+v", next.DesktopSyncState())
				}

				// Re-link the manually backed-up code on the SAME machine (skipping old queue
				// if present or linking cleanly) and verify persistence on subsequent restart.
				snap, err := next.LinkExistingDesktop(ctx, backup, false, withQueue)
				if err != nil || snap.Nickname != "CHECK" {
					t.Fatalf("re-link with backed-up code failed: err=%v nick=%q", err, snap.Nickname)
				}
				if withQueue {
					if best, ok := snap.Data.Best(progress.GrandRivieraHotel, "chloe"); !ok || best != 9750 {
						t.Fatalf("queued run did not upload cleanly under new code: (%d, %v)", best, ok)
					}
				}
				_ = next.Close()

				last := NewSession(activeCfg)
				defer last.Close()
				if last.LocalSaveCode() != backup || last.DesktopSyncState().SyncEnabled || activeProxy.Count("POST /api/profile/rotate") != 1 {
					t.Fatalf("re-link did not persist cleanly: codeMatch=%v enabled=%v rotates=%d",
						last.LocalSaveCode() == backup, last.DesktopSyncState().SyncEnabled, activeProxy.Count("POST /api/profile/rotate"))
				}
			})
		}
	}
}

func TestRotateNormalAndServerFailureHandling(t *testing.T) {
	ctx := context.Background()

	// 1. Happy-path normal rotation with Remember=On and Remember=Off preserves
	// Remember preference on disk and across restart.
	for _, remember := range []bool{true, false} {
		t.Run(fmt.Sprintf("normal/remember=%t", remember), func(t *testing.T) {
			_, api := startTestProfileAPI(t)
			proxy := newCountingAPIProxy(t, api.BaseURL())
			dir := t.TempDir()
			cfg := Config{DataDir: dir, ServerURL: proxy.srv.URL, StartupDelay: time.Millisecond}

			s := NewSession(cfg)
			created, err := s.CreateDesktop(ctx, "NORM", remember, false)
			if err != nil {
				t.Fatal("setup failed")
			}
			res, err := s.BeginRotateCode(ctx)
			if err != nil || res.Token != "rotated" || res.NewSaveCode == "" || res.NewSaveCode == created.SaveCode {
				t.Fatalf("normal rotation failed: err=%v tok=%q", err, res.Token)
			}
			st := s.DesktopSyncState()
			if !st.SyncEnabled || st.Remembered != remember || st.RotateSavePending {
				t.Fatalf("unexpected state after normal rotation: %+v want remember=%t", st, remember)
			}
			_ = s.Close()

			// Check disk pref matches memory, and restart behaves according to remember.
			diskEnabled, diskDigest, corrupt := loadSyncPref(filepath.Join(dir, syncPrefFilename))
			if corrupt || diskEnabled != remember {
				t.Fatalf("disk sync_pref mismatch: enabled=%t corrupt=%t want=%t", diskEnabled, corrupt, remember)
			}
			if remember && diskDigest != codeDigestHex(res.NewSaveCode) {
				t.Fatal("disk sync_pref code_digest not bound to new Save Code")
			}
			beforeRestart := proxy.Total()
			restarted := NewSession(cfg)
			defer restarted.Close()
			restarted.StartAutoSync(ctx)
			restarted.bgWG.Wait()
			if restarted.LocalSaveCode() != res.NewSaveCode {
				t.Fatal("restarted session did not load new Save Code")
			}
			if remember {
				if !restarted.DesktopSyncState().SyncEnabled || !restarted.DesktopSyncState().Remembered {
					t.Fatalf("remember=true lost on restart: %+v", restarted.DesktopSyncState())
				}
				if proxy.Total() <= beforeRestart {
					t.Fatal("expected remembered auto-sync on restart with new code")
				}
			} else {
				if restarted.DesktopSyncState().SyncEnabled || restarted.DesktopSyncState().Remembered {
					t.Fatalf("remember=false unexpectedly enabled on restart: %+v", restarted.DesktopSyncState())
				}
				if proxy.Total() != beforeRestart {
					t.Fatalf("remember=false restart made %d unexpected HTTP calls", proxy.Total()-beforeRestart)
				}
			}
		})
	}

	// 2. Server errors during POST /api/profile/rotate:
	// - Uncertain errors (503, committed-then-dropped 502, invalid 200 JSON) & 401
	//   pause sync completely, keep profile.sync.json disarmed on disk, match memory
	//   and disk, and make ZERO calls on restart (even with a pending outbox!).
	// - Definite pre-mutation rejection (429 rate-limit) keeps session sync active
	//   while aligning Remember=Off in memory with disarmed profile.sync.json on disk
	//   (zero silent UI/disk divergence, never re-enables old code automatically).
	type serverCase struct {
		name              string
		remember          bool
		rotateMode        string // "503", "commit-then-drop", "invalid-code", "401", "429"
		wantErr           error
		wantSyncAfter     bool
		wantRememberAfter bool
		wantUIViewLocal   bool
		wantUIMsg         string
	}
	cases := []serverCase{
		{
			name:              "503-remember-on",
			remember:          true,
			rotateMode:        "503",
			wantErr:           profile.ErrStorageUnavailable,
			wantSyncAfter:     false,
			wantRememberAfter: false,
			wantUIViewLocal:   true,
			wantUIMsg:         "Code replace failed (status uncertain). Sync paused for safety.",
		},
		{
			name:              "commit-then-drop-remember-on",
			remember:          true,
			rotateMode:        "commit-then-drop",
			wantErr:           profile.ErrStorageUnavailable,
			wantSyncAfter:     false,
			wantRememberAfter: false,
			wantUIViewLocal:   true,
			wantUIMsg:         "Code replace failed (status uncertain). Sync paused for safety.",
		},
		{
			name:              "invalid-code-remember-on",
			remember:          true,
			rotateMode:        "invalid-code",
			wantErr:           profile.ErrStorageUnavailable,
			wantSyncAfter:     false,
			wantRememberAfter: false,
			wantUIViewLocal:   true,
			wantUIMsg:         "Code replace failed (status uncertain). Sync paused for safety.",
		},
		{
			name:              "503-remember-off",
			remember:          false,
			rotateMode:        "503",
			wantErr:           profile.ErrStorageUnavailable,
			wantSyncAfter:     false,
			wantRememberAfter: false,
			wantUIViewLocal:   true,
			wantUIMsg:         "Code replace failed (status uncertain). Sync paused for safety.",
		},
		{
			name:              "401-remember-on",
			remember:          true,
			rotateMode:        "401",
			wantErr:           profile.ErrCodeNotRecognized,
			wantSyncAfter:     false,
			wantRememberAfter: false,
			wantUIViewLocal:   true,
			wantUIMsg:         "Current Save Code was not recognized. Sync paused.",
		},
		{
			name:              "429-remember-on",
			remember:          true,
			rotateMode:        "429",
			wantErr:           profile.ErrRateLimited,
			wantSyncAfter:     true,
			wantRememberAfter: false,
			wantUIViewLocal:   false,
			wantUIMsg:         "Too many attempts. Remember on launch turned off.",
		},
		{
			name:              "429-remember-off",
			remember:          false,
			rotateMode:        "429",
			wantErr:           profile.ErrRateLimited,
			wantSyncAfter:     true,
			wantRememberAfter: false,
			wantUIViewLocal:   false,
			wantUIMsg:         "Too many attempts. Wait a moment and try again.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, api := startTestProfileAPI(t)
			target, err := url.Parse(api.BaseURL())
			if err != nil {
				t.Fatal(err)
			}
			rp := httputil.NewSingleHostReverseProxy(target)

			var interceptRotate atomic.Bool
			proxy := newCountingProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/api/profile/rotate" && interceptRotate.Load() {
					switch tc.rotateMode {
					case "503":
						http.Error(w, `{"code":"storage_unavailable"}`, http.StatusServiceUnavailable)
						return
					case "401":
						http.Error(w, `{"code":"unauthorized"}`, http.StatusUnauthorized)
						return
					case "429":
						http.Error(w, `{"code":"rate_limited"}`, http.StatusTooManyRequests)
						return
					case "invalid-code":
						w.Header().Set("Content-Type", "application/json")
						_, _ = io.WriteString(w, `{"save_code":"not-a-valid-code"}`)
						return
					case "commit-then-drop":
						// Forward to real API so server ACTUALLY commits the rotation and invalidates
						// the old code, then fail before delivering the response to the client!
						rec := httptest.NewRecorder()
						rp.ServeHTTP(rec, r)
						http.Error(w, `{"code":"storage_unavailable"}`, http.StatusBadGateway)
						return
					}
				}
				rp.ServeHTTP(w, r)
			}))

			dir := t.TempDir()
			cfg := Config{DataDir: dir, ServerURL: proxy.srv.URL, StartupDelay: time.Millisecond}
			s := NewSession(cfg)
			created, err := s.CreateDesktop(ctx, "SERR", tc.remember, false)
			if err != nil {
				t.Fatal("setup failed")
			}

			// Seed an owned active outbox entry to prove uncertain server failure + restart
			// never flushes pending progress with the old code either.
			s.mu.Lock()
			s.outbox = outboxData{
				CodeDigest: codeDigestHex(created.SaveCode),
				Runs: []outboxRun{{
					RunID:           testRunID(t),
					CollectionID:    progress.GrandRivieraHotel,
					CharacterID:     "chloe",
					ScoreVersion:    progress.RoyalScoreVersion,
					LostHands:       1,
					CompletedAtUnix: time.Now().UTC().Unix(),
				}},
			}
			if err := writeOutboxFile(s.outboxPath, s.outbox); err != nil {
				s.mu.Unlock()
				t.Fatal(err)
			}
			s.mu.Unlock()

			// Drive rotation through real ui.Model so UI state + rendered text are verified
			// against the real remote.Session!
			interceptRotate.Store(true)
			m := ui.New(ui.Config{
				Screen:               "collection",
				DisableSave:          true,
				Hosted:               false,
				ReducedMotion:        true,
				AdultContentAccepted: true,
				Profile:              s,
			}, &ui.Assets{})
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})

			m.Update(tea.KeyPressMsg(tea.Key{Code: 'p', Text: "p"}))
			m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
			m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
			for range 5 {
				m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
			}
			m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))

			frame := ansi.Strip(m.View().Content)
			if !strings.Contains(frame, tc.wantUIMsg) {
				t.Fatalf("UI frame missing expected message %q", tc.wantUIMsg)
			}
			if tc.wantUIViewLocal {
				if !strings.Contains(frame, "PROFILE   /   LOCAL MODE") {
					t.Fatal("uncertain/401 rotate failure did not transition UI to Local mode")
				}
			} else {
				if !strings.Contains(frame, "MANAGE PROFILE") {
					t.Fatal("definite 429 rejection unexpectedly left Manage view")
				}
				if !strings.Contains(frame, "Remember on launch: Off") {
					t.Fatal("UI did not align Remember toggle with disarmed disk state")
				}
			}

			st := s.DesktopSyncState()
			if st.SyncEnabled != tc.wantSyncAfter || st.Remembered != tc.wantRememberAfter || st.RotateSavePending {
				t.Fatalf("post-error state = %+v, want sync=%t remember=%t pending=false",
					st, tc.wantSyncAfter, tc.wantRememberAfter)
			}
			diskEnabled, _, corrupt := loadSyncPref(filepath.Join(dir, syncPrefFilename))
			if corrupt || diskEnabled != st.Remembered {
				t.Fatalf("disk sync_pref (%t, corrupt=%t) diverged from memory Remembered (%t)",
					diskEnabled, corrupt, st.Remembered)
			}
			if diskEnabled {
				t.Fatal("failed rotate unexpectedly left sync_enabled=true on disk")
			}
			_ = s.Close()

			// Restart MUST make zero automatic network calls (neither snapshot nor outbox).
			beforeRestart := proxy.Total()
			restarted := NewSession(cfg)
			restarted.StartAutoSync(ctx)
			restarted.bgWG.Wait()
			_ = restarted.Close()
			if proxy.Total() != beforeRestart {
				t.Fatalf("restart after %s made %d unexpected calls", tc.name, proxy.Total()-beforeRestart)
			}

			// Sanity: verify expected sentinel error when calling BeginRotateCode directly.
			if tc.wantSyncAfter {
				sDirect := NewSession(cfg)
				defer sDirect.Close()
				if _, err := sDirect.ResumeDesktop(ctx, tc.remember, false); err != nil {
					t.Fatalf("direct resume failed: %v", err)
				}
				if _, err := sDirect.BeginRotateCode(ctx); !errors.Is(err, tc.wantErr) {
					t.Fatalf("direct BeginRotateCode err = %v, want %v", err, tc.wantErr)
				}
			}
		})
	}
}
