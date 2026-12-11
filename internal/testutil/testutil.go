// Package testutil holds helpers shared by peershare's tests.
package testutil

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/smetroid/peershare/internal/identity"
	"github.com/smetroid/peershare/internal/mount"
	"github.com/smetroid/peershare/internal/p2p"
)

// Loopback listens on a random loopback TCP port.
var Loopback = []string{"/ip4/127.0.0.1/tcp/0"}

// NewHost returns a host with a fresh identity, listening on loopback and
// closed when the test ends.
func NewHost(t testing.TB, relays []peer.AddrInfo) host.Host {
	t.Helper()
	sk, err := identity.Load(filepath.Join(t.TempDir(), "identity.key"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := p2p.NewHost(sk, Loopback, relays)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

// ShareDir creates a directory holding hello.txt ("hi") and a symlink
// "escape" pointing to a directory outside it that holds secret.txt. On
// Windows, where creating symlinks needs a privilege, the link is left out.
func ShareDir(t testing.TB) string {
	t.Helper()
	dir, outside := t.TempDir(), t.TempDir()
	WriteFile(t, filepath.Join(dir, "hello.txt"), "hi")
	WriteFile(t, filepath.Join(outside, "secret.txt"), "secret")
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		if runtime.GOOS == "windows" {
			t.Logf("no escape symlink: %v", err)
			return dir
		}
		t.Fatal(err)
	}
	return dir
}

// WriteFile writes content to path or fails the test.
func WriteFile(t testing.TB, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// MountURL connects client to target and returns the base URL of a local
// mount handler for it.
func MountURL(t testing.TB, client host.Host, target peer.AddrInfo) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Connect(ctx, target); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(mount.NewHandler(client, target.ID))
	t.Cleanup(srv.Close)
	return srv.URL
}

// Do sends a request (with body "x" for PUT) and returns the status code and
// body. A transport error is returned as status 0 with the error text.
func Do(t testing.TB, method, url string) (int, string) {
	t.Helper()
	var body io.Reader
	if method == http.MethodPut {
		body = strings.NewReader("x")
	}
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// Request sends a request with an optional body and headers and returns the
// status code and body.
func Request(t testing.TB, method, url, body string, headers map[string]string) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}
