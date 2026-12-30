package main

import (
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
	"sync"
	"time"
)

// dmFunc faz uma chamada TR-181 dentro de uma sessao ja aberta.
type dmFunc func(oid, op string, f Fields) (M, error)

// DataModel e a API de configuracao da TP-Link, a mesma da pagina /superadmin.
type DataModel interface {
	DM(oid, op string, f Fields) (M, error)
	Session(func(dm dmFunc)) // encerra a sessao web ao sair
}

// ForceDataModel estende DataModel permitindo testar uma senha especifica e forcar
// logout de sessoes presas na interface web stock (usado no fluxo de enroll).
type ForceDataModel interface {
	SessionWithOptions(passOverride string, force bool, fn func(dm dmFunc))
}

type TPLink struct {
	creds func() (host, pass string)
	http  http.Client

	mu            sync.Mutex
	host, page    string
	referer       string
	cookie, token string
	crypt         gdprCrypt
	badPass       string // senha recusada: nao insiste, para nao bloquear a conta
	badUntil      time.Time
	badErr        error
}

const adminUser = "admin"

func NewTPLink(creds func() (string, string)) *TPLink {
	return &TPLink{creds: creds, http: http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}}
}

// gdprCrypt reproduz a cifra da pagina: AES-128-CBC no corpo e RSA-512 sem preenchimento na assinatura.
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
	b := append([]byte(plain), strings.Repeat(string(rune(pad)), pad)...)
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
		return "", errors.New("resposta cifrada inválida")
	}
	blk, _ := aes.NewCipher([]byte(g.key))
	cipher.NewCBCDecrypter(blk, []byte(g.iv)).CryptBlocks(b, b)
	pad := int(b[len(b)-1])
	if pad < 1 || pad > 16 {
		return "", errors.New("preenchimento inválido na resposta")
	}
	for _, x := range b[len(b)-pad:] {
		if int(x) != pad {
			return "", errors.New("preenchimento inválido na resposta")
		}
	}
	return strings.ToValidUTF8(string(b[:len(b)-pad]), "\uFFFD"), nil
}

// newDigits sorteia a chave e o vetor de cada sessao, como a pagina faz.
var newDigits = func() string {
	b := make([]byte, 16)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(10))
		b[i] = '0' + byte(n.Int64())
	}
	return string(b)
}

func (c *TPLink) do(method, path, body string) (int, http.Header, string, error) {
	var rd io.Reader
	if method == "POST" {
		rd = strings.NewReader(body)
	}
	r, err := http.NewRequest(method, "http://"+c.host+path, rd)
	if err != nil {
		return 0, nil, "", err
	}
	r.Header.Set("Referer", c.referer)
	if c.cookie != "" {
		r.Header.Set("Cookie", c.cookie)
	}
	if c.token != "" {
		r.Header.Set("TokenID", c.token)
	}
	if method == "POST" {
		r.Header.Set("Content-Type", "text/plain")
	}
	res, err := c.http.Do(r)
	if err != nil {
		return 0, nil, "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	return res.StatusCode, res.Header, string(b), err
}

var (
	reNN            = regexp.MustCompile(`var\s+nn\s*=\s*"([^"]+)"`)
	reEE            = regexp.MustCompile(`var\s+ee\s*=\s*"([^"]+)"`)
	reSeq           = regexp.MustCompile(`var\s+seq\s*=\s*"([^"]+)"`)
	reToken         = regexp.MustCompile(`var\s+token\s*=\s*"([^"]+)"`)
	reBusy          = regexp.MustCompile(`var\s+isBusy\s*=\s*(\d+)`)
	errInUse        = errors.New("Conflito de sessão web: há um navegador logado na página do roteador. Saia dela antes de executar esta ação.")
	errBadAdminPass = errors.New("Senha de administrador (/superadmin) incorreta ou recusada pelo roteador.")
)

func inUse(page string) bool {
	low := strings.ToLower(page)
	return strings.Contains(low, "user account has logged in") || strings.Contains(low, "another user has logged in")
}

func isSessionConflict(status int, body string) bool {
	return status == 415 || inUse(body)
}

func (c *TPLink) waitNotBusy() {
	for i := 0; i < 2; i++ {
		st, _, raw, err := c.do("POST", "/cgi/getBusy", "")
		if err != nil || st != 200 {
			return
		}
		if find(reBusy, raw) != "1" {
			return
		}
		time.Sleep(400 * time.Millisecond)
	}
}

func (c *TPLink) tryForceLogout(host string) {
	if c.cookie != "" && c.token != "" {
		c.logout()
	}
	c.cookie, c.token = "", ""
	for _, ref := range []string{"http://" + host + "/superadmin", "http://" + host + "/"} {
		c.referer = ref
		_, _, _, _ = c.do("POST", "/cgi/logout", "")
	}
	c.referer = "http://" + host + "/superadmin"
}

func (c *TPLink) login() error {
	return c.loginWith("", false)
}

func (c *TPLink) loginWith(passOverride string, force bool) error {
	host, pass := c.creds()
	usingOverride := passOverride != ""
	if usingOverride {
		pass = passOverride
	}
	if pass == "" {
		return bad("Defina a senha de administrador do roteador em Config. para usar esta função.")
	}
	if !usingOverride && pass == c.badPass && time.Now().Before(c.badUntil) {
		return c.badErr
	}

	maxAttempts := 1
	if force {
		maxAttempts = 2
	}

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			c.tryForceLogout(host)
			time.Sleep(350 * time.Millisecond)
		}
		c.host, c.cookie, c.token = host, "", ""
		c.referer = "http://" + host + "/superadmin"

		stPage, _, page, err := c.do("GET", "/superadmin", "")
		if err != nil {
			return fmt.Errorf("Página do roteador não respondeu: %w", err)
		}
		if isSessionConflict(stPage, page) {
			if !force {
				return errInUse
			}
			c.tryForceLogout(host)
			c.waitNotBusy()
		}

		st, _, parm, err := c.do("POST", "/cgi/getGDPRParm", "")
		if err != nil {
			return fmt.Errorf("Falha ao consultar getGDPRParm: %w", err)
		}
		if isSessionConflict(st, parm) {
			if !force {
				return errInUse
			}
			c.tryForceLogout(host)
			c.waitNotBusy()
			st, _, parm, err = c.do("POST", "/cgi/getGDPRParm", "")
			if err != nil {
				return fmt.Errorf("Falha ao consultar getGDPRParm: %w", err)
			}
			if isSessionConflict(st, parm) {
				// Alguns firmwares BBA 3.0 retornam 415 com Referer /superadmin enquanto / esta ativo;
				// tenta obter os parametros RSA via Referer / para enviar o login admin que derruba a sessao.
				c.referer = "http://" + host + "/"
				st, _, parm, err = c.do("POST", "/cgi/getGDPRParm", "")
				c.referer = "http://" + host + "/superadmin"
				if err != nil {
					return fmt.Errorf("Falha ao consultar getGDPRParm: %w", err)
				}
			}
			if isSessionConflict(st, parm) {
				if attempt+1 < maxAttempts {
					continue
				}
				return errInUse
			}
		}
		if st != 200 {
			return fmt.Errorf("getGDPRParm HTTP %d", st)
		}

		n, ok1 := new(big.Int).SetString(find(reNN, parm), 16)
		e, ok2 := new(big.Int).SetString(find(reEE, parm), 16)
		seq, err := strconv.Atoi(find(reSeq, parm))
		if !ok1 || !ok2 || err != nil || n.Sign() <= 0 {
			return errors.New("Parâmetros GDPR não encontrados")
		}
		if force {
			c.waitNotBusy()
		}
		h := md5.Sum([]byte(adminUser + pass))
		c.crypt = gdprCrypt{n: n, e: e, seq: seq, key: newDigits(), iv: newDigits(), hash: hex.EncodeToString(h[:])}
		var o strings.Builder
		pyJSON(&o, loginPayload(pass))
		st, hdr, reply, err := c.do("POST", "/cgi_gdpr?9", c.crypt.encrypt(o.String(), true))
		if err != nil {
			return fmt.Errorf("Login no roteador falhou: %w", err)
		}
		if isSessionConflict(st, reply) {
			if force && attempt+1 < maxAttempts {
				continue
			}
			return errInUse
		}
		for _, v := range hdr.Values("Set-Cookie") {
			if strings.Contains(v, "JSESSIONID=") && !strings.Contains(strings.ToLower(v), "deleted") {
				c.cookie, _, _ = strings.Cut(v, ";")
				break
			}
		}
		if st != 200 || c.cookie == "" {
			c.cookie = ""
			authErr := fmt.Errorf("%w (HTTP %d)", errBadAdminPass, st)
			if !usingOverride {
				c.badErr = fmt.Errorf("O roteador recusou o login de administrador (HTTP %d). Confira a senha em Config.; nova tentativa em 1 minuto.", st)
				c.badPass, c.badUntil = pass, time.Now().Add(time.Minute)
				return c.badErr
			}
			return authErr
		}
		if !usingOverride {
			c.badPass = ""
		}
		stHome, _, home, err := c.do("GET", "/superadmin", "")
		if err == nil && isSessionConflict(stHome, home) {
			c.cookie = ""
			if force && attempt+1 < maxAttempts {
				continue
			}
			return errInUse
		}
		if c.token = find(reToken, home); c.token == "" {
			c.cookie = ""
			if err == nil {
				err = errors.New("TokenID não encontrado após o login")
			}
			return err
		}
		c.referer = "http://" + host + "/"
		return nil
	}
	return errInUse
}

func loginPayload(pass string) Fields {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	return Fields{
		{"data", Fields{{"UserName", b64(adminUser)}, {"Passwd", b64(pass)}, {"Action", "1"}, {"stack", stack0}, {"pstack", stack0}}},
		{"operation", "cgi"}, {"oid", "/cgi/login"},
	}
}

func (c *TPLink) logout() {
	if c.cookie != "" && c.token != "" {
		var o strings.Builder
		pyJSON(&o, Fields{{"data", Fields{{"stack", stack0}, {"pstack", stack0}}}, {"operation", "cgi"}, {"oid", "/cgi/logout"}})
		_, _, _, _ = c.do("POST", "/cgi_gdpr?9", c.crypt.encrypt(o.String()+"\r\n", false))
	}
	c.cookie, c.token = "", ""
}

var zeroStack = map[string]bool{
	"DEV2_DEV_INFO": true, "DEV2_SSH_CFG": true, "DEV2_TELNET_CFG": true, "DEV2_MANAGEMENT_SERVER": true, "DEV2_BULKDATA": true,
	"DEV2_WIFI_BANDSTEERING": true, "DEV2_X_TP_EASYMESH": true, "FW_CHECK": true, "FW_AUTO_UPGRADE": true, "FW_FORCE_UPGRADE": true,
	"MOBILEDOG_CFG": true, "MOBILEDOG_STATUS": true,
}

func dmRequest(oid, op string, f Fields) string {
	st := stack1
	if op == "gl" || zeroStack[oid] {
		st = stack0
	}
	d := Fields{{"stack", st}, {"pstack", stack0}}
next:
	for _, x := range f {
		switch v := x.V.(type) {
		case bool:
			x.V = bit(v)
		case int, float64:
			x.V = pyNumText(v)
		}
		for i := range d {
			if d[i].K == x.K {
				d[i].V = x.V
				continue next
			}
		}
		d = append(d, x)
	}
	var o strings.Builder
	pyJSON(&o, Fields{{"data", d}, {"operation", op}, {"oid", oid}})
	return o.String() + "\r\n"
}

// pyNumText: numeros vindos do JSON da pagina chegam como float64; inteiros nao levam ".0".
func pyNumText(v any) string {
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func (c *TPLink) dm(oid, op string, f Fields) (M, error) {
	return c.dmWith("", false, oid, op, f)
}

func (c *TPLink) dmWith(passOverride string, force bool, oid, op string, f Fields) (M, error) {
	op = strings.ToLower(strings.TrimSpace(or(op, "go")))
	switch op {
	case "go", "gl", "so", "ao", "do", "act", "cgi":
	default:
		return nil, bad("Operação TR-181 inválida: %s", op)
	}
	read := op == "go" || op == "gl"
	for retry := true; ; retry = false {
		if c.cookie == "" || c.token == "" {
			if err := c.loginWith(passOverride, force); err != nil {
				return nil, err
			}
		}
		st, _, raw, err := c.do("POST", "/cgi_gdpr?9", c.crypt.encrypt(dmRequest(oid, op, f), false))
		if err != nil {
			c.cookie, c.token = "", ""
			if retry && read { // uma alteracao nunca e reenviada: ela pode ja ter sido aplicada
				time.Sleep(300 * time.Millisecond)
				continue
			}
			return nil, fmt.Errorf("Conexão perdida em %s (%s): %w", oid, op, err)
		}
		if (st == 401 || st == 403 || st == 406 || (force && st == 415)) && retry {
			c.cookie, c.token = "", ""
			continue
		}
		if st != 200 {
			return nil, fmt.Errorf("DM %s (%s) HTTP %d", oid, op, st)
		}
		plain, err := c.crypt.decrypt(raw)
		if err == nil && strings.TrimSpace(plain) == "" {
			return M{"success": true, "raw": plain}, nil
		}
		var out M
		if err == nil {
			err = json.Unmarshal([]byte(plain), &out)
		}
		if err == nil {
			return out, nil
		}
		c.cookie, c.token = "", ""
		if !retry || !read {
			return nil, fmt.Errorf("Resposta inválida de %s (%s): %w", oid, op, err)
		}
	}
}

func (c *TPLink) Session(f func(dmFunc)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.logout()
	f(c.dm)
}

func (c *TPLink) SessionWithOptions(passOverride string, force bool, f func(dmFunc)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if passOverride != "" {
		c.cookie, c.token = "", ""
	}
	defer c.logout()
	f(func(oid, op string, fl Fields) (M, error) {
		return c.dmWith(passOverride, force, oid, op, fl)
	})
}

func (c *TPLink) DM(oid, op string, f Fields) (out M, err error) {
	c.Session(func(dm dmFunc) { out, err = dm(oid, op, f) })
	return
}

// Leitura das respostas: tudo o que falta vira vazio.
func dataMap(r M) M {
	d, _ := r["data"].(map[string]any)
	if d == nil {
		d = M{}
	}
	return d
}

func dataList(r M) []M {
	out := []M{}
	l, _ := r["data"].([]any)
	for _, x := range l {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func dmOK(r M) bool { return truthy(r["success"]) || r["errorcode"] == float64(0) }

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case int:
		return x != 0
	}
	return true
}

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	return pyNumText(v)
}

func ensureSSH(api DataModel, restart bool, sleep func(time.Duration)) (out M, err error) {
	api.Session(func(dm dmFunc) {
		if !restart {
			if r, e := dm("DEV2_SSH_CFG", "go", Fields{{"stack", stack0}}); e == nil && dataMap(r)["localEnabled"] == "1" {
				out = M{"success": true, "already_enabled": true}
				return
			}
		} else {
			if _, err = dm("DEV2_SSH_CFG", "so", Fields{{"stack", stack0}, {"localEnabled", "0"}}); err != nil {
				return
			}
			sleep(400 * time.Millisecond)
		}
		out, err = dm("DEV2_SSH_CFG", "so", Fields{{"stack", stack0}, {"localEnabled", "1"}, {"sessionLifeTime", "7200"}})
	})
	return
}
