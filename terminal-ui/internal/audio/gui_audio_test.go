package audio

import (
	"os"
	"testing"
	"time"

	"midnight-royale/assets/sound"
	"midnight-royale/internal/sfx"
)

// One optional, short real-device smoke check; no audible-quality assertion.
func TestGUIAudioAssets(t *testing.T) {
	if os.Getenv("MR_AUDIO_SMOKE") != "1" {
		t.Skip("real device smoke is opt-in")
	}
	e := New(sound.Files)
	defer e.StopAll()
	deadline := time.Now().Add(6 * time.Second)
	for {
		e.mu.Lock()
		ready, err := e.newPlayer != nil, e.initErr
		e.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("audio not ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, name := range []string{sfx.Blip, sfx.Lost, sfx.NewGameStart, sfx.Win} {
		e.Play(name)
		e.mu.Lock()
		n := len(e.players[name])
		playing := n == 1 && e.players[name][0].IsPlaying()
		e.mu.Unlock()
		if !playing {
			t.Fatalf("%s not playing", name)
		}
		time.Sleep(30 * time.Millisecond)
		e.Play(name)
		e.mu.Lock()
		n = len(e.players[name])
		e.mu.Unlock()
		if n != 1 {
			t.Fatalf("%s stacked duplicates", name)
		}
		e.Stop(name)
		t.Logf("%s: decoded, asynchronous playback, duplicate bounded, stopped", name)
	}
	e.PlayMusic()
	e.StopMusic()
	e.Play(sfx.Win)
	e.SetEnabled(false)
	e.mu.Lock()
	active := e.totalLocked()
	music := e.music
	e.mu.Unlock()
	if active != 0 || music != nil {
		t.Fatal("mute did not stop audio")
	}
}
