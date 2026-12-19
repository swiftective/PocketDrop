//go:build ignore

// Draw PocketDrop's icon at build time. No graphics library is needed at runtime.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

type rgb struct{ r, g, b float64 }

func hex(c int) rgb { return rgb{float64(c >> 16), float64((c >> 8) & 255), float64(c & 255)} }
func (a rgb) mix(b rgb, t float64) rgb {
	t = min(1, max(0, t))
	return rgb{a.r + (b.r-a.r)*t, a.g + (b.g-a.g)*t, a.b + (b.b-a.b)*t}
}

type point struct{ x, y float64 }
type line struct{ a, b, c float64 }

func edge(p, q point) line {
	dx, dy := q.x-p.x, q.y-p.y
	d := math.Hypot(dx, dy)
	return line{-dy / d, dx / d, (dy*p.x - dx*p.y) / d}
}
func (l line) at(x, y float64) float64 { return l.a*x + l.b*y + l.c }

// Round the intersection between two inward-facing half planes.
func join(a, b, r float64) float64 {
	h := max(r-math.Abs(a-b), 0)
	return min(a, b) - h*h/(4*r)
}

var (
	nose   = point{80, 12}
	left   = point{11, 37}
	base   = point{62, 66}
	tail   = point{38.5, 63}
	bend   = point{34.5, 46}
	crease = point{43, 49.5}
	tip    = point{67, 23}
	top    = edge(left, nose)
	outer  = edge(nose, base)
	bottom = edge(base, crease)
	inner  = edge(bend, left)
	flap   = edge(tail, bend)
	end    = edge(point{50, 54}, tail)
	fold1  = edge(bend, tip)
	fold2  = edge(tip, crease)
	fold3  = edge(crease, tail)
)

func plane(x, y float64) float64 {
	d := join(join(top.at(x, y), outer.at(x, y), 7), max(inner.at(x, y), bottom.at(x, y)), 6)
	return max(d, min(join(flap.at(x, y), end.at(x, y), 4), y-39))
}
func paint(x, y float64, small bool) (rgb, bool) {
	// Softened square, with a one-unit transparent inset.
	edge := 24 - math.Hypot(max(math.Abs(x-50)-25, 0), max(math.Abs(y-50)-25, 0))
	if edge < 0 {
		return rgb{}, false
	}
	c := hex(0x1031ab).mix(hex(0x02c6bb), 1.13-.0052*x-.0115*y)
	c = c.mix(hex(0x061d75), .52*y/100+.18*x/100)
	// Two overlapping lips of the pocket.
	l := y - (42 + .79*x - .0036*x*x)
	r := y - (85 - .0008*x - .00445*x*x)
	if l >= 0 {
		c = hex(0x4adfff).mix(hex(0x1871fc), .018*(y-42)+.004*x)
		c = c.mix(hex(0x2136bc), .011*x+.003*(y-54))
		c = c.mix(hex(0xb1faff), .50-l*.52)
	}
	if r >= 0 {
		c = hex(0x0463a3).mix(hex(0x0ceccc), .010*x+.004*(100-y))
		c = c.mix(hex(0x00509a), .014*r)
		c = c.mix(hex(0xacffed), .61-r*.53)
	} else if r > -13 {
		c = c.mix(hex(0x002374), .33*(13+r)*(13+r)/169)
	}
	c = c.mix(hex(0xeaffff), (.23-edge*.31)*(1-y/90))
	// The paper plane has two broad faces and a recessed blue fold.
	if small {
		x = 48 + (x-48)*.948
		y = 39 + (y-39)*.94
	}
	d := plane(x, y)
	if d >= 0 {
		cut := fold2.at(x, y)
		inside := fold1.at(x, y)
		switch {
		case inside >= 0 && ((y <= crease.y && cut >= 0) || (y > crease.y && fold3.at(x, y) >= 0)):
			c = hex(0x5d9de7).mix(hex(0xbceaff), (y-32)/30)
		case y > crease.y && fold3.at(x, y) < 0 && bottom.at(x, y) < 0:
			c = hex(0x4682cc)
		case cut < 0 && x > 39 && y > 22:
			c = hex(0xffffff).mix(hex(0xa7e8ff), .019*(y-19)-.018*(x-54))
		default:
			c = hex(0xffffff).mix(hex(0xe2faff), .013*(y-24))
		}
	} else {
		shadow := max(0, min(1, (plane(x, y-3)+9)/10))
		c = c.mix(hex(0x00216c), .44*shadow*shadow)
	}
	return c, true
}

// Offline artwork for the device panel. It shares the plane with the icon.
func pill(x, y, w, h, r float64) float64 {
	a, b := math.Abs(x)-w+r, math.Abs(y)-h+r
	return r - math.Hypot(max(a, 0), max(b, 0)) - min(max(a, b), 0)
}
func linkArt(x, y float64, _ bool) (rgb, bool) {
	dx, dy := x-50, y-50
	radius := math.Hypot(dx, dy)
	if radius > 46 {
		return rgb{}, false
	}
	c := hex(0x294973)
	// Two softly illuminated orbital paths.
	c = c.mix(hex(0x025bbf), .68*math.Pow(max(0, 1-radius/49.9), 1.55))
	c = c.mix(hex(0x02c9bd), .23*math.Pow(max(0, 1-math.Hypot(dx-6, dy+6)/41), 1.55))
	back := c
	if math.Abs(radius-40) < .32 || math.Abs(radius-32) < .33 {
		c = c.mix(hex(0xc2eeff), .20)
	}
	for _, s := range []struct {
		x, y, r float64
		clr     int
	}{{21, 28, 4.5, 0x4bf6e5}, {82, 34, 3.35, 0xcaffff}, {75, 78, 4.4, 0x588bff}, {17, 75, 2.1, 0x73a7ff}} {
		a, b := math.Abs(x-s.x), math.Abs(y-s.y)
		if math.Sqrt(a)+math.Sqrt(.84*b) < math.Sqrt(s.r) {
			c = hex(s.clr)
		}
	}
	if math.Hypot(x-13, y-45) < 1.6 || math.Hypot(x-84, y-70) < 1.5 {
		c = hex(0x3396fe)
	}
	// Phone body, screen, speaker and home indicator.
	dx = x - 52
	dy = y - 50
	u, v := dx*.981627+dy*.190809, dy*.981627-dx*.190809
	d := pill(u, v, 19.5, 33, 6.1)
	if pill(u+1.2, v-1, 19.5, 33, 6.1) > 0 {
		c = hex(0x0a749b).mix(hex(0x053b7b), .012*(v+30))
	}
	if d > 0 {
		c = hex(0xaffeef).mix(hex(0x147ffe), .014*(v+30)-.006*u)
		if d > 1.35 {
			c = hex(0x071b3d)
		}
		if d > 2.8 {
			c = hex(0x187bb3).mix(hex(0x152567), .014*(v+27)-.01*u)
			if v < -5-u*1.5 {
				c = c.mix(hex(0x40e8f6), .14)
			}
			if pill(u, v+28, 5.6, 1.5, 1.45) > 0 {
				c = hex(0x071b3d)
			}
			if pill(u, v-27, 5.7, .58, .57) > 0 {
				c = hex(0x86d7fa)
			}
			if ink, ok := paint(u*4.6+50, (v+1)*4.6+50, false); ok {
				c = ink
			}
		}
	}
	// Floating sheet with a folded corner.
	dx = x - 28
	dy = y - 62
	u, v = dx*.956305-dy*.292372, dy*.956305+dx*.292372
	if pill(u-1.3, v-3, 11, 13.4, 2.7) > 0 {
		c = c.mix(hex(0x050c3c), .32)
	}
	if pill(u, v, 11, 13.4, 2.7) > 0 && u-v < 17.7 {
		c = hex(0xffffff).mix(hex(0x94d1fc), (v+10)/25+.011*u)
		if u > 4.3 && v < -6.7 {
			c = hex(0x62acfe)
		}
		if pill(u+2, v+2, 4.15, .91, .89) > 0 || pill(u, v-2, 6.15, .91, .89) > 0 || pill(u+1.1, v-6, 5.05, .91, .89) > 0 {
			c = hex(0x3784d8)
		}
	}
	// Mint circular badge and paired directions.
	dx = x - 73
	dy = y - 53
	if math.Hypot(dx+.8, dy-1.8) < 10.5 {
		c = c.mix(hex(0x06174a), .6)
	}
	if math.Hypot(dx, dy) < 10 {
		c = hex(0x97ffe4).mix(hex(0x00bfbd), .038*(dy+9)+.012*dx)
		if dy > 0 {
			dx, dy = -dx, -dy
		}
		if pill(dx, dy+2.3, 5.6, .85, .8) > 0 || pill((dx-3.1+dy+3.9)*.707, (dx-3.1-dy-3.9)*.707, 2.95, .84, .81) > 0 {
			c = hex(0x034666)
		}
	}
	return c, c != back
}

func drawIcon(n int, paint func(float64, float64, bool) (rgb, bool)) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	samples := max(4, 420/n)
	for j := 0; j < n; j++ {
		for i := 0; i < n; i++ {
			var s rgb
			count := 0
			for v := 0; v < samples; v++ {
				for u := 0; u < samples; u++ {
					x := (float64(i*samples+u) + .5) * 100 / float64(n*samples)
					y := (float64(j*samples+v) + .5) * 100 / float64(n*samples)
					if c, ok := paint(x, y, n <= 24); ok {
						count++
						s.r += c.r
						s.g += c.g
						s.b += c.b
					}
				}
			}
			if count > 0 {
				avg := func(f float64) uint8 { return uint8(f/float64(count) + .5) }
				img.SetNRGBA(i, j, color.NRGBA{avg(s.r), avg(s.g), avg(s.b), uint8(math.Round(255 * float64(count) / float64(samples*samples)))})
			}
		}
	}
	return img
}
func check(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	writeIcon("app.ico", []int{16, 20, 24, 32, 40, 44, 48, 55, 64, 66, 88, 96, 128, 256}, paint)
	writeIcon("link.ico", []int{144, 180, 216, 256}, linkArt)
}
func writeIcon(path string, sizes []int, painter func(float64, float64, bool) (rgb, bool)) {
	var index, images bytes.Buffer
	put := func(v any) { check(binary.Write(&index, binary.LittleEndian, v)) }

	put([]uint16{0, 1, uint16(len(sizes))})
	for _, n := range sizes {
		start := images.Len()
		check(png.Encode(&images, drawIcon(n, painter)))
		put([]byte{byte(n), byte(n), 0, 0})
		put([]uint16{1, 32})
		put([]uint32{uint32(images.Len() - start), uint32(6 + len(sizes)*16 + start)})
		if path == "app.ico" && n == 256 && len(os.Args) > 1 {
			check(os.WriteFile(os.Args[1], images.Bytes()[start:], 0644))
		}
	}
	check(os.WriteFile(path, append(index.Bytes(), images.Bytes()...), 0644))
}
