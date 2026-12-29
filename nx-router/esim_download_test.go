package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	simTxn   = []byte{1, 2, 3, 4, 5, 6, 7, 8}
	simICCID = []byte{0x98, 0x55, 0x10, 0x32, 0x54, 0x76, 0x98, 0x10, 0x32, 0xF4}
	oldICCID = []byte{0x98, 0x55, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0x99, 0xF9}
)

func cat(b ...[]byte) []byte { return slices.Concat(b...) }

// simChip e um eUICC: remonta os blocos, responde aos pedidos ES10 e instala o pacote.
type simChip struct {
	mu        sync.Mutex
	t         *testing.T
	buf, pend []byte
	block     int
	open      bool
	bpp, want []byte // recebido ate aqui e esperado
	installed [][]byte
	notices   []int
	asked     []string
	device    []byte
	hashedCC  []byte
	cancelled int
	loseAt    int  // perde a resposta depois de tantos bytes do pacote (<0: na ultima)
	lost      bool // ja perdeu
	deaf      int  // quantas aberturas de canal falham depois da perda
	noMemory  bool
	garbage   bool
}

func (c *simChip) Run(script string, _ time.Duration) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	reply := func(s string) (string, error) { return "__ATB_0__\n" + s + "\n__ATE_0__\n", nil }
	switch g := regexp.MustCompile(`AT\+CGLA=(\d+),(\d+),"([0-9A-Fa-f]*)"`).FindStringSubmatch(script); {
	case strings.Contains(script, "AT+CGSN"):
		return reply("490154203237518\nOK")
	case strings.Contains(script, "AT+CCHO"):
		if c.lost && c.deaf > 0 {
			c.deaf--
			return reply("+CME ERROR: 100")
		}
		if c.open {
			c.t.Error("abriu um segundo canal sem fechar o primeiro")
		}
		c.open, c.buf, c.block, c.pend = true, nil, 0, nil
		if len(c.bpp) < len(c.want) {
			c.bpp, c.want = nil, nil // um pacote pela metade se perde ao reabrir o canal
		}
		return reply("+CCHO: 2\nOK")
	case strings.Contains(script, "AT+CCHC"):
		c.open = false
		return reply("OK")
	case g != nil:
		a, _ := hex.DecodeString(g[3])
		if len(g[0]) > 245 {
			c.t.Errorf("linha AT com %d caracteres", len(g[0]))
			return reply("+CME ERROR: 100")
		}
		if g[1] != "2" || a[0] != 0x82 || atoi(g[2]) != len(g[3]) || !c.open {
			c.t.Errorf("APDU fora do canal: %.40s", g[0])
		}
		if a[1] == 0xE2 {
			if int(a[4]) != len(a)-5 || int(a[3]) != c.block {
				c.t.Errorf("bloco %d com numero %d, tamanho %d de %d", c.block, a[3], a[4], len(a)-5)
			}
			c.buf, c.block = append(c.buf, a[5:]...), c.block+1
			if a[2] == 0x91 {
				c.pend, c.buf, c.block = c.es10(c.buf), nil, 0
			}
			if c.loseAt != 0 && !c.lost && (c.loseAt > 0 && len(c.bpp) >= c.loseAt || c.loseAt < 0 && len(c.bpp) == len(c.want) && len(c.want) > 0) {
				c.lost = true
				return "", fmt.Errorf("Tempo limite executando comando no roteador")
			}
		} else if a[1] != 0xC0 {
			c.t.Errorf("INS inesperada %X", a[1])
		}
		n := 0
		if a[1] == 0xC0 {
			n = min(len(c.pend), int(a[4]))
		}
		out := hex.EncodeToString(c.pend[:n])
		if c.pend = c.pend[n:]; len(c.pend) > 0 {
			out += fmt.Sprintf("61%02x", min(200, len(c.pend)))
		} else {
			out += "9000"
		}
		return reply(fmt.Sprintf("+CGLA: %d,\"%s\"\nOK", len(out), strings.ToUpper(out)))
	}
	return reply("OK")
}

func (c *simChip) notice() []byte {
	c.notices = append(c.notices, 40+len(c.notices))
	return c.meta(c.notices[len(c.notices)-1])
}

func (c *simChip) meta(seq int) []byte {
	return encTLV(0xBF2F, cat(encTLV(0x80, []byte{byte(seq)}), encTLV(0x81, []byte{7, 0x80}), encTLV(0x0C, []byte("rsp.example.com")), encTLV(0x5A, simICCID)))
}

func (c *simChip) result(final []byte) []byte {
	return encTLV(0xBF37, cat(encTLV(0xBF27, cat(encTLV(0x80, simTxn), c.notice(), encTLV(0x06, []byte{0x2A}), encTLV(0xA2, final))), encTLV(0x5F37, make([]byte, 64))))
}

func (c *simChip) es10(b []byte) []byte {
	if len(c.bpp) > 0 && len(c.bpp) < len(c.want) || b[0] == 0xBF && b[1] == 0x36 {
		c.bpp = append(c.bpp, b...)
		if !bytes.HasPrefix(c.want, c.bpp) {
			c.t.Fatal("o pacote chegou alterado ao chip")
		}
		if c.noMemory && len(c.bpp) > 2000 {
			c.bpp, c.want = nil, nil
			return c.result(encTLV(0xA1, cat(encTLV(0x80, []byte{5}), encTLV(0x81, []byte{10}))))
		}
		if len(c.bpp) == len(c.want) {
			c.installed = append(c.installed, simICCID)
			return c.result(encTLV(0xA0, encTLV(0x4F, make([]byte, 16))))
		}
		return nil
	}
	tag := int(b[0])<<8 | int(b[1])
	c.asked = append(c.asked, fmt.Sprintf("%X", tag))
	body, _ := findTag(b, tag)
	switch tag {
	case 0xBF2D:
		var l []byte
		for i, id := range c.installed {
			l = append(l, encTLV(0xE3, cat(encTLV(0x5A, id), encTLV(0x9F70, []byte{map[bool]byte{true: 1}[i == 0]}), encTLV(0x91, []byte("Operadora"))))...)
		}
		return encTLV(tag, encTLV(0xA0, l))
	case 0xBF3E:
		return encTLV(tag, encTLV(0x5A, make([]byte, 16)))
	case 0xBF22:
		return encTLV(tag, encTLV(0x84, cat(encTLV(0x81, []byte{1}), encTLV(0x82, []byte{0, 0xB0, 0}), encTLV(0x83, []byte{9}))))
	case 0xBF20:
		return encTLV(tag, cat(encTLV(0x82, []byte{2, 2, 0}), encTLV(0xA9, encTLV(4, make([]byte, 20))), encTLV(0xAA, encTLV(4, make([]byte, 20)))))
	case 0xBF2E:
		if c.garbage {
			return encTLV(tag, nil)
		}
		return encTLV(tag, encTLV(0x80, make([]byte, 16)))
	case 0xBF38:
		c.device, _ = findTag(body, 0xA1)
		return encTLV(tag, encTLV(0xA0, cat(encTLV(0x30, encTLV(0x80, simTxn)), encTLV(0x5F37, make([]byte, 700)))))
	case 0xBF21:
		c.hashedCC = top(body)[0x04]
		return encTLV(tag, encTLV(0xA0, cat(encTLV(0x30, encTLV(0x80, simTxn)), encTLV(0x5F37, make([]byte, 64)))))
	case 0xBF41:
		c.cancelled++
		return encTLV(tag, encTLV(0xA0, cat(encTLV(0x30, encTLV(0x80, simTxn)), encTLV(0x5F37, make([]byte, 64)))))
	case 0xBF28:
		var l []byte
		for _, s := range c.notices {
			l = append(l, c.meta(s)...)
		}
		return encTLV(tag, encTLV(0xA0, l))
	case 0xBF2B:
		return encTLV(tag, encTLV(0xA0, encTLV(0xBF37, encTLV(0xBF27, c.meta(int(b[len(b)-1]))))))
	case 0xBF30:
		c.notices = slices.DeleteFunc(c.notices, func(s int) bool { return s == int(b[len(b)-1]) })
		return encTLV(tag, encTLV(0x80, []byte{0}))
	}
	c.t.Errorf("pedido desconhecido ao chip: %X", tag)
	return encTLV(tag, nil)
}

func simPackage(size int) []byte {
	var body []byte
	for i := range size / 1000 {
		body = append(body, encTLV(0x86, bytes.Repeat([]byte{byte(i)}, 1000))...)
	}
	return encTLV(0xBF36, cat(
		encTLV(0xBF23, cat(encTLV(0x82, []byte{1}), encTLV(0x80, simTxn))),
		encTLV(0xA0, encTLV(0x87, make([]byte, 40))),
		encTLV(0xA1, cat(encTLV(0x88, make([]byte, 200)), encTLV(0x88, make([]byte, 60)))),
		encTLV(0xA2, encTLV(0x87, make([]byte, 90))),
		encTLV(0xA3, body)))
}

type simServer struct {
	mu       sync.Mutex
	steps    []string
	matching []byte
	cc       bool
	iccid    []byte
	refuse   string // etapa recusada pela operadora
	drop     string // etapa em que a internet cai
	chip     *simChip
}

func (s *simServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	step := strings.TrimPrefix(r.URL.Path, es9Path)
	s.steps = append(s.steps, step)
	if s.drop == step {
		panic(http.ErrAbortHandler)
	}
	var q map[string]any
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &q)
	b64 := func(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
	ok := M{"functionExecutionStatus": M{"status": "Executed-Success"}}
	if s.refuse == step {
		_, _ = w.Write(toJSON(M{"header": M{"functionExecutionStatus": M{"status": "Failed", "statusCodeData": M{"subjectCode": "8.2.6", "reasonCode": "3.8", "message": "Refused"}}}}))
		return
	}
	sig := b64(encTLV(0x5F37, make([]byte, 64)))
	cert := b64(encTLV(0x30, make([]byte, 600)))
	o := M{"header": ok, "transactionId": strings.ToUpper(hex.EncodeToString(simTxn))}
	switch step {
	case "initiateAuthentication":
		o["serverSigned1"], o["serverSignature1"] = b64(encTLV(0x30, encTLV(0x80, simTxn))), sig
		o["euiccCiPKIdToBeUsed"], o["serverCertificate"] = b64(encTLV(4, make([]byte, 20))), cert
	case "authenticateClient":
		o["profileMetadata"] = b64(encTLV(0xBF25, cat(encTLV(0x5A, s.iccid), encTLV(0x91, []byte("Operadora Ç")), encTLV(0x92, []byte("Plano")))))
		o["smdpSigned2"] = b64(encTLV(0x30, cat(encTLV(0x80, simTxn), encTLV(0x01, []byte{map[bool]byte{true: 0xFF}[s.cc]}))))
		o["smdpSignature2"], o["smdpCertificate"] = sig, cert
	case "getBoundProfilePackage":
		p := simPackage(27000)
		s.chip.mu.Lock()
		s.chip.want = p
		s.chip.mu.Unlock()
		o["boundProfilePackage"] = b64(p)
	case "handleNotification":
		w.WriteHeader(204)
		return
	case "cancelSession":
	default:
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(toJSON(o))
}

// runDownload faz um download completo e devolve a tarefa final.
func runDownload(t *testing.T, c *simChip, s *simServer, confirm string, imei, accept bool) (*Esim, M) {
	t.Helper()
	c.t, c.installed, s.chip = t, [][]byte{oldICCID}, c
	c.notices = []int{12} // um aviso antigo, que nao pode ser enviado
	if s.iccid == nil {
		s.iccid = simICCID
	}
	h := httptest.NewUnstartedServer(s)
	h.Config.ErrorLog = discardLog
	h.StartTLS()
	t.Cleanup(h.Close)
	e := NewEsim(NewModem(c))
	e.verifyWait, e.previewWait = 5*time.Millisecond, 200*time.Millisecond
	e.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "rsp.example.com:443" {
			t.Errorf("conexao inesperada a %s", addr)
		}
		return new(net.Dialer).DialContext(ctx, network, h.Listener.Addr().String())
	}
	if _, err := e.Download("LPA:1$rsp.example.com$SEGREDO-123", confirm, imei); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Info(); err == nil {
		t.Error("leitura aceita durante o download")
	}
	last := 0
	for range 4000 {
		j := e.Job().(M)
		if p := integer(j["pct"]); p < last {
			t.Errorf("a barra voltou de %d para %d", last, p)
		} else {
			last = p
		}
		if j["state"] == "preview" && accept {
			if p := j["preview"].(M); p["provider"] != "Operadora Ç" || p["name"] != "Plano" || p["iccid"] != iccidDigits(simICCID) || p["free_nvm"] != 0xB000 || p["server"] != "rsp.example.com" {
				t.Error("previa: ", p)
			}
			_, _ = e.Decide(true)
		}
		if j["state"] == "done" || j["state"] == "error" {
			if l := string(toJSON(j)); strings.Contains(l, "SEGREDO") || strings.Contains(l, "4901542") {
				t.Error("segredo no registro: ", l)
			}
			if c.open {
				t.Error("deixou o canal aberto")
			}
			if _, err := e.Decide(true); err == nil {
				t.Error("aceitou decisao fora de hora")
			}
			return e, j
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("nao terminou: ", string(toJSON(e.Job())))
	return nil, nil
}

func has(c *simChip, id []byte) bool {
	return slices.ContainsFunc(c.installed, func(b []byte) bool { return bytes.Equal(b, id) })
}

func TestDownloadESIM(t *testing.T) {
	c, s := &simChip{}, &simServer{}
	_, j := runDownload(t, c, s, "", false, true)
	r, _ := j["result"].(M)
	if j["state"] != "done" || r["unconfirmed"] != false || r["iccid"] != iccidDigits(simICCID) || !has(c, simICCID) || c.cancelled != 0 {
		t.Fatal(string(toJSON(j)))
	}
	if want := []string{"initiateAuthentication", "authenticateClient", "getBoundProfilePackage", "handleNotification"}; !slices.Equal(s.steps, want) {
		t.Error(s.steps)
	}
	if !slices.Equal(c.notices, []int{12}) {
		t.Error("avisos no chip: ", c.notices)
	}
	if !strings.Contains(string(toJSON(j["log"])), "quem autentica o servidor é o chip") {
		t.Error("nao avisou do certificado")
	}
	if tac, imei := top(c.device)[0x80], top(c.device)[0x82]; !bytes.Equal(tac, []byte{0x35, 0x29, 0x06, 0x11}) || imei != nil {
		t.Errorf("aparelho informado sem pedir: %X", c.device)
	}
}

func TestDownloadComIMEIeConfirmacao(t *testing.T) {
	c, s := &simChip{}, &simServer{cc: true}
	if _, j := runDownload(t, c, s, "1234", true, true); j["state"] != "done" {
		t.Fatal(string(toJSON(j)))
	}
	if iccidDigits(top(c.device)[0x82]) != "490154203237518" {
		t.Errorf("IMEI: %X", c.device)
	}
	h := sha256.Sum256([]byte("1234"))
	if h = sha256.Sum256(append(h[:], simTxn...)); !bytes.Equal(c.hashedCC, h[:]) {
		t.Error("codigo de confirmacao errado")
	}
}

func TestDownloadFalhas(t *testing.T) {
	for name, x := range map[string]*struct {
		c         *simChip
		s         *simServer
		refuse    bool
		want      string
		installed bool // o perfil ficou no chip
		done      bool
		cancelled int
	}{
		"usuario nao responde":     {refuse: true, want: "Tempo para confirmar", cancelled: 1},
		"falta codigo":             {s: &simServer{cc: true}, want: "exige o código de confirmação", cancelled: 1},
		"ja instalado":             {s: &simServer{iccid: oldICCID}, want: "já está instalado", cancelled: 1},
		"codigo recusado":          {s: &simServer{refuse: "authenticateClient"}, want: "Refused"},
		"pacote recusado":          {s: &simServer{refuse: "getBoundProfilePackage"}, want: "Refused", cancelled: 1},
		"internet cai no inicio":   {s: &simServer{drop: "initiateAuthentication"}, want: "internet do roteador"},
		"internet cai no pacote":   {s: &simServer{drop: "getBoundProfilePackage"}, want: "internet do roteador", cancelled: 1},
		"sem memoria":              {c: &simChip{noMemory: true}, want: "memória insuficiente", cancelled: 1},
		"resposta malformada":      {c: &simChip{garbage: true}, want: "resposta inesperada"},
		"perde a resposta final":   {c: &simChip{loseAt: -1}, want: "", installed: true, done: true},
		"chip demora a voltar":     {c: &simChip{loseAt: -1, deaf: 6}, want: "", installed: true, done: true},
		"chip nao volta":           {c: &simChip{loseAt: -1, deaf: 99}, want: "Resultado incerto", installed: true},
		"perde no meio da escrita": {c: &simChip{loseAt: 9000}, want: "Tempo limite"},
	} {
		t.Run(name, func(t *testing.T) {
			if x.c == nil {
				x.c = &simChip{}
			}
			if x.s == nil {
				x.s = &simServer{}
			}
			_, j := runDownload(t, x.c, x.s, "", false, !x.refuse)
			msg := string(toJSON(j))
			if (j["state"] == "done") != x.done || !regexp.MustCompile(x.want).MatchString(str(j["error"])) || has(x.c, simICCID) != x.installed || x.c.cancelled != x.cancelled {
				t.Errorf("cancelados %d; %s", x.c.cancelled, msg)
			}
			if r, _ := j["result"].(M); x.done && r["unconfirmed"] != true {
				t.Error("nao avisou que a confirmacao se perdeu: ", msg)
			}
			t.Log(j["error"])
		})
	}
}

func TestDownloadCancelado(t *testing.T) {
	c, s := &simChip{t: t, installed: [][]byte{oldICCID}}, &simServer{iccid: simICCID}
	s.chip = c
	h := httptest.NewTLSServer(s)
	defer h.Close()
	e := NewEsim(NewModem(c))
	e.dial = func(ctx context.Context, n, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, n, h.Listener.Addr().String())
	}
	if _, err := e.Download("1$rsp.example.com$", "", false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2000 && e.jobState() == "running"; i++ {
		time.Sleep(2 * time.Millisecond)
	}
	if _, err := e.Send([]int{12}); err == nil {
		t.Error("aceitou outra tarefa durante a previa")
	}
	if _, err := e.Decide(false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2000 && e.jobState() != "error"; i++ {
		time.Sleep(2 * time.Millisecond)
	}
	if j := e.Job().(M); j["error"] != "Instalação cancelada" || c.cancelled != 1 || s.steps[len(s.steps)-1] != "cancelSession" || len(c.installed) != 1 {
		t.Error(string(toJSON(j)), s.steps)
	}
}

func TestCodigoDeAtivacao(t *testing.T) {
	for code, want := range map[string]string{
		"LPA:1$rsp.example.com$ABC": "rsp.example.com ABC false", " lpa:1$h.com$ ": "h.com  false", "1$h.com$A$$1": "h.com A true",
		"LPA:1$h.com$A$1.2.3": "h.com A false", "LPA:1$h.com": "erro", "LPA:2$h.com$A": "erro", "LPA:1$h.com/x$A": "erro",
		"LPA:1$h.com:8443$A": "erro", "LPA:1$h.com$A B": "erro", "": "erro",
	} {
		h, m, n, err := parseActivation(code)
		if got := fmt.Sprintf("%s %s %v", h, m, n); err == nil && got != want || (err != nil) != (want == "erro") {
			t.Errorf("%q: %s %v", code, got, err)
		}
	}
	e := NewEsim(NewModem(&noticeChip{}))
	if _, err := e.Download("LPA:1$h.com$A$$1", "", false); err == nil {
		t.Error("aceitou sem o codigo de confirmacao")
	}
}

// TestDemonstracaoDownload abre a pagina com chip e operadora simulados; so roda com NX_ESIM_ADDR.
func TestDemonstracaoDownload(t *testing.T) {
	addr := os.Getenv("NX_ESIM_ADDR")
	if addr == "" {
		t.Skip("defina NX_ESIM_ADDR")
	}
	c, sim := &simChip{t: t, installed: [][]byte{oldICCID}}, &simServer{iccid: simICCID}
	sim.chip = c
	h := httptest.NewTLSServer(sim)
	defer h.Close()
	s, _, _ := newFull(t)
	s.esim = NewEsim(NewModem(slowChip{c}))
	s.esim.dial = func(ctx context.Context, n, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, n, h.Listener.Addr().String())
	}
	t.Log(http.ListenAndServe(addr, s.Handler()))
}

type slowChip struct{ *simChip }

func (c slowChip) Run(s string, d time.Duration) (string, error) {
	time.Sleep(25 * time.Millisecond)
	return c.simChip.Run(s, d)
}
