package vowifi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
)

// ownGroup evita que um sinal enviado ao grupo do painel derrube a linha sem dar baixa.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func terminate(p *os.Process) { _ = p.Signal(syscall.SIGTERM) }

// ours confirma que o PID ainda e de um programa do componente, e nao de outro que herdou o numero.
func ours(pid int, bin string) bool {
	exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	return err == nil && filepath.Dir(exe) == bin
}

var reRSS = regexp.MustCompile(`VmRSS:\s+(\d+)`)

// memory soma a memoria em uso pelos programas, em KB.
func memory(pids []int) int {
	sum := 0
	for _, pid := range pids {
		b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		n, _ := strconv.Atoi(first(reRSS, string(b)))
		sum += n
	}
	return sum
}
