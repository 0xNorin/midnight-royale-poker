package introanim

import "math"

func (s screen) prism(t, pulse float64) {
	cx, cy := s.w/2, s.h/2
	for ring := 0; ring < 3; ring++ {
		r := (15 + float64(ring)*6 + 2*pulse) * (1 + smooth((t-1)/.85)*3)
		phase := t*2.7 + float64(ring)*.35
		for j := 0; j < 4; j++ {
			a := phase + float64(j)*math.Pi/2
			project := func(theta float64) (int, int) {
				return cx + int(math.Round(r*math.Cos(theta))), cy + int(math.Round(.34*r*math.Sin(theta)))
			}
			x, y := project(a)
			u, v := project(a + math.Pi/2)
			c := mix(cyan, pink, .5+.5*math.Cos(a))
			c = mix(night, c, (1-smooth((t-1.25)/.6))*(1-.33*float64(ring)))
			s.line(x, y, u, v, c)
			s.line(x, y, cx, cy-int(r), c)
			s.line(x, y, cx, cy+int(r), c)
		}
	}
}

var (
	crown = [10]string{
		".......#.......",
		"......###......",
		"#......#......#",
		"##....###....##",
		"###..#####..###",
		".#############.",
		".###.##.##.###.",
		"..###########..",
		"...............",
		"..###########..",
	}
	amber     = colors("FFF8D7", "FFF8D7", "FFF8D7", "FFE1A3", "FADB99", "DDB979", "DB8A58", "FCD297", "773552", "FFF1BD")
	spadeSuit = [9]string{"....#....", "...###...", "..#####..", ".#######.", "#########", "#########", ".##.#.##.", "....#....", "...###..."}
	heartSuit = [9]string{".##...##.", "####.####", "#########", "#########", "#########", ".#######.", "..#####..", "...###...", "....#...."}
)

func (s screen) crown(cx, y int, t, rise, pulse float64) {
	for j, line := range crown {
		for i, p := range line {
			if p == '#' {
				s.dot(cx+i-7, y+j, mix(amber[j], ice, .35*pulse))
			} else if j > 2 && i > 1 && i < 13 {
				s.dot(cx+i-7, y+j, night)
			}
		}
	}
	for side := -1; side <= 1; side += 2 {
		for j := 0; j < 3; j++ {
			length := int(rise * float64(27-j*6))
			for i := 0; i < length; i++ {
				x := cx + side*(10+i)
				phase := float64(i)*.28 - t*math.Pi
				c := mix(violet, cyan, .5+.5*math.Cos(phase))
				s.dot(x, y+3+j*2, mix(night, c, (1-float64(i)/float64(length))*.85))
			}
		}
	}
	if t > 2.9 {
		for side := -1; side <= 1; side += 2 {
			suit := &spadeSuit
			c := cyan
			if side > 0 {
				suit = &heartSuit
				c = pink
			}
			x0 := cx + side*41 - 4
			for j, row := range suit {
				for i, p := range row {
					if p == '#' {
						for dy := -1; dy <= 1; dy++ {
							s.line(x0+i-1, y+33+j+dy, x0+i+1, y+33+j+dy, night)
						}
					}
				}
			}
			for j, row := range suit {
				for i, p := range row {
					if p == '#' {
						s.dot(x0+i, y+33+j, mix(night, c, smooth((t-2.9)*4)*(.65+.35*pulse)))
					}
				}
			}
		}
	}
}
