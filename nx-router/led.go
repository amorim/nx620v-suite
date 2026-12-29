package main

import (
	"os"
)

const phoneLEDProcPath = "/proc/tp_led"

// setPhoneLED controls the front-panel Phone LED (PHN, GPIO 5) via /proc/tp_led
// directly without spawning a shell, safely becoming a no-op outside the NX620v.
func setPhoneLED(on bool) {
	if _, err := os.Stat(phoneLEDProcPath); err != nil {
		return
	}
	f, err := os.OpenFile(phoneLEDProcPath, os.O_WRONLY, 0)
	if err != nil {
		return
	}
	defer f.Close()
	if on {
		_, _ = f.WriteString("PHN 1 1\n")
	} else {
		_, _ = f.WriteString("PHN 1 0\n")
	}
}
