// Package cell holds the unit everything on screen is made of: one character
// cell with its colours. Screens and artwork are composed from cells and turned
// into escape sequences once, at the very end.
package cell

import (
	"fmt"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Color is a 24-bit colour. The zero value is the terminal's default colour.
type Color uint32

const set Color = 1 << 24

func RGB(r, g, b byte) Color { return set | Color(r)<<16 | Color(g)<<8 | Color(b) }

func hexNibble(b byte) (uint32, bool) {
	switch {
	case b >= '0' && b <= '9':
		return uint32(b - '0'), true
	case b >= 'a' && b <= 'f':
		return uint32(b-'a') + 10, true
	case b >= 'A' && b <= 'F':
		return uint32(b-'A') + 10, true
	default:
		return 0, false
	}
}

// Hex parses "#RRGGBB". Theme colours are compile-time constants, so a malformed
// one is a programming error and yields the default colour.
func Hex(s string) Color {
	if len(s) != 7 || s[0] != '#' {
		return 0
	}
	var v uint32
	for i := 1; i < 7; i++ {
		n, ok := hexNibble(s[i])
		if !ok {
			return 0
		}
		v = v<<4 | n
	}
	return set | Color(v)
}

// Attr is a set of text attributes.
type Attr uint8

const (
	Bold Attr = 1 << iota
	Faint
	Italic
	Underline
	Reverse
	Strike
)

var attrCodes = [...]struct {
	attr Attr
	code byte
}{{Bold, '1'}, {Faint, '2'}, {Italic, '3'}, {Underline, '4'}, {Reverse, '7'}, {Strike, '9'}}

// Cell is one character cell. Rune is 0 in the second half of a wide character.
type Cell struct {
	Rune   rune
	FG, BG Color
	Attr   Attr
}

type style struct {
	fg, bg Color
	attr   Attr
}

// Append decodes one line of text with SGR colours and appends its cells to dst.
// Anything that is not printable text, a true-colour SGR or a plain attribute is
// an error, so no other escape sequence can reach the terminal this way.
func Append(dst []Cell, line string) ([]Cell, error) {
	var st style
	for i := 0; i < len(line); {
		b := line[i]
		if b >= 0x20 && b < 0x7f {
			dst = append(dst, Cell{rune(b), st.fg, st.bg, st.attr})
			i++
			continue
		}
		if b == 0x1b {
			n, err := st.apply(line[i:])
			if err != nil {
				return dst, err
			}
			i += n
			continue
		}
		r, n := utf8.DecodeRuneInString(line[i:])
		if r < 0xa0 || r == 0x2028 || r == 0x2029 || r == utf8.RuneError && n == 1 {
			return dst, fmt.Errorf("control or invalid character %#x", line[i])
		}
		i += n
		switch width(r) {
		case 1:
			dst = append(dst, Cell{r, st.fg, st.bg, st.attr})
		case 2:
			dst = append(dst, Cell{r, st.fg, st.bg, st.attr}, Cell{0, st.fg, st.bg, st.attr})
		}
	}
	return dst, nil
}

// WritePlain writes plain styled text (without escape parsing) directly into
// dst, stopping at len(dst), and returns the number of cells written. Wide
// runes occupy two cells with a trailing zero-rune continuation cell.
func WritePlain(dst []Cell, s string, fg, bg Color, attr Attr) int {
	col := 0
	n := len(dst)
	for i := 0; i < len(s) && col < n; {
		b := s[i]
		if b >= 0x20 && b < 0x7f {
			dst[col] = Cell{rune(b), fg, bg, attr}
			col++
			i++
			continue
		}
		if b < 0x80 {
			break
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if r < 0xa0 || r == 0x2028 || r == 0x2029 || r == utf8.RuneError && sz == 1 {
			break
		}
		i += sz
		switch width(r) {
		case 1:
			dst[col] = Cell{r, fg, bg, attr}
			col++
		case 2:
			dst[col] = Cell{r, fg, bg, attr}
			col++
			if col < n {
				dst[col] = Cell{0, fg, bg, attr}
				col++
			}
		}
	}
	return col
}

// PlainWidth returns the terminal cell width of plain text s (no escapes),
// avoiding allocations on ASCII and common UI symbols.
func PlainWidth(s string) int {
	w := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b >= 0x20 && b < 0x7f {
			w++
			i++
			continue
		}
		if b < 0x80 {
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
		w += width(r)
	}
	return w
}

func width(r rune) int {
	if r < 0x300 || (r >= 0x2500 && r < 0x25a0) ||
		(r >= 0x2190 && r <= 0x2195) ||
		(r >= 0x2660 && r <= 0x2667) ||
		r == '—' || r == '…' || r == '−' || r == '’' || r == '▸' || r == '◆' || r == '✦' {
		return 1
	}
	return ansi.StringWidth(string(r))
}

// apply reads one SGR sequence at the start of s and returns its length.
func (st *style) apply(s string) (int, error) {
	if len(s) < 3 || s[1] != '[' {
		return 0, fmt.Errorf("unsupported escape sequence")
	}
	var p [32]int
	n, i := 1, 2
	for ; i < len(s) && s[i] != 'm'; i++ {
		switch {
		case s[i] == ';' && n < len(p):
			n++
		case s[i] >= '0' && s[i] <= '9' && p[n-1] < 1000:
			p[n-1] = p[n-1]*10 + int(s[i]-'0')
		default:
			return 0, fmt.Errorf("only SGR styling is allowed")
		}
	}
	if i == len(s) {
		return 0, fmt.Errorf("unterminated escape sequence")
	}
	for k := 0; k < n; k++ {
		switch v := p[k]; v {
		case 0:
			*st = style{}
		case 1:
			st.attr |= Bold
		case 2:
			st.attr |= Faint
		case 3:
			st.attr |= Italic
		case 4:
			st.attr |= Underline
		case 7:
			st.attr |= Reverse
		case 9:
			st.attr |= Strike
		case 22:
			st.attr &^= Bold | Faint
		case 39:
			st.fg = 0
		case 49:
			st.bg = 0
		case 38, 48:
			if k+4 >= n || p[k+1] != 2 || p[k+2] > 255 || p[k+3] > 255 || p[k+4] > 255 {
				return 0, fmt.Errorf("only 24-bit colours are allowed")
			}
			c := RGB(byte(p[k+2]), byte(p[k+3]), byte(p[k+4]))
			if v == 38 {
				st.fg = c
			} else {
				st.bg = c
			}
			k += 4
		default:
			return 0, fmt.Errorf("unsupported SGR %d", v)
		}
	}
	return i + 1, nil
}

// AppendANSI appends cells as text with the fewest colour changes that show the
// same thing, and leaves the terminal style reset.
func AppendANSI(dst []byte, cells []Cell) []byte {
	var cur style
	for _, c := range cells {
		if c.Rune == 0 {
			continue
		}
		want := style{c.FG, c.BG, c.Attr}
		if c.Rune == ' ' && c.Attr&(Underline|Reverse|Strike) == 0 {
			// Only the background of a blank is visible.
			want.fg, want.attr = cur.fg, cur.attr
			if cur.attr&(Underline|Reverse|Strike) != 0 {
				want.fg, want.attr = 0, 0
			}
		}
		if want != cur {
			dst = appendSGR(dst, cur, want)
			cur = want
		}
		if c.Rune < utf8.RuneSelf {
			dst = append(dst, byte(c.Rune))
		} else {
			dst = utf8.AppendRune(dst, c.Rune)
		}
	}
	if cur != (style{}) {
		dst = append(dst, "\x1b[m"...)
	}
	return dst
}

func appendSGR(dst []byte, from, to style) []byte {
	if to == (style{}) {
		return append(dst, "\x1b[m"...)
	}
	dst = append(dst, "\x1b["...)
	clearedAttr := from.attr &^ to.attr
	needFullReset := clearedAttr&^(Bold|Faint) != 0
	// If turning off Bold/Faint or resetting FG/BG while both colours also change,
	// a 2-byte "0;" reset is shorter than selective codes.
	if !needFullReset {
		fgKept := to.fg != 0 && to.fg == from.fg
		bgKept := to.bg != 0 && to.bg == from.bg
		if (clearedAttr != 0 || (from.fg != 0 && to.fg == 0) || (from.bg != 0 && to.bg == 0)) && !fgKept && !bgKept {
			needFullReset = true
		}
	}
	if needFullReset {
		dst = append(dst, "0;"...)
		from = style{}
	} else {
		if clearedAttr&(Bold|Faint) != 0 {
			dst = append(dst, "22;"...)
			from.attr &^= Bold | Faint
		}
		if from.fg != 0 && to.fg == 0 {
			dst = append(dst, "39;"...)
			from.fg = 0
		}
		if from.bg != 0 && to.bg == 0 {
			dst = append(dst, "49;"...)
			from.bg = 0
		}
	}
	for _, a := range attrCodes {
		if to.attr&^from.attr&a.attr != 0 {
			dst = append(dst, a.code, ';')
		}
	}
	if to.fg != from.fg {
		dst = appendColor(append(dst, "38;2;"...), to.fg)
	}
	if to.bg != from.bg {
		dst = appendColor(append(dst, "48;2;"...), to.bg)
	}
	dst[len(dst)-1] = 'm'
	return dst
}

func appendDecSemi(dst []byte, v byte) []byte {
	if v >= 100 {
		q := v / 100
		r := v - q*100
		return append(dst, '0'+q, '0'+r/10, '0'+r%10, ';')
	}
	if v >= 10 {
		return append(dst, '0'+v/10, '0'+v%10, ';')
	}
	return append(dst, '0'+v, ';')
}

func appendColor(dst []byte, c Color) []byte {
	dst = appendDecSemi(dst, byte(c>>16))
	dst = appendDecSemi(dst, byte(c>>8))
	return appendDecSemi(dst, byte(c))
}

// Style returns the escape sequence that switches a reset terminal to the given
// colours.
func Style(fg, bg Color, attr Attr) string {
	return string(appendSGR(nil, style{}, style{fg, bg, attr}))
}
