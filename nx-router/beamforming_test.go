package main

import (
	"encoding/hex"
	"testing"
	"time"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("hex invalido: %v", err)
	}
	return b
}

func TestParseMtkCsi0x9015_MT6890AllRanks32Port(t *testing.T) {
	now := time.Unix(1700000000, 0)
	panel := BeamPanel{8, 2} // 32 portas (32x8)

	cases := []struct {
		name     string
		hex      string
		wantRank int
		wantI11  int
		wantI12  int
		wantI13  int
		wantI2   int
		wantCol  int
		wantRow  int
		wantW    int
	}{
		{
			name: "Rank 1 full 5-bit i1_1=20 i2=2",
			hex:  "06010000f11c00c8204051800200004805a000000000000000000000000000000000000000000000",
			wantRank: 1, wantI11: 20, wantI12: 2, wantI13: 0, wantI2: 2, wantCol: 20, wantRow: 2, wantW: 1,
		},
		{
			name: "Rank 2 full 5-bit i1_1=20 i2=1",
			hex:  "06010000f11c00c8604044810100004815a000000000000000000000000000000000000000000000",
			wantRank: 2, wantI11: 20, wantI12: 2, wantI13: 0, wantI2: 1, wantCol: 20, wantRow: 2, wantW: 1,
		},
		{
			name: "Rank 3 half-panel i1_1=10 -> col 20 width 2",
			hex:  "06010000961c00d8a0c0a580000000a875a000000000000000000000000000000000000000000000",
			wantRank: 3, wantI11: 10, wantI12: 2, wantI13: 3, wantI2: 0, wantCol: 20, wantRow: 2, wantW: 2,
		},
		{
			name: "Rank 4 half-panel i1_1=10 -> col 20 width 2",
			hex:  "06010000b60800a8e040a480010000a815a000000000000000000000000000000000000000000000",
			wantRank: 4, wantI11: 10, wantI12: 2, wantI13: 0, wantI2: 1, wantCol: 20, wantRow: 2, wantW: 2,
		},
	}

	svc := NewBeamforming(nil, nil)
	svc.now = func() time.Time { return now }

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recs := parseMtkCsi0x9015(mustHex(t, tc.hex), now)
			if len(recs) != 1 {
				t.Fatalf("esperava 1 registro CSI, obteve %d", len(recs))
			}
			rec := recs[0]
			if !rec.HasX1 || !rec.HasI2 {
				t.Fatalf("esperava X1 e I2 validos, obteve HasX1=%v HasI2=%v", rec.HasX1, rec.HasI2)
			}
			pr := decodeBeamPrecoder(rec, panel)
			if pr == nil {
				t.Fatalf("precoder nil para %+v", rec)
			}
			if pr.Rank != tc.wantRank || pr.I11 != tc.wantI11 || pr.I12 != tc.wantI12 || pr.I13 != tc.wantI13 || pr.I2 != tc.wantI2 {
				t.Fatalf("precoder=%+v, esperava rank=%d i1=%d/%d/%d i2=%d", pr, tc.wantRank, tc.wantI11, tc.wantI12, tc.wantI13, tc.wantI2)
			}
			if pr.Col != tc.wantCol || pr.Row != tc.wantRow || pr.Width != tc.wantW {
				t.Fatalf("grade=(col=%d row=%d w=%d), esperava (%d,%d,%d)", pr.Col, pr.Row, pr.Width, tc.wantCol, tc.wantRow, tc.wantW)
			}
			svc.onICDRecord(mtkCodeCsiNR, mustHex(t, tc.hex))
		})
	}

	snap := svc.Snapshot(false, "")
	pMap, ok := snap["panel"].(M)
	if !ok {
		t.Fatalf("esperava painel inferido automaticamente, obteve %#v", snap["panel"])
	}
	if pMap["key"] != "8x2" || pMap["ports"] != 32 {
		t.Fatalf("painel inferido incorreto: %#v (esperava 8x2 / 32p)", pMap)
	}
	trail, ok := snap["trail"].([]float64)
	if !ok || len(trail) != 32*8 {
		t.Fatalf("trail invalido: len=%d", len(trail))
	}
	if trail[2*32+20] <= 0.99 {
		t.Fatalf("pico da trilha deveria estar em (col=20,row=2), obteve %.3f", trail[2*32+20])
	}
}

func TestParseMtkCsi0x9015_V1PackedX1(t *testing.T) {
	// Vetor real 0x9015 v1 (Dimensity 800U): 2 registros, 2o com CQI=12, RI=2 (Rank 3), X1=0x45, i2=0
	hexV1 := "01020000681e12000000000000000000000000000000000000000000000000000000000069520ac9a0c02280" +
		"000000000000000000000000000000000000000000000000"
	recs := parseMtkCsi0x9015(mustHex(t, hexV1), time.Now())
	if len(recs) != 1 {
		t.Fatalf("esperava 1 registro valido em v1, obteve %d", len(recs))
	}
	r := recs[0]
	if r.Rank != 3 || !r.HasCQI || r.CQI != 12 || !r.HasX1 || r.X1 != 0x45 || !r.HasI2 || r.I2 != 0 {
		t.Fatalf("decodificacao v1 inesperada: %+v", r)
	}
}

func TestParseMtkPuschAndPucchV9(t *testing.T) {
	// 0x9011 v9: ver=9, carrier@19+4=0, count@27+5=1 (byte3=0x08 -> bits 27..31 = 1),
	// Path Loss@80+8 = byte 10 = 112 dB, Power@144+8 = byte 18 = 18 dBm, Transmitted Power@152+8 = byte 19 = 19 dBm
	pusch := make([]byte, 28)
	pusch[0] = 9
	pusch[3] = 1 << 3 // bit 27 = 1 => count = 1
	pusch[10] = 112   // path loss = 112 dB
	pusch[18] = 18    // power = +18 dBm
	pusch[19] = 19    // transmitted power = +19 dBm

	dbm, pl, ok := parseMtkPusch0x9011(pusch)
	if !ok || dbm != 19 || pl == nil || *pl != 112 {
		t.Fatalf("0x9011 v9 inesperado: dbm=%.1f pl=%v ok=%v", dbm, pl, ok)
	}

	// 0x900E v9: ver=9, carrier@19+4=0, count@27+5=1, Power@96+8 = byte 12 = -22 dBm, Transmitted Power@104+8 = byte 13 = -21 dBm
	pucch := make([]byte, 24)
	pucch[0] = 9
	pucch[3] = 1 << 3
	neg22, neg21 := int8(-22), int8(-21)
	pucch[12] = byte(neg22)
	pucch[13] = byte(neg21)

	pDbm, ok := parseMtkPucch0x900E(pucch)
	if !ok || pDbm != -21 {
		t.Fatalf("0x900E v9 inesperado: dbm=%.1f ok=%v", pDbm, ok)
	}
}

func TestBeamformingRat4GAndNSAHold(t *testing.T) {
	cur := time.Unix(1700000000, 0)
	rat := BeamRatContext{Mode: "5g_nsa", HasNR: true, IsNSA: true}
	svc := NewBeamforming(nil, func() BeamRatContext { return rat })
	svc.now = func() time.Time { return cur }

	// Alimenta um CSI valido (Rank 1, i1_1=20, i1_2=2)
	svc.onICDRecord(mtkCodeCsiNR, mustHex(t, "06010000f11c00c8204051800200004805a000000000000000000000000000000000000000000000"))
	snap1 := svc.Snapshot(false, "8x2")
	if snap1["precoder"] == nil || snap1["held"] != false {
		t.Fatalf("esperava precoder ativo sem hold, obteve %#v", snap1["precoder"])
	}

	// Avanca 15s (acima da janela de 5s) em 5G NSA -> deve preservar ultima leitura com held=true
	cur = cur.Add(15 * time.Second)
	snap2 := svc.Snapshot(false, "")
	if snap2["precoder"] == nil || snap2["held"] != true {
		t.Fatalf("esperava precoder preservado em 5G NSA (held=true), obteve precoder=%v held=%v", snap2["precoder"], snap2["held"])
	}

	// Cai para 4G LTE puro -> deve indicar nr_available=false e precoder=nil
	rat = BeamRatContext{Mode: "4g", HasNR: false, Is4G: true}
	snap3 := svc.Snapshot(false, "")
	if snap3["nr_available"] != false || snap3["precoder"] != nil {
		t.Fatalf("esperava 4G indisponivel, obteve nr_available=%v precoder=%v", snap3["nr_available"], snap3["precoder"])
	}
}

func TestMergeMtkFilterFrame(t *testing.T) {
	// Monta quadro reqType=7 (setFilter) para kind=1 cobrindo 0x9000..0x903F com bitmap zerado
	ask := make([]byte, 7+8)
	ask[0] = 15
	ask[2] = 1
	ask[3] = 0x00
	ask[4] = 0x90
	ask[5] = 0x3F
	ask[6] = 0x90
	frame := mtkBuildRequest(7, 5, ask)

	merged := mergeMtkFilterFrame(frame, []int{mtkCodeCsiNR, mtkCodePuschNR})
	// Verifica que os bits de 0x9015 (offset 21 -> byte 2 bit 5) e 0x9011 (offset 17 -> byte 2 bit 1) foram setados
	bm := merged[36+7:]
	if (bm[21>>3]&(1<<(21&7))) == 0 || (bm[17>>3]&(1<<(17&7))) == 0 {
		t.Fatalf("bits 0x9015/0x9011 nao foram injetados no filtro mesclado: %x", bm)
	}
}
