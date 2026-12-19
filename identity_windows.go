package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unsafe"
)

// The Windows user owns a single identity and at most one paired peer.
// Store them together so a pin can never silently migrate to a new key.
type pairing struct {
	ID, Name, Pin string
	Version       int
}
type credentials struct {
	ID        string
	Cert, Key []byte
	Phone     pairing
}
type identity struct {
	path  string
	creds credentials
	cert  tls.Certificate
	name  string
}

var crypt = syscall.NewLazyDLL("crypt32.dll")
var protect = crypt.NewProc("CryptProtectData")
var unprotect = crypt.NewProc("CryptUnprotectData")

// DPAPI with CRYPTPROTECT_UI_FORBIDDEN and current-user scope.
func dpapi(p *syscall.LazyProc, b []byte) ([]byte, error) {
	type blob struct {
		Size uint32
		Data *byte
	}
	if len(b) == 0 {
		return nil, errors.New("empty identity file")
	}
	in := blob{uint32(len(b)), &b[0]}
	var out blob
	ok, _, err := p.Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(b)
	if ok == 0 {
		return nil, err
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(out.Data)))
	return bytes.Clone(unsafe.Slice(out.Data, out.Size)), nil
}

func (i *identity) save(phone pairing) error {
	c := i.creds
	c.Phone = phone
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	b, err = dpapi(protect, b)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(i.path), "identity-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	ce := tmp.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	if err = os.Rename(tmp.Name(), i.path); err != nil {
		return err
	}
	i.creds.Phone = phone
	return nil
}

func newIdentity(dir string) (*identity, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	i := &identity{path: filepath.Join(dir, "device.dat"), name: label(host)}
	if i.name == "" {
		i.name = "PocketDrop"
	}
	b, err := os.ReadFile(i.path)
	if os.IsNotExist(err) {
		var id [16]byte
		rand.Read(id[:])
		i.creds.ID = hex.EncodeToString(id[:])
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, err
		}
		tmpl := &x509.Certificate{
			SerialNumber: new(big.Int).SetBytes(id[:]),
			Subject:      pkix.Name{CommonName: i.creds.ID, Organization: []string{"KDE"}, OrganizationalUnit: []string{"KDE Connect"}},
			NotBefore:    time.Now().AddDate(-1, 0, 0), NotAfter: time.Now().AddDate(10, 0, 0),
			KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		}
		i.creds.Cert, err = x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		if err != nil {
			return nil, err
		}
		i.creds.Key = x509.MarshalPKCS1PrivateKey(key)
		if err = i.save(pairing{}); err != nil {
			return nil, err
		}
	} else {
		if err != nil {
			return nil, err
		}
		b, err = dpapi(unprotect, b)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &i.creds); err != nil {
			return nil, err
		}
	}
	k, err := x509.ParsePKCS1PrivateKey(i.creds.Key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(i.creds.Cert)
	if err != nil {
		return nil, err
	}
	if leaf.Subject.CommonName != i.creds.ID || !k.PublicKey.Equal(leaf.PublicKey) {
		return nil, errors.New("invalid local identity")
	}
	i.cert = tls.Certificate{Certificate: [][]byte{i.creds.Cert}, PrivateKey: k, Leaf: leaf}
	return i, nil
}

func label(s string) string {
	var out []rune
	for _, r := range s {
		if unicode.IsPrint(r) && !strings.ContainsRune("\"',;:.!?()[]<>", r) {
			out = append(out, r)
		}
		if len(out) == 32 {
			break
		}
	}
	return strings.TrimSpace(string(out))
}

func fingerprint(c *x509.Certificate) string { return fmt.Sprintf("%x", sha256.Sum256(c.Raw)) }

// KDE Connect orders the DER-encoded public keys in descending unsigned byte order.
func pairCode(a, b *x509.Certificate, ts int64) string {
	x, y := a.RawSubjectPublicKeyInfo, b.RawSubjectPublicKeyInfo
	if bytes.Compare(x, y) < 0 {
		x, y = y, x
	}
	h := sha256.New()
	h.Write(x)
	h.Write(y)
	if ts != 0 {
		h.Write([]byte(strconv.FormatInt(ts, 10)))
	}
	return fmt.Sprintf("%X", h.Sum(nil)[:4])
}

// These are mutually authenticated, self-signed device certificates. Before
// pairing we can only check the device ID. No file operations are enabled
// until the user verifies the short code and we store the exact certificate.
func (i *identity) tlsConfig(id, pin string) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{i.cert}, ClientAuth: tls.RequireAnyClientCert,
		GetClientCertificate:   func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &i.cert, nil },
		InsecureSkipVerify:     true, // CA verification is replaced by the checks below.
		SessionTicketsDisabled: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			if len(s.PeerCertificates) == 0 {
				return errors.New("missing phone certificate")
			}
			leaf := s.PeerCertificates[0]
			if !validID(leaf.Subject.CommonName) || (id != "" && leaf.Subject.CommonName != id) {
				return errors.New("device ID does not match certificate")
			}
			if time.Now().Before(leaf.NotBefore) || time.Now().After(leaf.NotAfter) {
				return errors.New("check date and time on both devices")
			}
			if pin != "" && fingerprint(leaf) != pin {
				return errors.New("the paired phone's certificate changed")
			}
			return nil
		},
	}
}
