// Package sound embeds the sound effects and the intro music.
package sound

import "embed"

// Files holds <name>.ogg for every name in internal/sfx.
//
//go:embed *.ogg
var Files embed.FS
