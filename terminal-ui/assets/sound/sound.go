// Package sound embeds the sound effects, intro music, and seamless local
// ambience loops.
package sound

import "embed"

// Files holds <name>.ogg for every name in internal/sfx.
//
//go:embed *.ogg
var Files embed.FS

// Ambience holds ambience/<id>.ogg for every ID in internal/sfx.AmbienceNames.
//
//go:embed ambience/*.ogg
var Ambience embed.FS
