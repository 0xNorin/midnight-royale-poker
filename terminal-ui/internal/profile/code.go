package profile

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
)

const (
	// CodeAlphabet is the 32-symbol unambiguous alphabet (Crockford-style:
	// omits I, L, O, U) yielding 5 random bits per symbol.
	CodeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

	// CodeSymbols is 28 uniform symbols = 140 bits of entropy.
	CodeSymbols = 28

	// CodeGroupSize formats the 28 symbols as 7 groups of 4.
	CodeGroupSize = 4

	// MaxCodeInputBytes bounds raw paste length before normalization.
	MaxCodeInputBytes = 64

	// CodeDigestPrefix domain-separates Save Code SHA-256 digests.
	CodeDigestPrefix = "mr-save-v1/"

	// MaxNicknameLength is the arcade nickname length cap.
	MaxNicknameLength = 8
)

var codeAlphabetLookup = func() [256]bool {
	var t [256]bool
	for i := 0; i < len(CodeAlphabet); i++ {
		t[CodeAlphabet[i]] = true
	}
	return t
}()

// FormatCode groups a validated 28-symbol normalized code into seven groups of
// four separated by hyphens (XXXX-XXXX-XXXX-XXXX-XXXX-XXXX-XXXX).
func FormatCode(normalized string) string {
	if len(normalized) != CodeSymbols {
		return normalized
	}
	var b strings.Builder
	b.Grow(CodeSymbols + CodeSymbols/CodeGroupSize - 1)
	for i := 0; i < CodeSymbols; i++ {
		if i > 0 && i%CodeGroupSize == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(normalized[i])
	}
	return b.String()
}

// NormalizeCode validates and canonicalizes a user-supplied Save Code.
// Accepts ASCII uppercase/lowercase letters in CodeAlphabet plus grouping
// hyphens and spaces; rejects overlong pastes (>64 bytes), multi-line input,
// non-ASCII/control bytes, excluded letters (I, L, O, U), and wrong length.
func NormalizeCode(raw string) (normalized, formatted string, err error) {
	if len(raw) == 0 || len(raw) > MaxCodeInputBytes {
		return "", "", ErrInvalidCode
	}
	var buf [CodeSymbols]byte
	n := 0
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '\n' || c == '\r' {
			return "", "", ErrInvalidCode
		}
		if c == '-' || c == ' ' {
			continue
		}
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if !codeAlphabetLookup[c] {
			return "", "", ErrInvalidCode
		}
		if n >= CodeSymbols {
			return "", "", ErrInvalidCode
		}
		buf[n] = c
		n++
	}
	if n != CodeSymbols {
		return "", "", ErrInvalidCode
	}
	normalized = string(buf[:])
	return normalized, FormatCode(normalized), nil
}

// HashCode computes the domain-separated SHA-256 digest of a normalized Save
// Code. It never accepts raw digests or malformed codes.
func HashCode(normalized string) ([32]byte, error) {
	norm, _, err := NormalizeCode(normalized)
	if err != nil {
		return [32]byte{}, err
	}
	// Ensure caller did not pass spaces/hyphens expecting HashCode to normalize silently
	// unless valid; using norm guarantees canonical hashing.
	var payload [len(CodeDigestPrefix) + CodeSymbols]byte
	copy(payload[:], CodeDigestPrefix)
	copy(payload[len(CodeDigestPrefix):], norm)
	return sha256.Sum256(payload[:]), nil
}

// GenerateCode mints a new 28-symbol (140-bit) Save Code using r (defaulting to
// crypto/rand.Reader) and returns its normalized form, hyphen-grouped display
// form, and SHA-256 digest.
func GenerateCode(r io.Reader) (normalized, formatted string, digest [32]byte, err error) {
	if r == nil {
		r = rand.Reader
	}
	var rnd [CodeSymbols]byte
	if _, err := io.ReadFull(r, rnd[:]); err != nil {
		return "", "", [32]byte{}, fmt.Errorf("profile: entropy read: %w", err)
	}
	var buf [CodeSymbols]byte
	// 256 is an exact multiple of 32 (8*32), so b & 0x1f is strictly uniform
	// with zero modulo bias.
	for i, b := range rnd {
		buf[i] = CodeAlphabet[b&0x1f]
	}
	normalized = string(buf[:])
	formatted = FormatCode(normalized)
	digest, err = HashCode(normalized)
	if err != nil {
		return "", "", [32]byte{}, err
	}
	return normalized, formatted, digest, nil
}

// NormalizeNickname validates and uppercases an optional arcade nickname.
// Empty input returns ("", nil) to represent Skip/Clear (stored as NULL).
// Non-ASCII bytes, spaces, control characters, ANSI escapes, leading
// punctuation, and lengths above 8 are rejected as a whole.
// Pattern: ^[A-Z0-9][A-Z0-9_-]{0,7}$
func NormalizeNickname(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if len(raw) > MaxNicknameLength {
		return "", ErrInvalidNickname
	}
	var buf [MaxNicknameLength]byte
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c > 0x7f {
			return "", ErrInvalidNickname
		}
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		isAlphaNum := (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if i == 0 {
			if !isAlphaNum {
				return "", ErrInvalidNickname
			}
		} else {
			if !isAlphaNum && c != '_' && c != '-' {
				return "", ErrInvalidNickname
			}
		}
		buf[i] = c
	}
	return string(buf[:len(raw)]), nil
}

// SanitizeNicknameForRender enforces nickname rules on read before rendering so
// corrupted or untrusted values can never inject control sequences or invalid
// glyphs into the terminal.
func SanitizeNicknameForRender(raw string) string {
	norm, err := NormalizeNickname(raw)
	if err != nil {
		return ""
	}
	return norm
}
