package main

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// WebSocket minimo (RFC 6455) para a telemetria: so texto, com limite de tamanho.
const maxFrame = 64 << 10

type wsConn struct {
	c  net.Conn
	r  *bufio.Reader
	mu sync.Mutex
}

func wsUpgrade(w http.ResponseWriter, r *http.Request) (*wsConn, error) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || r.Header.Get("Sec-WebSocket-Version") != "13" || key == "" {
		http.Error(w, "WebSocket esperado", http.StatusBadRequest)
		return nil, errors.New("sem upgrade")
	}
	c, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	ws := &wsConn{c: c, r: rw.Reader}
	_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err = io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+
		base64.StdEncoding.EncodeToString(h[:])+"\r\n\r\n")
	if err != nil {
		c.Close()
		return nil, err
	}
	return ws, nil
}

func (w *wsConn) write(op byte, p []byte) error {
	h := []byte{0x80 | op}
	switch n := len(p); {
	case n < 126:
		h = append(h, byte(n))
	case n < 1<<16:
		h = binary.BigEndian.AppendUint16(append(h, 126), uint16(n))
	default:
		h = binary.BigEndian.AppendUint64(append(h, 127), uint64(n))
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := w.c.Write(append(h, p...))
	return err
}

func (w *wsConn) Text(p []byte) error { return w.write(1, p) }

func (w *wsConn) Close(code uint16, reason string) {
	_ = w.write(8, append(binary.BigEndian.AppendUint16(nil, code), reason...))
	w.c.Close()
}

// Read devolve a proxima mensagem de texto; responde ping e close sozinho.
func (w *wsConn) Read() (string, error) {
	var msg []byte
	started := false
	for {
		_ = w.c.SetReadDeadline(time.Now().Add(90 * time.Second))
		var h [2]byte
		if _, err := io.ReadFull(w.r, h[:]); err != nil {
			return "", err
		}
		fin, op, n := h[0]&0x80 != 0, h[0]&0x0F, uint64(h[1]&0x7F)
		if h[0]&0x70 != 0 || h[1]&0x80 == 0 || (op >= 8 && (!fin || n > 125)) {
			return "", w.fail(1002)
		}
		if n >= 126 {
			b := make([]byte, 2+6*(n-126))
			if _, err := io.ReadFull(w.r, b); err != nil {
				return "", err
			}
			n = 0
			for _, x := range b {
				n = n<<8 | uint64(x)
			}
		}
		if n+uint64(len(msg)) > maxFrame {
			return "", w.fail(1009)
		}
		var mask [4]byte
		p := make([]byte, n)
		if _, err := io.ReadFull(w.r, mask[:]); err != nil {
			return "", err
		}
		if _, err := io.ReadFull(w.r, p); err != nil {
			return "", err
		}
		for i := range p {
			p[i] ^= mask[i%4]
		}
		switch op {
		case 0, 1:
			if (op == 1) == started {
				return "", w.fail(1002)
			}
			started = true
			if msg = append(msg, p...); fin {
				return string(msg), nil
			}
		case 8:
			w.Close(1000, "")
			return "", io.EOF
		case 9:
			if err := w.write(10, p); err != nil {
				return "", err
			}
		case 10:
		default:
			return "", w.fail(1003)
		}
	}
}

func (w *wsConn) fail(code uint16) error {
	w.Close(code, "")
	return errors.New("quadro WebSocket inválido")
}
