package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

// Fixed trigger script: starts /data/nx-router/nx-router (idempotent) and launches
// the detached RAM-only local watchdog (/tmp/nx-router-wd.sh) so crashes recover offline.
const wakeTriggerScript = `export PATH=/sbin:/usr/sbin:/bin:/usr/bin
echo __NX_WAKE_BEGIN__
if [ ! -x /data/nx-router/nx-router ]; then
  echo __NX_WAKE_MISSING__
  exit
fi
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
fi
echo __NX_WAKE_RC=${RC}__
exit
`

var reWakeRC = regexp.MustCompile(`__NX_WAKE_RC=(\d+)__`)

func probeHealth(host string, port int, timeout time.Duration) bool {
	tr := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, // local LAN self-signed cert
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	c := &http.Client{Timeout: timeout, Transport: tr}
	for _, scheme := range []string{"http", "https"} {
		resp, err := c.Get(fmt.Sprintf("%s://%s:%d/healthz", scheme, host, port))
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
		resp.Body.Close()
		if strings.HasPrefix(string(b), "nx-router ok") {
			return true
		}
	}
	return false
}

func runWakeSSH(ctx context.Context, host string, sshPort int, user, pass string) (string, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(sshPort))
	var d net.Dialer
	d.Timeout = 2500 * time.Millisecond
	conn, err := d.DialContext(ctx, "tcp4", addr)
	if err != nil {
		return "", err
	}
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))

	sshCfg := &ssh.ClientConfig{
		User: user,
		Auth: []ssh.AuthMethod{
			ssh.Password(pass),
			ssh.KeyboardInteractive(func(u, instr string, qs []string, echos []bool) ([]string, error) {
				ans := make([]string, len(qs))
				for i := range qs {
					ans[i] = pass
				}
				return ans, nil
			}),
		},
		// Compatible with Dropbear 2020.80 (ephemeral RSA host key generated in RAM each boot)
		HostKeyAlgorithms: []string{
			ssh.KeyAlgoED25519,
			ssh.KeyAlgoRSASHA512,
			ssh.KeyAlgoRSASHA256,
			ssh.KeyAlgoRSA,
		},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         8 * time.Second,
	}

	c, chans, reqs, err := ssh.NewClientConn(conn, addr, sshCfg)
	if err != nil {
		conn.Close()
		if isSSHAuthFailure(err) {
			return "", fmt.Errorf("%w: %v", errAuthRejected, err)
		}
		return "", fmt.Errorf("autenticacao SSH falhou: %w", err)
	}
	client := ssh.NewClient(c, chans, reqs)
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()

	var stdout, stderr bytes.Buffer
	sess.Stdout = &stdout
	sess.Stderr = &stderr
	stdin, err := sess.StdinPipe()
	if err != nil {
		return "", err
	}
	if err := sess.Shell(); err != nil {
		return "", err
	}
	if _, err := stdin.Write([]byte(wakeTriggerScript)); err != nil {
		return "", err
	}
	_ = stdin.Close()

	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()
	select {
	case <-done:
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(25 * time.Second):
		return "", errors.New("timeout aguardando /data/nx-router/nx-router start")
	}

	raw := strings.ReplaceAll(stdout.String(), "\r", "")
	if strings.Contains(raw, "__NX_WAKE_MISSING__") {
		return "", errNotFound
	}
	if idx := strings.Index(raw, "__NX_WAKE_BEGIN__\n"); idx >= 0 {
		raw = raw[idx+len("__NX_WAKE_BEGIN__\n"):]
	}
	rc := -1
	if m := reWakeRC.FindStringSubmatch(raw); len(m) == 2 {
		fmt.Sscanf(m[1], "%d", &rc)
		raw = strings.TrimSpace(reWakeRC.ReplaceAllString(raw, ""))
	}
	if rc != 0 {
		if raw == "" {
			raw = strings.TrimSpace(stderr.String())
		}
		return raw, fmt.Errorf("nx-router start retornou codigo %d: %s", rc, raw)
	}
	return raw, nil
}

func wakeRouter(ctx context.Context, cfg Config) (alreadyUp bool, detail string, err error) {
	if probeHealth(cfg.Host, cfg.Port, 1200*time.Millisecond) {
		return true, "ja estava rodando", nil
	}

	detail, err = runWakeSSH(ctx, cfg.Host, cfg.SSHPort, cfg.User, cfg.Pass)
	if err != nil && isSSHUnreachable(err) {
		fmt.Printf("SSH local fechado (boot frio) — habilitando Dropbear em %s...\n", cfg.Host)
		if werr := wakeDropbearLAN(ctx, cfg.Host, cfg.User, cfg.Pass, cfg.SSHPort); werr != nil {
			return false, "", werr
		}
		for _, delay := range []time.Duration{250 * time.Millisecond, 350 * time.Millisecond, 500 * time.Millisecond, 750 * time.Millisecond} {
			time.Sleep(delay)
			detail, err = runWakeSSH(ctx, cfg.Host, cfg.SSHPort, cfg.User, cfg.Pass)
			if err == nil || !isSSHUnreachable(err) {
				break
			}
		}
	}
	if err != nil {
		return false, detail, err
	}

	for i := 0; i < 30; i++ {
		if probeHealth(cfg.Host, cfg.Port, 1000*time.Millisecond) {
			return false, detail, nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false, detail, fmt.Errorf("nx-router iniciado mas nao respondeu em http://%s:%d/healthz", cfg.Host, cfg.Port)
}

func isSSHAuthFailure(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "unable to authenticate") || strings.Contains(s, "no supported methods remain")
}

func isSSHUnreachable(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	var se syscall.Errno
	if errors.As(err, &se) && (se == syscall.ECONNREFUSED || se == 10061) { // WSAECONNREFUSED independe do idioma do Windows
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "connection refused") ||
		strings.Contains(s, "actively refused") ||
		strings.Contains(s, "recusou ativamente") ||
		strings.Contains(s, "i/o timeout")
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}
