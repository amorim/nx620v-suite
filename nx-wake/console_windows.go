//go:build windows

package main

import (
	"bufio"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/term"
)

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleProcList = kernel32.NewProc("GetConsoleProcessList")
	procSetConsoleTitleW   = kernel32.NewProc("SetConsoleTitleW")
)

// isOwnedConsole returns true when this process is the sole process attached to
// its Windows console (i.e. double-clicked from Explorer, not run inside an
// existing cmd.exe / PowerShell terminal).
func isOwnedConsole() bool {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return false
	}
	var pids [4]uint32
	n, _, _ := procGetConsoleProcList.Call(
		uintptr(unsafe.Pointer(&pids[0])),
		uintptr(len(pids)),
	)
	return n == 1
}

func initConsoleTitle(title string) {
	if !term.IsTerminal(int(os.Stdout.Fd())) {
		return
	}
	if ptr, err := syscall.UTF16PtrFromString(title); err == nil {
		_, _, _ = procSetConsoleTitleW.Call(uintptr(unsafe.Pointer(ptr)))
	}
}

func pauseIfOwnedConsole() {
	if !isOwnedConsole() {
		return
	}
	fmt.Print("\nPressione Enter para fechar...")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}
