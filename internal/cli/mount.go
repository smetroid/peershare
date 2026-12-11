package cli

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/libp2p/go-libp2p/core/peerstore"

	"github.com/smetroid/peershare/internal/identity"
	"github.com/smetroid/peershare/internal/mount"
	"github.com/smetroid/peershare/internal/p2p"
)

func runMount(ctx context.Context, args []string, std streams) error {
	flags := newFlagSet("mount", std)
	keyFile := flags.String("identity", identity.DefaultPath(), "private key file (created if missing)")
	addr := flags.String("addr", "127.0.0.1:8484", "local address for the WebDAV server")
	var relayAddrs listFlag
	flags.Var(&relayAddrs, "relay", "relay multiaddr ending in /p2p/<id> (repeatable)")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: peershare mount [flags] <ticket>")
		flags.PrintDefaults()
	}
	if err := parseFlags(flags, args, 1); err != nil {
		return err
	}
	target, err := p2p.DecodeTicket(flags.Arg(0))
	if err != nil {
		return err
	}
	relays, err := p2p.ParseRelays(relayAddrs)
	if err != nil {
		return err
	}
	sk, err := identity.Load(*keyFile)
	if err != nil {
		return err
	}

	h, err := p2p.NewHost(sk, p2p.DefaultListen, relays)
	if err != nil {
		return err
	}
	defer h.Close()

	// Connect only keeps the ticket's addresses for two minutes. Keep them for
	// good, so a new stream can redial after the connection drops.
	h.Peerstore().AddAddrs(target.ID, target.Addrs, peerstore.PermanentAddrTTL)
	if err := h.Connect(ctx, target); err != nil {
		return fmt.Errorf("connect to %s: %w", target.ID, err)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	if a, ok := ln.Addr().(*net.TCPAddr); ok && !a.IP.IsLoopback() {
		log.Printf("warning: %s is not a loopback address; anyone who can reach it can read the share", ln.Addr())
	}

	srv := &http.Server{
		Handler:           mount.NewHandler(h, target.ID),
		ReadHeaderTimeout: 30 * time.Second,
	}
	go func() { <-ctx.Done(); srv.Close() }()

	fmt.Fprintf(std.out, "Connected to %s as %s\n", target.ID, h.ID())
	fmt.Fprintf(std.out, "Mount http://%s\n  macOS Finder: Go > Connect to Server (Cmd-K)\n", ln.Addr())
	err = srv.Serve(ln)
	if ctx.Err() != nil {
		return nil
	}
	return err
}
