package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testPIN = "pin-de-teste"

// simRouter responde como um NX620v; todos os valores sao inventados.
type simRouter struct{ runs, at atomic.Int64 }

var simAnswers = map[string]string{
	"UP": "8123.45 100.0", "FAN": "FAN0 0 0 0 0 0\nFAN1 0 0 0 0 1\nFAN2 0 0 0 0 0", "FANRPM": "2650", "WANIF": "ccmni2",
	"IP": "IF=ccmni2\n inet addr:10.20.30.40  Mask:255.0.0.0\n inet6 addr: 2001:db8::5/64 Scope:Global", "MDOG": "812:S",
	"PORTS":  "eth0:up:1:0x1003\neth1:down:0:0x1003\nra0:up:1:0x1003\nrai0:up:1:0x1003\nccmni2:unknown:1:0x91",
	"ETHPHY": "0 1 0\n- 1000M -\n- FD -", "ETHBR": "port=1 dev=eth0.3 group=0\nport=2 dev=eth0.4 group=0", "ETH1": "link: 0",
	"THERM": "thermal_zone0:soc_max:61200\nthermal_zone1:nrpa_ntc:52300\nthermal_zone2:ltepa_ntc:49000\nthermal_zone3:soc_dram_ntc:55500",
	"THROT": "cooling_device0:thermal-cpufreq-0:0:5\nCPU_MAX_HW:2000000\nCPU_MAX_CUR:2000000", "TRIPS": "soc_max:passive:95000",
	"WPORTS": "ra0:up:1:0x1003\nrai0:up:1:0x1003", "WSTAT0": "CurrentTemperature = 47\nChannel Utilization = 90",
	"WSTAT1": "CurrentTemperature = 58\nChannel Utilization = 12", "WDAT0": "Channel=6\nHT_BW=1\nTxPower=100\nSSID1=Rede Simulada",
	"WDAT1": "Channel=36\nHT_BW=1\nVHT_BW=1\nTxPower=100\nSSID1=Rede Simulada 5G", "DEVINFO": "BBA Platform version: 3.0",
	"ERAT": "+ERAT: 11,0,19", "E5GOPT": "+E5GOPT: 7", "LCK": "+EMMCHLCK: 0", "CEREG": "+CEREG: 2,1", "C5G": "+C5GREG: 2,1",
	"ECELL":    `+ECELL: 2,11,"00ABC1234","1A2B",724,11,321,70,63,0,0,0,83,0,0,640000,11,"FFFFFFF","FFFF",724,11,77,55,50,0,0,0,40,0,0,640000`,
	"EDMFCA":   `+EDMFAPP: 6,4,"NR PCC",78,321,640000,11,11,4,1,3,4,2,18,24,12,0,0,13,0,240,0,0,1`,
	"EDMFMEAS": `+EDMFAPP: 6,10,"NR PCC",1,1,60,70,63,0,0,60,17,0,83,40`,
	"EPBSEH":   `+EPBSEH: "0000009a","00000091","880800D5000007A0","080800D5000001A000003000"`,
}

func (s *simRouter) Run(script string, _ time.Duration) (string, error) {
	n := s.runs.Add(1)
	if !strings.Contains(script, "__B_UP__") {
		if strings.Contains(script, "send_at_cmd") {
			s.at.Add(1)
		}
		return "AT response:\r\n+CSQ: 20,99\r\n\r\nOK\r\n", nil
	}
	var o strings.Builder
	for _, m := range reMarker.FindAllStringSubmatch(script, -1) {
		a := simAnswers[m[1]]
		if m[1] == "SYS" {
			a = fmt.Sprintf("cpu  %d 0 200 %d 0 0 0 0\nMemTotal: 850000 kB\nMemAvailable: 420000 kB\nccmni2: %d 0 0 0 0 0 0 0 %d 0\nCPU_KHZ:1400000\nCPU_GOV:schedutil\nCT_CNT:120\nCT_MAX:65536",
				n*50, 9000+n*300, n*9_000_000, n*1_200_000)
		}
		fmt.Fprintf(&o, "__B_%s__\n%s\n", m[1], a)
	}
	return o.String(), nil
}

func newTest(t *testing.T) (*Server, *simRouter, *httptest.Server) {
	st, err := openStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Update(func(c *Config) { c.PIN = testPIN }); err != nil {
		t.Fatal(err)
	}
	sim := &simRouter{}
	s, err := NewServer(st, NewModem(sim), &fakeDM{})
	if err != nil {
		t.Fatal(err)
	}
	s.tmp = t.TempDir()
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		h.Close()
		s.Close()
	})
	return s, sim, h
}

func call(t *testing.T, h *httptest.Server, method, path, pin, body string, hdr ...string) (int, string) {
	t.Helper()
	r, _ := http.NewRequest(method, h.URL+path, strings.NewReader(body))
	if pin != "" {
		r.Header.Set("X-UI-Pin", pin)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestRotas(t *testing.T) {
	s, sim, h := newTest(t)
	for _, c := range []struct {
		method, path, pin, body string
		code                    int
		has                     string
	}{
		{"GET", "/", "", "", 200, `id="root"`},
		{"GET", "/static/nada.js", "", "", 404, ""},
		{"GET", "/static/../../go.mod", "", "", 404, ""},
		{"GET", "/api/auth/check", "", "", 200, `"authorized":false`},
		{"GET", "/api/auth/check", testPIN, "", 200, `"authorized":true`},
		{"GET", "/api/bootstrap", "", "", 401, "PIN"},
		{"GET", "/api/bootstrap", testPIN, "", 200, `"ui_pin":"••••"`},
		{"GET", "/api/nao-existe", "", "", 401, "PIN"},
		{"POST", "/api/speedtest/run", testPIN, "", 501, "painel do PC"},
		{"DELETE", "/api/sessions/1", testPIN, "", 404, "não encontrada"},
		{"POST", "/api/esim/download", testPIN, `{"code":"x"}`, 400, "inválido"},
		{"POST", "/api/suites/hwnat", testPIN, "{}", 400, "enabled"},
		{"POST", "/api/wifi/txpower-live", testPIN, `{"iface":"ra0"}`, 400, "percent"},
		{"POST", "/api/radio/lock-5g", testPIN, `{"enable":true}`, 400, ""},
		{"GET", "/api/hw/pcap?duration=99", testPIN, "", 400, "Duração"},
		{"GET", "/api/presets", testPIN, "", 200, `"presets":[{`},
		{"GET", "/api/rf/calc?channel=3425", testPIN, "", 200, `"B7 (2600 MHz)"`},
		{"GET", "/api/telemetry", testPIN, "", 200, `"tech_badge":"5G SA"`},
		{"POST", "/api/eng/at", testPIN, `{"cmd":"AT+CSQ"}`, 200, `"output":"+CSQ: 20,99\nOK"`},
		{"POST", "/api/eng/at", testPIN, `{"cmd":" "}`, 400, "vazio"},
		{"POST", "/api/eng/at", testPIN, `{"cmd":"AT\nreboot"}`, 400, "quebras"},
		{"POST", "/api/eng/at", testPIN, `{"cmd":"at+egmc=0,\"mpr_ctrl\""}`, 400, "bloqueado"},
		{"POST", "/api/eng/at", testPIN, `{`, 400, "inválido"},
		{"POST", "/api/eng/esbp", testPIN, `{"action":"set","name":"X","value":"1;reboot"}`, 400, "inteiro"},
		{"POST", "/api/settings", testPIN, `{"ui_pin":"12"}`, 400, "PIN precisa"},
		{"POST", "/api/settings", testPIN, `{"antenna_lat":"99"}`, 400, "Latitude"},
	} {
		code, b := call(t, h, c.method, c.path, c.pin, c.body)
		if code != c.code || !strings.Contains(b, c.has) {
			t.Errorf("%s %s: %d %.200s", c.method, c.path, code, b)
		}
	}
	if n := sim.at.Load(); n != 1 {
		t.Errorf("so um comando AT devia chegar ao modem, foram %d", n)
	}
	if code, _ := call(t, h, "GET", "/api/bootstrap", testPIN, "", "Origin", "http://outro.example"); code != 403 {
		t.Error("origem externa aceita: ", code)
	}
	if code, _ := call(t, h, "POST", "/api/settings", testPIN, `{"ui_pin":"outro-pin","poll_interval_sec":99}`); code != 200 {
		t.Error("troca de PIN: ", code)
	}
	re, err := openStore(s.store.path)
	if err != nil || re.Get().PIN != "" || !verifyConfigPIN(re.Get(), "outro-pin") || re.Get().Poll != 15 {
		t.Error("configuracao nao foi salva com hash PBKDF2")
	}
	if code, _ := call(t, h, "GET", "/api/bootstrap", testPIN, ""); code != 401 {
		t.Error("PIN antigo ainda aceito")
	}
	if code, _ := call(t, h, "GET", "/api/bootstrap", "outro-pin", ""); code != 200 {
		t.Error("PIN novo com hash PBKDF2 nao foi aceito: ", code)
	}
}

func TestBloqueioDePIN(t *testing.T) {
	_, _, h := newTest(t)
	for range 20 { // o mesmo PIN antigo repetido pela pagina nao bloqueia
		if code, _ := call(t, h, "GET", "/api/bootstrap", "antigo", ""); code != 401 {
			t.Fatal(code)
		}
	}
	for i := range maxFails {
		call(t, h, "GET", "/api/bootstrap", fmt.Sprint("chute", i), "")
	}
	if code, _ := call(t, h, "GET", "/api/bootstrap", testPIN, ""); code != 429 {
		t.Error("devia bloquear apos muitas tentativas: ", code)
	}
}

func TestShellEscapa(t *testing.T) {
	if q := shQuote(`AT'; reboot; '`); q != `'AT'"'"'; reboot; '"'"''` {
		t.Error(q)
	}
}

var wsPath = "/ws/telemetry"

func dialWS(t *testing.T, h *httptest.Server, pin string) (net.Conn, *bufio.Reader) {
	t.Helper()
	c, err := net.Dial("tcp", h.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	fmt.Fprintf(c, "GET %s?pin=%s HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n", wsPath, pin)
	r := bufio.NewReader(c)
	res, err := http.ReadResponse(r, nil)
	if err != nil || res.StatusCode != 101 || res.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatal("handshake: ", res, err)
	}
	return c, r
}

func readFrame(t *testing.T, r *bufio.Reader) (byte, []byte) {
	t.Helper()
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		t.Fatal(err)
	}
	n := int(h[1])
	if n == 126 {
		var b [2]byte
		io.ReadFull(r, b[:])
		n = int(binary.BigEndian.Uint16(b[:]))
	} else if n == 127 {
		var b [8]byte
		io.ReadFull(r, b[:])
		n = int(binary.BigEndian.Uint64(b[:]))
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(r, p); err != nil {
		t.Fatal(err)
	}
	return h[0] & 15, p
}

func sendText(c net.Conn, s string) {
	f := []byte{0x81, 0x80 | byte(len(s)), 1, 2, 3, 4}
	for i := range len(s) {
		f = append(f, s[i]^byte(i%4+1))
	}
	c.Write(f)
}

func TestTelemetriaAoVivo(t *testing.T) {
	s, sim, h := newTest(t)
	if _, err := s.fan.setMode(fanReq{Mode: "factory"}); err != nil {
		t.Fatal(err)
	}
	sim.runs.Store(0)
	stop := make(chan struct{})
	defer close(stop)
	go s.Loop(stop)
	time.Sleep(200 * time.Millisecond)
	if sim.runs.Load() != 0 {
		t.Error("consultou o roteador sem nenhuma pagina aberta")
	}
	_, r := dialWS(t, h, "errado")
	if op, p := readFrame(t, r); op != 8 || binary.BigEndian.Uint16(p) != 4401 {
		t.Error("PIN errado devia fechar com 4401: ", op, p)
	}
	c, r := dialWS(t, h, testPIN)
	op, p := readFrame(t, r)
	var m struct {
		Type string
		Data struct {
			IPv4    string
			Serving M
		}
	}
	if err := json.Unmarshal(p, &m); err != nil || op != 1 || m.Type != "telemetry" || m.Data.IPv4 != "10.20.30.40" || m.Data.Serving["band"] != "n78" {
		t.Fatalf("telemetria: %v %d %.200s", err, op, p)
	}
	sendText(c, `{"type":"client_state","tab":"live","visible":false}`)
	time.Sleep(300 * time.Millisecond)
	n := sim.runs.Load()
	time.Sleep(2500 * time.Millisecond)
	if sim.runs.Load() != n {
		t.Error("continuou consultando com a aba oculta")
	}
	sendText(c, "ping")
	for {
		if _, p := readFrame(t, r); string(p) == `{"type":"pong"}` {
			break
		}
	}
}

// TestDemonstracao abre a pagina com o roteador simulado; so roda com NX_SIM_ADDR definido.
func TestDemonstracao(t *testing.T) {
	addr := os.Getenv("NX_SIM_ADDR")
	if addr == "" {
		t.Skip("defina NX_SIM_ADDR")
	}
	s, _, _ := newTest(t)
	go s.Loop(nil)
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("simulado em", addr)
	http.Serve(l, s.Handler())
}

type fakeDM struct{ calls []string }

func (f *fakeDM) DM(oid, op string, d Fields) (M, error) {
	f.calls = append(f.calls, fmt.Sprint(oid, ":", op, " ", d.M()))
	return M{"success": true, "errorcode": float64(0), "data": M{}}, nil
}

func (f *fakeDM) Session(g func(dmFunc)) { g(f.DM) }
