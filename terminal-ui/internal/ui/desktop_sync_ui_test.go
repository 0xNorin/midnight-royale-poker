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
	state                        profile.DesktopSyncState
	epoch                        uint64
	createCalls                  int
	resumeCalls                  int
	verifyCalls                  int
	linkCalls                    int
	disableCalls                 int
	rotateRetryCalls             int
	rotateManualCalls            int
	lastInclude                  bool
	lastRemember                 bool
	failNextOp                   error
	failNextRotateLocal          bool
	failNextRotateDisarmRemember bool
	failNextRotatePauseSync      bool
	failNextRetrySave            error
	pendingRotatedCode           string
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
	f.state.PendingOutboxImgs = 0
	f.state.PendingOutboxRuns = 0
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
	f.state.PendingOutboxImgs = 0
	f.state.PendingOutboxRuns = 0
	f.epoch++
	return f.Snapshot(), nil
}

func (f *fakeDesktopSyncSession) VerifyExistingCode(_ context.Context, rawCode string) (profile.Snapshot, error) {
	if f.state.OfflineLocked {
		return profile.Snapshot{}, profile.ErrOfflineMode
	}
	f.verifyCalls++
	if f.failNextOp != nil {
		err := f.failNextOp
		f.failNextOp = nil
		return profile.Snapshot{}, err
	}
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
	ch, err := f.memProfileSession.PrepareRestore(ctx, formatted)
	if err != nil {
		return profile.Snapshot{}, err
	}
	snap := ch.Snapshot
	if ch.NeedsMerge {
		snap, err = f.memProfileSession.ConfirmRestore(ctx, ch.Token)
		if err != nil {
			return profile.Snapshot{}, err
		}
	}
	f.localCode = formatted
	f.state.HasSavedCode = true
	f.state.SyncEnabled = true
	f.state.Remembered = remember
	f.state.PendingOutboxImgs = 0
	f.state.PendingOutboxRuns = 0
	f.epoch++
	return snap, nil
}

func (f *fakeDesktopSyncSession) SetRememberSync(remember bool) error {
	if f.state.OfflineLocked {
		return profile.ErrOfflineMode
	}
	if !f.state.SyncEnabled {
		return profile.ErrSyncDisabled
	}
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

func (f *fakeDesktopSyncSession) BeginRotateCode(ctx context.Context) (profile.RotateChallenge, error) {
	if f.failNextOp != nil {
		err := f.failNextOp
		f.failNextOp = nil
		if f.failNextRotateDisarmRemember {
			f.failNextRotateDisarmRemember = false
			f.state.Remembered = false
		}
		if f.failNextRotatePauseSync {
			f.failNextRotatePauseSync = false
			f.state.SyncEnabled = false
			f.state.Remembered = false
		}
		return profile.RotateChallenge{}, err
	}
	ch, err := f.memProfileSession.BeginRotateCode(ctx)
	if err != nil {
		return profile.RotateChallenge{}, err
	}
	if f.failNextRotateLocal {
		f.failNextRotateLocal = false
		f.pendingRotatedCode = ch.NewSaveCode
		f.localCode = ch.NewSaveCode
		f.state.RotateSavePending = true
		f.state.SyncEnabled = false
		return profile.RotateChallenge{Token: "rotate-unsaved", NewSaveCode: ch.NewSaveCode}, profile.ErrLocalStorage
	}
	f.localCode = ch.NewSaveCode
	return ch, nil
}

func (f *fakeDesktopSyncSession) RetrySaveRotatedCode() error {
	f.rotateRetryCalls++
	if f.failNextRetrySave != nil {
		err := f.failNextRetrySave
		f.failNextRetrySave = nil
		return err
	}
	f.pendingRotatedCode = ""
	f.state.RotateSavePending = false
	f.state.SyncEnabled = true
	return nil
}

func (f *fakeDesktopSyncSession) ConfirmManualRotatedCodeBackup() error {
	f.rotateManualCalls++
	f.pendingRotatedCode = ""
	f.state.RotateSavePending = false
	f.state.SyncEnabled = false
	f.state.Remembered = false
	return nil
}

func (f *fakeDesktopSyncSession) Delete(ctx context.Context, rawCode string) error {
	if err := f.memProfileSession.Delete(ctx, rawCode); err != nil {
		return err
	}
	f.localCode = ""
	f.state.HasSavedCode = false
	f.state.SyncEnabled = false
	f.state.Remembered = false
	f.epoch++
	return nil
}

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

	// 1. Fresh launch: opening -> 18+ gate -> collection.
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

	// Press Enter on opening -> lands on adult-content screen; still gated!
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.Screen != adultContentScreen {
		t.Fatalf("screen=%q want %q", m.Screen, adultContentScreen)
	}
	if readyCount.Load() != 0 {
		t.Fatal("OnStartupReady fired while 18+ age gate is still pending")
	}

	// Advance past quiet gap and confirm 18+ -> enters collection -> fires ONCE!
	now = now.Add(400 * time.Millisecond)
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.Screen != "collection" {
		t.Fatalf("screen=%q want collection", m.Screen)
	}
	if readyCount.Load() != 1 {
		t.Fatalf("OnStartupReady count = %d, want 1 after clearing startup gate", readyCount.Load())
	}
	// Further navigation must never fire OnStartupReady a second time.
	m.goScreen("select")
	if readyCount.Load() != 1 {
		t.Fatalf("OnStartupReady fired again: %d", readyCount.Load())
	}

	// 2. Relaunch with ALREADY-accepted 18+ still stays gated on opening until player proceeds.
	var ready2 atomic.Int32
	m2 := desktopUIModel(t, newFakeDesktopSyncSession(st, false), "opening", true, func() {
		ready2.Add(1)
	})
	_ = m2.Init()
	if ready2.Load() != 0 {
		t.Fatal("OnStartupReady fired on opening screen on relaunch with old 18+ acceptance")
	}
	// Quitting from opening must never fire OnStartupReady.
	sendKey(m2, tea.Key{Code: 'q', Text: "q"})
	if ready2.Load() != 0 {
		t.Fatal("OnStartupReady fired when quitting from opening screen")
	}

	// 3. Relaunch with accepted 18+, pressing Enter on opening releases gate once.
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

func TestDesktopProfileOptInOutboxConfirmDisableDeleteAndStaleSyncDrop(t *testing.T) {
	st := newMemProfileStore()
	ds := newFakeDesktopSyncSession(st, false)
	ds.state.PendingOutboxRuns = 2
	ds.state.PendingOutboxImgs = 3

	m := desktopUIModel(t, ds, "collection", true, nil)
	// Existing local offline progress must NEVER be wiped by creating/linking/deleting online profile.
	m.Save.Earn(progress.GrandRivieraHotel, "ruby", 5)
	m.Save.RecordBest(progress.GrandRivieraHotel, "ruby", 9250)

	if got := m.profileHeaderLabel(); got != "P Profile · Local" {
		t.Fatalf("desktop local header = %q, want 'P Profile · Local'", got)
	}

	// Open Profile -> Local Mode disclosure (fits 100x35 and ASCII).
	m.resize(100, 35)
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	if m.profile.view != profileViewDesktopLocal {
		t.Fatalf("view=%v want profileViewDesktopLocal", m.profile.view)
	}
	localTxt := ansi.Strip(m.render().String())
	for _, want := range []string{"LOCAL MODE", "play.0xnorin.app", "Private", "2 win(s)", "3 image(s)", "Create new profile", "Link existing code"} {
		if !strings.Contains(localTxt, want) {
			t.Fatalf("Local Mode view missing %q:\n%s", want, localTxt)
		}
	}

	// Safe cancel makes 0 network calls.
	m.profileActivate("profile:create-start")
	if m.profile.view != profileViewCreateForm {
		t.Fatalf("view=%v want CreateForm", m.profile.view)
	}
	sendKey(m, tea.Key{Code: tea.KeyEscape})
	if m.profile.view != profileViewDesktopLocal || ds.createCalls != 0 {
		t.Fatalf("Cancel from create failed: view=%v calls=%d", m.profile.view, ds.createCalls)
	}

	// Create new profile with pending outbox -> MUST pause at OutboxConfirm before CreateDesktop!
	m.profileActivate("profile:create-start")
	typeText(m, "LOCAL_1")
	m.profileActivate("profile:desktop-toggle-optin-remember") // explicitly opt into Remember=On
	m.profileActivate("profile:create-submit")
	if m.profile.view != profileViewDesktopOutboxConfirm {
		t.Fatalf("expected OutboxConfirm before uploading old queue, got view=%v", m.profile.view)
	}
	if ds.createCalls != 0 {
		t.Fatal("CreateDesktop ran before user answered outbox prompt")
	}
	obTxt := ansi.Strip(m.render().String())
	if !strings.Contains(obTxt, "UPLOAD PREVIOUS QUEUE?") || !strings.Contains(obTxt, "Create without queue") {
		t.Fatalf("OutboxConfirm missing expected copy:\n%s", obTxt)
	}
	// Choose Create without queue -> creates profile with includeOutbox=false, remember=true, and preserves local ruby score!
	m.profileActivate("profile:desktop-outbox-skip")
	if m.profile.view != profileViewCodeReveal || ds.createCalls != 1 || ds.lastInclude || !ds.lastRemember {
		t.Fatalf("Create without queue state: view=%v calls=%d inc=%v rem=%v", m.profile.view, ds.createCalls, ds.lastInclude, ds.lastRemember)
	}
	createdCode := m.profile.revealedCode
	if best, ok := m.Save.Best(progress.GrandRivieraHotel, "ruby"); !ok || best != 9250 {
		t.Fatalf("CreateDesktop wiped local save.json progress: (%d, %v)", best, ok)
	}
	m.profileActivate("profile:code-saved")
	if m.profile.view != profileViewSummary {
		t.Fatalf("view=%v want Summary", m.profile.view)
	}
	if !strings.Contains(ansi.Strip(m.render().String()), "remembered on launch") {
		t.Fatalf("Summary missing remembered sync status:\n%s", ansi.Strip(m.render().String()))
	}

	// Manage -> Turn off sync -> disables sync without deleting local code or local progress!
	m.profileActivate("profile:manage-start")
	manageTxt := ansi.Strip(m.render().String())
	for _, want := range []string{"High scores: Private", "Remember on launch: On", "Turn off sync", "Delete profile"} {
		if !strings.Contains(manageTxt, want) {
			t.Fatalf("Desktop Manage missing %q:\n%s", want, manageTxt)
		}
	}
	staleEpoch := ds.SyncEpoch()
	m.profileActivate("profile:desktop-disable-sync")
	if ds.disableCalls != 1 || ds.DesktopSyncState().SyncEnabled || !ds.DesktopSyncState().HasSavedCode {
		t.Fatalf("DisableSync failed: calls=%d state=%+v", ds.disableCalls, ds.DesktopSyncState())
	}
	if m.profile.view != profileViewDesktopLocal {
		t.Fatalf("after Turn off sync: view=%v want Local", m.profile.view)
	}
	if got := m.profileHeaderLabel(); got != "P Profile · Local" {
		t.Fatalf("header after Turn off sync = %q", got)
	}

	// Late ProfileSyncedMsg arriving after Turn off sync MUST be ignored (never overwrite local progress).
	lateData := progress.NewData()
	lateData.Earn(progress.GrandRivieraHotel, "amy", 5)
	lateData.RecordBest(progress.GrandRivieraHotel, "amy", 10000)
	_, _ = m.Update(ProfileSyncedMsg{Epoch: staleEpoch, Snapshot: profile.Snapshot{Attached: true, Data: lateData}})
	if _, ok := m.Save.Best(progress.GrandRivieraHotel, "amy"); ok {
		t.Fatal("late ProfileSyncedMsg mutated local Save after Turn off sync")
	}

	// Re-enable via Resume saved code -> Delete online profile -> keeps local ruby save.json progress intact!
	m.profileActivate("profile:desktop-resume-start")
	if m.profile.view != profileViewDesktopResumeConfirm {
		t.Fatalf("view=%v want ResumeConfirm", m.profile.view)
	}
	m.profileActivate("profile:desktop-resume-skip")
	if !ds.DesktopSyncState().SyncEnabled || ds.resumeCalls != 1 {
		t.Fatalf("ResumeDesktop failed: state=%+v calls=%d", ds.DesktopSyncState(), ds.resumeCalls)
	}
	m.profileActivate("profile:manage-start")
	m.profileActivate("profile:delete-start")
	if !strings.Contains(ansi.Strip(m.render().String()), "local save.json stays on this device") {
		t.Fatal("Desktop Delete view missing local save preservation copy")
	}
	_, _ = m.Update(tea.PasteMsg{Content: createdCode})
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.Modal != "" || ds.DesktopSyncState().SyncEnabled || ds.DesktopSyncState().HasSavedCode {
		t.Fatalf("Desktop Delete did not clear online profile/code: modal=%q state=%+v", m.Modal, ds.DesktopSyncState())
	}
	if best, ok := m.Save.Best(progress.GrandRivieraHotel, "ruby"); !ok || best != 9250 {
		t.Fatalf("Desktop Delete wiped local save.json progress: (%d, %v)", best, ok)
	}
}

func TestDesktopOfflineLockAndManualOnlineHighScoresIsolation(t *testing.T) {
	st := newMemProfileStore()

	// 1. OfflineLocked desktop session: header shows Offline, modal blocks all online actions, 0 calls.
	offDS := newFakeDesktopSyncSession(st, true)
	offDS.localCode = "AAAA-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG"
	offDS.state.HasSavedCode = true
	offM := desktopUIModel(t, offDS, "collection", true, nil)
	offM.Config.HighScoresOffline = true

	if got := offM.profileHeaderLabel(); got != "P Profile · Offline" {
		t.Fatalf("offline header = %q, want 'P Profile · Offline'", got)
	}
	sendKey(offM, tea.Key{Code: 'p', Text: "p"})
	if offM.profile.view != profileViewDesktopOffline {
		t.Fatalf("offline Profile view=%v want profileViewDesktopOffline", offM.profile.view)
	}
	offTxt := ansi.Strip(offM.render().String())
	if !strings.Contains(offTxt, "--offline or MR_OFFLINE") || !strings.Contains(offTxt, "View local Save Code") {
		t.Fatalf("offline Profile modal missing expected copy:\n%s", offTxt)
	}
	sendKey(offM, tea.Key{Code: tea.KeyEscape})

	// 2. Normal desktop local mode: Collection screen clearly marks High Scores as Online,
	// and opening Online High Scores NEVER creates a profile or enables sync.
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
	if !strings.Contains(hsFrame, "O N L I N E   H I G H   S C O R E S") || !strings.Contains(hsFrame, "Online read-only") {
		t.Fatalf("High Scores modal missing online read-only labeling:\n%s", hsFrame)
	}
	if localDS.DesktopSyncState().SyncEnabled || localDS.createCalls != 0 || localDS.resumeCalls != 0 || localDS.linkCalls != 0 {
		t.Fatalf("manual High Scores unexpectedly triggered profile/sync: state=%+v creates=%d", localDS.DesktopSyncState(), localDS.createCalls)
	}
}

func TestDesktopReplaceCodeWarningAndLocalStorageErrorCopy(t *testing.T) {
	st := newMemProfileStore()
	ds := newFakeDesktopSyncSession(st, false)
	ds.localCode = "AAAA-BBBB-CCCC-DDDD-EEEE-FFFF-GGGG"
	ds.state.HasSavedCode = true
	ds.state.PendingOutboxImgs = 1

	m := desktopUIModel(t, ds, "collection", true, nil)
	m.resize(100, 35)
	sendKey(m, tea.Key{Code: 'p', Text: "p"})

	// 1. Create new profile warns before replacing an existing local Save Code.
	m.profileActivate("profile:create-start")
	createTxt := ansi.Strip(m.render().String())
	if !strings.Contains(createTxt, "Warning: replaces the saved Save Code") {
		t.Fatalf("Create form missing replace-code warning:\n%s", createTxt)
	}
	sendKey(m, tea.Key{Code: tea.KeyEscape})

	// 2. Link existing code ALSO warns before replacing an existing local Save Code.
	m.profileActivate("profile:enter-start")
	linkTxt := ansi.Strip(m.render().String())
	if !strings.Contains(linkTxt, "Warning: replaces the saved Save Code") {
		t.Fatalf("Link form missing replace-code warning:\n%s", linkTxt)
	}
	// Local storage error displays a clear local-file error message (not "sync server").
	ds.failNextOp = profile.ErrLocalStorage
	m.profile.input = "2222333344445555666677778888"
	m.profileActivate("profile:enter-submit")
	errTxt := ansi.Strip(m.render().String())
	if !strings.Contains(errTxt, "Could not save local sync files") {
		t.Fatalf("local storage error message missing:\n%s", errTxt)
	}
	sendKey(m, tea.Key{Code: tea.KeyEscape})

	// 3. Outbox confirmation on create also warns that confirming replaces local Save Code.
	m.profileActivate("profile:create-start")
	m.profileActivate("profile:create-skip")
	if m.profile.view != profileViewDesktopOutboxConfirm {
		t.Fatalf("expected OutboxConfirm, got %v", m.profile.view)
	}
	obTxt := ansi.Strip(m.render().String())
	if !strings.Contains(obTxt, "Warning: confirming replaces the local Save Code") {
		t.Fatalf("OutboxConfirm missing replace-code warning:\n%s", obTxt)
	}
}

func TestDesktopRotateRecoveryUIEscEnterRetryReopenAndManualConfirm(t *testing.T) {
	st := newMemProfileStore()
	ds := newFakeDesktopSyncSession(st, false)
	now := time.Unix(1750000000, 0).UTC()
	m := desktopUIModel(t, ds, "collection", true, nil)
	m.nowFunc = func() time.Time { return now }
	m.resize(100, 35)

	if _, err := ds.CreateDesktop(context.Background(), "ROTUI", true, false); err != nil {
		t.Fatal("create desktop profile failed")
	}

	// 1. Pre-flight ErrLocalStorage (empty NewSaveCode) stays on Manage with clear non-changed copy.
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	m.profileActivate("profile:manage-start")
	ds.failNextOp = profile.ErrLocalStorage
	m.profileActivate("profile:rotate-start")
	if m.profile.view != profileViewManage {
		t.Fatalf("pre-flight rotate failure left Manage: view=%v", m.profile.view)
	}
	if !strings.Contains(ansi.Strip(m.render().String()), "Current Save Code unchanged.") {
		t.Fatal("pre-flight rotate error did not reassure player that current code is unchanged")
	}

	// 2. Post-response local save failure opens SAVE YOUR NEW CODE NOW with copy, retry, and manual confirm.
	ds.failNextRotateLocal = true
	m.profileActivate("profile:rotate-start")
	if m.profile.view != profileViewRotateReveal || m.profile.rotateToken != "rotate-unsaved" {
		t.Fatalf("post-response rotate failure did not open recovery view: view=%v tok=%q", m.profile.view, m.profile.rotateToken)
	}
	newCode := m.profile.revealedCode
	if newCode == "" {
		t.Fatal("recovery view missing replacement Save Code")
	}
	recTxt := ansi.Strip(m.render().String())
	for _, want := range []string{"SAVE YOUR NEW CODE NOW", newCode, "old code is invalid", "Copy to clipboard", "Retry local save", "I saved it manually"} {
		if !strings.Contains(recTxt, want) {
			t.Fatalf("recovery view missing expected element %q", want)
		}
	}

	// Immediate repeated/buffered Enter MUST NOT dismiss or copy prematurely.
	_, repCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
	_, bufCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if m.profile.view != profileViewRotateReveal || len(collectOSC52Clipboard(repCmd)) != 0 || len(collectOSC52Clipboard(bufCmd)) != 0 {
		t.Fatal("buffered/repeated Enter bypassed recovery reveal guard")
	}

	// Esc MUST NOT dismiss the modal or wipe revealedCode!
	sendKey(m, tea.Key{Code: tea.KeyEscape})
	if m.Modal != "profile" || m.profile.view != profileViewRotateReveal || m.profile.revealedCode != newCode {
		t.Fatal("Esc dismissed unsaved rotated code")
	}

	// After quiet gap, Enter on default focus (Copy to clipboard) copies exact code without dismissing.
	now = now.Add(300 * time.Millisecond)
	_, copyCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if got := collectOSC52Clipboard(copyCmd); len(got) != 1 || got[0] != newCode {
		t.Fatal("Copy to clipboard did not emit exact replacement Save Code")
	}
	if m.profile.view != profileViewRotateReveal || m.profile.revealedCode != newCode {
		t.Fatal("Copy to clipboard unexpectedly dismissed recovery view")
	}

	// Even if modal were somehow reopened from header/menu, RotateSavePending restores recovery view immediately.
	m.Modal = ""
	if got := m.profileHeaderLabel(); got != "P Profile · Save new code" {
		t.Fatalf("pending rotate header = %q, want 'P Profile · Save new code'", got)
	}
	m.openProfile()
	if m.Modal != "profile" || m.profile.view != profileViewRotateReveal || m.profile.revealedCode != newCode {
		t.Fatal("reopening Profile did not restore unsaved rotated code recovery view")
	}

	// Failed Retry local save stays in rotate-unsaved and NEVER reports success.
	ds.failNextRetrySave = profile.ErrLocalStorage
	m.profileActivate("profile:rotate-retry-save")
	if m.profile.rotateToken != "rotate-unsaved" || ds.rotateRetryCalls != 1 {
		t.Fatalf("failed retry left recovery state: tok=%q calls=%d", m.profile.rotateToken, ds.rotateRetryCalls)
	}
	if strings.Contains(ansi.Strip(m.render().String()), "Saved locally on this device.") {
		t.Fatal("failed Retry local save falsely reported success")
	}

	// Successful Retry local save reports success and transitions to normal rotated confirmation.
	m.profileActivate("profile:rotate-retry-save")
	if m.profile.rotateToken != "rotated" || ds.rotateRetryCalls != 2 || ds.DesktopSyncState().RotateSavePending {
		t.Fatalf("successful retry did not clear pending state: tok=%q calls=%d pending=%v", m.profile.rotateToken, ds.rotateRetryCalls, ds.DesktopSyncState().RotateSavePending)
	}
	if !strings.Contains(ansi.Strip(m.render().String()), "Saved locally on this device.") {
		t.Fatal("successful retry missing confirmation message")
	}
	m.profileActivate("profile:rotate-confirm")
	if m.profile.view != profileViewManage || m.profile.revealedCode != "" {
		t.Fatal("I've saved it did not return cleanly to Manage and wipe code")
	}

	// 3. Two-step manual backup confirmation flow: Esc from confirm backs out safely; explicit Confirm completes!
	ds.failNextRotateLocal = true
	m.profileActivate("profile:rotate-start")
	manualCode := m.profile.revealedCode
	now = now.Add(300 * time.Millisecond)
	m.profileActivate("profile:rotate-manual-start")
	if !m.profile.rotateManualConfirm || m.profile.revealedCode != manualCode {
		t.Fatal("I saved it manually did not enter two-step confirm while keeping code visible")
	}
	// Esc cancels only the sub-confirmation, keeping code visible!
	sendKey(m, tea.Key{Code: tea.KeyEscape})
	if m.profile.rotateManualConfirm || m.profile.view != profileViewRotateReveal || m.profile.revealedCode != manualCode {
		t.Fatal("Esc from manual-confirm sub-step lost replacement code")
	}
	// Re-enter manual confirm and explicitly confirm.
	m.profileActivate("profile:rotate-manual-start")
	m.profileActivate("profile:rotate-manual-confirm")
	if ds.rotateManualCalls != 1 || m.profile.view != profileViewDesktopLocal || m.profile.revealedCode != "" || ds.DesktopSyncState().RotateSavePending {
		t.Fatalf("manual backup confirm failed: calls=%d view=%v pending=%v", ds.rotateManualCalls, m.profile.view, ds.DesktopSyncState().RotateSavePending)
	}
}

func TestDesktopRotateServerErrorUIAlignment(t *testing.T) {
	st := newMemProfileStore()
	ds := newFakeDesktopSyncSession(st, false)
	if _, err := ds.CreateDesktop(context.Background(), "SRVUI", true, false); err != nil {
		t.Fatal(err)
	}

	m := desktopUIModel(t, ds, "collection", true, nil)
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	m.profileActivate("profile:manage-start")

	// 1. Definite rejection (429) after pre-POST disarm turns Remember off:
	// stays in Manage, visibly flips toggle to Off, and tells the player clearly.
	ds.failNextOp = profile.ErrRateLimited
	ds.failNextRotateDisarmRemember = true
	m.profileActivate("profile:rotate-start")
	if m.profile.view != profileViewManage {
		t.Fatalf("rate-limited rotate left Manage: view=%v", m.profile.view)
	}
	txt429 := ansi.Strip(m.render().String())
	if !strings.Contains(txt429, "Remember on launch: Off") {
		t.Fatal("Manage UI did not show Remember on launch: Off after disarm")
	}
	if !strings.Contains(txt429, "Too many attempts. Remember on launch turned off.") {
		t.Fatal("Manage UI missing explicit Remember-turned-off message on 429")
	}

	// 2. Uncertain server outcome pauses sync: transitions cleanly to Local mode
	// with full untruncated safety message at 100x35.
	ds.state.Remembered = true
	ds.failNextOp = profile.ErrStorageUnavailable
	ds.failNextRotatePauseSync = true
	m.profileActivate("profile:rotate-start")
	if m.profile.view != profileViewDesktopLocal {
		t.Fatalf("uncertain rotate error did not transition to Local mode: view=%v", m.profile.view)
	}
	txt503 := ansi.Strip(m.render().String())
	if !strings.Contains(txt503, "Code replace failed (status uncertain). Sync paused for safety.") {
		t.Fatal("Local mode UI missing untruncated uncertain-status safety message")
	}

	// 3. 401 Code not recognized pauses sync: transitions to Local mode with accurate message.
	ds.state.SyncEnabled = true
	ds.state.Remembered = true
	m.profile.view = profileViewManage
	ds.failNextOp = profile.ErrCodeNotRecognized
	ds.failNextRotatePauseSync = true
	m.profileActivate("profile:rotate-start")
	if m.profile.view != profileViewDesktopLocal {
		t.Fatalf("401 rotate error did not transition to Local mode: view=%v", m.profile.view)
	}
	txt401 := ansi.Strip(m.render().String())
	if !strings.Contains(txt401, "Current Save Code was not recognized. Sync paused.") {
		t.Fatal("Local mode UI missing accurate 401 sync-paused message")
	}
}
