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

	// CodeSymbols is 16 uniform symbols = 80 bits of entropy (~1.2e24 keys),
	// displayed as a single lowercase double-click-selectable Profile ID
	// (e.g. k7m94x2p8q3r5v6w) used identically for SSH login and desktop sync.
	CodeSymbols = 16

	// CodeGroupSize is kept for legacy callers; Profile IDs have no hyphens.
	CodeGroupSize = 4

	// MaxCodeInputBytes bounds raw paste length before normalization (wide
	// enough for full "ssh <id>@play.0xnorin.app" commands).
	MaxCodeInputBytes = 128

	// CodeDigestPrefix domain-separates Profile ID SHA-256 digests.
	CodeDigestPrefix = "mr-save-v1/"

	// MaxNicknameLength is the arcade nickname length cap.
	MaxNicknameLength = 8

	// DefaultSSHHost is the default host used when rendering SSH login commands.
	DefaultSSHHost = "play.0xnorin.app"
)

var codeAlphabetLookup = func() [256]bool {
	var t [256]bool
	for i := 0; i < len(CodeAlphabet); i++ {
		t[CodeAlphabet[i]] = true
	}
	return t
}()

// FormatCode returns the canonical lowercase 16-character Profile ID
// (e.g. "k7m94x2p8q3r5v6w") with no separators so it is double-click selectable
// and directly usable as the SSH username.
func FormatCode(normalized string) string {
	if len(normalized) != CodeSymbols {
		return strings.ToLower(normalized)
	}
	return strings.ToLower(normalized)
}

// SSHLoginCommand returns the ready-to-run SSH command for a Profile ID
// (e.g. "ssh k7m94x2p8q3r5v6w@play.0xnorin.app").
func SSHLoginCommand(code, host string) string {
	h := strings.TrimSpace(host)
	h = strings.TrimPrefix(h, "https://")
	h = strings.TrimPrefix(h, "http://")
	if idx := strings.IndexByte(h, '/'); idx >= 0 {
		h = h[:idx]
	}
	if h == "" {
		h = DefaultSSHHost
	}
	if _, formatted, err := NormalizeCode(code); err == nil {
		return "ssh " + formatted + "@" + h
	}
	return "ssh " + strings.ToLower(strings.TrimSpace(code)) + "@" + h
}

// MaskCode returns a compact masked representation of a Profile ID for safe
// display when screen-sharing or streaming.
func MaskCode(code string) string {
	if _, formatted, err := NormalizeCode(code); err == nil && len(formatted) >= 8 {
		return formatted[:4] + "••••••••" + formatted[len(formatted)-4:]
	}
	return "••••••••"
}

// extractCodeToken unwraps a pasted SSH login command such as
// "ssh k7m94x2p8q3r5v6w@play.0xnorin.app" or "k7m94x2p8q3r5v6w@host" down to
// the bare token so players can paste either their Profile ID or SSH command.
func extractCodeToken(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 4 && strings.EqualFold(s[:4], "ssh ") {
		s = strings.TrimSpace(s[4:])
		for strings.HasPrefix(s, "-") {
			sp := strings.IndexByte(s, ' ')
			if sp < 0 {
				break
			}
			flag := s[:sp]
			s = strings.TrimSpace(s[sp+1:])
			// Skip argument to -p / -l / -i if someone pasted custom ssh flags.
			if flag == "-p" || flag == "-l" || flag == "-i" {
				if sp2 := strings.IndexByte(s, ' '); sp2 >= 0 {
					s = strings.TrimSpace(s[sp2+1:])
				}
			}
		}
	}
	if at := strings.IndexByte(s, '@'); at > 0 {
		s = s[:at]
	}
	return strings.TrimSpace(s)
}

// NormalizeCode validates and canonicalizes a user-supplied Profile ID (or a
// pasted "ssh <id>@host" command). Accepts ASCII uppercase/lowercase letters in
// CodeAlphabet plus optional hyphens/spaces; rejects overlong pastes,
// multi-line input, non-ASCII/control bytes, excluded letters (I, L, O, U),
// and wrong length. Returns canonical uppercase normalized form (for hashing)
// and lowercase display formatted form.
func NormalizeCode(raw string) (normalized, formatted string, err error) {
	if len(raw) == 0 || len(raw) > MaxCodeInputBytes {
		return "", "", ErrInvalidCode
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\n' || raw[i] == '\r' || raw[i] < 0x20 || raw[i] > 0x7e {
			return "", "", ErrInvalidCode
		}
	}
	s := extractCodeToken(raw)
	if len(s) == 0 {
		return "", "", ErrInvalidCode
	}
	var buf [CodeSymbols]byte
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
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

// HashCode computes the domain-separated SHA-256 digest of a normalized Profile
// ID. It never accepts raw digests or malformed codes.
func HashCode(normalized string) ([32]byte, error) {
	norm, _, err := NormalizeCode(normalized)
	if err != nil {
		return [32]byte{}, err
	}
	var payload [len(CodeDigestPrefix) + CodeSymbols]byte
	copy(payload[:], CodeDigestPrefix)
	copy(payload[len(CodeDigestPrefix):], norm)
	return sha256.Sum256(payload[:]), nil
}

// GenerateCode mints a new 16-symbol (80-bit) Profile ID using r (defaulting to
// crypto/rand.Reader) and returns its canonical uppercase form, lowercase
// display form, and SHA-256 digest.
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
