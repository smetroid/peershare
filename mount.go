package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/peerstore"
)

func runMount(ctx context.Context, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("mount", flag.ContinueOnError)
	identity := flags.String("identity", defaultIdentityPath(), "private key file (created if missing)")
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
	target, err := decodeTicket(flags.Arg(0))
	if err != nil {
		return err
	}
	relays, err := parseRelays(relayAddrs)
	if err != nil {
		return err
	}
	sk, err := loadIdentity(*identity)
	if err != nil {
		return err
	}

	h, err := newPeerHost(sk, defaultListen, relays)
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
		Handler:           newMountHandler(h, target.ID),
		ReadHeaderTimeout: 30 * time.Second,
	}
	go func() { <-ctx.Done(); srv.Close() }()

	fmt.Fprintf(stdout, "Connected to %s as %s\n", target.ID, h.ID())
	fmt.Fprintf(stdout, "Mount http://%s\n  macOS Finder: Go > Connect to Server (Cmd-K)\n", ln.Addr())
	err = srv.Serve(ln)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// newMountHandler proxies local HTTP requests to the share, one libp2p
// stream per upstream connection.
//
// Requests whose Host is a DNS name other than localhost are refused. A web
// page can only reach the loopback listener through DNS rebinding, which
// always arrives with the attacker's hostname, while WebDAV clients connect
// to an IP address or localhost.
func newMountHandler(h host.Host, target peer.ID) http.Handler {
	proxy := &httputil.ReverseProxy{
		// The Host header is kept: WebDAV compares it with the host in
		// the Destination header of COPY and MOVE.
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme = "http"
			r.Out.URL.Host = target.String()
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				s, err := h.NewStream(ctx, target, protocolID)
				if err != nil {
					return nil, err
				}
				return streamConn{s}, nil
			},
			DisableCompression:  true,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     90 * time.Second,
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !localHost(r.Host) {
			http.Error(w, "use localhost or an IP address to reach this mount", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

// localHost reports whether a Host header names localhost or an IP address.
func localHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]")
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	// A zone such as fe80::1%en0 is valid in a URL but not to ParseIP.
	host, _, _ = strings.Cut(host, "%")
	return net.ParseIP(host) != nil
}
