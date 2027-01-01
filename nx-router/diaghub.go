package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"sync"
	"time"
)

// DiagHub multiplexa o stream binario MediaTek 0x10EFCAAC do emdlogger1 (que so aceita
// 1 cliente TCP por vez) para multiplos clientes externos simultaneos (ex.: porta 10001)
// e, sob demanda, para o decodificador interno de Beamforming/PUSCH do nx-router.
//
// Regra de desempenho:
//   - Sem clientes externos e sem consumidor interno ativo: desconecta do emdlogger1 (0% CPU).
//   - Apenas clientes externos conectados (Beamforming fechado): encaminhamento bruto de bytes,
//     ZERO decodificacao interna.
//   - Consumidor interno ativo + clientes externos: fan-out simultaneo e merge OR dos bitmaps
//     de filtro kind=1 para que nenhum cliente derrube os registros do outro.
type DiagHub struct {
	lanIPFn func() (string, error)
	onChunk func(data []byte) // chamado SOMENTE quando internalActive == true

	mu             sync.Mutex
	listenAddr     string
	publicPort     int
	upstreamAddr   string
	listener       net.Listener
	extClients     map[*diagExtClient]bool
	internalActive bool
	upstreamConn   net.Conn
	upstreamStop   chan struct{}
	upstreamRun    bool
	upstreamErr    string
	mergeIDs       []int
	mergeEventIDs  []int
}

type diagExtClient struct {
	conn net.Conn
	send chan []byte
}

func NewDiagHub(lanFn func() (string, error), mergeIDs []int) *DiagHub {
	if lanFn == nil {
		lanFn = lanIP
	}
	cp := append([]int(nil), mergeIDs...)
	return &DiagHub{
		lanIPFn:    lanFn,
		extClients: map[*diagExtClient]bool{},
		mergeIDs:   cp,
	}
}

// SetMergeEventIDs define os IDs de evento (kind=0) preservados ao mesclar filtros de clientes externos.
func (h *DiagHub) SetMergeEventIDs(ids []int) {
	h.mu.Lock()
	h.mergeEventIDs = append([]int(nil), ids...)
	h.mu.Unlock()
}

func diagInternalPort(publicPort int) int {
	if publicPort >= 65535 {
		return publicPort - 1
	}
	return publicPort + 1
}

// StartProxy abre o listener TCP publico (ex.: :10001) encaminhando para upstreamAddr (ex.: 127.0.0.1:10002).
func (h *DiagHub) StartProxy(publicPort int, upstreamAddr string) error {
	h.mu.Lock()
	if h.listener != nil && h.publicPort == publicPort && h.upstreamAddr == upstreamAddr {
		h.mu.Unlock()
		return nil
	}
	oldLn := h.listener
	h.listener = nil
	h.mu.Unlock()
	if oldLn != nil {
		_ = oldLn.Close()
	}

	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", publicPort))
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.listener = ln
	h.publicPort = publicPort
	h.upstreamAddr = upstreamAddr
	h.listenAddr = ln.Addr().String()
	h.mu.Unlock()

	go h.acceptLoop(ln)
	return nil
}

// StopProxy encerra o listener publico e desconecta clientes externos e upstream.
func (h *DiagHub) StopProxy() {
	h.mu.Lock()
	ln := h.listener
	h.listener = nil
	h.publicPort = 0
	h.upstreamAddr = ""
	h.listenAddr = ""
	clients := make([]*diagExtClient, 0, len(h.extClients))
	for c := range h.extClients {
		clients = append(clients, c)
	}
	h.extClients = map[*diagExtClient]bool{}
	h.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range clients {
		_ = c.conn.Close()
	}
	h.stopUpstreamIfIdle()
}

func (h *DiagHub) Close() {
	h.SetInternalActive(false, nil)
	h.StopProxy()
}

func (h *DiagHub) ProxyInfo() (listening bool, port int, extCount int, upstream string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.listener != nil, h.publicPort, len(h.extClients), h.upstreamAddr
}

// SetInternalActive ativa ou desativa o consumo interno (Beamforming/PUSCH).
// Quando on==false, nenhuma decodificacao interna e executada; se tambem nao houver clientes
// externos conectados, a conexao upstream com o emdlogger1 e fechada imediatamente.
func (h *DiagHub) SetInternalActive(on bool, onChunk func([]byte)) {
	h.mu.Lock()
	h.internalActive = on
	if on {
		h.onChunk = onChunk
	} else {
		h.onChunk = nil
	}
	needUp := on || len(h.extClients) > 0
	already := h.upstreamRun
	h.mu.Unlock()

	if needUp && !already {
		h.startUpstream()
	} else if !needUp {
		h.stopUpstreamIfIdle()
	}
}

func (h *DiagHub) UpstreamStatus() (connected bool, endpoint string, lastErr string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.upstreamConn != nil, h.upstreamAddr, h.upstreamErr
}

// WriteUpstream envia um frame de controle (handshake/filtro) para o emdlogger1 ativo.
func (h *DiagHub) WriteUpstream(data []byte) error {
	h.mu.Lock()
	conn := h.upstreamConn
	h.mu.Unlock()
	if conn == nil {
		return errors.New("upstream emdlogger1 desconectado")
	}
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err := conn.Write(data)
	return err
}

func (h *DiagHub) HasExternalClients() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.extClients) > 0
}

func (h *DiagHub) acceptLoop(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
			_ = tc.SetWriteBuffer(256 << 10)
		}
		cl := &diagExtClient{
			conn: conn,
			send: make(chan []byte, 64),
		}
		h.mu.Lock()
		h.extClients[cl] = true
		already := h.upstreamRun
		h.mu.Unlock()

		if !already {
			h.startUpstream()
		}
		go h.clientWriter(cl)
		go h.clientReader(cl)
	}
}

func (h *DiagHub) clientWriter(cl *diagExtClient) {
	defer func() {
		_ = cl.conn.Close()
		h.removeClient(cl)
	}()
	for chunk := range cl.send {
		_ = cl.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := cl.conn.Write(chunk); err != nil {
			return
		}
	}
}

func (h *DiagHub) clientReader(cl *diagExtClient) {
	defer func() {
		_ = cl.conn.Close()
		h.removeClient(cl)
	}()
	buf := make([]byte, 8<<10)
	for {
		n, err := cl.conn.Read(buf)
		if n > 0 {
			payload := make([]byte, n)
			copy(payload, buf[:n])
			h.mu.Lock()
			merge := h.internalActive && (len(h.mergeIDs) > 0 || len(h.mergeEventIDs) > 0)
			ids := h.mergeIDs
			evIDs := h.mergeEventIDs
			conn := h.upstreamConn
			h.mu.Unlock()

			if merge {
				payload = mergeMtkFilterFrameKind(payload, ids, evIDs)
			}
			// Aguarda brevemente se o upstream estiver reconectando
			if conn == nil {
				for i := 0; i < 15 && conn == nil; i++ {
					time.Sleep(100 * time.Millisecond)
					h.mu.Lock()
					conn = h.upstreamConn
					h.mu.Unlock()
				}
			}
			if conn != nil {
				_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
				_, _ = conn.Write(payload)
			}
		}
		if err != nil {
			return
		}
	}
}

func (h *DiagHub) removeClient(cl *diagExtClient) {
	h.mu.Lock()
	if h.extClients[cl] {
		delete(h.extClients, cl)
		close(cl.send)
	}
	h.mu.Unlock()
	h.stopUpstreamIfIdle()
}

func (h *DiagHub) startUpstream() {
	h.mu.Lock()
	if h.upstreamRun {
		h.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	h.upstreamRun = true
	h.upstreamStop = stop
	h.mu.Unlock()
	go h.upstreamLoop(stop)
}

func (h *DiagHub) stopUpstreamIfIdle() {
	h.mu.Lock()
	if h.internalActive || len(h.extClients) > 0 {
		h.mu.Unlock()
		return
	}
	stop := h.upstreamStop
	conn := h.upstreamConn
	h.upstreamRun = false
	h.upstreamStop = nil
	h.upstreamConn = nil
	h.mu.Unlock()
	if stop != nil {
		select {
		case <-stop:
		default:
			close(stop)
		}
	}
	if conn != nil {
		_ = conn.Close()
	}
}

func (h *DiagHub) candidateUpstreams() []string {
	h.mu.Lock()
	configured := h.upstreamAddr
	pub := h.publicPort
	h.mu.Unlock()
	var out []string
	if configured != "" {
		out = append(out, configured)
	}
	if pub > 0 {
		out = append(out, net.JoinHostPort("127.0.0.1", strconv.Itoa(diagInternalPort(pub))))
	} else {
		// Fallback caso emdlogger1 ja esteja em modo interno padrao (10002) ou legado (10001)
		out = append(out, "127.0.0.1:10002")
		if ip, err := h.lanIPFn(); err == nil && ip != "" {
			out = append(out, net.JoinHostPort(ip, strconv.Itoa(beamDefaultPort)))
		}
		out = append(out, "192.168.1.1:10001", "127.0.0.1:10001")
	}
	return out
}

func (h *DiagHub) upstreamLoop(stop chan struct{}) {
	defer func() {
		h.mu.Lock()
		if h.upstreamStop == stop {
			h.upstreamRun = false
			h.upstreamStop = nil
			h.upstreamConn = nil
		}
		h.mu.Unlock()
	}()

	backoff := 400 * time.Millisecond
	for {
		select {
		case <-stop:
			return
		default:
		}
		h.mu.Lock()
		stillNeeded := h.internalActive || len(h.extClients) > 0
		h.mu.Unlock()
		if !stillNeeded {
			return
		}

		var conn net.Conn
		var usedEP string
		var dialErr error
		for _, ep := range h.candidateUpstreams() {
			c, err := net.DialTimeout("tcp4", ep, 2*time.Second)
			if err == nil {
				conn = c
				usedEP = ep
				break
			}
			dialErr = err
		}
		if conn == nil {
			h.mu.Lock()
			h.upstreamErr = fmt.Sprintf("emdlogger1 indisponível (%v)", dialErr)
			h.mu.Unlock()
			select {
			case <-stop:
				return
			case <-time.After(backoff):
			}
			if backoff < 3*time.Second {
				backoff *= 2
			}
			continue
		}

		backoff = 400 * time.Millisecond
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
			_ = tc.SetReadBuffer(256 << 10)
		}
		h.mu.Lock()
		h.upstreamConn = conn
		h.upstreamAddr = usedEP
		h.upstreamErr = ""
		h.mu.Unlock()

		buf := make([]byte, 32<<10)
		for {
			select {
			case <-stop:
				_ = conn.Close()
				return
			default:
			}
			_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
			n, err := conn.Read(buf)
			if n > 0 {
				h.mu.Lock()
				hasExt := len(h.extClients) > 0
				intOn := h.internalActive
				cb := h.onChunk
				var targets []*diagExtClient
				if hasExt {
					targets = make([]*diagExtClient, 0, len(h.extClients))
					for c := range h.extClients {
						targets = append(targets, c)
					}
				}
				h.mu.Unlock()

				if hasExt {
					cp := make([]byte, n)
					copy(cp, buf[:n])
					for _, cl := range targets {
						select {
						case cl.send <- cp:
						default:
							// cliente externo lento: descarta quadro para nao travar os demais
						}
					}
				}
				// Decodificacao interna SO executa quando Beamforming esta aberto!
				if intOn && cb != nil {
					cb(buf[:n])
				}
			}
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					continue
				}
				if !errors.Is(err, io.EOF) {
					log.Printf("diaghub: upstream %s encerrado: %v", usedEP, err)
				}
				break
			}
		}

		_ = conn.Close()
		h.mu.Lock()
		if h.upstreamConn == conn {
			h.upstreamConn = nil
		}
		h.mu.Unlock()
	}
}

// mergeMtkFilterFrame faz OR dos IDs internos em um quadro type=7 (kind=1, ICD records)
// enviado por cliente externo, preservando 100% dos filtros do cliente externo e dos nossos.
func mergeMtkFilterFrame(frame []byte, ids []int) []byte {
	return mergeMtkFilterFrameKind(frame, ids, nil)
}

// mergeMtkFilterFrameKind faz OR dos IDs internos em quadros type=7 para kind=1 (records) e kind=0 (events).
func mergeMtkFilterFrameKind(frame []byte, recordIDs, eventIDs []int) []byte {
	// Frame 0x10EFCAAC: 16B header + 8B rec 0x17 + 12B rec 0x12 header + >=7B payload = >=43 bytes
	if len(frame) < 43 {
		return frame
	}
	if binary.LittleEndian.Uint32(frame[0:4]) != mtkFrameMagic {
		return frame
	}
	if frame[24] != 0x12 {
		return frame
	}
	w1 := binary.LittleEndian.Uint32(frame[28:32])
	reqType := byte((w1 >> 16) & 0xFF)
	if reqType != 7 {
		return frame
	}
	// Payload do type=7 comeca em frame[36]: [15, 0, kind, start_lo, start_hi, end_lo, end_hi, bitmap...]
	if frame[36] != 15 {
		return frame
	}
	var ids []int
	switch frame[38] {
	case 0:
		ids = eventIDs
	case 1:
		ids = recordIDs
	default:
		return frame
	}
	if len(ids) == 0 {
		return frame
	}
	st := int(binary.LittleEndian.Uint16(frame[39:41]))
	en := int(binary.LittleEndian.Uint16(frame[41:43]))
	if en < st {
		return frame
	}
	changed := false
	out := make([]byte, len(frame))
	copy(out, frame)
	for _, id := range ids {
		if id >= st && id <= en {
			bit := id - st
			idx := 43 + (bit >> 3)
			if idx < len(out) {
				mask := byte(1 << (uint(bit) & 7))
				if out[idx]&mask == 0 {
					out[idx] |= mask
					changed = true
				}
			}
		}
	}
	if !changed {
		return frame
	}
	return out
}
