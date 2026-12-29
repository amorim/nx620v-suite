package main

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// Gestao de eSIM por AT+CCHO/AT+CGLA, como no backend original, sem o lpac.
// Os avisos a operadora (ES10b + ES9+) sao feitos aqui; o download fica em esim_download.go.

var isdrAIDs = []string{
	"A0000005591010FFFFFFFF8900000100", // padrao GSMA
	"A0000005591010FFFFFFFF8900050500",
	"A0000005591010000000008900000300",
}

type Esim struct {
	m      *Modem
	mu     sync.Mutex
	active atomic.Int32 // a telemetria nao intercala comandos AT enquanto houver operacao
	post   func(url string, body []byte) (int, error)

	dial dialer // troca a internet nos testes

	jobMu    sync.Mutex
	job      M
	decision chan bool

	previewWait, verifyWait time.Duration
}

func NewEsim(m *Modem) *Esim {
	e := &Esim{m: m, previewWait: 5 * time.Minute, verifyWait: 15 * time.Second}
	e.post = e.postNotification
	return e
}

func (e *Esim) Busy() bool { return e.active.Load() > 0 }

func (e *Esim) exclusive(f func() error) error {
	if s := e.jobState(); s == "running" || s == "preview" {
		return bad("Há uma operação de eSIM em andamento; aguarde ela terminar")
	}
	return e.locked(f)
}

func (e *Esim) locked(f func() error) error {
	for t := 0; !e.mu.TryLock(); t++ {
		if t >= 600 {
			return bad("O eSIM está ocupado com outra operação")
		}
		time.Sleep(100 * time.Millisecond)
	}
	defer e.mu.Unlock()
	e.active.Add(1)
	defer e.active.Add(-1)
	return f()
}

// --- BER-TLV ---

type tlv struct {
	tag int
	val []byte
}

func parseTLVs(b []byte) (out []tlv) {
	for i := 0; i < len(b); {
		tag := int(b[i])
		i++
		if tag&0x1F == 0x1F {
			if i >= len(b) {
				break
			}
			tag = tag<<8 | int(b[i])
			i++
		}
		if i >= len(b) {
			break
		}
		n := int(b[i])
		i++
		if n&0x80 != 0 {
			k := n & 0x7F
			n = 0
			for j := 0; j < k && i < len(b); j++ {
				n = n<<8 | int(b[i])
				i++
			}
		}
		end := min(len(b), i+max(0, min(n, len(b))))
		start := min(i, len(b))
		out = append(out, tlv{tag, b[start:max(start, end)]})
		if n < 0 || n > len(b) {
			break
		}
		i += n
	}
	return
}

func top(b []byte) map[int][]byte {
	o := map[int][]byte{}
	for _, t := range parseTLVs(b) {
		o[t.tag] = t.val
	}
	return o
}

func findTag(b []byte, tag int) ([]byte, bool) {
	for _, t := range parseTLVs(b) {
		if t.tag == tag {
			return t.val, true
		}
		if v, ok := findTag(t.val, tag); ok {
			return v, true
		}
	}
	return nil, false
}

func encTLV(tag int, val []byte) []byte {
	var o []byte
	if tag > 0xFF {
		o = append(o, byte(tag>>8))
	}
	o = append(o, byte(tag))
	switch n := len(val); {
	case n < 0x80:
		o = append(o, byte(n))
	case n < 0x100:
		o = append(o, 0x81, byte(n))
	default:
		o = append(o, 0x82, byte(n>>8), byte(n))
	}
	return append(o, val...)
}

// complete exige um unico TLV com exatamente o tamanho declarado.
func complete(b []byte, tag int) bool {
	h := 1
	if tag > 0xFF {
		h = 2
	}
	if len(b) <= h {
		return false
	}
	t := parseTLVs(b)
	size, n := 1, int(b[h])
	if n&0x80 != 0 {
		size += n & 0x7F
		n = 0
		for _, x := range b[h+1 : min(len(b), h+size)] {
			n = n<<8 | int(x)
		}
	}
	return len(t) == 1 && t[0].tag == tag && len(b) == h+size+n
}

func be(b []byte) (n int) {
	for _, x := range b {
		n = n<<8 | int(x)
	}
	return
}

func chipText(b []byte) string {
	if !utf8.Valid(b) { // cartoes antigos gravam em Latin-1
		r := make([]rune, len(b))
		for i, x := range b {
			r[i] = rune(x)
		}
		b = []byte(string(r))
	}
	return strings.TrimSpace(string(b))
}

func iccidDigits(b []byte) string {
	var o strings.Builder
	for _, x := range b {
		fmt.Fprintf(&o, "%X%X", x&15, x>>4)
	}
	return strings.TrimRight(o.String(), "F")
}

// --- canal com o chip ---

var (
	reCCHO  = regexp.MustCompile(`\+CCHO:\s*(\d+)`)
	reAlone = regexp.MustCompile(`(?m)^\s*(\d+)\s*$`)
	reCGLA  = regexp.MustCompile(`\+CGLA:\s*(\d+)\s*,\s*"?([0-9A-Fa-f]*)`)
)

func cut80(s string) string {
	r := []rune(strings.TrimSpace(s))
	return string(r[:min(80, len(r))])
}

func (e *Esim) open() (int, string, error) {
	last := ""
	for _, aid := range isdrAIDs {
		raw, err := e.m.atWait(`AT+CCHO="`+aid+`"`, 20*time.Second)
		if err != nil {
			return 0, "", err
		}
		if n := or(find(reCCHO, raw), find(reAlone, raw)); n != "" {
			return atoi(n), aid, nil
		}
		last = raw
	}
	return 0, "", bad("Nenhum gerenciador de eSIM (ISD-R) respondeu. O chip pode não ser eSIM. Última resposta: %s", cut80(last))
}

func (e *Esim) shut(ch int) { _, _ = e.m.atWait(fmt.Sprintf("AT+CCHC=%d", ch), 20*time.Second) }

// transmit envia um APDU e junta a resposta em partes (61xx). Devolve dados e status.
func (e *Esim) transmit(ch int, apdu string) ([]byte, string, error) {
	acc := ""
	for range 64 {
		raw, err := e.m.atWait(fmt.Sprintf(`AT+CGLA=%d,%d,"%s"`, ch, len(apdu), apdu), 20*time.Second)
		if err != nil {
			return nil, "", err
		}
		g := reCGLA.FindStringSubmatch(raw)
		if g == nil {
			return nil, "", bad("AT+CGLA sem resposta válida: %s", cut80(raw))
		}
		out := strings.ToUpper(g[2])
		if len(out) < 4 {
			return nil, "", bad("resposta APDU curta demais")
		}
		body, sw := out[:len(out)-4], out[len(out)-4:]
		switch {
		case sw[:2] == "61":
			acc += body
			apdu = fmt.Sprintf("%02XC00000%s", 0x80|ch, sw[2:])
		case sw[:2] == "6C" && len(apdu) == 10:
			apdu = apdu[:8] + sw[2:]
		default:
			b, err := hex.DecodeString(acc + body)
			if err != nil {
				return nil, "", bad("resposta APDU inválida")
			}
			return b, sw, nil
		}
	}
	return nil, "", bad("GET RESPONSE em excesso")
}

func (e *Esim) store(ch int, data []byte) ([]byte, string, error) {
	return e.transmit(ch, fmt.Sprintf("%02XE29100%02X%X", 0x80|ch, len(data), data))
}

// command envia um pedido que responde com um codigo (tag 80); 0 e sucesso.
func (e *Esim) command(ch int, data []byte, what string) (int, error) {
	b, sw, err := e.store(ch, data)
	if err != nil {
		return 0, err
	}
	if sw != "9000" {
		return 0, bad("comando %s retornou SW %s", what, sw)
	}
	if v, _ := findTag(b, 0x80); len(v) > 0 {
		return int(v[0]), nil
	}
	return 0xFF, nil
}

type profile struct {
	raw []byte
	m   M
}

func (e *Esim) profiles(ch int) ([]profile, error) {
	var data []byte
	for try := 0; ; try++ {
		b, sw, err := e.store(ch, encTLV(0xBF2D, nil))
		if err != nil {
			return nil, err
		}
		if sw != "9000" {
			return nil, bad("lista de perfis retornou SW %s", sw)
		}
		// Um bloco perdido faria perfis sumirem, e a exclusao decide o resultado por esta lista.
		if data = b; complete(b, 0xBF2D) {
			break
		}
		if try == 2 {
			return nil, bad("O chip devolveu a lista de perfis incompleta; tente ler de novo")
		}
	}
	out := []profile{}
	var walk func([]byte)
	walk = func(b []byte) {
		for _, t := range parseTLVs(b) {
			if t.tag == 0xBF2D || t.tag == 0xA0 {
				walk(t.val)
			} else if t.tag == 0xE3 {
				f := top(t.val)
				pick := func(tag int, names map[byte]string) string {
					if v := f[tag]; len(v) > 0 && names[v[0]] != "" {
						return names[v[0]]
					}
					return "?"
				}
				out = append(out, profile{f[0x5A], M{
					"iccid": iccidDigits(f[0x5A]), "iccid_raw": strings.ToUpper(hex.EncodeToString(f[0x5A])),
					"state":    pick(0x9F70, map[byte]string{0: "desativado", 1: "ativo"}),
					"active":   len(f[0x9F70]) > 0 && f[0x9F70][0] == 1,
					"class":    pick(0x95, map[byte]string{0: "teste", 1: "provisionamento", 2: "operacional"}),
					"provider": chipText(f[0x91]), "name": chipText(f[0x92]), "nickname": chipText(f[0x90]),
				}})
			}
		}
	}
	walk(data)
	return out, nil
}

// memory devolve nil se o chip nao informar; nao impede a leitura dos perfis.
func (e *Esim) memory(ch int) M {
	b, sw, err := e.store(ch, encTLV(0xBF22, nil))
	if err != nil || sw != "9000" {
		return nil
	}
	info, _ := findTag(b, 0xBF22)
	res := top(top(info)[0x84]) // as tags 81/82/83 se repetem dentro do 84
	if _, ok := res[0x82]; !ok {
		return nil
	}
	o := M{"free_nvm": be(res[0x82]), "free_ram": nil}
	if v, ok := res[0x83]; ok {
		o["free_ram"] = be(v)
	}
	return o
}

func orNull(m M) any {
	if m == nil {
		return nil
	}
	return m
}

func (e *Esim) read() (out M, list []profile, err error) {
	ch, aid, err := e.open()
	if err != nil {
		return nil, nil, err
	}
	defer e.shut(ch)
	b, sw, err := e.store(ch, []byte{0xBF, 0x3E, 3, 0x5C, 1, 0x5A})
	if err != nil {
		return nil, nil, err
	}
	eid := ""
	if v, ok := findTag(b, 0x5A); ok && sw == "9000" {
		eid = strings.ToUpper(hex.EncodeToString(v))
	}
	if list, err = e.profiles(ch); err != nil {
		return nil, nil, err
	}
	ps := []M{}
	for _, p := range list {
		ps = append(ps, p.m)
	}
	return M{"eid": eid, "aid": aid, "profiles": ps, "count": len(ps), "memory": orNull(e.memory(ch))}, list, nil
}

func (e *Esim) Info() (out M, err error) {
	err = e.exclusive(func() error { out, _, err = e.read(); return err })
	return
}

var reNotDigit = regexp.MustCompile(`\D`)

func related(a, b string) bool {
	return a == b || strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

func resultText(t map[int]string, code int) string {
	if s, ok := t[code]; ok {
		return s
	}
	return fmt.Sprint(code)
}

func (e *Esim) Enable(iccid, reset string) (M, error) {
	want := reNotDigit.ReplaceAllString(iccid, "")
	if len(want) < 10 {
		return nil, bad("ICCID inválido")
	}
	type step struct {
		cmd  string
		wait int
	}
	seq, ok := map[string][]step{
		"cfun0": {{"AT+CFUN=0", 10}, {"AT+CFUN=1", 0}}, "cfun4": {{"AT+CFUN=4", 4}, {"AT+CFUN=1", 0}}, "cfun11": {{"AT+CFUN=1,1", 20}},
	}[reset]
	if !ok {
		return nil, bad("Tipo de reinício do modem inválido")
	}
	logs := []string{}
	var done M
	err := e.exclusive(func() error {
		target, err := e.enableOnChip(want)
		if err != nil {
			return err
		}
		if boolean(target["active"]) {
			done = M{"ok": true, "already_active": true, "iccid": target["iccid"], "log": []string{"Perfil já estava ativo."}}
			return nil
		}
		logs = append(logs, fmt.Sprintf("Perfil %s (%s) ativado no chip.", target["iccid"], target["provider"]),
			"Reiniciando o modem para carregar o perfil novo...")
		// CFUN=4 nao basta: ele mantem o SIM ligado e o modem segue no perfil antigo.
		for _, s := range seq {
			if _, err := e.m.atWait(s.cmd, 30*time.Second); err != nil {
				logs = append(logs, "Aviso no reset do modem: "+err.Error())
				break
			}
			if s.wait > 0 {
				e.m.sleep(time.Duration(s.wait) * time.Second)
			}
		}
		return nil
	})
	if err != nil || done != nil {
		return done, err
	}
	verified, cur := false, ""
	for range 10 {
		e.m.sleep(4 * time.Second)
		raw, err := e.m.atWait("AT+ICCID", 20*time.Second)
		if err != nil {
			continue
		}
		cur = or(find(reICCID, raw), cur)
		if cur != "" && related(cur, want) {
			verified = true
			break
		}
	}
	if verified {
		logs = append(logs, "Modem agora usa o perfil novo.")
	} else {
		logs = append(logs, "Modem ainda não confirmou o ICCID novo; pode levar alguns segundos ou exigir reset mais forte.")
	}
	return M{"ok": true, "verified": verified, "iccid": want, "modem_iccid": cur, "log": logs}, nil
}

var reICCID = regexp.MustCompile(`(\d{18,22})`)

func (e *Esim) enableOnChip(want string) (M, error) {
	ch, _, err := e.open()
	if err != nil {
		return nil, err
	}
	defer e.shut(ch)
	ps, err := e.profiles(ch)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		if id := str(p.m["iccid"]); id == "" || !related(id, want) {
			continue
		}
		if boolean(p.m["active"]) {
			return p.m, nil
		}
		// O identificador vai dentro de um A0; sem ele o eUICC responde 127.
		inner := append(encTLV(0xA0, encTLV(0x5A, p.raw)), 0x81, 1, 0)
		code, err := e.command(ch, encTLV(0xBF31, inner), "enable")
		if err != nil {
			return nil, err
		}
		if code != 0 {
			return nil, bad("eUICC recusou a troca: %s", resultText(map[int]string{
				1: "ICCID/AID não encontrado", 2: "perfil não estava desativado", 3: "proibido por regra de política",
				4: "reativação do mesmo perfil não permitida", 5: "cartão ocupado (CAT)", 127: "erro indefinido no eUICC",
			}, code))
		}
		return p.m, nil
	}
	return nil, bad("perfil com esse ICCID não está no chip")
}

var reFullICCID = regexp.MustCompile(`^\d{18,20}$`)

func byICCID(ps []profile, id string) *profile {
	for i := range ps {
		if ps[i].m["iccid"] == id {
			return &ps[i]
		}
	}
	return nil
}

// Delete apaga um perfil desativado, de forma definitiva. confirm = 4 ultimos digitos do ICCID.
func (e *Esim) Delete(iccid, confirm string) (out M, err error) {
	want := strings.TrimSpace(iccid)
	if !reFullICCID.MatchString(want) {
		return nil, bad("ICCID inválido: informe o número completo")
	}
	if strings.TrimSpace(confirm) != want[len(want)-4:] {
		return nil, bad("Confirmação não confere com os 4 últimos dígitos do ICCID")
	}
	err = e.exclusive(func() error {
		ch, _, err := e.open()
		if err != nil {
			return err
		}
		opened := true
		defer func() {
			if opened {
				e.shut(ch)
			}
		}()
		ps, err := e.profiles(ch)
		if err != nil {
			return err
		}
		n := 0
		for _, p := range ps {
			if p.m["iccid"] == want {
				n++
			}
		}
		if n != 1 { // comparacao exata, de proposito: nada de prefixo ao apagar
			return bad("perfil com esse ICCID não está no chip")
		}
		t := byICCID(ps, want)
		if t.m["state"] != "desativado" {
			return bad("Só dá para apagar um perfil desativado. Ative outro perfil antes.")
		}
		before := e.memory(ch)
		problem := ""
		if code, err := e.command(ch, encTLV(0xBF33, encTLV(0x5A, t.raw)), "delete"); err != nil {
			problem = err.Error()
			if !strings.HasPrefix(problem, "comando delete") {
				problem = "sem resposta do chip: " + problem
			}
		} else if code != 0 {
			problem = "eUICC recusou a exclusão: " + resultText(map[int]string{
				1: "ICCID/AID não encontrado", 2: "o perfil não está desativado",
				3: "proibido por regra de política do perfil", 127: "erro indefinido no eUICC",
			}, code)
		}
		// A lista do chip decide: a resposta pode se perder com o perfil ja apagado.
		e.shut(ch)
		opened = false
		ch, _, err = e.open()
		if err == nil {
			opened = true
			ps, err = e.profiles(ch)
		}
		if err != nil {
			return bad("Resultado incerto, releia o eSIM antes de tentar de novo (%s)", or(problem, err.Error()))
		}
		if byICCID(ps, want) != nil {
			return bad("%s", or(problem, "O chip respondeu OK, mas o perfil continua na lista"))
		}
		after := e.memory(ch)
		var freed any
		if before != nil && after != nil {
			freed = integer(after["free_nvm"]) - integer(before["free_nvm"])
		}
		out = M{"ok": true, "iccid": want, "provider": t.m["provider"], "memory": orNull(after), "freed": freed, "count": len(ps)}
		return nil
	})
	return
}

const nicknameMax = 64

func (e *Esim) Nickname(iccid, nickname string) (out M, err error) {
	want, name := strings.TrimSpace(iccid), strings.TrimSpace(nickname)
	for _, r := range name {
		if r != ' ' && !unicode.IsPrint(r) {
			return nil, bad("O apelido tem caracteres inválidos")
		}
	}
	if len(name) > nicknameMax {
		return nil, bad("Apelido longo demais: o limite é de %d bytes (acentos e emojis ocupam mais)", nicknameMax)
	}
	err = e.exclusive(func() error {
		ch, _, err := e.open()
		if err != nil {
			return err
		}
		defer e.shut(ch)
		ps, err := e.profiles(ch)
		if err != nil {
			return err
		}
		t := byICCID(ps, want)
		if t == nil {
			return bad("perfil com esse ICCID não está no chip")
		}
		code, err := e.command(ch, encTLV(0xBF29, append(encTLV(0x5A, t.raw), encTLV(0x90, []byte(name))...)), "de apelido")
		if err != nil {
			return err
		}
		if code != 0 {
			return bad("eUICC recusou o apelido: %s", resultText(map[int]string{1: "ICCID não encontrado", 127: "erro indefinido no eUICC"}, code))
		}
		if ps, err = e.profiles(ch); err != nil {
			return err
		}
		if t = byICCID(ps, want); t == nil || t.m["nickname"] != name {
			return bad("O chip respondeu OK, mas o apelido não mudou")
		}
		out = M{"ok": true, "iccid": want, "nickname": name}
		return nil
	})
	return
}

// --- avisos a operadora ---

var reHost = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

func (e *Esim) pending(ch int) ([]M, error) {
	b, sw, err := e.store(ch, encTLV(0xBF28, nil))
	if err != nil {
		return nil, err
	}
	if sw != "9000" || !complete(b, 0xBF28) {
		return nil, bad("O chip não devolveu a lista de avisos completa (SW %s); tente de novo", sw)
	}
	out := []M{}
	body, _ := findTag(b, 0xA0)
	for _, t := range parseTLVs(body) {
		if t.tag != 0xBF2F {
			continue
		}
		f, op := top(t.val), ""
		if v := f[0x81]; len(v) == 2 {
			op = map[byte]string{0x80: "install", 0x40: "enable", 0x20: "disable", 0x10: "delete"}[v[1]]
		}
		out = append(out, M{"seq": be(f[0x80]), "operation": op, "iccid": iccidDigits(f[0x5A]), "provider": "", "address": string(f[0x0C])})
	}
	sort.SliceStable(out, func(a, b int) bool { return integer(out[a]["seq"]) < integer(out[b]["seq"]) })
	return out, nil
}

func (e *Esim) Notifications() (out M, err error) {
	err = e.exclusive(func() error {
		_, ps, err := e.read()
		if err != nil {
			return err
		}
		ch, _, err := e.open()
		if err != nil {
			return err
		}
		defer e.shut(ch)
		list, err := e.pending(ch)
		if err != nil {
			return err
		}
		for _, n := range list {
			if p := byICCID(ps, str(n["iccid"])); p != nil {
				n["provider"] = p.m["provider"]
			}
		}
		// eid_match e profiles_match comparavam o painel com o lpac; aqui a leitura e uma so.
		out = M{"eid_match": true, "profiles_match": true, "notifications": list}
		return nil
	})
	return
}

func (e *Esim) sendOne(n M) error {
	seq, host := integer(n["seq"]), str(n["address"])
	if !reHost.MatchString(host) {
		return bad("endereço de servidor inválido no aviso")
	}
	seqTLV := encTLV(0x80, minimalInt(seq))
	ch, _, err := e.open()
	if err != nil {
		return err
	}
	b, sw, err := e.store(ch, encTLV(0xBF2B, encTLV(0xA0, seqTLV)))
	e.shut(ch) // nao segura o canal durante a internet
	if err != nil {
		return err
	}
	list, ok := findTag(b, 0xA0)
	if sw != "9000" || !complete(b, 0xBF2B) || !ok || len(parseTLVs(list)) != 1 {
		return bad("o chip não devolveu o aviso (SW %s)", sw)
	}
	code, err := e.post("https://"+host+"/gsma/rsp2/es9plus/handleNotification",
		toJSON(M{"pendingNotification": base64.StdEncoding.EncodeToString(list)}))
	if err != nil {
		return err
	}
	if code/100 != 2 {
		return fmt.Errorf("o servidor respondeu HTTP %d", code)
	}
	// So sai do chip depois que a operadora aceita.
	if ch, _, err = e.open(); err != nil {
		return fmt.Errorf("aceito pela operadora, mas não consegui removê-lo do chip: %w", err)
	}
	defer e.shut(ch)
	r, err := e.command(ch, encTLV(0xBF30, seqTLV), "remover aviso")
	if err == nil && r != 0 {
		err = fmt.Errorf("resultado %d", r)
	}
	if err != nil {
		return fmt.Errorf("aceito pela operadora, mas não consegui removê-lo do chip: %w", err)
	}
	return nil
}

func minimalInt(n int) []byte {
	b := []byte{byte(n)}
	for n >>= 8; n > 0; n >>= 8 {
		b = append([]byte{byte(n)}, b...)
	}
	if b[0]&0x80 != 0 { // INTEGER positivo
		b = append([]byte{0}, b...)
	}
	return b
}

func (e *Esim) jobState() string {
	e.jobMu.Lock()
	defer e.jobMu.Unlock()
	return str(e.job["state"])
}

func (e *Esim) Job() any {
	e.jobMu.Lock()
	defer e.jobMu.Unlock()
	if e.job == nil {
		return nil
	}
	return clone(e.job)
}

func (e *Esim) update(m M) {
	e.jobMu.Lock()
	defer e.jobMu.Unlock()
	for k, v := range m {
		e.job[k] = v
	}
}

func (e *Esim) log(s string) {
	e.jobMu.Lock()
	defer e.jobMu.Unlock()
	if l, ok := e.job["log"].([]string); ok {
		l = append(append([]string{}, l...), time.Now().Format("15:04:05 ")+s) // copia: Job() pode estar lendo a anterior
		e.job["log"] = l[max(0, len(l)-200):]
	}
}

// Send envia os avisos escolhidos, um a um, em segundo plano.
func (e *Esim) Send(seqs []int) (any, error) {
	want := map[int]bool{}
	for _, s := range seqs {
		want[s] = true
	}
	if len(want) == 0 {
		return nil, bad("Escolha ao menos um aviso")
	}
	return e.begin("notify", "notify", func() (any, error) {
		e.update(M{"pct": 10})
		list, err := e.readPending()
		if err != nil {
			return nil, err
		}
		var items []M
		for _, n := range list {
			if want[integer(n["seq"])] {
				items = append(items, n)
			}
		}
		if len(items) != len(want) {
			return nil, bad("A lista de avisos mudou; leia os avisos de novo")
		}
		return M{"notifications": e.sendAll(items, func(i int) { e.update(M{"pct": 10 + 90*(i+1)/len(items)}) })}, nil
	})
}
