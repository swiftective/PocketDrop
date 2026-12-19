package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	identityType  = "kdeconnect.identity"
	pairType      = "kdeconnect.pair"
	shareType     = "kdeconnect.share.request"
	discoveryPort = 1716
	lastPort      = 1764
	maxLine       = 65536
)

// The phone sometimes encodes version numbers as decimal strings.
type body struct {
	ID            string      `json:"deviceId,omitempty"`
	Name          string      `json:"deviceName,omitempty"`
	Kind          string      `json:"deviceType,omitempty"`
	Version       json.Number `json:"protocolVersion,omitempty"`
	Port          int         `json:"tcpPort,omitempty"`
	Target        string      `json:"targetDeviceId,omitempty"`
	TargetVersion json.Number `json:"targetProtocolVersion,omitempty"`
	In            []string    `json:"incomingCapabilities,omitempty"`
	Out           []string    `json:"outgoingCapabilities,omitempty"`
	Pair          *bool       `json:"pair,omitempty"`
	TS            int64       `json:"timestamp,omitempty"`
	File          string      `json:"filename,omitempty"`
	Count         int         `json:"numberOfFiles,omitempty"`
	Total         int64       `json:"totalPayloadSize,omitempty"`
}
type endpoint struct {
	Port int `json:"port"`
}
type packet struct {
	ID       int64     `json:"id"`
	Type     string    `json:"type"`
	Body     body      `json:"body"`
	Size     *int64    `json:"payloadSize,omitempty"`
	Transfer *endpoint `json:"payloadTransferInfo,omitempty"`
}

func (p packet) encode() []byte {
	p.ID = time.Now().UnixMilli()
	b, err := json.Marshal(p)
	if err != nil {
		return nil
	}
	return append(b, '\n')
}
func (p packet) validIdentity(self string) bool {
	b := p.Body
	return p.Type == identityType && validID(b.ID) && b.ID != self && label(b.Name) != "" && (b.Version == "7" || b.Version == "8") && (b.Target == "" || b.Target == self) && (b.TargetVersion == "" || b.TargetVersion == "8")
}
func validID(s string) bool {
	if len(s) < 32 || len(s) > 38 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
func readPacket(r *bufio.Reader) (p packet, err error) {
	line, err := r.ReadSlice('\n')
	if err == nil {
		err = json.Unmarshal(line, &p)
	}
	return
}
func (a *app) hello() packet {
	caps := []string{shareType, shareType + ".update"}
	return packet{Type: identityType, Body: body{ID: a.me.creds.ID, Name: a.me.name, Kind: "desktop", Version: "8", In: caps, Out: caps}}
}

type peer struct {
	id, name, pin string
	version       int
	ip            net.IP
	cert          *x509.Certificate
	c             *tls.Conn
	ctx           context.Context
	cancel        context.CancelFunc
	sendMu        sync.Mutex
}

func (p *peer) write(m packet) error {
	p.sendMu.Lock()
	defer p.sendMu.Unlock()
	p.c.SetWriteDeadline(time.Now().Add(6 * time.Second))
	_, err := p.c.Write(m.encode())
	if err != nil {
		p.c.NetConn().Close()
	}
	return err
}
func (p *peer) answer(yes bool) error { return p.write(packet{Type: pairType, Body: body{Pair: &yes}}) }

type event struct {
	Title, Detail string
	Failure       bool
}
type request struct {
	peer  *peer
	code  string
	until time.Time
}
type app struct {
	me                 *identity
	inbox              string
	wake               func()
	mu                 sync.Mutex
	links              map[string]*peer
	active             *peer
	pending            *request
	recent             [3]event
	sending, receiving *progress
	ip                 string
	ctx                context.Context
	stop               context.CancelFunc
	tcp                *net.TCPListener
	udp                *net.UDPConn
	addr               net.IP
	slots              chan struct{}
	connecting         map[string]bool
	jobs               sync.WaitGroup
}

func newApp(me *identity, dir string, bind net.IP, wake func()) *app {
	ctx, stop := context.WithCancel(context.Background())
	return &app{me: me, inbox: dir, addr: bind, wake: wake, ctx: ctx, stop: stop, links: make(map[string]*peer), slots: make(chan struct{}, 8), connecting: make(map[string]bool)}
}

func (a *app) logLocked(title, detail string, bad bool) {
	a.recent = [3]event{{title, detail, bad}, a.recent[0], a.recent[1]}
	a.wake()
}
func (a *app) log(title, detail string, bad bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logLocked(title, detail, bad)
}
func (a *app) close() {
	a.mu.Lock()
	a.stop()
	for _, p := range a.links {
		p.cancel()
		p.c.NetConn().Close()
	}
	a.mu.Unlock()
	if a.tcp != nil {
		a.tcp.Close()
	}
	if a.udp != nil {
		a.udp.Close()
	}
	a.jobs.Wait()
}

func listen(ip net.IP, first int) (*net.TCPListener, int, error) {
	for port := first; port <= lastPort; port++ {
		l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip, Port: port})
		if err == nil {
			return l, port, nil
		}
	}
	return nil, 0, errors.New("no free KDE Connect port")
}
func (a *app) allowed(ip net.IP) bool {
	if a.addr.IsLoopback() {
		return ip.IsLoopback()
	}
	return ip.To4() != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

func (a *app) start() {
	a.tcp, _, _ = listen(a.addr, discoveryPort)
	a.udp, _ = net.ListenUDP("udp4", &net.UDPAddr{IP: a.addr, Port: discoveryPort})
	if a.tcp != nil {
		go a.acceptLoop()
	} else {
		a.log("Discovery limited", "TCP ports in use. Enter the phone IP.", true)
	}
	if a.udp != nil {
		go a.discoveryLoop()
	} else {
		a.log("Discovery limited", "UDP 1716 in use. Enter the phone IP.", true)
	}
	if !a.addr.IsLoopback() {
		go a.discover(false)
	}
}

func (a *app) discover(clicked bool) {
	// Send once per start or explicit refresh. No timer and no network scanning.
	addrs, _ := net.InterfaceAddrs()
	var ips []string
	msg := a.hello()
	if a.tcp != nil {
		msg.Body.Port = a.tcp.Addr().(*net.TCPAddr).Port
	}
	for _, ad := range addrs {
		n, ok := ad.(*net.IPNet)
		if !ok || !a.allowed(n.IP) || n.IP.To4() == nil {
			continue
		}
		ones, bits := n.Mask.Size()
		if bits != 32 || ones >= 31 {
			continue
		}
		ip := n.IP.To4()
		ips = append(ips, ip.String())
		dst := make(net.IP, 4)
		for j := range dst {
			dst[j] = ip[j] | ^n.Mask[j]
		}
		if a.tcp != nil {
			s, e := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
			if e == nil {
				s.WriteToUDP(msg.encode(), &net.UDPAddr{IP: dst, Port: discoveryPort})
				s.Close()
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ip = strings.Join(ips, "  /  ")
	if len(ips) == 0 {
		a.logLocked("No local IPv4 connection", "Connect both devices to the same Wi-Fi.", true)
	} else if clicked && a.active == nil {
		a.logLocked("Discovery refreshed", "Refresh KDE Connect on your phone too.", false)
	}
	a.wake()
}

func (a *app) acceptLoop() {
	for {
		c, err := a.tcp.AcceptTCP()
		if err != nil {
			return
		}
		if !a.allowed(c.RemoteAddr().(*net.TCPAddr).IP) {
			c.Close()
			continue
		}
		select {
		case a.slots <- struct{}{}:
			go func() { defer func() { <-a.slots }(); a.handshake(c, nil, false) }()
		default:
			c.Close()
		}
	}
}
func (a *app) discoveryLoop() {
	buf := make([]byte, maxLine)
	for {
		n, from, err := a.udp.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if !a.allowed(from.IP) {
			continue
		}
		var m packet
		if json.Unmarshal(buf[:n], &m) != nil || !m.validIdentity(a.me.creds.ID) {
			continue
		}
		if m.Body.Port == 0 {
			m.Body.Port = discoveryPort
		}
		if m.Body.Port < discoveryPort || m.Body.Port > lastPort {
			continue
		}
		a.connect(from.IP, &m)
	}
}

func (a *app) connect(ip net.IP, remote *packet) {
	if !a.allowed(ip) {
		a.log("Enter a local phone IP", "For example, 192.168.1.20", true)
		return
	}
	key := ip.String()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.connecting[key] || a.active != nil || a.ctx.Err() != nil {
		return
	}
	port := discoveryPort
	if remote != nil {
		if a.links[remote.Body.ID] != nil {
			return
		}
		if id := a.me.creds.Phone.ID; id != "" && id != remote.Body.ID {
			return
		}
		port = remote.Body.Port
	} else {
		for _, p := range a.links {
			if p.ip.Equal(ip) {
				a.logLocked("Phone is visible", "Request pairing from KDE Connect.", false)
				return
			}
		}
	}
	select {
	case a.slots <- struct{}{}:
	default:
		return
	}
	a.connecting[key] = true
	if remote == nil {
		a.logLocked("Connecting to "+key, "", false)
	}
	go func() {
		defer func() { <-a.slots; a.mu.Lock(); delete(a.connecting, key); a.mu.Unlock() }()
		d := net.Dialer{Timeout: 5 * time.Second}
		c, err := d.DialContext(a.ctx, "tcp4", net.JoinHostPort(key, strconv.Itoa(port)))
		if err == nil {
			err = a.handshake(c.(*net.TCPConn), remote, true)
		}
		if err != nil && remote == nil {
			a.log("Could not connect", friendly(err), true)
		}
	}()
}

// A LAN connection starts with exactly one cleartext identity. The TCP
// initiator is the TLS server on this channel. File sockets use ordinary TLS.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b bufferedConn) Read(dst []byte) (int, error) { return b.r.Read(dst) }

func (a *app) handshake(raw *net.TCPConn, remote *packet, dialed bool) error {
	taken := false
	defer func() {
		if !taken {
			raw.Close()
		}
	}()
	raw.SetDeadline(time.Now().Add(9 * time.Second))
	raw.SetKeepAliveConfig(net.KeepAliveConfig{Enable: true, Idle: 20 * time.Second, Interval: 6 * time.Second, Count: 3})
	var wire net.Conn = raw
	if !dialed {
		r := bufio.NewReaderSize(raw, maxLine)
		m, err := readPacket(r)
		if err != nil {
			return err
		}
		if !m.validIdentity(a.me.creds.ID) {
			return errors.New("invalid identity")
		}
		remote = &m
		if r.Buffered() > 0 {
			wire = bufferedConn{raw, r}
		}
	}
	a.mu.Lock()
	trusted := a.me.creds.Phone
	a.mu.Unlock()
	id := ""
	version := 8
	hello := a.hello()
	if remote != nil {
		id = remote.Body.ID
		if remote.Body.Version == "7" {
			version = 7
		}
		hello.Body.Target = id
		hello.Body.TargetVersion = remote.Body.Version
	}
	if trusted.ID != "" {
		if id != "" && id != trusted.ID || version < trusted.Version {
			return errors.New("device or protocol does not match pairing")
		}
		id = trusted.ID
	}
	cfg := a.me.tlsConfig(id, trusted.Pin)
	var c *tls.Conn
	if dialed {
		if _, err := raw.Write(hello.encode()); err != nil {
			return err
		}
		c = tls.Server(wire, cfg)
	} else {
		c = tls.Client(wire, cfg)
	}
	if err := c.HandshakeContext(a.ctx); err != nil {
		return err
	}
	leaf := c.ConnectionState().PeerCertificates[0]
	r := bufio.NewReaderSize(c, maxLine)
	if version >= 8 {
		if _, err := c.Write(a.hello().encode()); err != nil {
			return err
		}
		m, err := readPacket(r)
		if err != nil {
			return err
		}
		if !m.validIdentity(a.me.creds.ID) || m.Body.ID != leaf.Subject.CommonName || m.Body.Version != "8" {
			return errors.New("invalid secure identity")
		}
		remote = &m
	}
	raw.SetDeadline(time.Time{})
	p := &peer{id: remote.Body.ID, name: label(remote.Body.Name), pin: fingerprint(leaf), version: version, ip: raw.RemoteAddr().(*net.TCPAddr).IP, cert: leaf, c: c}
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.me.creds.Phone
	if a.ctx.Err() != nil || t.ID != "" && (t.ID != p.id || t.Pin != p.pin || t.Version > p.version) {
		return errors.New("unexpected device")
	}
	if old := a.links[p.id]; old != nil {
		if old.pin != p.pin {
			return errors.New("device certificate changed")
		}
		old.cancel()
		old.c.NetConn().Close()
		if a.pending != nil && a.pending.peer == old {
			a.pending = nil
		}
	} else if len(a.links) >= 6 {
		return errors.New("too many open connections")
	}
	p.ctx, p.cancel = context.WithCancel(a.ctx)
	a.links[p.id] = p
	taken = true
	if t.ID != "" {
		a.active = p
		a.logLocked("Connected", p.name, false)
	} else {
		a.logLocked("Found "+p.name, "Request pairing on your phone.", false)
	}
	go a.readLoop(p, r)
	return nil
}

func (a *app) readLoop(p *peer, r *bufio.Reader) {
	defer func() {
		p.cancel()
		p.c.NetConn().Close()
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.links[p.id] == p {
			delete(a.links, p.id)
		}
		if a.pending != nil && a.pending.peer == p {
			a.pending = nil
		}
		if a.active == p {
			a.active = nil
			a.logLocked("Phone disconnected", "Open KDE Connect and refresh.", false)
		}
		a.wake()
	}()
	for {
		m, err := readPacket(r)
		if err != nil {
			return
		}
		switch m.Type {
		case pairType:
			a.pairPacket(p, m.Body)
		case shareType:
			if m.Body.File != "" {
				a.receive(p, m)
			}
		}
	}
}
func (a *app) pairPacket(p *peer, b body) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.links[p.id] != p || b.Pair == nil || p.ctx.Err() != nil {
		return
	}
	if a.active == p {
		a.active = nil
		if err := a.me.save(pairing{}); err != nil {
			a.logLocked("Could not remove pairing", err.Error(), true)
			p.c.NetConn().Close()
			return
		}
		a.logLocked("Phone unpaired", p.name, false)
		p.c.NetConn().Close()
		return
	}
	if !*b.Pair {
		if a.pending != nil && a.pending.peer == p {
			a.pending = nil
			a.logLocked("Pairing cancelled", p.name, false)
		}
		return
	}
	if a.me.creds.Phone.ID != "" || a.pending != nil {
		return
	}
	ts := b.TS
	if p.version == 7 {
		ts = 0
	} else if diff := time.Now().Unix() - ts; diff > 1800 || diff < -1800 {
		a.logLocked("Pairing refused", "Check the time on both devices.", true)
		go p.answer(false)
		return
	}
	req := &request{p, pairCode(a.me.cert.Leaf, p.cert, ts), time.Now().Add(28 * time.Second)}
	a.pending = req
	a.wake()
	time.AfterFunc(time.Until(req.until), func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.pending == req {
			a.pending = nil
			a.logLocked("Pairing expired", "Request pairing again on the phone.", true)
			go p.answer(false)
		}
	})
}

// Accept only the precise connection and code that were on screen.
func (a *app) respond(req *request, yes bool) {
	a.mu.Lock()
	if req == nil || a.pending != req || time.Now().After(req.until) {
		a.mu.Unlock()
		return
	}
	p := req.peer
	a.pending = nil
	if yes {
		if err := a.me.save(pairing{p.id, p.name, p.pin, p.version}); err != nil {
			yes = false
			a.logLocked("Could not save pairing", err.Error(), true)
		} else {
			a.active = p
			for _, other := range a.links {
				if other != p {
					other.cancel()
					other.c.NetConn().Close()
				}
			}
			a.logLocked("Paired with "+p.name, "Ready for file transfers.", false)
		}
	} else {
		a.logLocked("Pairing declined", p.name, false)
	}
	a.mu.Unlock()
	if err := p.answer(yes); yes && err != nil {
		a.mu.Lock()
		if a.me.creds.Phone.Pin == p.pin && a.active == p {
			a.active = nil
			a.me.save(pairing{})
		}
		a.logLocked("Pairing interrupted", "Reconnect and try again.", true)
		a.mu.Unlock()
	}
}
func (a *app) forget(pin string) {
	a.mu.Lock()
	if pin == "" || a.me.creds.Phone.Pin != pin || a.sending != nil || a.receiving != nil {
		a.mu.Unlock()
		return
	}
	if err := a.me.save(pairing{}); err != nil {
		a.logLocked("Could not forget phone", err.Error(), true)
		a.mu.Unlock()
		return
	}
	p := a.active
	a.active = nil
	if p != nil {
		delete(a.links, p.id)
		p.cancel()
	}
	a.logLocked("Pairing removed", "", false)
	a.mu.Unlock()
	if p != nil {
		p.answer(false)
		p.c.NetConn().Close()
	}
}
func friendly(err error) string {
	if errors.Is(err, context.Canceled) {
		return "Transfer cancelled."
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "Connection closed early."
	}
	var n net.Error
	if errors.As(err, &n) && n.Timeout() {
		return "Timed out. Check Wi-Fi and firewall."
	}
	if strings.Contains(err.Error(), "connectex") {
		return "Check the IP and open KDE Connect."
	}
	return fmt.Sprint(err)
}
