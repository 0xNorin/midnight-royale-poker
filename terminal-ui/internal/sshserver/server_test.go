package sshserver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"charm.land/wish/v2/bubbletea"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	gossh "golang.org/x/crypto/ssh"

	"midnight-royale/assets"
	"midnight-royale/internal/cell"
	"midnight-royale/internal/profile"
	profilesqlite "midnight-royale/internal/profile/sqlite"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/ui"
)

var sharedTestAssets = sync.OnceValues(func() (*ui.Assets, error) {
	a, err := ui.LoadAssets(assets.Art)
	if err != nil {
		return nil, err
	}
	if err := a.LoadPoses(assets.Poses); err != nil {
		return nil, err
	}
	if err := a.LoadCheckIn(assets.CheckIn); err != nil {
		return nil, err
	}
	return a, nil
})

func mustTestAssets(tb testing.TB) *ui.Assets {
	tb.Helper()
	a, err := sharedTestAssets()
	if err != nil {
		tb.Fatal(err)
	}
	return a
}

func testClientKey(tb testing.TB) gossh.Signer {
	tb.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		tb.Fatal(err)
	}
	signer, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		tb.Fatal(err)
	}
	return signer
}

func dialTestSSH(tb testing.TB, srv *Server) *gossh.Client {
	tb.Helper()
	cfg := &gossh.ClientConfig{
		User:            "player",
		Auth:            []gossh.AuthMethod{gossh.PublicKeys(testClientKey(tb))},
		HostKeyCallback: gossh.FixedHostKey(srv.HostPublicKey()),
		Timeout:         5 * time.Second,
	}
	client, err := gossh.Dial("tcp", srv.Addr(), cfg)
	if err != nil {
		tb.Fatalf("ssh dial %s: %v", srv.Addr(), err)
	}
	return client
}

// trueColorProbe renders one 24-bit colored glyph and quits on startup.
type trueColorProbe struct{}

func (trueColorProbe) Init() tea.Cmd                             { return nil }
func (p trueColorProbe) Update(msg tea.Msg) (tea.Model, tea.Cmd) { return p, tea.Quit }
func (trueColorProbe) View() tea.View {
	return tea.NewView(cell.Style(cell.Hex("#ff00aa"), cell.Hex("#102030"), 0) + "X\x1b[m")
}

type emulatedPTYSession struct {
	ssh.Session
	out  bytes.Buffer
	done chan struct{}
}

func (s *emulatedPTYSession) Environ() []string { return []string{"TERM=xterm-256color"} }
func (s *emulatedPTYSession) EmulatedPty() bool { return true }
func (s *emulatedPTYSession) Pty() (ssh.Pty, <-chan ssh.Window, bool) {
	return ssh.Pty{Term: "xterm-256color", Window: ssh.Window{Width: 104, Height: 40}}, nil, true
}
func (s *emulatedPTYSession) Write(p []byte) (int, error) { return s.out.Write(p) }
func (s *emulatedPTYSession) Read(p []byte) (int, error) {
	<-s.done
	return 0, io.EOF
}

// TestTrueColorOverrideAfterWishMakeOptions proves Wish's default MakeOptions
// downgrades TERM=xterm-256color (no COLORTERM) to 256-color (38;5;), while our
// server option order preserves 24-bit TrueColor (38;2;).
func TestTrueColorOverrideAfterWishMakeOptions(t *testing.T) {
	// Control: Wish defaults without trailing WithColorProfile(TrueColor).
	ctrlSess := &emulatedPTYSession{done: make(chan struct{})}
	ctrlProg := tea.NewProgram(trueColorProbe{}, bubbletea.MakeOptions(ctrlSess)...)
	if _, err := ctrlProg.Run(); err != nil {
		t.Fatalf("control run: %v", err)
	}
	close(ctrlSess.done)
	ctrlOut := ctrlSess.out.String()
	if !strings.Contains(ctrlOut, "38;5;") || strings.Contains(ctrlOut, "38;2;") {
		t.Fatalf("expected Wish default to quantize to 256 colors, got %q", ctrlOut)
	}

	// Fixed order: append TrueColor AFTER bubbletea.MakeOptions.
	fixSess := &emulatedPTYSession{done: make(chan struct{})}
	opts := append(bubbletea.MakeOptions(fixSess), tea.WithColorProfile(colorprofile.TrueColor))
	fixProg := tea.NewProgram(trueColorProbe{}, opts...)
	if _, err := fixProg.Run(); err != nil {
		t.Fatalf("fixed run: %v", err)
	}
	close(fixSess.done)
	fixOut := fixSess.out.String()
	if !strings.Contains(fixOut, "38;2;") || strings.Contains(fixOut, "38;5;") {
		t.Fatalf("expected TrueColor 38;2; after override, got %q", fixOut)
	}
}

// TestSecurityBoundaries verifies command exec, non-PTY, port forwarding, SFTP,
// oversized terminal clamping, and max-session capacity limits.
func TestSecurityBoundaries(t *testing.T) {
	srv, err := Start(Config{
		Listen:        "127.0.0.1:0",
		HostKeyPath:   filepath.Join(t.TempDir(), "host_ed25519"),
		MaxSessions:   2,
		RateEvery:     0, // disable rate limit for tight unit test burst
		ReducedMotion: true,
		Direct:        true,
	}, mustTestAssets(t), t.Logf)
	if err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	// 0. Verify password/keyboard-interactive handlers are nil and anonymous
	// (keyless) SSH clients connect cleanly without any password prompt.
	if srv.sshSrv.PasswordHandler != nil || srv.sshSrv.KeyboardInteractiveHandler != nil {
		t.Fatal("password or keyboard-interactive auth handler must be nil")
	}
	anonClient, err := gossh.Dial("tcp", srv.Addr(), &gossh.ClientConfig{
		User:            "guest",
		HostKeyCallback: gossh.FixedHostKey(srv.HostPublicKey()),
		Timeout:         5 * time.Second,
	})
	if err != nil {
		t.Fatalf("anonymous (keyless) SSH dial failed: %v", err)
	}
	_ = anonClient.Close()

	// 1. Command execution must be rejected.
	c1 := dialTestSSH(t, srv)
	defer c1.Close()
	sExec, err := c1.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	out, err := sExec.CombinedOutput("id")
	_ = sExec.Close()
	if err == nil {
		t.Fatalf("command execution unexpectedly succeeded: %q", out)
	}
	if !strings.Contains(string(out), "not permitted") {
		t.Fatalf("unexpected exec rejection message: %q", out)
	}

	// 2. Non-PTY shell must be rejected.
	sNoPTY, err := c1.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var noPTYErr bytes.Buffer
	sNoPTY.Stderr = &noPTYErr
	err = sNoPTY.Shell()
	if err == nil {
		err = sNoPTY.Wait()
	}
	_ = sNoPTY.Close()
	if err == nil {
		t.Fatalf("non-PTY shell unexpectedly succeeded (stderr=%q stats=%+v)", noPTYErr.String(), srv.Stats())
	}
	if st := srv.Stats(); st.RejectedNonPTY < 1 {
		t.Fatalf("expected RejectedNonPTY >= 1, got %+v", st)
	}

	// 3. SFTP subsystem must be rejected.
	sSFTP, err := c1.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := sSFTP.RequestSubsystem("sftp"); err == nil {
		t.Fatal("sftp subsystem unexpectedly accepted")
	}
	_ = sSFTP.Close()

	// 4. Local port forwarding must be rejected.
	if conn, err := c1.Dial("tcp", "127.0.0.1:80"); err == nil {
		_ = conn.Close()
		t.Fatal("local port forwarding unexpectedly succeeded")
	}

	// 5. Reverse port forwarding must be rejected.
	if ln, err := c1.Listen("tcp", "127.0.0.1:0"); err == nil {
		_ = ln.Close()
		t.Fatal("reverse port forwarding unexpectedly succeeded")
	}

	// 6. Maliciously oversized PTY request must be clamped safely and still work.
	cBig := dialTestSSH(t, srv)
	defer cBig.Close()
	sBig, err := cBig.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := sBig.RequestPty("xterm-256color", 65535, 65535, gossh.TerminalModes{}); err != nil {
		t.Fatalf("oversized pty request: %v", err)
	}
	bigOut, err := sBig.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	bigIn, err := sBig.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := sBig.Shell(); err != nil {
		t.Fatalf("oversized shell: %v", err)
	}
	buf := make([]byte, 4096)
	readCh := make(chan int, 1)
	go func() {
		n, _ := bigOut.Read(buf)
		readCh <- n
	}()
	select {
	case n := <-readCh:
		if n == 0 {
			t.Fatal("oversized clamped session produced no output")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("oversized clamped session timed out")
	}

	// 7. Fill remaining capacity (session 2 of 2), then verify 3rd session is
	// cleanly rejected while sessions 1 and 2 remain active.
	c2 := dialTestSSH(t, srv)
	defer c2.Close()
	s2, err := c2.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.RequestPty("xterm-256color", 40, 104, gossh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	s2Out, _ := s2.StdoutPipe()
	go io.Copy(io.Discard, s2Out)
	if err := s2.Shell(); err != nil {
		t.Fatal(err)
	}

	// Wait until ActiveSessions reaches 2.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && srv.Stats().ActiveSessions < 2 {
		time.Sleep(15 * time.Millisecond)
	}
	if got := srv.Stats().ActiveSessions; got != 2 {
		t.Fatalf("ActiveSessions = %d, want 2", got)
	}

	c3 := dialTestSSH(t, srv)
	defer c3.Close()
	s3, err := c3.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := s3.RequestPty("xterm-256color", 40, 104, gossh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	var capErr bytes.Buffer
	s3.Stderr = &capErr
	err = s3.Shell()
	if err == nil {
		err = s3.Wait()
	}
	_ = s3.Close()
	if err == nil {
		t.Fatalf("over-capacity 3rd session unexpectedly succeeded (stderr=%q)", capErr.String())
	}
	if st := srv.Stats(); st.RejectedCapacity < 1 {
		t.Fatalf("expected RejectedCapacity >= 1, got %+v", st)
	}

	// Cleanly exit session 1 and session 2 and verify ActiveSessions returns to 0.
	_, _ = bigIn.Write([]byte("q"))
	time.Sleep(150 * time.Millisecond)
	_, _ = bigIn.Write([]byte("\r"))
	_ = sBig.Close()
	_ = s2.Close()
	_ = cBig.Close()
	_ = c2.Close()

	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) && srv.Stats().ActiveSessions > 0 {
		time.Sleep(25 * time.Millisecond)
	}
	if got := srv.Stats().ActiveSessions; got != 0 {
		t.Fatalf("ActiveSessions did not drain to 0 after disconnect: %d", got)
	}
}

// TestMenuAndRealSSHPlaythrough verifies the SSH lobby menu (About, Back, Play
// Midnight Royale with sound off), TrueColor output even without COLORTERM,
// real gameplay, abrupt disconnect cleanup, and zero interference between two
// concurrent players.
func TestMenuAndRealSSHPlaythrough(t *testing.T) {
	srv, err := Start(Config{
		Listen:            "127.0.0.1:0",
		HostKeyPath:       filepath.Join(t.TempDir(), "host_ed25519"),
		MaxSessions:       8,
		RateEvery:         0,
		ReducedMotion:     true,
		DeterministicSeed: 13,
	}, mustTestAssets(t), t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	baseGoroutines := runtime.NumGoroutine()

	openInteractive := func() (*gossh.Client, *gossh.Session, io.WriteCloser, *bytes.Buffer, *sync.Mutex) {
		cl := dialTestSSH(t, srv)
		sess, err := cl.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		if err := sess.RequestPty("xterm-256color", 40, 104, gossh.TerminalModes{}); err != nil {
			t.Fatal(err)
		}
		outPipe, err := sess.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		inPipe, err := sess.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		var buf bytes.Buffer
		go func() {
			tmp := make([]byte, 8192)
			for {
				n, rerr := outPipe.Read(tmp)
				if n > 0 {
					mu.Lock()
					buf.Write(tmp[:n])
					mu.Unlock()
				}
				if rerr != nil {
					return
				}
			}
		}()
		if err := sess.Shell(); err != nil {
			t.Fatal(err)
		}
		return cl, sess, inPipe, &buf, &mu
	}

	waitContains := func(buf *bytes.Buffer, mu *sync.Mutex, needle string) string {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			s := buf.String()
			mu.Unlock()
			if strings.Contains(s, needle) {
				return s
			}
			time.Sleep(25 * time.Millisecond)
		}
		mu.Lock()
		s := buf.String()
		mu.Unlock()
		if len(s) > 400 {
			s = s[len(s)-400:]
		}
		t.Fatalf("timed out waiting for %q (tail=%q)", needle, s)
		return ""
	}

	// Open two concurrent SSH players.
	cA, sA, inA, bufA, muA := openInteractive()
	cB, sB, inB, bufB, muB := openInteractive()
	defer cB.Close()

	// Both see the lobby menu.
	waitContains(bufA, muA, "Play Midnight Royale")
	waitContains(bufB, muB, "Play Midnight Royale")

	// Player A checks About, returns to menu, starts Midnight Royale, then
	// abruptly drops TCP connection without clean quit!
	_, _ = inA.Write([]byte("3"))
	waitContains(bufA, muA, "MIT license")
	_, _ = inA.Write([]byte("\r"))
	waitContains(bufA, muA, "Play Midnight Royale")
	_, _ = inA.Write([]byte("\r"))
	outA := waitContains(bufA, muA, "E N T E R   T H E   N I G H T")
	if !strings.Contains(outA, "38;2;") {
		t.Fatalf("SSH session did not emit 24-bit TrueColor ANSI (38;2;)")
	}
	// Abruptly disconnect A!
	_ = sA.Close()
	_ = cA.Close()

	// Player B must remain completely unaffected and play cleanly into a hand.
	_, _ = inB.Write([]byte("\r"))
	waitContains(bufB, muB, "E N T E R   T H E   N I G H T")
	_, _ = inB.Write([]byte("\r"))
	waitContains(bufB, muB, "C H E C K   I N")
	_, _ = inB.Write([]byte("\x1b[C\x1b[D\r"))
	waitContains(bufB, muB, "Enter: Open")
	_, _ = inB.Write([]byte("\r"))
	waitContains(bufB, muB, "Choose your opponent")
	_, _ = inB.Write([]byte("\r"))
	waitContains(bufB, muB, "Start game")
	_, _ = inB.Write([]byte("\r"))
	waitContains(bufB, muB, "Hide cards")

	// Resize B via SSH window-change and verify it keeps responding.
	if err := sB.WindowChange(35, 100); err != nil {
		t.Fatalf("WindowChange: %v", err)
	}
	time.Sleep(150 * time.Millisecond)

	// Quit B cleanly.
	_, _ = inB.Write([]byte("q"))
	waitContains(bufB, muB, "Return to terminal")
	_, _ = inB.Write([]byte("\r"))
	waitDone := make(chan error, 1)
	go func() { waitDone <- sB.Wait() }()
	select {
	case <-waitDone:
	case <-time.After(4 * time.Second):
		t.Fatal("player B did not exit cleanly")
	}
	_ = cB.Close()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) && srv.Stats().ActiveSessions > 0 {
		time.Sleep(25 * time.Millisecond)
	}
	if got := srv.Stats().ActiveSessions; got != 0 {
		t.Fatalf("ActiveSessions = %d after both closed, want 0", got)
	}

	// Verify goroutines settle near baseline (no leaked per-session goroutines).
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runtime.NumGoroutine() > baseGoroutines+6 {
		time.Sleep(50 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > baseGoroutines+10 {
		t.Fatalf("goroutines grew from %d to %d after sessions closed", baseGoroutines, after)
	}
}

// TestHealthcheck verifies Healthcheck succeeds against a live SSH server
// (reading its SSH-2.0 banner) and fails once the server shuts down.
func TestHealthcheck(t *testing.T) {
	srv, err := Start(Config{
		Listen:      "127.0.0.1:0",
		HostKeyPath: filepath.Join(t.TempDir(), "host_ed25519"),
		RateEvery:   0,
	}, mustTestAssets(t), t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	addr := srv.Addr()
	if err := Healthcheck(addr); err != nil {
		t.Fatalf("Healthcheck on live SSH server failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := Healthcheck(addr); err == nil {
		t.Fatal("Healthcheck on shut-down SSH server unexpectedly succeeded")
	}
}

func TestConfigValidation(t *testing.T) {
	if _, err := (Config{MaxSessions: 0, Colors: "truecolor"}).Validate(); err == nil {
		t.Fatal("expected error for MaxSessions=0")
	}
	if _, err := (Config{MaxSessions: 1, Colors: "bad"}).Validate(); err == nil {
		t.Fatal("expected error for invalid colors")
	}
	if _, err := (Config{MaxSessions: 1, Colors: "truecolor", IdleTimeout: -time.Second}).Validate(); err == nil {
		t.Fatal("expected error for negative idle timeout")
	}
	if fmt.Sprint(DefaultListen) != "127.0.0.1:22222" {
		t.Fatalf("unexpected DefaultListen %q", DefaultListen)
	}
}

type fakeAudioSession struct {
	mu           sync.Mutex
	enabled      bool
	paired       bool
	onPaired     func()
	playCount    int
	musicOn      bool
	ambienceID   string
	ambienceGain float64
	ambienceStop int
}

func (f *fakeAudioSession) Play(string)             { f.mu.Lock(); f.playCount++; f.mu.Unlock() }
func (f *fakeAudioSession) Stop(string)             {}
func (f *fakeAudioSession) PlayMusic()              { f.mu.Lock(); f.musicOn = true; f.mu.Unlock() }
func (f *fakeAudioSession) FadeMusic(time.Duration) { f.mu.Lock(); f.musicOn = false; f.mu.Unlock() }
func (f *fakeAudioSession) StopMusic()              { f.mu.Lock(); f.musicOn = false; f.mu.Unlock() }
func (f *fakeAudioSession) PlayAmbience(id string, gainDB float64) {
	f.mu.Lock()
	f.ambienceID = id
	f.ambienceGain = gainDB
	f.mu.Unlock()
}
func (f *fakeAudioSession) StopAmbience(time.Duration) {
	f.mu.Lock()
	f.ambienceID = ""
	f.ambienceStop++
	f.mu.Unlock()
}
func (f *fakeAudioSession) SetEnabled(on bool) { f.mu.Lock(); f.enabled = on; f.mu.Unlock() }
func (f *fakeAudioSession) PairInfo() AudioPairInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return AudioPairInfo{Enabled: true, PageURL: "http://127.0.0.1:22223/", PairCode: "ABCD-EFGH", ClientConnected: f.paired}
}
func (f *fakeAudioSession) Connected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.paired
}
func (f *fakeAudioSession) SetOnPaired(fn func()) {
	f.mu.Lock()
	f.onPaired = fn
	f.mu.Unlock()
}
func (f *fakeAudioSession) Close() {}

// TestSSHLobbyKeyboardMouseAndAutoEnableAudioOnPair verifies both keyboard and
// mouse navigation in the SSH lobby, plain Enter acceptance on the 18+ screen
// without KeyReleaseMsg, and automatic sound enablement when pairing happens
// before OR after starting the game.
func TestSSHLobbyKeyboardMouseAndAutoEnableAudioOnPair(t *testing.T) {
	assets := mustTestAssets(t)
	audio := &fakeAudioSession{}
	menu := NewMenuModel(assets, SessionOptions{
		ReducedMotion:     true,
		DeterministicSeed: 13,
		Audio:             audio,
	}, false, 240, 100)
	defer menu.Close()

	_, _ = menu.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	bx, by, _, _ := menuBoxGeometry(104, 40)
	mustHit := func(id string) menuHit {
		t.Helper()
		ht, ok := menu.findHit(menu.computeMenuHits(), id)
		if !ok {
			t.Fatalf("missing menu hit %q in view %v", id, menu.view)
		}
		return ht
	}

	// Verify lobby renders big 2-row hero buttons for Play & Audio and Bayer wallpaper behind modal.
	playHit := mustHit("lobby:0")
	audioHit := mustHit("lobby:1")
	if playHit.h != 2 || audioHit.h != 2 {
		t.Fatalf("expected 2-row hero buttons in lobby, got play=%+v audio=%+v", playHit, audioHit)
	}
	lobbyView := menu.View().Content
	if !strings.ContainsAny(lobbyView, "▀▄") {
		t.Fatalf("expected Bayer wallpaper pattern behind SSH lobby modal")
	}
	if got := strings.Count(ansi.Strip(lobbyView), "▸ "); got != 1 {
		t.Fatalf("expected exactly 1 focused button marker in lobby, got %d", got)
	}

	// Mouse click on "3. About & controls" -> opens About with Browser audio only; click returns to lobby.
	aboutHit := mustHit("lobby:2")
	_, _ = menu.Update(tea.MouseClickMsg{X: aboutHit.x + 2, Y: aboutHit.y, Button: tea.MouseLeft})
	if menu.view != viewAbout {
		t.Fatalf("mouse click About -> view=%v want viewAbout", menu.view)
	}
	aboutView := menu.View().Content
	if !strings.Contains(aboutView, "Browser audio") {
		t.Fatalf("viewAbout missing Browser audio")
	}
	if strings.Contains(aboutView, "mraudio") || strings.Contains(aboutView, "Helper") {
		t.Fatalf("viewAbout should not mention removed terminal helper")
	}
	_, _ = menu.Update(tea.MouseClickMsg{X: bx + 8, Y: by + 11, Button: tea.MouseLeft})
	if menu.view != viewLobby {
		t.Fatalf("mouse click in About -> view=%v want viewLobby", menu.view)
	}

	// Mouse click on "2. Optional local audio" -> viewAudio shows big Ctrl+Click Open Browser (OSC 8), L: Copy link, and big Start button.
	audioHit = mustHit("lobby:1")
	_, _ = menu.Update(tea.MouseClickMsg{X: audioHit.x + 4, Y: audioHit.y, Button: tea.MouseLeft})
	if menu.view != viewAudio {
		t.Fatalf("mouse click Audio -> view=%v want viewAudio", menu.view)
	}
	audioView := menu.View().Content
	if got := strings.Count(ansi.Strip(audioView), "▸ "); got != 1 {
		t.Fatalf("expected exactly 1 focused button marker in viewAudio, got %d", got)
	}
	for _, want := range []string{"Browser audio", "Pair code: ABCD-EFGH", "#pair=ABCD-EFGH", openBrowserButtonLabel, copyLinkButtonLabel, startAudioButtonLabel} {
		if !strings.Contains(audioView, want) {
			t.Fatalf("viewAudio missing %q", want)
		}
	}
	wantLink := "http://127.0.0.1:22223/#pair=ABCD-EFGH"
	wantOSC8 := ansi.SetHyperlink(wantLink) + openBrowserButtonLabel + ansi.ResetHyperlink()
	if !strings.Contains(audioView, wantOSC8) {
		t.Fatalf("viewAudio missing OSC 8 hyperlink on %q", openBrowserButtonLabel)
	}
	directFrame, release := menu.RenderDirect()
	if release != nil {
		release()
	}
	if !strings.Contains(directFrame.FallbackANSI, wantOSC8) {
		t.Fatalf("RenderDirect viewAudio missing OSC 8 hyperlink on %q", openBrowserButtonLabel)
	}
	for _, forbidden := range []string{"Terminal helper", "mraudio", "Copy cmd"} {
		if strings.Contains(audioView, forbidden) {
			t.Fatalf("viewAudio should not contain removed helper text %q", forbidden)
		}
	}
	// Keyboard shortcut 'l' copies browser link via OSC 52; mouse click on L: Copy link and Ctrl+Click Open Browser also copy.
	_, keyCopyCmd := menu.Update(tea.KeyPressMsg(tea.Key{Code: 'l', Text: "l"}))
	if keyCopyCmd == nil || !strings.Contains(menu.copyNotice, "Copied browser link") {
		t.Fatalf("key 'l' copy link failed: cmd=%v notice=%q", keyCopyCmd != nil, menu.copyNotice)
	}
	menu.copyNotice = ""
	copyHit := mustHit("audio:copy")
	_, cmdCopyLink := menu.Update(tea.MouseClickMsg{X: copyHit.x + 2, Y: copyHit.y, Button: tea.MouseLeft})
	if cmdCopyLink == nil || !strings.Contains(menu.copyNotice, "Copied browser link") {
		t.Fatalf("mouse click Copy link failed: cmd=%v notice=%q", cmdCopyLink != nil, menu.copyNotice)
	}
	menu.copyNotice = ""
	openHit := mustHit("audio:open")
	if openHit.h != 2 {
		t.Fatalf("expected 2-row Open Browser hero button, got %+v", openHit)
	}
	_, cmdOpenClick := menu.Update(tea.MouseClickMsg{X: openHit.x + 4, Y: openHit.y, Button: tea.MouseLeft})
	if cmdOpenClick == nil || !strings.Contains(menu.copyNotice, "Ctrl+Click") {
		t.Fatalf("plain click Open Browser failed: cmd=%v notice=%q", cmdOpenClick != nil, menu.copyNotice)
	}
	// Mouse click on "Back to menu" button in viewAudio.
	backHit := mustHit("audio:back")
	_, _ = menu.Update(tea.MouseClickMsg{X: backHit.x + 2, Y: backHit.y, Button: tea.MouseLeft})
	if menu.view != viewLobby {
		t.Fatalf("mouse click Back in Audio -> view=%v want viewLobby", menu.view)
	}

	// Start Midnight Royale BEFORE pairing -> sound starts off.
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: '1', Text: "1"}))
	if menu.view != viewGame || menu.game.SoundEffects {
		t.Fatalf("start before pair: view=%v sound=%v", menu.view, menu.game.SoundEffects)
	}

	// Now user pairs their browser AFTER entering the game -> audioPairedMsg enables sound automatically!
	audio.mu.Lock()
	audio.paired = true
	audio.mu.Unlock()
	_, _ = menu.Update(audioPairedMsg{})
	if !menu.game.SoundEffects || !audio.enabled {
		t.Fatalf("pairing after game start did not auto-enable audio: game=%v audio=%v", menu.game.SoundEffects, audio.enabled)
	}

	// Title -> 18+ screen -> wait >250ms -> plain Enter accepts without mouse or KeyReleaseMsg!
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if menu.game.Screen != "adult-content" {
		t.Fatalf("expected adult-content screen, got %q", menu.game.Screen)
	}
	time.Sleep(300 * time.Millisecond)
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if menu.game.Screen != "collection" {
		t.Fatalf("plain Enter on 18+ screen over SSH failed: screen=%q", menu.game.Screen)
	}

	// Enter opponent select, then press 'o' to open Settings with SSH browser audio Copy row (no terminal helper row).
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if menu.game.Screen != "select" {
		t.Fatalf("expected select screen, got %q", menu.game.Screen)
	}
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: 'o', Text: "o"}))
	if menu.game.Screen != "settings" {
		t.Fatalf("expected settings screen, got %q", menu.game.Screen)
	}
	settingsView := menu.View().Content
	if !strings.Contains(settingsView, "Copy SSH browser audio link") {
		t.Fatalf("in-game SSH Settings missing Copy SSH browser audio link")
	}
	if strings.Contains(settingsView, "Copy SSH terminal helper command") {
		t.Fatalf("in-game SSH Settings should not contain removed terminal helper row")
	}
	// Move down 5 rows (0->1->2->3->4 fx->5 browser) and activate browser link copy.
	for range 5 {
		_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	}
	_, clipCmd := menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if clipCmd == nil || !strings.Contains(menu.View().Content, "Copied browser link") {
		t.Fatalf("in-game Settings Copy browser link failed: cmd=%v", clipCmd != nil)
	}
}

// TestSSHLobbyStartsLiveAnimatedIntroFromT0 guards against dropping the opening
// animation tick when WindowSizeMsg arrives while the player is still in the
// SSH lobby menu (which previously froze the cyberpunk intro at t=0).
func TestSSHLobbyStartsLiveAnimatedIntroFromT0(t *testing.T) {
	assets := mustTestAssets(t)
	menu := NewMenuModel(assets, SessionOptions{
		ReducedMotion:     false,
		DeterministicSeed: 13,
	}, false, 240, 100)
	defer menu.Close()

	// Simulate Wish delivering initial WindowSizeMsg while still on viewLobby.
	_, lobbyResizeCmd := menu.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	if lobbyResizeCmd != nil {
		t.Fatalf("lobby WindowSizeMsg should not schedule game commands while in viewLobby")
	}

	// Open audio menu, then launch game — startGame must return live animation cmd.
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: '2', Text: "2"}))
	_, startCmd := menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if menu.view != viewGame {
		t.Fatalf("expected viewGame after launching from audio menu, got %v", menu.view)
	}
	if startCmd == nil {
		t.Fatal("startGame returned nil cmd — animated opening intro would freeze at t=0")
	}

	// Drive real opening tick commands from startCmd and verify animation advances.
	var extractTicks func(cmd tea.Cmd) []tea.Msg
	extractTicks = func(cmd tea.Cmd) []tea.Msg {
		if cmd == nil {
			return nil
		}
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, sub := range batch {
				out = append(out, extractTicks(sub)...)
			}
			return out
		}
		if msg == nil {
			return nil
		}
		return []tea.Msg{msg}
	}

	firstFrame := menu.View().Content
	msgs := extractTicks(startCmd)
	if len(msgs) == 0 {
		t.Fatal("startGame command batch emitted zero opening tick messages")
	}
	var nextCmd tea.Cmd
	for _, msg := range msgs {
		_, c := menu.Update(msg)
		if c != nil {
			nextCmd = c
		}
	}
	if nextCmd == nil {
		t.Fatal("first opening tick did not schedule subsequent animation frame")
	}
	// Advance a few frames so elapsed wall time changes the rendered pixels.
	time.Sleep(120 * time.Millisecond)
	for _, msg := range extractTicks(nextCmd) {
		_, _ = menu.Update(msg)
	}
	laterFrame := menu.View().Content
	if laterFrame == firstFrame {
		t.Fatal("animated opening intro frame did not change after advancing ticks from SSH lobby")
	}
}

// TestSSHMidGameAudioPairingStartsSceneAmbience verifies that pairing browser
// audio AFTER already entering a living scene immediately triggers that scene's
// Opus ambience loop (without waiting for another keypress), and leaving stops it.
func TestSSHMidGameAudioPairingStartsSceneAmbience(t *testing.T) {
	assets := mustTestAssets(t)
	audio := &fakeAudioSession{}
	menu := NewMenuModel(assets, SessionOptions{
		ReducedMotion:     false,
		DeterministicSeed: 13,
		Audio:             audio,
	}, true, 240, 100)
	defer menu.Close()

	_, _ = menu.Update(tea.WindowSizeMsg{Width: 104, Height: 40})
	// Walk straight into Amy (Grand Riviera) gameplay with sound still muted.
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})) // opening -> adult-content
	time.Sleep(300 * time.Millisecond)
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})) // adult-content -> collection
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})) // collection -> select
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})) // select -> intro
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})) // intro -> game (amy01)
	if menu.game.Screen != "game" {
		t.Fatalf("expected game screen, got %q", menu.game.Screen)
	}
	audio.mu.Lock()
	if audio.ambienceID != "" {
		t.Fatalf("muted SSH session started ambience %q before pairing", audio.ambienceID)
	}
	audio.paired = true
	audio.mu.Unlock()

	// Mid-game browser audio pairing fires audioPairedMsg -> ambience must start immediately!
	_, _ = menu.Update(audioPairedMsg{})
	audio.mu.Lock()
	gotID := audio.ambienceID
	audio.mu.Unlock()
	if gotID == "" {
		t.Fatal("mid-game audioPairedMsg did not immediately start active scene ambience")
	}
	t.Logf("mid-game SSH pairing immediately started scene ambience: %q", gotID)

	// Skip deal reveal, then leave game back to select (pause -> Quit to Main Menu -> Yes) -> stops ambience cleanly.
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})) // skip deal reveal
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: 'p', Text: "p"}))
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: 'h', Text: "h"}))
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyLeft}))
	_, _ = menu.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if menu.game.Screen != "select" {
		t.Fatalf("expected select screen after quit-to-menu, got screen=%q modal=%q", menu.game.Screen, menu.game.Modal)
	}
	audio.mu.Lock()
	stoppedID := audio.ambienceID
	stopCount := audio.ambienceStop
	audio.mu.Unlock()
	if stoppedID != "" || stopCount == 0 {
		t.Fatalf("leaving scene did not stop ambience: id=%q stops=%d", stoppedID, stopCount)
	}
}

// TestSSHLivingFXRealWireBandwidthAndProfiles measures actual live SSH wire
// bytes/sec on Nadia01 (ocean + palm living scene) under NORMAL (6 Hz),
// SPARSAM (3 Hz), and OFF profiles over the default directterm Wish SSH pipeline.
func TestSSHLivingFXRealWireBandwidthAndProfiles(t *testing.T) {
	assets := mustTestAssets(t)
	srv, err := Start(Config{
		Listen:            "127.0.0.1:0",
		HostKeyPath:       filepath.Join(t.TempDir(), "host_ed25519"),
		MaxSessions:       4,
		RateEvery:         0,
		Colors:            "truecolor",
		Renderer:          "direct",
		Direct:            true,
		ReducedMotion:     false,
		DeterministicSeed: 13,
	}, assets, t.Logf)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Shutdown(context.Background())

	client := dialTestSSH(t, srv)
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	if err := sess.RequestPty("xterm-256color", 40, 104, gossh.TerminalModes{}); err != nil {
		t.Fatalf("RequestPty: %v", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := sess.Shell(); err != nil {
		t.Fatalf("Shell: %v", err)
	}

	var mu sync.Mutex
	var buf bytes.Buffer
	var totalBytes int64
	go func() {
		tmp := make([]byte, 8192)
		for {
			n, rerr := stdout.Read(tmp)
			if n > 0 {
				mu.Lock()
				buf.Write(tmp[:n])
				totalBytes += int64(n)
				mu.Unlock()
			}
			if rerr != nil {
				return
			}
		}
	}()
	waitFor := func(substr string) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			s := buf.String()
			mu.Unlock()
			if strings.Contains(s, substr) {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q over SSH", substr)
	}
	measureWindow := func(dur time.Duration) int64 {
		time.Sleep(250 * time.Millisecond) // let transition frame settle
		mu.Lock()
		start := totalBytes
		mu.Unlock()
		time.Sleep(dur)
		mu.Lock()
		end := totalBytes
		mu.Unlock()
		return end - start
	}

	// Navigate to Azure Palms -> Nadia (rich ocean + palm living scene) and hide cards
	waitFor("E N T E R")
	_, _ = stdin.Write([]byte("\r"))
	waitFor("C H E C K")
	time.Sleep(400 * time.Millisecond)
	_, _ = stdin.Write([]byte("\r")) // collection (Grand Riviera)
	waitFor("Enter: Open")
	_, _ = stdin.Write([]byte("\x1b[C")) // Azure Palms Resort
	time.Sleep(150 * time.Millisecond)
	_, _ = stdin.Write([]byte("\r")) // select
	waitFor("Choose your opponent")
	// Move to Nadia (index 7 in Azure Palms)
	for range 7 {
		_, _ = stdin.Write([]byte("\x1b[C"))
		time.Sleep(30 * time.Millisecond)
	}
	waitFor("Nadia")
	_, _ = stdin.Write([]byte("\r")) // intro
	waitFor("Start game")
	_, _ = stdin.Write([]byte("\r")) // game (nadia01)
	waitFor("Space: Hide cards")
	time.Sleep(1300 * time.Millisecond) // let initial deal animation finish
	mu.Lock()
	buf.Reset()
	mu.Unlock()
	_, _ = stdin.Write([]byte(" ")) // hide drawer so full living ocean is visible!
	// Directterm diffs "Space: Hide cards" -> "Space: Show cards" by sending only "Show"!
	waitFor("Show")

	// 1. Measure NORMAL (6 Hz) steady-state wire bytes over 1.2s
	normalBytes := measureWindow(1200 * time.Millisecond)
	normalKBps := float64(normalBytes) / 1.2 / 1024.0

	// 2. Switch Living scene FX in Settings: NORMAL -> FULL -> OFF (row 4, 2x Enter)
	mu.Lock()
	buf.Reset()
	mu.Unlock()
	_, _ = stdin.Write([]byte("p"))
	waitFor("TAKE YOUR TIME")
	_, _ = stdin.Write([]byte("s"))
	waitFor("NORMAL")
	for range 4 {
		_, _ = stdin.Write([]byte("\x1b[B"))
		time.Sleep(30 * time.Millisecond)
	}
	_, _ = stdin.Write([]byte("\r")) // NORMAL -> FULL
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	buf.Reset()
	mu.Unlock()
	_, _ = stdin.Write([]byte("\r")) // FULL -> OFF
	waitFor("OFF")
	_, _ = stdin.Write([]byte("\x1b")) // Settings -> Pause
	time.Sleep(100 * time.Millisecond)
	_, _ = stdin.Write([]byte("\x1b")) // Pause -> Game
	offBytes := measureWindow(1200 * time.Millisecond)
	offKBps := float64(offBytes) / 1.2 / 1024.0

	// 3. Switch Living scene FX: OFF -> SPARSAM (row 4, 1x Enter)
	mu.Lock()
	buf.Reset()
	mu.Unlock()
	_, _ = stdin.Write([]byte("p"))
	waitFor("TAKE YOUR TIME")
	_, _ = stdin.Write([]byte("s"))
	waitFor("OFF")
	for range 4 {
		_, _ = stdin.Write([]byte("\x1b[B"))
		time.Sleep(30 * time.Millisecond)
	}
	mu.Lock()
	buf.Reset()
	mu.Unlock()
	_, _ = stdin.Write([]byte("\r")) // OFF -> SPARSAM
	waitFor("SPARSAM")
	_, _ = stdin.Write([]byte("\x1b"))
	time.Sleep(100 * time.Millisecond)
	_, _ = stdin.Write([]byte("\x1b"))
	sparsamBytes := measureWindow(1200 * time.Millisecond)
	sparsamKBps := float64(sparsamBytes) / 1.2 / 1024.0

	t.Logf("LIVE SSH NADIA01 WIRE BANDWIDTH (104x40 TrueColor directterm): NORMAL(6Hz)=%.2f kB/s (%d B), SPARSAM(3Hz)=%.2f kB/s (%d B), OFF=%.2f kB/s (%d B)",
		normalKBps, normalBytes, sparsamKBps, sparsamBytes, offKBps, offBytes)

	if normalBytes == 0 {
		t.Fatal("NORMAL (6Hz) living scene emitted 0 bytes over SSH — living FX did not animate")
	}
	if normalKBps > 120.0 {
		t.Fatalf("NORMAL (6Hz) living scene exceeded 120 kB/s ceiling: %.2f kB/s", normalKBps)
	}
	if sparsamBytes >= normalBytes {
		t.Fatalf("SPARSAM (3Hz, %d B) was not smaller than NORMAL (6Hz, %d B)", sparsamBytes, normalBytes)
	}
	if offBytes > 25000 {
		t.Fatalf("OFF profile emitted unexpectedly high bytes: %d B", offBytes)
	}

	_, _ = stdin.Write([]byte("q"))
	time.Sleep(150 * time.Millisecond)
	_, _ = stdin.Write([]byte("\r"))
}

// TestSSHUsernameProfileAutoLoginAndWelcomeBack verifies that connecting with
// `ssh <profile-id>@host` automatically attaches the profile, greets the player
// with "Welcome back, <NICK>" in the SSH lobby, and hydrates progress inside
// the game without requiring manual code entry.
func TestSSHUsernameProfileAutoLoginAndWelcomeBack(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "profiles.sqlite")
	store, err := profilesqlite.Open(ctx, profilesqlite.Config{
		Path:        dbPath,
		Catalog:     ui.ProfileCatalog(),
		AllowCreate: true,
		AutoMigrate: true,
	})
	if err != nil {
		t.Fatalf("profilesqlite.Open: %v", err)
	}
	defer store.Close()

	seed := store.NewSession("127.0.0.1")
	res, err := seed.Create(ctx, "NORIN")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := seed.RecordRun(ctx, profile.RunEvent{
		RunID:        "0102030405060708090a0b0c0d0e0f10",
		CollectionID: progress.GrandRivieraHotel,
		CharacterID:  "amy",
		ScoreVersion: progress.RoyalScoreVersion,
		LostHands:    0,
		LostStages:   0,
		CompletedAt:  time.Now().UTC(),
	}); err != nil {
		t.Fatalf("RecordRun: %v", err)
	}
	_ = seed.Close()

	assets := mustTestAssets(t)
	srv, err := Start(Config{
		Listen:          "127.0.0.1:0",
		HostKeyPath:     filepath.Join(t.TempDir(), "host_ed25519"),
		MaxSessions:     4,
		RateEvery:       0,
		Colors:          "truecolor",
		Renderer:        "direct",
		Direct:          false,
		ReducedMotion:   true,
		ProfileProvider: store,
	}, assets, t.Logf)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Shutdown(ctx)

	// Dial with the 16-char Profile ID as the SSH username.
	cfg := &gossh.ClientConfig{
		User:            res.SaveCode,
		HostKeyCallback: gossh.FixedHostKey(srv.HostPublicKey()),
		Timeout:         5 * time.Second,
	}
	client, err := gossh.Dial("tcp", srv.Addr(), cfg)
	if err != nil {
		t.Fatalf("gossh.Dial(%q): %v", res.SaveCode, err)
	}
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()
	if err := sess.RequestPty("xterm-256color", 40, 104, gossh.TerminalModes{}); err != nil {
		t.Fatalf("RequestPty: %v", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := sess.Shell(); err != nil {
		t.Fatalf("Shell: %v", err)
	}

	var mu sync.Mutex
	var buf bytes.Buffer
	go func() {
		tmp := make([]byte, 8192)
		for {
			n, rerr := stdout.Read(tmp)
			if n > 0 {
				mu.Lock()
				buf.Write(tmp[:n])
				mu.Unlock()
			}
			if rerr != nil {
				return
			}
		}
	}()
	waitFor := func(substr string) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			s := buf.String()
			mu.Unlock()
			if strings.Contains(s, substr) {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		mu.Lock()
		got := buf.String()
		mu.Unlock()
		t.Fatalf("timed out waiting for %q over SSH; got tail:\n%q", substr, got[max(0, len(got)-600):])
	}

	// 1. SSH lobby greets the player by nickname and shows progress summary.
	waitFor("Welcome back, NORIN")
	waitFor("1/36 beaten")

	// 2. Press Enter to launch the game, pass opening + Check-in -> header shows NORIN!
	_, _ = stdin.Write([]byte("\r"))
	waitFor("E N T E R")
	_, _ = stdin.Write([]byte("\r"))
	waitFor("C H E C K")
	time.Sleep(400 * time.Millisecond)
	_, _ = stdin.Write([]byte("\r"))
	waitFor("P Profile")
	waitFor("NORIN")

	_, _ = stdin.Write([]byte("q"))
	time.Sleep(100 * time.Millisecond)
	_, _ = stdin.Write([]byte("\r"))
}
