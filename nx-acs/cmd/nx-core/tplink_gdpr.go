package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	reGDPRNN    = regexp.MustCompile(`var\s+nn\s*=\s*"([^"]+)"`)
	reGDPREE    = regexp.MustCompile(`var\s+ee\s*=\s*"([^"]+)"`)
	reGDPRSeq   = regexp.MustCompile(`var\s+seq\s*=\s*"([^"]+)"`)
	reGDPRToken = regexp.MustCompile(`var\s+token\s*=\s*"([^"]+)"`)
)

var errGDPRAuthRejected = errors.New("gdpr login rejected")

type gdprCrypt struct {
	n, e    *big.Int
	seq     int
	key, iv string
	hash    string
}

func (g *gdprCrypt) sign(text string) string {
	var o strings.Builder
	for i := 0; i < len(text); i += 64 {
		chunk := make([]byte, 64)
		copy(chunk, text[i:])
		fmt.Fprintf(&o, "%0128x", new(big.Int).Exp(new(big.Int).SetBytes(chunk), g.e, g.n))
	}
	return o.String()
}

func (g *gdprCrypt) encrypt(plain string, login bool) string {
	pad := 16 - len(plain)%16
	b := make([]byte, len(plain)+pad)
	copy(b, plain)
	for i := len(plain); i < len(b); i++ {
		b[i] = byte(pad)
	}
	blk, _ := aes.NewCipher([]byte(g.key))
	cipher.NewCBCEncrypter(blk, []byte(g.iv)).CryptBlocks(b, b)
	data := base64.StdEncoding.EncodeToString(b)
	sig := fmt.Sprintf("h=%s&s=%d", g.hash, g.seq+len(data))
	if login {
		sig = fmt.Sprintf("key=%s&iv=%s&", g.key, g.iv) + sig
	}
	return "sign=" + g.sign(sig) + "\r\ndata=" + data + "\r\n"
}

func (g *gdprCrypt) decrypt(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil
	}
	b, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(b) == 0 || len(b)%16 != 0 {
		return "", errors.New("invalid encrypted GDPR reply")
	}
	blk, _ := aes.NewCipher([]byte(g.key))
	cipher.NewCBCEncrypter(blk, []byte(g.iv))
	cipher.NewCBCDecrypter(blk, []byte(g.iv)).CryptBlocks(b, b)
	pad := int(b[len(b)-1])
	if pad < 1 || pad > 16 {
		return "", errors.New("invalid GDPR padding")
	}
	for _, x := range b[len(b)-pad:] {
		if int(x) != pad {
			return "", errors.New("invalid GDPR padding")
		}
	}
	return string(b[:len(b)-pad]), nil
}

func randDigits16() string {
	b := make([]byte, 16)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(10))
		b[i] = '0' + byte(n.Int64())
	}
	return string(b)
}

func findSub(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); len(m) > 1 {
		return m[1]
	}
	return ""
}

// wakeDropbearViaEdge logs into the NX620v GDPR HTTP API through nx-edge's scoped mTLS tunnel
// and wakes dropbear cleanly (still restricted strictly to dev.MgmtIP/32).
// Uses HTTP/1.1 Keep-Alive over a single TCP connection and skips the redundant 82 KB pre-login
// HTML fetch to minimize both cold-boot latency and cloud egress bytes.
func wakeDropbearViaEdge(ctx context.Context, dialFn func(context.Context, string, int) (net.Conn, error), dev *Device, sshPass []byte) error {
	tr := &http.Transport{
		DialContext: func(c context.Context, _, _ string) (net.Conn, error) {
			return dialFn(c, dev.UID, 80)
		},
		MaxIdleConns:        1,
		MaxIdleConnsPerHost: 1,
		IdleConnTimeout:     15 * time.Second,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: tr,
	}

	baseURL := "http://" + dev.RouterLanIP
	referer := baseURL + "/superadmin"
	cookie := ""
	token := ""

	doReq := func(method, path, body string, closeConn bool) (int, http.Header, string, error) {
		var rd io.Reader
		if method == http.MethodPost {
			rd = strings.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, baseURL+path, rd)
		if err != nil {
			return 0, nil, "", err
		}
		req.Header.Set("Referer", referer)
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		if token != "" {
			req.Header.Set("TokenID", token)
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "text/plain")
		}
		if closeConn {
			req.Close = true
			req.Header.Set("Connection", "close")
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, "", err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, resp.Header, string(raw), err
	}

	st, _, parm, err := doReq(http.MethodPost, "/cgi/getGDPRParm", "", false)
	if err != nil {
		return fmt.Errorf("gdpr getGDPRParm: %w", err)
	}
	if st == 415 || strings.Contains(strings.ToLower(parm), "user account has logged in") {
		return errors.New("router web UI session currently in use")
	}
	if st != 200 {
		return fmt.Errorf("gdpr getGDPRParm HTTP %d", st)
	}
	n, ok1 := new(big.Int).SetString(findSub(reGDPRNN, parm), 16)
	e, ok2 := new(big.Int).SetString(findSub(reGDPREE, parm), 16)
	seq, err := strconv.Atoi(findSub(reGDPRSeq, parm))
	if !ok1 || !ok2 || err != nil || n.Sign() <= 0 {
		return errors.New("gdpr RSA parameters missing")
	}
	h := md5.Sum(append([]byte(dev.SSHUser), sshPass...))
	crypt := gdprCrypt{n: n, e: e, seq: seq, key: randDigits16(), iv: randDigits16(), hash: hex.EncodeToString(h[:])}

	loginObj := map[string]any{
		"data": map[string]string{
			"UserName": base64.StdEncoding.EncodeToString([]byte(dev.SSHUser)),
			"Passwd":   base64.StdEncoding.EncodeToString(sshPass),
			"Action":   "1",
			"stack":    "0,0,0,0,0,0",
			"pstack":   "0,0,0,0,0,0",
		},
		"operation": "cgi",
		"oid":       "/cgi/login",
	}
	loginJSON, _ := json.Marshal(loginObj)
	st, hdr, reply, err := doReq(http.MethodPost, "/cgi_gdpr?9", crypt.encrypt(string(loginJSON), true), false)
	clear(loginJSON)
	if err != nil {
		return fmt.Errorf("gdpr login failed: %w", err)
	}
	if st == 415 || strings.Contains(strings.ToLower(reply), "user account has logged in") {
		return errors.New("router web UI session currently in use")
	}
	for _, v := range hdr.Values("Set-Cookie") {
		if strings.Contains(v, "JSESSIONID=") && !strings.Contains(strings.ToLower(v), "deleted") {
			cookie, _, _ = strings.Cut(v, ";")
			break
		}
	}
	if st != 200 || cookie == "" {
		return fmt.Errorf("%w (HTTP %d)", errGDPRAuthRejected, st)
	}

	defer func() {
		if cookie != "" && token != "" {
			lo, _ := json.Marshal(map[string]any{
				"data":      map[string]string{"stack": "0,0,0,0,0,0", "pstack": "0,0,0,0,0,0"},
				"operation": "cgi",
				"oid":       "/cgi/logout",
			})
			_, _, _, _ = doReq(http.MethodPost, "/cgi_gdpr?9", crypt.encrypt(string(lo)+"\r\n", false), true)
		}
	}()

	_, _, home, err := doReq(http.MethodGet, "/superadmin", "", false)
	if err != nil {
		return fmt.Errorf("gdpr fetch token: %w", err)
	}
	token = findSub(reGDPRToken, home)
	if token == "" {
		return errors.New("gdpr TokenID missing after login")
	}
	referer = baseURL + "/"

	dmSet := func(data map[string]string) error {
		data["stack"] = "0,0,0,0,0,0"
		data["pstack"] = "0,0,0,0,0,0"
		reqBytes, _ := json.Marshal(map[string]any{
			"data":      data,
			"operation": "so",
			"oid":       "DEV2_SSH_CFG",
		})
		st, _, raw, err := doReq(http.MethodPost, "/cgi_gdpr?9", crypt.encrypt(string(reqBytes)+"\r\n", false), false)
		if err != nil || st != 200 {
			return fmt.Errorf("DEV2_SSH_CFG HTTP %d: %v", st, err)
		}
		dec, err := crypt.decrypt(raw)
		if err != nil {
			return err
		}
		var out map[string]any
		if json.Unmarshal([]byte(dec), &out) == nil {
			if ok, has := out["success"].(bool); has && !ok {
				return fmt.Errorf("DEV2_SSH_CFG rejected: %v", out["errorcode"])
			}
		}
		return nil
	}

	if err := dmSet(map[string]string{"localEnabled": "0"}); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond)
	return dmSet(map[string]string{
		"localEnabled":    "1",
		"remoteEnabled":   "1",
		"remoteAll":       "0",
		"remoteHost":      dev.MgmtIP + "/32",
		"remotePort":      "22",
		"sessionLifeTime": "0",
	})
}
