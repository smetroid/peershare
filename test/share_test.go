// Package test holds end-to-end tests that run peershare over real libp2p
// connections.
package test

import (
	"bytes"
	"context"
	"crypto/rand"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"

	"github.com/smetroid/peershare/internal/identity"
	"github.com/smetroid/peershare/internal/p2p"
	relaypkg "github.com/smetroid/peershare/internal/relay"
	"github.com/smetroid/peershare/internal/share"
	"github.com/smetroid/peershare/internal/testutil"
)

func TestShare(t *testing.T) {
	sharer, friend, stranger := testutil.NewHost(t, nil), testutil.NewHost(t, nil), testutil.NewHost(t, nil)
	srv, err := share.Serve(sharer, testutil.ShareDir(t), map[peer.ID]bool{friend.ID(): true}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	target := peer.AddrInfo{ID: sharer.ID(), Addrs: sharer.Addrs()}

	url := testutil.MountURL(t, friend, target)
	if code, body := testutil.Do(t, http.MethodGet, url+"/hello.txt"); code != 200 || body != "hi" {
		t.Errorf("allowed GET = %d %q, want 200 \"hi\"", code, body)
	}
	if code, _ := testutil.Do(t, "PROPFIND", url+"/"); code != http.StatusMultiStatus {
		t.Errorf("allowed PROPFIND = %d, want 207", code)
	}
	if code, _ := testutil.Do(t, http.MethodPut, url+"/new.txt"); code != http.StatusForbidden {
		t.Errorf("PUT on read-only share = %d, want 403", code)
	}
	if code, body := testutil.Do(t, http.MethodGet, url+"/escape/secret.txt"); code == 200 || strings.Contains(body, "secret") {
		t.Errorf("GET through symlink escape = %d %q, want refusal", code, body)
	}

	if code, _ := testutil.Do(t, http.MethodGet, testutil.MountURL(t, stranger, target)+"/hello.txt"); code == 200 {
		t.Error("peer not on the allowlist could read the share")
	}
}

func TestShareWritable(t *testing.T) {
	sharer, friend := testutil.NewHost(t, nil), testutil.NewHost(t, nil)
	dir := testutil.ShareDir(t)
	srv, err := share.Serve(sharer, dir, map[peer.ID]bool{friend.ID(): true}, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })

	url := testutil.MountURL(t, friend, peer.AddrInfo{ID: sharer.ID(), Addrs: sharer.Addrs()})
	if code, _ := testutil.Do(t, http.MethodPut, url+"/new.txt"); code != http.StatusCreated {
		t.Errorf("PUT = %d, want 201", code)
	}
	if code, _ := testutil.Do(t, http.MethodPut, url+"/escape/planted.txt"); code < 400 {
		t.Errorf("PUT through symlink escape = %d, want refusal", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); err != nil {
		t.Error(err)
	}
}

func TestShareViaRelay(t *testing.T) {
	sharerKey, _, _ := crypto.GenerateEd25519Key(nil)
	sharerID, _ := peer.IDFromPrivateKey(sharerKey)

	r, err := libp2p.New(
		libp2p.ListenAddrStrings(testutil.Loopback...),
		libp2p.ForceReachabilityPublic(),
		libp2p.EnableRelayService(relay.WithInfiniteLimits(), relay.WithACL(relaypkg.ReserveACL{sharerID: true})),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	relays := []peer.AddrInfo{{ID: r.ID(), Addrs: r.Addrs()}}

	sharer, err := p2p.NewHost(sharerKey, testutil.Loopback, relays)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sharer.Close() })
	friend := testutil.NewHost(t, nil)
	srv, err := share.Serve(sharer, testutil.ShareDir(t), map[peer.ID]bool{friend.ID(): true}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := p2p.ConnectRelays(ctx, sharer, relays); err != nil {
		t.Fatal(err)
	}

	// Only relay addresses, as a peer behind NAT would publish. The
	// reservation follows the relay connection asynchronously, so retry.
	target := peer.AddrInfo{ID: sharer.ID(), Addrs: p2p.CircuitAddrs(relays)}
	for friend.Connect(ctx, target) != nil {
		if ctx.Err() != nil {
			t.Fatal("could not reach sharer through relay")
		}
		time.Sleep(200 * time.Millisecond)
	}
	url := testutil.MountURL(t, friend, target)
	if code, body := testutil.Do(t, http.MethodGet, url+"/hello.txt"); code != 200 || body != "hi" {
		t.Errorf("GET via relay = %d %q, want 200 \"hi\"", code, body)
	}
}

// TestShareOverWebSocket covers a share behind an HTTPS reverse proxy such
// as Cloudflare Tunnel: it listens on /ws and is reached over that address
// alone.
func TestShareOverWebSocket(t *testing.T) {
	sk, err := identity.Load(filepath.Join(t.TempDir(), "identity.key"))
	if err != nil {
		t.Fatal(err)
	}
	sharer, err := p2p.NewHost(sk, []string{"/ip4/127.0.0.1/tcp/0/ws"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sharer.Close() })
	friend := testutil.NewHost(t, nil)
	srv, err := share.Serve(sharer, testutil.ShareDir(t), map[peer.ID]bool{friend.ID(): true}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })

	announce, err := p2p.ParseAnnounce([]string{sharer.Addrs()[0].String()})
	if err != nil {
		t.Fatal(err)
	}
	url := testutil.MountURL(t, friend, peer.AddrInfo{ID: sharer.ID(), Addrs: announce})
	if code, body := testutil.Do(t, http.MethodGet, url+"/hello.txt"); code != 200 || body != "hi" {
		t.Errorf("GET over /ws = %d %q, want 200 \"hi\"", code, body)
	}
}

func TestMountHandler(t *testing.T) {
	sharer, friend := testutil.NewHost(t, nil), testutil.NewHost(t, nil)
	dir := testutil.ShareDir(t)
	srv, err := share.Serve(sharer, dir, map[peer.ID]bool{friend.ID(): true}, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	url := testutil.MountURL(t, friend, peer.AddrInfo{ID: sharer.ID(), Addrs: sharer.Addrs()})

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
		if code, body := testutil.Request(t, "COPY", url+"/hello.txt", "", hdr("/copy.txt")); code != http.StatusCreated {
			t.Errorf("COPY = %d %s, want 201", code, body)
		}
		if code, body := testutil.Request(t, "MOVE", url+"/copy.txt", "", hdr("/moved.txt")); code != http.StatusCreated {
			t.Errorf("MOVE = %d %s, want 201", code, body)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "moved.txt")); string(b) != "hi" {
			t.Errorf("moved.txt = %q, want hi", b)
		}
	})

	t.Run("large upload and download round trip", func(t *testing.T) {
		payload := make([]byte, 8<<20)
		rand.Read(payload)
		if code, _ := testutil.Request(t, http.MethodPut, url+"/big.bin", string(payload), nil); code != http.StatusCreated {
			t.Fatalf("PUT big = %d, want 201", code)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "big.bin")); !bytes.Equal(b, payload) {
			t.Error("uploaded file differs from what was sent")
		}
		if code, body := testutil.Request(t, http.MethodGet, url+"/big.bin", "", nil); code != 200 || body != string(payload) {
			t.Errorf("GET big = %d, body matches: %v", code, body == string(payload))
		}
	})

	t.Run("many sequential requests reuse streams", func(t *testing.T) {
		for i := range 50 {
			if code, body := testutil.Request(t, http.MethodGet, url+"/hello.txt", "", nil); code != 200 || body != "hi" {
				t.Fatalf("request %d = %d %q", i, code, body)
			}
		}
	})
}
