//go:build !linux

package main

import (
	"os"
	"os/exec"
)

// Fora do Linux o programa so serve para testes.
func ownGroup(*exec.Cmd) {}
func detach(*exec.Cmd)   {}

func lockFile(path string) (*os.File, bool) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	return f, err == nil
}

func interrupt(*exec.Cmd)     {}
func killGroup(cmd *exec.Cmd) { _ = cmd.Process.Kill() }

func terminate(p *os.Process) error { return p.Kill() }

var hangup = []os.Signal{}
