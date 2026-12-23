// Package sfx names the game's sounds and describes what can play them. The game
// logic only knows this package, never an audio device.
package sfx

import "time"

const (
	CardPlace    = "card-place"
	CardShuffle  = "card-shuffle"
	CardSlide    = "card-slide"
	ChipLay      = "chip-lay"
	Blip         = "blip"
	Lost         = "lost"
	TurnWin      = "turn-win"
	NewGameStart = "new-game-start"
	Win          = "win"
	Pause        = "esc"

	// Music is the looping intro theme.
	Music = "intro-music"
)

// Names lists every sound effect.
var Names = []string{CardPlace, CardShuffle, CardSlide, ChipLay, Blip, Lost, TurnWin, NewGameStart, Win, Pause}

// Player plays sounds without ever blocking the game.
type Player interface {
	Play(name string)
	Stop(name string)
	PlayMusic()
	FadeMusic(time.Duration)
	StopMusic()
	SetEnabled(bool)
}

// AudioPairInfo describes an optional SSH sound pack and session pairing details.
type AudioPairInfo struct {
	Enabled         bool
	PageURL         string
	HelperURL       string
	PairCode        string
	SFXPackBytes    int64
	MusicPackBytes  int64
	TotalPackBytes  int64
	CodecSummary    string
	ClientConnected bool
}

// AudioSession is the per-connection optional local-audio handle used by SSH
// sessions. Every method must be non-blocking and safe for concurrent calls.
type AudioSession interface {
	Player
	PairInfo() AudioPairInfo
	Connected() bool
	SetOnPaired(fn func())
	Close()
}

// AudioSessionProvider creates one isolated AudioSession per SSH connection.
type AudioSessionProvider interface {
	NewSession() AudioSession
}
