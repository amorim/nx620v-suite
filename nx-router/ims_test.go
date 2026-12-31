package main

import (
	"strings"
	"testing"
	"time"
)

// staleIMS responde como o NX620v: a configuracao segue "Off" mesmo com o modem registrado.
type staleIMS struct {
	registered, stuck, refuse, nosignal bool
}

func (f *staleIMS) Run(s string, _ time.Duration) (string, error) {
	switch {
	case strings.Contains(s, "set_ims_switch") && f.refuse:
		return "Set ims switch to 1, result is -1.", nil
	case strings.Contains(s, "set_ims_switch"):
		on := strings.Contains(s, "switch 1")
		f.registered = on && !f.nosignal || !on && f.stuck
		return "Set ims switch to " + map[bool]string{true: "1", false: "0"}[on] + ", result is 0.\n!!!You may reboot modem to take ims switch effect!!!", nil
	case strings.Contains(s, "CIREG"):
		return "+CIREG: 2," + map[bool]string{true: "1", false: "0"}[f.registered] + ",5\nOK", nil
	case strings.Contains(s, "ims_get_config"):
		return "Current: Off", nil
	}
	return "", nil
}

func TestIMSStaleSwitch(t *testing.T) {
	f := &staleIMS{}
	m := NewModem(f)
	m.sleep = func(time.Duration) {}
	is := func(want bool) {
		t.Helper()
		if on, err := m.imsOn(); err != nil || on != want {
			t.Fatal(on, err)
		}
	}
	is(false)
	if err := m.setIMS(true); err != nil {
		t.Fatal(err)
	}
	is(true)
	if err := m.setIMS(false); err != nil {
		t.Fatal(err)
	}
	is(false)
	f.nosignal = true
	if err := m.setIMS(true); err != nil { // aceito, mas ainda sem registro
		t.Fatal(err)
	}
	f.stuck = true
	if m.setIMS(false) == nil {
		t.Error("deu por desligado um modem registrado")
	}
	f.refuse = true
	if m.setIMS(true) == nil {
		t.Error("aceitou uma recusa")
	}
}
