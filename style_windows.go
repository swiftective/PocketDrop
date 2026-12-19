package main

import (
	"strings"
	"unsafe"
)

const (
	bg      = 0x020306
	panel   = 0x152237
	surface = 0x111d2e
	field   = 0x080b12
	edge    = 0x263950
	ink     = 0xf2f7ff
	muted   = 0xbcc7d7
	mint    = 0x8cffe9
	blue    = 0xace4ff
	danger  = 0xffb6b6
)

const (
	bodyFont = iota
	buttonFont
	smallFont
	brandFont
	badgeFont
	headingFont
	sectionFont
	codeFont
	symbolFont
	miniSymbol
	largeSymbol
)

// All fonts, controls and window chrome come from Windows.
func prepareTheme() {
	prepareBackdrop()
	for i, z := range []int{14, 15, 13, 24, 12, 25, 16, 28, 17, 14, 23} {
		name := "Segoe UI"
		weight := uintptr(400)
		switch i {
		case buttonFont, sectionFont, badgeFont:
			weight = 600
		case brandFont, headingFont:
			weight = 600
			name = "Segoe UI Variable Display"
		case codeFont:
			name = "Consolas"
			weight = 700
		case symbolFont, miniSymbol, largeSymbol:
			name = "Segoe MDL2 Assets"
		}
		u.fonts[i], _, _ = gdi.NewProc("CreateFontW").Call(-px(z), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide(name))))
	}
}

func editColors(dc uintptr) uintptr {
	setColor.Call(dc, rgb(ink))
	gdi.NewProc("SetBkColor").Call(dc, rgb(field))
	gdi.NewProc("SetDCBrushColor").Call(dc, rgb(field))
	b, _, _ := gdi.NewProc("GetStockObject").Call(18)
	return b
}
func captionWidth(dc uintptr, s string, font int) int32 {
	selectObject.Call(dc, u.fonts[font])
	var r rect
	drawText.Call(dc, uintptr(unsafe.Pointer(wide(s))), 0xffffffff, uintptr(unsafe.Pointer(&r)), 0x400|0x800|0x20)
	return r.R - r.L
}

func drawButton(d *drawItem) {
	id := int(d.id)
	b := buttons[id]
	if b == nil {
		return
	}
	canvas := newPlate(d.dc, int(px(b.x)), int(px(b.y)), int(d.area.R), int(d.area.B))
	if canvas.dc == 0 {
		return
	}
	dest := d.dc
	d.dc = canvas.dc
	defer canvas.present(dest)
	t := ink
	icon := ""
	switch id {
	case refreshID:
		icon = "\ue72c"
	case sendID:
		icon = "\ue898"
	case inboxID:
		icon = "\ue7b8"
	case connectID:
		icon = "\ue72a"
	case acceptID:
		icon = "\ue73e"
	case declineID:
		icon = "\ue711"
	}
	kind := soft
	if b.primary {
		kind = primary
		t = 0x062e3b
	}
	if d.state&4 != 0 {
		kind = disabled
		t = 0x83919f
	}
	canvas.lens(d.area, kind, d.state&1 != 0, u.hot == b.hwnd && d.state&5 == 0, d.state&16 != 0)
	r := d.area
	font := buttonFont
	if id == refreshID || id == forgetID {
		font = bodyFont
	}
	if icon != "" {
		iconWidth := int32(px(18))
		left := (r.R - captionWidth(d.dc, b.label, font) - iconWidth - int32(px(9))) / 2
		glyph := rect{left, 1, left + iconWidth, r.B}
		which := symbolFont
		if id == refreshID || id == acceptID || id == declineID {
			which = miniSymbol
		}
		labelAt(d.dc, icon, glyph, which, t, 1)
		r.L = glyph.R + int32(px(9))
		labelAt(d.dc, b.label, r, font, t, 0)
	} else {
		labelAt(d.dc, b.label, r, font, t, 1)
	}
	if d.state&16 != 0 && d.state&0x200 == 0 {
		focus := d.area
		focus.L += 5
		focus.R -= 5
		focus.T += 5
		focus.B -= 5
		user.NewProc("DrawFocusRect").Call(d.dc, uintptr(unsafe.Pointer(&focus)))
	}
}

func drawWindow(canvas plate) {
	dc := canvas.dc
	text := func(s string, x, y, w, h, f, c int) { labelAt(dc, s, box(x, y, w, h), f, c, 0) }
	v := u.view
	// Leave the background intact for the translucent body of each pane.
	if v.pending == nil {
		if v.active != nil {
			canvas.lens(box(44, 226, 436, 40), saving, false, false, false)
		} else {
			focused, _, _ := theFocus.Call()
			canvas.lens(box(44, 226, 298, 40), input, false, false, focused == u.edit)
		}
	}
	user.NewProc("DrawIconEx").Call(dc, px(22), px(19), u.icon, px(44), px(44), 0, 0, 3)
	text("PocketDrop", 79, 13, 276, 34, brandFont, ink)
	info := u.app.me.name
	if v.ip != "" {
		info += "   ·   " + v.ip
	}
	infoWidth := 290
	if v.paired.ID != "" && v.active == nil {
		infoWidth = 166
	}
	text(info, 80, 44, infoWidth, 20, smallFont, muted)
	user.NewProc("DrawIconEx").Call(dc, px(346), px(84), u.art, px(144), px(144), 0, 0, 3)
	color := muted
	status := "Not paired"
	switch {
	case v.pending != nil:
		color = mint
		status = "Pairing request"
	case v.active != nil:
		color = mint
		status = "Connected"
	case v.paired.ID != "":
		color = 0xffdb9f
		status = "Offline"
	case v.found:
		color = blue
		status = "Device found"
	}
	round(dc, box(44, 108, 8, 8), 4, color, color)
	text(status, 60, 101, 274, 22, badgeFont, color)
	switch {
	case v.pending != nil:
		text("Pair with “"+v.pending.peer.name+"”?", 43, 124, 301, 33, headingFont, ink)
		text(v.pending.code, 43, 156, 288, 36, codeFont, mint)
		text("Check this code on your phone.", 44, 193, 300, 22, bodyFont, muted)
	case v.active != nil:
		text(v.paired.Name, 43, 128, 304, 35, headingFont, ink)
		text("Drop files here to send them.", 44, 168, 302, 21, bodyFont, ink)
		text("To receive, send from KDE Connect.", 44, 189, 305, 21, bodyFont, muted)
		text("\ue896", 58, 227, 23, 39, symbolFont, mint)
		text("Saving to Downloads  /  PocketDrop", 88, 226, 380, 40, bodyFont, 0xb5fff4)
	default:
		title := "Pair your phone"
		line1 := "In KDE Connect, select “" + u.app.me.name + "”"
		line2 := "and request pairing."
		if v.paired.ID != "" {
			title = v.paired.Name
			line1 = "Open KDE Connect on the same Wi-Fi,"
			line2 = "then click Refresh to reconnect."
		}
		text(title, 43, 127, 307, 36, headingFont, ink)
		text(line1, 44, 168, 307, 21, bodyFont, muted)
		text(line2, 44, 189, 307, 21, bodyFont, muted)
		text("\ue1c9", 57, 227, 23, 38, symbolFont, muted)
		text("Phone IP (optional)", 82, 226, 121, 40, smallFont, muted)
		fill(dc, box(205, 237, 1, 18), 0x2c3440)
	}
	text("Activity", 22, 358, 160, 32, sectionFont, ink)
	hint := "Keep the app open to receive files"
	if v.active != nil {
		hint = "This session"
	}
	labelAt(dc, hint, box(186, 358, 316, 32), smallFont, muted, 2)
	if v.events[0].Title == "" {
		labelAt(dc, "\ue895", box(205, 412, 114, 35), largeSymbol, blue, 1)
		labelAt(dc, "No transfers yet", box(36, 450, 452, 24), buttonFont, ink, 1)
		labelAt(dc, "Connect both devices to the same Wi-Fi.", box(36, 475, 452, 22), smallFont, muted, 1)
		return
	}
	for j, e := range v.events {
		if e.Title == "" {
			break
		}
		y := 399 + j*40
		if j > 0 {
			fill(dc, box(40, y, 444, 1), 0x252c36)
		}
		glyph, col := "\ue73e", mint
		switch {
		case e.Failure:
			glyph, col = "\ue7ba", danger
		case strings.HasPrefix(e.Title, "Sent ") || strings.HasPrefix(e.Title, "Sending "):
			glyph, col = "\ue74a", blue
		case strings.HasPrefix(e.Title, "Received ") || strings.HasPrefix(e.Title, "Receiving "):
			glyph = "\ue74b"
		case e.Title == "Phone disconnected" || e.Title == "Phone unpaired":
			glyph, col = "\ue711", muted
		case strings.HasPrefix(e.Title, "Found "):
			glyph, col = "\ue1c9", blue
		}
		labelAt(dc, glyph, box(37, y+1, 22, 39), miniSymbol, col, 1)
		r := box(70, y, 413, 40)
		if e.Detail != "" {
			n := min(int32(px(249)), captionWidth(dc, e.Detail, smallFont)+int32(px(2)))
			labelAt(dc, e.Detail, rect{r.R - n, r.T, r.R, r.B}, smallFont, muted, 2)
			r.R -= n + int32(px(11))
		}
		textColor := ink
		if e.Failure {
			textColor = danger
		}
		labelAt(dc, e.Title, r, bodyFont, textColor, 0)
		if pct := v.bars[j]; pct > 0 {
			fill(dc, box(70, y+36, 413, 2), edge)
			fill(dc, box(70, y+36, 413*pct/100, 2), col)
		}
	}
}

// Native leave events avoid timers and repaint only the button that changed.
func hover(m *message) {
	if m.id == 0x2a3 && u.hot != m.window {
		return
	}
	if m.id == 0x200 && u.hot == m.window {
		return
	}
	var next uintptr
	if m.id == 0x200 {
		for _, b := range buttons {
			if b.hwnd == m.window {
				next = m.window
				break
			}
		}
	}
	if next == u.hot {
		return
	}
	if u.hot != 0 {
		invalidate.Call(u.hot, 0, 0)
	}
	u.hot = next
	if next != 0 {
		track := struct {
			size, flags uint32
			h           uintptr
			delay       uint32
		}{flags: 2, h: next}
		track.size = uint32(unsafe.Sizeof(track))
		user.NewProc("TrackMouseEvent").Call(uintptr(unsafe.Pointer(&track)))
		invalidate.Call(next, 0, 0)
	}
}
