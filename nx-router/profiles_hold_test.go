package main

import "testing"

func TestPresetCyclesRadio(t *testing.T) {
	for _, c := range []struct {
		cfg  M
		want bool
	}{
		{M{"type": "profile", "radio": map[string]any{"rat": "4g"}}, true},
		{M{"type": "profile", "wifi": map[string]any{"txp_5g": 50.0}}, false},
		{M{"type": "bands"}, true},
		{M{"type": "unlock"}, true},
	} {
		if got := presetCyclesRadio(c.cfg); got != c.want {
			t.Errorf("%v: %v", c.cfg, got)
		}
	}
}
