package introanim

import (
	"math"

	"midnight-royale/internal/cell"
)

// Hand-cut faces. Each source row is doubled before adding the italic
// offset, so the chrome reflection can cross the middle of a stroke.
var font = map[rune][7]string{
	'M': {"###.....###", "####...####", "#####.#####", "###.###.###", "###..#..###", "###.....###", "###.....###"},
	'I': {"####", "####", "####", "####", "####", "####", "####"},
	'D': {"########.", "#########", "###...###", "###...###", "###...###", "#########", "########."},
	'N': {"###....###", "####...###", "#####..###", "###.##.###", "###..#####", "###...####", "###....###"},
	'G': {".########", "#########", "###......", "###.#####", "###...###", "#########", ".#######."},
	'H': {"###...###", "###...###", "###...###", "#########", "###...###", "###...###", "###...###"},
	'T': {"##########", "##########", "...####...", "...####...", "...####...", "...####...", "...####..."},
	'R': {"########.", "#########", "###...###", "########.", "###.###..", "###..###.", "###...###"},
	'O': {".#######.", "#########", "###...###", "###...###", "###...###", "#########", ".#######."},
	'Y': {"###....###", "###....###", ".###..###.", "..######..", "...####...", "...####...", "...####..."},
	'A': {"..######..", ".########.", "####..####", "###....###", "##########", "###....###", "###....###"},
	'L': {"###.....", "###.....", "###.....", "###.....", "###.....", "########", "########"},
	'E': {"########", "########", "###.....", "#######.", "###.....", "########", "########"},
}

func colors(hex ...string) []cell.Color {
	out := make([]cell.Color, len(hex))
	for i, h := range hex {
		out[i] = cell.Hex("#" + h)
	}
	return out
}

var (
	blueChrome = colors("D4FFFF", "91FDFF", "72F5FF", "38DCE8", "2EB5EA", "599BF1", "4863C5", "303185", "A2FCFF", "54E9FF", "34BBDD", "509AE8", "6963D4", "ABAAFF")
	roseChrome = colors("FFF0FD", "FFBEF6", "FF9BE3", "FA65C7", "FA59BA", "DF3C99", "AD2C7C", "691C60", "FFE3FE", "FF97DA", "FC67C5", "F04DAC", "CC398C", "FF81D5")
)

func (s screen) word(text string, y int, age float64, rose bool) {
	width := -2
	for _, r := range text {
		width += len(font[r][0]) + 2
	}
	ramp, shade, light := blueChrome, cell.Hex("#302374"), cyan
	if rose {
		ramp, shade, light = roseChrome, cell.Hex("#591C58"), pink
	}
	// A travelling scan head locks each slice in place. Offset the rows
	// only during acquisition, leaving a stable wordmark after the reveal.
	sweep := float64(s.w/2) + math.Mod(age+2.8, 4)*100 - 116
	for depth := 2; depth >= 0; depth-- {
		for j := 0; j < 14; j++ {
			x := 0
			for _, r := range text {
				for _, p := range font[r][j/2] {
					u := x
					if rose {
						u = width - x
					}
					px := (s.w-width)/2 + x + (13-j)/4 - 1
					x++
					if p != '#' {
						continue
					}
					local := age - float64(u)*.008
					if local < 0 {
						continue
					}
					py := y + j + depth
					if local < .29 {
						dir := 1
						if rose {
							dir = -1
						}
						offset := int((1 - smooth(local/.29)) * float64(10+(j*13)%12))
						px += dir * offset
						if depth == 0 {
							s.line(px+dir*offset/3, py, px, py, mix(shade, light, local*3))
							s.dot(px, py, ice)
						}
						continue
					}
					c := shade
					if depth == 0 {
						c = ramp[j]
						glint := 1 - math.Abs(float64(px)+float64(j)*.55-sweep)/5
						c = mix(c, ice, max(.85*glint, 1-(local-.29)*6))
					} else if depth == 2 {
						c = mix(shade, light, .19)
					}
					s.dot(px, py, c)
				}
				x += 2
			}
		}
	}
}
