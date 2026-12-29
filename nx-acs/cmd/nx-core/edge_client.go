package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/mldsa"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"nx-acs/pkg/pqc"
)

// EdgeClient talks exclusively to nx-edge over mTLS 1.3 PQC (X25519MLKEM768) + ML-DSA-65 signatures.
// Notice: nx-core has ZERO os/exec imports and ZERO direct XFRM/internet routing.
type EdgeClient struct {
	baseURL string
	tlsCfg  *tls.Config
	httpCli *http.Client
	signer  *mldsa.PrivateKey
}

func NewEdgeClient(baseURL string, tlsCfg *tls.Config, signer *mldsa.PrivateKey) *EdgeClient {
	return &EdgeClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		tlsCfg:  tlsCfg,
		signer:  signer,
		httpCli: &http.Client{
			Timeout: 15 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig:     tlsCfg,
				MaxIdleConns:        32,
				IdleConnTimeout:     30 * time.Second,
				TLSHandshakeTimeout: 8 * time.Second,
			},
		},
	}
}

func (e *EdgeClient) postSigned(ctx context.Context, path string, payload any) error {
	if e == nil || e.baseURL == "" {
		return nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := pqc.SignRequest(e.signer, req, raw); err != nil {
		return err
	}
	resp, err := e.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("edge %s HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

func (e *EdgeClient) postSignedResp(ctx context.Context, path string, payload any, out any) error {
	if e == nil || e.baseURL == "" {
		return nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := pqc.SignRequest(e.signer, req, raw); err != nil {
		return err
	}
	resp, err := e.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("edge %s HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if out != nil && len(b) > 0 {
		_ = json.Unmarshal(b, out)
	}
	return nil
}

func (e *EdgeClient) SyncPeers(ctx context.Context, peers []pqc.PeerSpec, win *pqc.EnrollWindowReq) error {
	return e.postSigned(ctx, "/edge/sync-peers", pqc.SyncPeersReq{Peers: peers, EnrollWindow: win})
}

func (e *EdgeClient) SetEnrollWindow(ctx context.Context, req pqc.EnrollWindowReq) (*pqc.EnrollWindowResp, error) {
	var resp pqc.EnrollWindowResp
	if err := e.postSignedResp(ctx, "/edge/enroll-window", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (e *EdgeClient) TerminateSA(ctx context.Context, uid string) error {
	return e.postSigned(ctx, "/edge/terminate", pqc.TerminateSAReq{UID: uid})
}

// DialRouter opens a scoped mTLS 1.3 PQC stream through nx-edge to ONLY <router_lan_ip>:<22|80> over xfrm<id>.
func (e *EdgeClient) DialRouter(ctx context.Context, uid string, port int) (net.Conn, error) {
	if port != 22 && port != 80 {
		return nil, fmt.Errorf("disallowed router port %d", port)
	}
	u, err := url.Parse(e.baseURL)
	if err != nil {
		return nil, err
	}
	addr := u.Host
	if !strings.Contains(addr, ":") {
		addr += ":443"
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp4", addr)
	if err != nil {
		return nil, fmt.Errorf("dial edge %s: %w", addr, err)
	}
	tlsConn := tls.Client(rawConn, e.tlsCfg.Clone())
	_ = tlsConn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		rawConn.Close()
		return nil, fmt.Errorf("edge PQC mTLS handshake: %w", err)
	}
	path := fmt.Sprintf("/edge/dial?uid=%s&port=%d", url.QueryEscape(uid), port)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+addr+path, nil)
	if err != nil {
		tlsConn.Close()
		return nil, err
	}
	if err := pqc.SignRequest(e.signer, req, nil); err != nil {
		tlsConn.Close()
		return nil, err
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "nx-tunnel")
	if err := req.Write(tlsConn); err != nil {
		tlsConn.Close()
		return nil, err
	}
	br := bufio.NewReader(tlsConn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		tlsConn.Close()
		return nil, fmt.Errorf("edge dial response: %w", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		tlsConn.Close()
		return nil, fmt.Errorf("edge dial rejected (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	_ = tlsConn.SetDeadline(time.Time{})
	return &bufferedConn{Conn: tlsConn, r: br}, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	if b.r.Buffered() > 0 {
		return b.r.Read(p)
	}
	return b.Conn.Read(p)
}

func parsePort(s string) (int, error) {
	p, err := strconv.Atoi(s)
	if err != nil || (p != 22 && p != 80) {
		return 0, fmt.Errorf("invalid port")
	}
	return p, nil
}
