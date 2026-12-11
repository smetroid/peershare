package p2p

import (
	"net"

	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
)

// StreamConn adapts a libp2p stream to a net.Conn, so net/http can run over
// it. Its addresses are the peer IDs at each end.
type StreamConn struct{ network.Stream }

// LocalAddr returns the local peer ID.
func (c StreamConn) LocalAddr() net.Addr { return peerAddr(c.Conn().LocalPeer()) }

// RemoteAddr returns the remote peer ID.
func (c StreamConn) RemoteAddr() net.Addr { return peerAddr(c.Conn().RemotePeer()) }

type peerAddr peer.ID

func (a peerAddr) Network() string { return "libp2p" }
func (a peerAddr) String() string  { return peer.ID(a).String() }
