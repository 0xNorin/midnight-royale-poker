package audio

import (
	"io"
	"sync"
	"testing"
	"time"

	"midnight-royale/assets/sound"
	"midnight-royale/internal/sfx"
)

// fakePlayer records the lifecycle calls the engine makes on the looping
// theme player so tests can assert idempotency without real audio hardware.
type fakePlayer struct {
	mu                sync.Mutex
	playing           bool
	playCalls         int
	pauseAndStopCalls int
	volume            float64
	bufferSize        int
}

func (f *fakePlayer) Play() {
	f.mu.Lock()
	f.playCalls++
	f.playing = true
	f.mu.Unlock()
}
func (f *fakePlayer) PauseAndStopReading() {
	f.mu.Lock()
	f.pauseAndStopCalls++
	f.playing = false
	f.mu.Unlock()
}
func (f *fakePlayer) IsPlaying() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.playing
}
func (f *fakePlayer) SetVolume(v float64) {
	f.mu.Lock()
	f.volume = v
	f.mu.Unlock()
}
func (f *fakePlayer) SetBufferSize(n int) {
	f.mu.Lock()
	f.bufferSize = n
	f.mu.Unlock()
}

// testEngine returns an engine with the real sound files and a fake device.
func testEngine(device func(io.Reader) player) *Engine {
	e := &Engine{
		enabled:    true,
		files:      map[string][]byte{},
		ambienceFS: sound.Ambience,
		pcm:        map[string][]byte{},
		decoding:   map[string]bool{},
		players:    map[string][]player{},
		ambFading:  map[player]struct{}{},
		newPlayer:  device,
	}
	for _, name := range append([]string{sfx.Music}, sfx.Names...) {
		e.files[name], _ = sound.Files.ReadFile(name + ".ogg")
	}
	return e
}

// TestPlayMusicIdempotentWhilePlaying verifies a second PlayMusic while the
// player is still alive does not create another player.
func TestPlayMusicIdempotentWhilePlaying(t *testing.T) {
	var f *fakePlayer
	var created int
	e := testEngine(func(io.Reader) player {
		created++
		f = &fakePlayer{}
		return f
	})
	e.PlayMusic()
	if created != 1 || f == nil || !f.playing {
		t.Fatalf("first play: created=%d playing=%v", created, f != nil && f.playing)
	}
	e.PlayMusic()
	if created != 1 {
		t.Fatalf("duplicate play created a second player: created=%d", created)
	}
}

// TestStopMusicPausesAndDetaches verifies StopMusic actually halts the player
// and detaches it, so a later PlayMusic cannot stack on a still-alive player.
func TestStopMusicPausesAndDetaches(t *testing.T) {
	f := &fakePlayer{playing: true}
	e := &Engine{music: f}
	e.StopMusic()
	if e.music != nil {
		t.Fatal("StopMusic did not detach the player")
	}
	if f.pauseAndStopCalls != 1 {
		t.Fatalf("PauseAndStopReading calls=%d want 1", f.pauseAndStopCalls)
	}
	if f.playing {
		t.Fatal("player still reports playing after StopMusic")
	}
}

// TestStopMusicIdempotent verifies a second StopMusic is a safe no-op.
func TestStopMusicIdempotent(t *testing.T) {
	f := &fakePlayer{playing: true}
	e := &Engine{music: f}
	e.StopMusic()
	e.StopMusic()
	if e.music != nil {
		t.Fatal("second StopMusic reattached a player")
	}
	if f.pauseAndStopCalls != 1 {
		t.Fatalf("PauseAndStopReading calls=%d want 1 (idempotent)", f.pauseAndStopCalls)
	}
}

// TestPlayMusicDisabledNoop verifies a disabled engine never creates a player.
func TestPlayMusicDisabledNoop(t *testing.T) {
	var created int
	e := testEngine(func(io.Reader) player {
		created++
		return &fakePlayer{}
	})
	e.SetEnabled(false)
	e.PlayMusic()
	if created != 0 {
		t.Fatalf("disabled engine created a player: created=%d", created)
	}
	if e.music != nil {
		t.Fatal("disabled engine attached a player")
	}
}

// TestPlayMusicAfterStopCreatesFreshPlayer verifies a genuinely new lifecycle
// (stop then start) may create one fresh player.
func TestPlayMusicAfterStopCreatesFreshPlayer(t *testing.T) {
	var created int
	e := testEngine(func(io.Reader) player {
		created++
		return &fakePlayer{}
	})
	e.PlayMusic()
	e.StopMusic()
	e.PlayMusic()
	if created != 2 {
		t.Fatalf("created=%d want 2 (one fresh player per lifecycle)", created)
	}
}

func TestNewEngineFromMapAndWaitReady(t *testing.T) {
	blip, err := sound.Files.ReadFile(sfx.Blip + ".ogg")
	if err != nil {
		t.Fatal(err)
	}
	music, err := sound.Files.ReadFile(sfx.Music + ".ogg")
	if err != nil {
		t.Fatal(err)
	}
	e := newEngineFromMap(map[string][]byte{
		sfx.Blip:  blip,
		sfx.Music: music,
		"empty":   nil,
	}, nil)
	if len(e.files) != 2 {
		t.Fatalf("files=%d want 2", len(e.files))
	}
	var created int
	e.newPlayer = func(io.Reader) player {
		created++
		return &fakePlayer{}
	}
	close(e.ready)
	e.WaitReady(time.Second)
	e.Play(sfx.Blip)
	e.PlayMusic()
	if created != 2 {
		t.Fatalf("created=%d want 2", created)
	}
}
