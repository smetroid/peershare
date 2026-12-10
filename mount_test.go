package main

import (
	"bytes"
	"crypto/rand"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/libp2p/go-libp2p/core/peer"
)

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

func TestMountHandler(t *testing.T) {
	sharer, friend := newTestHost(t, nil), newTestHost(t, nil)
	dir := shareDir(t)
	srv, err := serveShare(sharer, dir, map[peer.ID]bool{friend.ID(): true}, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	url := mountURL(t, friend, peer.AddrInfo{ID: sharer.ID(), Addrs: sharer.Addrs()})

	t.Run("rebinding host is refused", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, url+"/hello.txt", nil)
		req.Host = "evil.example.com"
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("GET with foreign Host = %d, want 403", resp.StatusCode)
		}
	})

	t.Run("localhost name is accepted", func(t *testing.T) {
		u, _ := neturl.Parse(url)
		req, _ := http.NewRequest(http.MethodGet, url+"/hello.txt", nil)
		req.Host = "localhost:" + u.Port()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("GET with Host localhost = %d, want 200", resp.StatusCode)
		}
	})

	t.Run("copy and move keep the Destination host valid", func(t *testing.T) {
		hdr := func(p string) map[string]string { return map[string]string{"Destination": url + p} }
		if code, body := request(t, "COPY", url+"/hello.txt", "", hdr("/copy.txt")); code != http.StatusCreated {
			t.Errorf("COPY = %d %s, want 201", code, body)
		}
		if code, body := request(t, "MOVE", url+"/copy.txt", "", hdr("/moved.txt")); code != http.StatusCreated {
			t.Errorf("MOVE = %d %s, want 201", code, body)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "moved.txt")); string(b) != "hi" {
			t.Errorf("moved.txt = %q, want hi", b)
		}
	})

	t.Run("large upload and download round trip", func(t *testing.T) {
		payload := make([]byte, 8<<20)
		rand.Read(payload)
		if code, _ := request(t, http.MethodPut, url+"/big.bin", string(payload), nil); code != http.StatusCreated {
			t.Fatalf("PUT big = %d, want 201", code)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "big.bin")); !bytes.Equal(b, payload) {
			t.Error("uploaded file differs from what was sent")
		}
		if code, body := request(t, http.MethodGet, url+"/big.bin", "", nil); code != 200 || body != string(payload) {
			t.Errorf("GET big = %d, body matches: %v", code, body == string(payload))
		}
	})

	t.Run("many sequential requests reuse streams", func(t *testing.T) {
		for i := 0; i < 50; i++ {
			if code, body := request(t, http.MethodGet, url+"/hello.txt", "", nil); code != 200 || body != "hi" {
				t.Fatalf("request %d = %d %q", i, code, body)
			}
		}
	})
}
