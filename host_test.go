package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

func TestParsePeerIDs(t *testing.T) {
	a, b := newTestHost(t, nil).ID(), newTestHost(t, nil).ID()
	got, err := parsePeerIDs([]string{a.String(), b.String(), a.String()})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[a] || !got[b] {
		t.Errorf("parsePeerIDs = %v, want exactly %s and %s", got, a, b)
	}

	if got, err := parsePeerIDs(nil); err != nil || len(got) != 0 {
		t.Errorf("parsePeerIDs(nil) = %v, %v, want empty", got, err)
	}
	for _, bad := range []string{"", "not-a-peer-id", "/ip4/127.0.0.1/tcp/1"} {
		if _, err := parsePeerIDs([]string{a.String(), bad}); err == nil {
			t.Errorf("parsePeerIDs(%q) succeeded, want error", bad)
		}
	}
}

func TestParseRelays(t *testing.T) {
	id := newTestHost(t, nil).ID()
	good := "/ip4/203.0.113.7/tcp/4001/p2p/" + id.String()
	got, err := parseRelays([]string{good})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != id || len(got[0].Addrs) != 1 {
		t.Errorf("parseRelays = %v", got)
	}

	if got, err := parseRelays(nil); err != nil || got != nil {
		t.Errorf("parseRelays(nil) = %v, %v, want nil, nil", got, err)
	}
	// A relay address without /p2p/<id> is unusable.
	for _, bad := range []string{"/ip4/203.0.113.7/tcp/4001", "relay.example.com:4001", ""} {
		if _, err := parseRelays([]string{bad}); err == nil {
			t.Errorf("parseRelays(%q) succeeded, want error", bad)
		}
	}
}

func TestParseAnnounceMultipleAndEmpty(t *testing.T) {
	got, err := parseAnnounce([]string{"/dns4/a.example.com/tcp/443/wss", "/dns4/b.example.com/tcp/443/wss"})
	if err != nil || len(got) != 2 {
		t.Errorf("parseAnnounce = %v, %v, want 2 addrs", got, err)
	}
	if got, err := parseAnnounce(nil); err != nil || len(got) != 0 {
		t.Errorf("parseAnnounce(nil) = %v, %v, want empty", got, err)
	}
}

func TestCircuitAddrs(t *testing.T) {
	if got := circuitAddrs(nil); len(got) != 0 {
		t.Errorf("circuitAddrs(nil) = %v, want empty", got)
	}

	r1, r2 := newTestHost(t, nil).ID(), newTestHost(t, nil).ID()
	relays := []peer.AddrInfo{
		{ID: r1, Addrs: []ma.Multiaddr{ma.StringCast("/ip4/203.0.113.1/tcp/4001"), ma.StringCast("/ip4/203.0.113.1/udp/4001/quic-v1")}},
		{ID: r2, Addrs: []ma.Multiaddr{ma.StringCast("/dns4/relay.example.com/tcp/4001")}},
	}
	want := []string{
		"/ip4/203.0.113.1/tcp/4001/p2p/" + r1.String() + "/p2p-circuit",
		"/ip4/203.0.113.1/udp/4001/quic-v1/p2p/" + r1.String() + "/p2p-circuit",
		"/dns4/relay.example.com/tcp/4001/p2p/" + r2.String() + "/p2p-circuit",
	}
	got := circuitAddrs(relays)
	if len(got) != len(want) {
		t.Fatalf("circuitAddrs returned %d addrs, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Errorf("circuitAddrs[%d] = %s, want %s", i, got[i], want[i])
		}
	}
	// The inputs must not be modified by Encapsulate.
	if s := relays[0].Addrs[0].String(); s != "/ip4/203.0.113.1/tcp/4001" {
		t.Errorf("circuitAddrs modified its input: %s", s)
	}
}

func TestTicketAddrsAndErrors(t *testing.T) {
	id := newTestHost(t, nil).ID()
	want := peer.AddrInfo{ID: id, Addrs: []ma.Multiaddr{
		ma.StringCast("/ip4/203.0.113.1/tcp/4001"),
		ma.StringCast("/dns4/share.example.com/tcp/443/wss"),
	}}
	s, err := encodeTicket(want)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(s, "+/= \n") {
		t.Errorf("ticket %q is not copy-paste safe", s)
	}
	got, err := decodeTicket(s)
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
		if _, err := decodeTicket(bad); err == nil {
			t.Errorf("decodeTicket(%s) succeeded, want error", name)
		}
	}
}

func TestConnectRelays(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h := newTestHost(t, nil)

	if err := connectRelays(ctx, h, nil); err != nil {
		t.Errorf("no relays: %v", err)
	}

	live := newTestHost(t, nil)
	liveAI := peer.AddrInfo{ID: live.ID(), Addrs: live.Addrs()}
	// Port 1 on loopback refuses connections immediately.
	deadID := newTestHost(t, nil).ID()
	deadAI := peer.AddrInfo{ID: deadID, Addrs: []ma.Multiaddr{ma.StringCast("/ip4/127.0.0.1/tcp/1")}}

	if err := connectRelays(ctx, h, []peer.AddrInfo{liveAI}); err != nil {
		t.Errorf("reachable relay: %v", err)
	}
	if err := connectRelays(ctx, h, []peer.AddrInfo{deadAI, liveAI}); err != nil {
		t.Errorf("one of two relays reachable should succeed: %v", err)
	}
	err := connectRelays(ctx, newTestHost(t, nil), []peer.AddrInfo{deadAI})
	if err == nil {
		t.Fatal("all relays unreachable should fail")
	}
	if !strings.Contains(err.Error(), deadID.String()) {
		t.Errorf("error %q does not name the failing relay", err)
	}
}

func TestReserveACL(t *testing.T) {
	sharer, other := newTestHost(t, nil).ID(), newTestHost(t, nil).ID()
	acl := reserveACL{sharer: true}
	addr := ma.StringCast("/ip4/127.0.0.1/tcp/1")

	if !acl.AllowReserve(sharer, addr) {
		t.Error("allowed sharer cannot reserve")
	}
	if acl.AllowReserve(other, addr) {
		t.Error("unlisted peer can reserve a slot")
	}
	// Anyone may dial through, but only to an allowed sharer.
	if !acl.AllowConnect(other, addr, sharer) {
		t.Error("connect to an allowed sharer refused")
	}
	if acl.AllowConnect(sharer, addr, other) {
		t.Error("relay allows connecting to a peer that never reserved")
	}
}

func TestNewPeerHostUsesIdentity(t *testing.T) {
	h1 := newTestHost(t, nil)
	if len(h1.Addrs()) == 0 {
		t.Error("host has no listen addresses")
	}
	if h1.ID() == newTestHost(t, nil).ID() {
		t.Error("different identities gave the same peer ID")
	}
}
