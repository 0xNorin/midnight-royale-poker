// Package assets embeds the artwork. Sound lives in its own package, so that a
// build without audio, such as a server, does not carry it.
package assets

import _ "embed"

// Art is the prebuilt embedded artwork pack (rebuilt in the private development tree).
//
//go:embed art.pack
var Art []byte

// Poses is the prebuilt embedded portrait animation overlay pack (rebuilt in the private development tree).
//
//go:embed poses.pack
var Poses []byte

// CheckIn is the compact embedded Check-in concierge portrait pack (56, 60, 68, 80).
//
//go:embed checkin.pack
var CheckIn []byte
