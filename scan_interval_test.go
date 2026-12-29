package main

import (
	"testing"
	"time"
)

func TestResolveScanInterval(t *testing.T) {
	t.Setenv("SCAN_INTERVAL", "45m")
	got, err := resolveScanInterval("")
	if err != nil || got != 45*time.Minute {
		t.Fatalf("env interval = %v, %v", got, err)
	}
	got, err = resolveScanInterval("2h")
	if err != nil || got != 2*time.Hour {
		t.Fatalf("CLI interval = %v, %v", got, err)
	}
	for _, raw := range []string{"-1m", "bogus"} {
		if _, err := resolveScanInterval(raw); err == nil {
			t.Errorf("accepted invalid interval %q", raw)
		}
	}
	if got, err := resolveScanInterval("0"); err != nil || got != 0 {
		t.Fatalf("zero interval = %v, %v", got, err)
	}
}
