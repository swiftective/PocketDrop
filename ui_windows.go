package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	width     = 524
	height    = 540
	update    = 0x8001
	refreshID = 101 + iota
	sendID
	inboxID
	connectID
	acceptID
	declineID
	forgetID
	editID
)

type view struct {
	active  *peer
	pending *request
	paired  pairing
	ip      string
	events  [3]event
	bars    [3]int
	busy    bool
	sending bool
	found   bool
}

func (a *app) snapshot() view {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := view{a.active, a.pending, a.me.creds.Phone, a.ip, a.recent, [3]int{}, a.sending != nil || a.receiving != nil, a.sending != nil, len(a.links) > 0}
	add := func(prefix string, g *progress) {
		if g == nil {
			return
		}
		detail := sizeString(g.size)
		v.bars = [3]int{0, v.bars[0], v.bars[1]}
		if g.size > 0 {
			v.bars[0] = max(1, int(100*float64(g.done)/float64(g.size)))
			detail = fmt.Sprintf("%.0f%%   /   %s", 100*float64(g.done)/float64(g.size), detail)
		}
		v.events = [3]event{{prefix + "   " + g.name, detail, false}, v.events[0], v.events[1]}
	}
	add("Sending", a.sending)
	add("Receiving", a.receiving)
	return v
}

type button struct {
	label      string
	x, y, w, h int
	primary    bool
	hwnd       uintptr
}

var buttons = map[int]*button{
	refreshID: {"Refresh", 395, 22, 107, 38, false, 0},
	sendID:    {"Send files…", 22, 300, 234, 46, true, 0},
	inboxID:   {"Open inbox", 268, 300, 234, 46, false, 0},
	connectID: {"Connect", 354, 226, 126, 40, true, 0},
	acceptID:  {"Codes match · Pair", 44, 226, 231, 40, true, 0},
	declineID: {"Decline", 287, 226, 193, 40, false, 0},
	forgetID:  {"Forget phone", 379, 22, 123, 38, false, 0},
}

type ui struct {
	app                    *app
	hwnd, inst, edit, icon uintptr
	art                    uintptr
	fonts                  [11]uintptr
	dpi                    int
	view                   view
	picking                bool
	hot                    uintptr
}

var u ui

func px(n int) uintptr { return uintptr((n*u.dpi + 48) / 96) }
func box(x, y, w, h int) rect {
	return rect{int32(px(x)), int32(px(y)), int32(px(x + w)), int32(px(y + h))}
}
func rgb(c int) uintptr { return uintptr(c>>16 | c&0xff00 | (c&0xff)<<16) }
func fill(dc uintptr, r rect, c int) {
	b, _, _ := brush.Call(rgb(c))
	user.NewProc("FillRect").Call(dc, uintptr(unsafe.Pointer(&r)), b)
	deleteObject.Call(b)
}
func round(dc uintptr, r rect, rad, c, line int) {
	b, _, _ := brush.Call(rgb(c))
	p, _, _ := gdi.NewProc("CreatePen").Call(0, 1, rgb(line))
	ob, _, _ := selectObject.Call(dc, b)
	op, _, _ := selectObject.Call(dc, p)
	gdi.NewProc("RoundRect").Call(dc, uintptr(r.L), uintptr(r.T), uintptr(r.R), uintptr(r.B), px(rad*2), px(rad*2))
	selectObject.Call(dc, op)
	selectObject.Call(dc, ob)
	deleteObject.Call(p)
	deleteObject.Call(b)
}
func labelAt(dc uintptr, s string, r rect, font, clr int, align uintptr) {
	selectObject.Call(dc, u.fonts[font])
	setColor.Call(dc, rgb(clr))
	drawText.Call(dc, uintptr(unsafe.Pointer(wide(strings.ReplaceAll(s, "\x00", "")))), 0xffffffff, uintptr(unsafe.Pointer(&r)), 0x8000|0x800|0x20|4|align)
}
func paint() {
	var ps paintStruct
	h := u.hwnd
	dest, _, _ := user.NewProc("BeginPaint").Call(h, uintptr(unsafe.Pointer(&ps)))
	defer user.NewProc("EndPaint").Call(h, uintptr(unsafe.Pointer(&ps)))
	canvas := newPlate(dest, 0, 0, int(px(width)), int(px(height)))
	if canvas.dc == 0 {
		return
	}
	drawWindow(canvas)
	canvas.present(dest)
}
func toggle(hwnd uintptr, visible, enabled bool) {
	var s, e uintptr
	if visible {
		s = 8
	}
	if enabled {
		e = 1
	}
	show.Call(hwnd, s)
	enable.Call(hwnd, e)
}
func syncUI() {
	v := u.app.snapshot()
	if u.view.pending == nil && v.pending != nil {
		user.NewProc("FlashWindow").Call(u.hwnd, 1)
	}
	u.view = v
	direct := v.pending == nil && v.active == nil
	toggle(u.edit, direct, direct)
	for id, b := range buttons {
		showIt, enabled := true, true
		switch id {
		case refreshID:
			showIt = direct
			newX := 395
			if v.paired.ID != "" {
				newX = 260
			}
			if b.x != newX {
				b.x = newX
				user.NewProc("SetWindowPos").Call(b.hwnd, 0, px(b.x), px(b.y), 0, 0, 0x15)
			}
		case sendID:
			enabled = v.active != nil && !v.sending
		case connectID:
			showIt = direct
		case acceptID, declineID:
			showIt = v.pending != nil
		case forgetID:
			showIt = v.paired.ID != ""
			enabled = !v.busy
		}
		toggle(b.hwnd, showIt, enabled)
	}
	invalidate.Call(u.hwnd, 0, 0)
}
func command(id int) {
	a, v := u.app, u.view
	switch id {
	case refreshID:
		go a.discover(true)
	case sendID:
		if v.active != nil && !u.picking {
			u.picking = true
			go launchPicker(u.hwnd, a, v.active)
		}
	case inboxID:
		openDir(u.hwnd, a.destination())
	case connectID:
		ip := net.ParseIP(editText(u.edit))
		if ip == nil || ip.To4() == nil || !a.allowed(ip) {
			messageBox(u.hwnd, "Phone IP", "Enter your phone’s local IPv4 address, for example 192.168.1.20. Find it in the phone’s Wi-Fi settings.", 64)
			setFocus.Call(u.edit)
		} else {
			a.connect(ip.To4(), nil)
		}
	case acceptID, declineID:
		go a.respond(v.pending, id == acceptID)
	case forgetID:
		if messageBox(u.hwnd, "Remove pairing", "Forget “"+v.paired.Name+"”? You will need to pair again to transfer files.", 0x124) {
			go a.forget(v.paired.Pin)
		}
	}
}
func wndProc(h uintptr, msg uint32, w, l uintptr) uintptr {
	switch msg {
	case 0x31e, 0x31a, 0x1a: // Composition, theme or preference changed.
		if u.hwnd != 0 && u.app != nil {
			prepareBackdrop()
			protectEdit()
			invalidate.Call(h, 0, 0)
		}
	case update + 1:
		u.picking = false
		return 0
	case update:
		syncUI()
		return 0
	case 0x14:
		return 1
	case 0xf:
		if u.hwnd != 0 {
			paint()
			return 0
		}
	case 0x2b:
		var item drawItem
		kernel.NewProc("RtlMoveMemory").Call(uintptr(unsafe.Pointer(&item)), l, unsafe.Sizeof(item))
		drawButton(&item)
		return 1
	case 0x201: // Clicking the phone address label focuses the edit control.
		x, y := l&0xffff, (l>>16)&0xffff
		if u.view.pending == nil && u.view.active == nil && x >= px(44) && x < px(342) && y >= px(226) && y < px(266) {
			setFocus.Call(u.edit)
			return 0
		}
	case 0x133: // WM_CTLCOLOREDIT
		return editColors(w)
	case 0x111:
		if int(w&0xffff) == editID && (w>>16 == 0x100 || w>>16 == 0x200) {
			invalidate.Call(h, 0, 0)
		}
		if w>>16 == 0 {
			command(int(w & 0xffff))
		}
		return 0
	case 0x233:
		u.app.send(dropped(w), u.view.active)
		return 0
	case 0x10:
		if u.app.snapshot().busy && !messageBox(h, "Transfer in progress", "Cancel the current transfers and exit?", 0x134) {
			return 0
		}
		user.NewProc("DestroyWindow").Call(h)
		return 0
	case 2:
		user.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	r, _, _ := defProc.Call(h, uintptr(msg), w, l)
	return r
}
func createUI() error {
	u.inst, _, _ = kernel.NewProc("GetModuleHandleW").Call(0)
	dpi, _, _ := user.NewProc("GetDpiForSystem").Call()
	u.dpi = int(dpi)
	cursor, _, _ := user.NewProc("LoadCursorW").Call(0, 32512)
	icon := func(n int) uintptr {
		h, _, _ := user.NewProc("LoadImageW").Call(u.inst, 1, 1, px(n), px(n), 0)
		return h
	}
	u.icon = icon(44)
	u.art, _, _ = user.NewProc("LoadImageW").Call(u.inst, 2, 1, px(144), px(144), 0)
	cls := wndClass{instance: u.inst, callback: syscall.NewCallback(wndProc), icon: icon(32), smallIcon: icon(16), cursor: cursor, name: wide("PocketDropWindow")}
	cls.size = uint32(unsafe.Sizeof(cls))
	ok, _, err := user.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&cls)))
	if ok == 0 {
		return err
	}
	const style = 0x02ca0000 // clip children, caption, system menu and minimize
	r := box(0, 0, width, height)
	user.NewProc("AdjustWindowRectEx").Call(uintptr(unsafe.Pointer(&r)), style, 0, 0)
	var desktop rect
	user.NewProc("SystemParametersInfoW").Call(48, 0, uintptr(unsafe.Pointer(&desktop)), 0)
	w, h := r.R-r.L, r.B-r.T
	x, y := max(desktop.L, (desktop.L+desktop.R-w)/2), max(desktop.T, (desktop.T+desktop.B-h)/2)
	const acceptFiles = 0x10
	u.hwnd, _, err = create.Call(acceptFiles, uintptr(unsafe.Pointer(cls.name)), uintptr(unsafe.Pointer(wide("PocketDrop"))), style, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, u.inst, 0)
	if u.hwnd == 0 {
		return err
	}
	prepareTheme()
	u.edit, _, _ = create.Call(0, uintptr(unsafe.Pointer(wide("EDIT"))), 0, 0x40010080, px(217), px(237), px(116), px(20), u.hwnd, editID, u.inst, 0)
	protectEdit()
	sendMsg.Call(u.edit, 0x30, u.fonts[0], 1)
	sendMsg.Call(u.edit, 0xc5, 15, 0)
	for _, id := range []int{connectID, declineID, acceptID, sendID, inboxID, refreshID, forgetID} {
		b := buttons[id]
		b.hwnd, _, err = create.Call(0, uintptr(unsafe.Pointer(wide("BUTTON"))), uintptr(unsafe.Pointer(wide(b.label))), 0x4001000b, px(b.x), px(b.y), px(b.w), px(b.h), u.hwnd, uintptr(id), u.inst, 0)
		if b.hwnd == 0 {
			return err
		}
	}
	return nil
}
func runUI() {
	syncUI()
	show.Call(u.hwnd, 1)
	var m message
	get := user.NewProc("GetMessageW")
	translate := user.NewProc("TranslateMessage")
	dispatch := user.NewProc("DispatchMessageW")
	for {
		r, _, _ := get.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if m.id == 0x200 || m.id == 0x2a3 {
			hover(&m)
		}
		if m.id == 0x100 && (m.wparam == 9 || m.wparam == 13) {
			focus, _, _ := theFocus.Call()
			if m.wparam == 9 {
				shift, _, _ := user.NewProc("GetKeyState").Call(16)
				next, _, _ := user.NewProc("GetNextDlgTabItem").Call(u.hwnd, focus, shift&0x8000)
				if next != 0 {
					setFocus.Call(next)
				}
			} else if focus == u.edit {
				command(connectID)
			} else if focus != 0 && focus != u.hwnd {
				sendMsg.Call(focus, 0xf5, 0, 0)
			}
			continue
		}
		translate.Call(uintptr(unsafe.Pointer(&m)))
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
}

var loopbackTest string // set only by the isolated UI integration test build

// Windows keeps many Explorer modules loaded for the life of a process
// after a file dialog. Confine that work to a brief instance of this same
// executable. It opens no sockets and sends the selection over a private pipe.
func launchPicker(owner uintptr, a *app, target *peer) {
	defer user.NewProc("PostMessageW").Call(owner, update+1, 0, 0)
	exe, err := os.Executable()
	if err != nil {
		a.log("Cannot open file picker", err.Error(), true)
		return
	}
	cmd := exec.Command(exe, "--pick", strconv.FormatUint(uint64(owner), 10))
	raw, err := cmd.Output()
	var files []string
	if err != nil || json.Unmarshal(raw, &files) != nil {
		a.log("Picker unavailable", "Drag files onto the window instead.", true)
		return
	}
	a.send(files, target)
}

func start() error {
	kernel.NewProc("SetDefaultDllDirectories").Call(0x800)
	if len(os.Args) == 3 && os.Args[1] == "--pick" {
		owner, err := strconv.ParseUint(os.Args[2], 10, 64)
		if err != nil {
			return nil
		}
		var cls [64]uint16
		user.NewProc("GetClassNameW").Call(uintptr(owner), uintptr(unsafe.Pointer(&cls[0])), 64)
		if syscall.UTF16ToString(cls[:]) != "PocketDropWindow" {
			return nil
		}
		ole.NewProc("CoInitializeEx").Call(0, 2)
		defer ole.NewProc("CoUninitialize").Call()
		return json.NewEncoder(os.Stdout).Encode(pickFiles(uintptr(owner)))
	}
	mutex, _, err := kernel.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(wide("Local\\PocketDrop.Single."+loopbackTest))))
	if mutex == 0 {
		return err
	}
	defer syscall.CloseHandle(syscall.Handle(mutex))
	if err == syscall.ERROR_ALREADY_EXISTS {
		h, _, _ := user.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(wide("PocketDropWindow"))), 0)
		if h != 0 {
			show.Call(h, 9)
			user.NewProc("SetForegroundWindow").Call(h)
		}
		return nil
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, "PocketDrop")
	inbox := ""
	var bind net.IP
	if loopbackTest != "" {
		bind = net.IPv4(127, 0, 0, 1)
		dir = "test-data"
		inbox = "test-inbox"
	}
	me, err := newIdentity(dir)
	if err != nil {
		return fmt.Errorf("Cannot load the local pairing key. %w", err)
	}
	if err = createUI(); err != nil {
		return err
	}
	post := user.NewProc("PostMessageW")
	u.app = newApp(me, inbox, bind, func() { post.Call(u.hwnd, update, 0, 0) })
	u.app.start()
	runUI()
	u.app.close()
	return nil
}
func main() {
	runtime.LockOSThread()
	runtime.GOMAXPROCS(min(2, runtime.GOMAXPROCS(0)))
	if err := start(); err != nil {
		messageBox(0, "PocketDrop", err.Error(), 16)
	}
}
