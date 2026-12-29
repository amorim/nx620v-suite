package main

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"nx-acs/pkg/pqc"
)

// CoreClient distributes and fails over PQC mTLS 1.3 + ML-DSA-65 signed requests across nx-core replicas.
type CoreClient struct {
	urls   []string
	cli    *http.Client
	signer *mldsa.PrivateKey
	rr     atomic.Uint64
}

func NewCoreClient(urls []string, tlsCfg *tls.Config, signer *mldsa.PrivateKey) *CoreClient {
	clean := make([]string, 0, len(urls))
	for _, u := range urls {
		if u = strings.TrimRight(strings.TrimSpace(u), "/"); u != "" {
			clean = append(clean, u)
		}
	}
	return &CoreClient{
		urls:   clean,
		signer: signer,
		cli: &http.Client{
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

func (c *CoreClient) doFailover(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	if len(c.urls) == 0 {
		return 0, nil, errors.New("no nx-core replica URLs configured")
	}
	start := int(c.rr.Add(1)-1) % len(c.urls)
	var lastErr error
	for i := 0; i < len(c.urls); i++ {
		base := c.urls[(start+i)%len(c.urls)]
		req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
		if err != nil {
			lastErr = err
			continue
		}
		if len(body) > 0 {
			req.Header.Set("Content-Type", "application/json")
		}
		if err := pqc.SignRequest(c.signer, req, body); err != nil {
			return 0, nil, err
		}
		resp, err := c.cli.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if rerr != nil {
			lastErr = rerr
			continue
		}
		// Only failover on transport errors or 5xx from a replica
		if resp.StatusCode >= 500 && i+1 < len(c.urls) {
			lastErr = fmt.Errorf("replica %s HTTP %d", base, resp.StatusCode)
			continue
		}
		return resp.StatusCode, raw, nil
	}
	return 502, nil, fmt.Errorf("all nx-core replicas unreachable: %w", lastErr)
}

func (c *CoreClient) FetchPeers(ctx context.Context) (*pqc.SyncPeersReq, error) {
	code, raw, err := c.doFailover(ctx, http.MethodGet, "/core/peers", nil)
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, fmt.Errorf("GET /core/peers HTTP %d: %s", code, string(raw))
	}
	var resp pqc.SyncPeersReq
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}
