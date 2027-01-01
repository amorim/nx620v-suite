package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnrollWarpAndProfileCreation(t *testing.T) {
	var sawReg, sawLic bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/reg":
			sawReg = true
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["key"] == "" {
				http.Error(w, "bad key", 400)
				return
			}
			_ = json.NewEncoder(w).Encode(M{
				"id":    "dev-warp-123",
				"token": "tok-abc",
				"account": M{
					"id":           "acc-1",
					"account_type": "free",
				},
				"config": M{
					"interface": M{
						"addresses": M{
							"v4": "172.16.0.2",
							"v6": "2606:4700:110:8a36::2",
						},
					},
					"peers": []M{
						{
							"public_key": "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo=",
							"endpoint": M{
								"host": "engage.cloudflareclient.com:2408",
								"v4":   "162.159.192.1:2408",
								"v6":   "[2606:4700:d0::a29f:c001]:2408",
							},
						},
					},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/reg/dev-warp-123/account":
			sawLic = true
			_ = json.NewEncoder(w).Encode(M{"account_type": "unlimited"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	oldURL := warpBaseURL
	warpBaseURL = srv.URL
	defer func() { warpBaseURL = oldURL }()

	dir := t.TempDir()
	st, err := openStore(dir + "/config.json")
	if err != nil {
		t.Fatal(err)
	}
	wg := NewWireGuard(nil, st, dir)
	out, err := wg.EnrollWarp(context.Background(), wgWarpEnrollReq{
		LicenseKey:   "TEST-WARP-PLUS-KEY",
		MTU:          1420,
		EndpointMode: "ipv6",
	})
	if err != nil {
		t.Fatalf("EnrollWarp falhou: %v", err)
	}
	if !sawReg || !sawLic {
		t.Fatalf("esperava POST /reg (%v) e PUT /account (%v)", sawReg, sawLic)
	}
	warpInfo, _ := out["warp"].(M)
	if warpInfo["account_type"] != "unlimited" || warpInfo["mtu"] != 1420 {
		t.Fatalf("warpInfo inesperado: %#v", warpInfo)
	}
	conf := str(warpInfo["conf"])
	if !strings.Contains(conf, "MTU = 1420") || !strings.Contains(conf, "[2606:4700:d0::a29f:c001]:2408") {
		t.Fatalf("conf gerado inesperado:\n%s", conf)
	}
	if len(wg.cfg.ClientProfiles) != 1 {
		t.Fatalf("esperava 1 perfil cliente salvo, obteve %d", len(wg.cfg.ClientProfiles))
	}
}
