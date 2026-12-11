// Package share serves a directory as WebDAV to the libp2p peers on an
// allowlist.
package share

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"golang.org/x/net/webdav"

	"github.com/smetroid/peershare/internal/p2p"
)

// Serve serves dir as WebDAV to streams from allowed peers. libp2p
// authenticates the remote peer's key during the handshake, so the peer ID
// checked here is proven, not claimed.
func Serve(h host.Host, dir string, allowed map[peer.ID]bool, writable bool) (*http.Server, error) {
	root, err := filepath.Abs(dir)
	if err == nil {
		root, err = filepath.EvalSymlinks(root)
	}
	if err != nil {
		return nil, err
	}
	if fi, err := os.Stat(root); err != nil {
		return nil, err
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}

	ln := newStreamListener()
	h.SetStreamHandler(p2p.ProtocolID, func(s network.Stream) {
		remote := s.Conn().RemotePeer()
		if !allowed[remote] {
			log.Printf("rejected peer %s", remote)
			s.Reset()
			return
		}
		ln.push(s)
	})

	srv := &http.Server{
		Handler:           NewHandler(root, writable),
		ReadHeaderTimeout: 30 * time.Second,
	}
	go srv.Serve(ln)
	return srv, nil
}

// NewHandler returns the WebDAV handler for root. Unless writable is set it
// answers only read methods.
func NewHandler(root string, writable bool) http.Handler {
	dav := &webdav.Handler{
		FileSystem: rootedFS{root: root},
		LockSystem: webdav.NewMemLS(),
	}
	if writable {
		return dav
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions, "PROPFIND":
			dav.ServeHTTP(w, r)
		default:
			http.Error(w, "share is read-only", http.StatusForbidden)
		}
	})
}

// rootedFS is webdav.Dir that also refuses paths resolving outside root
// through symlinks, which webdav.Dir follows.
type rootedFS struct{ root string }

func (r rootedFS) dir() webdav.Dir { return webdav.Dir(r.root) }

// check resolves the deepest existing ancestor of name, so a new file
// created under a symlinked directory is caught too. A dangling symlink
// has no resolved path yet, but creating a file through it would write to
// its target, so it is refused rather than treated as a missing file.
func (r rootedFS) check(name string) error {
	p := filepath.Join(r.root, filepath.FromSlash(path.Clean("/"+name)))
	// A filesystem root already ends in a separator.
	prefix := strings.TrimSuffix(r.root, string(filepath.Separator)) + string(filepath.Separator)
	for {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			if real != r.root && !strings.HasPrefix(real, prefix) {
				return fs.ErrPermission
			}
			return nil
		}
		if !errors.Is(err, fs.ErrNotExist) || p == r.root {
			return err
		}
		if _, lerr := os.Lstat(p); lerr == nil {
			return fs.ErrPermission
		}
		p = filepath.Dir(p)
	}
}

func (r rootedFS) Mkdir(ctx context.Context, name string, perm os.FileMode) error {
	if err := r.check(name); err != nil {
		return err
	}
	return r.dir().Mkdir(ctx, name, perm)
}

func (r rootedFS) OpenFile(ctx context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	if err := r.check(name); err != nil {
		return nil, err
	}
	return r.dir().OpenFile(ctx, name, flag, perm)
}

func (r rootedFS) RemoveAll(ctx context.Context, name string) error {
	if err := r.check(name); err != nil {
		return err
	}
	return r.dir().RemoveAll(ctx, name)
}

func (r rootedFS) Rename(ctx context.Context, oldName, newName string) error {
	if err := r.check(oldName); err != nil {
		return err
	}
	if err := r.check(newName); err != nil {
		return err
	}
	return r.dir().Rename(ctx, oldName, newName)
}

func (r rootedFS) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	if err := r.check(name); err != nil {
		return nil, err
	}
	return r.dir().Stat(ctx, name)
}

// streamListener adapts incoming libp2p streams to a net.Listener so a
// standard http.Server can serve them.
type streamListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newStreamListener() *streamListener {
	return &streamListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *streamListener) push(s network.Stream) {
	select {
	case l.conns <- p2p.StreamConn{Stream: s}:
	case <-l.closed:
		s.Reset()
	}
}

func (l *streamListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *streamListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *streamListener) Addr() net.Addr { return addr{} }

type addr struct{}

func (addr) Network() string { return "libp2p" }
func (addr) String() string  { return "" }
