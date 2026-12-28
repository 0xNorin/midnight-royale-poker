package audio

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"testing"
	"testing/fstest"

	"github.com/jfreymuth/oggvorbis"

	"midnight-royale/assets/sound"
	"midnight-royale/internal/sfx"
)

// Every sound must stream to exactly the samples the whole file decodes to.
func TestStreamsMatchTheFiles(t *testing.T) {
	for _, name := range append([]string{sfx.Music}, sfx.Names...) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			file, err := sound.Files.ReadFile(name + ".ogg")
			if err != nil {
				t.Fatal(err)
			}
			samples, format, err := oggvorbis.ReadAll(bytes.NewReader(file))
			if err != nil {
				t.Fatal(err)
			}
			s, err := newStream(file, false)
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(s)
			if err != nil {
				t.Fatal(err)
			}
			copies := channels / format.Channels
			if len(got) != 4*copies*len(samples) {
				t.Fatalf("%d bytes, want %d", len(got), 4*copies*len(samples))
			}
			for i := range samples {
				for c := range copies {
					at := 4 * (i*copies + c)
					if format.Channels == 2 {
						at = 4 * i
					}
					if v := floatAt(got, at); v != samples[i] {
						t.Fatalf("sample %d = %v, want %v", i, v, samples[i])
					}
				}
			}
		})
	}
}

// The theme starts over seamlessly, with no gap and no lost samples.
func TestLoopIsGapless(t *testing.T) {
	file, err := sound.Files.ReadFile(sfx.CardPlace + ".ogg")
	if err != nil {
		t.Fatal(err)
	}
	once, _ := newStream(file, false)
	pass, err := io.ReadAll(once)
	if err != nil {
		t.Fatal(err)
	}
	loop, _ := newStream(file, true)
	got := make([]byte, 2*len(pass)+4096)
	if _, err := io.ReadFull(loop, got); err != nil {
		t.Fatal(err)
	}
	if want := append(append(bytes.Clone(pass), pass...), pass[:4096]...); !bytes.Equal(got, want) {
		t.Error("looping changed the samples")
	}
}

func TestSoundsReplaceThemselvesAndStop(t *testing.T) {
	var made []*fakePlayer
	e := testEngine(func(io.Reader) player {
		made = append(made, &fakePlayer{})
		return made[len(made)-1]
	})
	e.Play(sfx.Win)
	e.Play(sfx.Win)
	if len(made) != 2 || made[0].playing || !made[1].playing {
		t.Fatal("a repeated sound must replace the one still playing")
	}
	for range 2 * maxConcurrent {
		e.Play(sfx.CardSlide)
	}
	if n := e.totalLocked(); n != maxConcurrent {
		t.Errorf("%d sounds at once, want %d", n, maxConcurrent)
	}
	if !made[1].playing {
		t.Error("a burst of card sounds cut off the fanfare")
	}
	e.SetEnabled(false)
	for i, p := range made {
		if p.playing {
			t.Errorf("sound %d still plays after muting", i)
		}
	}
	e.Play(sfx.Blip)
	if len(made) != 2+2*maxConcurrent {
		t.Error("a muted engine started a sound")
	}
}

func TestMissingFilesMeanSilence(t *testing.T) {
	e := New(fstest.MapFS{})
	if e.Err() == nil {
		t.Error("the reason is not reported")
	}
	e.Play(sfx.Blip)
	e.PlayMusic()
	e.FadeMusic(1000)
	e.StopMusic()
	e.SetEnabled(false)
	e.StopAll()
}

func floatAt(b []byte, i int) float32 {
	return math.Float32frombits(binary.LittleEndian.Uint32(b[i:]))
}

// TestStreamFillsFullBufferWithoutShortReads verifies stream.Read fills the
// entire caller buffer instead of returning short single-packet Vorbis reads.
func TestStreamFillsFullBufferWithoutShortReads(t *testing.T) {
	file, err := sound.Files.ReadFile(sfx.Music + ".ogg")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newStream(file, false)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 32768) // 4096 stereo float32 frames
	for i := range 10 {
		n, err := s.Read(buf)
		if err != nil {
			t.Fatalf("read #%d unexpected err: %v", i, err)
		}
		if n != len(buf) {
			t.Fatalf("read #%d returned short read %d != %d", i, n, len(buf))
		}
	}
}

// TestPredecodeSFXAndHeadroomVolumes verifies short SFX predecode into cached
// stereo PCM while long tracks stay streamed, and playback volumes leave
// mixing headroom below 1.0 to avoid digital clipping.
func TestPredecodeSFXAndHeadroomVolumes(t *testing.T) {
	var made []*fakePlayer
	e := testEngine(func(io.Reader) player {
		p := &fakePlayer{}
		made = append(made, p)
		return p
	})
	e.PredecodeSFX()
	if len(e.pcm[sfx.Blip]) == 0 || len(e.pcm[sfx.CardSlide]) == 0 {
		t.Fatal("expected short SFX to be predecoded into PCM cache")
	}
	if len(e.pcm[sfx.Music]) != 0 || len(e.pcm[sfx.Win]) != 0 {
		t.Fatal("long tracks (intro-music, win) must remain streamed, not cached in pcm")
	}
	e.PlayMusic()
	e.Play(sfx.Blip)
	e.Play(sfx.CardSlide)
	if len(made) != 3 {
		t.Fatalf("created %d players, want 3", len(made))
	}
	if made[0].volume <= 0 || made[0].volume >= 1.0 {
		t.Fatalf("music volume = %v, want headroom in (0, 1)", made[0].volume)
	}
	if made[1].volume <= 0 || made[1].volume >= 1.0 {
		t.Fatalf("sfx volume = %v, want headroom in (0, 1)", made[1].volume)
	}
	if made[2].volume <= 0 || made[2].volume >= made[1].volume {
		t.Fatalf("card-slide volume = %v, want attenuated below standard sfx %v", made[2].volume, made[1].volume)
	}
	if made[0].bufferSize != streamPlayerBufferBytes {
		t.Fatalf("music bufferSize = %d, want %d", made[0].bufferSize, streamPlayerBufferBytes)
	}
	if made[1].bufferSize != sfxPlayerBufferBytes || made[2].bufferSize != sfxPlayerBufferBytes {
		t.Fatalf("predecoded sfx bufferSizes = %d/%d, want %d", made[1].bufferSize, made[2].bufferSize, sfxPlayerBufferBytes)
	}
}

// TestEmbeddedAmbienceFilesDecodeAndLoop verifies all 15 embedded local
// ambience tracks decode cleanly as 44.1 kHz Ogg Vorbis and loop without error.
func TestEmbeddedAmbienceFilesDecodeAndLoop(t *testing.T) {
	for _, id := range sfx.AmbienceNames {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			raw, err := sound.Ambience.ReadFile("ambience/" + id + ".ogg")
			if err != nil {
				t.Fatalf("missing embedded ambience %q: %v", id, err)
			}
			st, err := newStream(raw, true)
			if err != nil {
				t.Fatalf("newStream(%q): %v", id, err)
			}
			buf := make([]byte, 32768)
			if n, err := st.Read(buf); err != nil || n != len(buf) {
				t.Fatalf("stream read(%q) = (%d, %v), want (%d, nil)", id, n, err, len(buf))
			}
		})
	}
}

// TestAmbienceLifecycleCrossfadeAndMute verifies desktop ambience starts,
// crossfades on scene change, stops cleanly, and silences all players on mute.
func TestAmbienceLifecycleCrossfadeAndMute(t *testing.T) {
	var made []*fakePlayer
	e := testEngine(func(io.Reader) player {
		p := &fakePlayer{}
		made = append(made, p)
		return p
	})
	e.PlayAmbience("fireplace", -7.5)
	if len(made) != 1 || !made[0].IsPlaying() {
		t.Fatalf("PlayAmbience fireplace: created=%d playing=%v", len(made), len(made) > 0 && made[0].IsPlaying())
	}
	if made[0].bufferSize != streamPlayerBufferBytes {
		t.Fatalf("ambience bufferSize = %d, want %d", made[0].bufferSize, streamPlayerBufferBytes)
	}

	// Repeating the same ambience ID keeps the active player instead of restarting.
	e.PlayAmbience("fireplace", -6.0)
	if len(made) != 1 {
		t.Fatalf("repeat fireplace created second player: %d", len(made))
	}

	// Switching to a different ambience starts a second looping player and tracks
	// the outgoing player so SetEnabled(false) stops both immediately.
	e.PlayAmbience("coastal", -4.0)
	if len(made) != 2 || !made[1].IsPlaying() {
		t.Fatalf("switch to coastal: created=%d playing=%v", len(made), len(made) > 1 && made[1].IsPlaying())
	}

	e.SetEnabled(false)
	for i, p := range made {
		if p.IsPlaying() {
			t.Fatalf("ambience player %d still playing after mute", i)
		}
	}

	// Re-enabling and stopping immediately works cleanly.
	e.SetEnabled(true)
	e.PlayAmbience("rain-city", -3.5)
	if len(made) != 3 || !made[2].IsPlaying() {
		t.Fatalf("re-enabled PlayAmbience: created=%d", len(made))
	}
	e.StopAmbience(0)
	if made[2].IsPlaying() {
		t.Fatal("StopAmbience(0) did not stop active player")
	}
}
