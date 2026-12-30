package main

import (
	"bytes"
	"context"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	acsTicketPrefix = "nxinv1."
	acsHPKEInfo     = "nx-acs-enroll-hpke-mlkem768-x25519-v2"
)

type acsInviteTicket struct {
	V           int    `json:"v"`
	Code        string `json:"code"`
	EnrollURL   string `json:"enroll_url"`
	CertSHA256  string `json:"cert_sha256,omitempty"`
	MLDSASHA256 string `json:"mldsa_sha256"`
	ExpiresAt   string `json:"exp"`
	Label       string `json:"label,omitempty"`
}

type acsEnrollPubKeyBundle struct {
	Version        int    `json:"version"`
	Suite          string `json:"suite"`
	HPKEPubKeyB64  string `json:"hpke_pubkey_b64"`
	MLDSAPubKeyB64 string `json:"mldsa_pubkey_b64"`
	SignatureB64   string `json:"signature_b64"`
}

type acsProvisionBundle struct {
	SchemaVersion int               `json:"schema_version"`
	GeneratedAt   string            `json:"generated_at"`
	DeviceUID     string            `json:"device_uid"`
	Name          string            `json:"name"`
	RevokeToken   string            `json:"revoke_token,omitempty"`
	IPSec         map[string]string `json:"ipsec"`
	CWMP          map[string]string `json:"cwmp"`
	SSH           map[string]string `json:"ssh"`
	HTTP          map[string]string `json:"http"`
	SignatureB64  string            `json:"signature_b64,omitempty"`
}

type acsStatusPayload struct {
	Enrolled          bool   `json:"enrolled"`
	DeviceUID         string `json:"device_uid,omitempty"`
	Name              string `json:"name,omitempty"`
	MgmtIP            string `json:"mgmt_ip,omitempty"`
	LanIP             string `json:"lan_ip,omitempty"`
	GW                string `json:"gw,omitempty"`
	HasRevokeToken    bool   `json:"has_revoke_token"`
	AutoReapplyOnBoot bool   `json:"auto_reapply_on_boot"`
}

var detectLanIPv4 = detectBr0IPv4

func detectBr0IPv4() string {
	iface, err := net.InterfaceByName("br0")
	if err != nil {
		return ""
	}
	addrs, _ := iface.Addrs()
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok {
			if ip4 := ipNet.IP.To4(); ip4 != nil && ip4.IsPrivate() {
				return ip4.String()
			}
		}
	}
	return ""
}

func (s *Server) acsAutoReapplyEnabled() bool {
	return s.store.S("acs_enrolled") == "1" && s.store.S("acs_auto_reapply") != "0"
}

func (s *Server) acsStatus() acsStatusPayload {
	return acsStatusPayload{
		Enrolled:          s.store.S("acs_enrolled") == "1",
		DeviceUID:         s.store.S("acs_device_uid"),
		Name:              s.store.S("acs_device_name"),
		MgmtIP:            s.store.S("acs_mgmt_ip"),
		LanIP:             s.store.S("acs_lan_ip"),
		GW:                s.store.S("acs_gw"),
		HasRevokeToken:    s.store.S("acs_revoke_token") != "",
		AutoReapplyOnBoot: s.acsAutoReapplyEnabled(),
	}
}

func (s *Server) acsSettings(w http.ResponseWriter, r *http.Request) {
	var q struct {
		AutoReapplyOnBoot *bool `json:"auto_reapply_on_boot"`
	}
	if err := body(r, &q); err != nil {
		failErr(w, err)
		return
	}
	if q.AutoReapplyOnBoot != nil {
		if err := s.store.Set(map[string]string{"acs_auto_reapply": bit(*q.AutoReapplyOnBoot)}); err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.broadcastState("acs")
	reply(w, 200, M{"ok": true, "acs": s.acsStatus()})
}

// extractACSTicket accepts either a raw "nxinv1...." token or a full clickable URL
// like "https://192.168.1.1:8620/#/enroll?t=nxinv1....".
func extractACSTicket(raw string) (*acsInviteTicket, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, badRequest("Link ou token de convite vazio.")
	}
	if !strings.HasPrefix(s, acsTicketPrefix) {
		// Try parsing as URL containing ?t=nxinv1.... in query or hash fragment
		if idx := strings.Index(s, acsTicketPrefix); idx >= 0 {
			rest := s[idx:]
			if amp := strings.IndexAny(rest, "& #\r\n"); amp >= 0 {
				rest = rest[:amp]
			}
			if dec, err := url.QueryUnescape(rest); err == nil {
				s = dec
			} else {
				s = rest
			}
		}
	}
	if !strings.HasPrefix(s, acsTicketPrefix) {
		return nil, badRequest("Convite inválido (esperado prefixo nxinv1.).")
	}
	dec, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, acsTicketPrefix))
	if err != nil {
		return nil, badRequest("Token de convite corrompido.")
	}
	var t acsInviteTicket
	if err := json.Unmarshal(dec, &t); err != nil {
		return nil, badRequest("JSON do convite inválido.")
	}
	if t.V != 2 || strings.TrimSpace(t.Code) == "" || strings.TrimSpace(t.EnrollURL) == "" {
		return nil, badRequest("Convite incompleto.")
	}
	u, err := url.Parse(t.EnrollURL)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return nil, badRequest("URL do servidor de convite deve usar HTTPS.")
	}
	t.EnrollURL = strings.TrimRight(t.EnrollURL, "/")
	t.CertSHA256 = strings.ToLower(strings.TrimSpace(t.CertSHA256))
	t.MLDSASHA256 = strings.ToLower(strings.TrimSpace(t.MLDSASHA256))
	return &t, nil
}

func newPinnedEnrollClient(certSHA256 string) *http.Client {
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{
			tls.X25519MLKEM768,
			tls.SecP384r1MLKEM1024,
			tls.X25519,
			tls.CurveP384,
		},
	}
	pin := strings.ToLower(strings.TrimSpace(certSHA256))
	if pin != "" {
		// Strict leaf SHA-256 certificate pinning (zero CA dependency, zero MITM)
		tlsCfg.InsecureSkipVerify = true
		tlsCfg.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("servidor não apresentou certificado TLS")
			}
			sum := sha256.Sum256(rawCerts[0])
			got := hex.EncodeToString(sum[:])
			if got != pin {
				return fmt.Errorf("fingerprint TLS divergente (esperado %s, recebido %s)", pin[:12], got[:12])
			}
			return nil
		}
	}
	return &http.Client{
		Timeout:   25 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsCfg},
	}
}

func verifyACSMldsaSig(pk *mldsa.PublicKey, domain string, data []byte, sigB64 string) error {
	sig, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(sigB64))
	if err != nil {
		return errors.New("assinatura ML-DSA-65 inválida")
	}
	msg := append([]byte(domain+"\n"), data...)
	if err := mldsa.Verify(pk, msg, sig, nil); err != nil {
		return errors.New("falha na verificação da assinatura pós-quântica ML-DSA-65")
	}
	return nil
}

type acsSignedBundleExact struct {
	SchemaVersion int    `json:"schema_version"`
	GeneratedAt   string `json:"generated_at"`
	DeviceUID     string `json:"device_uid"`
	Name          string `json:"name"`
	RevokeToken   string `json:"revoke_token,omitempty"`
	IPSec         struct {
		RemoteGWAddress  string `json:"remoteGWAddress"`
		LocalIPMode      string `json:"localIPMode"`
		LocalIPAddress   string `json:"localIPAddress"`
		LocalMask        string `json:"localMask"`
		RemoteIPMode     string `json:"remoteIPMode"`
		RemoteIPAddress  string `json:"remoteIPAddress"`
		RemoteMask       string `json:"remoteMask"`
		KeyExMethod      string `json:"keyExMethod"`
		AuthMethod       string `json:"authMethod"`
		PSK              string `json:"PSK"`
		PerfectFSEn      string `json:"perfectFSEn"`
		Ph1Mode          string `json:"ph1Mode"`
		Ph1MyIdType      string `json:"ph1MyIdType"`
		Ph1MyId          string `json:"ph1MyId"`
		Ph1PeerIdType    string `json:"ph1PeerIdType"`
		Ph1PeerId        string `json:"ph1PeerId"`
		Ph1EncryptionAlo string `json:"ph1EncryptionAlo"`
		Ph1IntegrityAlgo string `json:"ph1IntegrityAlgo"`
		Ph1DHGroup       string `json:"ph1DHGroup"`
		Ph1KeyTime       string `json:"ph1KeyTime"`
		Ph2EncryptionAlo string `json:"ph2EncryptionAlo"`
		Ph2IntegrityAlgo string `json:"ph2IntegrityAlgo"`
		Ph2DHGroup       string `json:"ph2DHGroup"`
		Ph2KeyTime       string `json:"ph2KeyTime"`
	} `json:"ipsec"`
	CWMP struct {
		URL                    string `json:"URL"`
		Username               string `json:"username"`
		Password               string `json:"password"`
		PeriodicInformEnable   string `json:"periodicInformEnable"`
		PeriodicInformInterval string `json:"periodicInformInterval"`
		BoundIfName            string `json:"X_TP_BoundIfName"`
	} `json:"cwmp"`
	SSH struct {
		RemoteHost      string `json:"remoteHost"`
		RemotePort      string `json:"remotePort"`
		SessionLifeTime string `json:"sessionLifeTime"`
	} `json:"ssh"`
	HTTP struct {
		RemoteHost string `json:"remoteHost"`
		RemotePort string `json:"remotePort"`
	} `json:"http"`
	SignatureB64 string `json:"signature_b64,omitempty"`
}

func verifyProvisionBundleSignature(rawBundle []byte, pk *mldsa.PublicKey) (*acsProvisionBundle, error) {
	var b acsProvisionBundle
	if err := json.Unmarshal(rawBundle, &b); err != nil {
		return nil, errors.New("estrutura de provisionamento inválida")
	}
	if b.SchemaVersion != 2 || b.DeviceUID == "" || b.IPSec["remoteGWAddress"] == "" || b.IPSec["PSK"] == "" {
		return nil, errors.New("perfil de provisionamento incompleto")
	}
	if pk != nil {
		if b.SignatureB64 == "" {
			return nil, errors.New("perfil de provisionamento sem assinatura ML-DSA-65")
		}
		var exact acsSignedBundleExact
		if err := json.Unmarshal(rawBundle, &exact); err != nil {
			return nil, errors.New("falha ao validar estrutura assinada")
		}
		sigStr := exact.SignatureB64
		exact.SignatureB64 = ""
		unsigned, _ := json.Marshal(exact)
		if err := verifyACSMldsaSig(pk, "nx-acs-provision-bundle-v2", unsigned, sigStr); err != nil {
			return nil, err
		}
	}
	return &b, nil
}

func dmResultErr(action string, r M, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	if r == nil {
		return fmt.Errorf("%s: resposta vazia do roteador", action)
	}
	if ec, ok := r["errorcode"]; ok && ec != nil {
		return fmt.Errorf("%s (errorcode=%v)", action, ec)
	}
	if msg := strings.TrimSpace(text(r["error"])); msg != "" {
		return fmt.Errorf("%s (%s)", action, msg)
	}
	return fmt.Errorf("%s (resposta recusada: %s)", action, string(toJSON(r)))
}

func (s *Server) runEnrollSession(adminPass string, fn func(dm dmFunc)) {
	if fdm, ok := s.api.(ForceDataModel); ok {
		fdm.SessionWithOptions(adminPass, true, fn)
		return
	}
	s.api.Session(fn)
}

// preflightLocalGDPR validates the candidate Superadmin password and confirms read access
// to DEV2_IPSEC_CFG and DEV2_MANAGEMENT_SERVER BEFORE saving admin_pass or contacting the server.
// Automatically forces logout of any occupied stock web session and logs out cleanly on exit.
func (s *Server) preflightLocalGDPR(adminPass string) error {
	if s.api == nil {
		return errors.New("API local do roteador indisponível")
	}
	var preErr error
	s.runEnrollSession(adminPass, func(dm dmFunc) {
		r1, err := dm("DEV2_IPSEC_CFG", "gl", Fields{{"stack", stack0}})
		if err != nil || !dmOK(r1) {
			preErr = dmResultErr("falha ao validar acesso IPSec (/superadmin)", r1, err)
			return
		}
		r2, err := dm("DEV2_MANAGEMENT_SERVER", "go", Fields{{"stack", stack0}})
		if err != nil || !dmOK(r2) {
			preErr = dmResultErr("falha ao validar acesso TR-069 (/superadmin)", r2, err)
			return
		}
	})
	return preErr
}

func (s *Server) applyProvisionBundle(b *acsProvisionBundle) error {
	return s.applyProvisionBundleWithPass(b, "")
}

func (s *Server) applyProvisionBundleWithPass(b *acsProvisionBundle, adminPass string) error {
	if s.api == nil {
		return errors.New("API local do roteador indisponível")
	}
	var applyErr error
	s.runEnrollSession(adminPass, func(dm dmFunc) {
		connName := "nxacs_" + b.DeviceUID
		if len(connName) > 24 {
			connName = connName[:24]
		}
		_, _ = dm("DEV2_IPSEC", "so", Fields{{"stack", stack0}, {"enableDPD", "1"}})
		if r, err := dm("DEV2_IPSEC_CFG", "gl", Fields{{"stack", stack0}}); err == nil {
			for _, row := range dataList(r) {
				cname := text(row["connName"])
				myId := text(row["ph1MyId"])
				if cname == connName || strings.HasPrefix(cname, "nxacs_") || strings.HasPrefix(cname, "nx_test") ||
					(b.IPSec["ph1MyId"] != "" && myId == b.IPSec["ph1MyId"]) {
					if st := text(row["stack"]); st != "" {
						_, _ = dm("DEV2_IPSEC_CFG", "do", Fields{{"stack", st}})
					}
				}
			}
		}

		ipsecFields := Fields{
			{"stack", stack0},
			{"pstack", stack0},
			{"enable", "1"},
			{"connName", connName},
		}
		for k, v := range b.IPSec {
			ipsecFields = append(ipsecFields, Field{k, v})
		}
		r1, err := dm("DEV2_IPSEC_CFG", "ao", ipsecFields)
		if err != nil || !dmOK(r1) {
			applyErr = dmResultErr("falha ao configurar IPSec no roteador", r1, err)
			return
		}

		cwmpFields := Fields{
			{"stack", stack0},
			{"enableCWMP", "1"},
		}
		for k, v := range b.CWMP {
			cwmpFields = append(cwmpFields, Field{k, v})
		}
		r2, err := dm("DEV2_MANAGEMENT_SERVER", "so", cwmpFields)
		if err != nil || !dmOK(r2) {
			applyErr = dmResultErr("falha ao configurar TR-069 no roteador", r2, err)
			return
		}

		mgmtIP := b.IPSec["remoteIPAddress"]
		sshHost := b.SSH["remoteHost"]
		if sshHost == "" {
			sshHost = mgmtIP + "/32"
		}
		sshPort := b.SSH["remotePort"]
		if sshPort == "" {
			sshPort = "22"
		}
		sshLife := b.SSH["sessionLifeTime"]
		if sshLife == "" {
			sshLife = "0"
		}
		_, _ = dm("DEV2_SSH_CFG", "so", Fields{
			{"stack", stack0},
			{"localEnabled", "1"},
			{"remoteEnabled", "1"},
			{"remoteAll", "0"},
			{"remoteHost", sshHost},
			{"remotePort", sshPort},
			{"sessionLifeTime", sshLife},
		})

		httpHost := b.HTTP["remoteHost"]
		if httpHost == "" {
			httpHost = mgmtIP + "/32"
		}
		httpPort := b.HTTP["remotePort"]
		if httpPort == "" {
			httpPort = "80"
		}
		_, _ = dm("DEV2_HTTP_CFG", "so", Fields{
			{"stack", stack0},
			{"httpRemoteEnabled", "1"},
			{"httpRemotePort", httpPort},
			{"remoteAll", "0"},
			{"remoteHost", httpHost},
		})
	})
	return applyErr
}

func (s *Server) clearLocalACSConfig() {
	if s.api == nil {
		return
	}
	s.api.Session(func(dm dmFunc) {
		_, _ = dm("DEV2_MANAGEMENT_SERVER", "so", Fields{{"stack", stack0}, {"enableCWMP", "0"}})
		if r, err := dm("DEV2_IPSEC_CFG", "gl", Fields{{"stack", stack0}}); err == nil {
			for _, row := range dataList(r) {
				cname := text(row["connName"])
				if strings.HasPrefix(cname, "nxacs_") {
					if st := text(row["stack"]); st != "" {
						_, _ = dm("DEV2_IPSEC_CFG", "do", Fields{{"stack", st}})
					}
				}
			}
		}
		_, _ = dm("DEV2_SSH_CFG", "so", Fields{{"stack", stack0}, {"remoteEnabled", "0"}, {"remoteAll", "0"}})
		_, _ = dm("DEV2_HTTP_CFG", "so", Fields{{"stack", stack0}, {"httpRemoteEnabled", "0"}, {"remoteAll", "0"}})
	})
}

func (s *Server) acsParseTicket(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Ticket string `json:"ticket"`
	}
	if err := body(r, &q); err != nil {
		failErr(w, err)
		return
	}
	t, err := extractACSTicket(q.Ticket)
	if err != nil {
		failErr(w, err)
		return
	}
	expired := false
	if t.ExpiresAt != "" {
		if exp, perr := time.Parse(time.RFC3339, t.ExpiresAt); perr == nil && time.Now().After(exp) {
			expired = true
		}
	}
	reply(w, 200, M{
		"ok":             true,
		"enroll_url":     t.EnrollURL,
		"label":          t.Label,
		"expires_at":     t.ExpiresAt,
		"expired":        expired,
		"cert_sha256":    t.CertSHA256,
		"mldsa_sha256":   t.MLDSASHA256,
		"has_saved_pass": s.store.Get().Pass != "",
	})
}

func (s *Server) rollbackPendingEnroll(cli *http.Client, enrollURL, uid, revokeToken string) bool {
	if cli == nil || enrollURL == "" || uid == "" || revokeToken == "" {
		return false
	}
	rctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	payload, _ := json.Marshal(M{"device_uid": uid, "revoke_token": revokeToken})
	req, _ := http.NewRequestWithContext(rctx, http.MethodPost, enrollURL+"/v1/revoke", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := cli.Do(req)
	if err != nil {
		log.Printf("acs: rollback da reserva %s falhou: %v", uid, err)
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	resp.Body.Close()
	ok := resp.StatusCode == 200
	if !ok {
		log.Printf("acs: rollback da reserva %s retornou HTTP %d", uid, resp.StatusCode)
	}
	return ok
}

func (s *Server) confirmPendingEnroll(ctx context.Context, cli *http.Client, enrollURL, uid, revokeToken string) (int, error) {
	payload, _ := json.Marshal(M{"device_uid": uid, "revoke_token": revokeToken})
	var lastErr error
	var lastCode int
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(400 * time.Millisecond)
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, enrollURL+"/v1/enroll/confirm", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		resp, err := cli.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		resp.Body.Close()
		lastCode = resp.StatusCode
		if resp.StatusCode == 200 || resp.StatusCode == http.StatusNotFound {
			return resp.StatusCode, nil
		}
		var errObj struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &errObj)
		msg := strings.TrimSpace(errObj.Error)
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		lastErr = errors.New(msg)
		if resp.StatusCode < 500 {
			return resp.StatusCode, lastErr
		}
	}
	return lastCode, lastErr
}

func (s *Server) acsEnroll(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Ticket    string `json:"ticket"`
		Name      string `json:"name"`
		AdminPass string `json:"admin_pass"`
	}
	if err := body(r, &q); err != nil {
		failErr(w, err)
		return
	}
	t, err := extractACSTicket(q.Ticket)
	if err != nil {
		failErr(w, err)
		return
	}
	if t.ExpiresAt != "" {
		if exp, perr := time.Parse(time.RFC3339, t.ExpiresAt); perr == nil && time.Now().After(exp) {
			fail(w, http.StatusBadRequest, "Este link de convite já expirou. Solicite um novo convite.")
			return
		}
	}
	adminPass := strings.TrimSpace(q.AdminPass)
	if adminPass == "" {
		adminPass = s.store.Get().Pass
	}
	if adminPass == "" {
		fail(w, http.StatusBadRequest, "Informe a senha de administrador (/superadmin) do roteador.")
		return
	}
	name := strings.TrimSpace(q.Name)
	if name == "" {
		name = t.Label
	}
	if name == "" {
		name = "NX620v"
	}
	if len(name) > 64 {
		name = name[:64]
	}

	// Step 0 (Pre-flight local): authenticate on /superadmin (forcing logout of stock web session
	// if needed) and verify DEV2_IPSEC_CFG + DEV2_MANAGEMENT_SERVER read access BEFORE saving
	// admin_pass or touching the remote server.
	if err := s.preflightLocalGDPR(adminPass); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errBadAdminPass) {
			status = http.StatusUnauthorized
			fail(w, status, "Senha de administrador (/superadmin) incorreta. Nada foi enviado ao servidor; confira a senha e tente novamente.")
			return
		}
		fail(w, status, "Falha na validação local do roteador (nada foi enviado ao servidor): "+err.Error())
		return
	}

	// Persist admin_pass locally only AFTER pre-flight verification passes
	if q.AdminPass != "" {
		_ = s.store.Update(func(c *Config) { c.Pass = adminPass })
	}

	cli := newPinnedEnrollClient(t.CertSHA256)
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	// Step 1: Fetch and verify PQC HPKE public key signed by nx-core ML-DSA-65
	reqKey, _ := http.NewRequestWithContext(ctx, http.MethodGet, t.EnrollURL+"/v1/enroll/pubkey", nil)
	respKey, err := cli.Do(reqKey)
	if err != nil {
		fail(w, http.StatusBadGateway, "Não foi possível conectar ao servidor de convite (verifique se o convite ainda está ativo): "+err.Error())
		return
	}
	rawKey, _ := io.ReadAll(io.LimitReader(respKey.Body, 32<<10))
	respKey.Body.Close()
	if respKey.StatusCode != 200 {
		fail(w, http.StatusBadGateway, fmt.Sprintf("Servidor de convite recusou a consulta de chave (HTTP %d).", respKey.StatusCode))
		return
	}
	var pkBundle acsEnrollPubKeyBundle
	if err := json.Unmarshal(rawKey, &pkBundle); err != nil {
		fail(w, http.StatusBadGateway, "Chave pública PQC do servidor inválida.")
		return
	}
	mldsaPubBytes, err := base64.RawURLEncoding.DecodeString(pkBundle.MLDSAPubKeyB64)
	if err != nil {
		fail(w, http.StatusBadGateway, "Chave pública ML-DSA-65 malformada.")
		return
	}
	if t.MLDSASHA256 != "" {
		sum := sha256.Sum256(mldsaPubBytes)
		if hex.EncodeToString(sum[:]) != t.MLDSASHA256 {
			fail(w, http.StatusBadGateway, "Fingerprint da chave pós-quântica ML-DSA-65 não confere com o convite.")
			return
		}
	}
	mldsaPK, err := mldsa.NewPublicKey(mldsa.MLDSA65(), mldsaPubBytes)
	if err != nil {
		fail(w, http.StatusBadGateway, "Chave pública ML-DSA-65 inválida.")
		return
	}
	hpkePubBytes, err := base64.RawURLEncoding.DecodeString(pkBundle.HPKEPubKeyB64)
	if err != nil {
		fail(w, http.StatusBadGateway, "Chave pública HPKE malformada.")
		return
	}
	if err := verifyACSMldsaSig(mldsaPK, "nx-acs-enroll-pubkey-v2", hpkePubBytes, pkBundle.SignatureB64); err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}

	// Step 2: Seal credentials locally inside NX620v using HPKE ML-KEM-768 + X25519 + AES-256-GCM
	lanIP := detectLanIPv4()
	if lanIP == "" {
		lanIP = "192.168.1.1"
	}
	plainPayload, _ := json.Marshal(M{
		"invite_code":   t.Code,
		"name":          name,
		"router_lan_ip": lanIP,
		"ssh_user":      "admin",
		"ssh_pass":      adminPass,
	})
	defer clear(plainPayload)

	hpkePK, err := hpke.MLKEM768X25519().NewPublicKey(hpkePubBytes)
	if err != nil {
		fail(w, http.StatusBadGateway, "Chave HPKE ML-KEM-768+X25519 inválida.")
		return
	}
	sealed, err := hpke.Seal(hpkePK, hpke.HKDFSHA256(), hpke.AES256GCM(), []byte(acsHPKEInfo), plainPayload)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Falha ao cifrar credenciais com HPKE pós-quântico.")
		return
	}

	// Step 3: Submit opaque HPKE envelope to edge -> core (Phase 1: creates pending reservation)
	reqBody, _ := json.Marshal(M{"sealed_b64": base64.RawURLEncoding.EncodeToString(sealed)})
	reqEnr, _ := http.NewRequestWithContext(ctx, http.MethodPost, t.EnrollURL+"/v1/enroll", bytes.NewReader(reqBody))
	reqEnr.Header.Set("Content-Type", "application/json")
	respEnr, err := cli.Do(reqEnr)
	if err != nil {
		fail(w, http.StatusBadGateway, "Falha ao enviar cadastro cifrado ao servidor: "+err.Error())
		return
	}
	rawEnr, _ := io.ReadAll(io.LimitReader(respEnr.Body, 32<<10))
	respEnr.Body.Close()
	if respEnr.StatusCode != 200 {
		var errObj struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rawEnr, &errObj)
		msg := errObj.Error
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", respEnr.StatusCode)
		}
		fail(w, http.StatusBadRequest, "Servidor recusou o convite: "+msg)
		return
	}

	bundle, err := verifyProvisionBundleSignature(rawEnr, mldsaPK)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}

	// Step 4: Provision IPSec, TR-069, and locked-down SSH/HTTP ACLs on this NX620v
	if err := s.applyProvisionBundleWithPass(bundle, adminPass); err != nil {
		log.Printf("acs: applyProvisionBundle falhou para %s: %v — iniciando rollback automático", bundle.DeviceUID, err)
		s.clearLocalACSConfig()
		if s.rollbackPendingEnroll(cli, t.EnrollURL, bundle.DeviceUID, bundle.RevokeToken) {
			fail(w, http.StatusInternalServerError, err.Error()+" (reserva cancelada no servidor; o convite continua válido para nova tentativa)")
			return
		}
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Step 5 (Phase 2): Confirm enrollment so nx-core consumes the invite and closes edge enroll window
	if code, cerr := s.confirmPendingEnroll(ctx, cli, t.EnrollURL, bundle.DeviceUID, bundle.RevokeToken); cerr != nil {
		log.Printf("acs: confirmação do enroll %s falhou (HTTP %d): %v — revertendo", bundle.DeviceUID, code, cerr)
		s.clearLocalACSConfig()
		s.rollbackPendingEnroll(cli, t.EnrollURL, bundle.DeviceUID, bundle.RevokeToken)
		fail(w, http.StatusBadGateway, "Configuração aplicada localmente, mas falha ao confirmar no servidor: "+cerr.Error())
		return
	} else if code == http.StatusNotFound {
		log.Printf("acs: servidor sem endpoint /v1/enroll/confirm (HTTP 404); compatibilidade com nx-edge anterior")
	}

	_ = s.store.Set(map[string]string{
		"acs_enrolled":     "1",
		"acs_auto_reapply": "1",
		"acs_device_uid":   bundle.DeviceUID,
		"acs_device_name":  bundle.Name,
		"acs_mgmt_ip":      bundle.IPSec["remoteIPAddress"],
		"acs_lan_ip":       lanIP,
		"acs_gw":           bundle.IPSec["remoteGWAddress"],
		"acs_enroll_url":   t.EnrollURL,
		"acs_cert_sha256":  t.CertSHA256,
		"acs_revoke_token": bundle.RevokeToken,
	})
	s.broadcastState("acs")
	reply(w, 200, M{"ok": true, "acs": s.acsStatus()})
}

func (s *Server) readLocalIPSecLanIP() string {
	if s.api == nil {
		return ""
	}
	var found string
	s.api.Session(func(dm dmFunc) {
		if r, err := dm("DEV2_IPSEC_CFG", "gl", Fields{{"stack", stack0}}); err == nil {
			for _, row := range dataList(r) {
				if strings.HasPrefix(text(row["connName"]), "nxacs_") {
					if ip := strings.TrimSpace(text(row["localIPAddress"])); ip != "" {
						found = ip
						return
					}
				}
			}
		}
	})
	return found
}

func (s *Server) updateLocalIPSecLanIP(newLanIP string) error {
	if s.api == nil {
		return nil
	}
	var updateErr error
	s.api.Session(func(dm dmFunc) {
		r, err := dm("DEV2_IPSEC_CFG", "gl", Fields{{"stack", stack0}})
		if err != nil {
			updateErr = err
			return
		}
		updated := false
		for _, row := range dataList(r) {
			if strings.HasPrefix(text(row["connName"]), "nxacs_") {
				st := text(row["stack"])
				if st == "" {
					continue
				}
				r2, err := dm("DEV2_IPSEC_CFG", "so", Fields{
					{"stack", st},
					{"localIPAddress", newLanIP},
				})
				if err != nil || !dmOK(r2) {
					updateErr = dmResultErr("falha ao atualizar localIPAddress no IPSec local", r2, err)
					return
				}
				updated = true
			}
		}
		if !updated {
			updateErr = errors.New("perfil IPSec nxacs_* não encontrado no roteador")
		}
	})
	return updateErr
}

// reconcileACSLanIP detects when br0's IPv4 address changed after enrollment and
// self-repairs both nx-core/nx-edge (over the existing IPSec tunnel using a temporary
// loopback source alias for the previous LAN IP, with zero public ports opened) and
// the router's local DEV2_IPSEC_CFG profile.
func (s *Server) reconcileACSLanIP(ctx context.Context) (bool, error) {
	if s.store.S("acs_enrolled") != "1" {
		return false, nil
	}
	uid := s.store.S("acs_device_uid")
	tok := s.store.S("acs_revoke_token")
	mgmtIP := s.store.S("acs_mgmt_ip")
	enrollURL := s.store.S("acs_enroll_url")
	certSHA := s.store.S("acs_cert_sha256")
	if uid == "" || tok == "" || (mgmtIP == "" && enrollURL == "") {
		return false, nil
	}

	curIP := detectLanIPv4()
	if curIP == "" {
		return false, nil
	}
	savedIP := s.store.S("acs_lan_ip")
	if savedIP == "" {
		if ipsecIP := s.readLocalIPSecLanIP(); ipsecIP != "" {
			savedIP = ipsecIP
		} else {
			_ = s.store.Set(map[string]string{"acs_lan_ip": curIP})
			return false, nil
		}
	}
	if savedIP == curIP {
		return false, nil
	}

	log.Printf("acs: IP LAN mudou de %s para %s — iniciando auto-reparo...", savedIP, curIP)
	payload, _ := json.Marshal(M{
		"device_uid":   uid,
		"revoke_token": tok,
		"new_lan_ip":   curIP,
	})

	remoteOK := false
	var lastErr error

	// Attempt 1: send over the existing IPSec tunnel (port 7547 on xfrm+) using a temporary
	// loopback alias for savedIP so Linux XFRM matches the existing SA (old_lan_ip <-> mgmt_ip)
	// without needing to open the public enroll port.
	if mgmtIP != "" {
		srcIP := net.ParseIP(savedIP)
		addedLo := false
		if srcIP != nil && srcIP.To4() != nil && !srcIP.IsLoopback() && s.modem != nil && s.modem.sh != nil {
			_, _ = s.modem.sh.Run("ip addr add "+savedIP+"/32 dev lo 2>/dev/null || true", 3*time.Second)
			addedLo = true
			defer func() {
				if addedLo {
					_, _ = s.modem.sh.Run("ip addr del "+savedIP+"/32 dev lo 2>/dev/null || true", 3*time.Second)
				}
			}()
		}
		tr := &http.Transport{}
		if srcIP != nil && srcIP.To4() != nil && addedLo {
			d := &net.Dialer{
				LocalAddr: &net.TCPAddr{IP: srcIP, Port: 0},
				Timeout:   10 * time.Second,
			}
			tr.DialContext = d.DialContext
		}
		tunnelCli := &http.Client{Timeout: 12 * time.Second, Transport: tr}
		endpoint := "http://" + mgmtIP + ":7547/v1/update-lan-ip"
		if strings.HasPrefix(mgmtIP, "http://") || strings.HasPrefix(mgmtIP, "https://") {
			endpoint = strings.TrimRight(mgmtIP, "/") + "/v1/update-lan-ip"
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		resp, err := tunnelCli.Do(req)
		if err == nil {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
			resp.Body.Close()
			if resp.StatusCode == 200 {
				remoteOK = true
			} else {
				lastErr = fmt.Errorf("tunnel HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
			}
		} else {
			lastErr = err
		}
	}

	// Attempt 2: fallback over pinned HTTPS enroll URL (if invite window happens to be open)
	if !remoteOK && enrollURL != "" {
		cli := newPinnedEnrollClient(certSHA)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, enrollURL+"/v1/update-lan-ip", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		resp, err := cli.Do(req)
		if err == nil {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
			resp.Body.Close()
			if resp.StatusCode == 200 {
				remoteOK = true
			} else {
				lastErr = fmt.Errorf("enroll HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
			}
		} else {
			lastErr = err
		}
	}

	if !remoteOK {
		if lastErr == nil {
			lastErr = errors.New("falha ao notificar novo IP LAN ao servidor nx-acs")
		}
		return false, lastErr
	}

	if err := s.updateLocalIPSecLanIP(curIP); err != nil {
		return false, err
	}
	_ = s.store.Set(map[string]string{"acs_lan_ip": curIP})
	s.broadcastState("acs")
	log.Printf("acs: auto-reparo de IP LAN concluido (%s -> %s)", savedIP, curIP)
	return true, nil
}

func (s *Server) watchACSLanIP(ctx context.Context) {
	runOnce := func() {
		rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if _, err := s.reconcileACSLanIP(rctx); err != nil {
			log.Printf("acs: auto-reparo de IP LAN pendente (nova tentativa em 20s): %v", err)
		}
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(3 * time.Second):
		runOnce()
	}
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			runOnce()
		}
	}
}

func (s *Server) acsSyncLanIP(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	changed, err := s.reconcileACSLanIP(ctx)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	reply(w, 200, M{"ok": true, "updated": changed, "acs": s.acsStatus()})
}

func (s *Server) acsRevoke(w http.ResponseWriter, r *http.Request) {
	uid := s.store.S("acs_device_uid")
	tok := s.store.S("acs_revoke_token")
	mgmtIP := s.store.S("acs_mgmt_ip")
	enrollURL := s.store.S("acs_enroll_url")
	certSHA := s.store.S("acs_cert_sha256")

	remoteOK := false
	if uid != "" && tok != "" {
		payload, _ := json.Marshal(M{"device_uid": uid, "revoke_token": tok})
		// Attempt 1: over the device's own IPSec tunnel (works even when edge public enroll port is closed!)
		if mgmtIP != "" {
			tunnelCli := &http.Client{Timeout: 4 * time.Second}
			req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, "http://"+mgmtIP+":7547/v1/revoke", bytes.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			if resp, err := tunnelCli.Do(req); err == nil {
				remoteOK = resp.StatusCode == 200
				resp.Body.Close()
			}
		}
		// Attempt 2: fallback via pinned HTTPS enroll URL (if invite window is open)
		if !remoteOK && enrollURL != "" {
			cli := newPinnedEnrollClient(certSHA)
			req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, enrollURL+"/v1/revoke", bytes.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			if resp, err := cli.Do(req); err == nil {
				remoteOK = resp.StatusCode == 200
				resp.Body.Close()
			}
		}
	}

	// Always remove local IPSec/TR-069/remote SSH config on the NX620v immediately
	s.clearLocalACSConfig()
	_ = s.store.Set(map[string]string{
		"acs_enrolled":     "",
		"acs_auto_reapply": "",
		"acs_device_uid":   "",
		"acs_device_name":  "",
		"acs_mgmt_ip":      "",
		"acs_lan_ip":       "",
		"acs_gw":           "",
		"acs_enroll_url":   "",
		"acs_cert_sha256":  "",
		"acs_revoke_token": "",
	})
	s.broadcastState("acs")
	reply(w, 200, M{"ok": true, "remote_revoked": remoteOK, "acs": s.acsStatus()})
}
