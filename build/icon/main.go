// Command icon draws the icon of the app: a text and its translation, as two speech
// bubbles in the purple of the app. Run it in the root of the repository after a change:
//
//	go run ./build/icon
package main

import (
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
)

const (
	size    = 1024
	samples = 4 // In each direction, for smooth edges.
	file    = "build/appicon.png"
)

type point struct{ x, y float64 }

type shape struct {
	in    func(p point) bool
	paint func(p point) color.NRGBA
}

// box is a rectangle with round corners.
func box(x, y, w, h, radius float64) func(point) bool {
	return func(p point) bool {
		dx := math.Max(math.Abs(p.x-x-w/2)-w/2+radius, 0)
		dy := math.Max(math.Abs(p.y-y-h/2)-h/2+radius, 0)
		return math.Hypot(dx, dy) <= radius && math.Abs(p.x-x-w/2) <= w/2 && math.Abs(p.y-y-h/2) <= h/2
	}
}

func triangle(a, b, c point) func(point) bool {
	side := func(p, q, r point) bool { return (q.x-p.x)*(r.y-p.y)-(q.y-p.y)*(r.x-p.x) >= 0 }
	return func(p point) bool {
		first := side(a, b, p)
		return first == side(b, c, p) && first == side(c, a, p)
	}
}

func union(parts ...func(point) bool) func(point) bool {
	return func(p point) bool {
		for _, in := range parts {
			if in(p) {
				return true
			}
		}
		return false
	}
}

func plain(c color.NRGBA) func(point) color.NRGBA { return func(point) color.NRGBA { return c } }

func fade(top, bottom color.NRGBA) func(point) color.NRGBA {
	return func(p point) color.NRGBA {
		t := p.y / size
		mix := func(a, b uint8) uint8 { return uint8(math.Round(float64(a)*(1-t) + float64(b)*t)) }
		return color.NRGBA{mix(top.R, bottom.R), mix(top.G, bottom.G), mix(top.B, bottom.B), 255}
	}
}

func main() {
	white, light := color.NRGBA{255, 255, 255, 255}, color.NRGBA{183, 173, 240, 255}
	purple := color.NRGBA{91, 72, 208, 255}
	// The later shapes cover the earlier ones.
	shapes := []shape{
		{box(64, 64, 896, 896, 200), fade(color.NRGBA{112, 92, 226, 255}, color.NRGBA{74, 55, 184, 255})},
		{union(box(400, 440, 430, 320, 76), triangle(point{640, 720}, point{770, 720}, point{770, 868})), plain(light)},
		{box(158, 158, 542, 438, 116), fade(color.NRGBA{108, 88, 222, 255}, color.NRGBA{80, 61, 192, 255})}, // A gap between the two.
		{union(box(194, 194, 470, 366, 84), triangle(point{262, 520}, point{402, 520}, point{262, 680})), plain(white)},
		// The letter L.
		{union(box(350, 268, 60, 220, 14), box(350, 428, 170, 60, 14)), plain(purple)},
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			var r, g, b, a float64
			for i := range samples * samples {
				p := point{float64(x) + (float64(i%samples)+.5)/samples, float64(y) + (float64(i/samples)+.5)/samples}
				for n := len(shapes) - 1; n >= 0; n-- {
					if shapes[n].in(p) {
						c := shapes[n].paint(p)
						r, g, b, a = r+float64(c.R), g+float64(c.G), b+float64(c.B), a+1
						break
					}
				}
			}
			if a > 0 {
				img.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(a / samples / samples * 255)})
			}
		}
	}
	out, err := os.Create(file)
	if err != nil {
		log.Fatal(err)
	}
	if err := png.Encode(out, img); err != nil {
		log.Fatal(err)
	}
	if err := out.Close(); err != nil {
		log.Fatal(err)
	}
}
