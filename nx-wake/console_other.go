//go:build !windows

package main

func isOwnedConsole() bool { return false }

func initConsoleTitle(_ string) {}

func pauseIfOwnedConsole() {}
