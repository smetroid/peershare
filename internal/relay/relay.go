// Package relay holds the access rules for peershare's circuit relay.
package relay

import (
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

// ReserveACL lets only allowed sharers reserve a slot. Anyone may connect
// through a reservation; the sharer's own allowlist then decides access.
type ReserveACL map[peer.ID]bool

func (a ReserveACL) AllowReserve(p peer.ID, _ ma.Multiaddr) bool { return a[p] }

func (a ReserveACL) AllowConnect(_ peer.ID, _ ma.Multiaddr, dest peer.ID) bool { return a[dest] }
