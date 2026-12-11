package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/smetroid/peershare/internal/identity"
	"github.com/smetroid/peershare/internal/p2p"
	"github.com/smetroid/peershare/internal/share"
)

func runShare(ctx context.Context, args []string, std streams) error {
	flags := newFlagSet("share", std)
	keyFile := flags.String("identity", identity.DefaultPath(), "private key file (created if missing)")
	writable := flags.Bool("rw", false, "allow allowed peers to write, rename and delete")
	var allow, relayAddrs, listen, announceAddrs listFlag
	flags.Var(&allow, "allow", "peer ID allowed to access the share (repeatable, required)")
	flags.Var(&relayAddrs, "relay", "relay multiaddr ending in /p2p/<id> (repeatable)")
	flags.Var(&listen, "listen", "libp2p listen multiaddr (repeatable)")
	flags.Var(&announceAddrs, "announce", "extra multiaddr to put in the ticket, e.g. /dns4/share.example.com/tcp/443/wss (repeatable)")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: peershare share [flags] <dir>")
		flags.PrintDefaults()
	}
	if err := parseFlags(flags, args, 1); err != nil {
		return err
	}
	if len(allow) == 0 {
		return errors.New("at least one -allow <peer ID> is required")
	}
	allowed, err := p2p.ParsePeerIDs(allow)
	if err != nil {
		return err
	}
	relays, err := p2p.ParseRelays(relayAddrs)
	if err != nil {
		return err
	}
	announce, err := p2p.ParseAnnounce(announceAddrs)
	if err != nil {
		return err
	}
	if len(listen) == 0 {
		listen = p2p.DefaultListen
	}
	sk, err := identity.Load(*keyFile)
	if err != nil {
		return err
	}

	h, err := p2p.NewHost(sk, listen, relays)
	if err != nil {
		return err
	}
	defer h.Close()

	srv, err := share.Serve(h, flags.Arg(0), allowed, *writable)
	if err != nil {
		return err
	}
	defer srv.Close()

	if err := p2p.ConnectRelays(ctx, h, relays); err != nil {
		return err
	}
	addrs := append(append(announce, h.Addrs()...), p2p.CircuitAddrs(relays)...)
	ticket, err := p2p.EncodeTicket(peer.AddrInfo{ID: h.ID(), Addrs: addrs})
	if err != nil {
		return err
	}
	mode := "read-only"
	if *writable {
		mode = "read-write"
	}
	fmt.Fprintf(std.out, "Sharing %s (%s) as %s\n", flags.Arg(0), mode, h.ID())
	fmt.Fprintf(std.out, "Give this to the allowed peer:\n\n  peershare mount %s\n\n", ticket)

	<-ctx.Done()
	return nil
}
