package profileapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"midnight-royale/internal/profile"
	profilesqlite "midnight-royale/internal/profile/sqlite"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/ui"
)

// addTestPlayer creates a profile and records runs for collectionID.
// When source == profile.SourceSSH, runs are recorded directly via SQLite SSH
// sessions (server-authoritative, eligible for public Hall of Fame).
// When source == profile.SourceDesktop, runs are synced via HTTP /api/profile/sync
// (eligible for personal bests/gallery, NEVER eligible for public Hall of Fame).
// targetTotal must be a non-negative multiple of 250 within [0, 120000].
func addTestPlayer(t *testing.T, st *profilesqlite.Store, clock *time.Time, client *http.Client, baseURL, ip, nickname string, public bool, collectionID string, numOpponents, targetTotal int, source string) string {
	t.Helper()
	roster := ui.ProfileCatalog().Roster(collectionID)
	if numOpponents > len(roster) {
		t.Fatalf("numOpponents %d > roster %d", numOpponents, len(roster))
	}

	if source == profile.SourceSSH {
		ctx := context.Background()
		sess := st.NewSession(ip)
		defer sess.Close()
		created, err := sess.Create(ctx, nickname)
		if err != nil {
			t.Fatalf("ssh create %q: %v", nickname, err)
		}
		if created.Snapshot.Public != public {
			if _, err := sess.SetVisibility(ctx, public); err != nil {
				t.Fatalf("ssh visibility %q: %v", nickname, err)
			}
		}
		remaining := targetTotal
		for i := 0; i < numOpponents; i++ {
			want := 0
			if remaining > 0 {
				want = remaining
				if want > 10000 {
					want = 10000
				}
				remaining -= want
			}
			deduction := 10000 - want
			lostStages := deduction / 1000
			lostHands := (deduction % 1000) / 250
			*clock = clock.Add(2 * time.Minute)
			if err := sess.RecordRun(ctx, profile.RunEvent{
				RunID:        randHexID(t),
				CollectionID: collectionID,
				CharacterID:  roster[i],
				ScoreVersion: progress.RoyalScoreVersion,
				LostHands:    lostHands,
				LostStages:   lostStages,
				CompletedAt:  *clock,
				Source:       profile.SourceSSH,
			}); err != nil {
				t.Fatalf("ssh RecordRun %q/%s: %v", nickname, roster[i], err)
			}
		}
		if remaining != 0 {
			t.Fatalf("could not distribute targetTotal=%d across %d opponents (rem=%d)", targetTotal, numOpponents, remaining)
		}
		return created.SaveCode
	}

	createBody, err := json.Marshal(createRequest{
		Nickname: nickname,
		Public:   &public,
	})
	if err != nil {
		t.Fatal(err)
	}
	createReq, err := http.NewRequest(http.MethodPost, baseURL+"/api/profile/create", bytes.NewReader(createBody))
	if err != nil {
		t.Fatal(err)
	}
	createReq.Header.Set("Content-Type", "application/json")
	createReq.Header.Set("X-Real-IP", ip)
	resp, err := client.Do(createReq)
	if err != nil {
		t.Fatal(err)
	}
	var created createResponse
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create %q status = %d, want 201", nickname, resp.StatusCode)
	}

	// Distribute targetTotal across numOpponents runs spaced 2 minutes apart (realistic offline batch).
	remaining := targetTotal
	var runs []runPayload
	baseTime := clock.Add(-time.Duration(numOpponents+1) * 2 * time.Minute)
	for i := 0; i < numOpponents; i++ {
		want := 0
		if remaining > 0 {
			want = remaining
			if want > 10000 {
				want = 10000
			}
			remaining -= want
		}
		deduction := 10000 - want
		lostStages := deduction / 1000
		lostHands := (deduction % 1000) / 250
		runs = append(runs, runPayload{
			RunID:           randHexID(t),
			CollectionID:    collectionID,
			CharacterID:     roster[i],
			ScoreVersion:    progress.RoyalScoreVersion,
			LostHands:       lostHands,
			LostStages:      lostStages,
			CompletedAtUnix: baseTime.Add(time.Duration(i) * 2 * time.Minute).Unix(),
		})
	}
	if remaining != 0 {
		t.Fatalf("could not distribute targetTotal=%d across %d opponents (rem=%d)", targetTotal, numOpponents, remaining)
	}

	if len(runs) > 0 {
		syncBody, err := json.Marshal(syncRequest{Runs: runs})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, baseURL+"/api/profile/sync", bytes.NewReader(syncBody))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+created.SaveCode)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Real-IP", ip)
		sResp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		sResp.Body.Close()
		if sResp.StatusCode != http.StatusOK {
			t.Fatalf("sync %q status = %d, want 200", nickname, sResp.StatusCode)
		}
	}
	return created.SaveCode
}

func fetchHighScores(t *testing.T, client *http.Client, baseURL string) highScoresResponse {
	t.Helper()
	resp, err := client.Get(baseURL + "/api/highscores")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/highscores status = %d, want 200", resp.StatusCode)
	}
	var out highScoresResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHighScoresAPIAndSQLiteUnchangedByArcadeSeeds(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")
	now := time.Unix(1750000000, 0).UTC()
	st, err := profilesqlite.Open(ctx, profilesqlite.Config{
		Path:            dbPath,
		DeletionLogPath: dbPath + ".deletions.log",
		Catalog:         ui.ProfileCatalog(),
		AllowCreate:     true,
		Now:             func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	api, err := Start(st, Options{
		Listen:     "127.0.0.1:0",
		CORSOrigin: "https://0xnorin.app",
		CacheTTL:   time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Shutdown(ctx)

	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Empty DB: /api/highscores MUST return 0 entries (no seeded rows in API or SQLite).
	hs0 := fetchHighScores(t, client, api.BaseURL())
	if hs0.ScoreVersion != progress.RoyalScoreVersion {
		t.Fatalf("score_version = %d, want %d", hs0.ScoreVersion, progress.RoyalScoreVersion)
	}
	if len(hs0.Collections) != 3 {
		t.Fatalf("collections len = %d, want 3", len(hs0.Collections))
	}
	for _, col := range hs0.Collections {
		if len(col.Entries) != 0 {
			t.Fatalf("empty DB collection %s returned %d entries, want 0", col.ID, len(col.Entries))
		}
		if col.RosterSize != 12 || col.MaxScore != 120000 {
			t.Fatalf("unexpected collection metadata %+v", col)
		}
	}
	pCount, _, rCount, err := st.CountRows(ctx)
	if err != nil || pCount != 0 || rCount != 0 {
		t.Fatalf("empty DB counts = (%d, %d, err=%v), want (0, 0, nil)", pCount, rCount, err)
	}

	// 2. Private SSH player (12/12), public incomplete SSH player (11/12), and public completed
	//    Desktop player (12/12, 120,000) MUST NOT appear on /api/highscores (SSH Verified only).
	addTestPlayer(t, st, &now, client, api.BaseURL(), "10.0.1.1", "PRIV_PRO", false, progress.GrandRivieraHotel, 12, 95000, profile.SourceSSH)
	addTestPlayer(t, st, &now, client, api.BaseURL(), "10.0.1.2", "ALMOST11", true, progress.GrandRivieraHotel, 11, 88000, profile.SourceSSH)
	addTestPlayer(t, st, &now, client, api.BaseURL(), "10.0.1.3", "DESK_PRO", true, progress.GrandRivieraHotel, 12, 120000, profile.SourceDesktop)

	hsExcludedOnly := fetchHighScores(t, client, api.BaseURL())
	if len(hsExcludedOnly.Collections[0].Entries) != 0 {
		t.Fatalf("private/incomplete/desktop players leaked to API: %+v", hsExcludedOnly.Collections[0].Entries)
	}

	// 3. Add 25 public completed SSH players (including 0-point run, real "ACE" at 10,000, and ties).
	addTestPlayer(t, st, &now, client, api.BaseURL(), "10.0.2.1", "ZERO_PT", true, progress.GrandRivieraHotel, 12, 0, profile.SourceSSH)
	addTestPlayer(t, st, &now, client, api.BaseURL(), "10.0.2.2", "ACE", true, progress.GrandRivieraHotel, 12, 10000, profile.SourceSSH)
	addTestPlayer(t, st, &now, client, api.BaseURL(), "10.0.2.3", "TIE_ONE", true, progress.GrandRivieraHotel, 12, 10000, profile.SourceSSH)
	for i := 4; i <= 25; i++ {
		nick := fmt.Sprintf("REAL_%02d", i)
		addTestPlayer(t, st, &now, client, api.BaseURL(), fmt.Sprintf("10.0.2.%d", i), nick, true, progress.GrandRivieraHotel, 12, 7000+(i%5)*250, profile.SourceSSH)
	}

	hs25 := fetchHighScores(t, client, api.BaseURL())
	grEntries := hs25.Collections[0].Entries
	if len(grEntries) != 25 {
		t.Fatalf("grand-riviera entries = %d, want 25 real SSH rows only", len(grEntries))
	}
	if grEntries[0].Nickname != "ACE" || grEntries[0].Rank != 1 || grEntries[0].Total != 10000 {
		t.Fatalf("entry[0] = %+v, want ACE rank 1 total 10000", grEntries[0])
	}
	if grEntries[1].Nickname != "TIE_ONE" || grEntries[1].Rank != 1 || grEntries[1].Total != 10000 {
		t.Fatalf("entry[1] = %+v, want TIE_ONE rank 1 total 10000", grEntries[1])
	}
	if grEntries[2].Rank != 3 {
		t.Fatalf("entry[2] rank = %d, want 3 (competition ranking)", grEntries[2].Rank)
	}
	last := grEntries[len(grEntries)-1]
	if last.Nickname != "ZERO_PT" || last.Total != 0 {
		t.Fatalf("last entry = %+v, want ZERO_PT total 0", last)
	}
	// Other two collections remain completely empty in API.
	if len(hs25.Collections[1].Entries) != 0 || len(hs25.Collections[2].Entries) != 0 {
		t.Fatalf("other collections unexpectedly populated: az=%d sl=%d", len(hs25.Collections[1].Entries), len(hs25.Collections[2].Entries))
	}

	// SQLite row counts match exact real players only (28 profiles = 3 non-qualifying + 25 qualifying, 27*12+11 = 335 runs).
	pCount, _, rCount, err = st.CountRows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if pCount != 28 || rCount != 335 {
		t.Fatalf("SQLite counts = (profiles=%d, runs=%d), want (28, 335)", pCount, rCount)
	}

	// HTML page preserves join instruction, advertises SSH Verified only, and never introduces BOT/DEMO/PLACEHOLDER labels.
	pageResp, err := client.Get(api.BaseURL() + "/highscores")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(pageResp.Body)
	pageResp.Body.Close()
	html := buf.String()
	for _, forbidden := range []string{"BOT", "PLACEHOLDER", "DEMO"} {
		if strings.Contains(html, forbidden) {
			t.Fatalf("highscores.html must not contain %q label", forbidden)
		}
	}
	if !strings.Contains(html, `id="join-note"`) || !strings.Contains(html, "SSH Verified only") || !strings.Contains(html, "<b>Profile</b>") || !strings.Contains(html, "/save-codes/") {
		t.Fatalf("highscores.html missing persistent SSH Verified join instruction")
	}
}

// TestHighScoresPresentationLogicInJS extracts and executes the actual inline
// presentation functions from the embedded highscores.html via Node (when
// available) to assert all merge, sort, tie-breaking, slot-limit, ranking,
// non-mutation, unknown-model, and validation rules directly on production JS.
func TestHighScoresPresentationLogicInJS(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping direct JS presentation harness")
	}

	html := string(highscoresHTML)
	start := strings.Index(html, "const SEED_SCORE_VERSION = 1;")
	end := strings.Index(html, "const tabs = byId('tabs')")
	if start == -1 || end == -1 || end <= start {
		t.Fatalf("could not locate presentation functions block in highscores.html (start=%d end=%d)", start, end)
	}
	prodSnippet := html[start:end]

	harness := prodSnippet + `
const assert = require('node:assert/strict');

function deepFreeze(obj) {
  if (obj && typeof obj === 'object') {
    Object.freeze(obj);
    for (const v of Object.values(obj)) deepFreeze(v);
  }
  return obj;
}

function makeCol(id, name, entries, { roster_size = 12, max_score = 120000, roster_version = 1 } = {}) {
  return deepFreeze({ id, name, roster_version, roster_size, max_score, entries });
}

// 1. Payload validation rejects malformed/invalid responses (no seeds on error)
assert.equal(isValidHighScoresPayload(null), false);
assert.equal(isValidHighScoresPayload({}), false);
assert.equal(isValidHighScoresPayload({ generated_at_unix: 1, score_version: 1, collections: 'bad' }), false);
assert.equal(isValidHighScoresPayload({ generated_at_unix: 1, score_version: '1', collections: [] }), false);
assert.equal(isValidHighScoresPayload({
  generated_at_unix: 1,
  score_version: 1,
  collections: [{ id: 'grand-riviera-hotel', name: 'GRH', roster_size: 12, max_score: 120000, entries: [{ total: -1 }] }],
}), false);
assert.equal(isValidHighScoresPayload({
  generated_at_unix: 1,
  score_version: 1,
  collections: [{ id: 'grand-riviera-hotel', name: 'GRH', roster_size: 12, max_score: 120000, entries: 'bad' }],
}), false);
assert.equal(isValidHighScoresPayload({ generated_at_unix: 1700000000, score_version: 1, collections: [] }), true);

// 2. 0 real players -> exact 10 distinct arcade seeds per hotel
const expectedSeeds = {
  'grand-riviera-hotel': [
    [1,'ACE',10000],[2,'SID',8000],[3,'MAX',6500],[4,'VIC',5000],[5,'JAX',4000],
    [6,'AMY',3000],[7,'BOB',2000],[8,'ZAP',1500],[9,'C64',1000],[10,'AAA',500],
  ],
  'azure-palms-resort': [
    [1,'VIC',10000],[2,'AMY',8000],[3,'C64',6500],[4,'ZAP',5000],[5,'AAA',4000],
    [6,'MAX',3000],[7,'SID',2000],[8,'ACE',1500],[9,'BOB',1000],[10,'JAX',500],
  ],
  'starlight-lodge': [
    [1,'C64',10000],[2,'ZAP',8000],[3,'JAX',6500],[4,'BOB',5000],[5,'SID',4000],
    [6,'ACE',3000],[7,'AAA',2000],[8,'MAX',1500],[9,'VIC',1000],[10,'AMY',500],
  ],
};
for (const [id, want] of Object.entries(expectedSeeds)) {
  const col = makeCol(id, id, []);
  const got = buildDisplayEntries(col, 1).map(e => [e.rank, e.nickname, e.total]);
  assert.deepEqual(got, want, '0 real for ' + id);
}

// 3. 1 real player above all seeds -> rank 1, AAA (500) displaced from slot 11
{
  const col = makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', [{ rank: 1, nickname: 'NOVA', total: 42000 }]);
  const got = buildDisplayEntries(col, 1);
  assert.equal(got.length, 10);
  assert.deepEqual(got[0], { rank: 1, nickname: 'NOVA', total: 42000 });
  assert.deepEqual(got[1], { rank: 2, nickname: 'ACE', total: 10000 });
  assert.deepEqual(got[9], { rank: 10, nickname: 'C64', total: 1000 });
  assert.ok(!got.some(e => e.nickname === 'AAA'));
}

// 4. 3 real players mixed among seeds
{
  const col = makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', [
    { rank: 1, nickname: 'P1', total: 15000 },
    { rank: 2, nickname: 'P2', total: 7000 },
    { rank: 3, nickname: 'P3', total: 2500 },
  ]);
  const got = buildDisplayEntries(col, 1).map(e => [e.rank, e.nickname, e.total]);
  assert.deepEqual(got, [
    [1,'P1',15000],[2,'ACE',10000],[3,'SID',8000],[4,'P2',7000],[5,'MAX',6500],
    [6,'VIC',5000],[7,'JAX',4000],[8,'AMY',3000],[9,'P3',2500],[10,'BOB',2000],
  ]);
}

// 5. Zero-point real players kept below slot 10 (never sliced off!)
{
  const col = makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', [
    { rank: 1, nickname: 'ZERO_A', total: 0 },
    { rank: 1, nickname: 'ZERO_B', total: 0 },
  ]);
  const got = buildDisplayEntries(col, 1);
  assert.equal(got.length, 12);
  assert.deepEqual(got[9], { rank: 10, nickname: 'AAA', total: 500 });
  assert.deepEqual(got[10], { rank: 11, nickname: 'ZERO_A', total: 0 });
  assert.deepEqual(got[11], { rank: 11, nickname: 'ZERO_B', total: 0 });
}

// 6. Real player with same nickname as seed ("ACE") at 10,000 + player-vs-seed tie
{
  const col = makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', [
    { rank: 1, nickname: 'ACE', total: 10000 },
  ]);
  const got = buildDisplayEntries(col, 1);
  assert.equal(got.length, 10);
  assert.deepEqual(got[0], { rank: 1, nickname: 'ACE', total: 10000 });
  assert.deepEqual(got[1], { rank: 2, nickname: 'ACE', total: 10000 });
  // Seed ACE must NOT share rank 1!
  assert.equal(got.filter(e => e.rank === 1).length, 1);
}

// 7. Player-vs-player tie AND player-vs-seed tie at 10,000 -> 1, 1, 3 (seed never shares 1st!)
{
  const col = makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', [
    { rank: 1, nickname: 'ALPHA', total: 10000 },
    { rank: 1, nickname: 'BETA', total: 10000 },
    { rank: 3, nickname: 'GAMMA', total: 8000 },
    { rank: 3, nickname: 'DELTA', total: 8000 },
  ]);
  const got = buildDisplayEntries(col, 1).map(e => [e.rank, e.nickname, e.total]);
  assert.deepEqual(got.slice(0, 6), [
    [1, 'ALPHA', 10000],
    [1, 'BETA', 10000],
    [3, 'ACE', 10000],
    [4, 'GAMMA', 8000],
    [4, 'DELTA', 8000],
    [6, 'SID', 8000],
  ]);
}

// 8. 10/11 boundary: 9 real >= 10,000 + 1 real at 9,000 -> seed ACE stays at slot 10, real 9,000 kept at slot 11
{
  const entries = [];
  for (let i = 1; i <= 9; i++) entries.push({ rank: i, nickname: 'TOP' + i, total: 20000 - i * 100 });
  entries.push({ rank: 10, nickname: 'LOW10', total: 9000 });
  const col = makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', entries);
  const got = buildDisplayEntries(col, 1);
  assert.equal(got.length, 11);
  assert.deepEqual(got[9], { rank: 10, nickname: 'ACE', total: 10000 });
  assert.deepEqual(got[10], { rank: 11, nickname: 'LOW10', total: 9000 });
}

// 9. Full eviction: 10 real players >= 10,000 (including exact 10,000) -> 0 seeds
{
  const entries = [];
  for (let i = 1; i <= 10; i++) entries.push({ rank: 1, nickname: 'P' + i, total: 10000 });
  const col = makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', entries);
  const got = buildDisplayEntries(col, 1);
  assert.equal(got.length, 10);
  assert.ok(got.every(e => e.nickname.startsWith('P')));
  assert.ok(got.every(e => e.rank === 1));
}

// 10. 10 real >= 10,000 + 1 real at 5,000 -> 11 real, 0 seeds
{
  const entries = [];
  for (let i = 1; i <= 10; i++) entries.push({ rank: i, nickname: 'P' + i, total: 30000 - i * 500 });
  entries.push({ rank: 11, nickname: 'P11', total: 5000 });
  const col = makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', entries);
  const got = buildDisplayEntries(col, 1);
  assert.equal(got.length, 11);
  assert.ok(got.every(e => e.nickname.startsWith('P')));
  assert.deepEqual(got[10], { rank: 11, nickname: 'P11', total: 5000 });
}

// 11. 25 real players below 8,000 + 2 high seeds (ACE 10,000, SID 8,000) -> 27 displayed rows!
{
  const entries = [];
  for (let i = 0; i < 25; i++) entries.push({ rank: i + 1, nickname: 'R' + String(i + 1).padStart(2, '0'), total: 7900 - i * 50 });
  const col = makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', entries);
  const got = buildDisplayEntries(col, 1);
  assert.equal(got.length, 27);
  assert.deepEqual(got[0], { rank: 1, nickname: 'ACE', total: 10000 });
  assert.deepEqual(got[1], { rank: 2, nickname: 'SID', total: 8000 });
  assert.deepEqual(got[2], { rank: 3, nickname: 'R01', total: 7900 });
  assert.deepEqual(got[26], { rank: 27, nickname: 'R25', total: 6700 });
}

// 12. Unknown collection ID & unknown score model -> real rows only, 0 seeds
{
  const unknownColEmpty = makeCol('neon-oasis', 'Neon Oasis', []);
  assert.deepEqual(buildDisplayEntries(unknownColEmpty, 1), []);

  const protoCol = makeCol('toString', 'Proto', []);
  assert.deepEqual(buildDisplayEntries(protoCol, 1), []);

  const unknownVersion = makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', [{ rank: 1, nickname: 'V2', total: 50 }]);
  assert.deepEqual(buildDisplayEntries(unknownVersion, 2), [{ rank: 1, nickname: 'V2', total: 50 }]);

  const unknownMax = makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', [], { max_score: 60000, roster_size: 6 });
  assert.deepEqual(buildDisplayEntries(unknownMax, 1), []);
}

// 13. Deterministic stability and non-mutation across repeated calls
{
  const raw = deepFreeze([
    makeCol('grand-riviera-hotel', 'Grand Riviera Hotel', [{ rank: 1, nickname: 'ZED', total: 6500 }]),
    makeCol('azure-palms-resort', 'Azure Palms Resort', []),
    makeCol('starlight-lodge', 'Starlight Lodge', []),
  ]);
  const a = buildDisplayCollections(raw, 1);
  const b = buildDisplayCollections(raw, 1);
  assert.deepEqual(a, b);
  assert.notStrictEqual(a[0].entries, raw[0].entries);
}

console.log('ALL_JS_PRESENTATION_ASSERTIONS_PASSED');
`

	cmd := exec.Command(nodeBin, "-e", harness)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("JS presentation harness failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL_JS_PRESENTATION_ASSERTIONS_PASSED") {
		t.Fatalf("unexpected JS harness output: %s", string(out))
	}
}

func TestHighScoresWebAndTerminalSeedParity(t *testing.T) {
	html := string(highscoresHTML)
	start := strings.Index(html, "const SEED_SCORE_VERSION = 1;")
	end := strings.Index(html, "const tabs = byId('tabs')")
	if start == -1 || end == -1 || end <= start {
		t.Fatalf("could not locate presentation block in highscores.html")
	}
	prodSnippet := html[start:end]

	// Pure-Go verification: every collection's empty-board terminal seeds must
	// match ARCADE_SEEDS in highscores.html in exact order and score.
	for _, col := range []ui.CollectionID{
		ui.CollectionGrandRivieraHotel,
		ui.CollectionAzurePalmsResort,
		ui.CollectionStarlightLodge,
	} {
		marker := fmt.Sprintf("'%s': Object.freeze([", string(col))
		idx := strings.Index(prodSnippet, marker)
		if idx < 0 {
			t.Fatalf("missing ARCADE_SEEDS block for %s in highscores.html", col)
		}
		block := prodSnippet[idx+len(marker):]
		closeIdx := strings.Index(block, "]),")
		if closeIdx < 0 {
			t.Fatalf("unterminated ARCADE_SEEDS block for %s", col)
		}
		block = block[:closeIdx]
		got := ui.HighScoresDisplayEntries(ui.CollectionHighScores{
			ID:         col,
			RosterSize: 12,
			MaxScore:   120000,
		}, progress.RoyalScoreVersion)
		if len(got) != 10 {
			t.Fatalf("%s: got %d seeds, want 10", col, len(got))
		}
		pos := 0
		for i, e := range got {
			needle := fmt.Sprintf("{ nickname: '%s', total: %d }", e.Nickname, e.Total)
			found := strings.Index(block[pos:], needle)
			if found < 0 {
				t.Fatalf("%s row %d (%s): missing in highscores.html ARCADE_SEEDS", col, i+1, needle)
			}
			pos += found + len(needle)
		}
	}

	nodeBin, err := exec.LookPath("node")
	if err != nil {
		return
	}

	type jsEntry struct {
		Rank     int    `json:"rank"`
		Nickname string `json:"nickname"`
		Total    int    `json:"total"`
	}
	cases := []struct {
		name string
		col  ui.CollectionID
		real []ui.HighScoreEntry
	}{
		{"grand-empty", ui.CollectionGrandRivieraHotel, nil},
		{"azure-empty", ui.CollectionAzurePalmsResort, nil},
		{"starlight-empty", ui.CollectionStarlightLodge, nil},
		{"grand-tie-and-top", ui.CollectionGrandRivieraHotel, []ui.HighScoreEntry{
			{Rank: 1, Nickname: "NORIN", Total: 118500},
			{Rank: 2, Nickname: "TIED1", Total: 10000},
			{Rank: 2, Nickname: "TIED2", Total: 10000},
		}},
	}
	for _, tc := range cases {
		rawReal := make([]jsEntry, len(tc.real))
		for i, e := range tc.real {
			rawReal[i] = jsEntry{Rank: e.Rank, Nickname: e.Nickname, Total: e.Total}
		}
		realJSON, _ := json.Marshal(rawReal)
		script := fmt.Sprintf(`%s
const col = { id: %q, name: "col", roster_size: 12, max_score: 120000, entries: %s };
console.log(JSON.stringify(buildDisplayEntries(col, 1).slice(0, 10)));
`, prodSnippet, string(tc.col), string(realJSON))
		out, err := exec.Command(nodeBin, "-e", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: node failed: %v\n%s", tc.name, err, string(out))
		}
		var webTop []jsEntry
		if err := json.Unmarshal(out, &webTop); err != nil {
			t.Fatalf("%s: parse node json: %v\n%s", tc.name, err, string(out))
		}
		termTop := ui.HighScoresDisplayEntries(ui.CollectionHighScores{
			ID:         tc.col,
			RosterSize: 12,
			MaxScore:   120000,
			Entries:    tc.real,
		}, progress.RoyalScoreVersion)
		if len(termTop) != len(webTop) {
			t.Fatalf("%s: len mismatch term=%d web=%d", tc.name, len(termTop), len(webTop))
		}
		for i := range webTop {
			if termTop[i].Rank != webTop[i].Rank || termTop[i].Nickname != webTop[i].Nickname || termTop[i].Total != webTop[i].Total {
				t.Fatalf("%s row %d mismatch: term=%+v web=%+v", tc.name, i, termTop[i], webTop[i])
			}
		}
	}
}
