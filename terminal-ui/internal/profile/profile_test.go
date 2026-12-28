package profile

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"midnight-royale/internal/progress"
)

func TestSaveCodeGenerationNormalizationAndHashing(t *testing.T) {
	norm, formatted, digest, err := GenerateCode(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(norm) != CodeSymbols {
		t.Fatalf("len(norm) = %d, want %d", len(norm), CodeSymbols)
	}
	if len(formatted) != CodeSymbols || formatted != strings.ToLower(norm) {
		t.Fatalf("unexpected formatted Profile ID shape: %q (norm=%q)", formatted, norm)
	}
	// Accept uppercase, hyphens, spaces, and full SSH login commands.
	for _, variant := range []string{
		strings.ToUpper(formatted),
		formatted[:4] + "-" + formatted[4:8] + "-" + formatted[8:12] + "-" + formatted[12:],
		"ssh " + formatted + "@play.0xnorin.app",
		"  ssh -t " + formatted + "@play.0xnorin.app  ",
		formatted + "@play.0xnorin.app",
	} {
		gotNorm, gotFmt, err := NormalizeCode(variant)
		if err != nil {
			t.Fatalf("NormalizeCode(%q) failed: %v", variant, err)
		}
		if gotNorm != norm || gotFmt != formatted {
			t.Fatalf("NormalizeCode(%q) = (%q, %q), want (%q, %q)", variant, gotNorm, gotFmt, norm, formatted)
		}
	}
	if got := SSHLoginCommand(formatted, "https://play.0xnorin.app/"); got != "ssh "+formatted+"@play.0xnorin.app" {
		t.Fatalf("SSHLoginCommand = %q", got)
	}
	if masked := MaskCode(formatted); !strings.HasPrefix(masked, formatted[:4]) || !strings.HasSuffix(masked, formatted[12:]) || strings.Contains(masked, formatted[5:10]) {
		t.Fatalf("MaskCode = %q", masked)
	}
	d2, err := HashCode(norm)
	if err != nil || d2 != digest {
		t.Fatalf("HashCode mismatch: err=%v", err)
	}
	// Deterministic injected reader.
	zeroReader := bytes.NewReader(make([]byte, CodeSymbols))
	zNorm, zFmt, _, err := GenerateCode(zeroReader)
	if err != nil {
		t.Fatal(err)
	}
	if zNorm != strings.Repeat("0", CodeSymbols) || zFmt != strings.Repeat("0", CodeSymbols) {
		t.Fatalf("deterministic code = (%q, %q)", zNorm, zFmt)
	}

	// Reject malformed inputs, ambiguous letters (I, L, O, U), overlong pastes,
	// multi-line pastes, and raw 64-hex SHA-256 digests.
	badInputs := []string{
		"",
		"SHORT",
		strings.Repeat("A", 15),
		strings.Repeat("A", 17),
		strings.Repeat("I", 16), // excluded letter I
		strings.Repeat("L", 16), // excluded letter L
		strings.Repeat("O", 16), // excluded letter O
		strings.Repeat("U", 16), // excluded letter U
		formatted + "\n",        // multi-line paste
		formatted + "\r",
		strings.Repeat("A", 129), // exceeds raw paste cap
		strings.Repeat("a", 64),  // 64-hex digest must never be accepted
		"000000000000000\x1b",
	}
	for _, bad := range badInputs {
		if _, _, err := NormalizeCode(bad); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("NormalizeCode(%q) = %v, want ErrInvalidCode", bad, err)
		}
	}
}

func TestNicknameValidationAndRenderSanitization(t *testing.T) {
	good := map[string]string{
		"":         "",
		"q":        "Q",
		"Q":        "Q",
		"nova_7":   "NOVA_7",
		"ACE-1984": "ACE-1984",
		"0a_b-c9z": "0A_B-C9Z",
	}
	for in, want := range good {
		got, err := NormalizeNickname(in)
		if err != nil {
			t.Fatalf("NormalizeNickname(%q) error = %v", in, err)
		}
		if got != want {
			t.Fatalf("NormalizeNickname(%q) = %q, want %q", in, got, want)
		}
		if SanitizeNicknameForRender(in) != want {
			t.Fatalf("SanitizeNicknameForRender(%q) mismatch", in)
		}
	}

	bad := []string{
		"123456789", // 9 chars
		"_NOVA",     // leading punctuation
		"-NOVA",     // leading hyphen
		"NOVA 7",    // space
		"NOVA\n7",   // control char
		"\x1b[31mA", // ANSI escape
		"ÅSA",       // non-ASCII
		"A😀",        // emoji
		"NOVA.7",    // dot disallowed
	}
	for _, in := range bad {
		if _, err := NormalizeNickname(in); !errors.Is(err, ErrInvalidNickname) {
			t.Fatalf("NormalizeNickname(%q) = %v, want ErrInvalidNickname", in, err)
		}
		if got := SanitizeNicknameForRender(in); got != "" {
			t.Fatalf("SanitizeNicknameForRender(%q) = %q, want empty", in, got)
		}
	}
}

func TestSummarizeWorkedExampleAndGalleryDenominator(t *testing.T) {
	cat := NewCatalog([]CollectionSpec{
		{ID: "grand-riviera-hotel", Name: "Grand Riviera Hotel", CharacterIDs: []string{"amy", "chloe", "ruby", "jenny", "sophie", "vanessa", "candy", "roxanne", "tiffany", "scarlett", "victoria", "electra"}},
		{ID: "azure-palms-resort", Name: "Azure Palms Resort", CharacterIDs: []string{"amber", "bianca", "celeste", "elena", "leila", "maren", "marina", "nadia", "priya", "simone", "talia", "vivienne"}},
		{ID: "starlight-lodge", Name: "Starlight Lodge", CharacterIDs: []string{"sora", "yasmin", "amara", "elise", "noura", "solveig", "leona", "valentina", "nadja", "imani", "samira", "lucia"}},
	})
	data := progress.NewData()
	data.Earn("grand-riviera-hotel", "amy", 5)
	data.RecordBest("grand-riviera-hotel", "amy", 8750)
	data.Earn("grand-riviera-hotel", "chloe", 5)
	data.RecordBest("grand-riviera-hotel", "chloe", 0)
	// Partial path on Azure Palms (no completion, no score) still counts in Gallery.
	data.Earn("azure-palms-resort", "amber", 2)
	data.Earn("azure-palms-resort", "amber", 3)
	// Removed/unknown character must be ignored in summary.
	data.Earn("grand-riviera-hotel", "ghost", 5)
	data.RecordBest("grand-riviera-hotel", "ghost", 10000)

	sum := Summarize(data, cat)
	if sum.GalleryTotal != 144 {
		t.Fatalf("GalleryTotal = %d, want 144", sum.GalleryTotal)
	}
	if sum.GalleryEarned != 10 { // amy(4) + chloe(4) + amber(2)
		t.Fatalf("GalleryEarned = %d, want 10", sum.GalleryEarned)
	}
	gr := sum.Collections[0]
	if gr.Recorded != 2 || gr.Total != 12 || gr.Score != 8750 || gr.Complete {
		t.Fatalf("Grand Riviera partial summary = %+v, want 2/12 8750 incomplete", gr)
	}

	for _, id := range []string{"ruby", "jenny", "sophie", "vanessa", "candy", "roxanne", "tiffany", "scarlett", "victoria", "electra"} {
		data.Earn("grand-riviera-hotel", id, 5)
		data.RecordBest("grand-riviera-hotel", id, 9000)
	}
	sum = Summarize(data, cat)
	gr = sum.Collections[0]
	if gr.Recorded != 12 || gr.Score != 98750 || !gr.Complete {
		t.Fatalf("Grand Riviera complete summary = %+v, want 12/12 98750 complete", gr)
	}
	if sum.Collections[1].Recorded != 0 || sum.Collections[2].Recorded != 0 {
		t.Fatalf("other collections unexpectedly affected: %+v", sum.Collections)
	}
}

func TestGuestJournalBoundedAndDeduplicated(t *testing.T) {
	j := NewGuestJournal(3)
	now := time.Unix(1700000000, 0).UTC()
	if err := j.AddImage(ImageEvent{CollectionID: "grand-riviera-hotel", CharacterID: "amy", Image: 2, EarnedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := j.AddImage(ImageEvent{CollectionID: "grand-riviera-hotel", CharacterID: "amy", Image: 2, EarnedAt: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	// Image 5 cannot be added standalone.
	if err := j.AddImage(ImageEvent{CollectionID: "grand-riviera-hotel", CharacterID: "amy", Image: 5, EarnedAt: now}); !errors.Is(err, ErrIntegrityViolation) {
		t.Fatalf("standalone image 5 error = %v, want ErrIntegrityViolation", err)
	}

	for i, id := range []string{"r1", "r2", "r2", "r3"} {
		if err := j.AddRun(RunEvent{
			RunID: id, CollectionID: "grand-riviera-hotel", CharacterID: "amy",
			ScoreVersion: progress.RoyalScoreVersion, LostHands: i, CompletedAt: now,
		}); err != nil {
			t.Fatalf("AddRun(%s): %v", id, err)
		}
	}
	if err := j.AddRun(RunEvent{
		RunID: "r4", CollectionID: "grand-riviera-hotel", CharacterID: "amy",
		ScoreVersion: progress.RoyalScoreVersion, CompletedAt: now,
	}); !errors.Is(err, ErrGuestCapReached) {
		t.Fatalf("4th run error = %v, want ErrGuestCapReached", err)
	}

	imgs, runs := j.Snapshot()
	if len(imgs) != 1 || !imgs[0].EarnedAt.Equal(now) {
		t.Fatalf("images snapshot = %+v, want earliest earn time preserved", imgs)
	}
	if len(runs) != 3 {
		t.Fatalf("runs snapshot len = %d, want 3", len(runs))
	}
}

func TestLimiterAndReservations(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	lim := NewLimiter(LimiterConfig{
		MaxFailedPerSessionPerMin: 2,
		MaxFailedPerIPPerMin:      3,
		MaxCreatesPerIPPerHour:    2,
		MaxGlobalCreatesPerHour:   3,
		Now:                       func() time.Time { return now },
	})
	for range 2 {
		if err := lim.AllowVerify("s1", "10.0.0.1"); err != nil {
			t.Fatal(err)
		}
		lim.RecordVerifyFailure("s1", "10.0.0.1")
	}
	if err := lim.AllowVerify("s1", "10.0.0.1"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected session rate limit, got %v", err)
	}
	// Another session on same IP gets 1 more failure before IP limit hits.
	if err := lim.AllowVerify("s2", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	lim.RecordVerifyFailure("s2", "10.0.0.1")
	if err := lim.AllowVerify("s3", "10.0.0.1"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected IP rate limit, got %v", err)
	}
	// After 1 minute, guesses expire cleanly (no permanent lockout).
	now = now.Add(61 * time.Second)
	if err := lim.AllowVerify("s1", "10.0.0.1"); err != nil {
		t.Fatalf("expected expired throttle after 1 min, got %v", err)
	}

	// Creations: 2 per IP, 3 global.
	if err := lim.AllowCreate("10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := lim.AllowCreate("10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := lim.AllowCreate("10.0.0.1"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected IP create cap, got %v", err)
	}
	lim.RefundCreate("10.0.0.1")
	if err := lim.AllowCreate("10.0.0.1"); err != nil {
		t.Fatalf("after refund expected allowed, got %v", err)
	}

	// Reservations: single live writer per profile.
	res := NewReservations()
	if !res.TryAcquire("p1", "sess-a") {
		t.Fatal("first acquire failed")
	}
	if res.TryAcquire("p1", "sess-b") {
		t.Fatal("second session stole reservation")
	}
	res.Release("p1", "sess-b") // wrong owner must not release
	if !res.IsReserved("p1") {
		t.Fatal("wrong owner released reservation")
	}
	res.Release("p1", "sess-a")
	if !res.TryAcquire("p1", "sess-b") {
		t.Fatal("acquire after release failed")
	}
}
