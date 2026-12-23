package tui

import (
	"hash/fnv"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"

	"github.com/lucasb-eyer/go-colorful"
)

// sprite is a small mirrored creature that stands for a model. The same model
// always gets the same one.
type sprite struct {
	n      int     // cells per side, more for bigger models
	cell   []uint8 // none, skin, spot or eye
	levels int     // shades of colour, fewer for stronger quantization
	back   int     // background pattern
	hue    float64 // degrees away from the family colour
}

const (
	none uint8 = iota
	skin
	spot
	eye
)

func newSprite(label, quant string, n int) sprite {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.ToLower(label)))
	r := rand.New(rand.NewPCG(h.Sum64(), 7))
	s := sprite{n: n, cell: make([]uint8, n*n), levels: 8, back: r.IntN(4), hue: r.Float64()*90 - 45}
	for _, c := range quant { // the first digit of Q4_K_M, IQ3_XS, BF16
		if d, err := strconv.Atoi(string(c)); err == nil {
			if d > 1 {
				s.levels = d
			}
			break
		}
	}
	half := (n + 1) / 2
	set := func(x, y int, v uint8) {
		if x >= 0 && x < n && y >= 0 && y < n {
			s.cell[y*n+x], s.cell[y*n+n-1-x] = v, v
		}
	}

	// A body that gets ragged towards the edge, with ears and feet.
	mid := float64(n-1) / 2
	for y := 1; y < n-1; y++ {
		for x := range half {
			dx, dy := (mid-float64(x))/mid, (float64(y)-mid)/mid
			if r.Float64() < 1.5-1.35*(dx*dx+dy*dy) {
				set(x, y, skin)
			}
		}
	}
	ear, foot := r.IntN(half-1), 1+r.IntN(max(1, half-2))
	for y := 0; y <= n/3; y++ {
		set(ear, y, skin)
	}
	for y := n - 1; y > n*2/3; y-- {
		set(foot, y, skin)
	}
	// Spots on the lower half.
	for range 1 + r.IntN(3) {
		x, y := r.IntN(half), n/2+1+r.IntN(max(1, n/2-1))
		if s.at(x, y) == skin {
			set(x, y, spot)
		}
	}
	// A face that is always solid, so the eyes can be read.
	ex, ey := half-1-max(1, n/5), n*2/5
	for y := ey - 1; y <= ey+1; y++ {
		for x := ex - 1; x < half; x++ {
			if s.at(x, y) != spot {
				set(x, y, skin)
			}
		}
	}
	set(ex, ey, eye)
	s.trim()
	return s
}

func (s sprite) at(x, y int) uint8 {
	if x < 0 || y < 0 || x >= s.n || y >= s.n {
		return none
	}
	return s.cell[y*s.n+x]
}

// trim removes cells that are not connected to the face.
func (s sprite) trim() {
	seen := make([]bool, len(s.cell))
	var visit func(x, y int)
	visit = func(x, y int) {
		if s.at(x, y) == none || seen[y*s.n+x] {
			return
		}
		seen[y*s.n+x] = true
		visit(x+1, y)
		visit(x-1, y)
		visit(x, y+1)
		visit(x, y-1)
	}
	visit(s.n/2, s.n*2/5)
	for i := range s.cell {
		if !seen[i] {
			s.cell[i] = none
		}
	}
}

// tint turns the family colour into this model's own.
func (s sprite) tint(c rgb) rgb {
	h, ch, l := colorful.Color{R: float64(c.r) / 255, G: float64(c.g) / 255, B: float64(c.b) / 255}.Hcl()
	r, g, b := colorful.Hcl(math.Mod(h+s.hue+360, 360), ch, l).Clamped().RGB255()
	return rgb{r, g, b}
}

// colour shades one cell, lit from the top left, in as many steps as the quant
// has bits.
func (s sprite) colour(x, y int, base rgb) rgb {
	light := 0.75 - 0.45*float64(y)/float64(s.n) - 0.2*float64(x)/float64(s.n)
	if s.at(x-1, y) == none || s.at(x, y-1) == none {
		light += 0.22
	}
	if s.at(x+1, y) == none || s.at(x, y+1) == none {
		light -= 0.18
	}
	steps := float64(s.levels - 1)
	light = float64(int(min(max(light, 0), 1)*steps+0.5)) / steps
	if s.at(x, y) == spot {
		base = mix(base, rgb{255, 245, 225}, 0.55)
	}
	if light < 0.5 {
		return mix(mix(base, rgb{}, 0.6), base, light*2)
	}
	return mix(base, rgb{255, 255, 255}, (light-0.5)*0.75)
}

// backdrop is the pattern behind the creature, at art pixel x, y.
func (s sprite) backdrop(x, y, h int, base rgb) rgb {
	c := mix(mix(base, rgb{8, 8, 12}, 0.62), rgb{8, 8, 12}, 0.55*float64(y)/float64(h))
	on := false
	switch s.back {
	case 0:
		on = (x/2+y/2)%4 == 0
	case 1:
		on = y/2%3 == 0
	case 2:
		on = x/2%3 == 1 && y/2%3 == 1
	case 3:
		on = (x/4+y/4)%2 == 0
	}
	if on {
		c = mix(c, base, 0.13)
	}
	return c
}
