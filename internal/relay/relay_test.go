package relay

import (
	"testing"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

func newID(t *testing.T) peer.ID {
	t.Helper()
	_, pk, err := crypto.GenerateEd25519Key(nil)
	if err != nil {
		t.Fatal(err)
	}
	id, err := peer.IDFromPublicKey(pk)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestReserveACL(t *testing.T) {
	sharer, other := newID(t), newID(t)
	acl := ReserveACL{sharer: true}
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
