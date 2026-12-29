package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

const maxOutput = 4 << 20

// localShell executa os comandos direto no roteador, um por vez, sem SSH.
type localShell struct {
	mu  sync.Mutex
	bin string
}

// capped nao embute o Buffer: o ReadFrom dele ignoraria o limite.
type capped struct{ buf bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxOutput - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (l *localShell) Run(script string, timeout time.Duration) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// O script vai pela entrada, nao por argumento: com -c o texto dele apareceria no ps do roteador
	// e seria confundido com os processos procurados. As chaves isolam a entrada dos comandos.
	cmd := exec.CommandContext(ctx, l.bin)
	cmd.Stdin = strings.NewReader("{\n" + script + "\n} </dev/null\n")
	cmd.Env = []string{"PATH=/sbin:/usr/sbin:/bin:/usr/bin", "HOME=/tmp"}
	ownGroup(cmd)                   // no tempo limite, encerra tambem os filhos do shell
	cmd.WaitDelay = 2 * time.Second // nao espera quem ficou com a saida aberta
	var out capped
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", fmt.Errorf("Tempo limite (%s) executando comando no roteador", timeout)
	}
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) && !errors.Is(err, exec.ErrWaitDelay) {
		return "", fmt.Errorf("Falha ao executar comando no roteador: %w", err)
	}
	return out.buf.String(), nil
}

type badRequest string

func (b badRequest) Error() string { return string(b) }

// Estes subcomandos travam a fila AT do RG500L-EU.
var reBlockedAT = regexp.MustCompile(`(?i)(?:at)?\+egmc\s*=\s*0\s*,\s*["']?(mpr_ctrl|ue_cap_query|drdi_combine_idx|endcmaxpwr)["']?`)

func validateAT(cmd string) (string, error) {
	c := strings.TrimSpace(cmd)
	switch {
	case c == "":
		return "", badRequest("Comando AT vazio.")
	case strings.ContainsAny(c, "\r\n\x00"):
		return "", badRequest("Comando AT não pode conter quebras de linha ou byte nulo.")
	case reBlockedAT.MatchString(c):
		return "", badRequest("Comando AT+EGMC bloqueado por segurança: este subcomando trava a fila AT do modem RG500L-EU.")
	}
	return c, nil
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'" }

// AT usa sempre mobile_cli send_at_cmd: mipc_wan_cli --at_cmd derruba o 5G.
func (m *Modem) AT(cmd string, timeout time.Duration, raw bool) (string, error) {
	c, err := validateAT(cmd)
	if err != nil {
		return "", err
	}
	line := "/usr/sbin/mobile_cli send_at_cmd " + shQuote(c)
	if raw {
		return m.sh.Run(line+" 2>&1", timeout)
	}
	out, err := m.sh.Run(line+"\n"+mpClntCleanup, timeout)
	return cleanAT(out), err
}
