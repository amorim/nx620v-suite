package pqc

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// PeerSpec is the ONLY device metadata pushed to nx-edge (DMZ).
// Router admin passwords NEVER leave nx-core!
type PeerSpec struct {
	ID          int64  `json:"id"`
	UID         string `json:"uid"`
	FQDN        string `json:"fqdn"`
	MgmtIP      string `json:"mgmt_ip"`
	RouterLanIP string `json:"router_lan_ip"`
	IPSecPSK    string `json:"ipsec_psk"`
}

type SyncPeersReq struct {
	Peers        []PeerSpec       `json:"peers"`
	EnrollWindow *EnrollWindowReq `json:"enroll_window,omitempty"`
}

// EnrollWindowReq toggles the invite-gated TLS 1.3 enrollment listener on nx-edge.
type EnrollWindowReq struct {
	Active    bool   `json:"active"`
	Until     string `json:"until,omitempty"`
	OpenCount int    `json:"open_count"`
}

type EnrollWindowResp struct {
	OK         bool   `json:"ok"`
	Active     bool   `json:"active"`
	CertSHA256 string `json:"cert_sha256,omitempty"`
	ListenAddr string `json:"listen_addr,omitempty"`
}

// InviteTicket is embedded in clickable LAN enroll links (https://192.168.1.1:8620/#/enroll?t=nxinv1....).
// It carries zero server secrets — only the single-use/TTL invite code and double pinning hashes.
type InviteTicket struct {
	V           int    `json:"v"`
	Code        string `json:"code"`
	EnrollURL   string `json:"enroll_url"`
	CertSHA256  string `json:"cert_sha256,omitempty"`
	MLDSASHA256 string `json:"mldsa_sha256"`
	ExpiresAt   string `json:"exp"`
	Label       string `json:"label,omitempty"`
}

const InviteTicketPrefix = "nxinv1."

func EncodeInviteTicket(t InviteTicket) (string, error) {
	if t.V == 0 {
		t.V = 2
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	return InviteTicketPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

func DecodeInviteTicket(raw string) (*InviteTicket, error) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, InviteTicketPrefix) {
		return nil, errors.New("invalid invite ticket prefix")
	}
	dec, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, InviteTicketPrefix))
	if err != nil {
		return nil, err
	}
	var t InviteTicket
	if err := json.Unmarshal(dec, &t); err != nil {
		return nil, err
	}
	if t.V != 2 || strings.TrimSpace(t.Code) == "" || strings.TrimSpace(t.EnrollURL) == "" {
		return nil, errors.New("incomplete invite ticket")
	}
	return &t, nil
}

type TerminateSAReq struct {
	UID string `json:"uid"`
}

type SAUpEvent struct {
	PeerID   string `json:"peer_id"`
	RemoteIP string `json:"remote_ip"`
}

type InformEvent struct {
	MgmtIP       string   `json:"mgmt_ip"`
	OUI          string   `json:"oui"`
	ProductClass string   `json:"product_class"`
	SerialNumber string   `json:"serial_number"`
	Events       []string `json:"events"`
	CWMPUser     string   `json:"cwmp_user,omitempty"`
	CWMPPass     string   `json:"cwmp_pass,omitempty"`
}

// EnrollPubKeyBundle is served publicly so App/Web can seal credentials with HPKE (ML-KEM-768 + X25519).
type EnrollPubKeyBundle struct {
	Version        int    `json:"version"`
	Suite          string `json:"suite"`
	HPKEPubKeyB64  string `json:"hpke_pubkey_b64"`
	MLDSAPubKeyB64 string `json:"mldsa_pubkey_b64"`
	SignatureB64   string `json:"signature_b64"`
}

// EnrollPayloadPlain is encrypted inside SealedB64 using HPKE ML-KEM-768 + X25519 + AES-256-GCM.
type EnrollPayloadPlain struct {
	InviteCode  string `json:"invite_code"`
	Name        string `json:"name"`
	RouterLanIP string `json:"router_lan_ip"`
	SSHUser     string `json:"ssh_user"`
	SSHPass     string `json:"ssh_pass"`
}

// EnrollSealedReq is sent from App/Web -> nx-edge -> nx-core. nx-edge cannot decrypt SealedB64!
type EnrollSealedReq struct {
	SealedB64 string `json:"sealed_b64"`
}

// RevokeReq lets a device owner delete their credentials from nx-core immediately (Kill Switch).
type RevokeReq struct {
	DeviceUID   string `json:"device_uid"`
	RevokeToken string `json:"revoke_token"`
}

// ConfirmEnrollReq finalizes a pending enrollment after the router verifies and applies
// its local IPSec/TR-069 configuration, consuming the invite and closing the edge window.
type ConfirmEnrollReq struct {
	DeviceUID   string `json:"device_uid"`
	RevokeToken string `json:"revoke_token"`
}

// UpdateLanIPReq lets an enrolled router self-repair its LAN IP over its IPSec tunnel
// when the owner changes the local subnet/IP, authenticated with its revoke_token.
type UpdateLanIPReq struct {
	DeviceUID   string `json:"device_uid"`
	RevokeToken string `json:"revoke_token"`
	NewLanIP    string `json:"new_lan_ip"`
}

type ProvisionBundle struct {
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

func BuildProvisionBundle(id int64, uid, name, fqdn, mgmtIP, lanIP, psk, cwmpUser, cwmpPass, revokeToken, publicGW, serverID string) ProvisionBundle {
	var b ProvisionBundle
	b.SchemaVersion = 2
	b.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	b.DeviceUID = uid
	b.Name = name
	b.RevokeToken = revokeToken

	b.IPSec.RemoteGWAddress = publicGW
	b.IPSec.LocalIPMode = "1"
	b.IPSec.LocalIPAddress = lanIP
	b.IPSec.LocalMask = "255.255.255.255"
	b.IPSec.RemoteIPMode = "1"
	b.IPSec.RemoteIPAddress = mgmtIP
	b.IPSec.RemoteMask = "255.255.255.255"
	b.IPSec.KeyExMethod = "0"
	b.IPSec.AuthMethod = "0"
	b.IPSec.PSK = psk
	b.IPSec.PerfectFSEn = "1"
	b.IPSec.Ph1Mode = "aggressive"
	b.IPSec.Ph1MyIdType = "fqdn"
	b.IPSec.Ph1MyId = fqdn
	b.IPSec.Ph1PeerIdType = "fqdn"
	b.IPSec.Ph1PeerId = serverID
	b.IPSec.Ph1EncryptionAlo = "aes256"
	b.IPSec.Ph1IntegrityAlgo = "sha1"
	b.IPSec.Ph1DHGroup = "modp2048"
	b.IPSec.Ph1KeyTime = "3600"
	b.IPSec.Ph2EncryptionAlo = "aes256"
	b.IPSec.Ph2IntegrityAlgo = "hmac_sha1"
	b.IPSec.Ph2DHGroup = "modp2048"
	b.IPSec.Ph2KeyTime = "3600"

	b.CWMP.URL = "http://" + mgmtIP + ":7547/tr069"
	b.CWMP.Username = cwmpUser
	b.CWMP.Password = cwmpPass
	// Ephemeral boot-only mode: PeriodicInform disabled so tunnel opens ONLY on 1 BOOT!
	b.CWMP.PeriodicInformEnable = "0"
	b.CWMP.PeriodicInformInterval = "86400"
	b.CWMP.BoundIfName = "LAN"

	b.SSH.RemoteHost = mgmtIP + "/32"
	b.SSH.RemotePort = "22"
	b.SSH.SessionLifeTime = "0"

	b.HTTP.RemoteHost = mgmtIP + "/32"
	b.HTTP.RemotePort = "80"
	return b
}
