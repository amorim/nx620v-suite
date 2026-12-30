//go:build linux

package main

import (
	"log"
	"os"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// unlockCPUAffinity garante que nx-router e todas as threads do runtime Go
// (incluindo workers do wireguard-go) possam usar todos os nucleos online do SoC.
// No NX620v o processo pai do firmware frequentemente restringe a afinidade a
// 0-2, deixando cpu3 ocioso e limitando GOMAXPROCS a 3.
func unlockCPUAffinity() {
	cpus := parseLinuxCPUList("/sys/devices/system/cpu/online")
	if len(cpus) <= 1 {
		return
	}
	var mask unix.CPUSet
	for _, cpu := range cpus {
		mask.Set(cpu)
	}
	_ = unix.SchedSetaffinity(0, &mask)
	if entries, err := os.ReadDir("/proc/self/task"); err == nil {
		for _, ent := range entries {
			if tid, err := strconv.Atoi(ent.Name()); err == nil && tid > 0 {
				_ = unix.SchedSetaffinity(tid, &mask)
			}
		}
	}
	prev := runtime.GOMAXPROCS(0)
	if len(cpus) > prev {
		runtime.GOMAXPROCS(len(cpus))
		log.Printf("cpu: afinidade liberada para %d nucleos (GOMAXPROCS %d -> %d)", len(cpus), prev, len(cpus))
	}
}

func parseLinuxCPUList(path string) []int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseCPUListText(string(raw))
}

func parseCPUListText(text string) []int {
	var cpus []int
	for _, part := range strings.Split(strings.TrimSpace(text), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if loStr, hiStr, ok := strings.Cut(part, "-"); ok {
			lo, err1 := strconv.Atoi(strings.TrimSpace(loStr))
			hi, err2 := strconv.Atoi(strings.TrimSpace(hiStr))
			if err1 == nil && err2 == nil && lo >= 0 && hi >= lo && hi < 1024 {
				for i := lo; i <= hi; i++ {
					cpus = append(cpus, i)
				}
			}
			continue
		}
		if id, err := strconv.Atoi(part); err == nil && id >= 0 && id < 1024 {
			cpus = append(cpus, id)
		}
	}
	return cpus
}
