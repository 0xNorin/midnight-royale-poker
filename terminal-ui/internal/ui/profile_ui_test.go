package ui

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/profile"
	"midnight-royale/internal/progress"
)

// memProfileStore is a clean in-memory profile.Provider used by UI tests so
// internal/ui tests remain 100% independent of SQLite.
type memProfileStore struct {
	available     bool
	retentionDays int
	profiles      map[[32]byte]*memProfileRecord
	reservations  *profile.Reservations
	limiter       *profile.Limiter
}

type memProfileRecord struct {
	id         string
	digest     [32]byte
	nickname   string
	public     bool
	data       progress.Data
	lastCol    string
	lastChar   string
	runs       []profile.RunEvent
	lastActive time.Time
}

func newMemProfileStore() *memProfileStore {
	return &memProfileStore{
		available:     true,
		retentionDays: profile.DefaultRetentionDays,
		profiles:      make(map[[32]byte]*memProfileRecord),
		reservations:  profile.NewReservations(),
		limiter:       profile.NewLimiter(profile.DefaultLimiterConfig()),
	}
}

func (st *memProfileStore) NewSession(ip string) profile.Session {
	return &memProfileSession{
		store:   st,
		sessID:  newRunID(),
		ip:      ip,
		journal: profile.NewGuestJournal(profile.DefaultMaxGuestWins),
	}
}

type memProfileSession struct {
	store              *memProfileStore
	sessID             string
	ip                 string
	journal            *profile.GuestJournal
	rec                *memProfileRecord
	pendingMerge       *memProfileRecord
	pendingToken       string
	pendingCode        string
	pendingRotate      [32]byte
	pendingRotTok      string
	canRevealLocalCode bool
	localCode          string
	immediateRotate    bool
	failNextRecord     error
}

func (s *memProfileSession) Available() bool                { return s.store.available }
func (s *memProfileSession) Attached() bool                 { return s.rec != nil }
func (s *memProfileSession) RetentionDays() int             { return s.store.retentionDays }
func (s *memProfileSession) GuestStats() profile.GuestStats { return s.journal.Stats() }
func (s *memProfileSession) Snapshot() profile.Snapshot {
	if s.rec == nil {
		return profile.Snapshot{
			Data:               progress.NewData(),
			RetentionDays:      s.store.retentionDays,
			CanRevealLocalCode: s.localCode != "",
		}
	}
	return profile.Snapshot{
		Attached:           true,
		Nickname:           s.rec.nickname,
		Public:             s.rec.public,
		CanRevealLocalCode: s.localCode != "" || s.canRevealLocalCode,
		Data:               s.rec.data,
		LastCollectionID:   s.rec.lastCol,
		LastCharacterID:    s.rec.lastChar,
		RetentionDays:      s.store.retentionDays,
	}.Clone()
}

func (s *memProfileSession) Create(_ context.Context, rawNick string) (profile.CreateResult, error) {
	if !s.store.available {
		return profile.CreateResult{}, profile.ErrStorageUnavailable
	}
	nick, err := profile.NormalizeNickname(rawNick)
	if err != nil {
		return profile.CreateResult{}, err
	}
	_, formatted, digest, err := profile.GenerateCode(nil)
	if err != nil {
		return profile.CreateResult{}, err
	}
	rec := &memProfileRecord{
		id:         newRunID(),
		digest:     digest,
		nickname:   nick,
		public:     nick != "",
		data:       progress.NewData(),
		lastActive: time.Now().UTC(),
	}
	imgs, runs := s.journal.Snapshot()
	for _, img := range imgs {
		rec.data.Earn(img.CollectionID, img.CharacterID, img.Image)
		rec.lastCol, rec.lastChar = img.CollectionID, img.CharacterID
	}
	for _, r := range runs {
		sc, err := r.ValidateAndScore()
		if err != nil {
			return profile.CreateResult{}, err
		}
		rec.data.Earn(r.CollectionID, r.CharacterID, progress.FinalArtworkImage)
		rec.data.RecordBest(r.CollectionID, r.CharacterID, sc)
		rec.runs = append(rec.runs, r)
		rec.lastCol, rec.lastChar = r.CollectionID, r.CharacterID
	}
	s.store.profiles[digest] = rec
	s.store.reservations.TryAcquire(rec.id, s.sessID)
	s.rec = rec
	s.localCode = formatted
	s.journal.Clear()
	return profile.CreateResult{SaveCode: formatted, Snapshot: s.Snapshot()}, nil
}

func (s *memProfileSession) PrepareRestore(_ context.Context, rawCode string) (profile.RestoreChallenge, error) {
	if !s.store.available {
		return profile.RestoreChallenge{}, profile.ErrStorageUnavailable
	}
	if err := s.store.limiter.AllowVerify(s.sessID, s.ip); err != nil {
		return profile.RestoreChallenge{}, err
	}
	norm, formatted, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return profile.RestoreChallenge{}, err
	}
	digest, err := profile.HashCode(norm)
	if err != nil {
		return profile.RestoreChallenge{}, err
	}
	rec, ok := s.store.profiles[digest]
	if !ok {
		s.store.limiter.RecordVerifyFailure(s.sessID, s.ip)
		return profile.RestoreChallenge{}, profile.ErrCodeNotRecognized
	}
	if !s.store.reservations.TryAcquire(rec.id, s.sessID) {
		return profile.RestoreChallenge{}, profile.ErrProfileInUse
	}
	stats := s.journal.Stats()
	if stats.HasRewards {
		s.pendingMerge = rec
		s.pendingToken = newRunID()
		s.pendingCode = formatted
		return profile.RestoreChallenge{
			Token:       s.pendingToken,
			Nickname:    rec.nickname,
			NeedsMerge:  true,
			GuestWins:   stats.Wins,
			GuestImages: stats.Images,
		}, nil
	}
	s.rec = rec
	s.localCode = formatted
	return profile.RestoreChallenge{Nickname: rec.nickname, Snapshot: s.Snapshot()}, nil
}

func (s *memProfileSession) SwitchCode(_ context.Context, rawCode string) (profile.Snapshot, error) {
	if !s.store.available {
		return profile.Snapshot{}, profile.ErrStorageUnavailable
	}
	norm, formatted, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return profile.Snapshot{}, err
	}
	digest, err := profile.HashCode(norm)
	if err != nil {
		return profile.Snapshot{}, err
	}
	rec, ok := s.store.profiles[digest]
	if !ok {
		return profile.Snapshot{}, profile.ErrCodeNotRecognized
	}
	if s.rec != nil && s.rec.id == rec.id {
		s.localCode = formatted
		return s.Snapshot(), nil
	}
	if !s.store.reservations.TryAcquire(rec.id, s.sessID) {
		return profile.Snapshot{}, profile.ErrProfileInUse
	}
	if s.rec != nil {
		s.store.reservations.Release(s.rec.id, s.sessID)
	}
	s.rec = rec
	s.localCode = formatted
	s.journal.Clear()
	return s.Snapshot(), nil
}

func (s *memProfileSession) ConfirmRestore(_ context.Context, token string) (profile.Snapshot, error) {
	if s.pendingMerge == nil || token != s.pendingToken {
		return profile.Snapshot{}, profile.ErrInvalidOperation
	}
	rec := s.pendingMerge
	imgs, runs := s.journal.Snapshot()
	for _, img := range imgs {
		rec.data.Earn(img.CollectionID, img.CharacterID, img.Image)
		rec.lastCol, rec.lastChar = img.CollectionID, img.CharacterID
	}
	for _, r := range runs {
		sc, err := r.ValidateAndScore()
		if err != nil {
			return profile.Snapshot{}, err
		}
		rec.data.Earn(r.CollectionID, r.CharacterID, progress.FinalArtworkImage)
		rec.data.RecordBest(r.CollectionID, r.CharacterID, sc)
		rec.runs = append(rec.runs, r)
		rec.lastCol, rec.lastChar = r.CollectionID, r.CharacterID
	}
	s.rec = rec
	s.localCode = s.pendingCode
	s.pendingMerge = nil
	s.pendingToken = ""
	s.pendingCode = ""
	s.journal.Clear()
	return s.Snapshot(), nil
}

func (s *memProfileSession) CancelRestore(_ context.Context, token string) error {
	if s.pendingMerge == nil {
		return nil
	}
	if token != "" && token != s.pendingToken {
		return profile.ErrInvalidOperation
	}
	s.store.reservations.Release(s.pendingMerge.id, s.sessID)
	s.pendingMerge = nil
	s.pendingToken = ""
	s.pendingCode = ""
	return nil
}

func (s *memProfileSession) RecordImage(_ context.Context, ev profile.ImageEvent) error {
	if s.failNextRecord != nil {
		err := s.failNextRecord
		s.failNextRecord = nil
		return err
	}
	if s.rec == nil {
		return s.journal.AddImage(ev)
	}
	s.rec.data.Earn(ev.CollectionID, ev.CharacterID, ev.Image)
	s.rec.lastCol, s.rec.lastChar = ev.CollectionID, ev.CharacterID
	return nil
}

func (s *memProfileSession) RecordRun(_ context.Context, ev profile.RunEvent) error {
	if s.failNextRecord != nil {
		err := s.failNextRecord
		s.failNextRecord = nil
		return err
	}
	if s.rec == nil {
		return s.journal.AddRun(ev)
	}
	sc, err := ev.ValidateAndScore()
	if err != nil {
		return err
	}
	s.rec.data.Earn(ev.CollectionID, ev.CharacterID, progress.FinalArtworkImage)
	s.rec.data.RecordBest(ev.CollectionID, ev.CharacterID, sc)
	s.rec.runs = append(s.rec.runs, ev)
	s.rec.lastCol, s.rec.lastChar = ev.CollectionID, ev.CharacterID
	return nil
}

func (s *memProfileSession) Rename(_ context.Context, rawNick string) (profile.Snapshot, error) {
	if s.rec == nil {
		return profile.Snapshot{}, profile.ErrNotAttached
	}
	nick, err := profile.NormalizeNickname(rawNick)
	if err != nil {
		return profile.Snapshot{}, err
	}
	s.rec.nickname = nick
	return s.Snapshot(), nil
}

func (s *memProfileSession) SetVisibility(_ context.Context, public bool) (profile.Snapshot, error) {
	if s.rec == nil {
		return profile.Snapshot{}, profile.ErrNotAttached
	}
	s.rec.public = public
	return s.Snapshot(), nil
}

func (s *memProfileSession) LocalSaveCode() string { return s.localCode }

func (s *memProfileSession) BeginRotateCode(_ context.Context) (profile.RotateChallenge, error) {
	if s.rec == nil {
		return profile.RotateChallenge{}, profile.ErrNotAttached
	}
	_, formatted, digest, err := profile.GenerateCode(nil)
	if err != nil {
		return profile.RotateChallenge{}, err
	}
	if s.immediateRotate {
		delete(s.store.profiles, s.rec.digest)
		s.rec.digest = digest
		s.store.profiles[s.rec.digest] = s.rec
		s.localCode = formatted
		return profile.RotateChallenge{Token: "rotated", NewSaveCode: formatted}, nil
	}
	s.pendingRotate = digest
	s.pendingRotTok = newRunID()
	return profile.RotateChallenge{Token: s.pendingRotTok, NewSaveCode: formatted}, nil
}

func (s *memProfileSession) ConfirmRotateCode(_ context.Context, token string) error {
	if s.immediateRotate && token == "rotated" {
		return nil
	}
	if s.rec == nil || token != s.pendingRotTok {
		return profile.ErrInvalidOperation
	}
	delete(s.store.profiles, s.rec.digest)
	s.rec.digest = s.pendingRotate
	s.store.profiles[s.rec.digest] = s.rec
	s.pendingRotTok = ""
	return nil
}

func (s *memProfileSession) CancelRotateCode(_ context.Context, token string) error {
	if token != "" && token != s.pendingRotTok {
		return profile.ErrInvalidOperation
	}
	s.pendingRotTok = ""
	return nil
}

func (s *memProfileSession) Delete(_ context.Context, rawCode string) error {
	if s.rec == nil {
		return profile.ErrNotAttached
	}
	norm, _, err := profile.NormalizeCode(rawCode)
	if err != nil {
		return err
	}
	digest, err := profile.HashCode(norm)
	if err != nil {
		return err
	}
	if digest != s.rec.digest {
		return profile.ErrCodeNotRecognized
	}
	delete(s.store.profiles, s.rec.digest)
	s.store.reservations.Release(s.rec.id, s.sessID)
	s.rec = nil
	s.localCode = ""
	s.journal.Clear()
	return nil
}

func (s *memProfileSession) ListRuns(context.Context, int, time.Time, string) (profile.RunHistoryPage, error) {
	return profile.RunHistoryPage{}, nil
}

func (s *memProfileSession) Close() error {
	if s.rec != nil {
		s.store.reservations.Release(s.rec.id, s.sessID)
		s.rec = nil
	}
	if s.pendingMerge != nil {
		s.store.reservations.Release(s.pendingMerge.id, s.sessID)
		s.pendingMerge = nil
	}
	s.localCode = ""
	s.journal.Clear()
	return nil
}

func profileUIModel(t *testing.T, sess profile.Session, screen string) *Model {
	t.Helper()
	now := time.Unix(1750000000, 0).UTC()
	m := New(Config{
		Screen:               screen,
		DisableSave:          true,
		Hosted:               true,
		ReducedMotion:        true,
		AdultContentAccepted: true,
		Profile:              sess,
	}, fixture().Assets)
	m.nowFunc = func() time.Time { return now }
	m.resize(104, 40)
	return m
}

func sendKey(m *Model, k tea.Key) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg(k))
	return cmd
}

func typeText(m *Model, s string) {
	for _, r := range s {
		sendKey(m, tea.Key{Code: r, Text: string(r)})
	}
}

func TestProfileHeaderPlacementTabOrderMouseAndEscRestore(t *testing.T) {
	st := newMemProfileStore()

	for _, sz := range [][2]int{{100, 35}, {104, 40}, {140, 50}} {
		m := profileUIModel(t, st.NewSession("10.0.0.1"), "collection")
		m.resize(sz[0], sz[1])

		c := m.render()
		row0 := ansi.Strip(c.lines()[0])
		if !strings.Contains(row0, "MIDNIGHT ROYALE") || !strings.Contains(row0, "P Profile · Guest") {
			t.Fatalf("%dx%d row 0 = %q, want title and Profile control", sz[0], sz[1], row0)
		}

		if m.CollectionProfileFocus || m.CollectionHighScoresFocus {
			t.Fatal("Collection focus flags should default false")
		}
		sendKey(m, tea.Key{Code: tea.KeyTab})
		if !m.CollectionHighScoresFocus || m.CollectionProfileFocus {
			t.Fatal("first Tab on collection did not focus High Scores")
		}
		sendKey(m, tea.Key{Code: tea.KeyTab})
		if !m.CollectionProfileFocus || m.CollectionHighScoresFocus {
			t.Fatal("second Tab on collection did not focus Profile")
		}
		sendKey(m, tea.Key{Code: tea.KeyTab})
		if m.CollectionProfileFocus || m.CollectionHighScoresFocus {
			t.Fatal("third Tab on collection did not return focus to artwork")
		}

		// One keystroke 'p' opens Profile directly onto the single Nickname start view.
		sendKey(m, tea.Key{Code: 'p', Text: "p"})
		if m.Modal != "profile" || m.profile.view != profileViewStart {
			t.Fatalf("P from collection: modal=%q view=%v", m.Modal, m.profile.view)
		}
		mc := m.render()
		for _, h := range mc.Hits {
			if h.ID == "profile" {
				t.Fatal("header profile hit leaked through modal")
			}
		}
		sendKey(m, tea.Key{Code: tea.KeyEscape})
		if m.Modal != "" || m.Screen != "collection" || m.CollectionProfileFocus {
			t.Fatalf("Esc did not restore collection: modal=%q screen=%q focus=%v", m.Modal, m.Screen, m.CollectionProfileFocus)
		}

		sendKey(m, tea.Key{Code: tea.KeyEnter})
		if m.Screen != "select" {
			t.Fatalf("Enter on collection = %q, want select", m.Screen)
		}
		sendKey(m, tea.Key{Code: tea.KeyRight})
		sendKey(m, tea.Key{Code: tea.KeyRight})
		if m.Selected != 2 {
			t.Fatalf("Selected = %d, want 2", m.Selected)
		}
		for wantFocus := 1; wantFocus <= len(m.selectButtons())+1; wantFocus++ {
			sendKey(m, tea.Key{Code: tea.KeyTab})
			if m.SelectFocus != wantFocus {
				t.Fatalf("Tab step: SelectFocus=%d want %d", m.SelectFocus, wantFocus)
			}
		}
		sendKey(m, tea.Key{Code: tea.KeyEnter})
		if m.Modal != "profile" {
			t.Fatal("Enter on focused Profile button in select did not open Profile")
		}
		sendKey(m, tea.Key{Code: tea.KeyEscape})
		if m.Modal != "" || m.Screen != "select" || m.Selected != 2 || m.SelectFocus != m.selectProfileFocus() {
			t.Fatalf("Esc did not restore select state: modal=%q screen=%q sel=%d focus=%d", m.Modal, m.Screen, m.Selected, m.SelectFocus)
		}

		sc := m.render()
		var profHit Hit
		for _, h := range sc.Hits {
			if h.ID == "profile" {
				profHit = h
				break
			}
		}
		if profHit.W == 0 {
			t.Fatal("missing mouse hit for header profile button")
		}
		_, _ = m.Update(tea.MouseClickMsg{X: profHit.X + 1, Y: profHit.Y, Button: tea.MouseLeft})
		if m.Modal != "profile" {
			t.Fatal("mouse click on header Profile button did not open Profile")
		}
		sendKey(m, tea.Key{Code: tea.KeyEscape})
	}
}

func TestProfileOneStepCreateReadySummaryToggleAndSwitch(t *testing.T) {
	st := newMemProfileStore()
	now := time.Unix(1750000000, 0).UTC()
	m := profileUIModel(t, st.NewSession("10.0.0.1"), "collection")
	m.nowFunc = func() time.Time { return now }

	// Seed a second profile to verify Switch Profile later.
	other := st.NewSession("10.0.0.9")
	otherRes, err := other.Create(context.Background(), "ACE")
	if err != nil {
		t.Fatal(err)
	}
	_ = other.Close()

	// 1. Open Profile -> directly focused on Nickname input!
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	if m.profile.view != profileViewStart {
		t.Fatalf("view = %v, want profileViewStart", m.profile.view)
	}
	startFrame := ansi.Strip(m.render().String())
	if !strings.Contains(startFrame, "High Scores") || !strings.Contains(startFrame, "Create Profile") {
		t.Fatalf("start view missing expected copy:\n%s", startFrame)
	}

	// Typing 'q' inside nickname MUST type 'Q', NEVER quit the game!
	typeText(m, "q")
	if m.Screen == exitScreen || m.QuitRequested || m.profile.input != "Q" {
		t.Fatalf("typing 'q' failed: screen=%q input=%q", m.Screen, m.profile.input)
	}
	sendKey(m, tea.Key{Code: tea.KeyBackspace})
	// Invalid ANSI paste rejected cleanly.
	_, _ = m.Update(tea.PasteMsg{Content: "\x1b[31mBAD"})
	if m.profile.input != "" || m.profile.errMsg == "" {
		t.Fatalf("ANSI escape paste not rejected: input=%q err=%q", m.profile.input, m.profile.errMsg)
	}
	// Empty Enter requires a nickname.
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.profile.view != profileViewStart || m.profile.errMsg == "" {
		t.Fatalf("empty create did not prompt for nickname: view=%v err=%q", m.profile.view, m.profile.errMsg)
	}

	// Type NORIN and press Enter -> instant Profile Ready with 16-char ID + SSH Login!
	_, _ = m.Update(tea.PasteMsg{Content: "norin"})
	if m.profile.input != "NORIN" {
		t.Fatalf("nickname = %q, want NORIN", m.profile.input)
	}
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.profile.view != profileViewReady || !m.profile.fromCreate {
		t.Fatalf("view = %v fromCreate=%v, want profileViewReady (err=%q)", m.profile.view, m.profile.fromCreate, m.profile.errMsg)
	}
	id := m.profile.revealedCode
	if len(id) != profile.CodeSymbols {
		t.Fatalf("Profile ID len=%d (%q), want %d", len(id), id, profile.CodeSymbols)
	}
	wantSSH := "ssh " + id + "@play.0xnorin.app"
	readyFrame := ansi.Strip(m.render().String())
	for _, want := range []string{"P R O F I L E   R E A D Y", id, wantSSH, "Copy SSH", "Copy ID", "Done"} {
		if !strings.Contains(readyFrame, want) {
			t.Fatalf("Ready screen missing %q:\n%s", want, readyFrame)
		}
	}
	if !m.Profile.Snapshot().Public {
		t.Fatal("newly created profile with nickname must default to Public high scores")
	}

	// Buffered/repeated Enter and Esc must not accidentally dismiss Ready.
	_, repCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
	_, bufCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if m.profile.view != profileViewReady || len(collectOSC52Clipboard(repCmd)) != 0 || len(collectOSC52Clipboard(bufCmd)) != 0 {
		t.Fatal("buffered/repeated Enter bypassed Ready guard")
	}
	sendKey(m, tea.Key{Code: tea.KeyEscape})
	if m.profile.view != profileViewReady {
		t.Fatal("Esc prematurely dismissed newly created Profile Ready screen")
	}

	// After quiet gap: Enter copies SSH login; Tab + Enter copies Profile ID; Tab + Enter closes!
	now = now.Add(300 * time.Millisecond)
	_, sshCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if got := collectOSC52Clipboard(sshCmd); len(got) != 1 || got[0] != wantSSH {
		t.Fatalf("Copy SSH OSC 52 = %q, want [%q]", got, wantSSH)
	}
	sendKey(m, tea.Key{Code: tea.KeyTab})
	_, idCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if got := collectOSC52Clipboard(idCmd); len(got) != 1 || got[0] != id {
		t.Fatalf("Copy ID OSC 52 = %q, want [%q]", got, id)
	}
	sendKey(m, tea.Key{Code: tea.KeyTab})
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // Done -> closes straight back to game!
	if m.Modal != "" {
		t.Fatalf("Done did not close modal: modal=%q", m.Modal)
	}
	if got := m.profileHeaderLabel(); got != "P Profile · NORIN" {
		t.Fatalf("header after create = %q, want 'P Profile · NORIN'", got)
	}

	// 2. Reopen Profile -> Summary masks ID by default, exposes direct toggles, and has NO Delete button!
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	if m.profile.view != profileViewSummary {
		t.Fatalf("reopen view=%v, want Summary", m.profile.view)
	}
	sumFrame := ansi.Strip(m.render().String())
	if strings.Contains(sumFrame, id) {
		t.Fatalf("Summary must mask Profile ID by default:\n%s", sumFrame)
	}
	if strings.Contains(sumFrame, "Delete") {
		t.Fatalf("Summary must not show Delete option:\n%s", sumFrame)
	}
	for _, want := range []string{"NORIN", "ssh ••••@play.0xnorin.app", "High scores: Public", "Copy SSH", "Show ID", "Switch Profile"} {
		if !strings.Contains(sumFrame, want) {
			t.Fatalf("Summary missing %q:\n%s", want, sumFrame)
		}
	}

	// Toggle Public -> Private directly from Summary.
	m.profileActivate("profile:toggle-visibility")
	if m.Profile.Snapshot().Public {
		t.Fatal("visibility toggle did not switch Public -> Private")
	}

	// Show ID reveals both fields and Esc wipes cleanly back to Summary.
	m.profileActivate("profile:show-id")
	if m.profile.view != profileViewReady || m.profile.fromCreate {
		t.Fatalf("Show ID view=%v fromCreate=%v", m.profile.view, m.profile.fromCreate)
	}
	if !strings.Contains(ansi.Strip(m.render().String()), wantSSH) {
		t.Fatal("Show ID view missing SSH login command")
	}
	sendKey(m, tea.Key{Code: tea.KeyEscape})
	if m.profile.view != profileViewSummary || m.profile.revealedCode != "" {
		t.Fatalf("Esc from Show ID failed: view=%v revealed=%q", m.profile.view, m.profile.revealedCode)
	}

	// 3. Switch Profile by pasting the full SSH command ("ssh <id>@play.0xnorin.app")!
	m.profileActivate("profile:enter-start")
	if m.profile.view != profileViewEnterID {
		t.Fatalf("Switch Profile view=%v want profileViewEnterID", m.profile.view)
	}
	_, _ = m.Update(tea.PasteMsg{Content: "ssh " + otherRes.SaveCode + "@play.0xnorin.app"})
	enterFrame := ansi.Strip(m.render().String())
	if strings.Contains(enterFrame, otherRes.SaveCode[:6]) || !strings.Contains(enterFrame, "****************") {
		t.Fatalf("Enter Profile ID was not masked properly:\n%s", enterFrame)
	}
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.Modal != "" || m.profileBanner != "Welcome back, ACE" || m.Profile.Snapshot().Nickname != "ACE" {
		t.Fatalf("Switch Profile failed: modal=%q banner=%q nick=%q", m.Modal, m.profileBanner, m.Profile.Snapshot().Nickname)
	}
}

func TestProfileEnterIDMaskingMergeCancelAndCtrlC(t *testing.T) {
	st := newMemProfileStore()
	ctx := context.Background()

	sOwner := st.NewSession("10.0.0.1")
	created, err := sOwner.Create(ctx, "NOVA_7")
	if err != nil {
		t.Fatal(err)
	}
	_ = sOwner.RecordRun(ctx, profile.RunEvent{
		RunID: newRunID(), CollectionID: progress.GrandRivieraHotel, CharacterID: "amy",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 2, CompletedAt: time.Now().UTC(),
	})
	_ = sOwner.Close()

	guestSess := st.NewSession("10.0.0.2")
	_ = guestSess.RecordRun(ctx, profile.RunEvent{
		RunID: newRunID(), CollectionID: progress.GrandRivieraHotel, CharacterID: "chloe",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 4, CompletedAt: time.Now().UTC(),
	})

	m := profileUIModel(t, guestSess, "select")
	m.Config.ASCII = true
	if got := m.profileHeaderLabel(); got != "P Profile - Guest" {
		t.Fatalf("ASCII header label = %q, want 'P Profile - Guest'", got)
	}

	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	m.profileActivate("profile:enter-start")
	if m.profile.view != profileViewEnterID {
		t.Fatalf("view=%v want profileViewEnterID", m.profile.view)
	}

	// Reject multi-line and overlong paste cleanly.
	_, _ = m.Update(tea.PasteMsg{Content: created.SaveCode + "\n"})
	if m.profile.view != profileViewEnterID || m.profile.input != "" || m.profile.errMsg == "" {
		t.Fatalf("multi-line paste not rejected: view=%v input=%q err=%q", m.profile.view, m.profile.input, m.profile.errMsg)
	}
	_, _ = m.Update(tea.PasteMsg{Content: strings.Repeat("A", 129)})
	if m.profile.input != "" || m.profile.errMsg == "" {
		t.Fatal("overlong paste not rejected")
	}

	// Blur wipes masked input.
	_, _ = m.Update(tea.PasteMsg{Content: created.SaveCode})
	_, _ = m.Update(tea.BlurMsg{})
	if m.profile.input != "" {
		t.Fatal("BlurMsg did not clear sensitive Profile ID input")
	}

	// Valid paste -> Merge Confirm -> Cancel preserves guest state -> Retry -> Add & Continue merges both!
	_, _ = m.Update(tea.PasteMsg{Content: created.SaveCode})
	m.resize(100, 35)
	_ = m.render().String()
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.profile.view != profileViewMergeConfirm {
		t.Fatalf("view=%v want MergeConfirm (err=%q)", m.profile.view, m.profile.errMsg)
	}
	if !strings.Contains(ansi.Strip(m.render().String()), "Add this session's progress to NOVA_7?") {
		t.Fatal("merge prompt wording mismatch")
	}
	m.profileActivate("profile:merge-cancel")
	if m.profile.view != profileViewStart || m.Profile.Attached() || !m.Profile.GuestStats().HasRewards {
		t.Fatalf("Cancel merge altered guest state: view=%v attached=%v", m.profile.view, m.Profile.Attached())
	}

	m.profileActivate("profile:enter-start")
	_, _ = m.Update(tea.PasteMsg{Content: created.SaveCode})
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // Add & Continue
	if m.Modal != "" || !m.Profile.Attached() || m.profileBanner != "Welcome back, NOVA_7" {
		t.Fatalf("merge confirm failed: modal=%q attached=%v banner=%q", m.Modal, m.Profile.Attached(), m.profileBanner)
	}
	if best, ok := m.Save.Best(progress.GrandRivieraHotel, "amy"); !ok || best != 9500 {
		t.Fatalf("merged amy best = (%d, %v), want (9500, true)", best, ok)
	}
	if best, ok := m.Save.Best(progress.GrandRivieraHotel, "chloe"); !ok || best != 9000 {
		t.Fatalf("merged chloe best = (%d, %v), want (9000, true)", best, ok)
	}

	// Stale async reply with old generation MUST be ignored.
	called := false
	_, _ = m.Update(profileOpResultMsg{Gen: m.profileOpGen - 1, Fn: func(*Model) { called = true }})
	if called {
		t.Fatal("stale profileOpResultMsg executed")
	}

	// Ctrl+C still quits even when Profile text input is focused.
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	m.profileActivate("profile:nickname-start")
	sendKey(m, tea.Key{Code: 'c', Mod: tea.ModCtrl})
	if m.Screen != exitScreen {
		t.Fatalf("Ctrl+C in Profile text input did not open exit screen: screen=%q", m.Screen)
	}
}

func TestGuestFirstVictoryHintPendingSaveRetryAndUnavailableUI(t *testing.T) {
	// 1. Unavailable provider displays "Saves unavailable · Guest only".
	unavail := profileUIModel(t, profile.NewUnavailableProvider(365).NewSession("10.0.0.1"), "collection")
	if got := unavail.profileHeaderLabel(); got != "Saves unavailable · Guest only" {
		t.Fatalf("unavailable header = %q", got)
	}
	sendKey(unavail, tea.Key{Code: 'p', Text: "p"})
	if !strings.Contains(ansi.Strip(unavail.render().String()), "Saves unavailable") {
		t.Fatal("unavailable modal missing degraded copy")
	}

	// 2. First guest victory shows one-time footer hint.
	st := newMemProfileStore()
	m := profileUIModel(t, st.NewSession("10.0.0.2"), "game")
	m.Phase = "victory"
	m.guestVictoryHintPending = true
	foot := ansi.Strip(m.render().lines()[m.H-1])
	if !strings.Contains(foot, "Save progress from Character Selection with P.") {
		t.Fatalf("first guest victory footer missing hint: %q", foot)
	}
	m.goScreen("select")
	if m.guestVictoryHintPending || !m.guestVictoryHintShown {
		t.Fatalf("hint flags after leaving victory: pending=%v shown=%v", m.guestVictoryHintPending, m.guestVictoryHintShown)
	}

	// 3. Pending save error surfaces Retry UI in victory modal and blocks Play again until retried.
	sess := st.NewSession("10.0.0.3").(*memProfileSession)
	if _, err := sess.Create(context.Background(), "RETRY"); err != nil {
		t.Fatal(err)
	}
	sess.failNextRecord = errors.New("busy")
	m2 := profileUIModel(t, sess, "game")
	m2.Phase = "victory"
	m2.Modal = "victory"
	m2.persistOnlineMilestone(SettledMilestone{
		Kind:         MilestoneVictory,
		RunID:        newRunID(),
		CollectionID: progress.GrandRivieraHotel,
		CharacterID:  "amy",
		ScoreVersion: progress.RoyalScoreVersion,
		Image:        progress.FinalArtworkImage,
		LostHands:    1,
		CompletedAt:  time.Now().UTC(),
	})
	vText := victoryModalText(m2)
	if !strings.Contains(vText, "Not saved") || !strings.Contains(vText, "Retry save") {
		t.Fatalf("victory modal missing retry UI:\n%s", vText)
	}
	m2.playAgain()
	if m2.Phase != "victory" {
		t.Fatal("playAgain bypassed pending save error")
	}
	m2.victoryActivateID("retry-save")
	if m2.HasPendingMilestoneSave() {
		t.Fatal("retry-save did not clear pending milestone")
	}
}

func collectOSC52Clipboard(cmd tea.Cmd) []string {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []string
		for _, c := range batch {
			out = append(out, collectOSC52Clipboard(c)...)
		}
		return out
	}
	if rt := reflect.TypeOf(msg); rt != nil && rt.Name() == "setClipboardMsg" {
		return []string{fmt.Sprint(msg)}
	}
	return nil
}

func findHitByID(c *Canvas, id string) (Hit, bool) {
	for _, h := range c.Hits {
		if h.ID == id {
			return h, true
		}
	}
	return Hit{}, false
}

func TestProfileCopyToClipboardMouseKeyboardAndTransports(t *testing.T) {
	origNative := writeNativeClipboard
	origRemote := isRemoteSSHSession
	t.Cleanup(func() {
		writeNativeClipboard = origNative
		isRemoteSSHSession = origRemote
	})

	var nativeCopies []string
	writeNativeClipboard = func(s string) error {
		nativeCopies = append(nativeCopies, s)
		return nil
	}
	isRemoteSSHSession = func() bool { return false }

	// 1. Hosted SSH session: mouse click on Copy SSH emits OSC 52 only (never server OS clipboard).
	st := newMemProfileStore()
	mSSH := profileUIModel(t, st.NewSession("10.0.0.1"), "collection")
	mSSH.Config.Hosted = true
	mSSH.resize(100, 35)
	sendKey(mSSH, tea.Key{Code: 'p', Text: "p"})
	typeText(mSSH, "SSHUSER")
	sendKey(mSSH, tea.Key{Code: tea.KeyEnter})
	if mSSH.profile.view != profileViewReady {
		t.Fatalf("expected profileViewReady, got %v (err=%q)", mSSH.profile.view, mSSH.profile.errMsg)
	}
	sshID := mSSH.profile.revealedCode
	wantSSH := "ssh " + sshID + "@play.0xnorin.app"
	c1 := mSSH.render()
	copyHit, ok := findHitByID(c1, "profile:copy-ssh")
	if !ok {
		t.Fatalf("missing profile:copy-ssh hit on 100x35 Ready frame:\n%s", ansi.Strip(c1.String()))
	}
	if !mSSH.hoverableHit("profile:copy-ssh") {
		t.Fatal("profile:copy-ssh should be hoverable")
	}
	_, cmd := mSSH.Update(tea.MouseClickMsg{X: copyHit.X + 1, Y: copyHit.Y, Button: tea.MouseLeft})
	if got := collectOSC52Clipboard(cmd); len(got) != 1 || got[0] != wantSSH {
		t.Fatalf("SSH mouse copy OSC 52 = %q, want [%q]", got, wantSSH)
	}
	if len(nativeCopies) != 0 {
		t.Fatalf("SSH session must never call native OS clipboard, got %q", nativeCopies)
	}

	c2 := mSSH.render()
	if !strings.Contains(ansi.Strip(c2.String()), "Copied SSH login to clipboard.") {
		t.Fatalf("missing copy confirmation:\n%s", ansi.Strip(c2.String()))
	}
	doneHit, ok := findHitByID(c2, "profile:ready-done")
	if !ok {
		t.Fatalf("missing profile:ready-done hit:\n%s", ansi.Strip(c2.String()))
	}
	_, _ = mSSH.Update(tea.MouseClickMsg{X: doneHit.X + 1, Y: doneHit.Y, Button: tea.MouseLeft})
	if mSSH.Modal != "" || mSSH.profile.revealedCode != "" {
		t.Fatalf("click Done failed: modal=%q revealed=%q", mSSH.Modal, mSSH.profile.revealedCode)
	}

	// 2. Local desktop session: Copy SSH & Copy ID write BOTH OSC 52 and native OS clipboard.
	sess := st.NewSession("127.0.0.1").(*memProfileSession)
	created, err := sess.Create(context.Background(), "LOCAL1")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	mDesk := profileUIModel(t, sess, "select")
	mDesk.Config.Hosted = false
	mDesk.Config.ASCII = true
	mDesk.resize(100, 35)
	sendKey(mDesk, tea.Key{Code: 'p', Text: "p"})
	dc := mDesk.render()
	dCopyHit, ok := findHitByID(dc, "profile:copy-ssh")
	if !ok {
		t.Fatalf("desktop Summary missing profile:copy-ssh hit:\n%s", ansi.Strip(dc.String()))
	}
	wantDeskSSH := "ssh " + created.SaveCode + "@play.0xnorin.app"
	_, dCmd := mDesk.Update(tea.MouseClickMsg{X: dCopyHit.X + 1, Y: dCopyHit.Y, Button: tea.MouseLeft})
	if got := collectOSC52Clipboard(dCmd); len(got) != 1 || got[0] != wantDeskSSH {
		t.Fatalf("desktop Copy SSH OSC 52 = %q, want [%q]", got, wantDeskSSH)
	}
	if len(nativeCopies) != 1 || nativeCopies[0] != wantDeskSSH {
		t.Fatalf("desktop Copy SSH native clipboard = %q, want [%q]", nativeCopies, wantDeskSSH)
	}

	// Desktop binary run over external SSH (SSH_TTY/SSH_CONNECTION set) uses OSC 52 only.
	nativeCopies = nil
	isRemoteSSHSession = func() bool { return true }
	_, remoteCmd := mDesk.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Text: "c"}))
	if got := collectOSC52Clipboard(remoteCmd); len(got) != 1 || got[0] != wantDeskSSH {
		t.Fatalf("desktop-over-SSH OSC 52 = %q, want [%q]", got, wantDeskSSH)
	}
	if len(nativeCopies) != 0 {
		t.Fatalf("desktop-over-SSH must not call local OS clipboard, got %q", nativeCopies)
	}
}
