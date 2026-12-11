package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/peer"
	circuitrelay "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"

	"github.com/smetroid/peershare/internal/identity"
	"github.com/smetroid/peershare/internal/p2p"
	"github.com/smetroid/peershare/internal/relay"
)

func runRelay(ctx context.Context, args []string, std streams) error {
	flags := newFlagSet("relay", std)
	keyFile := flags.String("identity", identity.DefaultPath(), "private key file (created if missing)")
	var allow, listen listFlag
	flags.Var(&allow, "allow", "peer ID allowed to reserve a slot, i.e. a sharer (repeatable, required)")
	flags.Var(&listen, "listen", "listen multiaddr (default tcp and quic on port 4001)")
	if err := parseFlags(flags, args, 0); err != nil {
		return err
	}

	if len(allow) == 0 {
		return errors.New("at least one -allow <peer ID> is required")
	}
	allowed, err := p2p.ParsePeerIDs(allow)
	if err != nil {
		return err
	}
	if len(listen) == 0 {
		listen = []string{"/ip4/0.0.0.0/tcp/4001", "/ip4/0.0.0.0/udp/4001/quic-v1"}
	}
	sk, err := identity.Load(*keyFile)
	if err != nil {
		return err
	}

	// Limits are off so a relayed connection still works when hole punching
	// fails; the ACL keeps that bandwidth for sharers you allowed.
	h, err := libp2p.New(
		libp2p.Identity(sk),
		libp2p.ListenAddrStrings(listen...),
		libp2p.ForceReachabilityPublic(),
		libp2p.EnableRelayService(circuitrelay.WithInfiniteLimits(), circuitrelay.WithACL(relay.ReserveACL(allowed))),
	)
	if err != nil {
		return err
	}
	defer h.Close()

	fmt.Fprintln(std.out, "Relay running. Use one of these with -relay (swap in your public address):")
	addrs, _ := peer.AddrInfoToP2pAddrs(&peer.AddrInfo{ID: h.ID(), Addrs: h.Addrs()})
	for _, a := range addrs {
		fmt.Fprintln(std.out, " ", a)
	}
	<-ctx.Done()
	return nil
}
