package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/art"
	"midnight-royale/internal/profile"
	"midnight-royale/internal/progress"
)

type fakeDesktopSyncSession struct {
	*memProfileSession
	state        profile.DesktopSyncState
	epoch        uint64
	createCalls  int
	resumeCalls  int
	verifyCalls  int
	linkCalls    int
	disableCalls int
	lastInclude  bool
	lastRemember bool
	failNextOp   error
}

var _ profile.DesktopSyncSession = (*fakeDesktopSyncSession)(nil)

func newFakeDesktopSyncSession(st *memProfileStore, offline bool) *fakeDesktopSyncSession {
	base := st.NewSession("127.0.0.1").(*memProfileSession)
	base.canRevealLocalCode = true
	base.immediateRotate = true
	return &fakeDesktopSyncSession{
		memProfileSession: base,
		epoch:             1,
		state: profile.DesktopSyncState{
			OfflineLocked: offline,
			ServerURL:     "https://play.0xnorin.app",
		},
	}
}

func (f *fakeDesktopSyncSession) DesktopSyncState() profile.DesktopSyncState { return f.state }
func (f *fakeDesktopSyncSession) SyncEpoch() uint64                          { return f.epoch }
func (f *fakeDesktopSyncSession) Available() bool                            { return !f.state.OfflineLocked }
func (f *fakeDesktopSyncSession) Attached() bool {
	return !f.state.OfflineLocked && f.state.SyncEnabled && f.memProfileSession.Attached()
}
func (f *fakeDesktopSyncSession) LocalSaveCode() string { return f.localCode }

func (f *fakeDesktopSyncSession) CreateDesktop(ctx context.Context, nick string, remember, includeOutbox bool) (profile.CreateResult, error) {
	if f.state.OfflineLocked {
		return profile.CreateResult{}, profile.ErrOfflineMode
	}
	f.createCalls++
	f.lastRemember = remember
	f.lastInclude = includeOutbox
	if f.failNextOp != nil {
		err := f.failNextOp
		f.failNextOp = nil
		return profile.CreateResult{}, err
	}
	res, err := f.memProfileSession.Create(ctx, nick)
	if err != nil {
		return profile.CreateResult{}, err
	}
	f.localCode = res.SaveCode
	f.state.HasSavedCode = true
	f.state.SyncEnabled = true
	f.state.Remembered = remember
	f.epoch++
	return res, nil
}

func (f *fakeDesktopSyncSession) ResumeDesktop(_ context.Context, remember, includeOutbox bool) (profile.Snapshot, error) {
	if f.state.OfflineLocked {
		return profile.Snapshot{}, profile.ErrOfflineMode
	}
	f.resumeCalls++
	f.lastRemember = remember
	f.lastInclude = includeOutbox
	if f.failNextOp != nil {
		err := f.failNextOp
		f.failNextOp = nil
		return profile.Snapshot{}, err
	}
	f.state.SyncEnabled = true
	f.state.Remembered = remember
	f.epoch++
	return f.Snapshot(), nil
}

func (f *fakeDesktopSyncSession) VerifyExistingCode(_ context.Context, rawCode string) (profile.Snapshot, error) {
	if f.state.OfflineLocked {
		return profile.Snapshot{}, profile.ErrOfflineMode
	}
	f.verifyCalls++
	norm, _, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return profile.Snapshot{}, err
	}
	digest, err := profile.HashCode(norm)
	if err != nil {
		return profile.Snapshot{}, err
	}
	rec, ok := f.store.profiles[digest]
	if !ok {
		return profile.Snapshot{}, profile.ErrCodeNotRecognized
	}
	return profile.Snapshot{
		Attached:      true,
		Nickname:      rec.nickname,
		Public:        rec.public,
		Data:          rec.data,
		RetentionDays: f.store.retentionDays,
	}.Clone(), nil
}

func (f *fakeDesktopSyncSession) LinkExistingDesktop(ctx context.Context, rawCode string, remember, includeOutbox bool) (profile.Snapshot, error) {
	if f.state.OfflineLocked {
		return profile.Snapshot{}, profile.ErrOfflineMode
	}
	f.linkCalls++
	f.lastRemember = remember
	f.lastInclude = includeOutbox
	if f.failNextOp != nil {
		err := f.failNextOp
		f.failNextOp = nil
		return profile.Snapshot{}, err
	}
	_, formatted, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return profile.Snapshot{}, err
	}
	snap, err := f.memProfileSession.SwitchCode(ctx, formatted)
	if err != nil {
		return profile.Snapshot{}, err
	}
	f.localCode = formatted
	f.state.HasSavedCode = true
	f.state.SyncEnabled = true
	f.state.Remembered = remember
	f.epoch++
	return snap, nil
}

func (f *fakeDesktopSyncSession) SetRememberSync(remember bool) error {
	f.state.Remembered = remember
	return nil
}

func (f *fakeDesktopSyncSession) DisableSync() error {
	f.disableCalls++
	f.epoch++
	f.state.SyncEnabled = false
	f.state.Remembered = false
	return nil
}

func (f *fakeDesktopSyncSession) RetrySaveRotatedCode() error           { return nil }
func (f *fakeDesktopSyncSession) ConfirmManualRotatedCodeBackup() error { return nil }

type fakeAdultStore struct {
	accepted bool
}

func (f *fakeAdultStore) Status() (bool, error) { return f.accepted, nil }
func (f *fakeAdultStore) Accept() error         { f.accepted = true; return nil }

func desktopUIModel(t *testing.T, ds *fakeDesktopSyncSession, screen string, adultAccepted bool, onReady func()) *Model {
	t.Helper()
	now := time.Unix(1750000000, 0).UTC()
	a := fixture().Assets
	a.Collections = map[string]*art.Art{}
	for _, key := range []string{
		"grand-riviera-hotel-collection",
		"azure-palms-resort-collection-available",
		"starlight-lodge-collection-available",
	} {
		a.Collections[key] = testArt(collectionColumns-2, collectionRows-2, "▀")
	}
	m := New(Config{
		Screen:               screen,
		DisableSave:          true,
		Hosted:               false,
		ReducedMotion:        true,
		AdultContentAccepted: adultAccepted,
		AdultContent:         &fakeAdultStore{accepted: adultAccepted},
		Profile:              ds,
		OnStartupReady:       onReady,
	}, a)
	m.nowFunc = func() time.Time { return now }
	m.resize(104, 40)
	return m
}

func TestStartupSyncGateWaitsForOpeningAndAdultContent(t *testing.T) {
	st := newMemProfileStore()

	var readyCount atomic.Int32
	now := time.Unix(1750000000, 0).UTC()
	m := desktopUIModel(t, newFakeDesktopSyncSession(st, false), "opening", false, func() {
		readyCount.Add(1)
	})
	m.nowFunc = func() time.Time { return now }
	_ = m.Init()
	if readyCount.Load() != 0 {
		t.Fatal("OnStartupReady fired on opening screen before any keypress")
	}

	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.Screen != adultContentScreen || readyCount.Load() != 0 {
		t.Fatalf("after opening Enter: screen=%q ready=%d", m.Screen, readyCount.Load())
	}

	now = now.Add(400 * time.Millisecond)
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.Screen != "collection" || readyCount.Load() != 1 {
		t.Fatalf("after check-in: screen=%q ready=%d", m.Screen, readyCount.Load())
	}
	m.goScreen("select")
	if readyCount.Load() != 1 {
		t.Fatalf("OnStartupReady fired again: %d", readyCount.Load())
	}

	var ready2 atomic.Int32
	m2 := desktopUIModel(t, newFakeDesktopSyncSession(st, false), "opening", true, func() {
		ready2.Add(1)
	})
	_ = m2.Init()
	sendKey(m2, tea.Key{Code: 'q', Text: "q"})
	if ready2.Load() != 0 {
		t.Fatal("OnStartupReady fired when quitting from opening screen")
	}

	var ready3 atomic.Int32
	m3 := desktopUIModel(t, newFakeDesktopSyncSession(st, false), "opening", true, func() {
		ready3.Add(1)
	})
	_ = m3.Init()
	sendKey(m3, tea.Key{Code: tea.KeyEnter})
	if m3.Screen != "collection" || ready3.Load() != 1 {
		t.Fatalf("after Enter on opening: screen=%q ready=%d", m3.Screen, ready3.Load())
	}
}

func TestDesktopSimpleCreateAutoSyncLinkAndLocalPreservation(t *testing.T) {
	st := newMemProfileStore()
	ds := newFakeDesktopSyncSession(st, false)

	// Seed an existing SSH profile so we can test linking/switching from desktop.
	sshSeed := st.NewSession("10.0.0.5")
	sshRes, err := sshSeed.Create(context.Background(), "SSHPRO")
	if err != nil {
		t.Fatal(err)
	}
	_ = sshSeed.RecordRun(context.Background(), profile.RunEvent{
		RunID: newRunID(), CollectionID: progress.GrandRivieraHotel, CharacterID: "amy",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 1, CompletedAt: time.Now().UTC(),
	})
	_ = sshSeed.Close()

	m := desktopUIModel(t, ds, "collection", true, nil)
	// Existing local offline progress must NEVER be wiped by creating or linking online profile.
	m.Save.Earn(progress.GrandRivieraHotel, "ruby", 5)
	m.Save.RecordBest(progress.GrandRivieraHotel, "ruby", 9250)

	if got := m.profileHeaderLabel(); got != "P Profile · Local" {
		t.Fatalf("desktop local header = %q, want 'P Profile · Local'", got)
	}

	// 1. Open Profile -> directly shows single Nickname start view (100x35).
	m.resize(100, 35)
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	if m.profile.view != profileViewStart {
		t.Fatalf("view=%v want profileViewStart", m.profile.view)
	}
	// Cancel makes 0 network calls.
	sendKey(m, tea.Key{Code: tea.KeyEscape})
	if m.Modal != "" || ds.createCalls != 0 {
		t.Fatalf("Cancel from start failed: modal=%q calls=%d", m.Modal, ds.createCalls)
	}

	// 2. Type Nickname and Enter -> creates online profile with auto-sync (remember=true),
	//    Public high scores, preserves local ruby score, and shows Profile ID + SSH Login!
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	typeText(m, "LOCAL1")
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.profile.view != profileViewReady || ds.createCalls != 1 || !ds.lastRemember {
		t.Fatalf("CreateDesktop state: view=%v calls=%d rem=%v err=%q", m.profile.view, ds.createCalls, ds.lastRemember, m.profile.errMsg)
	}
	if best, ok := m.Save.Best(progress.GrandRivieraHotel, "ruby"); !ok || best != 9250 {
		t.Fatalf("CreateDesktop wiped local save.json progress: (%d, %v)", best, ok)
	}
	readyTxt := ansi.Strip(m.render().String())
	if !strings.Contains(readyTxt, "ssh "+m.profile.revealedCode+"@play.0xnorin.app") {
		t.Fatalf("Ready screen missing SSH login command:\n%s", readyTxt)
	}
	m.profileActivate("profile:ready-done")
	if m.Modal != "" || m.profileHeaderLabel() != "P Profile · LOCAL1" {
		t.Fatalf("after Done: modal=%q header=%q", m.Modal, m.profileHeaderLabel())
	}

	// 3. Switch Profile on desktop by pasting full SSH command -> merges cloud amy AND keeps local ruby!
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	m.profileActivate("profile:enter-start")
	_, _ = m.Update(tea.PasteMsg{Content: "ssh " + sshRes.SaveCode + "@play.0xnorin.app"})
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.Modal != "" || ds.linkCalls != 1 || !ds.lastRemember || m.profileBanner != "Welcome back, SSHPRO" {
		t.Fatalf("LinkExistingDesktop failed: modal=%q calls=%d rem=%v banner=%q", m.Modal, ds.linkCalls, ds.lastRemember, m.profileBanner)
	}
	if best, ok := m.Save.Best(progress.GrandRivieraHotel, "amy"); !ok || best != 9750 {
		t.Fatalf("linked cloud amy best = (%d, %v), want (9750, true)", best, ok)
	}
	if best, ok := m.Save.Best(progress.GrandRivieraHotel, "ruby"); !ok || best != 9250 {
		t.Fatalf("linking wiped local ruby best: (%d, %v)", best, ok)
	}

	// 4. Stale ProfileSyncedMsg with outdated epoch is ignored.
	staleEpoch := ds.SyncEpoch() - 1
	lateData := progress.NewData()
	lateData.Earn(progress.GrandRivieraHotel, "chloe", 5)
	lateData.RecordBest(progress.GrandRivieraHotel, "chloe", 10000)
	_, _ = m.Update(ProfileSyncedMsg{Epoch: staleEpoch, Snapshot: profile.Snapshot{Attached: true, Data: lateData}})
	if _, ok := m.Save.Best(progress.GrandRivieraHotel, "chloe"); ok {
		t.Fatal("stale ProfileSyncedMsg mutated local Save")
	}
}

func TestDesktopOfflineLockAndManualOnlineHighScoresIsolation(t *testing.T) {
	st := newMemProfileStore()

	// 1. OfflineLocked desktop session: header shows Offline, modal blocks all online actions, 0 calls.
	offDS := newFakeDesktopSyncSession(st, true)
	offDS.localCode = "k7m94x2p8q3r5v6w"
	offDS.state.HasSavedCode = true
	offM := desktopUIModel(t, offDS, "collection", true, nil)
	offM.Config.HighScoresOffline = true

	if got := offM.profileHeaderLabel(); got != "P Profile · Offline" {
		t.Fatalf("offline header = %q, want 'P Profile · Offline'", got)
	}
	sendKey(offM, tea.Key{Code: 'p', Text: "p"})
	if offM.profile.view != profileViewOffline {
		t.Fatalf("offline Profile view=%v want profileViewOffline", offM.profile.view)
	}
	offTxt := ansi.Strip(offM.render().String())
	if !strings.Contains(offTxt, "Offline mode") || !strings.Contains(offTxt, "Show ID") {
		t.Fatalf("offline Profile modal missing expected copy:\n%s", offTxt)
	}
	sendKey(offM, tea.Key{Code: tea.KeyEscape})

	// 2. Opening High Scores NEVER creates a profile or enables sync.
	localDS := newFakeDesktopSyncSession(st, false)
	var hsFetches atomic.Int32
	m := desktopUIModel(t, localDS, "collection", true, nil)
	m.Config.HighScores = HighScoresFetcherFunc(func(context.Context) (HighScoresResponse, error) {
		hsFetches.Add(1)
		return HighScoresResponse{Collections: map[CollectionID]CollectionHighScores{}}, nil
	})
	colFrame := ansi.Strip(m.render().String())
	if !strings.Contains(colFrame, "H: Online High Scores") || !strings.Contains(colFrame, "H online high scores") {
		t.Fatalf("Collection screen did not mark High Scores clearly as online:\n%s", colFrame)
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'h', Text: "h"}))
	runPendingCmd(m, cmd)
	if hsFetches.Load() != 1 {
		t.Fatalf("manual H fetch count = %d, want 1", hsFetches.Load())
	}
	hsFrame := ansi.Strip(m.render().String())
	if !strings.Contains(hsFrame, "H I G H   S C O R E S") || !strings.Contains(hsFrame, HighScoresWebURL) {
		t.Fatalf("High Scores modal missing expected heading/URL:\n%s", hsFrame)
	}
	if localDS.DesktopSyncState().SyncEnabled || localDS.createCalls != 0 || localDS.resumeCalls != 0 || localDS.linkCalls != 0 {
		t.Fatalf("manual High Scores unexpectedly triggered profile/sync: state=%+v creates=%d", localDS.DesktopSyncState(), localDS.createCalls)
	}
}
