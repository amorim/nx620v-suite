package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type TLSInfo struct {
	Enabled     bool     `json:"enabled"`
	CertPath    string   `json:"-"`
	CertPEM     []byte   `json:"-"`
	Fingerprint string   `json:"sha256_fingerprint"`
	SPKIPinB64  string   `json:"spki_sha256_b64"`
	SANs        []string `json:"sans"`
	NotAfter    string   `json:"not_after"`
}

func ensureTLS(baseDir string, extraIPs []string) (*tls.Config, TLSInfo, error) {
	tlsDir := filepath.Join(baseDir, "tls")
	certPath := filepath.Join(tlsDir, "cert.pem")
	keyPath := filepath.Join(tlsDir, "key.pem")

	wantIPs := collectCertIPs(extraIPs)
	if cert, info, ok := loadValidCert(certPath, keyPath, wantIPs); ok {
		return makeServerTLSConfig(cert), info, nil
	}

	cert, info, err := generateSelfSignedCert(tlsDir, certPath, keyPath, wantIPs)
	if err != nil {
		return nil, TLSInfo{}, err
	}
	return makeServerTLSConfig(cert), info, nil
}

func collectCertIPs(extraIPs []string) []net.IP {
	seen := map[string]bool{}
	var out []net.IP
	add := func(s string) {
		ip := net.ParseIP(strings.TrimSpace(s))
		if ip == nil {
			return
		}
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		k := ip.String()
		if !seen[k] {
			seen[k] = true
			out = append(out, ip)
		}
	}
	add("127.0.0.1")
	add("192.168.1.1")
	for _, s := range extraIPs {
		add(s)
	}
	return out
}

func makeServerTLSConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		CurvePreferences: []tls.CurveID{
			tls.X25519MLKEM768,
			tls.X25519,
			tls.CurveP256,
		},
	}
}

func certToInfo(leaf *x509.Certificate, certPath string, certPEM []byte) TLSInfo {
	fp := sha256.Sum256(leaf.Raw)
	fpParts := make([]string, len(fp))
	for i, b := range fp {
		fpParts[i] = strings.ToUpper(hex.EncodeToString([]byte{b}))
	}
	spkiHash := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	sans := make([]string, 0, len(leaf.IPAddresses)+len(leaf.DNSNames))
	for _, ip := range leaf.IPAddresses {
		sans = append(sans, ip.String())
	}
	sans = append(sans, leaf.DNSNames...)
	return TLSInfo{
		Enabled:     true,
		CertPath:    certPath,
		CertPEM:     certPEM,
		Fingerprint: strings.Join(fpParts, ":"),
		SPKIPinB64:  base64.StdEncoding.EncodeToString(spkiHash[:]),
		SANs:        sans,
		NotAfter:    leaf.NotAfter.UTC().Format(time.RFC3339),
	}
}

func loadValidCert(certPath, keyPath string, wantIPs []net.IP) (tls.Certificate, TLSInfo, bool) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return tls.Certificate{}, TLSInfo{}, false
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return tls.Certificate{}, TLSInfo{}, false
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil || len(cert.Certificate) == 0 {
		return tls.Certificate{}, TLSInfo{}, false
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return tls.Certificate{}, TLSInfo{}, false
	}
	now := time.Now()
	if now.After(leaf.NotAfter.Add(-30 * 24 * time.Hour)) {
		return tls.Certificate{}, TLSInfo{}, false
	}
	have := make([]string, 0, len(leaf.IPAddresses))
	for _, ip := range leaf.IPAddresses {
		have = append(have, ip.String())
	}
	for _, want := range wantIPs {
		if !slices.Contains(have, want.String()) {
			return tls.Certificate{}, TLSInfo{}, false
		}
	}
	return cert, certToInfo(leaf, certPath, certPEM), true
}

func generateSelfSignedCert(tlsDir, certPath, keyPath string, ips []net.IP) (tls.Certificate, TLSInfo, error) {
	if err := os.MkdirAll(tlsDir, 0o700); err != nil {
		return tls.Certificate{}, TLSInfo{}, err
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, TLSInfo{}, err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, TLSInfo{}, err
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "NX620v Router Suite",
			Organization: []string{"nx-router"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           ips,
		DNSNames:              []string{"nx620v.local", "nx-router.local", "localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, TLSInfo{}, err
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return tls.Certificate{}, TLSInfo{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	if err := writeAtomic(certPath, certPEM, 0o644); err != nil {
		return tls.Certificate{}, TLSInfo{}, err
	}
	if err := writeAtomic(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, TLSInfo{}, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, TLSInfo{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, TLSInfo{}, err
	}
	return cert, certToInfo(leaf, certPath, certPEM), nil
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	t, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := t.Name()
	defer os.Remove(tmpName)
	if _, err := t.Write(data); err != nil {
		t.Close()
		return err
	}
	if err := t.Chmod(perm); err != nil {
		t.Close()
		return err
	}
	if err := t.Sync(); err != nil {
		t.Close()
		return err
	}
	if err := t.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// dualListener multiplexes HTTPS (TLS ClientHello 0x16) and HTTP on a single port
// without head-of-line blocking slow TCP clients.
type dualListener struct {
	base   net.Listener
	tlsCfg *tls.Config
	ch     chan net.Conn
	sem    chan struct{}
	done   chan struct{}
	once   sync.Once
}

func newDualListener(base net.Listener, tlsCfg *tls.Config) *dualListener {
	dl := &dualListener{
		base:   base,
		tlsCfg: tlsCfg,
		ch:     make(chan net.Conn, 32),
		sem:    make(chan struct{}, 64),
		done:   make(chan struct{}),
	}
	go dl.loop()
	return dl
}

func (dl *dualListener) loop() {
	defer dl.closeDone()
	for {
		c, err := dl.base.Accept()
		if err != nil {
			return
		}
		select {
		case dl.sem <- struct{}{}:
		default:
			c.Close()
			continue
		}
		go func(raw net.Conn) {
			defer func() { <-dl.sem }()
			_ = raw.SetReadDeadline(time.Now().Add(3 * time.Second))
			br := bufio.NewReaderSize(raw, 16)
			b, err := br.Peek(1)
			_ = raw.SetReadDeadline(time.Time{})
			if err != nil {
				raw.Close()
				return
			}
			pc := &peekConn{Conn: raw, br: br}
			var out net.Conn = pc
			if len(b) == 1 && b[0] == 0x16 && dl.tlsCfg != nil {
				out = tls.Server(pc, dl.tlsCfg)
			}
			select {
			case dl.ch <- out:
			case <-dl.done:
				out.Close()
			}
		}(c)
	}
}

func (dl *dualListener) closeDone() {
	dl.once.Do(func() { close(dl.done) })
}

func (dl *dualListener) Accept() (net.Conn, error) {
	select {
	case c := <-dl.ch:
		return c, nil
	case <-dl.done:
		return nil, net.ErrClosed
	}
}

func (dl *dualListener) Close() error {
	dl.closeDone()
	return dl.base.Close()
}

func (dl *dualListener) Addr() net.Addr { return dl.base.Addr() }

type peekConn struct {
	net.Conn
	br *bufio.Reader
}

func (p *peekConn) Read(b []byte) (int, error) { return p.br.Read(b) }

func isLoopbackAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	return ip != nil && ip.IsLoopback()
}

func formatCertSummary(info TLSInfo) string {
	if !info.Enabled {
		return "disabled"
	}
	if len(info.Fingerprint) > 23 {
		return fmt.Sprintf("ECDSA-P256 sha256=%s...", info.Fingerprint[:23])
	}
	return info.Fingerprint
}

var errInvalidCert = errors.New("certificado TLS inválido")
