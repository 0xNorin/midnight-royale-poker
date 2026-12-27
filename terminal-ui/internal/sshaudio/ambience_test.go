package sshaudio

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"midnight-royale/internal/sfx"
)

func TestOpusAmbiencePackAndSSEEvents(t *testing.T) {
	t.Parallel()
	ambDir := t.TempDir()
	// Populate synthetic Opus payloads for two allowlisted ambience tracks.
	for _, id := range []string{"coastal", "fireplace"} {
		payload := []byte("OggS\x00\x02OpusHead-test-" + id)
		if err := os.WriteFile(filepath.Join(ambDir, id+".opus"), payload, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outDir := filepath.Join(t.TempDir(), "pack")
	m, err := BuildSoundPackWithAmbience(filepath.Join("..", "..", "assets", "sound"), ambDir, outDir, "3.0.0")
	if err != nil {
		t.Fatalf("BuildSoundPackWithAmbience: %v", err)
	}
	if len(m.Ambience) != 2 || m.TotalAmbienceBytes == 0 {
		t.Fatalf("unexpected ambience manifest: %+v", m.Ambience)
	}

	bridge, err := StartBridge("127.0.0.1:0", outDir)
	if err != nil {
		t.Fatalf("StartBridge: %v", err)
	}
	defer bridge.Shutdown(context.Background())

	// Verify /pack/coastal.opus serves with opus codec content-type
	resp, err := http.Get(bridge.BaseURL() + "pack/coastal.opus")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "opus") {
		t.Fatalf("coastal.opus status=%d ct=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// Verify receiver HTML includes lazy ambience crossfade support
	if !strings.Contains(string(receiverHTML), "ambience_play") || !strings.Contains(string(receiverHTML), "ambience_stop") {
		t.Fatal("receiverHTML missing ambience_play/ambience_stop handlers")
	}

	// Verify live SSE ambience_play, mute, unmute resume, and ambience_stop
	sess := bridge.NewSession().(*Session)
	defer sess.Close()
	sess.SetEnabled(true)
	recv := &Receiver{BaseURL: bridge.BaseURL(), Sink: newRecordingSink()}
	if _, err := recv.Pair(context.Background(), sess.PairInfo().PairCode); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = recv.StreamEvents(ctx) }()

	sink := recv.Sink.(*recordingSink)
	sink.waitFor(t, 2*time.Second, func(e Event) bool { return e.Type == "sync" })

	var ap sfx.AmbiencePlayer = sess
	ap.PlayAmbience("coastal", -1.5)
	sink.waitFor(t, 2*time.Second, func(e Event) bool {
		return e.Type == "ambience_play" && e.ID == "coastal" && e.GainDB == -1.5
	})

	sess.SetEnabled(false)
	sink.waitFor(t, 2*time.Second, func(e Event) bool { return e.Type == "mute" })

	// Unmuting must automatically resume desired ambience track!
	sess.SetEnabled(true)
	sink.waitFor(t, 2*time.Second, func(e Event) bool {
		return e.Type == "ambience_play" && e.ID == "coastal" && e.Seq > 2
	})

	ap.StopAmbience(800 * time.Millisecond)
	sink.waitFor(t, 2*time.Second, func(e Event) bool {
		return e.Type == "ambience_stop" && e.FadeMS == 800
	})
}
