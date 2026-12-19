package main

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNames(t *testing.T) {
	for _, bad := range []string{"", "..", "../file", "C:\\escape.txt", "a/b", "\x00more"} {
		if _, err := safeName(bad); err == nil {
			t.Errorf("allowed %q", bad)
		}
	}
	for _, s := range []string{"Café.txt", "test:file", "NUL", "CON.txt", "Desktop.ini", "report\u202Eexe.pdf", "photo.jpg  ", strings.Repeat("🚀", 150) + ".png"} {
		n, e := safeName(s)
		if e != nil || !filepath.IsLocal(n) || strings.ContainsAny(n, "\u202E:") || strings.EqualFold(n, "Desktop.ini") {
			t.Errorf("%q => %q, %v", s, n, e)
		}
	}
}

func TestCode(t *testing.T) {
	a := &x509.Certificate{RawSubjectPublicKeyInfo: []byte("aaa")}
	b := &x509.Certificate{RawSubjectPublicKeyInfo: []byte("bbb")}
	// SHA-256 of "bbbaaa1700000000"
	for _, s := range []string{pairCode(a, b, 1700000000), pairCode(b, a, 1700000000)} {
		if s != "1C061599" {
			t.Fatalf("wrong pairing code %s", s)
		}
	}
}

func TestVersionStrings(t *testing.T) {
	var p packet
	err := json.Unmarshal([]byte(`{"type":"kdeconnect.identity","body":{"deviceId":"00000000000000000000000000000000","deviceName":"Android","targetProtocolVersion":"8","protocolVersion":8}}`), &p)
	if err != nil || !p.validIdentity("self") {
		t.Fatal(err)
	}
	p.Body.Target = "other"
	if p.validIdentity("self") {
		t.Fatal("accepted a misdirected identity")
	}
}

func eventually(t *testing.T, cond func() bool) {
	t.Helper()
	until := time.Now().Add(6 * time.Second)
	for time.Now().Before(until) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("timeout waiting for transfer state")
}

// Use only loopback. Exercise both roles in the control and payload
// handshakes without sending discovery broadcasts over a real network.
func TestPairAndTransfer(t *testing.T) {
	makeApp := func(host string) *app {
		dir := t.TempDir()
		me, e := newIdentity(dir)
		if e != nil {
			t.Fatal(e)
		}
		a := newApp(me, filepath.Join(dir, "inbox"), net.ParseIP(host).To4(), func() {})
		a.start()
		t.Cleanup(a.close)
		if a.tcp == nil {
			t.Fatal("could not create loopback listener")
		}
		return a
	}
	pc := makeApp("127.0.0.1")
	phone := makeApp("127.0.0.2")
	if phone.tcp.Addr().(*net.TCPAddr).Port != discoveryPort {
		t.Skip("phone port busy")
	}
	pc.connect(phone.addr, nil)
	eventually(t, func() bool { return pc.snapshot().found && phone.snapshot().found })
	phone.mu.Lock()
	client := phone.links[pc.me.creds.ID]
	phone.mu.Unlock()
	if client == nil {
		t.Fatal("missing peer")
	}
	// Simulate a phone which requests pairing and accepts the response.
	yes := true
	ts := time.Now().Unix()
	request := packet{Type: pairType, Body: body{Pair: &yes, TS: ts}}
	if e := client.write(packet{Type: shareType, Body: body{File: "untrusted"}}); e != nil {
		t.Fatal(e)
	}
	if e := client.write(request); e != nil {
		t.Fatal(e)
	}
	eventually(t, func() bool { return pc.snapshot().pending != nil })
	if _, err := os.Stat(pc.inbox); !os.IsNotExist(err) {
		t.Fatal("unpaired file accepted")
	}
	pending := pc.snapshot().pending
	if pending.code != pairCode(phone.me.cert.Leaf, pc.me.cert.Leaf, ts) {
		t.Fatal("code mismatch")
	}
	// Emulate the initiating phone by ignoring its confirmation packet
	// until the local trust state has been committed.
	phone.mu.Lock()
	delete(phone.links, client.id)
	pc.respond(pending, true)
	phone.mu.Unlock()
	// Use a fresh TLS session with persisted pins on both ends.
	phone.mu.Lock()
	err := phone.me.save(pairing{client.id, client.name, client.pin, client.version})
	phone.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	client.c.NetConn().Close()
	eventually(t, func() bool { return !pc.snapshot().found })
	restored, e := newIdentity(filepath.Dir(pc.me.path))
	if e != nil || restored.creds.Phone.ID != phone.me.creds.ID {
		t.Fatal("pairing did not persist", e)
	}
	pc.connect(phone.addr, nil)
	eventually(t, func() bool { return pc.snapshot().active != nil && phone.snapshot().active != nil })
	data := bytes.Repeat([]byte("streaming data"), 100000)
	f := filepath.Join(t.TempDir(), "photo.bin")
	if e := os.WriteFile(f, data, 0600); e != nil {
		t.Fatal(e)
	}
	for _, pair := range [][2]*app{{pc, phone}, {phone, pc}} {
		from, to := pair[0], pair[1]
		from.send([]string{f, f}, from.snapshot().active)
		eventually(t, func() bool { _, err := os.Stat(filepath.Join(to.inbox, "photo (1).bin")); return err == nil })
		for _, name := range []string{"photo.bin", "photo (1).bin"} {
			got, e := os.ReadFile(filepath.Join(to.inbox, name))
			if e != nil || !bytes.Equal(data, got) {
				t.Fatal(name, "mismatch", e)
			}
		}
	}
}
