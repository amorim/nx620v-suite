package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
)

func buildMinimalAnatelV2(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	putUVar := func(v uint64) {
		var tmp [10]byte
		n := binary.PutUvarint(tmp[:], v)
		b.Write(tmp[:n])
	}
	putSVar := func(v int64) {
		u := uint64((v << 1) ^ (v >> 63))
		putUVar(u)
	}
	putStr := func(s string) {
		putUVar(uint64(len(s)))
		b.WriteString(s)
	}
	putTbl := func(items []string) {
		putUVar(uint64(len(items)))
		for _, it := range items {
			putStr(it)
		}
	}

	b.WriteString("ANATEL1\x00")
	_ = binary.Write(&b, binary.LittleEndian, uint16(2))
	_ = binary.Write(&b, binary.LittleEndian, int64(1735000000))
	_ = binary.Write(&b, binary.LittleEndian, int32(2)) // 2 sites

	putTbl([]string{"SC", "SP"})
	putTbl([]string{"TELEFONICA BRASIL S.A.", "TIM S A"})
	putTbl([]string{"Florianopolis", "Sao Paulo"})
	putTbl([]string{"N78", "B3"})
	putTbl([]string{"EQ-AIR6449"})
	putTbl([]string{"ANT-1"})
	putTbl([]string{"2025-01-01"})
	putTbl([]string{"SA"})

	// Equipments (1 massive MIMO Ericsson)
	putUVar(1)
	putStr("EQ-AIR6449")
	putStr("Ericsson")
	putStr("64T64R")
	b.WriteByte(1) // massive=true
	putUVar(1)
	putStr("AIR 6449 B78")

	// Site 1: SC, VIVO, lat=-27.595000, lon=-48.548000, NR N78 sector az=180
	putUVar(1001)
	putUVar(0) // SC
	putUVar(0) // VIVO
	putUVar(0) // Florianopolis
	putStr("Av Beira Mar 100")
	_ = binary.Write(&b, binary.LittleEndian, int32(-27595000))
	_ = binary.Write(&b, binary.LittleEndian, int32(-48548000))
	b.WriteByte(1) // tech_mask NR
	b.WriteByte(1) // 1 tech
	b.WriteByte(0) // NR
	b.WriteByte(1) // 1 band
	putUVar(0)     // N78
	b.WriteByte(1 | 2)
	putUVar(2000)  // 200.0 W
	putUVar(0)     // EQ-AIR6449
	b.WriteByte(0) // 0 carriers
	b.WriteByte(1) // 1 sector
	_ = binary.Write(&b, binary.LittleEndian, uint16(180))
	b.WriteByte(1 | 4) // beamwidth + tilt
	putUVar(650)       // 65.0 deg
	putSVar(-40)       // -4.0 deg
	b.WriteByte(1)     // 1 sector band
	putUVar(0)         // N78

	// Site 2: SP, TIM, lat=-23.550000, lon=-46.633000, LTE B3
	putUVar(500) // sid = 1501
	putUVar(1)   // SP
	putUVar(1)   // TIM
	putUVar(1)   // Sao Paulo
	putStr("Av Paulista 500")
	_ = binary.Write(&b, binary.LittleEndian, int32(-23550000))
	_ = binary.Write(&b, binary.LittleEndian, int32(-46633000))
	b.WriteByte(2) // tech_mask LTE
	b.WriteByte(1) // 1 tech
	b.WriteByte(1) // LTE
	b.WriteByte(1) // 1 band
	putUVar(1)     // B3
	b.WriteByte(0)
	b.WriteByte(0)
	b.WriteByte(0)

	return b.Bytes()
}

func TestAnatelDecodeSQLiteAndEstimate(t *testing.T) {
	raw := buildMinimalAnatelV2(t)
	eqs, sites, genAt, err := decodeAnatelStream(bytes.NewReader(raw), []string{"SC"})
	if err != nil {
		t.Fatalf("decodeAnatelStream(SC): %v", err)
	}
	if genAt != 1735000000 || len(eqs) != 1 || len(sites) != 1 || sites[0].UF != "SC" || sites[0].HasMassive != 1 {
		t.Fatalf("unexpected decoded SC data: eqs=%d sites=%+v", len(eqs), sites)
	}

	s, _, h := newTest(t)
	// Test all UFs import + SQLite queries + tower estimation
	eqsAll, sitesAll, _, err := decodeAnatelStream(bytes.NewReader(raw), nil)
	if err != nil || len(sitesAll) != 2 {
		t.Fatalf("decode all: err=%v len=%d", err, len(sitesAll))
	}
	n, err := s.data.ReplaceAnatelData(eqsAll, sitesAll, map[string]string{"ufs_synced": "ALL"}, nil)
	if err != nil || n != 2 {
		t.Fatalf("ReplaceAnatelData: n=%d err=%v", n, err)
	}

	code, b := call(t, h, "GET", "/api/anatel/status", testPIN, "")
	if code != 200 || !strings.Contains(b, `"total_sites":2`) || !strings.Contains(b, `"equipment_count":1`) {
		t.Fatalf("anatel status: %d %s", code, b)
	}
	code, b = call(t, h, "GET", "/api/anatel/sites?uf=SC&tech=5G&band=n78&massive_mimo=true", testPIN, "")
	if code != 200 || !strings.Contains(b, `"count":1`) || !strings.Contains(b, `"Florianopolis"`) {
		t.Fatalf("anatel sites filter: %d %s", code, b)
	}
	// User positioned slightly south of Site 1 (matches azimuth 180 deg)
	code, b = call(t, h, "GET", "/api/anatel/estimate?lat=-27.605&lon=-48.548&operator=Vivo&tech=5G%20SA&band=n78&radius_km=10", testPIN, "")
	if code != 200 || !strings.Contains(b, `"station_id":1001`) || !strings.Contains(b, `"matched_band":true`) {
		t.Fatalf("anatel estimate: %d %s", code, b)
	}
}

func TestSpeedtestStatusHistoryAndLANEndpoints(t *testing.T) {
	s, _, h := newTest(t)
	s.sp.ooklaBin = s.tmp + "/speedtest"
	s.sp.ooklaCA = s.tmp + "/cacert.pem"

	// Status & EULA
	code, b := call(t, h, "GET", "/api/speedtest/status", testPIN, "")
	if code != 200 || !strings.Contains(b, `"lan_mode":"browser"`) {
		t.Fatalf("speedtest status: %d %s", code, b)
	}
	code, b = call(t, h, "POST", "/api/speedtest/eula", testPIN, `{"accepted":true}`)
	if code != 200 || !strings.Contains(b, `"eula_accepted":true`) {
		t.Fatalf("eula: %d %s", code, b)
	}

	// Browser LAN endpoints: ping, dl, ul, record
	code, b = call(t, h, "GET", "/api/speedtest/lan/ping", testPIN, "")
	if code != 200 || !strings.Contains(b, `"ok":true`) {
		t.Fatalf("lan ping: %d %s", code, b)
	}
	code, b = call(t, h, "GET", "/api/speedtest/lan/dl?mb=1", testPIN, "")
	if code != 200 || len(b) != 1024*1024 {
		t.Fatalf("lan dl: %d len=%d", code, len(b))
	}
	code, b = call(t, h, "POST", "/api/speedtest/lan/ul", testPIN, strings.Repeat("A", 128*1024))
	if code != 200 || !strings.Contains(b, `"bytes":131072`) {
		t.Fatalf("lan ul: %d %s", code, b)
	}
	code, b = call(t, h, "POST", "/api/speedtest/lan/record", testPIN, `{"iface":"rai0","dl_mbps":912.5,"ul_mbps":845.2,"ping_ms":2.1,"jitter_ms":0.4,"duration_secs":5,"streams":4,"note":"teste 160mhz"}`)
	if code != 200 || !strings.Contains(b, `"dl_mbps":912.5`) {
		t.Fatalf("lan record: %d %s", code, b)
	}

	// History list, patch note, export CSV & JSON, delete
	code, b = call(t, h, "GET", "/api/speedtest/history?kind=lan", testPIN, "")
	if code != 200 || !strings.Contains(b, `"teste 160mhz"`) {
		t.Fatalf("history list: %d %s", code, b)
	}
	var hist struct {
		Runs []struct{ ID int64 } `json:"runs"`
	}
	_ = json.Unmarshal([]byte(b), &hist)
	if len(hist.Runs) != 1 {
		t.Fatalf("expected 1 run, got %d", len(hist.Runs))
	}
	code, _ = call(t, h, "PATCH", "/api/speedtest/history/1", testPIN, `{"note":"atualizada"}`)
	if code != 200 {
		t.Fatalf("patch note: %d", code)
	}
	code, b = call(t, h, "GET", "/api/speedtest/history/export?format=csv", testPIN, "")
	if code != 200 || !strings.Contains(b, "atualizada") || !strings.Contains(b, "912.5") {
		t.Fatalf("export csv: %d %s", code, b)
	}
	code, _ = call(t, h, "DELETE", "/api/speedtest/history/1", testPIN, "")
	if code != 200 {
		t.Fatalf("delete run: %d", code)
	}
	code, b = call(t, h, "GET", "/api/speedtest/history", testPIN, "")
	if code != 200 || !strings.Contains(b, `"runs":[]`) {
		t.Fatalf("history empty after delete: %d %s", code, b)
	}
}

func TestSpeeddStartCmdPositionalArgs(t *testing.T) {
	cmd := speeddStartCmd("/var/tmp/nx_speedd", 5201, "192.168.1.1")
	if strings.Contains(cmd, " -p ") {
		t.Fatalf("nx_speedd does not accept -p flag: %s", cmd)
	}
	if !strings.Contains(cmd, "/var/tmp/nx_speedd 5201 192.168.1.1 180") {
		t.Fatalf("unexpected positional invocation: %s", cmd)
	}
	fallback := speeddStartCmd("/var/tmp/nx_speedd", 0, "")
	if !strings.Contains(fallback, "/var/tmp/nx_speedd 5201 0.0.0.0 180") {
		t.Fatalf("unexpected fallback invocation: %s", fallback)
	}
}
