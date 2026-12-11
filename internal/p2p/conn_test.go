package p2p

import (
	"testing"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestPeerAddr(t *testing.T) {
	_, pk, err := crypto.GenerateEd25519Key(nil)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := peer.IDFromPublicKey(pk)
	a := peerAddr(id)
	if a.Network() != "libp2p" || a.String() != id.String() {
		t.Errorf("peerAddr = %s/%s, want libp2p/%s", a.Network(), a.String(), id)
	}
}
