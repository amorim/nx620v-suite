//go:build !linux

package vowifi

import (
	"os"
	"os/exec"
)

func ownGroup(*exec.Cmd)      {}
func terminate(p *os.Process) { _ = p.Kill() }
func ours(int, string) bool   { return false }
func memory([]int) int        { return 0 }
