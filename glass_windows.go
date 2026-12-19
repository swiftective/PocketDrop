package main

import (
	"math"
	"syscall"
	"unsafe"
)

// The artwork is a single cached surface at the window's actual DPI.
// All coordinates for the light sources and glass contours are in DIPs.
var (
	backdrop        []uint32
	acrylic         bool
	dwm             = syscall.NewLazyDLL("dwmapi.dll")
	setAttribute    = dwm.NewProc("DwmSetWindowAttribute")
	extendFrame     = dwm.NewProc("DwmExtendFrameIntoClientArea")
	makeDIB         = gdi.NewProc("CreateDIBSection")
	newMemoryDC     = gdi.NewProc("CreateCompatibleDC")
	freeMemoryDC    = gdi.NewProc("DeleteDC")
	blit            = gdi.NewProc("BitBlt")
	flush           = gdi.NewProc("GdiFlush")
	transparentText = gdi.NewProc("SetBkMode")
)

func allowAcrylic() bool {
	// Query the preference only. Never change desktop appearance settings.
	var k syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, wide("Software\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize"), 0, syscall.KEY_QUERY_VALUE, &k) != nil {
		return false
	}
	defer syscall.RegCloseKey(k)
	var data [4]byte
	n := uint32(len(data))
	var typ uint32
	return syscall.RegQueryValueEx(k, wide("EnableTransparency"), nil, &typ, &data[0], &n) == nil && typ == syscall.REG_DWORD && n == 4 && data[0] != 0
}
func prepareBackdrop() {
	if setAttribute.Find() != nil {
		return
	}
	set := func(id uintptr, val uint32) bool {
		r, _, _ := setAttribute.Call(u.hwnd, id, uintptr(unsafe.Pointer(&val)), 4)
		return r == 0
	}
	set(20, 1) // dark title bar
	set(33, 2) // round the window corners when supported
	set(36, uint32(rgb(0xe2efff)))
	acrylic = false
	if extendFrame.Find() == nil {
		// DWMWA_SYSTEMBACKDROP_TYPE, DWMSBT_TRANSIENTWINDOW (Desktop Acrylic).
		var margins [4]int32
		if allowAcrylic() && set(38, 3) {
			margins = [4]int32{-1, -1, -1, -1}
			result, _, _ := extendFrame.Call(u.hwnd, uintptr(unsafe.Pointer(&margins)))
			acrylic = result == 0
		}
		if !acrylic {
			set(38, 1)
			margins = [4]int32{}
			extendFrame.Call(u.hwnd, uintptr(unsafe.Pointer(&margins)))
		}
	}
	set(35, uint32(rgb(bg)))
}

type tint struct{ r, g, b float64 }

func shade(n uint32) tint {
	return tint{float64(n >> 16 & 255), float64(n >> 8 & 255), float64(n & 255)}
}
func clamp(t float64) float64 { return min(1, max(0, t)) }
func (a tint) mix(b tint, t float64) tint {
	t = clamp(t)
	return tint{a.r + (b.r-a.r)*t, a.g + (b.g-a.g)*t, a.b + (b.b-a.b)*t}
}
func (a tint) pixels(opacity float64) uint32 {
	return (uint32(opacity+.5) << 24) | (uint32(a.r+.5) << 16) | (uint32(a.g+.5) << 8) | uint32(a.b+.5)
}
func dist(x, y float64, r rect, rad float64) float64 {
	scale := 96 / float64(u.dpi)
	w, h := float64(r.R-r.L)*scale*.5, float64(r.B-r.T)*scale*.5
	dx := math.Abs(x-float64(r.L)*scale-w) - w + rad
	dy := math.Abs(y-float64(r.T)*scale-h) - h + rad
	a, b := max(dx, 0), max(dy, 0)
	return rad - math.Sqrt(a*a+b*b) - min(0, max(dx, dy))
}
func halo(x, y float64) float64 {
	a := max(0, 1-x*x-y*y)
	return a * a
}
func sky(x, y float64) tint {
	// Broad light sources and a pair of soft folded ribbons. The top fades
	// into the native title bar, the middle stays dark for readable text.
	c := shade(bg).mix(shade(0x020306), y/height)
	c = c.mix(shade(0x0e2a52), halo((x-6)/310, (y-192)/230)*.9)
	c = c.mix(shade(0x433a8b), halo((x-451)/352, (y-172)/218)*.85)
	c = c.mix(shade(0x15487e), halo((x-500)/268, (y-300)/231)*.78)
	c = c.mix(shade(0x005361), halo((x-20)/263, (y-367)/211)*.87)
	c = c.mix(shade(0x43346f), halo((x-378)/315, (y-603)/283)*.81)
	a := (x - 232) / 287
	bend := y - 316 + 100*a - 57*a*a
	c = c.mix(shade(0x6adfee), .23*halo((x-55)/226, (bend-16)/57))
	c = c.mix(shade(0x8984f1), .32*halo((x-467)/230, (bend+6)/70))
	c = c.mix(shade(0xda8dc3), .34*halo((x-535)/207, (y-136+.32*(x-535))/118))
	// Darken the field around the central strip for legible small type.
	return c.mix(shade(0x010204), .742+.055*halo((x-80)/200, (y-390)/71))
}

// Paint a static, frosted panel. The inner and outer highlights follow
// the rounded contour and soften at the sides.
func frost(x, y float64, r rect, rad float64, base tint, d float64) (tint, float64) {
	if d < -18 {
		return base, 193
	}
	if d < 0 {
		sh := clamp(1 + dist(x, y-5, r, rad)/17)
		base = base.mix(shade(0x030720), .30*sh*sh)
	}
	if d < -1 {
		return base, 193
	}
	t := clamp((y*float64(u.dpi)/96 - float64(r.T)) / float64(r.B-r.T))
	blur := sky(x*.88+32, y*.84+47)
	glass := base.mix(blur, .68).mix(shade(0x04060a), .32)
	glass = glass.mix(shade(0xc8d5ec), .078-.045*t)
	glass = glass.mix(shade(0xd2f9ff), .026*clamp(1-d/6))
	sx := clamp((x*float64(u.dpi)/96 - float64(r.L)) / float64(r.R-r.L))
	rim := .084 + .20*math.Pow(1-t, 5) + .085*t*t
	shine := halo(sx/.32, t/.53) + halo((1-sx)/.36, (1-t)/.5)
	rim += .22 * shine
	glass = glass.mix(shade(0xc6eeff), .03*shine*clamp(1-d/4))
	glass = glass.mix(shade(0xf0faff), rim*clamp(1.25-d))
	f := clamp(.5 + d*float64(u.dpi)/96)
	return base.mix(glass, f), 193 + f*(19+34*clamp(1-d))
}
func scene() {
	if backdrop != nil {
		return
	}
	w, h := int(px(width)), int(px(height))
	backdrop = make([]uint32, w*h)
	top, lower := box(22, 82, 480, 204), box(22, 398, 480, 122)
	scale := 96 / float64(u.dpi)
	for j := 0; j < h; j++ {
		y := (float64(j) + .5) * scale
		for i := 0; i < w; i++ {
			x := (float64(i) + .5) * scale
			r := top
			if y > 350 {
				r = lower
			}
			c, a := frost(x, y, r, 24, sky(x, y), dist(x, y, r, 24))
			backdrop[j*w+i] = c.pixels(a)
		}
	}
}

// A top-down BGRA buffer keeps alpha for the backdrop, while controls,
// glyphs and text painted by GDI are opaque. No timer drives redraws.
type plate struct {
	dc, bmp, old uintptr
	data         []uint32
	w, h         int
}

func newPlate(dst uintptr, x, y, w, h int) plate {
	dc, _, _ := newMemoryDC.Call(dst)
	info := [10]uint32{40, uint32(w), uint32(-h), 32<<16 | 1}
	var bits unsafe.Pointer
	bm, _, _ := makeDIB.Call(dc, uintptr(unsafe.Pointer(&info[0])), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bm == 0 || bits == nil {
		freeMemoryDC.Call(dc)
		return plate{}
	}
	old, _, _ := selectObject.Call(dc, bm)
	transparentText.Call(dc, 1)
	p := plate{dc, bm, old, unsafe.Slice((*uint32)(bits), w*h), w, h}
	scene()
	stride := int(px(width))
	for j := 0; j < h; j++ {
		from := (j+y)*stride + x
		if from >= 0 && from+w <= len(backdrop) {
			copy(p.data[j*w:(j+1)*w], backdrop[from:from+w])
		}
	}
	return p
}
func (p plate) present(dest uintptr) {
	if acrylic {
		flush.Call()
		for i, c := range p.data {
			a := c >> 24
			if a == 0 {
				p.data[i] = c | 0xff000000
				continue
			}
			if a == 255 {
				continue
			}
			// DWM expects premultiplied colour. A small tint remains visible
			// even when Windows temporarily substitutes a solid backdrop.
			rb := (((c & 0x00ff00ff) * (a + 1)) >> 8) & 0xff00ff
			green := (((c & 0xff00) * (a + 1)) >> 8) & 0xff00
			p.data[i] = (a << 24) | rb | green
		}
	}
	blit.Call(dest, 0, 0, uintptr(p.w), uintptr(p.h), p.dc, 0, 0, 0x00cc0020)
	selectObject.Call(p.dc, p.old)
	deleteObject.Call(p.bmp)
	freeMemoryDC.Call(p.dc)
}

type finishKind int

const (
	soft finishKind = iota
	primary
	disabled
	input
	saving
)

// Coordinates here are local pixels. Use the background sampled at the
// button's exact position, including its corners, to avoid opaque boxes.
func (p plate) lens(r rect, kind finishKind, down, hot, focus bool) {
	scale := 96 / float64(u.dpi)
	w, h := int(r.R-r.L), int(r.B-r.T)
	rad := float64(h) * .5 * scale
	if kind == input || kind == saving {
		rad = 15
	}
	for j := 0; j < h; j++ {
		t := (float64(j) + .5) / float64(h)
		y := int(r.T) + j
		for i := 0; i < w; i++ {
			x := int(r.L) + i
			d := dist((float64(x)+.5)*scale, (float64(y)+.5)*scale, r, rad)
			if d < -1 {
				continue
			}
			offset := y*p.w + x
			old := p.data[offset]
			base := shade(old)
			c := base.mix(shade(0xd9edff), .128-.09*t)
			alpha := 215.0
			rim := .12 + .30*math.Pow(1-t, 4) + .07*t*t
			switch kind {
			case primary:
				c = shade(0x7bf4e3).mix(shade(0x27c9cd), t)
				c = c.mix(shade(0x92d9ff), .44*float64(i)/float64(w))
				alpha = 244
			case disabled:
				c = base.mix(shade(0x0b0e12), .52).mix(shade(0xf2f8ff), .060-.036*t)
				rim *= .58
			case input:
				c = shade(field)
				rim = .18 + .15*t
				alpha = 255
			case saving:
				c = base.mix(shade(0x19d2c4), .094-.045*t)
				rim = .22
			}
			if down {
				c = c.mix(shade(0x00152d), .2)
			} else if hot {
				c = c.mix(shade(0xe0ffff), .15)
			}
			c = c.mix(shade(0xfaffff), .055*clamp(1-d/3)*(1-t))
			c = c.mix(shade(0xf5ffff), rim*clamp(1.22-d))
			if focus {
				c = c.mix(shade(mint), clamp(2-d))
			}
			coverage := clamp(.5 + d/scale)
			a := float64(old >> 24)
			p.data[offset] = base.mix(c, coverage).pixels(a + (alpha-a)*coverage)
		}
	}
}

// Keep the native edit and its caret opaque over an extended glass frame.
func protectEdit() {
	if u.edit == 0 {
		return
	}
	const exLayered = 0x80000
	idx := ^uintptr(19) // GWL_EXSTYLE
	style, _, _ := user.NewProc("GetWindowLongPtrW").Call(u.edit, idx)
	if acrylic {
		user.NewProc("SetWindowLongPtrW").Call(u.edit, idx, style|exLayered)
		user.NewProc("SetLayeredWindowAttributes").Call(u.edit, 0, 255, 2)
	} else if style&exLayered != 0 {
		user.NewProc("SetWindowLongPtrW").Call(u.edit, idx, style&^exLayered)
	}
}
