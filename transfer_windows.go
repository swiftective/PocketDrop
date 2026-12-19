package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf16"
	"unsafe"
)

var freeSpace = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

type progress struct {
	name       string
	size, done int64
}

func sizeString(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	for _, u := range []struct {
		scale int64
		unit  string
	}{{1 << 40, "TB"}, {1 << 30, "GB"}, {1 << 20, "MB"}, {1 << 10, "KB"}} {
		if n >= u.scale {
			return fmt.Sprintf("%.1f %s", float64(n)/float64(u.scale), u.unit)
		}
	}
	return ""
}
func (a *app) copyFile(p *peer, c net.Conn, g *progress, to io.Writer, from io.Reader) error {
	buf := make([]byte, 64*1024)
	var done int64
	var last time.Time
	for done < g.size {
		if p.ctx.Err() != nil {
			return p.ctx.Err()
		}
		if time.Since(last) >= 250*time.Millisecond {
			last = time.Now()
			c.SetDeadline(last.Add(45 * time.Second))
			a.mu.Lock()
			g.done = done
			a.wake()
			a.mu.Unlock()
		}
		n, err := from.Read(buf[:min(int64(len(buf)), g.size-done)])
		if n > 0 {
			w, e := to.Write(buf[:n])
			if e != nil {
				return e
			}
			if w != n {
				return io.ErrShortWrite
			}
			done += int64(n)
		}
		if err != nil && done != g.size {
			return err
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	return p.ctx.Err()
}

// Leaf names only. Block alternate streams, device aliases and direction
// overrides. Handle Windows punctuation and reserve room for duplicate suffixes.
func safeName(s string) (string, error) {
	bad := errors.New("unsafe or missing file name")
	if s == "" || strings.ContainsAny(s, "/\\\x00") {
		return "", bad
	}
	name := strings.TrimRight(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || strings.ContainsRune("<>:\"|?*", r) {
			return '_'
		}
		return r
	}, s), " .")
	if name == "" || name == "." || name == ".." {
		return "", bad
	}
	if len(utf16.Encode([]rune(name))) > 170 {
		ext := filepath.Ext(name)
		if len(utf16.Encode([]rune(ext))) > 20 {
			ext = ""
		}
		units := utf16.Encode([]rune(name))[:150]
		name = string(utf16.Decode(units)) + ext
	}
	if !filepath.IsLocal(name) || strings.EqualFold(name, "desktop.ini") || strings.EqualFold(name, "thumbs.db") {
		name = "_" + name
	}
	if !filepath.IsLocal(name) {
		return "", bad
	}
	return name, nil
}
func enoughSpace(path string, size int64) error {
	s, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var free uint64
	ok, _, e := freeSpace.Call(uintptr(unsafe.Pointer(s)), uintptr(unsafe.Pointer(&free)), 0, 0)
	if ok == 0 {
		return e
	}
	if uint64(size) > free {
		return errors.New("not enough free space in Downloads")
	}
	return nil
}

// MoveFileW refuses to replace an existing file, even if another program
// creates the same filename between two attempts.
func finish(tmp, dir, name string) (string, error) {
	source, err := syscall.UTF16PtrFromString(tmp)
	if err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if base == "" {
		base = name
		ext = ""
	}
	for j := 0; j < 10000; j++ {
		out := name
		if j > 0 {
			out = fmt.Sprintf("%s (%d)%s", base, j, ext)
		}
		target, err := syscall.UTF16PtrFromString(filepath.Join(dir, out))
		if err != nil {
			return "", err
		}
		err = syscall.MoveFile(source, target)
		if err == nil {
			return out, nil
		}
		if !os.IsExist(err) {
			return "", err
		}
	}
	return "", errors.New("too many duplicate names")
}

func (a *app) receive(p *peer, m packet) {
	a.mu.Lock()
	if a.active != p || a.receiving != nil || p.ctx.Err() != nil {
		a.mu.Unlock()
		return
	}
	name, err := safeName(m.Body.File)
	size := int64(0)
	if m.Size != nil {
		size = *m.Size
	}
	if err == nil && (size < 0 || size > 0 && m.Transfer == nil || m.Transfer != nil && (m.Size == nil || m.Transfer.Port < 1714 || m.Transfer.Port > lastPort)) {
		err = errors.New("invalid file size or transfer port")
	}
	if err != nil {
		a.logLocked("File refused", err.Error(), true)
		a.mu.Unlock()
		return
	}
	g := &progress{name: name, size: size}
	a.receiving = g
	a.jobs.Add(1)
	a.wake()
	a.mu.Unlock()
	defer a.jobs.Done()
	actual, err := a.fetch(p, g, m.Transfer)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.receiving = nil
	if err != nil {
		a.logLocked("Receive failed", friendly(err), true)
	} else {
		a.logLocked("Received   "+actual, sizeString(size), false)
	}
}
func (a *app) destination() string {
	if a.inbox != "" {
		return a.inbox
	}
	return filepath.Join(downloads(), "PocketDrop")
}

func (a *app) fetch(p *peer, g *progress, transfer *endpoint) (string, error) {
	inbox := a.destination()
	if err := os.MkdirAll(inbox, 0700); err != nil {
		return "", err
	}
	if err := enoughSpace(inbox, g.size); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(inbox, ".pocketdrop-*.part")
	if err != nil {
		return "", err
	}
	defer func() { f.Close(); os.Remove(f.Name()) }()
	if transfer != nil {
		d := net.Dialer{Timeout: 8 * time.Second, LocalAddr: &net.TCPAddr{IP: p.c.LocalAddr().(*net.TCPAddr).IP}}
		raw, err := d.DialContext(p.ctx, "tcp4", net.JoinHostPort(p.ip.String(), strconv.Itoa(transfer.Port)))
		if err != nil {
			return "", err
		}
		defer raw.Close()
		stop := context.AfterFunc(p.ctx, func() { raw.Close() })
		defer stop()
		raw.SetDeadline(time.Now().Add(10 * time.Second))
		c := tls.Client(raw, a.me.tlsConfig(p.id, p.pin))
		if err = c.HandshakeContext(p.ctx); err != nil {
			return "", err
		}
		defer c.Close()
		if err = a.copyFile(p, c, g, f, c); err != nil {
			return "", err
		}
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if p.ctx.Err() != nil {
		return "", p.ctx.Err()
	}
	// Mark downloaded content for Windows on volumes supporting NTFS streams.
	_ = os.WriteFile(f.Name()+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0600)
	return finish(f.Name(), inbox, g.name)
}
func (a *app) send(files []string, target *peer) {
	if len(files) == 0 {
		return
	}
	a.mu.Lock()
	if a.active == nil || a.active != target || target.ctx.Err() != nil || a.sending != nil {
		a.logLocked("Cannot send now", "Connect your phone or wait for the current send.", true)
		a.mu.Unlock()
		return
	}
	g := &progress{name: filepath.Base(files[0])}
	a.sending = g
	a.jobs.Add(1)
	a.wake()
	a.mu.Unlock()
	go func() {
		defer a.jobs.Done()
		defer func() { a.mu.Lock(); a.sending = nil; a.wake(); a.mu.Unlock() }()
		for _, file := range files {
			if target.ctx.Err() != nil {
				return
			}
			err := a.offer(target, g, file)
			if err != nil {
				a.log("Send failed", friendly(err), true)
				return
			}
			a.log("Sent   "+filepath.Base(file), sizeString(g.size), false)
		}
	}()
}
func (a *app) offer(p *peer, g *progress, file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	if !stat.Mode().IsRegular() {
		return errors.New("select files only, not folders")
	}
	size := stat.Size()
	a.mu.Lock()
	*g = progress{name: stat.Name(), size: size}
	a.wake()
	a.mu.Unlock()
	l, port, err := listen(p.c.LocalAddr().(*net.TCPAddr).IP, 1739)
	if err != nil {
		return err
	}
	defer l.Close()
	stop := context.AfterFunc(p.ctx, func() { l.Close() })
	defer stop()
	msg := packet{Type: shareType, Body: body{File: stat.Name(), Count: 1, Total: size}, Size: &size, Transfer: &endpoint{port}}
	if err = p.write(msg); err != nil {
		return err
	}
	l.SetDeadline(time.Now().Add(25 * time.Second))
	for {
		raw, err := l.AcceptTCP()
		if err != nil {
			return err
		}
		if !raw.RemoteAddr().(*net.TCPAddr).IP.Equal(p.ip) {
			raw.Close()
			continue
		}
		defer raw.Close()
		stopRaw := context.AfterFunc(p.ctx, func() { raw.Close() })
		defer stopRaw()
		raw.SetDeadline(time.Now().Add(10 * time.Second))
		c := tls.Server(raw, a.me.tlsConfig(p.id, p.pin))
		if err = c.HandshakeContext(p.ctx); err != nil {
			return err
		}
		defer c.Close()
		if err = a.copyFile(p, c, g, c, f); err != nil {
			return err
		}
		// TLS close_notify marks a clean end. KDE Connect has no durable-save ACK.
		return c.CloseWrite()
	}
}
