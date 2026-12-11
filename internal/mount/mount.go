// Package mount serves a remote share on a local HTTP listener.
package mount

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/smetroid/peershare/internal/p2p"
)

// NewHandler proxies local HTTP requests to the share, one libp2p
// stream per upstream connection.
//
// Requests whose Host is a DNS name other than localhost are refused. A web
// page can only reach the loopback listener through DNS rebinding, which
// always arrives with the attacker's hostname, while WebDAV clients connect
// to an IP address or localhost.
func NewHandler(h host.Host, target peer.ID) http.Handler {
	proxy := &httputil.ReverseProxy{
		// The Host header is kept: WebDAV compares it with the host in
		// the Destination header of COPY and MOVE.
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme = "http"
			r.Out.URL.Host = target.String()
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				s, err := h.NewStream(ctx, target, p2p.ProtocolID)
				if err != nil {
					return nil, err
				}
				return p2p.StreamConn{Stream: s}, nil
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
