//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"midnight-royale/internal/profile"
	"midnight-royale/internal/progress"
)

// countingProfileServer is a self-contained local HTTP test server implementing
// Midnight Royale's /api/profile/* and /api/highscores endpoints while logging
// ONLY HTTP methods, paths (without query parameters), and counts.
type countingProfileServer struct {
	mu       sync.Mutex
	counts   map[string]int
	log      []string
	failAll  bool
	profiles map[string]profile.Snapshot // formatted code -> snapshot
	srv      *httptest.Server
}

func newCountingProfileServer(t *testing.T) *countingProfileServer {
	t.Helper()
	cs := &countingProfileServer{
		counts:   map[string]int{},
		profiles: map[string]profile.Snapshot{},
	}
	cs.srv = httptest.NewServer(http.HandlerFunc(cs.serveHTTP))
	t.Cleanup(cs.srv.Close)
	return cs
}

func (cs *countingProfileServer) URL() string { return cs.srv.URL }

func (cs *countingProfileServer) SetFailAll(v bool) {
	cs.mu.Lock()
	cs.failAll = v
	cs.mu.Unlock()
}

func (cs *countingProfileServer) ResetCounts() {
	cs.mu.Lock()
	cs.counts = map[string]int{}
	cs.log = nil
	cs.mu.Unlock()
}

func (cs *countingProfileServer) Total() int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	total := 0
	for _, n := range cs.counts {
		total += n
	}
	return total
}

func (cs *countingProfileServer) Count(method, path string) int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.counts[method+" "+path]
}

func (cs *countingProfileServer) ProfileCallCount() int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	n := 0
	for k, v := range cs.counts {
		if strings.Contains(k, " /api/profile") {
			n += v
		}
	}
	return n
}

func (cs *countingProfileServer) Summary() string {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if len(cs.counts) == 0 {
		return "none (0 requests)"
	}
	var parts []string
	for k, v := range cs.counts {
		parts = append(parts, fmt.Sprintf("%s=%d", k, v))
	}
	return strings.Join(parts, ", ")
}

func (cs *countingProfileServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	// Record ONLY method and path without query parameters or secrets.
	key := r.Method + " " + r.URL.Path
	cs.mu.Lock()
	cs.counts[key]++
	cs.log = append(cs.log, key)
	fail := cs.failAll
	cs.mu.Unlock()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if fail {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"code":"storage_unavailable","message":"simulated failure"}`))
		return
	}

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/highscores":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"generated_at_unix": time.Now().UTC().Unix(),
			"score_version":     progress.RoyalScoreVersion,
			"collections": []map[string]any{
				{"id": progress.GrandRivieraHotel, "name": "Grand Riviera Hotel Collection", "roster_size": 12, "max_score": 120000, "entries": []any{}},
			},
		})
	case r.Method == http.MethodPost && r.URL.Path == "/api/profile/create":
		var req struct {
			Nickname string `json:"nickname"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req)
		_, formatted, _, err := profile.GenerateCode(nil)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		snap := profile.Snapshot{
			Attached:      true,
			Nickname:      req.Nickname,
			Public:        false,
			Data:          progress.NewData(),
			RetentionDays: profile.DefaultRetentionDays,
		}
		cs.mu.Lock()
		cs.profiles[formatted] = snap.Clone()
		cs.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"save_code": formatted,
			"snapshot":  snap,
		})
	case r.Method == http.MethodGet && r.URL.Path == "/api/profile/snapshot":
		code := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		cs.mu.Lock()
		snap, ok := cs.profiles[code]
		cs.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"code_not_recognized"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"snapshot": snap})
	case r.Method == http.MethodPost && r.URL.Path == "/api/profile/sync":
		code := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		cs.mu.Lock()
		snap, ok := cs.profiles[code]
		cs.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"code_not_recognized"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"snapshot": snap})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func openLinuxPTY(cols, rows uint16) (master *os.File, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	unlock := int(0)
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, unlock); err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	slavePath := fmt.Sprintf("/dev/pts/%d", n)
	slave, err = os.OpenFile(slavePath, os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	ws := &unix.Winsize{Row: rows, Col: cols}
	if err := unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, ws); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

type ptySession struct {
	cmd    *exec.Cmd
	master *os.File
	bufMu  sync.Mutex
	buf    bytes.Buffer
	done   chan error
}

func startBinaryInPTY(t *testing.T, bin string, args []string, extraEnv []string) *ptySession {
	t.Helper()
	master, slave, err := openLinuxPTY(104, 40)
	if err != nil {
		t.Fatalf("openLinuxPTY: %v", err)
	}
	cmd := exec.Command(bin, args...)
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	cmd.Env = extraEnv
	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		_ = master.Close()
		t.Fatalf("start %s: %v", bin, err)
	}
	_ = slave.Close()

	ps := &ptySession{
		cmd:    cmd,
		master: master,
		done:   make(chan error, 1),
	}
	go func() {
		tmp := make([]byte, 4096)
		for {
			n, rerr := master.Read(tmp)
			if n > 0 {
				ps.bufMu.Lock()
				ps.buf.Write(tmp[:n])
				ps.bufMu.Unlock()
			}
			if rerr != nil {
				return
			}
		}
	}()
	go func() {
		ps.done <- cmd.Wait()
	}()
	t.Cleanup(func() {
		ps.Kill()
	})
	return ps
}

func (p *ptySession) Send(s string) {
	_, _ = p.master.Write([]byte(s))
}

func (p *ptySession) Output() string {
	p.bufMu.Lock()
	defer p.bufMu.Unlock()
	return p.buf.String()
}

func (p *ptySession) WaitOutputContains(substr string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(p.Output(), substr) {
			return true
		}
		time.Sleep(30 * time.Millisecond)
	}
	return false
}

func (p *ptySession) QuitCleanly(t *testing.T) {
	t.Helper()
	// First 'q' opens exit screen; Enter terminates cleanly.
	p.Send("q")
	time.Sleep(180 * time.Millisecond)
	p.Send("\r")
	select {
	case err := <-p.done:
		_ = p.master.Close()
		if err != nil {
			t.Fatalf("binary exited with error: %v", err)
		}
	case <-time.After(5 * time.Second):
		p.Kill()
		t.Fatalf("binary did not exit cleanly within 5s")
	}
}

func (p *ptySession) Kill() {
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	if p.master != nil {
		_ = p.master.Close()
	}
}

func isolatedEnv(homeDir string, profileURL string, extra ...string) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + homeDir,
		"XDG_CONFIG_HOME=" + filepath.Join(homeDir, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(homeDir, ".local", "share"),
		"XDG_CACHE_HOME=" + filepath.Join(homeDir, ".cache"),
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"PULSE_SERVER=unix:/nonexistent/pulse.sock",
		"HTTP_PROXY=",
		"HTTPS_PROXY=",
		"ALL_PROXY=",
		"NO_PROXY=",
	}
	if profileURL != "" {
		env = append(env, "MR_PROFILE_URL="+profileURL)
	}
	env = append(env, extra...)
	return env
}

func buildRealDesktopBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "midnight-royale")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build desktop binary failed: %v\n%s", err, string(out))
	}
	return bin
}

func waitForCondition(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(30 * time.Millisecond)
	}
	return false
}

func TestOfflineBinaryPTYEndToEnd(t *testing.T) {
	bin := buildRealDesktopBinary(t)
	srv := newCountingProfileServer(t)

	// 1. Fresh install: 2.5s idle before keypress, 18+ age gate, local navigation, clean exit -> 0 HTTP requests.
	t.Run("fresh-install-zero-requests", func(t *testing.T) {
		srv.ResetCounts()
		home := t.TempDir()
		p := startBinaryInPTY(t, bin, []string{"--reduced-motion"}, isolatedEnv(home, srv.URL()))

		// Wait 3s with ZERO keypresses (old 2.4.0 fired POST /api/profile/create after ~250ms).
		time.Sleep(3000 * time.Millisecond)
		if got := srv.Total(); got != 0 {
			t.Fatalf("idle startup made %d HTTP requests before any keypress: %s", got, srv.Summary())
		}

		// Enter -> Check-in + 18+ gate. Wait 500ms -> still 0 HTTP requests.
		p.Send("\r")
		if !p.WaitOutputContains("C H E C K   I N", 3*time.Second) {
			t.Fatalf("did not reach Check-in gate")
		}
		time.Sleep(500 * time.Millisecond)
		if got := srv.Total(); got != 0 {
			t.Fatalf("Check-in gate made %d HTTP requests: %s", got, srv.Summary())
		}

		// Confirm 18+ -> collection -> select -> intro -> table (local play).
		p.Send("\r")
		if !p.WaitOutputContains("Online High Scores", 3*time.Second) {
			t.Fatalf("did not reach collection screen")
		}
		time.Sleep(600 * time.Millisecond)
		p.Send("\r") // select
		time.Sleep(200 * time.Millisecond)
		p.Send("\r") // intro
		time.Sleep(200 * time.Millisecond)
		p.Send("\r") // start real poker table locally
		time.Sleep(600 * time.Millisecond)
		if got := srv.Total(); got != 0 {
			t.Fatalf("local play made %d HTTP requests: %s", got, srv.Summary())
		}

		p.QuitCleanly(t)
		time.Sleep(300 * time.Millisecond)
		if got := srv.Total(); got != 0 {
			t.Fatalf("exit triggered %d HTTP requests: %s", got, srv.Summary())
		}
		t.Logf("fresh-install requests: %s", srv.Summary())

		dataDir := filepath.Join(home, ".local", "share", "MidnightRoyale")
		for _, fn := range []string{"profile.code", "profile.outbox.json", "profile.sync.json"} {
			if _, err := os.Stat(filepath.Join(dataDir, fn)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected file %s created without opt-in", fn)
			}
		}
	})

	// 2. Upgraded 2.4.0 user with existing adult-content.json, profile.code, and pending profile.outbox.json -> 0 requests & files untouched.
	t.Run("upgraded-profile-with-pending-queue-zero-requests", func(t *testing.T) {
		srv.ResetCounts()
		home := t.TempDir()
		dataDir := filepath.Join(home, ".local", "share", "MidnightRoyale")
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			t.Fatal(err)
		}
		_, code, _, _ := profile.GenerateCode(nil)
		codeBytes := []byte(code + "\n")
		outboxBytes := []byte(`{"images":[{"collection_id":"grand-riviera-hotel","character_id":"amy","image":2,"earned_at_unix":1750000000}],"runs":[{"run_id":"0123456789abcdef0123456789abcdef","collection_id":"grand-riviera-hotel","character_id":"amy","score_version":1,"lost_hands":1,"lost_stages":0,"completed_at_unix":1750000001}]}`)
		_ = os.WriteFile(filepath.Join(dataDir, "adult-content.json"), []byte(`{"version":1,"adult_content_accepted":true}`+"\n"), 0o600)
		_ = os.WriteFile(filepath.Join(dataDir, "profile.code"), codeBytes, 0o600)
		_ = os.WriteFile(filepath.Join(dataDir, "profile.outbox.json"), outboxBytes, 0o600)

		p := startBinaryInPTY(t, bin, []string{"--reduced-motion"}, isolatedEnv(home, srv.URL()))
		time.Sleep(1200 * time.Millisecond)
		p.Send("\r") // past opening into Check-in (saved adult-content.json must NOT skip Check-in!)
		if !p.WaitOutputContains("C H E C K   I N", 3*time.Second) {
			t.Fatalf("upgraded install skipped Check-in gate")
		}
		time.Sleep(400 * time.Millisecond)
		if got := srv.Total(); got != 0 {
			t.Fatalf("upgraded install made %d HTTP requests on Check-in: %s", got, srv.Summary())
		}
		p.Send("\r") // confirm default SFW + 18+ -> collection
		if !p.WaitOutputContains("Profile", 3*time.Second) {
			t.Fatalf("did not reach collection screen")
		}
		time.Sleep(600 * time.Millisecond)
		// Open Profile -> see Local mode -> enter Create -> Cancel cleanly -> close Profile!
		p.Send("p")
		if !p.WaitOutputContains("LOCAL MODE", 3*time.Second) {
			t.Fatalf("upgraded install did not show LOCAL MODE in Profile")
		}
		p.Send("\t\r") // focus Create new profile (after Resume saved code) -> open Create form
		if !p.WaitOutputContains("CREATE SAVE CODE", 3*time.Second) {
			t.Fatalf("upgraded install did not open Create form")
		}
		p.Send("\x1b") // Cancel back to Local Mode
		time.Sleep(150 * time.Millisecond)
		p.Send("\x1b") // Esc back to collection
		time.Sleep(200 * time.Millisecond)
		p.QuitCleanly(t)

		if got := srv.Total(); got != 0 {
			t.Fatalf("upgraded install made %d HTTP requests: %s", got, srv.Summary())
		}
		t.Logf("upgraded-profile+cancel requests: %s", srv.Summary())
		if got, err := os.ReadFile(filepath.Join(dataDir, "profile.code")); err != nil || !bytes.Equal(got, codeBytes) {
			t.Fatalf("profile.code altered on upgraded local run")
		}
		if got, err := os.ReadFile(filepath.Join(dataDir, "profile.outbox.json")); err != nil || !bytes.Equal(got, outboxBytes) {
			t.Fatalf("profile.outbox.json altered on upgraded local run")
		}
	})

	// 2b. Corrupt profile.sync.json fails closed to Local mode with 0 HTTP requests.
	t.Run("corrupt-sync-setting-fails-closed", func(t *testing.T) {
		srv.ResetCounts()
		home := t.TempDir()
		dataDir := filepath.Join(home, ".local", "share", "MidnightRoyale")
		_ = os.MkdirAll(dataDir, 0o700)
		_, code, _, _ := profile.GenerateCode(nil)
		_ = os.WriteFile(filepath.Join(dataDir, "adult-content.json"), []byte(`{"version":1,"adult_content_accepted":true}`+"\n"), 0o600)
		_ = os.WriteFile(filepath.Join(dataDir, "profile.code"), []byte(code+"\n"), 0o600)
		_ = os.WriteFile(filepath.Join(dataDir, "profile.sync.json"), []byte(`{"version":1,"sync_enabled":true,"corrupt":1}`), 0o600)

		p := startBinaryInPTY(t, bin, []string{"--reduced-motion"}, isolatedEnv(home, srv.URL()))
		time.Sleep(500 * time.Millisecond)
		p.Send("\r") // Check-in
		if !p.WaitOutputContains("C H E C K   I N", 3*time.Second) {
			t.Fatalf("corrupt-sync: did not reach Check-in")
		}
		time.Sleep(350 * time.Millisecond)
		p.Send("\r") // confirm SFW -> collection
		if !p.WaitOutputContains("Profile", 3*time.Second) {
			t.Fatalf("corrupt-sync: did not reach collection")
		}
		time.Sleep(500 * time.Millisecond)
		p.Send("p")
		if !p.WaitOutputContains("Unreadable sync setting", 3*time.Second) {
			t.Fatalf("corrupt-sync: Profile modal did not warn about unreadable sync setting")
		}
		p.Send("\x1b")
		time.Sleep(150 * time.Millisecond)
		p.QuitCleanly(t)
		if got := srv.Total(); got != 0 {
			t.Fatalf("corrupt-sync made %d HTTP requests: %s", got, srv.Summary())
		}
		t.Logf("corrupt-sync requests: %s", srv.Summary())
	})

	// 3. Manual High Scores visit makes ONLY GET /api/highscores and NEVER creates a profile or enables sync.
	t.Run("manual-highscores-never-creates-profile", func(t *testing.T) {
		srv.ResetCounts()
		home := t.TempDir()
		dataDir := filepath.Join(home, ".local", "share", "MidnightRoyale")
		_ = os.MkdirAll(dataDir, 0o700)
		_ = os.WriteFile(filepath.Join(dataDir, "adult-content.json"), []byte(`{"version":1,"adult_content_accepted":true}`+"\n"), 0o600)

		p := startBinaryInPTY(t, bin, []string{"--reduced-motion"}, isolatedEnv(home, srv.URL()))
		time.Sleep(400 * time.Millisecond)
		p.Send("\r") // Check-in
		if !p.WaitOutputContains("C H E C K   I N", 3*time.Second) {
			t.Fatalf("did not reach Check-in")
		}
		time.Sleep(350 * time.Millisecond)
		p.Send("\r") // confirm SFW -> collection
		if !p.WaitOutputContains("Online High Scores", 3*time.Second) {
			t.Fatalf("did not reach collection")
		}
		if srv.Total() != 0 {
			t.Fatalf("unexpected requests before pressing H: %s", srv.Summary())
		}
		p.Send("h") // manual online high scores
		if !waitForCondition(3*time.Second, func() bool { return srv.Count("GET", "/api/highscores") == 1 }) {
			t.Fatalf("expected GET /api/highscores after pressing H; got: %s", srv.Summary())
		}
		p.Send("\x1b") // close high scores
		time.Sleep(300 * time.Millisecond)
		p.QuitCleanly(t)

		if srv.ProfileCallCount() != 0 {
			t.Fatalf("manual High Scores triggered profile API calls: %s", srv.Summary())
		}
		t.Logf("manual-highscores requests: %s", srv.Summary())
		if _, err := os.Stat(filepath.Join(dataDir, "profile.code")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("manual High Scores created profile.code")
		}
	})

	// 4. Server error (503) during opt-in keeps client strictly local with no retry on exit.
	t.Run("opt-in-server-error-stays-local", func(t *testing.T) {
		srv.ResetCounts()
		srv.SetFailAll(true)
		defer srv.SetFailAll(false)

		home := t.TempDir()
		dataDir := filepath.Join(home, ".local", "share", "MidnightRoyale")
		_ = os.MkdirAll(dataDir, 0o700)
		_ = os.WriteFile(filepath.Join(dataDir, "adult-content.json"), []byte(`{"version":1,"adult_content_accepted":true}`+"\n"), 0o600)

		p := startBinaryInPTY(t, bin, []string{"--reduced-motion"}, isolatedEnv(home, srv.URL()))
		time.Sleep(350 * time.Millisecond)
		p.Send("\r") // Check-in
		if !p.WaitOutputContains("C H E C K   I N", 3*time.Second) {
			t.Fatalf("did not reach Check-in")
		}
		time.Sleep(350 * time.Millisecond)
		p.Send("\r") // confirm SFW -> collection
		if !p.WaitOutputContains("Profile", 3*time.Second) {
			t.Fatalf("did not reach collection")
		}
		p.Send("p") // open Local Mode
		if !p.WaitOutputContains("Create new profile", 3*time.Second) {
			t.Fatalf("did not open Local Mode")
		}
		p.Send("\r") // open Create form (focus 0 = nickname)
		if !p.WaitOutputContains("CREATE SAVE CODE", 3*time.Second) {
			t.Fatalf("did not open Create form")
		}
		p.Send("\r") // submit empty nickname -> hits 503
		if !waitForCondition(3*time.Second, func() bool { return srv.Count("POST", "/api/profile/create") == 1 }) {
			t.Fatalf("expected POST /api/profile/create; got: %s", srv.Summary())
		}
		if !p.WaitOutputContains("Still playing locally", 3*time.Second) {
			t.Fatalf("did not show local fallback error on 503")
		}
		p.Send("\x1b") // back to Local
		time.Sleep(150 * time.Millisecond)
		p.Send("\x1b") // close Profile
		time.Sleep(150 * time.Millisecond)
		p.QuitCleanly(t)

		if srv.Total() != 1 {
			t.Fatalf("expected only the single failed opt-in request, got %d (%s)", srv.Total(), srv.Summary())
		}
		for _, fn := range []string{"profile.code", "profile.sync.json"} {
			if _, err := os.Stat(filepath.Join(dataDir, fn)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failed 503 opt-in unexpectedly created %s", fn)
			}
		}
	})

	// 5. Active opt-in (Remember=On) -> Restart (0 calls on opening, sync after Enter!) -> Revoke (Turn off sync) -> Restart (0 calls) + Offline flags override.
	t.Run("opt-in-remember-restart-revoke-and-offline-overrides", func(t *testing.T) {
		srv.ResetCounts()
		home := t.TempDir()
		dataDir := filepath.Join(home, ".local", "share", "MidnightRoyale")
		_ = os.MkdirAll(dataDir, 0o700)
		_ = os.WriteFile(filepath.Join(dataDir, "adult-content.json"), []byte(`{"version":1,"adult_content_accepted":true}`+"\n"), 0o600)

		// Session 1: Create new profile and explicitly toggle Remember on launch -> On.
		p1 := startBinaryInPTY(t, bin, []string{"--reduced-motion"}, isolatedEnv(home, srv.URL()))
		time.Sleep(350 * time.Millisecond)
		p1.Send("\r") // Check-in
		if !p1.WaitOutputContains("C H E C K   I N", 3*time.Second) {
			t.Fatalf("s1: did not reach Check-in")
		}
		time.Sleep(350 * time.Millisecond)
		p1.Send("\r") // confirm SFW -> collection
		if !p1.WaitOutputContains("Profile", 3*time.Second) {
			t.Fatalf("s1: did not reach collection")
		}
		p1.Send("p") // Local Mode
		if !p1.WaitOutputContains("Create new profile", 3*time.Second) {
			t.Fatalf("s1: did not open Local Mode")
		}
		p1.Send("\r") // Create form (focus 0 = input)
		if !p1.WaitOutputContains("Remember on launch: Off", 3*time.Second) {
			t.Fatalf("s1: Remember toggle missing")
		}
		p1.Send("OPTIN")
		time.Sleep(80 * time.Millisecond)
		// Focus order in CreateForm: 0=input, 1=Create, 2=Skip nickname, 3=Remember, 4=Cancel.
		p1.Send("\t\t\t") // -> focus 3 (Remember)
		time.Sleep(80 * time.Millisecond)
		p1.Send("\r") // toggle Remember -> On
		if !p1.WaitOutputContains("Remember on launch: On", 3*time.Second) {
			t.Fatalf("s1: Remember toggle did not flip to On")
		}
		p1.Send("\t\t\t") // 3 -> 4 -> 0 -> 1 (Create)
		time.Sleep(80 * time.Millisecond)
		p1.Send("\r") // Create!
		if !waitForCondition(3*time.Second, func() bool { return srv.Count("POST", "/api/profile/create") == 1 }) {
			t.Fatalf("s1: expected POST /api/profile/create; got: %s", srv.Summary())
		}
		if !p1.WaitOutputContains("YOUR SAVE CODE", 3*time.Second) {
			t.Fatalf("s1: did not show YOUR SAVE CODE")
		}
		time.Sleep(350 * time.Millisecond) // past reveal quiet gap
		p1.Send("\t")                      // focus I've saved it
		time.Sleep(80 * time.Millisecond)
		p1.Send("\r") // dismiss code -> Summary
		time.Sleep(150 * time.Millisecond)
		p1.Send("\x1b") // close Profile
		time.Sleep(150 * time.Millisecond)
		p1.QuitCleanly(t)

		// Session 2: Relaunch with Remembered sync ON and saved adult-content.json.
		// Must make 0 requests on Opening AND 0 requests while Check-in is shown!
		srv.ResetCounts()
		p2 := startBinaryInPTY(t, bin, []string{"--reduced-motion"}, isolatedEnv(home, srv.URL()))
		time.Sleep(1200 * time.Millisecond)
		if srv.Total() != 0 {
			t.Fatalf("s2: remembered sync fired BEFORE clearing opening screen: %s", srv.Summary())
		}
		// Press Enter -> lands on Check-in (must NOT skip Check-in or start sync yet!).
		p2.Send("\r")
		if !p2.WaitOutputContains("C H E C K   I N", 3*time.Second) {
			t.Fatalf("s2: saved adult-content.json skipped Check-in")
		}
		time.Sleep(600 * time.Millisecond)
		if srv.Total() != 0 {
			t.Fatalf("s2: remembered sync fired while Check-in was still open: %s", srv.Summary())
		}
		// Confirm Check-in -> clears startup gate -> remembered sync pulls GET /api/profile/snapshot!
		p2.Send("\r")
		if !waitForCondition(3*time.Second, func() bool { return srv.Count("GET", "/api/profile/snapshot") == 1 }) {
			t.Fatalf("s2: remembered sync did not run after Check-in; got: %s", srv.Summary())
		}
		if srv.Count("POST", "/api/profile/create") != 0 {
			t.Fatalf("s2: remembered sync unexpectedly called create: %s", srv.Summary())
		}

		// Revoke sync via Profile -> Manage -> Turn off sync.
		p2.Send("p")
		if !p2.WaitOutputContains("Manage", 3*time.Second) {
			t.Fatalf("s2: did not open Profile Summary")
		}
		p2.Send("\t\r") // focus Manage -> open Manage
		if !p2.WaitOutputContains("Turn off sync", 3*time.Second) {
			t.Fatalf("s2: Manage missing Turn off sync")
		}
		// Manage focus order: 0=High scores, 1=Remember, 2=Turn off sync.
		p2.Send("\t\t\r")
		if !p2.WaitOutputContains("Online sync turned off", 3*time.Second) {
			t.Fatalf("s2: Turn off sync confirmation missing")
		}
		p2.Send("\x1b") // close Profile
		time.Sleep(150 * time.Millisecond)
		beforeExit := srv.Total()
		p2.QuitCleanly(t)
		if srv.Total() != beforeExit {
			t.Fatalf("s2: exit after Turn off sync made extra requests: %s", srv.Summary())
		}
		// Save Code must still exist on disk after Turn off sync!
		if _, err := os.Stat(filepath.Join(dataDir, "profile.code")); err != nil {
			t.Fatalf("s2: Turn off sync deleted profile.code: %v", err)
		}

		// Session 3: Relaunch after revoking sync -> 0 requests even after entering collection!
		srv.ResetCounts()
		p3 := startBinaryInPTY(t, bin, []string{"--reduced-motion"}, isolatedEnv(home, srv.URL()))
		time.Sleep(400 * time.Millisecond)
		p3.Send("\r") // Check-in
		if !p3.WaitOutputContains("C H E C K   I N", 3*time.Second) {
			t.Fatalf("s3: did not reach Check-in")
		}
		time.Sleep(350 * time.Millisecond)
		p3.Send("\r") // collection
		if !p3.WaitOutputContains("Profile", 3*time.Second) {
			t.Fatalf("s3: did not reach collection")
		}
		time.Sleep(800 * time.Millisecond)
		p3.QuitCleanly(t)
		if srv.Total() != 0 {
			t.Fatalf("s3: relaunch after revoking sync made %d requests: %s", srv.Total(), srv.Summary())
		}

		// Session 4 & 5: Re-arm profile.sync.json=true, then verify BOTH --offline AND MR_OFFLINE=1 block
		// remembered sync AND manual High Scores (H) AND manual Profile (P)!
		_ = os.WriteFile(filepath.Join(dataDir, "profile.sync.json"), []byte(`{"version":1,"sync_enabled":true}`+"\n"), 0o600)
		for _, tc := range []struct {
			name string
			args []string
			env  []string
		}{
			{"flag-offline", []string{"--reduced-motion", "--offline"}, nil},
			{"env-MR_OFFLINE", []string{"--reduced-motion"}, []string{"MR_OFFLINE=1"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				srv.ResetCounts()
				pOff := startBinaryInPTY(t, bin, tc.args, isolatedEnv(home, srv.URL(), tc.env...))
				time.Sleep(400 * time.Millisecond)
				pOff.Send("\r") // Check-in
				if !pOff.WaitOutputContains("C H E C K   I N", 3*time.Second) {
					t.Fatalf("%s: did not reach Check-in", tc.name)
				}
				time.Sleep(350 * time.Millisecond)
				pOff.Send("\r") // collection
				if !pOff.WaitOutputContains("Offline", 3*time.Second) {
					t.Fatalf("%s: did not show Offline profile state", tc.name)
				}
				time.Sleep(600 * time.Millisecond)
				pOff.Send("h") // manual High Scores must be blocked
				time.Sleep(300 * time.Millisecond)
				pOff.Send("\x1b")
				time.Sleep(150 * time.Millisecond)
				pOff.Send("p") // manual Profile must be blocked
				time.Sleep(300 * time.Millisecond)
				pOff.Send("\x1b")
				time.Sleep(150 * time.Millisecond)
				pOff.QuitCleanly(t)
				if srv.Total() != 0 {
					t.Fatalf("%s made %d HTTP requests: %s", tc.name, srv.Total(), srv.Summary())
				}
			})
		}
	})
}

// parseDNSQueryName decodes the QNAME from a raw UDP DNS query packet.
func parseDNSQueryName(pkt []byte) string {
	if len(pkt) < 13 {
		return ""
	}
	var labels []string
	i := 12
	for i < len(pkt) {
		n := int(pkt[i])
		i++
		if n == 0 {
			break
		}
		if i+n > len(pkt) {
			break
		}
		labels = append(labels, strings.ToLower(string(pkt[i:i+n])))
		i += n
	}
	return strings.Join(labels, ".")
}

// buildNXDomainReply constructs a minimal RFC 1035 NXDOMAIN reply for pkt.
func buildNXDomainReply(pkt []byte) []byte {
	if len(pkt) < 12 {
		return nil
	}
	// Copy header + question section.
	qEnd := 12
	for qEnd < len(pkt) && pkt[qEnd] != 0 {
		qEnd += int(pkt[qEnd]) + 1
	}
	if qEnd+5 > len(pkt) {
		return nil
	}
	qEnd += 5 // null terminator + QTYPE(2) + QCLASS(2)
	resp := make([]byte, qEnd)
	copy(resp, pkt[:qEnd])
	resp[2] = 0x81 // QR=1, RD=1
	resp[3] = 0x83 // RA=1, RCODE=3 (NXDOMAIN)
	resp[6], resp[7] = 0, 0
	resp[8], resp[9] = 0, 0
	resp[10], resp[11] = 0, 0
	return resp
}

// TestOfflineBinaryDNSIsolation runs inside a hermetically isolated Linux
// network + mount namespace (unshare -rmn) where ONLY loopback exists and
// /etc/resolv.conf points exclusively to a local 127.0.0.1:53 UDP DNS trap.
// It uses the binary's real default server URL (no MR_PROFILE_URL override)
// to prove 0 DNS lookups without opt-in and 0 DNS lookups under both offline
// overrides, plus a negative detector proving manual Online High Scores (H)
// DOES trigger a trapped DNS query for play.0xnorin.app.
func TestOfflineBinaryDNSIsolation(t *testing.T) {
	if os.Getenv("MR_DNS_TEST_INNER") == "1" {
		runDNSIsolationInner(t)
		return
	}
	if _, err := exec.LookPath("unshare"); err != nil {
		t.Skip("unshare not available")
	}
	probe := exec.Command("unshare", "-rmn", "bash", "-c", "ip link set lo up && true")
	if out, err := probe.CombinedOutput(); err != nil {
		t.Skipf("unshare -rmn unavailable in this environment: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	bin := buildRealDesktopBinary(t)
	testBin := filepath.Join(t.TempDir(), "offline-dns.test")
	buildTest := exec.Command("go", "test", "-c", "-o", testBin, ".")
	if out, err := buildTest.CombinedOutput(); err != nil {
		t.Fatalf("compile test binary: %v\n%s", err, string(out))
	}

	resolvFile := filepath.Join(t.TempDir(), "resolv.conf")
	if err := os.WriteFile(resolvFile, []byte("nameserver 127.0.0.1\noptions attempts:1 timeout:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	script := fmt.Sprintf(
		`ip link set lo up && mount --bind %q /etc/resolv.conf && MR_DNS_TEST_INNER=1 MR_DNS_TEST_BIN=%q %q -test.v -test.run '^TestOfflineBinaryDNSIsolation$'`,
		resolvFile, bin, testBin,
	)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "unshare", "-rmn", "bash", "-c", script)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("isolated DNS test failed: %v", err)
	}
}

func runDNSIsolationInner(t *testing.T) {
	bin := os.Getenv("MR_DNS_TEST_BIN")
	if bin == "" {
		t.Fatal("MR_DNS_TEST_BIN not set")
	}
	pc, err := net.ListenPacket("udp4", "127.0.0.1:53")
	if err != nil {
		t.Fatalf("bind local UDP:53 DNS trap: %v", err)
	}
	defer pc.Close()

	var mu sync.Mutex
	queries := map[string]int{}
	var totalQueries atomic.Int32
	go func() {
		buf := make([]byte, 1024)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			qname := parseDNSQueryName(buf[:n])
			mu.Lock()
			queries[qname]++
			mu.Unlock()
			totalQueries.Add(1)
			if reply := buildNXDomainReply(buf[:n]); len(reply) > 0 {
				_, _ = pc.WriteTo(reply, addr)
			}
		}
	}()

	resetDNS := func() {
		mu.Lock()
		queries = map[string]int{}
		mu.Unlock()
		totalQueries.Store(0)
	}
	countDNS := func(host string) int {
		mu.Lock()
		defer mu.Unlock()
		return queries[strings.ToLower(host)]
	}
	summaryDNS := func() string {
		mu.Lock()
		defer mu.Unlock()
		return fmt.Sprintf("%v", queries)
	}

	// Phase 1: Default local launch (NO MR_PROFILE_URL -> real default https://play.0xnorin.app),
	// 2s idle before keypress, accept 18+, browse collection & select, quit -> 0 DNS queries!
	resetDNS()
	home1 := t.TempDir()
	p1 := startBinaryInPTY(t, bin, []string{"--reduced-motion"}, isolatedEnv(home1, "", "GODEBUG=netdns=go"))
	time.Sleep(2000 * time.Millisecond)
	p1.Send("\r") // -> Check-in
	if !p1.WaitOutputContains("C H E C K   I N", 3*time.Second) {
		t.Fatal("phase1: did not reach Check-in screen")
	}
	time.Sleep(400 * time.Millisecond)
	p1.Send("\r") // confirm SFW + 18+ -> collection
	if !p1.WaitOutputContains("Online High Scores", 3*time.Second) {
		t.Fatal("phase1: did not reach collection")
	}
	time.Sleep(600 * time.Millisecond)
	p1.Send("\r") // select
	time.Sleep(300 * time.Millisecond)
	p1.QuitCleanly(t)
	if totalQueries.Load() != 0 {
		t.Fatalf("phase1 (default local play) issued %d DNS queries: %s", totalQueries.Load(), summaryDNS())
	}

	// Phase 2 & 3: --offline and MR_OFFLINE=1 + pressing H -> 0 DNS queries!
	for _, tc := range []struct {
		name string
		args []string
		env  []string
	}{
		{"flag-offline", []string{"--reduced-motion", "--offline"}, []string{"GODEBUG=netdns=go"}},
		{"env-MR_OFFLINE", []string{"--reduced-motion"}, []string{"MR_OFFLINE=1", "GODEBUG=netdns=go"}},
	} {
		resetDNS()
		p := startBinaryInPTY(t, bin, tc.args, isolatedEnv(home1, "", tc.env...))
		time.Sleep(350 * time.Millisecond)
		p.Send("\r") // Check-in (saved 18+ does NOT skip Check-in)
		if !p.WaitOutputContains("C H E C K   I N", 3*time.Second) {
			t.Fatalf("%s: did not reach Check-in", tc.name)
		}
		time.Sleep(350 * time.Millisecond)
		p.Send("\r") // collection
		if !p.WaitOutputContains("Offline", 3*time.Second) {
			t.Fatalf("%s: did not reach collection", tc.name)
		}
		p.Send("h") // blocked manual High Scores
		time.Sleep(400 * time.Millisecond)
		p.Send("\x1b")
		time.Sleep(150 * time.Millisecond)
		p.QuitCleanly(t)
		if totalQueries.Load() != 0 {
			t.Fatalf("%s issued %d DNS queries: %s", tc.name, totalQueries.Load(), summaryDNS())
		}
	}

	// Phase 4 (Negative detector): normal mode + pressing H (Online High Scores) MUST trigger
	// a DNS lookup for play.0xnorin.app, proving our DNS trap genuinely observes live lookups!
	resetDNS()
	p4 := startBinaryInPTY(t, bin, []string{"--reduced-motion"}, isolatedEnv(home1, "", "GODEBUG=netdns=go"))
	time.Sleep(350 * time.Millisecond)
	p4.Send("\r") // Check-in
	if !p4.WaitOutputContains("C H E C K   I N", 3*time.Second) {
		t.Fatal("phase4: did not reach Check-in")
	}
	time.Sleep(350 * time.Millisecond)
	p4.Send("\r") // collection
	if !p4.WaitOutputContains("Online High Scores", 3*time.Second) {
		t.Fatal("phase4: did not reach collection")
	}
	if totalQueries.Load() != 0 {
		t.Fatalf("phase4: unexpected DNS queries before pressing H: %s", summaryDNS())
	}
	p4.Send("h")
	if !waitForCondition(3*time.Second, func() bool { return countDNS("play.0xnorin.app") >= 1 }) {
		t.Fatalf("negative detector failed: manual Online High Scores did not hit DNS trap for play.0xnorin.app (got: %s)", summaryDNS())
	}
	t.Logf("DNS trap counts: default-local=0, flag-offline=0, env-MR_OFFLINE=0, manual-H-negative-detector=%s", summaryDNS())
	p4.Send("\x1b")
	time.Sleep(150 * time.Millisecond)
	p4.QuitCleanly(t)
}

func TestDirectTermVictoryNavigationAndExitInRealPTY(t *testing.T) {
	bin := buildRealDesktopBinary(t)
	home := t.TempDir()

	// Launch compiled binary directly on Chloe's Stage 05 victory screen using the
	// default direct Opt-Go ANSI renderer, testing BOTH keyboard and SGR mouse exit!
	p := startBinaryInPTY(t, bin,
		[]string{"--offline", "--no-save", "--screen", "game", "--character", "chloe", "--stage", "5", "--phase", "victory", "--fixture-demo"},
		isolatedEnv(home, ""),
	)
	if !p.WaitOutputContains("C H E C K   I N", 4*time.Second) {
		t.Fatalf("did not reach Check-in screen")
	}
	time.Sleep(450 * time.Millisecond)
	p.Send("\r") // confirm SFW Check-in -> lands on Chloe 05 unobstructed
	if !p.WaitOutputContains("Esc/Space: Menu", 4*time.Second) {
		t.Fatalf("did not reach unobstructed Stage 05 victory screen")
	}
	// Open Victory modal with standalone Esc (exercises 50ms ESC timeout in directterm)
	p.Send("\x1b")
	if !p.WaitOutputContains("Character selection (Exit)", 3*time.Second) {
		t.Fatalf("Esc did not open Victory modal")
	}
	// Close with Esc, reopen with Space, open Pause with 'p', close Pause with Esc
	p.Send("\x1b")
	time.Sleep(150 * time.Millisecond)
	p.Send(" ")
	time.Sleep(150 * time.Millisecond)
	p.Send("p")
	if !p.WaitOutputContains("TAKE YOUR TIME", 3*time.Second) {
		t.Fatalf("p inside Victory modal did not open Pause menu")
	}
	p.Send("\x1b")
	time.Sleep(150 * time.Millisecond)

	// Reopen Victory modal with Space, navigate Down + Down to Character selection, press Space!
	p.Send(" ")
	time.Sleep(150 * time.Millisecond)
	p.Send("\x1b[B")
	time.Sleep(80 * time.Millisecond)
	p.Send("\x1b[B")
	time.Sleep(80 * time.Millisecond)
	p.Send(" ")
	if !p.WaitOutputContains("Choose your opponent", 3*time.Second) {
		t.Fatalf("Down+Down+Space on Victory modal did not navigate to Character selection")
	}
	p.QuitCleanly(t)

	// Second PTY pass: verify SGR mouse clicks on top header "Menu" AND "Character selection"
	// (startBinaryInPTY uses 104x40; header Menu is centered at col ~52, row 1;
	// victoryModal w=80, h=16 -> x=12, y=12, contentX=15, ry=14, buttonY=23 -> Character selection at 0-based (15,25) = 1-based (col=20, row=26)).
	p2 := startBinaryInPTY(t, bin,
		[]string{"--offline", "--no-save", "--screen", "game", "--character", "chloe", "--stage", "5", "--phase", "victory", "--fixture-demo"},
		isolatedEnv(home, ""),
	)
	if !p2.WaitOutputContains("C H E C K   I N", 4*time.Second) {
		t.Fatalf("mouse pass: did not reach Check-in screen")
	}
	time.Sleep(450 * time.Millisecond)
	p2.Send("\r")
	if !p2.WaitOutputContains("Esc/Space: Menu", 4*time.Second) {
		t.Fatalf("mouse pass: did not reach unobstructed Stage 05 victory screen")
	}
	// Click top-center header "Menu" button via SGR mouse press+release
	p2.Send("\x1b[<0;52;1M\x1b[<0;52;1m")
	if !p2.WaitOutputContains("Character selection (Exit)", 3*time.Second) {
		t.Fatalf("mouse pass: SGR click on header Menu did not open Victory modal")
	}
	// Click "Character selection" button via SGR mouse press+release (col=20, row=26)
	p2.Send("\x1b[<0;20;26M\x1b[<0;20;26m")
	if !p2.WaitOutputContains("Choose your opponent", 3*time.Second) {
		t.Fatalf("mouse pass: SGR click on Character selection did not leave Victory screen")
	}
	p2.QuitCleanly(t)
}
