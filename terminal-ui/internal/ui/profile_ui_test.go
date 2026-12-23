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
			CanRevealLocalCode: s.canRevealLocalCode,
		}
	}
	return profile.Snapshot{
		Attached:           true,
		Nickname:           s.rec.nickname,
		Public:             s.rec.public,
		CanRevealLocalCode: s.canRevealLocalCode,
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
	norm, _, err := profile.NormalizeCode(rawCode)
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
		return profile.RestoreChallenge{
			Token:       s.pendingToken,
			Nickname:    rec.nickname,
			NeedsMerge:  true,
			GuestWins:   stats.Wins,
			GuestImages: stats.Images,
		}, nil
	}
	s.rec = rec
	return profile.RestoreChallenge{Nickname: rec.nickname, Snapshot: s.Snapshot()}, nil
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
	s.pendingMerge = nil
	s.pendingToken = ""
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

		// Header row 0 shows centered Profile control without disturbing title or HIGH SCORE.
		c := m.render()
		row0 := ansi.Strip(c.lines()[0])
		if !strings.Contains(row0, "MIDNIGHT ROYALE") || !strings.Contains(row0, "P Profile · Guest") {
			t.Fatalf("%dx%d row 0 = %q, want title and Profile control", sz[0], sz[1], row0)
		}

		// Collection Tab cycles artwork -> High Scores -> Profile -> artwork; Enter retains default when artwork focused.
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

		// One keystroke 'p' opens Profile directly from first collection screen.
		sendKey(m, tea.Key{Code: 'p', Text: "p"})
		if m.Modal != "profile" || m.profile.view != profileViewGuest {
			t.Fatalf("P from collection: modal=%q view=%v", m.Modal, m.profile.view)
		}
		// Header hits MUST be hidden behind the modal.
		mc := m.render()
		for _, h := range mc.Hits {
			if h.ID == "profile" {
				t.Fatal("header profile hit leaked through modal")
			}
		}
		// Esc restores exact originating screen and focus.
		sendKey(m, tea.Key{Code: tea.KeyEscape})
		if m.Modal != "" || m.Screen != "collection" || m.CollectionProfileFocus {
			t.Fatalf("Esc did not restore collection: modal=%q screen=%q focus=%v", m.Modal, m.Screen, m.CollectionProfileFocus)
		}

		// Enter on collection opens select (existing default).
		sendKey(m, tea.Key{Code: tea.KeyEnter})
		if m.Screen != "select" {
			t.Fatalf("Enter on collection = %q, want select", m.Screen)
		}
		// Move to character index 2 (Ruby), verify Tab visits cards -> 5 buttons -> Profile as final stop.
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
		// Activate focused Profile control with Enter, then Esc restores exact character & focus!
		sendKey(m, tea.Key{Code: tea.KeyEnter})
		if m.Modal != "profile" {
			t.Fatal("Enter on focused Profile button in select did not open Profile")
		}
		sendKey(m, tea.Key{Code: tea.KeyEscape})
		if m.Modal != "" || m.Screen != "select" || m.Selected != 2 || m.SelectFocus != m.selectProfileFocus() {
			t.Fatalf("Esc did not restore select state: modal=%q screen=%q sel=%d focus=%d", m.Modal, m.Screen, m.Selected, m.SelectFocus)
		}

		// Mouse click on header Profile button opens Profile too.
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

func TestProfileCreateRevealNicknameRotateDeleteAndInputPriority(t *testing.T) {
	st := newMemProfileStore()
	now := time.Unix(1750000000, 0).UTC()
	m := profileUIModel(t, st.NewSession("10.0.0.1"), "collection")
	m.nowFunc = func() time.Time { return now }

	// Open Profile -> Create Save Code.
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // Create Save Code
	if m.profile.view != profileViewCreateForm {
		t.Fatalf("view = %v, want profileViewCreateForm", m.profile.view)
	}
	// Retention notice shown BEFORE creating anything.
	createFrame := ansi.Strip(m.render().String())
	if !strings.Contains(createFrame, "365 days") {
		t.Fatalf("retention rule missing before create:\n%s", createFrame)
	}

	// Typing 'q' inside nickname MUST type 'Q', NEVER quit the game!
	typeText(m, "q")
	if m.Screen == exitScreen || m.QuitRequested {
		t.Fatal("typing 'q' in nickname input triggered global quit")
	}
	if m.profile.input != "Q" {
		t.Fatalf("nickname input = %q, want Q", m.profile.input)
	}
	// Backspace and type NOVA_7; reject invalid paste with ANSI escape/emoji as a whole.
	sendKey(m, tea.Key{Code: tea.KeyBackspace})
	_, _ = m.Update(tea.PasteMsg{Content: "\x1b[31mBAD"})
	if m.profile.input != "" || m.profile.errMsg == "" {
		t.Fatalf("ANSI escape paste was not rejected: input=%q err=%q", m.profile.input, m.profile.errMsg)
	}
	_, _ = m.Update(tea.PasteMsg{Content: "nova_7"})
	if m.profile.input != "NOVA_7" {
		t.Fatalf("valid nickname paste = %q, want NOVA_7", m.profile.input)
	}

	// Submit Create -> reveals 34-char Save Code on one unbroken line.
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.profile.view != profileViewCodeReveal {
		t.Fatalf("view = %v, want profileViewCodeReveal (err=%q)", m.profile.view, m.profile.errMsg)
	}
	code := m.profile.revealedCode
	if len(code) != 34 {
		t.Fatalf("revealed code len=%d (%q), want 34", len(code), code)
	}
	revealFrame := ansi.Strip(m.render().String())
	if !strings.Contains(revealFrame, code) || !strings.Contains(revealFrame, "Copy to clipboard") || !strings.Contains(revealFrame, "I've saved it") {
		t.Fatalf("code reveal screen missing unbroken code or buttons:\n%s", revealFrame)
	}

	// Key repeat & immediate buffered Enter MUST NOT auto-copy or dismiss the Save Code!
	_, repeatCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
	_, bufferedCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if m.profile.view != profileViewCodeReveal {
		t.Fatal("buffered/repeated Enter prematurely dismissed Save Code reveal")
	}
	if len(collectOSC52Clipboard(repeatCmd)) != 0 || len(collectOSC52Clipboard(bufferedCmd)) != 0 || m.profile.infoMsg != "" {
		t.Fatalf("buffered/repeated Enter prematurely triggered clipboard copy: info=%q", m.profile.infoMsg)
	}
	// Esc also does not accidentally dismiss revealed code.
	sendKey(m, tea.Key{Code: tea.KeyEscape})
	if m.profile.view != profileViewCodeReveal {
		t.Fatal("Esc prematurely dismissed newly created Save Code")
	}
	// After quiet gap, Enter on default focus (Copy to clipboard) copies exact code without dismissing.
	now = now.Add(300 * time.Millisecond)
	_, copyCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if m.profile.view != profileViewCodeReveal {
		t.Fatalf("Enter on Copy to clipboard unexpectedly dismissed reveal: view=%v", m.profile.view)
	}
	if got := collectOSC52Clipboard(copyCmd); len(got) != 1 || got[0] != code {
		t.Fatalf("Copy to clipboard OSC 52 payload = %q, want [%q]", got, code)
	}
	if !strings.Contains(ansi.Strip(m.render().String()), "Copied Save Code to clipboard.") {
		t.Fatal("Copy to clipboard confirmation message missing after copy")
	}
	// Tab to "I've saved it" and press Enter -> confirms and wipes code from memory/frames!
	sendKey(m, tea.Key{Code: tea.KeyTab})
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.profile.view != profileViewSummary {
		t.Fatalf("after I've saved it: view=%v, want Summary", m.profile.view)
	}
	if m.profile.revealedCode != "" {
		t.Fatal("revealed Save Code was not wiped after dismissal")
	}
	summaryFrame := ansi.Strip(m.render().String())
	if strings.Contains(summaryFrame, code) {
		t.Fatal("Save Code leaked into Summary frame")
	}
	for _, want := range []string{"PROFILE   /   NOVA_7", "Grand Riviera Hotel", "Azure Palms Resort", "Starlight Lodge", "0/144"} {
		if !strings.Contains(summaryFrame, want) {
			t.Fatalf("Summary missing %q:\n%s", want, summaryFrame)
		}
	}

	// Record a 0 score on Chloe and verify Summary shows "0" (not "—").
	m.Save.Earn(progress.GrandRivieraHotel, "chloe", 5)
	m.Save.RecordBest(progress.GrandRivieraHotel, "chloe", 0)
	zeroFrame := ansi.Strip(m.render().String())
	if !strings.Contains(zeroFrame, "1/12") || !strings.Contains(zeroFrame, "4/144") {
		t.Fatalf("zero score summary incorrect:\n%s", zeroFrame)
	}

	// Clear nickname -> header switches to "P Profile · Saved".
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // Nickname button (focus 0)
	if m.profile.view != profileViewNickname {
		t.Fatalf("view=%v want Nickname", m.profile.view)
	}
	sendKey(m, tea.Key{Code: tea.KeyTab}) // Save
	sendKey(m, tea.Key{Code: tea.KeyTab}) // Clear
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.profile.view != profileViewSummary || m.Profile.Snapshot().Nickname != "" {
		t.Fatalf("clear nickname failed: view=%v nick=%q", m.profile.view, m.Profile.Snapshot().Nickname)
	}
	if got := m.profileHeaderLabel(); got != "P Profile · Saved" {
		t.Fatalf("unnamed header label = %q, want 'P Profile · Saved'", got)
	}

	// Manage -> Replace code -> confirm switches code.
	sendKey(m, tea.Key{Code: tea.KeyTab})   // Manage button
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // open Manage
	if m.profile.view != profileViewManage {
		t.Fatalf("view=%v want Manage", m.profile.view)
	}
	// Toggle High scores visibility Private -> Public.
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // High scores: Private -> Public
	if !m.Profile.Snapshot().Public {
		t.Fatal("Manage High scores toggle did not switch to Public")
	}
	sendKey(m, tea.Key{Code: tea.KeyTab})   // Replace code
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // open Replace code
	if m.profile.view != profileViewRotateReveal {
		t.Fatalf("view=%v want RotateReveal", m.profile.view)
	}
	rotatedCode := m.profile.revealedCode
	if rotatedCode == "" || rotatedCode == code {
		t.Fatalf("unexpected rotated code: %q", rotatedCode)
	}
	rotFrame := ansi.Strip(m.render().String())
	if !strings.Contains(rotFrame, "Copy to clipboard") || !strings.Contains(rotFrame, "Use new code") || !strings.Contains(rotFrame, "Cancel") {
		t.Fatalf("rotate reveal missing expected buttons:\n%s", rotFrame)
	}
	// 'c' shortcut copies rotated Save Code without confirming or cancelling.
	_, rotCopyCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Text: "c"}))
	if got := collectOSC52Clipboard(rotCopyCmd); len(got) != 1 || got[0] != rotatedCode {
		t.Fatalf("rotate 'c' clipboard payload = %q, want [%q]", got, rotatedCode)
	}
	now = now.Add(300 * time.Millisecond)
	sendKey(m, tea.Key{Code: tea.KeyTab})   // Use new code
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // confirm rotate
	if m.profile.view != profileViewManage || m.profile.revealedCode != "" {
		t.Fatalf("confirm rotate failed: view=%v code=%q", m.profile.view, m.profile.revealedCode)
	}

	// Manage -> Delete profile: requires re-entering current Save Code (masked).
	sendKey(m, tea.Key{Code: tea.KeyTab})   // Replace code
	sendKey(m, tea.Key{Code: tea.KeyTab})   // Delete profile
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // open Delete
	if m.profile.view != profileViewDelete {
		t.Fatalf("view=%v want Delete", m.profile.view)
	}
	// Paste old (invalidated) code -> rejected, stays attached.
	_, _ = m.Update(tea.PasteMsg{Content: code})
	delFrame := ansi.Strip(m.render().String())
	if strings.Contains(delFrame, code[:8]) {
		t.Fatal("Save Code plaintext echoed in masked Delete input!")
	}
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if !m.Profile.Attached() || !strings.Contains(m.profile.errMsg, "not recognized") {
		t.Fatalf("old code unexpectedly accepted for deletion: attached=%v err=%q", m.Profile.Attached(), m.profile.errMsg)
	}
	// Clear via BlurMsg, then paste current rotated code -> deletes & returns to fresh Guest.
	_, _ = m.Update(tea.BlurMsg{})
	if m.profile.input != "" {
		t.Fatal("BlurMsg did not clear sensitive code input")
	}
	_, _ = m.Update(tea.PasteMsg{Content: rotatedCode})
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.Modal != "" || m.Profile.Attached() {
		t.Fatalf("Delete did not close & reset to guest: modal=%q attached=%v", m.Modal, m.Profile.Attached())
	}
	if len(m.Save.Character(progress.GrandRivieraHotel, "chloe").EarnedImages) != 0 {
		t.Fatal("Delete did not wipe session progress")
	}
}

func TestProfileEnterCodeMaskingMergeCancelAndCtrlC(t *testing.T) {
	st := newMemProfileStore()
	ctx := context.Background()

	// Seed an existing profile NOVA_7 with Amy best 9,500.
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

	// Guest earns a reward in memory, then opens Enter code.
	guestSess := st.NewSession("10.0.0.2")
	_ = guestSess.RecordRun(ctx, profile.RunEvent{
		RunID: newRunID(), CollectionID: progress.GrandRivieraHotel, CharacterID: "chloe",
		ScoreVersion: progress.RoyalScoreVersion, LostHands: 4, CompletedAt: time.Now().UTC(),
	})

	m := profileUIModel(t, guestSess, "select")
	m.Config.ASCII = true // also exercise ASCII borders & separators
	if got := m.profileHeaderLabel(); got != "P Profile - Guest" {
		t.Fatalf("ASCII header label = %q, want 'P Profile - Guest'", got)
	}

	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	sendKey(m, tea.Key{Code: tea.KeyTab})   // Enter code
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // open Enter code
	if m.profile.view != profileViewEnterCode {
		t.Fatalf("view=%v want EnterCode", m.profile.view)
	}

	// Reject multi-line paste without triggering submit.
	_, _ = m.Update(tea.PasteMsg{Content: created.SaveCode + "\n"})
	if m.profile.view != profileViewEnterCode || m.profile.input != "" || m.profile.errMsg == "" {
		t.Fatalf("multi-line paste not rejected cleanly: view=%v input=%q err=%q", m.profile.view, m.profile.input, m.profile.errMsg)
	}
	// Reject overlong (>64B) paste.
	_, _ = m.Update(tea.PasteMsg{Content: strings.Repeat("A", 65)})
	if m.profile.input != "" || m.profile.errMsg == "" {
		t.Fatal("overlong paste not rejected")
	}

	// Valid paste -> masked display (no plaintext code on screen) -> Enter -> Merge confirm.
	_, _ = m.Update(tea.PasteMsg{Content: created.SaveCode})
	enterFrame := ansi.Strip(m.render().String())
	if strings.Contains(enterFrame, created.SaveCode[:8]) || !strings.Contains(enterFrame, "****-****") {
		t.Fatalf("Enter code frame not properly masked:\n%s", enterFrame)
	}
	// Resize during entry -> stays centered and intact.
	m.resize(100, 35)
	_ = m.render().String()
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.profile.view != profileViewMergeConfirm {
		t.Fatalf("view=%v want MergeConfirm (err=%q)", m.profile.view, m.profile.errMsg)
	}
	mergeFrame := ansi.Strip(m.render().String())
	if !strings.Contains(mergeFrame, "Add this session's progress to NOVA_7?") {
		t.Fatalf("merge prompt wording mismatch:\n%s", mergeFrame)
	}

	// Cancel keeps guest progress untouched and releases reservation.
	sendKey(m, tea.Key{Code: tea.KeyTab}) // Cancel
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.profile.view != profileViewGuest || m.Profile.Attached() || !m.Profile.GuestStats().HasRewards {
		t.Fatalf("Cancel merge altered guest state: view=%v attached=%v stats=%+v", m.profile.view, m.Profile.Attached(), m.Profile.GuestStats())
	}

	// Retry restore and choose Add and continue.
	sendKey(m, tea.Key{Code: tea.KeyTab})
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	_, _ = m.Update(tea.PasteMsg{Content: created.SaveCode})
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // Add and continue
	if m.Modal != "" || !m.Profile.Attached() {
		t.Fatalf("merge confirm did not attach & close: modal=%q attached=%v", m.Modal, m.Profile.Attached())
	}
	if m.profileBanner != "Welcome back, NOVA_7" {
		t.Fatalf("profileBanner = %q, want 'Welcome back, NOVA_7'", m.profileBanner)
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

	// Ctrl+C still quits deliberately even when Profile text input is focused.
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	sendKey(m, tea.Key{Code: tea.KeyEnter}) // Nickname input focused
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

	// 2. First guest victory shows one-time footer hint, keeping 3 victory choices intact.
	st := newMemProfileStore()
	m := profileUIModel(t, st.NewSession("10.0.0.2"), "game")
	m.Phase = "victory"
	m.guestVictoryHintPending = true
	foot := ansi.Strip(m.render().lines()[m.H-1])
	if !strings.Contains(foot, "Save progress from Character Selection with P.") {
		t.Fatalf("first guest victory footer missing hint: %q", foot)
	}
	// Leaving victory marks hint shown so a second victory does not nag again.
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
	// playAgain blocked while pending save unresolved.
	m2.playAgain()
	if m2.Phase != "victory" {
		t.Fatal("playAgain bypassed pending save error")
	}
	// Retry succeeds via victoryActivateID("retry-save").
	m2.victoryActivateID("retry-save")
	if m2.HasPendingMilestoneSave() {
		t.Fatal("retry-save did not clear pending milestone")
	}
}

func TestDesktopProfileVisibilityViewCodeSwitchAndBackgroundSync(t *testing.T) {
	st := newMemProfileStore()
	sess := st.NewSession("127.0.0.1").(*memProfileSession)
	sess.canRevealLocalCode = true
	sess.immediateRotate = true
	created, err := sess.Create(context.Background(), "DESKTOP1")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess.localCode = created.SaveCode

	// Create a second SSH profile we can switch to later.
	other := st.NewSession("10.0.0.9").(*memProfileSession)
	otherRes, err := other.Create(context.Background(), "SSH_ACE")
	if err != nil {
		t.Fatalf("Create other: %v", err)
	}
	_ = other.Close()

	m := profileUIModel(t, sess, "select")
	m.Config.Hosted = false
	m.resize(100, 35) // tight minimum viewport must wrap buttons cleanly

	// 1. Open Profile -> Manage -> toggle High scores visibility Private <-> Public.
	sendKey(m, tea.Key{Code: 'p', Text: "p"})
	if m.profile.view != profileViewSummary {
		t.Fatalf("view = %v, want Summary", m.profile.view)
	}
	m.profileActivate("profile:manage-start")
	if m.profile.view != profileViewManage {
		t.Fatalf("view = %v, want Manage", m.profile.view)
	}
	manageTxt := ansi.Strip(m.render().String())
	for _, want := range []string{"High scores: Private", "View Save Code", "Switch code", "Replace code", "Delete profile"} {
		if !strings.Contains(manageTxt, want) {
			t.Fatalf("100x35 Manage view missing %q:\n%s", want, manageTxt)
		}
	}
	m.profileActivate("profile:toggle-visibility")
	if !sess.Snapshot().Public {
		t.Fatal("expected Public=true after visibility toggle")
	}
	if !strings.Contains(ansi.Strip(m.render().String()), "High scores: Public") {
		t.Fatal("Manage button did not update to High scores: Public")
	}

	// 2. View Save Code reveals local code for reinstall/SSH, offers Copy to clipboard, and Esc wipes it immediately.
	m.profileActivate("profile:view-local-code")
	if m.profile.view != profileViewLocalCode {
		t.Fatalf("view = %v, want LocalCode", m.profile.view)
	}
	localTxt := ansi.Strip(m.render().String())
	if !strings.Contains(localTxt, created.SaveCode) || !strings.Contains(localTxt, "Copy to clipboard") || !strings.Contains(localTxt, "Back") {
		t.Fatalf("View Save Code modal missing code or buttons:\n%s", localTxt)
	}
	sendKey(m, tea.Key{Code: tea.KeyEscape})
	if m.profile.view != profileViewManage || m.profile.revealedCode != "" {
		t.Fatalf("after Esc from View Save Code: view=%v revealed=%q", m.profile.view, m.profile.revealedCode)
	}

	// 3. Immediate desktop Replace code shows honest local-device wording, Copy to clipboard, and I've saved it.
	m.profileActivate("profile:rotate-start")
	if m.profile.view != profileViewRotateReveal {
		t.Fatalf("view = %v, want RotateReveal", m.profile.view)
	}
	rotTxt := ansi.Strip(m.render().String())
	if !strings.Contains(rotTxt, "Saved locally on this device") || !strings.Contains(rotTxt, "Copy to clipboard") || !strings.Contains(rotTxt, "I've saved it") {
		t.Fatalf("desktop rotate wording mismatch:\n%s", rotTxt)
	}
	m.profileActivate("profile:rotate-confirm")
	if m.profile.view != profileViewManage || m.profile.revealedCode != "" {
		t.Fatalf("after desktop rotate confirm: view=%v revealed=%q", m.profile.view, m.profile.revealedCode)
	}

	// 4. Switch code -> Esc returns to Manage (not Guest); entering SSH code switches profile.
	m.profileActivate("profile:enter-start")
	if m.profile.view != profileViewEnterCode {
		t.Fatalf("view = %v, want EnterCode", m.profile.view)
	}
	sendKey(m, tea.Key{Code: tea.KeyEscape})
	if m.profile.view != profileViewManage {
		t.Fatalf("Esc from Switch code went to %v, want Manage", m.profile.view)
	}
	m.profileActivate("profile:enter-start")
	_, _ = m.Update(tea.PasteMsg{Content: otherRes.SaveCode})
	sendKey(m, tea.Key{Code: tea.KeyEnter})
	if m.Modal != "" || m.profileBanner != "Welcome back, SSH_ACE" {
		t.Fatalf("Switch code restore: modal=%q banner=%q", m.Modal, m.profileBanner)
	}

	// 5. Silent ProfileSyncedMsg merges cloud progress without disrupting local play.
	cloudData := progress.NewData()
	cloudData.Earn(progress.GrandRivieraHotel, "amy", 2)
	cloudData.Earn(progress.GrandRivieraHotel, "amy", progress.FinalArtworkImage)
	cloudData.RecordBest(progress.GrandRivieraHotel, "amy", 9250)
	_, _ = m.Update(ProfileSyncedMsg{Snapshot: profile.Snapshot{
		Attached: true,
		Nickname: "SSH_ACE",
		Data:     cloudData,
	}})
	if best, ok := m.Save.Best(progress.GrandRivieraHotel, "amy"); !ok || best != 9250 {
		t.Fatalf("ProfileSyncedMsg did not merge cloud best: (%d, %v)", best, ok)
	}
	chProg := m.Save.Character(progress.GrandRivieraHotel, "amy")
	if !chProg.Completed || len(chProg.EarnedImages) < 2 {
		t.Fatalf("ProfileSyncedMsg did not merge earned gallery images: %+v", chProg)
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

	// 1. Hosted SSH session: mouse click on Copy to clipboard emits OSC 52 only (never server OS clipboard).
	st := newMemProfileStore()
	mSSH := profileUIModel(t, st.NewSession("10.0.0.1"), "collection")
	mSSH.Config.Hosted = true
	mSSH.resize(100, 35)
	sendKey(mSSH, tea.Key{Code: 'p', Text: "p"})
	sendKey(mSSH, tea.Key{Code: tea.KeyEnter}) // Create Save Code
	sendKey(mSSH, tea.Key{Code: tea.KeyEnter}) // Create (no nickname)
	if mSSH.profile.view != profileViewCodeReveal {
		t.Fatalf("expected profileViewCodeReveal, got %v", mSSH.profile.view)
	}
	sshCode := mSSH.profile.revealedCode
	c1 := mSSH.render()
	copyHit, ok := findHitByID(c1, "profile:copy-code")
	if !ok {
		t.Fatalf("missing profile:copy-code hit on 100x35 reveal frame:\n%s", ansi.Strip(c1.String()))
	}
	if !mSSH.hoverableHit("profile:copy-code") {
		t.Fatal("profile:copy-code should be hoverable")
	}
	_, cmd := mSSH.Update(tea.MouseClickMsg{X: copyHit.X + 1, Y: copyHit.Y, Button: tea.MouseLeft})
	if got := collectOSC52Clipboard(cmd); len(got) != 1 || got[0] != sshCode {
		t.Fatalf("SSH mouse copy OSC 52 = %q, want [%q]", got, sshCode)
	}
	if len(nativeCopies) != 0 {
		t.Fatalf("SSH session must never call native OS clipboard, got %q", nativeCopies)
	}
	// Re-render with confirmation visible and click "I've saved it" on the updated layout.
	c2 := mSSH.render()
	if !strings.Contains(ansi.Strip(c2.String()), "Copied Save Code to clipboard.") {
		t.Fatalf("missing copy confirmation in rendered frame:\n%s", ansi.Strip(c2.String()))
	}
	savedHit, ok := findHitByID(c2, "profile:code-saved")
	if !ok {
		t.Fatalf("missing profile:code-saved hit after copy confirmation:\n%s", ansi.Strip(c2.String()))
	}
	_, _ = mSSH.Update(tea.MouseClickMsg{X: savedHit.X + 1, Y: savedHit.Y, Button: tea.MouseLeft})
	if mSSH.profile.view != profileViewSummary || mSSH.profile.revealedCode != "" {
		t.Fatalf("click I've saved it failed: view=%v revealed=%q", mSSH.profile.view, mSSH.profile.revealedCode)
	}

	// Calling copy-code outside a reveal view must be a no-op.
	mSSH.profileActivate("profile:copy-code")
	if mSSH.pendingClipboard != "" {
		t.Fatalf("copy-code outside reveal staged clipboard write: %q", mSSH.pendingClipboard)
	}

	// 2. Local desktop session: View Save Code & immediate Rotate write BOTH OSC 52 and native OS clipboard.
	sess := st.NewSession("127.0.0.1").(*memProfileSession)
	sess.canRevealLocalCode = true
	sess.immediateRotate = true
	created, err := sess.Create(context.Background(), "LOCAL1")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess.localCode = created.SaveCode

	mDesk := profileUIModel(t, sess, "select")
	mDesk.Config.Hosted = false
	mDesk.Config.ASCII = true
	mDesk.resize(100, 35)
	sendKey(mDesk, tea.Key{Code: 'p', Text: "p"})
	mDesk.profileActivate("profile:manage-start")
	mDesk.profileActivate("profile:view-local-code")
	dc := mDesk.render()
	dCopyHit, ok := findHitByID(dc, "profile:copy-code")
	if !ok {
		t.Fatalf("desktop View Save Code missing profile:copy-code hit:\n%s", ansi.Strip(dc.String()))
	}
	_, dCmd := mDesk.Update(tea.MouseClickMsg{X: dCopyHit.X + 1, Y: dCopyHit.Y, Button: tea.MouseLeft})
	if got := collectOSC52Clipboard(dCmd); len(got) != 1 || got[0] != created.SaveCode {
		t.Fatalf("desktop View Save Code OSC 52 = %q, want [%q]", got, created.SaveCode)
	}
	if len(nativeCopies) != 1 || nativeCopies[0] != created.SaveCode {
		t.Fatalf("desktop View Save Code native clipboard = %q, want [%q]", nativeCopies, created.SaveCode)
	}

	// Desktop binary run over external SSH (SSH_TTY/SSH_CONNECTION set) uses OSC 52 only.
	nativeCopies = nil
	isRemoteSSHSession = func() bool { return true }
	_, remoteCmd := mDesk.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Text: "c"}))
	if got := collectOSC52Clipboard(remoteCmd); len(got) != 1 || got[0] != created.SaveCode {
		t.Fatalf("desktop-over-SSH OSC 52 = %q, want [%q]", got, created.SaveCode)
	}
	if len(nativeCopies) != 0 {
		t.Fatalf("desktop-over-SSH must not call local OS clipboard, got %q", nativeCopies)
	}
}
