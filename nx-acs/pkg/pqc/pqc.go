package pqc

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	HeaderSig   = "X-NX-MLDSA-Sig"
	HeaderTS    = "X-NX-Timestamp"
	HeaderNonce = "X-NX-Nonce"

	EnrollHPKEInfo = "nx-acs-enroll-hpke-mlkem768-x25519-v2"
	MaxSkew        = 20 * time.Second
	MaxReplayItems = 8192
)

// RandomBytes returns n cryptographically secure random bytes.
func RandomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func RandomHex(nBytes int) string { return hex.EncodeToString(RandomBytes(nBytes)) }

func RandomToken(nBytes int) string {
	return base64.RawURLEncoding.EncodeToString(RandomBytes(nBytes))
}

func SHA3Hex(data []byte) string {
	h := sha3.Sum256(data)
	return hex.EncodeToString(h[:])
}

func SHA256Hex(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// CertSHA256Hex returns the lowercase hex SHA-256 fingerprint of the first PEM certificate block.
func CertSHA256Hex(certPEM []byte) (string, error) {
	blk, _ := pem.Decode(certPEM)
	if blk == nil || len(blk.Bytes) == 0 {
		return "", errors.New("invalid certificate PEM")
	}
	return SHA256Hex(blk.Bytes), nil
}

// HashAudit computes the next SHA3-256 link in the tamper-evident audit chain.
func HashAudit(prevHash, uid, event, status, detail, ts string) string {
	payload := strings.Join([]string{prevHash, uid, event, status, detail, ts}, "|")
	return SHA3Hex([]byte(payload))
}

// --- Post-Quantum mTLS 1.3 (X25519MLKEM768 + SecP384r1MLKEM1024) ---

var pqCurves = []tls.CurveID{
	tls.X25519MLKEM768,
	tls.SecP384r1MLKEM1024,
}

func ServerMTLSConfig(certPEM, keyPEM, caPEM []byte) (*tls.Config, error) {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("load server cert: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("invalid CA PEM")
	}
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: pqCurves,
		Certificates:     []tls.Certificate{cert},
		ClientCAs:        pool,
		ClientAuth:       tls.RequireAndVerifyClientCert,
	}, nil
}

func ServerPublicTLSConfig(certPEM, keyPEM []byte) (*tls.Config, error) {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("load public tls cert: %w", err)
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		// Prefer hybrid PQC curves (Chrome/Go/modern Android); allow classical TLS 1.3 fallback
		// because the enrollment payload itself is unconditionally sealed with HPKE ML-KEM-768+X25519.
		CurvePreferences: []tls.CurveID{
			tls.X25519MLKEM768,
			tls.SecP384r1MLKEM1024,
			tls.X25519,
			tls.CurveP384,
		},
		Certificates: []tls.Certificate{cert},
	}, nil
}

func ClientMTLSConfig(certPEM, keyPEM, caPEM []byte, serverName string) (*tls.Config, error) {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("load client cert: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("invalid CA PEM")
	}
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: pqCurves,
		Certificates:     []tls.Certificate{cert},
		RootCAs:          pool,
		ServerName:       serverName,
	}, nil
}

// GenerateInternalPKI creates an ECDSA P-384 internal CA and leaf certs for nx-core and nx-edge.
func GenerateInternalPKI(coreIPs, edgeIPs []string) (caCert, coreCert, coreKey, edgeCert, edgeKey []byte, err error) {
	caPriv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	now := time.Now().UTC()
	caTmpl := &x509.Certificate{
		SerialNumber:          newSerial(),
		Subject:               pkix.Name{CommonName: "nx-acs-internal-ca"},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caPriv.PublicKey, caPriv)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	caCert = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	caParsed, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}

	makeLeaf := func(cn string, dnsNames, ipStrs []string) ([]byte, []byte, error) {
		priv, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		var ips []net.IP
		for _, s := range ipStrs {
			if ip := net.ParseIP(strings.TrimSpace(s)); ip != nil {
				ips = append(ips, ip)
			}
		}
		tmpl := &x509.Certificate{
			SerialNumber: newSerial(),
			Subject:      pkix.Name{CommonName: cn},
			DNSNames:     dnsNames,
			IPAddresses:  ips,
			NotBefore:    now.Add(-5 * time.Minute),
			NotAfter:     now.Add(5 * 365 * 24 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, caParsed, &priv.PublicKey, caPriv)
		if err != nil {
			return nil, nil, err
		}
		keyDER, err := x509.MarshalECPrivateKey(priv)
		if err != nil {
			return nil, nil, err
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
			pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), nil
	}

	coreCert, coreKey, err = makeLeaf("nx-core.internal", []string{"nx-core.internal", "localhost"}, append([]string{"127.0.0.1"}, coreIPs...))
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	edgeCert, edgeKey, err = makeLeaf("nx-edge.internal", []string{"nx-edge.internal", "localhost"}, append([]string{"127.0.0.1"}, edgeIPs...))
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	return caCert, coreCert, coreKey, edgeCert, edgeKey, nil
}

func newSerial() *big.Int {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		panic(err)
	}
	return n
}

// --- Post-Quantum ML-DSA-65 (FIPS 204) Request Signing + Replay Guard ---

func GenerateMLDSAKeyPair() (privSeed []byte, pubBytes []byte, err error) {
	sk, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, nil, err
	}
	return sk.Bytes(), sk.PublicKey().Bytes(), nil
}

func LoadMLDSAPrivateKey(path string) (*mldsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("decode mldsa priv %s: %w", path, err)
	}
	defer clear(seed)
	return mldsa.NewPrivateKey(mldsa.MLDSA65(), seed)
}

func LoadMLDSAPublicKey(path string) (*mldsa.PublicKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("decode mldsa pub %s: %w", path, err)
	}
	return mldsa.NewPublicKey(mldsa.MLDSA65(), pub)
}

func signingMessage(method, pathWithQuery, ts, nonce string, body []byte) []byte {
	bodyHash := SHA3Hex(body)
	return []byte(strings.Join([]string{"NX-PQC-V2", method, pathWithQuery, ts, nonce, bodyHash}, "\n"))
}

func SignRequest(sk *mldsa.PrivateKey, req *http.Request, body []byte) error {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := RandomHex(16)
	msg := signingMessage(req.Method, req.URL.RequestURI(), ts, nonce, body)
	sig, err := sk.Sign(nil, msg, nil)
	if err != nil {
		return err
	}
	req.Header.Set(HeaderTS, ts)
	req.Header.Set(HeaderNonce, nonce)
	req.Header.Set(HeaderSig, base64.RawURLEncoding.EncodeToString(sig))
	return nil
}

func SignBytes(sk *mldsa.PrivateKey, domain string, data []byte) (string, error) {
	msg := append([]byte(domain+"\n"), data...)
	sig, err := sk.Sign(nil, msg, nil)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sig), nil
}

func VerifyBytes(pk *mldsa.PublicKey, domain string, data []byte, sigB64 string) error {
	sig, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(sigB64))
	if err != nil {
		return fmt.Errorf("invalid signature encoding: %w", err)
	}
	msg := append([]byte(domain+"\n"), data...)
	return mldsa.Verify(pk, msg, sig, nil)
}

// ReplayGuard prevents replay attacks on signed RPCs with bounded memory.
type ReplayGuard struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func NewReplayGuard() *ReplayGuard {
	return &ReplayGuard{seen: make(map[string]time.Time, 256)}
}

func (g *ReplayGuard) CheckAndStore(nonce string, now time.Time) bool {
	if len(nonce) < 16 || len(nonce) > 64 {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if exp, exists := g.seen[nonce]; exists && now.Before(exp) {
		return false
	}
	if len(g.seen) >= MaxReplayItems {
		for k, exp := range g.seen {
			if now.After(exp) {
				delete(g.seen, k)
			}
		}
		if len(g.seen) >= MaxReplayItems {
			// Hard cap defense against memory exhaustion under flood
			clear(g.seen)
		}
	}
	g.seen[nonce] = now.Add(2 * MaxSkew)
	return true
}

func VerifySignedRequest(pk *mldsa.PublicKey, rg *ReplayGuard, req *http.Request, body []byte) error {
	tsStr := strings.TrimSpace(req.Header.Get(HeaderTS))
	nonce := strings.TrimSpace(req.Header.Get(HeaderNonce))
	sigB64 := strings.TrimSpace(req.Header.Get(HeaderSig))
	if tsStr == "" || nonce == "" || sigB64 == "" {
		return errors.New("missing PQC authentication headers")
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return errors.New("invalid timestamp")
	}
	now := time.Now()
	diff := now.Sub(time.Unix(ts, 0))
	if diff < -MaxSkew || diff > MaxSkew {
		return errors.New("request timestamp outside allowed skew window")
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return errors.New("invalid signature base64")
	}
	msg := signingMessage(req.Method, req.URL.RequestURI(), tsStr, nonce, body)
	if err := mldsa.Verify(pk, msg, sig, nil); err != nil {
		return errors.New("ML-DSA signature verification failed")
	}
	if rg != nil && !rg.CheckAndStore(nonce, now) {
		return errors.New("replayed nonce rejected")
	}
	return nil
}

// --- Post-Quantum Hybrid HPKE (RFC 9180: ML-KEM-768 + X25519 + HKDF-SHA256 + AES-256-GCM) ---

func GenerateHPKEKeyPair() (privBytes []byte, pubBytes []byte, err error) {
	sk, err := hpke.MLKEM768X25519().GenerateKey()
	if err != nil {
		return nil, nil, err
	}
	sb, err := sk.Bytes()
	if err != nil {
		return nil, nil, err
	}
	return sb, sk.PublicKey().Bytes(), nil
}

func LoadHPKEPrivateKey(path string) (hpke.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	kb, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("decode hpke priv: %w", err)
	}
	defer clear(kb)
	return hpke.MLKEM768X25519().NewPrivateKey(kb)
}

func SealEnrollment(pubBytes, plaintext []byte) ([]byte, error) {
	pk, err := hpke.MLKEM768X25519().NewPublicKey(pubBytes)
	if err != nil {
		return nil, fmt.Errorf("invalid HPKE pubkey: %w", err)
	}
	return hpke.Seal(pk, hpke.HKDFSHA256(), hpke.AES256GCM(), []byte(EnrollHPKEInfo), plaintext)
}

func OpenEnrollment(sk hpke.PrivateKey, ciphertext []byte) ([]byte, error) {
	return hpke.Open(sk, hpke.HKDFSHA256(), hpke.AES256GCM(), []byte(EnrollHPKEInfo), ciphertext)
}

// --- Vault Envelope Encryption (KEK 256-bit + per-device DEK 256-bit + AES-256-GCM + AAD) ---

type Vault struct {
	kek []byte
}

func LoadVault(kekPath string) (*Vault, error) {
	raw, err := os.ReadFile(kekPath)
	if err != nil {
		return nil, fmt.Errorf("read KEK %s: %w", kekPath, err)
	}
	s := strings.TrimSpace(string(raw))
	clear(raw)
	kek, err := hex.DecodeString(s)
	if err != nil || len(kek) != 32 {
		return nil, errors.New("KEK must be 64 hex chars (256-bit key)")
	}
	return &Vault{kek: kek}, nil
}

func NewVaultFromKey(kek []byte) (*Vault, error) {
	if len(kek) != 32 {
		return nil, errors.New("KEK must be 32 bytes")
	}
	cp := append([]byte(nil), kek...)
	return &Vault{kek: cp}, nil
}

type sealedSecret struct {
	V         int    `json:"v"`
	DEKNonce  string `json:"dn"`
	WrappedDK string `json:"wd"`
	DataNonce string `json:"sn"`
	Cipher    string `json:"ct"`
}

func gcmSeal(key, nonce, plaintext, aad []byte) ([]byte, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	return aead.Seal(nil, nonce, plaintext, aad), nil
}

func gcmOpen(key, nonce, ciphertext, aad []byte) ([]byte, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, nonce, ciphertext, aad)
}

// SealSecret wraps plaintext with a fresh random 256-bit DEK and wraps DEK under KEK, both bound to AAD.
func (v *Vault) SealSecret(plaintext []byte, aad string) (string, error) {
	dek := RandomBytes(32)
	defer clear(dek)
	dn := RandomBytes(12)
	sn := RandomBytes(12)
	aadBytes := []byte("nx-core-vault-v2|" + aad)

	wrappedDEK, err := gcmSeal(v.kek, dn, dek, aadBytes)
	if err != nil {
		return "", err
	}
	ct, err := gcmSeal(dek, sn, plaintext, aadBytes)
	if err != nil {
		return "", err
	}
	env := sealedSecret{
		V:         2,
		DEKNonce:  base64.RawURLEncoding.EncodeToString(dn),
		WrappedDK: base64.RawURLEncoding.EncodeToString(wrappedDEK),
		DataNonce: base64.RawURLEncoding.EncodeToString(sn),
		Cipher:    base64.RawURLEncoding.EncodeToString(ct),
	}
	b, err := json.Marshal(env)
	return string(b), err
}

// OpenSecret decrypts a sealed secret verifying AAD binding; caller must clear() returned slice.
func (v *Vault) OpenSecret(encoded, aad string) ([]byte, error) {
	var env sealedSecret
	if err := json.Unmarshal([]byte(encoded), &env); err != nil || env.V != 2 {
		return nil, errors.New("invalid sealed vault blob")
	}
	dn, err := base64.RawURLEncoding.DecodeString(env.DEKNonce)
	if err != nil {
		return nil, err
	}
	wd, err := base64.RawURLEncoding.DecodeString(env.WrappedDK)
	if err != nil {
		return nil, err
	}
	sn, err := base64.RawURLEncoding.DecodeString(env.DataNonce)
	if err != nil {
		return nil, err
	}
	ct, err := base64.RawURLEncoding.DecodeString(env.Cipher)
	if err != nil {
		return nil, err
	}
	aadBytes := []byte("nx-core-vault-v2|" + aad)
	dek, err := gcmOpen(v.kek, dn, wd, aadBytes)
	if err != nil {
		return nil, errors.New("vault DEK unwrap failed (KEK or AAD mismatch)")
	}
	defer clear(dek)
	return gcmOpen(dek, sn, ct, aadBytes)
}

// ConstantTimeHashMatch compares a secret against its expected SHA3-256 hex digest.
func ConstantTimeHashMatch(secret, expectedHex string) bool {
	got := SHA3Hex([]byte(secret))
	return subtle.ConstantTimeCompare([]byte(got), []byte(strings.ToLower(strings.TrimSpace(expectedHex)))) == 1
}

// DecodeStrictJSON enforces strict JSON decoding with unknown-field rejection and size limit.
func DecodeStrictJSON(r io.Reader, maxBytes int64, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > maxBytes {
		return errors.New("request body too large")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("trailing garbage after JSON object")
	}
	return nil
}

func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp." + RandomHex(4)
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
