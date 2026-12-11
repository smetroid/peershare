package mount

import "testing"

func TestLocalHost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost":             true,
		"LocalHost:8484":        true,
		"127.0.0.1":             true,
		"127.0.0.1:8484":        true,
		"[::1]:8484":            true,
		"[::1]":                 true,
		"192.168.1.20:8484":     true, // LAN bind: an IP literal can't be a rebound name
		"[fe80::1%en0]:8484":    true,
		"evil.example.com":      false,
		"evil.example.com:8484": false,
		"localhost.evil.com":    false,
		"127.0.0.1.evil.com:80": false,
		"mymac.local:8484":      false,
		"":                      false,
		"[":                     false,
	} {
		if got := localHost(host); got != want {
			t.Errorf("localHost(%q) = %v, want %v", host, got, want)
		}
	}
}
