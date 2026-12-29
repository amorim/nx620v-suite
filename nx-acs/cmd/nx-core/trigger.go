package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// Fixed, immutable trigger hook:
// 1. Pauses cwmp in RAM (SIGSTOP, zero flash writes) immediately so no queued CWMP retry re-opens
//    the ephemeral IPSec SA after teardown (resumed automatically via SIGCONT if start fails).
// 2. Starts /data/nx-router/nx-router (idempotent)
// 3. Starts a detached RAM-only local watchdog (/tmp/nx-router-wd.sh) so runtime crashes recover offline
// nx-core NEVER accepts or executes arbitrary commands from any input.
const fixedTriggerScript = `export PATH=/sbin:/usr/sbin:/bin:/usr/bin
echo __NX_TRIG_BEGIN__
killall -STOP cwmp 2>/dev/null || true
/data/nx-router/nx-router start 2>&1
RC=$?
if [ "$RC" -eq 0 ]; then
  if [ ! -f /tmp/nx-router-wd.pid ] || ! kill -0 "$(cat /tmp/nx-router-wd.pid 2>/dev/null)" 2>/dev/null; then
    cat > /tmp/nx-router-wd.sh <<'NXWD'
#!/bin/sh
trap '' HUP
echo $$ > /tmp/nx-router-wd.pid
while true; do
  sleep 30
  /data/nx-router/nx-router status >/dev/null 2>&1 || /data/nx-router/nx-router start >/dev/null 2>&1
done
NXWD
    chmod 700 /tmp/nx-router-wd.sh
    trap '' HUP
    (/bin/sh /tmp/nx-router-wd.sh </dev/null >/dev/null 2>&1 &)
  fi
else
  killall -CONT cwmp 2>/dev/null || true
fi
echo __NX_TRIG_RC=${RC}__
exit
`

var reTriggerRC = regexp.MustCompile(`__NX_TRIG_RC=(\d+)__`)

type TriggerResult struct {
	OK         bool   `json:"ok"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
	Attempt    int    `json:"attempt"`
	Terminated bool   `json:"sa_terminated"`
}

type triggerJob struct {
	uid    string
	source string
}

type RouterDialer interface {
	DialRouter(ctx context.Context, uid string, port int) (net.Conn, error)
	TerminateSA(ctx context.Context, uid string) error
}

type TriggerManager struct {
	store    *Store
	edge     RouterDialer
	debounce time.Duration
	jobs     chan triggerJob
	ephemSA  bool // terminate IPSec SA immediately after confirmed boot start (Zero Standing Access)

	// Optional hook for unit/load tests to simulate router trigger without live SSH
	execOverride func(ctx context.Context, dev *Device, sshPass []byte) (string, string, error)

	mu       sync.Mutex
	closed   bool
	inFlight map[string]bool
	lastRun  map[string]time.Time
	wg       sync.WaitGroup
}

func NewTriggerManager(store *Store, edge RouterDialer, workers, queueCap int, ephemeralSA bool) *TriggerManager {
	if workers < 1 {
		workers = 32
	}
	if queueCap < 16 {
		queueCap = 256
	}
	tm := &TriggerManager{
		store:    store,
		edge:     edge,
		debounce: 15 * time.Second,
		jobs:     make(chan triggerJob, queueCap),
		ephemSA:  ephemeralSA,
		inFlight: map[string]bool{},
		lastRun:  map[string]time.Time{},
	}
	for i := 0; i < workers; i++ {
		tm.wg.Add(1)
		go tm.worker()
	}
	return tm
}

func (tm *TriggerManager) Close() {
	tm.mu.Lock()
	if tm.closed {
		tm.mu.Unlock()
		return
	}
	tm.closed = true
	tm.mu.Unlock()
	close(tm.jobs)
	tm.wg.Wait()
}

func (tm *TriggerManager) worker() {
	defer tm.wg.Done()
	for job := range tm.jobs {
		func(j triggerJob) {
			defer func() {
				tm.mu.Lock()
				delete(tm.inFlight, j.uid)
				tm.lastRun[j.uid] = time.Now()
				tm.mu.Unlock()
			}()
			if j.source == "ipsec_sa_up" && tm.execOverride == nil {
				time.Sleep(350 * time.Millisecond)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			res := tm.TriggerNow(ctx, j.uid, j.source)
			log.Printf("trigger uid=%s source=%s ok=%v status=%s terminated=%v attempt=%d detail=%s",
				j.uid, j.source, res.OK, res.Status, res.Terminated, res.Attempt, res.Detail)
		}(job)
	}
}

// Enqueue queues an async trigger respecting per-device debounce and bounded backpressure.
// Returns (queued, saturated).
func (tm *TriggerManager) Enqueue(uid, source string) (bool, bool) {
	tm.mu.Lock()
	if tm.inFlight[uid] {
		tm.mu.Unlock()
		return false, false
	}
	if last, ok := tm.lastRun[uid]; ok && time.Since(last) < tm.debounce {
		tm.mu.Unlock()
		return false, false
	}
	tm.inFlight[uid] = true
	tm.mu.Unlock()

	select {
	case tm.jobs <- triggerJob{uid: uid, source: source}:
		return true, false
	default:
		tm.mu.Lock()
		delete(tm.inFlight, uid)
		tm.mu.Unlock()
		return false, true
	}
}

func (tm *TriggerManager) TriggerNow(ctx context.Context, uid, source string) TriggerResult {
	dev, err := tm.store.GetByUID(uid)
	if err != nil {
		return TriggerResult{OK: false, Status: "not_found", Detail: "device not found"}
	}
	if dev.Revoked {
		tm.store.RecordTrigger(uid, source, "revoked", "device is revoked")
		return TriggerResult{OK: false, Status: "revoked", Detail: "device is revoked"}
	}
	if tm.store.IsCircuitOpen(dev) {
		tm.store.RecordTrigger(uid, source, "circuit_open", "paused after repeated auth failures")
		return TriggerResult{OK: false, Status: "circuit_open", Detail: "circuit breaker open"}
	}
	passBytes, err := tm.store.OpenSSHPass(dev)
	if err != nil {
		tm.store.RecordTrigger(uid, source, "vault_error", "credentials unavailable")
		return TriggerResult{OK: false, Status: "vault_error", Detail: "credentials unavailable"}
	}
	defer clear(passBytes)

	backoffs := []time.Duration{0, 3 * time.Second, 8 * time.Second}
	if tm.execOverride != nil {
		backoffs = []time.Duration{0}
	}
	var lastErr error
	wokeDropbear := false
	for i, wait := range backoffs {
		if wait > 0 {
			select {
			case <-ctx.Done():
				return TriggerResult{OK: false, Status: "cancelled", Detail: ctx.Err().Error(), Attempt: i + 1}
			case <-time.After(wait):
			}
		}
		var status, detail string
		if tm.execOverride != nil {
			status, detail, err = tm.execOverride(ctx, dev, passBytes)
		} else {
			status, detail, err = execFixedSSHViaEdge(ctx, tm.edge.DialRouter, dev, passBytes)
		}
		if err == nil {
			tm.store.ResetCircuit(uid)
			terminated := tm.terminateEphemeralSA(uid)
			tm.store.RecordTrigger(uid, source, status, detail)
			return TriggerResult{OK: true, Status: status, Detail: detail, Attempt: i + 1, Terminated: terminated}
		}

		// Cold boot: wake dropbear via GDPR over scoped edge tunnel
		if tm.execOverride == nil && !wokeDropbear && strings.Contains(strings.ToLower(err.Error()), "connection refused") {
			log.Printf("trigger uid=%s ssh refused (cold boot); waking dropbear via GDPR over PQC edge tunnel...", uid)
			if werr := wakeDropbearViaEdge(ctx, tm.edge.DialRouter, dev, passBytes); werr != nil {
				if errors.Is(werr, errGDPRAuthRejected) {
					tm.store.RecordAuthFailure(uid)
					tm.store.RecordTrigger(uid, source, "auth_failed", "router admin password rejected")
					return TriggerResult{OK: false, Status: "auth_failed", Detail: "router admin password rejected", Attempt: i + 1}
				}
				log.Printf("trigger uid=%s gdpr wake error: %v", uid, werr)
			} else {
				wokeDropbear = true
				log.Printf("trigger uid=%s dropbear woken; retrying SSH...", uid)
				var status2, detail2 string
				var err2 error
				for _, delay := range []time.Duration{350 * time.Millisecond, 350 * time.Millisecond, 500 * time.Millisecond, 750 * time.Millisecond} {
					time.Sleep(delay)
					status2, detail2, err2 = execFixedSSHViaEdge(ctx, tm.edge.DialRouter, dev, passBytes)
					if err2 == nil || !strings.Contains(strings.ToLower(err2.Error()), "connection refused") {
						break
					}
				}
				if err2 == nil {
					tm.store.ResetCircuit(uid)
					terminated := tm.terminateEphemeralSA(uid)
					tm.store.RecordTrigger(uid, source, status2, detail2)
					return TriggerResult{OK: true, Status: status2, Detail: detail2, Attempt: i + 1, Terminated: terminated}
				}
				err = err2
			}
		}

		if strings.Contains(strings.ToLower(err.Error()), "unable to authenticate") {
			tm.store.RecordAuthFailure(uid)
			tm.store.RecordTrigger(uid, source, "auth_failed", "ssh authentication rejected")
			return TriggerResult{OK: false, Status: "auth_failed", Detail: "ssh authentication rejected", Attempt: i + 1}
		}
		lastErr = err
		log.Printf("trigger retry uid=%s attempt=%d/%d err=%v", uid, i+1, len(backoffs), err)
	}
	detail := ""
	if lastErr != nil {
		detail = lastErr.Error()
	}
	tm.store.RecordTrigger(uid, source, "error", detail)
	return TriggerResult{OK: false, Status: "error", Detail: detail, Attempt: len(backoffs)}
}

// terminateEphemeralSA waits briefly for in-flight SSH TCP FIN/ACK packets to drain
// across CGNAT so racoon does not immediately re-negotiate the SA, then tears down the SA.
func (tm *TriggerManager) terminateEphemeralSA(uid string) bool {
	if !tm.ephemSA || tm.edge == nil {
		return false
	}
	if tm.execOverride == nil {
		time.Sleep(4500 * time.Millisecond)
	}
	termCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := tm.edge.TerminateSA(termCtx, uid); err != nil {
		log.Printf("trigger uid=%s ephemeral terminate warn: %v", uid, err)
		return false
	}
	return true
}

func execFixedSSHViaEdge(ctx context.Context, dialFn func(context.Context, string, int) (net.Conn, error), dev *Device, passBytes []byte) (string, string, error) {
	conn, err := dialFn(ctx, dev.UID, 22)
	if err != nil {
		return "", "", err
	}
	_ = conn.SetDeadline(time.Now().Add(45 * time.Second))

	passStr := string(passBytes)
	sshCfg := &ssh.ClientConfig{
		User: dev.SSHUser,
		Auth: []ssh.AuthMethod{
			ssh.Password(passStr),
			ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
				ans := make([]string, len(questions))
				for i := range questions {
					ans[i] = passStr
				}
				return ans, nil
			}),
		},
		// Mutually authenticated + encrypted by PQC mTLS 1.3 (edge<->core) and 256-bit PSK AES-256 IPSec (edge<->router).
		// Dropbear on NX620v generates a fresh ephemeral RSA host key in RAM on every boot.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         10 * time.Second,
	}

	target := net.JoinHostPort(dev.RouterLanIP, "22")
	c, chans, reqs, err := ssh.NewClientConn(conn, target, sshCfg)
	if err != nil {
		conn.Close()
		return "", "", fmt.Errorf("ssh auth %s: %w", target, err)
	}
	client := ssh.NewClient(c, chans, reqs)
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		return "", "", fmt.Errorf("ssh session: %w", err)
	}
	defer sess.Close()

	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	stdin, err := sess.StdinPipe()
	if err != nil {
		return "", "", fmt.Errorf("ssh stdin: %w", err)
	}
	if err := sess.Shell(); err != nil {
		return "", "", fmt.Errorf("ssh shell: %w", err)
	}

	if _, err := stdin.Write([]byte(fixedTriggerScript)); err != nil {
		return "", "", fmt.Errorf("ssh write: %w", err)
	}
	_ = stdin.Close()

	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()
	select {
	case <-done:
	case <-time.After(35 * time.Second):
		return "", "", errors.New("timeout waiting for nx-router start")
	}

	raw := strings.ReplaceAll(stdout.String(), "\r", "")
	if idx := strings.Index(raw, "__NX_TRIG_BEGIN__\n"); idx >= 0 {
		raw = raw[idx+len("__NX_TRIG_BEGIN__\n"):]
	}
	rc := -1
	if m := reTriggerRC.FindStringSubmatch(raw); len(m) == 2 {
		fmt.Sscanf(m[1], "%d", &rc)
		raw = strings.TrimSpace(reTriggerRC.ReplaceAllString(raw, ""))
	}
	raw = strings.TrimSpace(raw)
	if rc != 0 {
		if raw == "" {
			raw = strings.TrimSpace(stderr.String())
		}
		return "failed", raw, fmt.Errorf("nx-router start rc=%d: %s", rc, raw)
	}
	if strings.Contains(raw, "ja esta rodando") {
		return "already_running", raw, nil
	}
	return "started", raw, nil
}
