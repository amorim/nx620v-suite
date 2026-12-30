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
	reGDPRBusy  = regexp.MustCompile(`var\s+isBusy\s*=\s*(\d+)`)

	errAuthRejected   = errors.New("senha de administrador (/superadmin) rejeitada pelo roteador")
	errSessionInUse   = errors.New("sessao web do roteador em uso")
)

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
		return "", errors.New("resposta GDPR cifrada invalida")
	}
	blk, _ := aes.NewCipher([]byte(g.key))
	cipher.NewCBCDecrypter(blk, []byte(g.iv)).CryptBlocks(b, b)
	pad := int(b[len(b)-1])
	if pad < 1 || pad > 16 {
		return "", errors.New("padding GDPR invalido")
	}
	for _, x := range b[len(b)-pad:] {
		if int(x) != pad {
			return "", errors.New("padding GDPR invalido")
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

func isGDPRSessionConflict(status int, body string) bool {
	if status == 415 {
		return true
	}
	low := strings.ToLower(body)
	return strings.Contains(low, "user account has logged in") || strings.Contains(low, "another user has logged in")
}

// wakeDropbearLAN enables local SSH (Dropbear) on the NX620v over LAN HTTP using
// HTTP/1.1 Keep-Alive on a single TCP connection, automatically retrying with
// force-logout if a stock web session is open, and logs out immediately after.
func wakeDropbearLAN(ctx context.Context, host, user, pass string, sshPort int) error {
	tr := &http.Transport{
		MaxIdleConns:        1,
		MaxIdleConnsPerHost: 1,
		IdleConnTimeout:     15 * time.Second,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{Timeout: 8 * time.Second, Transport: tr}
	baseURL := "http://" + host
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

	waitNotBusy := func() {
		for i := 0; i < 2; i++ {
			st, _, raw, err := doReq(http.MethodPost, "/cgi/getBusy", "", false)
			if err != nil || st != 200 || findSub(reGDPRBusy, raw) != "1" {
				return
			}
			time.Sleep(400 * time.Millisecond)
		}
	}

	tryForceLogout := func() {
		cookie, token = "", ""
		for _, ref := range []string{baseURL + "/superadmin", baseURL + "/"} {
			referer = ref
			_, _, _, _ = doReq(http.MethodPost, "/cgi/logout", "", false)
		}
		referer = baseURL + "/superadmin"
	}

	var crypt gdprCrypt
	loggedIn := false
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			tryForceLogout()
			time.Sleep(350 * time.Millisecond)
		}
		cookie, token = "", ""
		referer = baseURL + "/superadmin"

		stPage, _, page, err := doReq(http.MethodGet, "/superadmin", "", false)
		if err != nil {
			return fmt.Errorf("nao foi possivel acessar %s: %w", baseURL, err)
		}
		if isGDPRSessionConflict(stPage, page) {
			tryForceLogout()
			waitNotBusy()
		}

		st, _, parm, err := doReq(http.MethodPost, "/cgi/getGDPRParm", "", false)
		if err != nil {
			return fmt.Errorf("nao foi possivel acessar %s: %w", baseURL, err)
		}
		if isGDPRSessionConflict(st, parm) {
			tryForceLogout()
			waitNotBusy()
			st, _, parm, err = doReq(http.MethodPost, "/cgi/getGDPRParm", "", false)
			if err != nil {
				return fmt.Errorf("nao foi possivel acessar %s: %w", baseURL, err)
			}
			if isGDPRSessionConflict(st, parm) {
				referer = baseURL + "/"
				st, _, parm, err = doReq(http.MethodPost, "/cgi/getGDPRParm", "", false)
				referer = baseURL + "/superadmin"
				if err != nil {
					return fmt.Errorf("nao foi possivel acessar %s: %w", baseURL, err)
				}
			}
			if isGDPRSessionConflict(st, parm) {
				if attempt == 0 {
					continue
				}
				return fmt.Errorf("%w (faca logout na pagina http://%s e tente novamente)", errSessionInUse, host)
			}
		}
		if st != 200 {
			return fmt.Errorf("getGDPRParm retornou HTTP %d", st)
		}

		n, ok1 := new(big.Int).SetString(findSub(reGDPRNN, parm), 16)
		e, ok2 := new(big.Int).SetString(findSub(reGDPREE, parm), 16)
		seq, err := strconv.Atoi(findSub(reGDPRSeq, parm))
		if !ok1 || !ok2 || err != nil || n.Sign() <= 0 {
			return errors.New("parametros RSA GDPR ausentes")
		}

		waitNotBusy()
		h := md5.Sum([]byte(user + pass))
		crypt = gdprCrypt{n: n, e: e, seq: seq, key: randDigits16(), iv: randDigits16(), hash: hex.EncodeToString(h[:])}

		loginJSON, _ := json.Marshal(map[string]any{
			"data": map[string]string{
				"UserName": base64.StdEncoding.EncodeToString([]byte(user)),
				"Passwd":   base64.StdEncoding.EncodeToString([]byte(pass)),
				"Action":   "1",
				"stack":    "0,0,0,0,0,0",
				"pstack":   "0,0,0,0,0,0",
			},
			"operation": "cgi",
			"oid":       "/cgi/login",
		})
		st, hdr, reply, err := doReq(http.MethodPost, "/cgi_gdpr?9", crypt.encrypt(string(loginJSON), true), false)
		if err != nil {
			return fmt.Errorf("falha no login GDPR: %w", err)
		}
		if isGDPRSessionConflict(st, reply) {
			if attempt == 0 {
				continue
			}
			return fmt.Errorf("%w (faca logout na pagina http://%s e tente novamente)", errSessionInUse, host)
		}
		for _, v := range hdr.Values("Set-Cookie") {
			if strings.Contains(v, "JSESSIONID=") && !strings.Contains(strings.ToLower(v), "deleted") {
				cookie, _, _ = strings.Cut(v, ";")
				break
			}
		}
		if st != 200 || cookie == "" {
			return fmt.Errorf("%w (HTTP %d)", errAuthRejected, st)
		}

		stHome, _, home, err := doReq(http.MethodGet, "/superadmin", "", false)
		if err != nil {
			return fmt.Errorf("falha ao obter TokenID: %w", err)
		}
		if isGDPRSessionConflict(stHome, home) {
			cookie = ""
			if attempt == 0 {
				continue
			}
			return fmt.Errorf("%w (faca logout na pagina http://%s e tente novamente)", errSessionInUse, host)
		}
		token = findSub(reGDPRToken, home)
		if token == "" {
			return errors.New("TokenID ausente apos login")
		}
		loggedIn = true
		break
	}
	if !loggedIn {
		return fmt.Errorf("%w (faca logout na pagina http://%s e tente novamente)", errSessionInUse, host)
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
				return fmt.Errorf("DEV2_SSH_CFG recusado: %v", out["errorcode"])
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
		"localPort":       strconv.Itoa(sshPort),
		"sessionLifeTime": "7200",
	})
}
