package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nx-acs/pkg/pqc"

	_ "modernc.org/sqlite"
)

const (
	MaxActiveDevices = 500
	PendingEnrollTTL = 15 * time.Minute
)

type Device struct {
	ID                int64  `json:"id"`
	Name              string `json:"name"`
	UID               string `json:"device_uid"`
	FQDN              string `json:"fqdn"`
	MgmtIP            string `json:"mgmt_ip"`
	RouterLanIP       string `json:"router_lan_ip"`
	OUI               string `json:"oui"`
	SerialNumber      string `json:"serial_number"`
	IPSecPSK          string `json:"-"`
	CWMPUser          string `json:"cwmp_user,omitempty"`
	CWMPPass          string `json:"-"`
	SSHUser           string `json:"ssh_user,omitempty"`
	SSHPassEnc        string `json:"-"`
	RevokeTokenHash   string `json:"-"`
	CircuitFails      int    `json:"circuit_fails"`
	CircuitOpenUntil  string `json:"circuit_open_until"`
	Paused            bool   `json:"paused"`
	Revoked           bool   `json:"revoked"`
	EnrollState       string `json:"enroll_state"`
	InviteID          int64  `json:"invite_id,omitempty"`
	PendingExpiresAt  string `json:"pending_expires_at,omitempty"`
	CreatedAt         string `json:"created_at"`
	LastInformAt      string `json:"last_inform_at"`
	LastSAAt          string `json:"last_sa_at"`
	LastTriggerAt     string `json:"last_trigger_at"`
	LastTriggerStatus string `json:"last_trigger_status"`
	LastTriggerDetail string `json:"last_trigger_detail"`
}

type AuditEntry struct {
	ID        int64  `json:"id"`
	DeviceUID string `json:"device_uid"`
	Event     string `json:"event"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
	PrevHash  string `json:"prev_hash"`
	EntryHash string `json:"entry_hash"`
	CreatedAt string `json:"created_at"`
}

type Invite struct {
	ID           int64  `json:"id"`
	Label        string `json:"label"`
	MaxUses      int    `json:"max_uses"`
	UsedCount    int    `json:"used_count"`
	PendingCount int    `json:"pending_count"`
	Revoked      bool   `json:"revoked"`
	Active       bool   `json:"active"`
	ExpiresAt    string `json:"expires_at"`
	CreatedAt    string `json:"created_at"`
}

type Store struct {
	db         *sql.DB
	vault      *pqc.Vault
	peerDomain string
	auditMu    sync.Mutex
}

func sanitizePeerDomain(raw string) string {
	d := strings.Trim(strings.ToLower(strings.TrimSpace(raw)), ".")
	if d == "" || len(d) > 40 {
		return "nxacs.local"
	}
	for i := 0; i < len(d); i++ {
		c := d[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '.') {
			return "nxacs.local"
		}
	}
	return d
}

// SetPeerDomain configures the FQDN suffix used for newly provisioned devices
// (e.g. NX_CORE_PEER_DOMAIN=edge.internal -> nx-<uid>.edge.internal).
func (s *Store) SetPeerDomain(domain string) {
	s.peerDomain = sanitizePeerDomain(domain)
}

func OpenStore(dbPath string, vault *pqc.Vault) (*Store, error) {
	if vault == nil {
		return nil, errors.New("vault is required")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(8000)&_pragma=foreign_keys(ON)&_pragma=synchronous(FULL)", filepath.ToSlash(dbPath))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	_ = os.Chmod(dbPath, 0o600)
	s := &Store{db: db, vault: vault, peerDomain: sanitizePeerDomain(os.Getenv("NX_CORE_PEER_DOMAIN"))}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS devices (
	id                  INTEGER PRIMARY KEY AUTOINCREMENT,
	name                TEXT NOT NULL,
	device_uid          TEXT NOT NULL UNIQUE,
	fqdn                TEXT NOT NULL UNIQUE,
	mgmt_ip             TEXT NOT NULL UNIQUE,
	router_lan_ip       TEXT NOT NULL DEFAULT '192.168.1.1',
	oui                 TEXT NOT NULL DEFAULT '',
	serial_number       TEXT NOT NULL DEFAULT '',
	ipsec_psk_enc       TEXT NOT NULL,
	cwmp_user           TEXT NOT NULL UNIQUE,
	cwmp_pass_enc       TEXT NOT NULL,
	ssh_user            TEXT NOT NULL DEFAULT 'admin',
	ssh_pass_enc        TEXT NOT NULL DEFAULT '',
	revoke_token_hash   TEXT NOT NULL DEFAULT '',
	circuit_fails       INTEGER NOT NULL DEFAULT 0,
	circuit_open_until  TEXT NOT NULL DEFAULT '',
	paused              INTEGER NOT NULL DEFAULT 0,
	revoked             INTEGER NOT NULL DEFAULT 0,
	enroll_state        TEXT NOT NULL DEFAULT 'confirmed',
	invite_id           INTEGER NOT NULL DEFAULT 0,
	pending_expires_at  TEXT NOT NULL DEFAULT '',
	created_at          TEXT NOT NULL,
	last_inform_at      TEXT NOT NULL DEFAULT '',
	last_sa_at          TEXT NOT NULL DEFAULT '',
	last_trigger_at     TEXT NOT NULL DEFAULT '',
	last_trigger_status TEXT NOT NULL DEFAULT '',
	last_trigger_detail TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS invites (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	code_hash   TEXT NOT NULL UNIQUE,
	label       TEXT NOT NULL DEFAULT '',
	max_uses    INTEGER NOT NULL DEFAULT 1,
	used_count  INTEGER NOT NULL DEFAULT 0,
	revoked     INTEGER NOT NULL DEFAULT 0,
	expires_at  TEXT NOT NULL,
	created_at  TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS audit_log (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	device_uid TEXT NOT NULL,
	event      TEXT NOT NULL,
	status     TEXT NOT NULL,
	detail     TEXT NOT NULL DEFAULT '',
	prev_hash  TEXT NOT NULL,
	entry_hash TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_uid_ts ON audit_log(device_uid, id DESC);
`
	var err error
	for attempt := 0; attempt < 6; attempt++ {
		if _, err = s.db.Exec(schema); err == nil {
			// Idempotent additive column upgrades for zero-downtime rolling updates across nx-core replicas
			_, _ = s.db.Exec(`ALTER TABLE devices ADD COLUMN paused INTEGER NOT NULL DEFAULT 0`)
			_, _ = s.db.Exec(`ALTER TABLE devices ADD COLUMN enroll_state TEXT NOT NULL DEFAULT 'confirmed'`)
			_, _ = s.db.Exec(`ALTER TABLE devices ADD COLUMN invite_id INTEGER NOT NULL DEFAULT 0`)
			_, _ = s.db.Exec(`ALTER TABLE devices ADD COLUMN pending_expires_at TEXT NOT NULL DEFAULT ''`)
			_, _ = s.db.Exec(`ALTER TABLE invites ADD COLUMN revoked INTEGER NOT NULL DEFAULT 0`)
			return nil
		}
		time.Sleep(time.Duration(150*(attempt+1)) * time.Millisecond)
	}
	return err
}

func allocMgmtIP(id int64) (string, error) {
	if id < 1 || id > 65024 {
		return "", fmt.Errorf("device id %d out of 10.210.0.0/16 range", id)
	}
	z := id - 1
	return fmt.Sprintf("10.210.%d.%d", z/254, (z%254)+1), nil
}

func aadFor(uid, fqdn, field string) string {
	return uid + "|" + fqdn + "|" + field
}

func (s *Store) ActiveCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM devices WHERE revoked = 0`).Scan(&n)
	return n, err
}

// CreateDevice allocates a new device with a 256-bit PQC-safe IPSec PSK and vault-encrypted secrets.
// Returns (device, plainPSK, plainCWMPPass, plainRevokeToken, err).
func (s *Store) CreateDevice(name, routerLanIP, sshUser string, sshPass []byte) (*Device, string, string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 {
		return nil, "", "", "", errors.New("device name must be 1..64 chars")
	}
	routerLanIP = strings.TrimSpace(routerLanIP)
	if routerLanIP == "" {
		routerLanIP = "192.168.1.1"
	}
	if ip := net.ParseIP(routerLanIP); ip == nil || ip.To4() == nil || !ip.IsPrivate() {
		return nil, "", "", "", fmt.Errorf("router_lan_ip must be a private IPv4 address: %q", routerLanIP)
	}
	sshUser = strings.TrimSpace(sshUser)
	if sshUser == "" {
		sshUser = "admin"
	}
	if len(sshPass) == 0 || len(sshPass) > 128 {
		return nil, "", "", "", errors.New("ssh_pass must be 1..128 bytes")
	}
	if n, err := s.ActiveCount(); err == nil && n >= MaxActiveDevices {
		return nil, "", "", "", errors.New("maximum active device quota reached")
	}

	uid := pqc.RandomHex(6)
	domain := sanitizePeerDomain(s.peerDomain)
	fqdn := fmt.Sprintf("nx-%s.%s", uid, domain)
	// Full 256-bit random PSK (43 URL-safe chars; NX620v allows up to 255 chars -> 128-bit Grover PQC strength)
	psk := pqc.RandomToken(32)
	cwmpUser := "nx-" + uid
	cwmpPass := pqc.RandomToken(24)
	revokeToken := "rvk_" + pqc.RandomToken(24)
	revokeHash := pqc.SHA3Hex([]byte(revokeToken))

	pskEnc, err := s.vault.SealSecret([]byte(psk), aadFor(uid, fqdn, "psk"))
	if err != nil {
		return nil, "", "", "", err
	}
	cwmpEnc, err := s.vault.SealSecret([]byte(cwmpPass), aadFor(uid, fqdn, "cwmp"))
	if err != nil {
		return nil, "", "", "", err
	}
	sshEnc, err := s.vault.SealSecret(sshPass, aadFor(uid, fqdn, "ssh"))
	if err != nil {
		return nil, "", "", "", err
	}
	now := time.Now().UTC().Format(time.RFC3339)

	tx, err := s.db.Begin()
	if err != nil {
		return nil, "", "", "", err
	}
	defer tx.Rollback()

	res, err := tx.Exec(
		`INSERT INTO devices (name, device_uid, fqdn, mgmt_ip, router_lan_ip, ipsec_psk_enc, cwmp_user, cwmp_pass_enc, ssh_user, ssh_pass_enc, revoke_token_hash, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		name, uid, fqdn, "pending-"+uid, routerLanIP, pskEnc, cwmpUser, cwmpEnc, sshUser, sshEnc, revokeHash, now,
	)
	if err != nil {
		return nil, "", "", "", err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, "", "", "", err
	}
	mgmtIP, err := allocMgmtIP(id)
	if err != nil {
		return nil, "", "", "", err
	}
	if _, err := tx.Exec(`UPDATE devices SET mgmt_ip = ? WHERE id = ?`, mgmtIP, id); err != nil {
		return nil, "", "", "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", "", "", err
	}
	s.AddAudit(uid, "device_created", "ok", fmt.Sprintf("name=%s mgmt_ip=%s lan_ip=%s", name, mgmtIP, routerLanIP))
	dev, err := s.GetByUID(uid)
	return dev, psk, cwmpPass, revokeToken, err
}

func (s *Store) withImmediateTx(fn func(ctx context.Context, conn *sql.Conn) error) error {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	if err := fn(ctx, conn); err != nil {
		_, _ = conn.ExecContext(ctx, `ROLLBACK`)
		return err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		_, _ = conn.ExecContext(ctx, `ROLLBACK`)
		return err
	}
	return nil
}

// ExpirePendingDevices revokes and wipes any unconfirmed pending enrollments past their TTL,
// freeing their invite slots for retry without ever incrementing invites.used_count.
func (s *Store) ExpirePendingDevices() ([]string, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	var expired []string
	err := s.withImmediateTx(func(ctx context.Context, conn *sql.Conn) error {
		rows, err := conn.QueryContext(ctx,
			`SELECT device_uid FROM devices WHERE revoked = 0 AND enroll_state = 'pending' AND pending_expires_at != '' AND pending_expires_at <= ?`,
			now,
		)
		if err != nil {
			return err
		}
		for rows.Next() {
			var uid string
			if err := rows.Scan(&uid); err != nil {
				rows.Close()
				return err
			}
			expired = append(expired, uid)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(expired) == 0 {
			return nil
		}
		_, err = conn.ExecContext(ctx,
			`UPDATE devices SET revoked = 1, paused = 0, ssh_pass_enc = '', revoke_token_hash = '', enroll_state = 'expired', pending_expires_at = '' WHERE revoked = 0 AND enroll_state = 'pending' AND pending_expires_at != '' AND pending_expires_at <= ?`,
			now,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, uid := range expired {
		s.AddAudit(uid, "enroll_pending_expired", "ok", "pending enrollment TTL expired without confirmation")
	}
	return expired, nil
}

// ReserveInviteAndCreateDevice implements phase 1 of the 2-phase enrollment flow:
// validates the invite WITHOUT incrementing used_count, supersedes any stale unconfirmed
// pending reservation occupying the invite's capacity, and creates the device in state 'pending'.
func (s *Store) ReserveInviteAndCreateDevice(code, name, routerLanIP, sshUser string, sshPass []byte, pendingTTL time.Duration) (*Device, string, string, string, []string, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, "", "", "", nil, errors.New("invite_code is required")
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 {
		return nil, "", "", "", nil, errors.New("device name must be 1..64 chars")
	}
	routerLanIP = strings.TrimSpace(routerLanIP)
	if routerLanIP == "" {
		routerLanIP = "192.168.1.1"
	}
	if ip := net.ParseIP(routerLanIP); ip == nil || ip.To4() == nil || !ip.IsPrivate() {
		return nil, "", "", "", nil, fmt.Errorf("router_lan_ip must be a private IPv4 address: %q", routerLanIP)
	}
	sshUser = strings.TrimSpace(sshUser)
	if sshUser == "" {
		sshUser = "admin"
	}
	if len(sshPass) == 0 || len(sshPass) > 128 {
		return nil, "", "", "", nil, errors.New("ssh_pass must be 1..128 bytes")
	}
	if pendingTTL <= 0 {
		pendingTTL = PendingEnrollTTL
	}

	_, _ = s.ExpirePendingDevices()

	uid := pqc.RandomHex(6)
	domain := sanitizePeerDomain(s.peerDomain)
	fqdn := fmt.Sprintf("nx-%s.%s", uid, domain)
	psk := pqc.RandomToken(32)
	cwmpUser := "nx-" + uid
	cwmpPass := pqc.RandomToken(24)
	revokeToken := "rvk_" + pqc.RandomToken(24)
	revokeHash := pqc.SHA3Hex([]byte(revokeToken))

	pskEnc, err := s.vault.SealSecret([]byte(psk), aadFor(uid, fqdn, "psk"))
	if err != nil {
		return nil, "", "", "", nil, err
	}
	cwmpEnc, err := s.vault.SealSecret([]byte(cwmpPass), aadFor(uid, fqdn, "cwmp"))
	if err != nil {
		return nil, "", "", "", nil, err
	}
	sshEnc, err := s.vault.SealSecret(sshPass, aadFor(uid, fqdn, "ssh"))
	if err != nil {
		return nil, "", "", "", nil, err
	}

	codeHash := pqc.SHA3Hex([]byte(code))
	nowT := time.Now().UTC()
	now := nowT.Format(time.RFC3339)
	pendingExp := nowT.Add(pendingTTL).Format(time.RFC3339)

	var invID int64
	var mgmtIP string
	var superseded []string
	var inviteDenied bool

	err = s.withImmediateTx(func(ctx context.Context, conn *sql.Conn) error {
		var maxUses, usedCount int
		err := conn.QueryRowContext(ctx,
			`SELECT id, max_uses, used_count FROM invites WHERE code_hash = ? AND revoked = 0 AND used_count < max_uses AND expires_at > ?`,
			codeHash, now,
		).Scan(&invID, &maxUses, &usedCount)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				inviteDenied = true
				return errors.New("invalid, expired, or already-used invite code")
			}
			return err
		}

		// Supersede oldest unconfirmed pending reservation(s) if this invite's remaining
		// slots are currently occupied by unconfirmed attempts (e.g. network drop before rollback).
		rows, err := conn.QueryContext(ctx,
			`SELECT device_uid FROM devices WHERE invite_id = ? AND revoked = 0 AND enroll_state = 'pending' ORDER BY id ASC`,
			invID,
		)
		if err != nil {
			return err
		}
		var existingPending []string
		for rows.Next() {
			var puid string
			if err := rows.Scan(&puid); err != nil {
				rows.Close()
				return err
			}
			existingPending = append(existingPending, puid)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if need := (usedCount + len(existingPending) + 1) - maxUses; need > 0 {
			if need > len(existingPending) {
				need = len(existingPending)
			}
			for _, oldUID := range existingPending[:need] {
				if _, err := conn.ExecContext(ctx,
					`UPDATE devices SET revoked = 1, paused = 0, ssh_pass_enc = '', revoke_token_hash = '', enroll_state = 'superseded', pending_expires_at = '' WHERE device_uid = ? AND revoked = 0 AND enroll_state = 'pending'`,
					oldUID,
				); err != nil {
					return err
				}
				superseded = append(superseded, oldUID)
			}
		}

		var activeCnt int
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices WHERE revoked = 0`).Scan(&activeCnt); err == nil && activeCnt >= MaxActiveDevices {
			return errors.New("maximum active device quota reached")
		}

		res, err := conn.ExecContext(ctx,
			`INSERT INTO devices (name, device_uid, fqdn, mgmt_ip, router_lan_ip, ipsec_psk_enc, cwmp_user, cwmp_pass_enc, ssh_user, ssh_pass_enc, revoke_token_hash, enroll_state, invite_id, pending_expires_at, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?)`,
			name, uid, fqdn, "pending-"+uid, routerLanIP, pskEnc, cwmpUser, cwmpEnc, sshUser, sshEnc, revokeHash, invID, pendingExp, now,
		)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		mgmtIP, err = allocMgmtIP(id)
		if err != nil {
			return err
		}
		_, err = conn.ExecContext(ctx, `UPDATE devices SET mgmt_ip = ? WHERE id = ?`, mgmtIP, id)
		return err
	})
	if err != nil {
		if inviteDenied {
			s.AddAudit("system", "invite_rejected", "denied", "invalid, expired, or exhausted invite code")
		}
		return nil, "", "", "", nil, err
	}
	for _, oldUID := range superseded {
		s.AddAudit(oldUID, "enroll_pending_superseded", "ok", fmt.Sprintf("replaced_by=%s invite_id=%d", uid, invID))
	}
	s.AddAudit(uid, "device_pending_created", "ok", fmt.Sprintf("name=%s mgmt_ip=%s lan_ip=%s invite_id=%d expires_at=%s", name, mgmtIP, routerLanIP, invID, pendingExp))
	dev, err := s.GetByUID(uid)
	return dev, psk, cwmpPass, revokeToken, superseded, err
}

// ConfirmPendingDevice implements phase 2 of the 2-phase enrollment flow:
// transitions a pending device to 'confirmed' and atomically increments invites.used_count.
// Safe and idempotent across repeated calls (explicit confirm + sa-up/inform fallback).
func (s *Store) ConfirmPendingDevice(uid, source string) (bool, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	var confirmedNow bool
	var invID int64
	var expiredNow bool
	var inviteInvalid bool

	err := s.withImmediateTx(func(ctx context.Context, conn *sql.Conn) error {
		var state, pendingExp string
		var revoked int
		err := conn.QueryRowContext(ctx,
			`SELECT enroll_state, invite_id, pending_expires_at, revoked FROM devices WHERE device_uid = ?`,
			uid,
		).Scan(&state, &invID, &pendingExp, &revoked)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errors.New("device not found")
			}
			return err
		}
		if revoked != 0 {
			return errors.New("device is revoked")
		}
		if state == "confirmed" || state == "" {
			return nil
		}
		if pendingExp != "" && pendingExp <= now {
			_, _ = conn.ExecContext(ctx,
				`UPDATE devices SET revoked = 1, paused = 0, ssh_pass_enc = '', revoke_token_hash = '', enroll_state = 'expired', pending_expires_at = '' WHERE device_uid = ?`,
				uid,
			)
			expiredNow = true
			return nil
		}
		if invID > 0 {
			res, err := conn.ExecContext(ctx,
				`UPDATE invites SET used_count = used_count + 1 WHERE id = ? AND revoked = 0 AND used_count < max_uses`,
				invID,
			)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				_, _ = conn.ExecContext(ctx,
					`UPDATE devices SET revoked = 1, paused = 0, ssh_pass_enc = '', revoke_token_hash = '', enroll_state = 'cancelled', pending_expires_at = '' WHERE device_uid = ?`,
					uid,
				)
				inviteInvalid = true
				return nil
			}
		}
		if _, err := conn.ExecContext(ctx,
			`UPDATE devices SET enroll_state = 'confirmed', pending_expires_at = '' WHERE device_uid = ? AND revoked = 0`,
			uid,
		); err != nil {
			return err
		}
		confirmedNow = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if expiredNow {
		s.AddAudit(uid, "enroll_pending_expired", "denied", "confirmation arrived after pending TTL")
		return false, errors.New("pending enrollment expired")
	}
	if inviteInvalid {
		s.AddAudit(uid, "enroll_confirm_rejected", "denied", fmt.Sprintf("invite_id=%d revoked or exhausted", invID))
		return false, errors.New("invite is no longer valid")
	}
	if confirmedNow {
		s.AddAudit(uid, "enroll_confirmed", "ok", fmt.Sprintf("source=%s invite_id=%d", source, invID))
	}
	return confirmedNow, nil
}

const deviceCols = `id, name, device_uid, fqdn, mgmt_ip, router_lan_ip, oui, serial_number, ipsec_psk_enc, cwmp_user, cwmp_pass_enc, ssh_user, ssh_pass_enc, revoke_token_hash, circuit_fails, circuit_open_until, paused, revoked, enroll_state, invite_id, pending_expires_at, created_at, last_inform_at, last_sa_at, last_trigger_at, last_trigger_status, last_trigger_detail`

func scanDevice(row interface{ Scan(dest ...any) error }) (*Device, error) {
	var d Device
	var paused, rev int
	err := row.Scan(
		&d.ID, &d.Name, &d.UID, &d.FQDN, &d.MgmtIP, &d.RouterLanIP,
		&d.OUI, &d.SerialNumber, &d.IPSecPSK, &d.CWMPUser, &d.CWMPPass,
		&d.SSHUser, &d.SSHPassEnc, &d.RevokeTokenHash,
		&d.CircuitFails, &d.CircuitOpenUntil, &paused, &rev,
		&d.EnrollState, &d.InviteID, &d.PendingExpiresAt, &d.CreatedAt,
		&d.LastInformAt, &d.LastSAAt, &d.LastTriggerAt, &d.LastTriggerStatus, &d.LastTriggerDetail,
	)
	if err != nil {
		return nil, err
	}
	d.Paused = paused != 0
	d.Revoked = rev != 0
	if d.EnrollState == "" {
		d.EnrollState = "confirmed"
	}
	return &d, nil
}

func (s *Store) GetByUID(uid string) (*Device, error) {
	return scanDevice(s.db.QueryRow(`SELECT `+deviceCols+` FROM devices WHERE device_uid = ?`, uid))
}

func (s *Store) GetByFQDN(fqdn string) (*Device, error) {
	return scanDevice(s.db.QueryRow(`SELECT `+deviceCols+` FROM devices WHERE fqdn = ?`, fqdn))
}

func (s *Store) GetByMgmtIP(ip string) (*Device, error) {
	return scanDevice(s.db.QueryRow(`SELECT `+deviceCols+` FROM devices WHERE mgmt_ip = ?`, ip))
}

func (s *Store) ListDevices(includeRevoked bool) ([]*Device, error) {
	q := `SELECT ` + deviceCols + ` FROM devices`
	if !includeRevoked {
		q += ` WHERE revoked = 0`
	}
	q += ` ORDER BY id ASC`
	rows, err := s.db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ActivePeerSpecs returns the minimal non-sensitive IPSec peer table pushed to nx-edge (DMZ).
// Paused and revoked devices are excluded so nx-edge drops their tunnels immediately.
func (s *Store) ActivePeerSpecs() ([]pqc.PeerSpec, error) {
	devs, err := s.ListDevices(false)
	if err != nil {
		return nil, err
	}
	peers := make([]pqc.PeerSpec, 0, len(devs))
	for _, d := range devs {
		if d.Paused {
			continue
		}
		pskBytes, err := s.vault.OpenSecret(d.IPSecPSK, aadFor(d.UID, d.FQDN, "psk"))
		if err != nil {
			return nil, fmt.Errorf("unwrap psk %s: %w", d.UID, err)
		}
		pskStr := string(pskBytes)
		clear(pskBytes)
		peers = append(peers, pqc.PeerSpec{
			ID:          d.ID,
			UID:         d.UID,
			FQDN:        d.FQDN,
			MgmtIP:      d.MgmtIP,
			RouterLanIP: d.RouterLanIP,
			IPSecPSK:    pskStr,
		})
	}
	return peers, nil
}

func (s *Store) OpenSSHPass(d *Device) ([]byte, error) {
	if d.SSHPassEnc == "" {
		return nil, errors.New("ssh password not set")
	}
	return s.vault.OpenSecret(d.SSHPassEnc, aadFor(d.UID, d.FQDN, "ssh"))
}

func (s *Store) OpenPSK(d *Device) (string, error) {
	b, err := s.vault.OpenSecret(d.IPSecPSK, aadFor(d.UID, d.FQDN, "psk"))
	if err != nil {
		return "", err
	}
	defer clear(b)
	return string(b), nil
}

func (s *Store) OpenCWMPPass(d *Device) (string, error) {
	b, err := s.vault.OpenSecret(d.CWMPPass, aadFor(d.UID, d.FQDN, "cwmp"))
	if err != nil {
		return "", err
	}
	defer clear(b)
	return string(b), nil
}

func (s *Store) SetSSHPassword(uid, sshUser string, sshPass []byte) error {
	d, err := s.GetByUID(uid)
	if err != nil {
		return err
	}
	if strings.TrimSpace(sshUser) == "" {
		sshUser = "admin"
	}
	enc, err := s.vault.SealSecret(sshPass, aadFor(d.UID, d.FQDN, "ssh"))
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE devices SET ssh_user = ?, ssh_pass_enc = ?, circuit_fails = 0, circuit_open_until = '' WHERE device_uid = ?`, sshUser, enc, uid)
	if err == nil {
		s.AddAudit(uid, "ssh_credentials_updated", "ok", "user="+sshUser)
	}
	return err
}

// RevokeAndWipe permanently revokes a device and cryptographically erases its encrypted SSH secret.
func (s *Store) RevokeAndWipe(uid, reason string) error {
	res, err := s.db.Exec(
		`UPDATE devices SET revoked = 1, paused = 0, ssh_pass_enc = '', revoke_token_hash = '', pending_expires_at = '', enroll_state = CASE WHEN enroll_state = 'pending' THEN 'cancelled' ELSE enroll_state END WHERE device_uid = ?`,
		uid,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	s.AddAudit(uid, "device_revoked", "ok", reason)
	return nil
}

func (s *Store) SetDevicePaused(uid string, paused bool) error {
	v := 0
	ev := "device_resumed"
	if paused {
		v = 1
		ev = "device_paused"
	}
	res, err := s.db.Exec(`UPDATE devices SET paused = ? WHERE device_uid = ? AND revoked = 0`, v, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	s.AddAudit(uid, ev, "ok", "admin")
	return nil
}

func (s *Store) RenameDevice(uid, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 {
		return errors.New("device name must be 1..64 chars")
	}
	res, err := s.db.Exec(`UPDATE devices SET name = ? WHERE device_uid = ?`, name, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	s.AddAudit(uid, "device_renamed", "ok", "name="+name)
	return nil
}

func (s *Store) ResetDeviceCircuit(uid string) error {
	res, err := s.db.Exec(`UPDATE devices SET circuit_fails = 0, circuit_open_until = '' WHERE device_uid = ?`, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	s.AddAudit(uid, "circuit_breaker_reset", "ok", "admin")
	return nil
}

func (s *Store) VerifyRevokeToken(uid, token string) (*Device, error) {
	d, err := s.GetByUID(uid)
	if err != nil || d.Revoked || d.RevokeTokenHash == "" {
		return nil, errors.New("invalid device or revoke token")
	}
	if !pqc.ConstantTimeHashMatch(token, d.RevokeTokenHash) {
		s.AddAudit(uid, "revoke_denied", "denied", "invalid revoke token")
		return nil, errors.New("invalid revoke token")
	}
	return d, nil
}

func (s *Store) UpdateDeviceLanIP(uid, newLanIP string) error {
	newLanIP = strings.TrimSpace(newLanIP)
	ip := net.ParseIP(newLanIP)
	if ip == nil || ip.To4() == nil || !ip.IsPrivate() || ip.IsLoopback() || ip.IsMulticast() {
		return fmt.Errorf("new_lan_ip must be a private IPv4 address: %q", newLanIP)
	}
	res, err := s.db.Exec(`UPDATE devices SET router_lan_ip = ? WHERE device_uid = ? AND revoked = 0`, newLanIP, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	s.AddAudit(uid, "lan_ip_updated", "ok", "lan_ip="+newLanIP)
	return nil
}

func (s *Store) CreateInvite(label string, maxUses int, ttl time.Duration) (string, *Invite, error) {
	if maxUses < 1 {
		maxUses = 1
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	code := "NXINV-" + pqc.RandomToken(18)
	hash := pqc.SHA3Hex([]byte(code))
	now := time.Now().UTC()
	exp := now.Add(ttl).Format(time.RFC3339)
	res, err := s.db.Exec(
		`INSERT INTO invites (code_hash, label, max_uses, used_count, expires_at, created_at) VALUES (?, ?, ?, 0, ?, ?)`,
		hash, strings.TrimSpace(label), maxUses, exp, now.Format(time.RFC3339),
	)
	if err != nil {
		return "", nil, err
	}
	id, _ := res.LastInsertId()
	s.AddAudit("system", "invite_created", "ok", fmt.Sprintf("id=%d label=%s max_uses=%d", id, label, maxUses))
	return code, &Invite{ID: id, Label: label, MaxUses: maxUses, Active: true, ExpiresAt: exp, CreatedAt: now.Format(time.RFC3339)}, nil
}

func (s *Store) ListInvites() ([]*Invite, error) {
	_, _ = s.ExpirePendingDevices()
	pendingByInv := map[int64]int{}
	if prows, perr := s.db.Query(`SELECT invite_id, COUNT(*) FROM devices WHERE revoked = 0 AND enroll_state = 'pending' AND invite_id > 0 GROUP BY invite_id`); perr == nil {
		for prows.Next() {
			var iid int64
			var cnt int
			if prows.Scan(&iid, &cnt) == nil {
				pendingByInv[iid] = cnt
			}
		}
		prows.Close()
	}
	rows, err := s.db.Query(`SELECT id, label, max_uses, used_count, revoked, expires_at, created_at FROM invites ORDER BY id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nowStr := time.Now().UTC().Format(time.RFC3339)
	var out []*Invite
	for rows.Next() {
		var inv Invite
		var rev int
		if err := rows.Scan(&inv.ID, &inv.Label, &inv.MaxUses, &inv.UsedCount, &rev, &inv.ExpiresAt, &inv.CreatedAt); err != nil {
			return nil, err
		}
		inv.Revoked = rev != 0
		inv.PendingCount = pendingByInv[inv.ID]
		inv.Active = !inv.Revoked && inv.UsedCount < inv.MaxUses && inv.ExpiresAt > nowStr
		out = append(out, &inv)
	}
	return out, rows.Err()
}

func (s *Store) RevokeInvite(id int64) error {
	res, err := s.db.Exec(`UPDATE invites SET revoked = 1 WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	s.AddAudit("system", "invite_revoked", "ok", fmt.Sprintf("id=%d", id))
	return nil
}

// DeleteInvite permanently removes an already-inactive (revoked, expired, or fully used) invite.
func (s *Store) DeleteInvite(id int64) error {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.Exec(
		`DELETE FROM invites WHERE id = ? AND (revoked = 1 OR used_count >= max_uses OR expires_at <= ?)`,
		id, nowStr,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("invite not found or still active (revoke it first)")
	}
	s.AddAudit("system", "invite_deleted", "ok", fmt.Sprintf("id=%d", id))
	return nil
}

// PurgeInactiveInvites permanently removes all revoked, expired, or fully used invites.
func (s *Store) PurgeInactiveInvites() (int64, error) {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.Exec(
		`DELETE FROM invites WHERE revoked = 1 OR used_count >= max_uses OR expires_at <= ?`,
		nowStr,
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.AddAudit("system", "invites_purged", "ok", fmt.Sprintf("deleted=%d", n))
	}
	return n, nil
}

// ActiveInviteWindow returns whether nx-edge should keep its invite-gated TLS enroll port open,
// plus the furthest expiration timestamp across all currently usable invites.
func (s *Store) ActiveInviteWindow() (active bool, latestExpiry time.Time, count int, err error) {
	_, _ = s.ExpirePendingDevices()
	nowStr := time.Now().UTC().Format(time.RFC3339)
	rows, err := s.db.Query(`SELECT expires_at FROM invites WHERE revoked = 0 AND used_count < max_uses AND expires_at > ?`, nowStr)
	if err != nil {
		return false, time.Time{}, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var expStr string
		if err := rows.Scan(&expStr); err != nil {
			return false, time.Time{}, 0, err
		}
		count++
		if t, perr := time.Parse(time.RFC3339, expStr); perr == nil && t.After(latestExpiry) {
			latestExpiry = t
		}
	}
	return count > 0, latestExpiry, count, rows.Err()
}

// ConsumeInvite atomically validates and increments an invite code.
func (s *Store) ConsumeInvite(code string) error {
	code = strings.TrimSpace(code)
	if code == "" {
		return errors.New("invite_code is required")
	}
	hash := pqc.SHA3Hex([]byte(code))
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.Exec(
		`UPDATE invites SET used_count = used_count + 1 WHERE code_hash = ? AND revoked = 0 AND used_count < max_uses AND expires_at > ?`,
		hash, now,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		s.AddAudit("system", "invite_rejected", "denied", "invalid, expired, or exhausted invite code")
		return errors.New("invalid, expired, or already-used invite code")
	}
	return nil
}

func (s *Store) PinHardware(uid, oui, serial string) error {
	oui, serial = strings.TrimSpace(oui), strings.TrimSpace(serial)
	if serial == "" {
		return nil
	}
	d, err := s.GetByUID(uid)
	if err != nil {
		return err
	}
	if d.SerialNumber != "" {
		if d.SerialNumber != serial || (d.OUI != "" && oui != "" && d.OUI != oui) {
			s.AddAudit(uid, "hardware_mismatch", "denied", fmt.Sprintf("expected=%s/%s got=%s/%s", d.OUI, d.SerialNumber, oui, serial))
			return fmt.Errorf("hardware identity mismatch")
		}
		return nil
	}
	_, err = s.db.Exec(`UPDATE devices SET oui = ?, serial_number = ? WHERE device_uid = ?`, oui, serial, uid)
	if err == nil {
		s.AddAudit(uid, "hardware_pinned", "ok", fmt.Sprintf("%s/%s", oui, serial))
	}
	return err
}

func (s *Store) RecordAuthFailure(uid string) (opened bool) {
	d, err := s.GetByUID(uid)
	if err != nil {
		return false
	}
	fails := d.CircuitFails + 1
	openUntil := ""
	if fails >= 2 {
		openUntil = time.Now().UTC().Add(10 * time.Minute).Format(time.RFC3339)
		opened = true
	}
	_, _ = s.db.Exec(`UPDATE devices SET circuit_fails = ?, circuit_open_until = ? WHERE device_uid = ?`, fails, openUntil, uid)
	if opened {
		s.AddAudit(uid, "circuit_breaker_open", "warn", "paused 10m after repeated auth failure to protect router superadmin")
	}
	return opened
}

func (s *Store) ResetCircuit(uid string) {
	_, _ = s.db.Exec(`UPDATE devices SET circuit_fails = 0, circuit_open_until = '' WHERE device_uid = ?`, uid)
}

func (s *Store) IsCircuitOpen(d *Device) bool {
	if d.CircuitOpenUntil == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, d.CircuitOpenUntil)
	return err == nil && time.Now().UTC().Before(t)
}

func (s *Store) MarkInform(uid string) {
	_, _ = s.db.Exec(`UPDATE devices SET last_inform_at = ? WHERE device_uid = ?`, time.Now().UTC().Format(time.RFC3339), uid)
}

func (s *Store) MarkSAUp(uid string) {
	_, _ = s.db.Exec(`UPDATE devices SET last_sa_at = ? WHERE device_uid = ?`, time.Now().UTC().Format(time.RFC3339), uid)
}

func (s *Store) RecordTrigger(uid, source, status, detail string) {
	if len(detail) > 300 {
		detail = detail[:300]
	}
	_, _ = s.db.Exec(
		`UPDATE devices SET last_trigger_at = ?, last_trigger_status = ?, last_trigger_detail = ? WHERE device_uid = ?`,
		time.Now().UTC().Format(time.RFC3339), status, detail, uid,
	)
	s.AddAudit(uid, "trigger_"+source, status, detail)
}

// AddAudit appends a SHA3-256 hash-chained tamper-evident audit record using BEGIN IMMEDIATE
// so multiple nx-core OS replicas sharing the same WAL SQLite DB never fork the hash chain.
func (s *Store) AddAudit(uid, event, status, detail string) {
	if len(detail) > 300 {
		detail = detail[:300]
	}
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	for attempt := 0; attempt < 5; attempt++ {
		if _, err := s.db.Exec(`BEGIN IMMEDIATE`); err != nil {
			time.Sleep(time.Duration(10*(attempt+1)) * time.Millisecond)
			continue
		}
		prev := "GENESIS"
		_ = s.db.QueryRow(`SELECT entry_hash FROM audit_log ORDER BY id DESC LIMIT 1`).Scan(&prev)
		ts := time.Now().UTC().Format(time.RFC3339Nano)
		hash := pqc.HashAudit(prev, uid, event, status, detail, ts)
		_, err := s.db.Exec(
			`INSERT INTO audit_log (device_uid, event, status, detail, prev_hash, entry_hash, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			uid, event, status, detail, prev, hash, ts,
		)
		if err != nil {
			_, _ = s.db.Exec(`ROLLBACK`)
			time.Sleep(time.Duration(10*(attempt+1)) * time.Millisecond)
			continue
		}
		if _, err := s.db.Exec(`COMMIT`); err == nil {
			return
		}
		_, _ = s.db.Exec(`ROLLBACK`)
	}
}

func (s *Store) RecentAudit(limit int) ([]AuditEntry, error) {
	return s.FilteredAudit("", limit)
}

func (s *Store) FilteredAudit(uid string, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var rows *sql.Rows
	var err error
	if uid = strings.TrimSpace(uid); uid != "" {
		rows, err = s.db.Query(`SELECT id, device_uid, event, status, detail, prev_hash, entry_hash, created_at FROM audit_log WHERE device_uid = ? ORDER BY id DESC LIMIT ?`, uid, limit)
	} else {
		rows, err = s.db.Query(`SELECT id, device_uid, event, status, detail, prev_hash, entry_hash, created_at FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.DeviceUID, &e.Event, &e.Status, &e.Detail, &e.PrevHash, &e.EntryHash, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// VerifyAuditChain verifies every SHA3-256 link in the audit log.
func (s *Store) VerifyAuditChain() (int, error) {
	rows, err := s.db.Query(`SELECT id, device_uid, event, status, detail, prev_hash, entry_hash, created_at FROM audit_log ORDER BY id ASC`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	expectedPrev := "GENESIS"
	count := 0
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.DeviceUID, &e.Event, &e.Status, &e.Detail, &e.PrevHash, &e.EntryHash, &e.CreatedAt); err != nil {
			return count, err
		}
		if e.PrevHash != expectedPrev {
			return count, fmt.Errorf("audit chain broken at id=%d: prev_hash mismatch", e.ID)
		}
		want := pqc.HashAudit(e.PrevHash, e.DeviceUID, e.Event, e.Status, e.Detail, e.CreatedAt)
		if e.EntryHash != want {
			return count, fmt.Errorf("audit entry tampered at id=%d", e.ID)
		}
		expectedPrev = e.EntryHash
		count++
	}
	return count, rows.Err()
}
