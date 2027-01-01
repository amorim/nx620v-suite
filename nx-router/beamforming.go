package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	mtkFrameMagic    = uint32(0x10EFCAAC)
	mtkFrameMaxLen   = 4 << 20
	mtkRbufMax       = 256 << 10
	beamTrailWindow  = 10 * time.Second
	beamHoldWindow   = 5 * time.Second
	beamIdleTimeout  = 20 * time.Second
	beamMaxHistory   = 512
	beamDefaultPort  = 10001
	mtkCodeServingNR    = 0x9001
	mtkCodePucchNR      = 0x900E
	mtkCodePuschNR      = 0x9011
	mtkCodeCsiNR        = 0x9015
	mtkCodeCsiRsNR      = 0x9016
	mtkCodePuschStatsNR = 0x9037
	beamPowerWindow     = 4 * time.Second
)

var beamRecordIDs = []int{
	mtkCodeServingNR,
	mtkCodePucchNR,
	mtkCodePuschNR,
	mtkCodeCsiNR,
	mtkCodeCsiRsNR,
	mtkCodePuschStatsNR,
}

var mtkSyncBytes = []byte{0xAC, 0xDB, 0xCF, 0xE5}

// BeamPanel representa um painel de antenas Type I Single-Panel (3GPP TS 38.214 Tabela 5.2.2.2.1-2).
type BeamPanel struct {
	N1 int `json:"n1"`
	N2 int `json:"n2"`
}

func (p BeamPanel) Ports() int { return 2 * p.N1 * p.N2 }
func (p BeamPanel) Cols() int  { return p.N1 * 4 }
func (p BeamPanel) Rows() int {
	if p.N2 > 1 {
		return p.N2 * 4
	}
	return 1
}
func (p BeamPanel) Key() string { return fmt.Sprintf("%dx%d", p.N1, p.N2) }

var standardBeamPanels = []BeamPanel{
	{2, 1}, {4, 1}, {2, 2}, {4, 2}, {8, 1}, {4, 4}, {8, 2},
}

func parseBeamPanel(s string) (BeamPanel, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, p := range standardBeamPanels {
		if p.Key() == s {
			return p, true
		}
	}
	return BeamPanel{}, false
}

// BeamCSI amostra individual decodificada do registro ICD 0x9015 (NL1 CSI Report).
type BeamCSI struct {
	At       time.Time
	Carrier  int
	Rank     int
	CQI      int
	HasCQI   bool
	CRI      int
	HasCRI   bool
	HasX1    bool
	X1       int
	I2       int
	HasI2    bool
	HasSep   bool
	SepI11   int
	SepI12   int
	HasSep12 bool
	SepI13   int
	HasSep13 bool
}

// BeamPrecoder precodificador mapeado na grade 2D do painel (3GPP TS 38.214 5.2.2.2.1).
type BeamPrecoder struct {
	Rank      int  `json:"rank"`
	CQI       *int `json:"cqi,omitempty"`
	CRI       *int `json:"cri,omitempty"`
	I11       int  `json:"i1_1"`
	I12       int  `json:"i1_2"`
	I13       int  `json:"i1_3"`
	I2        int  `json:"i2"`
	Col       int  `json:"col"`
	Row       int  `json:"row"`
	Width     int  `json:"width"`
	SecondCol *int `json:"second_col,omitempty"`
	SecondRow *int `json:"second_row,omitempty"`
	Halved    bool `json:"halved"`
}

// BeamSSB leitura de um feixe SSB da celula servidora (0x9001).
type BeamSSB struct {
	SSB     int     `json:"ssb"`
	Serving bool    `json:"serving"`
	RSRP    float64 `json:"rsrp"`
	RSRQ    *int    `json:"rsrq,omitempty"`
	SINR    *int    `json:"sinr,omitempty"`
	At      time.Time
}

type BeamCell struct {
	PCI    int `json:"pci"`
	NARFCN int `json:"narfcn"`
	Band   int `json:"band"`
}

type beamPowerSample struct {
	at  time.Time
	dbm float64
}

// BeamRatContext informa ao leitor o estado RAT/CA atual da telemetria (4G puro vs 5G NSA vs 5G SA).
type BeamRatContext struct {
	Mode   string // "4g", "5g_nsa", "5g_sa", "other", ""
	HasNR  bool
	IsNSA  bool
	Is4G   bool
}

type BeamformingService struct {
	hub     *DiagHub
	ratFn   func() BeamRatContext
	now     func() time.Time
	port    int

	mu             sync.Mutex
	running        bool
	connected      bool
	endpoint       string
	modemHW        string
	modemSW        string
	lastErr        string
	lastPoll       time.Time
	stopCh         chan struct{}
	parser         *mtkStreamParser
	handshakeDone  bool
	cell           *BeamCell
	ssbs           map[int]BeamSSB
	csis           []BeamCSI
	puschSamples   []beamPowerSample
	pucchSamples   []beamPowerSample
	lastPusch      *float64
	lastPuschAt    time.Time
	lastPucch      *float64
	lastPucchAt    time.Time
	lastPathLoss   *int
	csirsRSRP      *int
	csirsSINR      *int
	inferredPanel  *BeamPanel
	manualPanel    *BeamPanel
	heldPrecoder   *BeamPrecoder
	heldPrecoderAt time.Time

	// Evidencias acumuladas na celula atual para inferencia automatica de N1 x N2
	seenN2        int
	seenMaxI11F   int // maior i1,1 em Rank 1-2 (painel inteiro)
	seenMaxI11H   int // maior i1,1 em Rank 3-4
	seenHalfProof bool
	seenFullI11   map[int]bool
}

func NewBeamforming(hub *DiagHub, ratFn func() BeamRatContext) *BeamformingService {
	if hub == nil {
		hub = NewDiagHub(lanIP, beamRecordIDs)
	}
	svc := &BeamformingService{
		hub:         hub,
		ratFn:       ratFn,
		now:         time.Now,
		port:        beamDefaultPort,
		ssbs:        map[int]BeamSSB{},
		seenFullI11: map[int]bool{},
	}
	svc.parser = newMtkStreamParser(svc.onICDRecord)
	return svc
}

func (b *BeamformingService) Close() {
	b.Stop()
}

// Stop encerra o consumo interno imediatamente (CPU 0% na decodificacao; clientes externos no hub nao sao afetados).
func (b *BeamformingService) Stop() {
	b.mu.Lock()
	ch := b.stopCh
	b.running = false
	b.connected = false
	b.handshakeDone = false
	b.stopCh = nil
	b.mu.Unlock()
	if ch != nil {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
	if b.hub != nil {
		b.hub.SetInternalActive(false, nil)
	}
}

// TxPowers retorna a potencia real PUSCH e PUCCH (dBm) lida da camada fisica nos ultimos 8s, se disponivel.
func (b *BeamformingService) TxPowers() (pusch *float64, pucch *float64, pathLoss *int) {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lastPusch != nil && now.Sub(b.lastPuschAt) <= 8*time.Second {
		v := *b.lastPusch
		pusch = &v
	}
	if b.lastPucch != nil && now.Sub(b.lastPucchAt) <= 8*time.Second {
		v := *b.lastPucch
		pucch = &v
	}
	if b.lastPathLoss != nil && now.Sub(b.lastPuschAt) <= 8*time.Second {
		v := *b.lastPathLoss
		pathLoss = &v
	}
	return pusch, pucch, pathLoss
}

func (b *BeamformingService) ensureRunning() {
	b.mu.Lock()
	b.lastPoll = b.now()
	if b.running {
		b.mu.Unlock()
		return
	}
	ch := make(chan struct{})
	b.running = true
	b.stopCh = ch
	b.lastErr = ""
	b.handshakeDone = false
	b.parser = newMtkStreamParser(b.onICDRecord)
	b.mu.Unlock()

	b.hub.SetInternalActive(true, b.onStreamChunk)
	go b.watchdogLoop(ch)
}

func (b *BeamformingService) onStreamChunk(data []byte) {
	b.mu.Lock()
	p := b.parser
	b.mu.Unlock()
	if p != nil {
		p.feed(data)
	}
}

func (b *BeamformingService) watchdogLoop(stopCh chan struct{}) {
	defer func() {
		b.hub.SetInternalActive(false, nil)
		b.mu.Lock()
		if b.stopCh == stopCh {
			b.running = false
			b.connected = false
			b.handshakeDone = false
			b.stopCh = nil
		}
		b.mu.Unlock()
	}()

	tk := time.NewTicker(400 * time.Millisecond)
	defer tk.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-tk.C:
		}
		b.mu.Lock()
		idle := b.now().Sub(b.lastPoll) > beamIdleTimeout
		hsDone := b.handshakeDone
		b.mu.Unlock()
		if idle {
			return
		}
		upConn, upEP, upErr := b.hub.UpstreamStatus()
		b.mu.Lock()
		b.connected = upConn
		b.endpoint = upEP
		b.lastErr = upErr
		if !upConn {
			b.handshakeDone = false
		}
		b.mu.Unlock()

		// Se o upstream esta conectado e ainda nao fizemos handshake (e nao ha cliente externo comandando), programa filtros leves
		if upConn && !hsDone {
			if b.hub.HasExternalClients() {
				b.mu.Lock()
				b.handshakeDone = true
				b.mu.Unlock()
			} else {
				b.runHandshakeViaHub()
			}
		}
	}
}

func (b *BeamformingService) runHandshakeViaHub() {
	b.mu.Lock()
	p := b.parser
	b.mu.Unlock()
	if p == nil {
		return
	}
	if err := b.hub.WriteUpstream(mtkSyncBytes); err != nil {
		return
	}
	seq := byte(0)
	transact := func(reqType byte, payload []byte, timeout time.Duration) []byte {
		s := seq
		seq++
		p.armWait(s, mtkExpectedAnswer(reqType))
		defer p.clearWait()
		if err := b.hub.WriteUpstream(mtkBuildRequest(reqType, s, payload)); err != nil {
			return nil
		}
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if rep := p.waitReply(); rep != nil {
				return rep
			}
			time.Sleep(35 * time.Millisecond)
		}
		return p.waitReply()
	}

	var sw, hw string
	for attempt := 0; attempt < 3; attempt++ {
		rep := transact(1, nil, 1200*time.Millisecond)
		if len(rep) >= 0x96 {
			sw = mtkCString(rep[20:84])
			hw = mtkCString(rep[84:148])
			break
		}
	}

	setFilter := func(kind byte, ids []int) {
		rep := transact(5, []byte{1, kind, 0}, 700*time.Millisecond)
		if len(rep) < 24 {
			return
		}
		at := 1
		if rep[20] == 2 {
			at = 2
		}
		cnt := int(rep[20+at])
		for i := 0; i < cnt; i++ {
			off := 20 + at + 2 + 4*i
			if off+4 > len(rep) {
				break
			}
			st := int(binary.LittleEndian.Uint16(rep[off:]))
			en := int(binary.LittleEndian.Uint16(rep[off+2:]))
			if en < st {
				continue
			}
			bbytes := (en - st + 8) / 8
			if bbytes < 1 || bbytes > 1024 {
				continue
			}
			ask := make([]byte, 7+bbytes)
			ask[0] = 15
			ask[2] = kind
			binary.LittleEndian.PutUint16(ask[3:], uint16(st))
			binary.LittleEndian.PutUint16(ask[5:], uint16(en))
			for _, id := range ids {
				if id >= st && id <= en {
					bit := id - st
					ask[7+(bit>>3)] |= 1 << (uint(bit) & 7)
				}
			}
			_ = transact(7, ask, 500*time.Millisecond)
		}
	}
	setFilter(3, nil)
	setFilter(1, beamRecordIDs)
	_ = transact(3, []byte{0}, 500*time.Millisecond)

	b.mu.Lock()
	if hw != "" {
		b.modemHW = hw
	}
	if sw != "" {
		b.modemSW = sw
	}
	b.handshakeDone = true
	b.mu.Unlock()
}

func (b *BeamformingService) onICDRecord(code int, body []byte) {
	now := b.now()
	switch code {
	case mtkCodeServingNR:
		cell, beams := parseMtkServing0x9001(body, now)
		if cell == nil {
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.cell == nil || b.cell.PCI != cell.PCI || b.cell.NARFCN != cell.NARFCN {
			b.cell = cell
			b.ssbs = map[int]BeamSSB{}
			b.csis = nil
			b.inferredPanel = nil
			b.seenN2 = 0
			b.seenMaxI11F = 0
			b.seenMaxI11H = 0
			b.seenHalfProof = false
			b.seenFullI11 = map[int]bool{}
		} else if cell.Band > 0 {
			b.cell.Band = cell.Band
		}
		for _, bm := range beams {
			b.ssbs[bm.SSB] = bm
		}
		// Limpa feixes SSB expirados (> 10s)
		for idx, bm := range b.ssbs {
			if now.Sub(bm.At) > beamTrailWindow {
				delete(b.ssbs, idx)
			}
		}

	case mtkCodeCsiNR:
		recs := parseMtkCsi0x9015(body, now)
		if len(recs) == 0 {
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, rec := range recs {
			if rec.Carrier != 0 {
				continue // PCell NR
			}
			if rec.Rank >= 1 && rec.Rank <= 4 && (rec.HasX1 || rec.HasSep) {
				b.updatePanelInferenceLocked(rec)
				b.csis = append(b.csis, rec)
			}
		}
		// Retem apenas janela recente + limite de memoria
		cut := now.Add(-beamTrailWindow)
		keep := 0
		for keep < len(b.csis) && b.csis[keep].At.Before(cut) {
			keep++
		}
		if keep > 0 {
			b.csis = append(b.csis[:0], b.csis[keep:]...)
		}
		if len(b.csis) > beamMaxHistory {
			b.csis = append(b.csis[:0], b.csis[len(b.csis)-beamMaxHistory:]...)
		}

	case mtkCodePuschNR:
		if dbm, pl, ok := parseMtkPusch0x9011(body); ok {
			b.mu.Lock()
			b.puschSamples = appendPowerSample(b.puschSamples, now, dbm)
			avg := avgPowerSamples(b.puschSamples)
			b.lastPusch = &avg
			b.lastPuschAt = now
			if pl != nil {
				b.lastPathLoss = pl
			}
			b.mu.Unlock()
		}

	case mtkCodePucchNR:
		if dbm, ok := parseMtkPucch0x900E(body); ok {
			b.mu.Lock()
			b.pucchSamples = appendPowerSample(b.pucchSamples, now, dbm)
			avg := avgPowerSamples(b.pucchSamples)
			b.lastPucch = &avg
			b.lastPucchAt = now
			b.mu.Unlock()
		}

	case mtkCodePuschStatsNR:
		if dbm, ok := parseMtkPuschStats0x9037(body); ok {
			b.mu.Lock()
			if b.lastPusch == nil || now.Sub(b.lastPuschAt) > 2*time.Second {
				v := dbm
				b.lastPusch = &v
				b.lastPuschAt = now
			}
			b.mu.Unlock()
		}

	case mtkCodeCsiRsNR:
		if rsrp, sinr, ok := parseMtkCsiRs0x9016(body); ok {
			b.mu.Lock()
			b.csirsRSRP = rsrp
			b.csirsSINR = sinr
			b.mu.Unlock()
		}
	}
}

// updatePanelInferenceLocked deduz N1 x N2 automaticamente cruzando X1 empacotado com os campos separados.
func (b *BeamformingService) updatePanelInferenceLocked(rec BeamCSI) {
	// 1) Deduce N2: quando os campos v3+ existem, i1_2 Valid == 0 indica painel 1D (N2=1).
	if rec.HasSep {
		if !rec.HasSep12 {
			if b.seenN2 == 0 {
				b.seenN2 = 1
			}
		} else if rec.HasX1 {
			bits13 := 0
			if rec.Rank >= 2 && rec.Rank <= 4 {
				bits13 = 2
				if rec.Rank == 2 && rec.SepI13 == 0 && b.seenN2 == 1 {
					// 4 portas usa 1 bit em rank 2; testamos 2 bits primeiro
				}
			}
			// Verifica bits12 = 3 (N2=2, 8 linhas) vs bits12 = 4 (N2=4, 16 linhas)
			for _, tryB12 := range []int{3, 4} {
				i12 := (rec.X1 >> bits13) & ((1 << tryB12) - 1)
				i11Full := rec.X1 >> (tryB12 + bits13)
				if i12 == rec.SepI12 && (i11Full&0xF) == rec.SepI11 {
					if tryB12 == 3 {
						b.seenN2 = 2
					} else if tryB12 == 4 && b.seenN2 < 4 {
						b.seenN2 = 4
					}
					break
				}
			}
		} else if b.seenN2 == 0 {
			b.seenN2 = 2
		}
	}

	// 2) Extrai i1,1 completo a partir de X1 usando N2 atual
	n2 := b.seenN2
	if n2 == 0 {
		n2 = 2
	}
	bits12 := 0
	if n2 == 2 {
		bits12 = 3
	} else if n2 == 4 {
		bits12 = 4
	}
	bits13 := 0
	if rec.Rank >= 2 && rec.Rank <= 4 {
		bits13 = 2
	}
	i11 := rec.SepI11
	if rec.HasX1 {
		i11 = rec.X1 >> (bits12 + bits13)
	}
	if rec.Rank == 1 || rec.Rank == 2 {
		if i11 > b.seenMaxI11F {
			b.seenMaxI11F = i11
		}
		b.seenFullI11[i11] = true
		if b.seenMaxI11H > 0 && (i11/2 == b.seenMaxI11H) && i11 >= 4 {
			b.seenHalfProof = true
		}
	} else if rec.Rank == 3 || rec.Rank == 4 {
		if i11 > b.seenMaxI11H {
			b.seenMaxI11H = i11
		}
		// Se ja vimos 2*i11 ou 2*i11+1 em Rank 1-2, prova meia-grade (ports >= 16)!
		if i11 > 0 && (b.seenFullI11[i11*2] || b.seenFullI11[i11*2+1]) {
			b.seenHalfProof = true
		}
	}

	// 3) Seleciona o painel Type I Single-Panel mais coerente
	var p BeamPanel
	switch n2 {
	case 4:
		p = BeamPanel{4, 4} // 32 portas
	case 2:
		switch {
		case b.seenMaxI11F >= 16 || b.seenMaxI11H >= 8:
			p = BeamPanel{8, 2} // 32 portas (32x8)
		case b.seenHalfProof || b.seenMaxI11F >= 8:
			p = BeamPanel{4, 2} // 16 portas (16x8)
		default:
			p = BeamPanel{2, 2} // 8 portas (8x8)
		}
	default: // N2 == 1
		switch {
		case b.seenMaxI11F >= 16 || b.seenMaxI11H >= 8:
			p = BeamPanel{8, 1} // 16 portas (32x1)
		case b.seenMaxI11F >= 8 || b.seenHalfProof:
			p = BeamPanel{4, 1} // 8 portas (16x1)
		default:
			p = BeamPanel{2, 1} // 4 portas (8x1)
		}
	}
	b.inferredPanel = &p
}

// Snapshot devolve o estado atual para a API HTTP (ativa a captura sob demanda se active==true).
func (b *BeamformingService) Snapshot(active bool, panelOpt string) M {
	if active {
		b.ensureRunning()
	}
	if panelOpt != "" {
		b.mu.Lock()
		if strings.EqualFold(panelOpt, "auto") {
			b.manualPanel = nil
		} else if p, ok := parseBeamPanel(panelOpt); ok {
			b.manualPanel = &p
		}
		b.mu.Unlock()
	}

	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()

	if active {
		b.lastPoll = now
	}

	// Escolhe painel efetivo (manual > inferido > padrao 8x2 quando ha CSI)
	var panel *BeamPanel
	panelSource := "none"
	if b.manualPanel != nil {
		p := *b.manualPanel
		panel = &p
		panelSource = "manual"
	} else if b.inferredPanel != nil {
		p := *b.inferredPanel
		panel = &p
		panelSource = "auto"
	}

	// Feixes SSB ordenados
	ssbList := make([]M, 0, len(b.ssbs))
	ssbKeys := make([]int, 0, len(b.ssbs))
	for k, bm := range b.ssbs {
		if now.Sub(bm.At) <= beamTrailWindow {
			ssbKeys = append(ssbKeys, k)
		}
	}
	sort.Ints(ssbKeys)
	for _, k := range ssbKeys {
		bm := b.ssbs[k]
		row := M{
			"ssb":     bm.SSB,
			"serving": bm.Serving,
			"rsrp":    bm.RSRP,
			"age_ms":  now.Sub(bm.At).Milliseconds(),
		}
		if bm.RSRQ != nil {
			row["rsrq"] = *bm.RSRQ
		}
		if bm.SINR != nil {
			row["sinr"] = *bm.SINR
		}
		ssbList = append(ssbList, row)
	}

	// Processa janela de 10s de CSI para trilha, distribuicao de rank e CRI
	cut := now.Add(-beamTrailWindow)
	ranks10s := map[string]int{"1": 0, "2": 0, "3": 0, "4": 0}
	criCounts := map[int]int{}
	criTotal := 0
	var lastCSI *BeamCSI
	csiCount := 0

	var trail []float64
	if panel != nil {
		trail = make([]float64, panel.Rows()*panel.Cols())
	}

	for i := range b.csis {
		rec := b.csis[i]
		if rec.At.Before(cut) {
			continue
		}
		csiCount++
		rCopy := rec
		lastCSI = &rCopy
		if rec.Rank >= 1 && rec.Rank <= 4 {
			ranks10s[strconv.Itoa(rec.Rank)]++
		}
		if rec.HasCRI {
			criCounts[rec.CRI]++
			criTotal++
		}
		if panel != nil {
			if pr := decodeBeamPrecoder(rec, *panel); pr != nil {
				fresh := 1.0 - float64(now.Sub(rec.At).Milliseconds())/(float64(beamTrailWindow.Milliseconds())*1.1)
				if fresh < 0.05 {
					fresh = 0.05
				}
				cols := panel.Cols()
				for w := 0; w < pr.Width; w++ {
					c := (pr.Col + w) % cols
					idx := pr.Row*cols + c
					if idx >= 0 && idx < len(trail) {
						trail[idx] += fresh
					}
				}
			}
		}
	}

	// Normaliza trilha para 0..1 (arredondada a 3 casas)
	if len(trail) > 0 {
		maxV := 0.0
		for _, v := range trail {
			if v > maxV {
				maxV = v
			}
		}
		if maxV > 0 {
			for i, v := range trail {
				if v > 0 {
					trail[i] = math.Round((v/maxV)*1000) / 1000
				}
			}
		}
	}

	var precoder *BeamPrecoder
	var lastAgeMs *int64
	held := false
	var heldAgeSec *int64
	ratCtx := BeamRatContext{}
	if b.ratFn != nil {
		ratCtx = b.ratFn()
	}

	if lastCSI != nil {
		age := now.Sub(lastCSI.At).Milliseconds()
		lastAgeMs = &age
		if panel != nil && now.Sub(lastCSI.At) <= beamHoldWindow {
			precoder = decodeBeamPrecoder(*lastCSI, *panel)
			if precoder != nil {
				cp := *precoder
				b.heldPrecoder = &cp
				b.heldPrecoderAt = lastCSI.At
			}
		}
	}
	// Em 5G NSA, preserva a ultima leitura 5G quando a SCG solta em ocioso
	if precoder == nil && ratCtx.IsNSA && b.heldPrecoder != nil {
		cp := *b.heldPrecoder
		precoder = &cp
		held = true
		sec := int64(now.Sub(b.heldPrecoderAt).Seconds())
		if sec < 0 {
			sec = 0
		}
		heldAgeSec = &sec
	}
	// Em 4G puro (sem portadora 5G NR ativa), indica indisponibilidade claramente
	if ratCtx.Is4G && !ratCtx.HasNR && len(ssbList) == 0 && csiCount == 0 {
		precoder = nil
		held = false
	}

	var puschOut, pucchOut any
	if b.lastPusch != nil && now.Sub(b.lastPuschAt) <= 8*time.Second {
		puschOut = math.Round(*b.lastPusch*10) / 10
	}
	if b.lastPucch != nil && now.Sub(b.lastPucchAt) <= 8*time.Second {
		pucchOut = math.Round(*b.lastPucch*10) / 10
	}

	criShares := make([]M, 0, len(criCounts))
	if criTotal > 0 && len(criCounts) > 1 {
		keys := make([]int, 0, len(criCounts))
		for k := range criCounts {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		for _, k := range keys {
			activeCRI := lastCSI != nil && lastCSI.HasCRI && lastCSI.CRI == k
			criShares = append(criShares, M{
				"cri":    k,
				"pct":    math.Round(float64(criCounts[k])*1000.0/float64(criTotal)) / 10.0,
				"active": activeCRI,
			})
		}
	}

	panelOut := any(nil)
	if panel != nil {
		panelOut = M{
			"key":    panel.Key(),
			"n1":     panel.N1,
			"n2":     panel.N2,
			"ports":  panel.Ports(),
			"cols":   panel.Cols(),
			"rows":   panel.Rows(),
			"source": panelSource,
		}
	}

	panelOptions := make([]M, 0, len(standardBeamPanels)+1)
	panelOptions = append(panelOptions, M{"key": "auto", "label": "Auto"})
	for _, p := range standardBeamPanels {
		panelOptions = append(panelOptions, M{
			"key":   p.Key(),
			"label": fmt.Sprintf("%d×%d (%dp)", p.N1, p.N2, p.Ports()),
		})
	}

	var precoderOut any
	if precoder != nil {
		precoderOut = precoder
	}
	out := M{
		"running":         b.running,
		"connected":       b.connected,
		"endpoint":        b.endpoint,
		"modem_hw":        b.modemHW,
		"modem_sw":        b.modemSW,
		"error":           b.lastErr,
		"cell":            b.cell,
		"ssb_beams":       ssbList,
		"panel":           panelOut,
		"panel_selected":  panelSelectionKey(b.manualPanel),
		"panel_options":   panelOptions,
		"precoder":        precoderOut,
		"trail":           trail,
		"cri_shares":      criShares,
		"csi_count_10s":   csiCount,
		"ranks_10s":       ranks10s,
		"last_csi_age_ms": lastAgeMs,
		"csirs_rsrp":      b.csirsRSRP,
		"csirs_sinr":      b.csirsSINR,
		"pusch_tx_pwr":    puschOut,
		"pucch_tx_pwr":    pucchOut,
		"path_loss_db":    b.lastPathLoss,
		"rat_mode":        ratCtx.Mode,
		"nr_available":    !ratCtx.Is4G || ratCtx.HasNR || len(ssbList) > 0 || csiCount > 0,
		"held":            held,
		"held_age_sec":    heldAgeSec,
	}
	return out
}

func panelSelectionKey(p *BeamPanel) string {
	if p == nil {
		return "auto"
	}
	return p.Key()
}

// --- 3GPP TS 38.214 Type I Single-Panel Precoder ---

func bitsNeeded(values int) int {
	if values <= 1 {
		return 0
	}
	return bits.Len(uint(values - 1))
}

func decodeBeamPrecoder(rec BeamCSI, panel BeamPanel) *BeamPrecoder {
	rank := rec.Rank
	if rank < 1 || rank > 8 {
		return nil
	}
	halved := panel.Ports() >= 16 && rank >= 3 && rank <= 4
	cols := panel.Cols()
	if halved {
		cols /= 2
	}
	bits11 := bitsNeeded(cols)
	bits12 := bitsNeeded(panel.Rows())
	if rank >= 7 && ((panel.N1 == 4 && panel.N2 == 1) || (panel.N1 > 2 && panel.N2 == 2)) {
		bits12 = bitsNeeded(panel.Rows() / 2)
	}
	bits13 := 0
	switch {
	case rank == 1 || rank > 4:
		bits13 = 0
	case panel.Ports() == 4:
		if rank == 2 {
			bits13 = 1
		}
	default:
		bits13 = 2
	}

	var i11, i12, i13 int
	if rec.HasX1 {
		totalBits := bits11 + bits12 + bits13
		if rec.X1 < 0 || (totalBits < 31 && (rec.X1>>totalBits) != 0) {
			return nil
		}
		i11 = rec.X1 >> (bits12 + bits13)
		if bits12 > 0 {
			i12 = (rec.X1 >> bits13) & ((1 << bits12) - 1)
		}
		if bits13 > 0 {
			i13 = rec.X1 & ((1 << bits13) - 1)
		}
	} else if rec.HasSep {
		if bits11 > 4 {
			return nil
		}
		i11, i12, i13 = rec.SepI11, rec.SepI12, rec.SepI13
	} else {
		return nil
	}

	if i11 < 0 || i11 >= cols || i12 < 0 || i12 >= panel.Rows() || i13 < 0 || i13 >= (1<<bits13) {
		return nil
	}
	col := i11
	width := 1
	if halved {
		col = i11 * 2
		width = 2
	}
	pr := &BeamPrecoder{
		Rank:   rank,
		I11:    i11,
		I12:    i12,
		I13:    i13,
		I2:     rec.I2,
		Col:    col,
		Row:    i12,
		Width:  width,
		Halved: halved,
	}
	if rec.HasCQI {
		v := rec.CQI
		pr.CQI = &v
	}
	if rec.HasCRI {
		v := rec.CRI
		pr.CRI = &v
	}
	if !halved {
		if right, up, ok := secondBeamOffset(panel, rank, i13); ok {
			sc := (col + right) % panel.Cols()
			sr := (i12 + up) % panel.Rows()
			pr.SecondCol = &sc
			pr.SecondRow = &sr
		}
	}
	return pr
}

// secondBeamOffset calcula o deslocamento do 2o feixe (TS 38.214 Tabelas 5.2.2.2.1-3 e -4).
func secondBeamOffset(panel BeamPanel, rank, i13 int) (int, int, bool) {
	const o = 4
	n1, n2 := panel.N1, panel.N2
	switch rank {
	case 2:
		if i13 == 0 {
			return 0, 0, false
		}
		if n2 == 1 {
			return i13 * o, 0, true
		}
		if n1 == n2 {
			tbl := [][2]int{{o, 0}, {0, o}, {o, o}}
			if i13-1 < len(tbl) {
				return tbl[i13-1][0], tbl[i13-1][1], true
			}
			return 0, 0, false
		}
		tbl := [][2]int{{o, 0}, {0, o}, {2 * o, 0}}
		if i13-1 < len(tbl) {
			return tbl[i13-1][0], tbl[i13-1][1], true
		}
		return 0, 0, false
	case 3, 4:
		if n2 == 1 {
			return (i13 + 1) * o, 0, true
		}
		if n1 == 3 {
			tbl := [][2]int{{o, 0}, {0, o}, {o, o}, {2 * o, 0}}
			if i13 < len(tbl) {
				return tbl[i13][0], tbl[i13][1], true
			}
			return 0, 0, false
		}
		tbl := [][2]int{{o, 0}, {0, o}, {o, o}}
		if i13 < len(tbl) {
			return tbl[i13][0], tbl[i13][1], true
		}
		return 0, 0, false
	default:
		return 0, 0, false
	}
}

// --- Decodificadores binarios MediaTek ICD (bits LSB-first) ---

func bitsLE(body []byte, bit, width int) (int64, bool) {
	if width <= 0 || width > 63 || bit < 0 || (bit+width+7)/8 > len(body) {
		return 0, false
	}
	var v uint64
	for i := 0; i < width; i++ {
		at := bit + i
		if (body[at>>3]>>uint(at&7))&1 == 1 {
			v |= 1 << uint(i)
		}
	}
	return int64(v), true
}

func bitsSignedLE(body []byte, bit, width int) (int64, bool) {
	v, ok := bitsLE(body, bit, width)
	if !ok {
		return 0, false
	}
	sign := int64(1) << uint(width-1)
	if v&sign != 0 {
		v -= int64(1) << uint(width)
	}
	return v, true
}

// parseMtkServing0x9001 decodifica "NL1 Serving Cell Measurement" (0x9001 v1-v6).
func parseMtkServing0x9001(body []byte, now time.Time) (*BeamCell, []BeamSSB) {
	if len(body) < 20 {
		return nil, nil
	}
	ver := int(body[0])
	if ver < 1 || ver > 6 {
		return nil, nil
	}
	pci, ok1 := bitsLE(body, 8, 10)
	narfcn, ok2 := bitsLE(body, 32, 22)
	band, _ := bitsLE(body, 54, 9)
	cnt, ok3 := bitsLE(body, 64, 5)
	if !ok1 || !ok2 || !ok3 || pci < 0 || pci > 1007 || narfcn < 1 || narfcn > 3279165 {
		return nil, nil
	}
	stride := 256
	rsrqBit := 224
	sinrBit := 320
	if ver <= 2 {
		stride = 384
		rsrqBit = 256
		sinrBit = 416
	} else if ver == 6 {
		stride = 352
	}
	cell := &BeamCell{PCI: int(pci), NARFCN: int(narfcn)}
	if band >= 1 && band <= 512 {
		cell.Band = int(band)
	}
	bySSB := map[int]BeamSSB{}
	for k := 0; k < int(cnt) && k < 32; k++ {
		at := k * stride
		ssb, ok := bitsLE(body, 128+at, 8)
		if !ok || ssb < 0 || ssb >= 64 {
			continue
		}
		rsrp, ok := bitsSignedLE(body, 160+at, 16)
		if !ok || rsrp < -150 || rsrp > -20 {
			continue
		}
		serving := false
		if ver >= 2 {
			if sf, ok := bitsLE(body, 136+at, 1); ok && sf == 1 {
				serving = true
			}
		}
		bm := BeamSSB{SSB: int(ssb), Serving: serving, RSRP: float64(rsrp), At: now}
		if rsrq, ok := bitsSignedLE(body, rsrqBit+at, 8); ok && rsrq >= -40 && rsrq <= 20 {
			v := int(rsrq)
			bm.RSRQ = &v
		}
		if sinr, ok := bitsSignedLE(body, sinrBit+at, 8); ok && sinr >= -20 && sinr <= 40 {
			v := int(sinr)
			bm.SINR = &v
		}
		bySSB[bm.SSB] = bm
	}
	if len(bySSB) == 0 {
		return cell, nil
	}
	// Se nenhum tiver flag serving (ex. v1), marca o mais forte.
	hasServ := false
	bestIdx := -1
	bestRSRP := -999.0
	for idx, bm := range bySSB {
		if bm.Serving {
			hasServ = true
		}
		if bm.RSRP > bestRSRP {
			bestRSRP = bm.RSRP
			bestIdx = idx
		}
	}
	if !hasServ && bestIdx >= 0 {
		bm := bySSB[bestIdx]
		bm.Serving = true
		bySSB[bestIdx] = bm
	}
	out := make([]BeamSSB, 0, len(bySSB))
	for _, bm := range bySSB {
		out = append(out, bm)
	}
	return cell, out
}

// parseMtkCsi0x9015 decodifica "NL1 CSI Report" (0x9015 v1-v7), lendo X1/X2 empacotados (bits 78..103) + v3+ separados.
func parseMtkCsi0x9015(body []byte, now time.Time) []BeamCSI {
	if len(body) < 16 {
		return nil
	}
	ver := int(body[0])
	if ver < 1 || ver > 7 {
		return nil
	}
	cnt, ok := bitsLE(body, 8, 5)
	if !ok || cnt <= 0 {
		cnt = 1
	}
	stride := 288
	if ver <= 2 {
		stride = 256
	}
	out := make([]BeamCSI, 0, cnt)
	for k := 0; k < int(cnt) && k < 32; k++ {
		at := k * stride
		if (at+104+7)/8 > len(body) {
			break
		}
		riV, ok := bitsLE(body, 69+at, 1)
		if !ok || riV != 1 {
			continue
		}
		ri, ok := bitsLE(body, 70+at, 8)
		if !ok || ri < 0 || ri > 7 {
			continue
		}
		rec := BeamCSI{At: now, Rank: int(ri) + 1}
		if ver == 2 {
			if cc, ok := bitsLE(body, 118+at, 3); ok {
				rec.Carrier = int(cc)
			}
		} else if ver >= 3 {
			if cc, ok := bitsLE(body, 119+at, 4); ok {
				rec.Carrier = int(cc)
			}
		}
		if v, ok := bitsLE(body, 59+at, 1); ok && v == 1 {
			if cqi, ok := bitsLE(body, 60+at, 4); ok && cqi >= 1 && cqi <= 15 {
				rec.CQI = int(cqi)
				rec.HasCQI = true
			}
		}
		if v, ok := bitsLE(body, 49+at, 1); ok && v == 1 {
			if cri, ok := bitsLE(body, 50+at, 6); ok {
				rec.CRI = int(cri)
				rec.HasCRI = true
			}
		}
		// Packed 3GPP TS 38.212 X1 (bits 78..94) + X2/i2 (bits 95..103): funciona em v1..v7 e preserva 5 bits de i1,1!
		if v, ok := bitsLE(body, 78+at, 1); ok && v == 1 {
			if x1, ok := bitsLE(body, 79+at, 16); ok {
				rec.HasX1 = true
				rec.X1 = int(x1)
			}
		}
		if v, ok := bitsLE(body, 95+at, 1); ok && v == 1 {
			if x2, ok := bitsLE(body, 96+at, 8); ok {
				rec.HasI2 = true
				rec.I2 = int(x2)
			}
		}
		// Campos separados v3+ (bits 123..139): usados como fallback e hint para inferencia de N1 x N2
		if ver >= 3 && (at+140+7)/8 <= len(body) {
			if v, ok := bitsLE(body, 123+at, 1); ok && v == 1 {
				if i11, ok := bitsLE(body, 124+at, 4); ok {
					rec.HasSep = true
					rec.SepI11 = int(i11)
				}
			}
			if v, ok := bitsLE(body, 128+at, 1); ok && v == 1 {
				if i12, ok := bitsLE(body, 129+at, 3); ok {
					rec.HasSep12 = true
					rec.SepI12 = int(i12)
				}
			}
			if v, ok := bitsLE(body, 132+at, 1); ok && v == 1 {
				if i13, ok := bitsLE(body, 133+at, 2); ok {
					rec.HasSep13 = true
					rec.SepI13 = int(i13)
				}
			}
			if !rec.HasI2 {
				if v, ok := bitsLE(body, 135+at, 1); ok && v == 1 {
					if i2, ok := bitsLE(body, 136+at, 4); ok {
						rec.HasI2 = true
						rec.I2 = int(i2)
					}
				}
			}
		}
		out = append(out, rec)
	}
	return out
}

func parseMtkCsiRs0x9016(body []byte) (*int, *int, bool) {
	if len(body) < 8 {
		return nil, nil, false
	}
	return nil, nil, false
}

func appendPowerSample(list []beamPowerSample, now time.Time, dbm float64) []beamPowerSample {
	list = append(list, beamPowerSample{at: now, dbm: dbm})
	cut := now.Add(-beamPowerWindow)
	k := 0
	for k < len(list) && list[k].at.Before(cut) {
		k++
	}
	if k > 0 {
		list = append(list[:0], list[k:]...)
	}
	if len(list) > 64 {
		list = append(list[:0], list[len(list)-64:]...)
	}
	return list
}

func avgPowerSamples(list []beamPowerSample) float64 {
	if len(list) == 0 {
		return 0
	}
	sum := 0.0
	for _, s := range list {
		sum += s.dbm
	}
	return sum / float64(len(list))
}

// parseMtkPusch0x9011 decodifica "NL1 PUSCH Power Control" (0x9011 v1-v14, PCell).
func parseMtkPusch0x9011(body []byte) (float64, *int, bool) {
	if len(body) < 16 {
		return 0, nil, false
	}
	ver := int(body[0])
	var ccBit, ccW, stride, txBit, pwrBit, plBit int
	switch {
	case ver == 1:
		ccBit, ccW, stride, txBit, pwrBit, plBit = 17, 3, 96, -1, 96, 49
	case ver == 2 || ver == 3:
		ccBit, ccW, stride, txBit, pwrBit, plBit = 17, 3, 128, -1, 128, 49
	case ver == 4:
		ccBit, ccW, stride, txBit, pwrBit, plBit = 18, 3, 128, -1, 128, 49
	case ver == 5:
		ccBit, ccW, stride, txBit, pwrBit, plBit = 18, 3, 160, -1, 128, 49
	case ver == 6:
		ccBit, ccW, stride, txBit, pwrBit, plBit = 18, 3, 160, 176, 128, 49
	case ver == 7 || ver == 8:
		ccBit, ccW, stride, txBit, pwrBit, plBit = 19, 4, 160, 176, 128, 49
	case ver == 9:
		ccBit, ccW, stride, txBit, pwrBit, plBit = 19, 4, 192, 152, 144, 80
	case ver == 10:
		ccBit, ccW, stride, txBit, pwrBit, plBit = 19, 4, 192, 168, 144, 80
	case ver == 11 || ver == 12:
		ccBit, ccW, stride, txBit, pwrBit, plBit = 19, 4, 224, 152, 128, 96
	case ver == 13:
		ccBit, ccW, stride, txBit, pwrBit, plBit = 19, 4, 256, 152, 128, 96
	case ver == 14:
		ccBit, ccW, stride, txBit, pwrBit, plBit = 19, 4, 288, 152, 128, 96
	default:
		return 0, nil, false
	}
	if cc, ok := bitsLE(body, ccBit, ccW); !ok || cc != 0 {
		return 0, nil, false
	}
	cnt, ok := bitsLE(body, 27, 5)
	if !ok || cnt <= 0 {
		return 0, nil, false
	}
	var sumTx, sumPwr float64
	var nTx, nPwr int
	var plOut *int
	for k := 0; k < int(cnt) && k < 32; k++ {
		at := k * stride
		if txBit >= 0 {
			if v, ok := bitsSignedLE(body, txBit+at, 8); ok && v >= -70 && v <= 33 && v != 0 {
				sumTx += float64(v)
				nTx++
			}
		}
		if v, ok := bitsSignedLE(body, pwrBit+at, 8); ok && v >= -70 && v <= 33 {
			sumPwr += float64(v)
			nPwr++
		}
		if plBit >= 0 {
			if v, ok := bitsLE(body, plBit+at, 8); ok && v >= 40 && v <= 180 {
				pl := int(v)
				plOut = &pl
			}
		}
	}
	if nTx > 0 {
		return sumTx / float64(nTx), plOut, true
	}
	if nPwr > 0 {
		return sumPwr / float64(nPwr), plOut, true
	}
	return 0, nil, false
}

// parseMtkPucch0x900E decodifica "NL1 PUCCH Power Control" (0x900E v1-v12, PCell).
func parseMtkPucch0x900E(body []byte) (float64, bool) {
	if len(body) < 14 {
		return 0, false
	}
	ver := int(body[0])
	var ccBit, ccW, stride, txBit, pwrBit int
	switch {
	case ver == 1 || ver == 2:
		ccBit, ccW, stride, txBit, pwrBit = 17, 3, 96, -1, 96
	case ver == 3:
		ccBit, ccW, stride, txBit, pwrBit = 18, 3, 96, -1, 96
	case ver == 4:
		ccBit, ccW, stride, txBit, pwrBit = 18, 3, 96, 104, 96
	case ver == 5 || ver == 6:
		ccBit, ccW, stride, txBit, pwrBit = 19, 4, 96, 104, 96
	case ver == 7 || ver == 8:
		ccBit, ccW, stride, txBit, pwrBit = 19, 4, 128, 104, 96
	case ver == 9:
		ccBit, ccW, stride, txBit, pwrBit = 19, 4, 160, 104, 96
	case ver == 10 || ver == 11:
		ccBit, ccW, stride, txBit, pwrBit = 19, 4, 160, 112, 104
	case ver == 12:
		ccBit, ccW, stride, txBit, pwrBit = 19, 4, 224, 112, 104
	default:
		return 0, false
	}
	if cc, ok := bitsLE(body, ccBit, ccW); !ok || cc != 0 {
		return 0, false
	}
	cnt, ok := bitsLE(body, 27, 5)
	if !ok || cnt <= 0 {
		return 0, false
	}
	var sumTx, sumPwr float64
	var nTx, nPwr int
	for k := 0; k < int(cnt) && k < 32; k++ {
		at := k * stride
		if txBit >= 0 {
			if v, ok := bitsSignedLE(body, txBit+at, 8); ok && v >= -70 && v <= 33 && v != 0 {
				sumTx += float64(v)
				nTx++
			}
		}
		if v, ok := bitsSignedLE(body, pwrBit+at, 8); ok && v >= -70 && v <= 33 {
			sumPwr += float64(v)
			nPwr++
		}
	}
	if nTx > 0 {
		return sumTx / float64(nTx), true
	}
	if nPwr > 0 {
		return sumPwr / float64(nPwr), true
	}
	return 0, false
}

// parseMtkPuschStats0x9037 decodifica "NL1 PUSCH Stats" (0x9037 v1-v7, PCell).
func parseMtkPuschStats0x9037(body []byte) (float64, bool) {
	if len(body) < 10 {
		return 0, false
	}
	ver := int(body[0])
	ccBit, ccW := 50, 4
	switch {
	case ver == 1 || ver == 2:
		ccBit, ccW = 26, 3
	case ver == 3 || ver == 4:
		ccBit, ccW = 50, 3
	case ver >= 5 && ver <= 7:
		ccBit, ccW = 50, 4
	default:
		return 0, false
	}
	if cc, ok := bitsLE(body, ccBit, ccW); !ok || cc != 0 {
		return 0, false
	}
	v, ok := bitsSignedLE(body, 64, 8)
	if !ok || v < -70 || v > 33 || v == 0 {
		return 0, false
	}
	return float64(v), true
}

// --- Parser do stream MediaTek 0x10EFCAAC ---

type mtkStreamParser struct {
	onICD func(code int, body []byte)

	head        [16]byte
	headLen     int
	payloadLeft int
	payloadRec  bool
	rbuf        []byte

	waitMu     sync.Mutex
	waitActive bool
	waitSeq    byte
	waitExpect byte
	waitData   []byte
}

func newMtkStreamParser(onICD func(code int, body []byte)) *mtkStreamParser {
	return &mtkStreamParser{
		onICD: onICD,
		rbuf:  make([]byte, 0, 64<<10),
	}
}

func (p *mtkStreamParser) armWait(seq, expect byte) {
	p.waitMu.Lock()
	p.waitActive = true
	p.waitSeq = seq
	p.waitExpect = expect
	p.waitData = nil
	p.waitMu.Unlock()
}

func (p *mtkStreamParser) waitReply() []byte {
	p.waitMu.Lock()
	defer p.waitMu.Unlock()
	return p.waitData
}

func (p *mtkStreamParser) clearWait() {
	p.waitMu.Lock()
	p.waitActive = false
	p.waitMu.Unlock()
}

var mtkMagicBytes = [4]byte{0xAC, 0xCA, 0xEF, 0x10}

func (p *mtkStreamParser) feed(data []byte) {
	off := 0
	n := len(data)
	for off < n {
		if p.payloadLeft > 0 {
			take := n - off
			if take > p.payloadLeft {
				take = p.payloadLeft
			}
			if p.payloadRec {
				if len(p.rbuf)+take > mtkRbufMax {
					p.rbuf = p.rbuf[:0]
				}
				p.rbuf = append(p.rbuf, data[off:off+take]...)
				p.parseRecords()
			}
			p.payloadLeft -= take
			off += take
			continue
		}
		p.head[p.headLen] = data[off]
		p.headLen++
		off++
		for p.headLen > 0 {
			match := true
			lim := p.headLen
			if lim > 4 {
				lim = 4
			}
			for i := 0; i < lim; i++ {
				if p.head[i] != mtkMagicBytes[i] {
					match = false
					break
				}
			}
			if match {
				break
			}
			copy(p.head[:], p.head[1:p.headLen])
			p.headLen--
		}
		if p.headLen < 16 {
			continue
		}
		plen := binary.LittleEndian.Uint32(p.head[4:8])
		kind := binary.LittleEndian.Uint32(p.head[8:12])
		chk := binary.LittleEndian.Uint32(p.head[12:16])
		if (plen^kind^mtkFrameMagic) != chk || plen > mtkFrameMaxLen {
			copy(p.head[:], p.head[1:16])
			p.headLen = 15
			continue
		}
		p.headLen = 0
		p.payloadLeft = int(plen)
		p.payloadRec = (kind & 0xFFFF) == 0x10
	}
}

func (p *mtkStreamParser) parseRecords() {
	pos := 0
	rlen := len(p.rbuf)
	for rlen-pos >= 4 {
		rt := p.rbuf[pos]
		ln := int(p.rbuf[pos+1]) | (int(p.rbuf[pos+2]) << 8) | (int(p.rbuf[pos+3]) << 16)
		if (rt&0xF0) == 0 || ln < 4 || ln > mtkRbufMax/2 {
			pos++
			continue
		}
		if ln > rlen-pos {
			break
		}
		rec := p.rbuf[pos : pos+ln]
		switch rt {
		case 0x12:
			if ln >= 12 {
				p.waitMu.Lock()
				if p.waitActive && p.waitData == nil {
					rSeq := rec[5]
					rType := rec[6]
					if (p.waitExpect != 0 && rType == p.waitExpect) || (p.waitExpect == 0 && rSeq == p.waitSeq) {
						cp := make([]byte, ln)
						copy(cp, rec)
						p.waitData = cp
					}
				}
				p.waitMu.Unlock()
			}
		case 0x11, 0x20:
			bodyOff := 20
			if rt == 0x20 {
				bodyOff = 16
			}
			if ln > bodyOff && p.onICD != nil {
				code := int(rec[6]) | (int(rec[7]) << 8)
				if code == mtkCodeServingNR || code == mtkCodeCsiNR || code == mtkCodeCsiRsNR ||
					code == mtkCodePuschNR || code == mtkCodePucchNR || code == mtkCodePuschStatsNR {
					p.onICD(code, rec[bodyOff:])
				}
			}
		}
		pos += ln
	}
	if pos > 0 {
		rem := rlen - pos
		if rem > 0 {
			copy(p.rbuf[:rem], p.rbuf[pos:rlen])
		}
		p.rbuf = p.rbuf[:rem]
	}
}

func mtkBuildRequest(reqType, seq byte, payload []byte) []byte {
	total := uint32(12 + len(payload))
	w0 := uint32(0x12) | (total << 8)
	w1 := (uint32(reqType) << 16) | (uint32(seq) << 8)
	w2 := w0 + w1
	payLen := total + 8
	flags := uint32(0xA010)
	chk := payLen ^ flags ^ mtkFrameMagic
	frame := make([]byte, 36+len(payload))
	binary.LittleEndian.PutUint32(frame[0:], mtkFrameMagic)
	binary.LittleEndian.PutUint32(frame[4:], payLen)
	binary.LittleEndian.PutUint32(frame[8:], flags)
	binary.LittleEndian.PutUint32(frame[12:], chk)
	binary.LittleEndian.PutUint32(frame[16:], 0x0817)
	binary.LittleEndian.PutUint32(frame[20:], 0xE5CFDBAC)
	binary.LittleEndian.PutUint32(frame[24:], w0)
	binary.LittleEndian.PutUint32(frame[28:], w1)
	binary.LittleEndian.PutUint32(frame[32:], w2)
	copy(frame[36:], payload)
	return frame
}

func mtkExpectedAnswer(reqType byte) byte {
	switch reqType {
	case 1:
		return 2
	case 3:
		return 4
	case 5:
		return 9
	case 7:
		return 8
	default:
		return 0
	}
}

func mtkCString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return strings.TrimSpace(string(b[:i]))
		}
	}
	return strings.TrimSpace(string(b))
}
