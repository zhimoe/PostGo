// Command genicon draws PostGo's app icon.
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
	size   = 1024
	sample = 2
)

func main() {
	w := size * sample
	img := image.NewRGBA(image.Rect(0, 0, w, w))
	radius := 220.0 * sample
	center := float64(w) / 2
	for y := 0; y < w; y++ {
		for x := 0; x < w; x++ {
			if !insideRounded(float64(x)+0.5, float64(y)+0.5, center, center, float64(w)/2, radius) {
				continue
			}
			t := (float64(x) + float64(y)) / (2 * float64(w))
			r := lerp(0x5b, 0x7c, t)
			g := lerp(0x8c, 0x5c, t)
			b := lerp(0xff, 0xd8, t)
			// Soft highlight from the top-left.
			dx := float64(x) - float64(w)*0.2
			dy := float64(y) - float64(w)*0.12
			glow := math.Max(0, 1-math.Sqrt(dx*dx+dy*dy)/(float64(w)*0.75))
			r += int(30 * glow * glow)
			g += int(24 * glow * glow)
			b += int(18 * glow * glow)
			img.SetRGBA(x, y, color.RGBA{clamp(r), clamp(g), clamp(b), 255})
		}
	}
	plane := [][2]float64{
		{780, 250}, {250, 540}, {470, 590}, {520, 790}, {640, 600},
	}
	fillPolygon(img, plane, color.RGBA{255, 255, 255, 255}, sample)
	fold := [][2]float64{{780, 250}, {470, 590}, {520, 790}}
	fillPolygon(img, fold, color.RGBA{214, 226, 255, 255}, sample)
	out := downsample(img, sample)
	for _, path := range []string{"resources/icon.png", "web/icons/postgo.png"} {
		if err := os.MkdirAll(dir(path), 0o755); err != nil {
			log.Fatal(err)
		}
		f, err := os.Create(path)
		if err != nil {
			log.Fatal(err)
		}
		if err := png.Encode(f, out); err != nil {
			log.Fatal(err)
		}
		if err := f.Close(); err != nil {
			log.Fatal(err)
		}
	}
}

func dir(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			return path[:i]
		}
	}
	return "."
}

func insideRounded(x, y, cx, cy, half, radius float64) bool {
	dx := math.Abs(x - cx)
	dy := math.Abs(y - cy)
	if dx > half || dy > half {
		return false
	}
	inner := half - radius
	if dx <= inner || dy <= inner {
		return true
	}
	return math.Hypot(dx-inner, dy-inner) <= radius
}

func fillPolygon(img *image.RGBA, points [][2]float64, c color.RGBA, scale int) {
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, p := range points {
		minY = math.Min(minY, p[1])
		maxY = math.Max(maxY, p[1])
	}
	for y := int(minY * float64(scale)); y <= int(maxY*float64(scale)); y++ {
		py := (float64(y) + 0.5) / float64(scale)
		var xs []float64
		for i := 0; i < len(points); i++ {
			a := points[i]
			b := points[(i+1)%len(points)]
			if (a[1] <= py && b[1] > py) || (b[1] <= py && a[1] > py) {
				x := a[0] + (py-a[1])/(b[1]-a[1])*(b[0]-a[0])
				xs = append(xs, x)
			}
		}
		for i := 0; i+1 < len(xs); i += 2 {
			for x := int(xs[i] * float64(scale)); x <= int(xs[i+1]*float64(scale)); x++ {
				img.SetRGBA(x, y, c)
			}
		}
	}
}

func downsample(src *image.RGBA, factor int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a int
			for dy := 0; dy < factor; dy++ {
				for dx := 0; dx < factor; dx++ {
					c := src.RGBAAt(x*factor+dx, y*factor+dy)
					alpha := int(c.A)
					r += int(c.R) * alpha
					g += int(c.G) * alpha
					b += int(c.B) * alpha
					a += alpha
				}
			}
			n := factor * factor
			out := color.RGBA{0, 0, 0, uint8(a / n)}
			if a > 0 {
				out.R = uint8(r / a)
				out.G = uint8(g / a)
				out.B = uint8(b / a)
			}
			dst.SetRGBA(x, y, out)
		}
	}
	return dst
}

func lerp(a, b int, t float64) int {
	return int(float64(a) + (float64(b)-float64(a))*t)
}

func clamp(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
