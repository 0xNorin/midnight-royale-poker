package introanim

import (
	"math"
	"math/rand/v2"

	"midnight-royale/internal/cell"
)

func (s screen) landscape(t, rise, pulse float64, horizon int) {
	cx := s.w / 2
	dusk, floor := cell.Hex("#872478"), cell.Hex("#371949")
	tShift := math.Mod(t*1.5, 1)
	for y := 0; y < s.h; y++ {
		// Parallax grid. Lines are projected from evenly spaced points
		// in depth. The prompt is composited over the moving grid later.
		d := float64(y - horizon)
		bar := 0.0
		if d > 0 {
			z := 34/d + tShift
			bar = clamp(1 - math.Abs(z-math.Round(z))*d*d/34)
		}
		for x := 0; x < s.w; x++ {
			dx := float64(x - cx)
			c := night
			if d < 0 {
				glow := math.Exp(d/7) * (.2 + .8*smooth((math.Abs(dx)-24)/15))
				c = mix(night, dusk, glow)
			} else {
				c = mix(floor, night, clamp(d/14))
				pitch := 2 + d*.80
				line := clamp(1 - math.Abs(dx-pitch*math.Round(dx/pitch)))
				c = mix(c, violet, .65*line)
				c = mix(c, pink, .56*bar*smooth(d/8))
				if d == 0 {
					c = mix(pink, ice, .23+.4*pulse)
				}
			}
			s.dot(x, y, mix(night, c, rise))
		}
	}
	if rise == 0 {
		return
	}
	var cityPCG rand.PCG
	cityPCG.Seed(12, 72)
	rng := rand.New(&cityPCG)
	for layer := 0; layer < 2; layer++ {
		for x := -1; x < s.w; {
			w := 3 + rng.IntN(5)
			edge := clamp((math.Abs(float64(x+w/2-cx)) - 34) / 22)
			height := int((float64(2+rng.IntN(4)) + edge*float64(8+rng.IntN(14))) * rise)
			if layer == 1 {
				height = height * 2 / 3
			}
			top := horizon - height
			wall := mix(night, cell.Hex("#452260"), rise)
			if layer == 1 {
				wall = night
			}
			rim := mix(wall, violet, .47*rise)
			if abs(x+w/2-cx) < 36 {
				x += w + 1
				continue
			}
			if rng.IntN(3) == 0 {
				s.line(x+1, top-4, x+1, top, rim)
				s.dot(x+1, top-4, mix(wall, pink, rise*(.7+.3*math.Sin(5*t+float64(x)))))
			}
			var winPCG rand.PCG
			winPCG.Seed(uint64(x+1), uint64(layer))
			windows := rand.New(&winPCG)
			for y := top; y < horizon; y++ {
				s.line(x, y, x+w-1, y, wall)
				s.dot(x, y, rim)
				if y == top {
					s.line(x, y, x+w-1, y, rim)
					continue
				}
				for j := 1; j < w; j += 2 {
					if (y-top)%2 == 0 && windows.IntN(3) == 0 {
						light := pink
						if j%3 == 0 {
							light = cyan
						}
						s.dot(x+j, y, mix(wall, light, .54*rise))
					}
				}
			}
			x += w + 1
		}
	}
}

func (s screen) stars(t, rise float64, horizon int) {
	var starPCG rand.PCG
	starPCG.Seed(9, 17)
	rng := rand.New(&starPCG)
	for n := 0; n < s.w*2; n++ {
		a := rng.Float64() * 2 * math.Pi
		z := math.Mod(rng.Float64()+min(t, 1.55)*.66+t*.042, 1)
		r := z * z * float64(s.w) * .74
		dx, dy := math.Cos(a), .72*math.Sin(a)
		x, y := s.w/2+int(r*dx), s.h/2+int(r*dy)
		if rise == 1 && (y >= horizon-17 || (abs(x-s.w/2) < 43 && y > horizon-40)) {
			continue
		}
		c := starColors[n%4]
		trail := int((1 - rise) * r * .28)
		for j := trail; j >= 0; j-- {
			b := .54 + .26*math.Sin(3*t+a*7) - .45*float64(j)/float64(trail+1)
			s.dot(x-int(dx*float64(j)), y-int(dy*float64(j)), mix(night, c, b*z))
		}
	}
}
