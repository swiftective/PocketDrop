package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	user         = syscall.NewLazyDLL("user32.dll")
	kernel       = syscall.NewLazyDLL("kernel32.dll")
	gdi          = syscall.NewLazyDLL("gdi32.dll")
	shell        = syscall.NewLazyDLL("shell32.dll")
	dialog       = syscall.NewLazyDLL("comdlg32.dll")
	ole          = syscall.NewLazyDLL("ole32.dll")
	create       = user.NewProc("CreateWindowExW")
	sendMsg      = user.NewProc("SendMessageW")
	show         = user.NewProc("ShowWindow")
	enable       = user.NewProc("EnableWindow")
	invalidate   = user.NewProc("InvalidateRect")
	defProc      = user.NewProc("DefWindowProcW")
	theFocus     = user.NewProc("GetFocus")
	setFocus     = user.NewProc("SetFocus")
	selectObject = gdi.NewProc("SelectObject")
	deleteObject = gdi.NewProc("DeleteObject")
	brush        = gdi.NewProc("CreateSolidBrush")
	drawText     = user.NewProc("DrawTextW")
	setColor     = gdi.NewProc("SetTextColor")
)

func wide(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

type rect struct{ L, T, R, B int32 }
type wndClass struct {
	size, style                uint32
	callback                   uintptr
	classExtra, windowExtra    int32
	instance, icon, cursor, bg uintptr
	menu, name                 *uint16
	smallIcon                  uintptr
}
type message struct {
	window         uintptr
	id             uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
	private        uint32
}
type paintStruct struct {
	dc              uintptr
	erase           int32
	area            rect
	restore, update int32
	extra           [32]byte
}
type drawItem struct {
	typ, id, itemID, action, state uint32
	window, dc                     uintptr
	area                           rect
	data                           uintptr
}
type openFileName struct {
	size                       uint32
	owner, instance            uintptr
	filter, custom             *uint16
	customMax, index           uint32
	file                       *uint16
	fileMax                    uint32
	fileTitle                  *uint16
	titleMax                   uint32
	dir, title                 *uint16
	flags                      uint32
	offset, ext                uint16
	defExt                     *uint16
	data, hook, tmpl, reserved uintptr
	reserved2, flagsEx         uint32
}

func pickFiles(owner uintptr) []string {
	var of openFileName
	buf := make([]uint16, 65536)
	filter := []uint16{'A', 'l', 'l', ' ', 'f', 'i', 'l', 'e', 's', 0, '*', '.', '*', 0, 0}
	of.size = uint32(unsafe.Sizeof(of))
	of.owner = owner
	of.title = wide("Send files to your phone")
	of.filter = &filter[0]
	of.file = &buf[0]
	of.fileMax = uint32(len(buf))
	of.flags = 0x80000 | 0x1000 | 0x800 | 0x200 | 8 | 0x800000
	ok, _, _ := dialog.NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&of)))
	if ok == 0 {
		return nil
	}
	var parts []string
	for start, j := 0, 0; j < len(buf); j++ {
		if buf[j] == 0 {
			if j == start {
				break
			}
			parts = append(parts, syscall.UTF16ToString(buf[start:j]))
			start = j + 1
		}
	}
	if len(parts) < 2 {
		return parts
	}
	for i := 1; i < len(parts); i++ {
		parts[i] = filepath.Join(parts[0], parts[i])
	}
	return parts[1:]
}
func dropped(h uintptr) []string {
	defer shell.NewProc("DragFinish").Call(h)
	q := shell.NewProc("DragQueryFileW")
	n, _, _ := q.Call(h, 0xffffffff, 0, 0)
	files := make([]string, 0, min(n, 4096))
	for j := uintptr(0); j < min(n, 4096); j++ {
		size, _, _ := q.Call(h, j, 0, 0)
		if size == 0 || size > 32767 {
			continue
		}
		buf := make([]uint16, size+1)
		q.Call(h, j, uintptr(unsafe.Pointer(&buf[0])), size+1)
		files = append(files, syscall.UTF16ToString(buf))
	}
	return files
}
func downloads() string {
	// FOLDERID_Downloads follows the user's Windows folder redirection.
	id := syscall.GUID{Data1: 0x374DE290, Data2: 0x123F, Data3: 0x4565, Data4: [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}}
	var p *uint16
	hr, _, _ := shell.NewProc("SHGetKnownFolderPath").Call(uintptr(unsafe.Pointer(&id)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if hr == 0 && p != nil {
		defer ole.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(p)))
		n := 0
		for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
			n++
		}
		return syscall.UTF16ToString(unsafe.Slice(p, n))
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}
func messageBox(parent uintptr, title, msg string, flags uintptr) bool {
	r, _, _ := user.NewProc("MessageBoxW").Call(parent, uintptr(unsafe.Pointer(wide(msg))), uintptr(unsafe.Pointer(wide(title))), flags)
	return r == 6
}
func openDir(owner uintptr, dir string) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		messageBox(owner, "Cannot open inbox", err.Error(), 16)
		return
	}
	r, _, _ := shell.NewProc("ShellExecuteW").Call(owner, uintptr(unsafe.Pointer(wide("open"))), uintptr(unsafe.Pointer(wide(dir))), 0, 0, 1)
	if r <= 32 {
		messageBox(owner, "Inbox location", dir, 64)
	}
}
func editText(h uintptr) string {
	var buf [64]uint16
	user.NewProc("GetWindowTextW").Call(h, uintptr(unsafe.Pointer(&buf[0])), 64)
	return strings.TrimSpace(syscall.UTF16ToString(buf[:]))
}
