package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/network"
)

// tree is a share root with files, links that stay inside the root, and
// links that leave it.
//
//	root/hello.txt
//	root/sub/inner.txt
//	root/inside        -> sub
//	root/escape        -> outside/            (directory outside root)
//	root/escape-file   -> outside/secret.txt
//	root/dangling      -> outside/missing.txt (does not exist)
//	outside/secret.txt
type tree struct{ root, outside string }

func newTree(t *testing.T) tree {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	// serveShare hands rootedFS a symlink-resolved root, and macOS temp dirs
	// live behind a symlink, so do the same here.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := tree{root: filepath.Join(base, "root"), outside: filepath.Join(base, "outside")}
	for _, d := range []string{tr.root, filepath.Join(tr.root, "sub"), tr.outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, content := range map[string]string{
		filepath.Join(tr.root, "hello.txt"):        "hi",
		filepath.Join(tr.root, "sub", "inner.txt"): "inner",
		filepath.Join(tr.outside, "secret.txt"):    "secret",
	} {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"inside":      "sub",
		"escape":      tr.outside,
		"escape-file": filepath.Join(tr.outside, "secret.txt"),
		"dangling":    filepath.Join(tr.outside, "missing.txt"),
	} {
		if err := os.Symlink(target, filepath.Join(tr.root, link)); err != nil {
			t.Fatal(err)
		}
	}
	return tr
}

func (tr tree) outsideUntouched(t *testing.T) {
	t.Helper()
	ents, err := os.ReadDir(tr.outside)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 || ents[0].Name() != "secret.txt" {
		t.Errorf("outside directory was modified: %v", ents)
	}
	if b, _ := os.ReadFile(filepath.Join(tr.outside, "secret.txt")); string(b) != "secret" {
		t.Errorf("outside secret.txt = %q, want unchanged", b)
	}
}

func TestRootedFSCheck(t *testing.T) {
	tr := newTree(t)
	r := rootedFS{root: tr.root}

	for _, name := range []string{
		"", "/", "hello.txt", "/hello.txt", "/sub", "/sub/inner.txt",
		"/inside", "/inside/inner.txt", "/inside/new.txt",
		"/new.txt", "/newdir/deep/new.txt",
		// Lexical traversal is clamped to the root before touching the disk.
		"/../hello.txt", "/sub/../../../hello.txt",
	} {
		if err := r.check(name); err != nil {
			t.Errorf("check(%q) = %v, want nil", name, err)
		}
	}

	for _, name := range []string{
		"/escape", "/escape/secret.txt", "/escape/new.txt", "/escape/newdir/new.txt",
		"/escape-file", "/sub/../escape/secret.txt",
		// A link that doesn't resolve yet could be created through by a write.
		"/dangling", "/dangling/x",
	} {
		if err := r.check(name); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("check(%q) = %v, want ErrPermission", name, err)
		}
	}
}

func TestRootedFSFilesystemRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no single filesystem root on windows")
	}
	r := rootedFS{root: "/"}
	for _, name := range []string{"/", "/etc", "/nonexistent-peershare-dir/new.txt"} {
		if err := r.check(name); err != nil {
			t.Errorf("check(%q) with root / = %v, want nil", name, err)
		}
	}
}

func TestRootedFSOperations(t *testing.T) {
	tr := newTree(t)
	r := rootedFS{root: tr.root}
	ctx := context.Background()

	if fi, err := r.Stat(ctx, "/hello.txt"); err != nil || fi.Size() != 2 {
		t.Errorf("Stat(hello.txt) = %v, %v", fi, err)
	}
	if _, err := r.Stat(ctx, "/escape/secret.txt"); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Stat through escape = %v, want ErrPermission", err)
	}
	if _, err := r.Stat(ctx, "/nope"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stat(missing) = %v, want ErrNotExist", err)
	}

	f, err := r.OpenFile(ctx, "/hello.txt", os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(f); string(b) != "hi" {
		t.Errorf("read = %q, want hi", b)
	}
	f.Close()
	if _, err := r.OpenFile(ctx, "/escape/secret.txt", os.O_RDONLY, 0); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("OpenFile through escape = %v, want ErrPermission", err)
	}
	if _, err := r.OpenFile(ctx, "/escape/planted.txt", os.O_RDWR|os.O_CREATE, 0o644); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("create through escape = %v, want ErrPermission", err)
	}
	if _, err := r.OpenFile(ctx, "/dangling", os.O_RDWR|os.O_CREATE, 0o644); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("create through dangling link = %v, want ErrPermission", err)
	}

	if err := r.Mkdir(ctx, "/made", 0o755); err != nil {
		t.Errorf("Mkdir inside: %v", err)
	}
	if err := r.Mkdir(ctx, "/escape/made", 0o755); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Mkdir through escape = %v, want ErrPermission", err)
	}

	if err := r.Rename(ctx, "/hello.txt", "/renamed.txt"); err != nil {
		t.Errorf("Rename inside: %v", err)
	}
	for _, mv := range [][2]string{
		{"/renamed.txt", "/escape/stolen.txt"},   // out of the share
		{"/escape/secret.txt", "/pulled-in.txt"}, // into the share
		{"/renamed.txt", "/dangling"},            // onto a link that leaves it
		{"/escape-file", "/renamed-escape.txt"},  // moving the link itself
	} {
		if err := r.Rename(ctx, mv[0], mv[1]); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("Rename(%s, %s) = %v, want ErrPermission", mv[0], mv[1], err)
		}
	}

	if err := r.RemoveAll(ctx, "/renamed.txt"); err != nil {
		t.Errorf("RemoveAll inside: %v", err)
	}
	for _, name := range []string{"/escape", "/escape/secret.txt", "/escape-file"} {
		if err := r.RemoveAll(ctx, name); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("RemoveAll(%s) = %v, want ErrPermission", name, err)
		}
	}
	tr.outsideUntouched(t)
}

// newHandlerServer serves newShareHandler over plain HTTP, without libp2p.
func newHandlerServer(t *testing.T, root string, writable bool) string {
	t.Helper()
	srv := httptest.NewServer(newShareHandler(root, writable))
	t.Cleanup(srv.Close)
	return srv.URL
}

func request(t *testing.T, method, url, body string, headers map[string]string) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestReadOnlyHandler(t *testing.T) {
	tr := newTree(t)
	url := newHandlerServer(t, tr.root, false)

	for _, tc := range []struct {
		method string
		want   int
	}{
		{http.MethodGet, 200},
		{http.MethodHead, 200},
		{http.MethodOptions, 200},
		{"PROPFIND", http.StatusMultiStatus},
	} {
		if code, _ := request(t, tc.method, url+"/hello.txt", "", nil); code != tc.want {
			t.Errorf("%s = %d, want %d", tc.method, code, tc.want)
		}
	}

	dest := map[string]string{"Destination": url + "/moved.txt"}
	for _, tc := range []struct{ method, path string }{
		{http.MethodPut, "/hello.txt"},
		{http.MethodPut, "/new.txt"},
		{http.MethodDelete, "/hello.txt"},
		{"MKCOL", "/newdir"},
		{"COPY", "/hello.txt"},
		{"MOVE", "/hello.txt"},
		{"LOCK", "/hello.txt"},
		{"UNLOCK", "/hello.txt"},
		{"PROPPATCH", "/hello.txt"},
		{http.MethodPost, "/hello.txt"},
		{http.MethodPatch, "/hello.txt"},
		{"put", "/hello.txt"}, // not the PUT method, but must not slip through either
		{"BOGUS", "/hello.txt"},
	} {
		code, _ := request(t, tc.method, url+tc.path, "changed", dest)
		if code != http.StatusForbidden {
			t.Errorf("%s %s on read-only share = %d, want 403", tc.method, tc.path, code)
		}
	}

	if b, _ := os.ReadFile(filepath.Join(tr.root, "hello.txt")); string(b) != "hi" {
		t.Errorf("hello.txt = %q, want unchanged", b)
	}
	for _, name := range []string{"new.txt", "newdir", "moved.txt"} {
		if _, err := os.Lstat(filepath.Join(tr.root, name)); err == nil {
			t.Errorf("%s was created on a read-only share", name)
		}
	}
}

func TestReadOnlyHandlerBlocksEscape(t *testing.T) {
	tr := newTree(t)
	url := newHandlerServer(t, tr.root, false)

	for _, p := range []string{"/escape/secret.txt", "/escape-file", "/inside/../escape/secret.txt"} {
		code, body := request(t, http.MethodGet, url+p, "", nil)
		if code == 200 || strings.Contains(body, "secret") {
			t.Errorf("GET %s = %d %q, want refusal", p, code, body)
		}
	}
	// A listing must succeed, skip the escaping links, and not follow them.
	code, body := request(t, "PROPFIND", url+"/", "", map[string]string{"Depth": "infinity"})
	if code != http.StatusMultiStatus {
		t.Fatalf("PROPFIND / = %d, want 207: %s", code, body)
	}
	if !strings.Contains(body, "hello.txt") {
		t.Errorf("listing lacks hello.txt: %s", body)
	}
	if strings.Contains(body, "secret.txt") {
		t.Errorf("listing leaks the contents of the directory outside the share: %s", body)
	}
}

func TestWritableHandler(t *testing.T) {
	tr := newTree(t)
	url := newHandlerServer(t, tr.root, true)
	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(tr.root, name))
		return string(b)
	}

	if code, _ := request(t, http.MethodPut, url+"/new.txt", "data", nil); code != http.StatusCreated {
		t.Errorf("PUT = %d, want 201", code)
	}
	if got := read("new.txt"); got != "data" {
		t.Errorf("new.txt = %q, want data", got)
	}
	if code, _ := request(t, "MKCOL", url+"/dir", "", nil); code != http.StatusCreated {
		t.Errorf("MKCOL = %d, want 201", code)
	}
	if code, _ := request(t, "COPY", url+"/new.txt", "", map[string]string{"Destination": url + "/dir/copy.txt"}); code != http.StatusCreated {
		t.Errorf("COPY = %d, want 201", code)
	}
	if code, _ := request(t, "MOVE", url+"/dir/copy.txt", "", map[string]string{"Destination": url + "/moved.txt"}); code != http.StatusCreated {
		t.Errorf("MOVE = %d, want 201", code)
	}
	if got := read("moved.txt"); got != "data" {
		t.Errorf("moved.txt = %q, want data", got)
	}
	if _, err := os.Stat(filepath.Join(tr.root, "dir", "copy.txt")); err == nil {
		t.Error("MOVE left the source behind")
	}
	if code, _ := request(t, http.MethodDelete, url+"/moved.txt", "", nil); code != http.StatusNoContent {
		t.Errorf("DELETE = %d, want 204", code)
	}
	if _, err := os.Stat(filepath.Join(tr.root, "moved.txt")); err == nil {
		t.Error("DELETE did not remove the file")
	}
}

func TestWritableHandlerBlocksEscape(t *testing.T) {
	tr := newTree(t)
	url := newHandlerServer(t, tr.root, true)
	moveTo := func(p string) map[string]string { return map[string]string{"Destination": url + p} }

	for _, tc := range []struct {
		name, method, path, body string
		hdr                      map[string]string
	}{
		{"PUT new file", "PUT", "/escape/planted.txt", "x", nil},
		{"PUT overwrite", "PUT", "/escape/secret.txt", "x", nil},
		{"PUT onto escaping file link", "PUT", "/escape-file", "x", nil},
		{"PUT onto dangling link", "PUT", "/dangling", "x", nil},
		{"MKCOL", "MKCOL", "/escape/dir", "", nil},
		{"DELETE file", "DELETE", "/escape/secret.txt", "", nil},
		{"DELETE link", "DELETE", "/escape", "", nil},
		{"COPY out", "COPY", "/hello.txt", "", moveTo("/escape/copy.txt")},
		{"COPY in", "COPY", "/escape/secret.txt", "", moveTo("/stolen.txt")},
		{"MOVE out", "MOVE", "/hello.txt", "", moveTo("/escape/moved.txt")},
		{"MOVE in", "MOVE", "/escape/secret.txt", "", moveTo("/stolen.txt")},
		{"PUT via inside link then dotdot", "PUT", "/inside/../escape/planted.txt", "x", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _ := request(t, tc.method, url+tc.path, tc.body, tc.hdr)
			if code < 400 {
				t.Errorf("%s %s = %d, want refusal", tc.method, tc.path, code)
			}
		})
	}
	tr.outsideUntouched(t)
	for _, name := range []string{"stolen.txt", "hello-copy.txt"} {
		if _, err := os.Lstat(filepath.Join(tr.root, name)); err == nil {
			t.Errorf("%s was pulled into the share", name)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(tr.root, "hello.txt")); string(b) != "hi" {
		t.Errorf("hello.txt = %q, want unchanged", b)
	}
}

// A request path with .. must stay inside the root even on a writable share.
func TestWritableHandlerPathTraversal(t *testing.T) {
	tr := newTree(t)
	url := newHandlerServer(t, tr.root, true)
	parent := filepath.Dir(tr.root)

	request(t, http.MethodPut, url+"/../../planted.txt", "x", nil)
	if _, err := os.Lstat(filepath.Join(parent, "planted.txt")); err == nil {
		t.Error("PUT with .. wrote outside the root")
	}
	request(t, http.MethodPut, url+"/sub/%2e%2e/%2e%2e/planted2.txt", "x", nil)
	if _, err := os.Lstat(filepath.Join(parent, "planted2.txt")); err == nil {
		t.Error("PUT with encoded .. wrote outside the root")
	}
	tr.outsideUntouched(t)
}

// fakeStream records Reset; every other method panics, which proves the
// listener doesn't touch a stream it rejects.
type fakeStream struct {
	network.Stream
	reset chan struct{}
}

func (s fakeStream) Reset() error { close(s.reset); return nil }

func TestStreamListener(t *testing.T) {
	t.Run("Accept returns pushed stream", func(t *testing.T) {
		ln := newStreamListener()
		s := fakeStream{reset: make(chan struct{})}
		go ln.push(s)
		c, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		if sc, ok := c.(streamConn); !ok || sc.Stream != network.Stream(s) {
			t.Errorf("Accept returned %v, want the pushed stream", c)
		}
	})

	t.Run("Close unblocks Accept", func(t *testing.T) {
		ln := newStreamListener()
		errc := make(chan error, 1)
		go func() { _, err := ln.Accept(); errc <- err }()
		time.Sleep(20 * time.Millisecond)
		ln.Close()
		select {
		case err := <-errc:
			if !errors.Is(err, net.ErrClosed) {
				t.Errorf("Accept after Close = %v, want net.ErrClosed", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Accept still blocked after Close")
		}
	})

	t.Run("Close is idempotent", func(t *testing.T) {
		ln := newStreamListener()
		if err := ln.Close(); err != nil {
			t.Error(err)
		}
		if err := ln.Close(); err != nil {
			t.Error(err)
		}
	})

	t.Run("push after Close resets the stream", func(t *testing.T) {
		ln := newStreamListener()
		ln.Close()
		s := fakeStream{reset: make(chan struct{})}
		done := make(chan struct{})
		go func() { ln.push(s); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("push blocked on a closed listener")
		}
		select {
		case <-s.reset:
		default:
			t.Error("stream was not reset")
		}
	})

	t.Run("Addr", func(t *testing.T) {
		a := newStreamListener().Addr()
		if a.Network() != "libp2p" {
			t.Errorf("Network() = %q, want libp2p", a.Network())
		}
	})
}

func TestPeerAddr(t *testing.T) {
	id := newTestHost(t, nil).ID()
	a := peerAddr(id)
	if a.Network() != "libp2p" || a.String() != id.String() {
		t.Errorf("peerAddr = %s/%s, want libp2p/%s", a.Network(), a.String(), id)
	}
}
