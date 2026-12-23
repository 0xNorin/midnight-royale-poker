package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"midnight-royale/internal/sfx"
	"midnight-royale/internal/sshaudio"
)

type recordingPlayer struct {
	mu      sync.Mutex
	enabled bool
	played  []string
	music   int
	faded   int
	stopped int
	notify  chan string
}

func newRecordingPlayer() *recordingPlayer {
	return &recordingPlayer{notify: make(chan string, 64)}
}

func (p *recordingPlayer) send(ev string) {
	select {
	case p.notify <- ev:
	default:
	}
}

func (p *recordingPlayer) Play(name string) {
	p.mu.Lock()
	p.played = append(p.played, name)
	p.mu.Unlock()
	p.send("play:" + name)
}

func (p *recordingPlayer) Stop(name string) { p.send("stop:" + name) }
func (p *recordingPlayer) PlayMusic() {
	p.mu.Lock()
	p.music++
	p.mu.Unlock()
	p.send("music_play")
}
func (p *recordingPlayer) FadeMusic(time.Duration) {
	p.mu.Lock()
	p.faded++
	p.mu.Unlock()
	p.send("music_fade")
}
func (p *recordingPlayer) StopMusic() {
	p.mu.Lock()
	p.stopped++
	p.mu.Unlock()
	p.send("music_stop")
}
func (p *recordingPlayer) SetEnabled(on bool) {
	p.mu.Lock()
	p.enabled = on
	p.mu.Unlock()
	if on {
		p.send("enabled:true")
	} else {
		p.send("enabled:false")
	}
}

func (p *recordingPlayer) waitFor(t *testing.T, want string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case got := <-p.notify:
			if got == want {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for player event %q", want)
		}
	}
}

func startTestBridge(t *testing.T) *sshaudio.Bridge {
	t.Helper()
	src := filepath.Join("..", "..", "assets", "sound")
	packDir := filepath.Join(t.TempDir(), "sound-pack")
	if _, err := sshaudio.BuildSoundPack(src, packDir, "2.1.1-test"); err != nil {
		t.Fatalf("BuildSoundPack: %v", err)
	}
	b, err := sshaudio.StartBridge("127.0.0.1:0", packDir)
	if err != nil {
		t.Fatalf("StartBridge: %v", err)
	}
	t.Cleanup(func() { _ = b.Shutdown(context.Background()) })
	return b
}

func TestSplitPairURL(t *testing.T) {
	u, c := splitPairURL("http://localhost:22223/#pair=ABCD-EFGH")
	if u != "http://localhost:22223/" || c != "ABCD-EFGH" {
		t.Fatalf("splitPairURL = (%q, %q), want (%q, %q)", u, c, "http://localhost:22223/", "ABCD-EFGH")
	}
	u2, c2 := splitPairURL("http://localhost:22223/")
	if u2 != "http://localhost:22223/" || c2 != "" {
		t.Fatalf("splitPairURL plain = (%q, %q)", u2, c2)
	}
}

func TestConsentDeclineDownloadsNothing(t *testing.T) {
	bridge := startTestBridge(t)
	sess := bridge.NewSession()
	defer sess.Close()
	cacheDir := filepath.Join(t.TempDir(), "audio-cache")

	var out, errOut bytes.Buffer
	err := runWithIO(context.Background(), []string{
		"-cache-dir", cacheDir,
		bridge.BaseURL(), sess.PairInfo().PairCode,
	}, runIO{
		in:     strings.NewReader("n\n"),
		out:    &out,
		errOut: &errOut,
	})
	if err != nil {
		t.Fatalf("decline run returned err: %v (stderr=%s)", err, errOut.String())
	}
	if !strings.Contains(out.String(), "Cancelled") {
		t.Fatalf("expected cancellation message, got:\n%s", out.String())
	}
	if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
		t.Fatalf("declining download must not create cache dir: stat err=%v", err)
	}
}

func TestHelperFullLifecycleApproveCacheReuseStatusAndClear(t *testing.T) {
	bridge := startTestBridge(t)
	cacheDir := filepath.Join(t.TempDir(), "audio-cache")

	// Session 1: accept consent prompt, paste full #pair= browser link, verify
	// download, track count, playback events, and clean exit on SSH revoke.
	sess1 := bridge.NewSession()
	sess1.SetEnabled(true)
	sess1.PlayMusic()

	p1 := newRecordingPlayer()
	var loadedTracks int
	var out1, err1 bytes.Buffer
	done1 := make(chan error, 1)
	link1 := strings.TrimRight(bridge.BaseURL(), "/") + "/#pair=" + sess1.PairInfo().PairCode
	go func() {
		done1 <- runWithIO(context.Background(), []string{"-cache-dir", cacheDir, link1}, runIO{
			in:     strings.NewReader("y\n"),
			out:    &out1,
			errOut: &err1,
			makePlayer: func(files map[string][]byte, _ io.Writer) (sfx.Player, func()) {
				loadedTracks = len(files)
				return p1, func() { p1.SetEnabled(false) }
			},
		})
	}()

	p1.waitFor(t, "music_play")
	sess1.Play(sfx.CardPlace)
	p1.waitFor(t, "play:"+sfx.CardPlace)
	sess1.FadeMusic(200 * time.Millisecond)
	p1.waitFor(t, "music_fade")
	sess1.SetEnabled(false)
	p1.waitFor(t, "enabled:false")
	sess1.Close()

	select {
	case err := <-done1:
		if err != nil {
			t.Fatalf("session 1 returned err: %v (stderr=%s)", err, err1.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("session 1 did not exit after SSH revoke")
	}
	if loadedTracks != len(sfx.Names)+1 {
		t.Fatalf("loaded %d tracks, want %d", loadedTracks, len(sfx.Names)+1)
	}
	if !strings.Contains(out1.String(), "Download and cache sound files here?") || !strings.Contains(out1.String(), "Cached ") {
		t.Fatalf("unexpected session 1 output:\n%s", out1.String())
	}

	// Verify -status reflects approved profile + cached pack.
	var stOut bytes.Buffer
	if err := runWithIO(context.Background(), []string{"-cache-dir", cacheDir, "-status"}, runIO{out: &stOut}); err != nil {
		t.Fatalf("-status err: %v", err)
	}
	if !strings.Contains(stOut.String(), "Approved:   true") || !strings.Contains(stOut.String(), "11 tracks") {
		t.Fatalf("unexpected -status output:\n%s", stOut.String())
	}

	// Session 2: pass ONLY the new pair code (reusing saved LastServer from
	// profile.json!), with empty stdin (no prompt!), and verify 0 B downloaded.
	sess2 := bridge.NewSession()
	sess2.SetEnabled(true)
	p2 := newRecordingPlayer()
	var out2, err2 bytes.Buffer
	done2 := make(chan error, 1)
	go func() {
		done2 <- runWithIO(context.Background(), []string{"-cache-dir", cacheDir, sess2.PairInfo().PairCode}, runIO{
			in:     strings.NewReader(""),
			out:    &out2,
			errOut: &err2,
			makePlayer: func(files map[string][]byte, _ io.Writer) (sfx.Player, func()) {
				return p2, func() { p2.SetEnabled(false) }
			},
		})
	}()

	p2.waitFor(t, "enabled:true")
	sess2.Play(sfx.Win)
	p2.waitFor(t, "play:"+sfx.Win)
	sess2.Close()

	select {
	case err := <-done2:
		if err != nil {
			t.Fatalf("session 2 returned err: %v (stderr=%s)", err, err2.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("session 2 did not exit after SSH revoke")
	}
	if !strings.Contains(out2.String(), "0 B downloaded") {
		t.Fatalf("expected 0 B cache reuse in session 2, got:\n%s", out2.String())
	}
	if strings.Contains(out2.String(), "Download and cache sound files here?") {
		t.Fatalf("session 2 unexpectedly re-prompted after prior approval:\n%s", out2.String())
	}

	// Verify -clear-cache removes the cache directory completely.
	var clrOut bytes.Buffer
	if err := runWithIO(context.Background(), []string{"-cache-dir", cacheDir, "-clear-cache"}, runIO{out: &clrOut}); err != nil {
		t.Fatalf("-clear-cache err: %v", err)
	}
	if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
		t.Fatalf("cache dir still exists after -clear-cache: %v", err)
	}
}
