package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/damonto/euicc-go/http/rootci"
	"github.com/damonto/euicc-go/lpa"
	sgp22 "github.com/damonto/euicc-go/v2"
)

// Download de perfis com a biblioteca euicc-go: ela faz o protocolo SGP.22; aqui ficam o canal
// com o chip por AT+CGLA, a confirmacao do usuario e a conferencia do resultado na lista do chip.

const (
	// O RG500L-EU recusa (+CME ERROR: 100) linhas AT perto de 256 caracteres.
	esimBlock      = 100
	installTimeout = 180 * time.Second // os blocos finais demoram enquanto o chip instala
	maxRSP         = 8 << 20
	es9Path        = "/gsma/rsp2/es9plus/"
	// TAC generico, o mesmo do lpac: o IMEI real so vai se o usuario pedir.
	genericTAC = "53926011"
)

var (
	reMatching = regexp.MustCompile(`^[\x21-\x7e]{0,255}$`)
	reConfirm  = regexp.MustCompile(`^[\x20-\x7e]{0,64}$`)
	reIMEI     = regexp.MustCompile(`(?m)(?:^|\D)(\d{15})(?:\D|$)`)
)

// parseActivation le LPA:1$servidor$matching-id[$oid[$1]].
func parseActivation(code string) (host, matching string, needConfirm bool, err error) {
	t := strings.TrimSpace(code)
	if len(t) >= 4 && strings.EqualFold(t[:4], "LPA:") {
		t = t[4:]
	}
	p := strings.Split(t, "$")
	if len(p) < 3 || len(p) > 5 || p[0] != "1" {
		return "", "", false, bad("Código de ativação inválido. O formato é LPA:1$servidor$código")
	}
	host, matching = strings.TrimSpace(p[1]), strings.TrimSpace(p[2])
	if !reHost.MatchString(host) {
		return "", "", false, bad("O código de ativação tem um endereço de servidor inválido")
	}
	if !reMatching.MatchString(matching) {
		return "", "", false, bad("O código de ativação tem caracteres inválidos")
	}
	return host, matching, len(p) == 5 && strings.TrimSpace(p[4]) == "1", nil
}

// --- internet ---

// rspTransport confere o servidor pelas CAs da GSMA. Quando ele usa outra CA, segue sem conferir e
// registra: no download, o proprio chip autentica o servidor; nos avisos, ninguem confere.
type rspTransport struct {
	host     string // unico servidor permitido
	base     http.RoundTripper
	insecure http.RoundTripper
	log      func(string)
	reply    func(step string, body []byte)
	step     func(step string)
	noted    bool
}

type dialer = func(ctx context.Context, network, addr string) (net.Conn, error)

func tlsTransport(c *tls.Config, d dialer) http.RoundTripper {
	c.MinVersion = tls.VersionTLS12
	return &http.Transport{DisableKeepAlives: true, DialContext: d, TLSClientConfig: c, TLSHandshakeTimeout: 30 * time.Second}
}

func (e *Esim) transport(host string) *rspTransport {
	t := &rspTransport{host: host, log: e.log, insecure: tlsTransport(&tls.Config{InsecureSkipVerify: true}, e.dial)}
	if c, err := rootci.TrustedTLSConfig(); err == nil {
		t.base = tlsTransport(c, e.dial)
	} else {
		t.base = t.insecure
	}
	return t
}

func (t *rspTransport) unverified(notice bool) {
	if t.noted {
		return
	}
	t.noted = true
	if notice {
		t.log("Certificado do servidor fora das autoridades de eSIM; identidade do servidor não verificada.")
	} else {
		t.log("Certificado do servidor fora das autoridades de eSIM; quem autentica o servidor é o chip.")
	}
}

func (t *rspTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != t.host || !strings.HasPrefix(r.URL.Path, es9Path) {
		return nil, errors.New("pedido a um servidor inesperado")
	}
	step := strings.TrimPrefix(r.URL.Path, es9Path)
	if t.step != nil {
		t.step(step)
	}
	res, err := t.base.RoundTrip(r)
	var ce *tls.CertificateVerificationError
	if errors.As(err, &ce) && r.GetBody != nil {
		// O pedido ainda nao saiu: a falha e na abertura da conexao.
		t.unverified(step == "handleNotification")
		again := r.Clone(r.Context())
		if again.Body, err = r.GetBody(); err != nil {
			return nil, err
		}
		t.base = t.insecure
		res, err = t.base.RoundTrip(again)
	}
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	// As CAs de teste da biblioteca tem chaves publicas; nao valem como identidade.
	if res.TLS != nil {
		for _, c := range res.TLS.VerifiedChains {
			if strings.Contains(strings.ToUpper(c[len(c)-1].Subject.String()), "TEST") {
				t.unverified(step == "handleNotification")
			}
		}
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxRSP+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxRSP {
		return nil, errors.New("resposta da operadora grande demais")
	}
	t.log(fmt.Sprintf("%s %s: HTTP %d (%d bytes)", t.host, step, res.StatusCode, len(b)))
	if t.reply != nil && res.StatusCode/100 == 2 {
		t.reply(step, b)
	}
	res.Body, res.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	return res, nil
}

func (t *rspTransport) client() *http.Client {
	return &http.Client{Timeout: 90 * time.Second, Transport: t,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (e *Esim) postNotification(target string, body []byte) (int, error) {
	u, err := url.Parse(target)
	if err != nil {
		return 0, err
	}
	r, err := http.NewRequest("POST", target, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "gsma-rsp-lpad")
	r.Header.Set("X-Admin-Protocol", "gsma/rsp/v2.2.0")
	res, err := e.transport(u.Host).client().Do(r)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	return res.StatusCode, nil
}

// --- canal com o chip ---

type cardChannel struct {
	e       *Esim
	timeout time.Duration
	sent    func(n int)
	dead    error // depois de perder uma resposta na instalacao, nada mais vai ao chip por este canal
	install bool
	more    int // GET RESPONSE seguidos
}

func (c *cardChannel) Connect() error    { return nil }
func (c *cardChannel) Disconnect() error { return nil }

func (c *cardChannel) OpenLogicalChannel([]byte) (byte, error) {
	ch, _, err := c.e.open() // tenta os mesmos AIDs da leitura
	if err == nil && (ch < 1 || ch > 19) {
		err = fmt.Errorf("canal %d fora do esperado", ch)
	}
	return byte(ch), err
}

func (c *cardChannel) CloseLogicalChannel(ch byte) error {
	c.e.shut(int(ch))
	return nil
}

func (c *cardChannel) Transmit(apdu []byte) ([]byte, error) {
	if c.dead != nil {
		return nil, c.dead
	}
	if c.more++; apdu[1] != 0xC0 {
		c.more = 0
	} else if c.more > 256 {
		return nil, bad("GET RESPONSE em excesso")
	}
	raw, err := c.e.m.atWait(fmt.Sprintf(`AT+CGLA=%s,%d,"%X"`, c.number(apdu[0]), 2*len(apdu), apdu), c.timeout)
	var out []byte
	if err == nil {
		if g := reCGLA.FindStringSubmatch(raw); g == nil {
			err = bad("AT+CGLA sem resposta válida: %s", cut80(raw))
		} else if out, err = hex.DecodeString(g[2]); err == nil && len(out) < 2 {
			err = bad("resposta APDU curta demais")
		}
	}
	if err != nil {
		if c.install {
			c.dead = err
		}
		return nil, err
	}
	if c.sent != nil && apdu[1] == 0xE2 {
		c.sent(len(apdu) - 5)
	}
	return out, nil
}

// number recupera o canal logico do CLA.
func (c *cardChannel) number(cla byte) string {
	if cla&0x40 != 0 {
		return fmt.Sprint(int(cla&0x0F) + 4)
	}
	return fmt.Sprint(int(cla & 3))
}

// --- tarefa ---

// begin inicia uma tarefa em segundo plano; so ha uma por vez.
func (e *Esim) begin(kind, phase string, work func() (any, error)) (any, error) {
	e.jobMu.Lock()
	if s := str(e.job["state"]); s == "running" || s == "preview" {
		e.jobMu.Unlock()
		return nil, bad("Há uma operação de eSIM em andamento; aguarde ela terminar")
	}
	e.job = M{"kind": kind, "state": "running", "phase": phase, "pct": 0, "log": []string{}, "preview": nil, "result": nil, "error": ""}
	e.jobMu.Unlock()
	go func() {
		var result any
		err := e.locked(func() (err error) {
			defer recovered(&err)
			result, err = work()
			return
		})
		if err != nil {
			e.log("Falhou: " + err.Error())
			e.update(M{"state": "error", "error": err.Error(), "preview": nil})
			return
		}
		e.update(M{"state": "done", "pct": 100, "result": result, "preview": nil})
	}()
	return e.Job(), nil
}

// recovered impede que uma resposta malformada, do chip ou da internet, derrube o painel.
func recovered(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("resposta inesperada do chip ou da operadora (%v)", r)
	}
}

func (e *Esim) Download(code, confirm string, sendIMEI bool) (any, error) {
	host, matching, need, err := parseActivation(code)
	if err != nil {
		return nil, err
	}
	confirm = strings.TrimSpace(confirm)
	if need && confirm == "" {
		return nil, bad("Esta operadora exige o código de confirmação")
	}
	if !reConfirm.MatchString(confirm) {
		return nil, bad("Código de confirmação inválido")
	}
	return e.begin("download", "connect", func() (any, error) { return e.download(host, matching, confirm, sendIMEI) })
}

// Decide recebe a resposta do usuario a previa do perfil.
func (e *Esim) Decide(accept bool) (any, error) {
	e.jobMu.Lock()
	waiting := str(e.job["state"]) == "preview" && e.decision != nil
	if waiting {
		e.decision <- accept
		e.decision = nil
	}
	e.jobMu.Unlock()
	if !waiting {
		return nil, bad("Não há perfil aguardando confirmação")
	}
	return e.Job(), nil
}

// ask mostra a previa e espera a resposta; devolve o motivo da recusa, ou vazio.
func (e *Esim) ask(preview M) string {
	d := make(chan bool, 1)
	e.jobMu.Lock()
	e.decision = d
	e.jobMu.Unlock()
	e.update(M{"state": "preview", "phase": "preview", "pct": 15, "preview": preview})
	refused := ""
	select {
	case ok := <-d:
		if !ok {
			refused = "Instalação cancelada"
		}
	case <-time.After(e.previewWait):
		refused = "Tempo para confirmar esgotado"
	}
	e.jobMu.Lock()
	e.decision = nil
	e.jobMu.Unlock()
	e.update(M{"state": "running", "preview": nil})
	return refused
}

func installHint(err error) string {
	var le *sgp22.LoadBoundProfilePackageError
	if !errors.As(err, &le) {
		return ""
	}
	return map[sgp22.BPPErrorReason]string{
		sgp22.BPPErrorReasonInstallFailedDueToInsufficientMemoryForProfile: "memória insuficiente no chip",
		sgp22.BPPErrorReasonInstallFailedDueToICCIDAlreadyExistsOnEUICC:    "esse perfil já está instalado no chip",
		sgp22.BPPErrorReasonInstallFailedDueToPEProcessingError:            "o chip recusou um elemento do perfil",
		sgp22.BPPErrorReasonInstallFailedDueToInterruption:                 "a transferência do perfil foi interrompida",
		sgp22.BPPErrorReasonPPRNotAllowed:                                  "o perfil tem regras que este chip não aceita",
	}[le.ErrorReason]
}

// explain troca o erro da biblioteca por um texto que ajuda quem le.
func explain(err error) error {
	if h := installHint(err); h != "" {
		return fmt.Errorf("O chip recusou a instalação: %s", h)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("Sem comunicação com o servidor da operadora; confira a internet do roteador (%v)", ue.Err)
	}
	text, _, _ := strings.Cut(err.Error(), " (cancel session error")
	return errors.New(text)
}

func (e *Esim) readPending() ([]M, error) {
	ch, _, err := e.open()
	if err != nil {
		return nil, err
	}
	defer e.shut(ch)
	return e.pending(ch)
}

func (e *Esim) download(host, matching, confirm string, sendIMEI bool) (any, error) {
	own, before, err := e.read()
	if err != nil {
		return nil, err
	}
	old, err := e.readPending()
	if err != nil {
		return nil, err
	}
	imei := genericTAC
	if sendIMEI {
		raw, err := e.m.atWait("AT+CGSN", 20*time.Second)
		if err != nil {
			return nil, err
		}
		if imei = find(reIMEI, raw); imei == "" {
			return nil, bad("Não consegui ler o IMEI do modem")
		}
	}
	total, sent, needCode, declined := 0, 0, false, ""
	e.update(M{"pct": 3})
	e.log("Conectando a " + host + ".")

	tr := e.transport(host)
	tr.step = func(step string) {
		if step == "cancelSession" {
			e.update(M{"phase": "cancel"})
		}
	}
	tr.reply = func(step string, body []byte) { // so serve para a previa e a barra; quem valida e a biblioteca
		var r struct{ SmdpSigned2, BoundProfilePackage string }
		if json.Unmarshal(body, &r) != nil {
			return
		}
		switch step {
		case "authenticateClient":
			if b, err := base64.StdEncoding.DecodeString(r.SmdpSigned2); err == nil {
				seq, _ := findTag(b, 0x30)
				needCode = be(top(seq)[0x01]) != 0
			}
		case "getBoundProfilePackage":
			total = len(r.BoundProfilePackage) * 3 / 4
		}
	}
	card := &cardChannel{e: e, timeout: 60 * time.Second}
	card.sent = func(n int) {
		if card.install && total > 0 {
			sent += n
			e.update(M{"pct": 30 + 65*min(sent, total)/total})
		}
	}
	failure := func() (err error) {
		defer recovered(&err)
		c, err := lpa.New(&lpa.Options{Channel: card, MSS: esimBlock, Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			return err
		}
		defer c.Close()
		c.HTTP.Client = tr.client()
		ac := &lpa.ActivationCode{SMDP: &url.URL{Scheme: "https", Host: host}, MatchingID: matching, IMEI: imei, ConfirmationCode: confirm}
		r, err := c.DownloadProfile(context.Background(), ac, &lpa.DownloadOptions{
			OnProgress: func(s lpa.DownloadStage) {
				switch s {
				case lpa.DownloadStageAuthenticateClient:
					e.update(M{"phase": "auth", "pct": 6})
				case lpa.DownloadStageAuthenticateServer:
					e.update(M{"phase": "fetch", "pct": 18})
				case lpa.DownloadStageInstall:
					card.install, card.timeout = true, installTimeout
					e.update(M{"phase": "install", "pct": 30})
				}
			},
			OnConfirm: func(p *sgp22.ProfileInfo) bool {
				id := iccidDigits(p.ICCID)
				switch {
				case byICCID(before, id) != nil:
					declined = "Esse perfil já está instalado no chip"
				case needCode && confirm == "":
					declined = "A operadora exige o código de confirmação; informe e tente de novo"
				default:
					var free any
					if m, ok := own["memory"].(M); ok {
						free = m["free_nvm"]
					}
					declined = e.ask(M{"iccid": id, "provider": p.ServiceProviderName, "name": p.ProfileName, "server": host, "free_nvm": free})
				}
				if declined == "" {
					e.log("Instalação confirmada.")
				}
				return declined == ""
			},
		})
		if err == nil && r == nil && declined == "" {
			err = errors.New("a operadora encerrou o download sem instalar")
		}
		return err
	}()
	if declined != "" {
		if failure != nil {
			e.log("Aviso ao cancelar: " + failure.Error())
		}
		return nil, bad("%s", declined)
	}
	if failure != nil {
		failure = explain(failure)
	}

	// A lista do chip decide: a resposta final pode se perder com o perfil ja instalado.
	e.update(M{"phase": "verify", "pct": 96})
	var fresh *profile
	tries := 1
	if failure != nil && card.install {
		tries = 4
	}
	for i := range tries {
		if i > 0 {
			time.Sleep(e.verifyWait)
		}
		var now []profile
		if _, now, err = e.read(); err == nil {
			if n := slices.IndexFunc(now, func(p profile) bool { return byICCID(before, str(p.m["iccid"])) == nil }); n >= 0 {
				fresh = &now[n]
			}
			break
		}
		e.log("Ainda não consegui reler o chip: " + err.Error())
	}
	if err != nil {
		if failure != nil && !card.install {
			return nil, failure
		}
		return nil, bad("Resultado incerto. Leia o eSIM antes de tentar de novo (%v)", or2(failure, err))
	}
	if fresh == nil && failure == nil {
		failure = errors.New("O download terminou sem erro, mas nenhum perfil novo apareceu no chip")
	}

	// Sucesso ou falha, o chip gera um aviso; sem ele a operadora pode nao liberar outra tentativa.
	results := []M{}
	if card.install {
		e.update(M{"phase": "notify", "pct": 98})
		if list, err := e.readPending(); err != nil {
			e.log("Não consegui listar os avisos: " + err.Error())
		} else {
			list = slices.DeleteFunc(list, func(n M) bool {
				return slices.ContainsFunc(old, func(o M) bool { return integer(o["seq"]) == integer(n["seq"]) })
			})
			results = e.sendAll(list, nil)
		}
	}
	if fresh == nil {
		return nil, failure
	}
	if failure != nil {
		e.log("O download informou erro, mas o perfil está no chip: " + failure.Error())
	}
	return M{"iccid": fresh.m["iccid"], "provider": fresh.m["provider"], "unconfirmed": failure != nil, "notifications": results}, nil
}

func or2(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func (e *Esim) sendAll(items []M, done func(i int)) []M {
	results := []M{}
	for i, n := range items {
		r := M{"seq": n["seq"], "operation": n["operation"], "ok": true, "error": ""}
		if err := e.sendOne(n); err != nil {
			r["ok"], r["error"] = false, err.Error()
			e.log(fmt.Sprintf("Aviso %d não enviado: %v", n["seq"], err))
		} else {
			e.log(fmt.Sprintf("Aviso %d enviado.", n["seq"]))
		}
		results = append(results, r)
		if done != nil {
			done(i)
		}
	}
	return results
}
