// Package assets embeds the artwork. Sound lives in its own package, so that a
// build without audio, such as a server, does not carry it.
package assets

import _ "embed"

// Art is the picture pack; go run ./cmd/packart rebuilds it.
//
//go:embed art.pack
var Art []byte

// Poses is the portrait animation overlay pack; go run ./cmd/packposes rebuilds it.
//
//go:embed poses.pack
var Poses []byte
