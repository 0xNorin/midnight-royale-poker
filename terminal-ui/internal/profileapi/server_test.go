package profileapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	profilesqlite "midnight-royale/internal/profile/sqlite"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/ui"
)

func randHexID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:])
}

func TestProfileAPIAndPublicHighScoresLifecycle(t *testing.T) {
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
	defer st.Close()

	api, err := Start(st, Options{
		Listen:     "127.0.0.1:0",
		CORSOrigin: "https://0xnorin.app",
		CacheTTL:   5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Shutdown(ctx)

	client := &http.Client{Timeout: 5 * time.Second}

	// 1. Create profile via HTTP with initial local earned image.
	createBody, _ := json.Marshal(createRequest{
		Nickname: "retro_64",
		Images: []imagePayload{
			{CollectionID: progress.GrandRivieraHotel, CharacterID: "amy", Image: 2, EarnedAtUnix: time.Now().Unix()},
		},
	})
	resp, err := client.Post(api.BaseURL()+"/api/profile/create", "application/json", bytes.NewReader(createBody))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("private Cache-Control = %q, want no-store", got)
	}
	var created createResponse
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if created.SaveCode == "" || created.Snapshot.Nickname != "RETRO_64" || !created.Snapshot.Public {
		t.Fatalf("unexpected create response: %+v", created)
	}

	// 2. Complete all 12 Grand Riviera opponents via /api/profile/sync (source forced to desktop).
	grRoster := ui.ProfileCatalog().Roster(progress.GrandRivieraHotel)
	var batchRuns []runPayload
	for i, cid := range grRoster {
		batchRuns = append(batchRuns, runPayload{
			RunID:           randHexID(t),
			CollectionID:    progress.GrandRivieraHotel,
			CharacterID:     cid,
			ScoreVersion:    progress.RoyalScoreVersion,
			LostHands:       i % 4, // scores 10000, 9750, 9500, 9250 x3 = 115,500
			LostStages:      0,
			CompletedAtUnix: time.Now().Unix(),
		})
	}
	syncBody, _ := json.Marshal(syncRequest{Runs: batchRuns})
	reqSync, _ := http.NewRequest(http.MethodPost, api.BaseURL()+"/api/profile/sync", bytes.NewReader(syncBody))
	reqSync.Header.Set("Authorization", "Bearer "+created.SaveCode)
	reqSync.Header.Set("Content-Type", "application/json")
	syncResp, err := client.Do(reqSync)
	if err != nil {
		t.Fatal(err)
	}
	syncResp.Body.Close()
	if syncResp.StatusCode != http.StatusOK {
		t.Fatalf("sync status = %d, want 200", syncResp.StatusCode)
	}

	// 3. Switch visibility to Private via PATCH /api/profile/visibility and verify
	//    it does NOT leak to /api/highscores while private.
	privBody, _ := json.Marshal(visibilityRequest{Public: false})
	reqPriv, _ := http.NewRequest(http.MethodPatch, api.BaseURL()+"/api/profile/visibility", bytes.NewReader(privBody))
	reqPriv.Header.Set("Authorization", "Bearer "+created.SaveCode)
	reqPriv.Header.Set("Content-Type", "application/json")
	privResp, err := client.Do(reqPriv)
	if err != nil {
		t.Fatal(err)
	}
	privResp.Body.Close()
	if privResp.StatusCode != http.StatusOK {
		t.Fatalf("private visibility status = %d, want 200", privResp.StatusCode)
	}

	hsResp1, err := client.Get(api.BaseURL() + "/api/highscores")
	if err != nil {
		t.Fatal(err)
	}
	var hs1 highScoresResponse
	_ = json.NewDecoder(hsResp1.Body).Decode(&hs1)
	hsResp1.Body.Close()
	if hsResp1.StatusCode != http.StatusOK {
		t.Fatalf("highscores status = %d", hsResp1.StatusCode)
	}
	if len(hs1.Collections) != 3 || len(hs1.Collections[0].Entries) != 0 {
		t.Fatalf("private profile leaked to /api/highscores: %+v", hs1)
	}

	// 4. Opt back into public leaderboard via PATCH /api/profile/visibility.
	visBody, _ := json.Marshal(visibilityRequest{Public: true})
	reqVis, _ := http.NewRequest(http.MethodPatch, api.BaseURL()+"/api/profile/visibility", bytes.NewReader(visBody))
	reqVis.Header.Set("Authorization", "Bearer "+created.SaveCode)
	reqVis.Header.Set("Content-Type", "application/json")
	visResp, err := client.Do(reqVis)
	if err != nil {
		t.Fatal(err)
	}
	visResp.Body.Close()
	if visResp.StatusCode != http.StatusOK {
		t.Fatalf("visibility status = %d, want 200", visResp.StatusCode)
	}

	// 5. Public /api/highscores now includes ONLY rank, nickname, total (NEVER code/digest/id) + CORS header!
	reqHS, _ := http.NewRequest(http.MethodGet, api.BaseURL()+"/api/highscores", nil)
	reqHS.Header.Set("Origin", "https://0xnorin.app")
	hsResp2, err := client.Do(reqHS)
	if err != nil {
		t.Fatal(err)
	}
	if got := hsResp2.Header.Get("Access-Control-Allow-Origin"); got != "https://0xnorin.app" {
		t.Fatalf("CORS header = %q, want https://0xnorin.app", got)
	}
	var rawBuf bytes.Buffer
	_, _ = rawBuf.ReadFrom(hsResp2.Body)
	hsResp2.Body.Close()
	rawJSON := rawBuf.String()
	if strings.Contains(rawJSON, created.SaveCode) || strings.Contains(rawJSON, "code_digest") || strings.Contains(rawJSON, "profile_id") {
		t.Fatalf("secret or internal field leaked in /api/highscores: %s", rawJSON)
	}
	var hs2 highScoresResponse
	if err := json.Unmarshal([]byte(rawJSON), &hs2); err != nil {
		t.Fatal(err)
	}
	if len(hs2.Collections[0].Entries) != 1 || hs2.Collections[0].Entries[0].Nickname != "RETRO_64" || hs2.Collections[0].Entries[0].Total != 115500 {
		t.Fatalf("unexpected public leaderboard entry: %+v", hs2.Collections[0].Entries)
	}

	// 6. C64 / Arcade Hall of Fame HTML page serves cleanly with unified 0xNorin header & self-hosted IBM Plex Mono fonts.
	pageResp, err := client.Get(api.BaseURL() + "/highscores")
	if err != nil {
		t.Fatal(err)
	}
	var pageBuf bytes.Buffer
	_, _ = pageBuf.ReadFrom(pageResp.Body)
	pageResp.Body.Close()
	pageHTML := pageBuf.String()
	if pageResp.StatusCode != http.StatusOK ||
		!strings.Contains(pageHTML, "Hall of Fame") ||
		!strings.Contains(pageHTML, `href="https://0xnorin.app/midnight-royale/"`) ||
		!strings.Contains(pageHTML, `href="https://0xnorin.app/docs/"`) ||
		!strings.Contains(pageHTML, `href="https://0xnorin.app/blog/"`) ||
		!strings.Contains(pageHTML, `data-xmenu`) ||
		!strings.Contains(pageHTML, "/save-codes/") {
		t.Fatalf("retro highscores page missing expected content: status=%d", pageResp.StatusCode)
	}
	fontResp, err := client.Get(api.BaseURL() + "/highscores/fonts/ibm-plex-mono-400.woff2")
	if err != nil {
		t.Fatal(err)
	}
	fontResp.Body.Close()
	if fontResp.StatusCode != http.StatusOK || fontResp.Header.Get("Content-Type") != "font/woff2" {
		t.Fatalf("self-hosted IBM Plex Mono font failed: status=%d ct=%q", fontResp.StatusCode, fontResp.Header.Get("Content-Type"))
	}
	badFontResp, err := client.Get(api.BaseURL() + "/highscores/fonts/nope.woff2")
	if err != nil {
		t.Fatal(err)
	}
	badFontResp.Body.Close()
	if badFontResp.StatusCode != http.StatusNotFound {
		t.Fatalf("unexpected font allowlist status = %d, want 404", badFontResp.StatusCode)
	}

	// 7. Single-writer protection: while an SSH session holds this profile open, HTTP gets 409 Conflict!
	sshSess := st.NewSession("10.0.0.9")
	if _, err := sshSess.PrepareRestore(ctx, created.SaveCode); err != nil {
		t.Fatal(err)
	}
	reqSnap, _ := http.NewRequest(http.MethodGet, api.BaseURL()+"/api/profile/snapshot", nil)
	reqSnap.Header.Set("Authorization", "Bearer "+created.SaveCode)
	conflictResp, err := client.Do(reqSnap)
	if err != nil {
		t.Fatal(err)
	}
	conflictResp.Body.Close()
	if conflictResp.StatusCode != http.StatusConflict {
		t.Fatalf("HTTP during active SSH reservation status = %d, want 409", conflictResp.StatusCode)
	}
	_ = sshSess.Close()

	// 8. After SSH closes, HTTP rotate & delete succeed cleanly!
	reqRot, _ := http.NewRequest(http.MethodPost, api.BaseURL()+"/api/profile/rotate", nil)
	reqRot.Header.Set("Authorization", "Bearer "+created.SaveCode)
	rotResp, err := client.Do(reqRot)
	if err != nil {
		t.Fatal(err)
	}
	var rot rotateResponse
	_ = json.NewDecoder(rotResp.Body).Decode(&rot)
	rotResp.Body.Close()
	if rotResp.StatusCode != http.StatusOK || rot.SaveCode == "" || rot.SaveCode == created.SaveCode {
		t.Fatalf("rotate failed: status=%d body=%+v", rotResp.StatusCode, rot)
	}

	reqDel, _ := http.NewRequest(http.MethodDelete, api.BaseURL()+"/api/profile", nil)
	reqDel.Header.Set("Authorization", "Bearer "+rot.SaveCode)
	delResp, err := client.Do(reqDel)
	if err != nil {
		t.Fatal(err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", delResp.StatusCode)
	}
	// Verify deleted profile vanishes from /api/highscores immediately.
	hsResp3, _ := client.Get(api.BaseURL() + "/api/highscores")
	var hs3 highScoresResponse
	_ = json.NewDecoder(hsResp3.Body).Decode(&hs3)
	hsResp3.Body.Close()
	if len(hs3.Collections[0].Entries) != 0 {
		t.Fatalf("deleted profile remained on /api/highscores: %+v", hs3.Collections[0].Entries)
	}
}
