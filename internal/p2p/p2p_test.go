package p2p_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"

	"github.com/smetroid/peershare/internal/p2p"
	"github.com/smetroid/peershare/internal/testutil"
)

func TestParsePeerIDs(t *testing.T) {
	a, b := testutil.NewHost(t, nil).ID(), testutil.NewHost(t, nil).ID()
	got, err := p2p.ParsePeerIDs([]string{a.String(), b.String(), a.String()})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[a] || !got[b] {
		t.Errorf("ParsePeerIDs = %v, want exactly %s and %s", got, a, b)
	}

	if got, err := p2p.ParsePeerIDs(nil); err != nil || len(got) != 0 {
		t.Errorf("ParsePeerIDs(nil) = %v, %v, want empty", got, err)
	}
	for _, bad := range []string{"", "not-a-peer-id", "/ip4/127.0.0.1/tcp/1"} {
		if _, err := p2p.ParsePeerIDs([]string{a.String(), bad}); err == nil {
			t.Errorf("ParsePeerIDs(%q) succeeded, want error", bad)
		}
	}
}

func TestParseRelays(t *testing.T) {
	id := testutil.NewHost(t, nil).ID()
	good := "/ip4/203.0.113.7/tcp/4001/p2p/" + id.String()
	got, err := p2p.ParseRelays([]string{good})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != id || len(got[0].Addrs) != 1 {
		t.Errorf("ParseRelays = %v", got)
	}

	if got, err := p2p.ParseRelays(nil); err != nil || got != nil {
		t.Errorf("ParseRelays(nil) = %v, %v, want nil, nil", got, err)
	}
	// A relay address without /p2p/<id> is unusable.
	for _, bad := range []string{"/ip4/203.0.113.7/tcp/4001", "relay.example.com:4001", ""} {
		if _, err := p2p.ParseRelays([]string{bad}); err == nil {
			t.Errorf("ParseRelays(%q) succeeded, want error", bad)
		}
	}
}

func TestParseAnnounceMultipleAndEmpty(t *testing.T) {
	got, err := p2p.ParseAnnounce([]string{"/dns4/a.example.com/tcp/443/wss", "/dns4/b.example.com/tcp/443/wss"})
	if err != nil || len(got) != 2 {
		t.Errorf("ParseAnnounce = %v, %v, want 2 addrs", got, err)
	}
	if got, err := p2p.ParseAnnounce(nil); err != nil || len(got) != 0 {
		t.Errorf("ParseAnnounce(nil) = %v, %v, want empty", got, err)
	}
}

func TestCircuitAddrs(t *testing.T) {
	if got := p2p.CircuitAddrs(nil); len(got) != 0 {
		t.Errorf("CircuitAddrs(nil) = %v, want empty", got)
	}

	r1, r2 := testutil.NewHost(t, nil).ID(), testutil.NewHost(t, nil).ID()
	relays := []peer.AddrInfo{
		{ID: r1, Addrs: []ma.Multiaddr{ma.StringCast("/ip4/203.0.113.1/tcp/4001"), ma.StringCast("/ip4/203.0.113.1/udp/4001/quic-v1")}},
		{ID: r2, Addrs: []ma.Multiaddr{ma.StringCast("/dns4/relay.example.com/tcp/4001")}},
	}
	want := []string{
		"/ip4/203.0.113.1/tcp/4001/p2p/" + r1.String() + "/p2p-circuit",
		"/ip4/203.0.113.1/udp/4001/quic-v1/p2p/" + r1.String() + "/p2p-circuit",
		"/dns4/relay.example.com/tcp/4001/p2p/" + r2.String() + "/p2p-circuit",
	}
	got := p2p.CircuitAddrs(relays)
	if len(got) != len(want) {
		t.Fatalf("CircuitAddrs returned %d addrs, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Errorf("CircuitAddrs[%d] = %s, want %s", i, got[i], want[i])
		}
	}
	// The inputs must not be modified by Encapsulate.
	if s := relays[0].Addrs[0].String(); s != "/ip4/203.0.113.1/tcp/4001" {
		t.Errorf("CircuitAddrs modified its input: %s", s)
	}
}

func TestTicketAddrsAndErrors(t *testing.T) {
	id := testutil.NewHost(t, nil).ID()
	want := peer.AddrInfo{ID: id, Addrs: []ma.Multiaddr{
		ma.StringCast("/ip4/203.0.113.1/tcp/4001"),
		ma.StringCast("/dns4/share.example.com/tcp/443/wss"),
	}}
	s, err := p2p.EncodeTicket(want)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(s, "+/= \n") {
		t.Errorf("ticket %q is not copy-paste safe", s)
	}
	got, err := p2p.DecodeTicket(s)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != want.ID || len(got.Addrs) != 2 {
		t.Fatalf("decoded = %v, want %v", got, want)
	}
	for i := range want.Addrs {
		if !got.Addrs[i].Equal(want.Addrs[i]) {
			t.Errorf("addr %d = %s, want %s", i, got.Addrs[i], want.Addrs[i])
		}
	}

	for name, bad := range map[string]string{
		"empty":        "",
		"not base64":   "!!!not base64!!!",
		"padded":       s + "=",
		"not json":     "aGVsbG8", // "hello"
		"json no peer": "e30",     // "{}"
		"truncated":    s[:len(s)/2],
	} {
		if _, err := p2p.DecodeTicket(bad); err == nil {
			t.Errorf("DecodeTicket(%s) succeeded, want error", name)
		}
	}
}

func TestConnectRelays(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h := testutil.NewHost(t, nil)

	if err := p2p.ConnectRelays(ctx, h, nil); err != nil {
		t.Errorf("no relays: %v", err)
	}

	live := testutil.NewHost(t, nil)
	liveAI := peer.AddrInfo{ID: live.ID(), Addrs: live.Addrs()}
	// Port 1 on loopback refuses connections immediately.
	deadID := testutil.NewHost(t, nil).ID()
	deadAI := peer.AddrInfo{ID: deadID, Addrs: []ma.Multiaddr{ma.StringCast("/ip4/127.0.0.1/tcp/1")}}

	if err := p2p.ConnectRelays(ctx, h, []peer.AddrInfo{liveAI}); err != nil {
		t.Errorf("reachable relay: %v", err)
	}
	if err := p2p.ConnectRelays(ctx, h, []peer.AddrInfo{deadAI, liveAI}); err != nil {
		t.Errorf("one of two relays reachable should succeed: %v", err)
	}
	err := p2p.ConnectRelays(ctx, testutil.NewHost(t, nil), []peer.AddrInfo{deadAI})
	if err == nil {
		t.Fatal("all relays unreachable should fail")
	}
	if !strings.Contains(err.Error(), deadID.String()) {
		t.Errorf("error %q does not name the failing relay", err)
	}
}

func TestNewHostUsesIdentity(t *testing.T) {
	h1 := testutil.NewHost(t, nil)
	if len(h1.Addrs()) == 0 {
		t.Error("host has no listen addresses")
	}
	if h1.ID() == testutil.NewHost(t, nil).ID() {
		t.Error("different identities gave the same peer ID")
	}
}

func TestParseAnnounceValidation(t *testing.T) {
	if _, err := p2p.ParseAnnounce([]string{"/dns4/share.example.com/tcp/443/wss"}); err != nil {
		t.Errorf("valid address: %v", err)
	}
	withID := "/dns4/share.example.com/tcp/443/wss/p2p/" + testutil.NewHost(t, nil).ID().String()
	for _, a := range []string{"share.example.com:443", withID} {
		if _, err := p2p.ParseAnnounce([]string{a}); err == nil {
			t.Errorf("ParseAnnounce(%q) succeeded, want error", a)
		}
	}
}

func TestTicketRoundTrip(t *testing.T) {
	h := testutil.NewHost(t, nil)
	want := peer.AddrInfo{ID: h.ID(), Addrs: h.Addrs()}
	s, err := p2p.EncodeTicket(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p2p.DecodeTicket(s)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != want.ID || len(got.Addrs) != len(want.Addrs) {
		t.Errorf("ticket round trip = %v, want %v", got, want)
	}
}
