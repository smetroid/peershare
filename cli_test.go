package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
)

// syncBuffer is an io.Writer a test can read while a command still writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// proc is a long-running command, such as share or relay, started in the
// background.
type proc struct {
	out    *syncBuffer
	cancel context.CancelFunc
	done   chan error
	once   sync.Once
	err    error
}

func startProc(t *testing.T, run func(ctx context.Context, out io.Writer) error) *proc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	p := &proc{out: new(syncBuffer), cancel: cancel, done: make(chan error, 1)}
	go func() { p.done <- run(ctx, p.out) }()
	t.Cleanup(func() { p.stop(t) })
	return p
}

// wait returns the submatches of re once the output matches it.
func (p *proc) wait(t *testing.T, re string) []string {
	t.Helper()
	rx := regexp.MustCompile(re)
	deadline := time.After(15 * time.Second)
	for {
		if m := rx.FindStringSubmatch(p.out.String()); m != nil {
			return m
		}
		select {
		case err := <-p.done:
			t.Fatalf("command exited early (%v) before printing %q; output:\n%s", err, re, p.out)
		case <-deadline:
			t.Fatalf("timed out waiting for %q; output:\n%s", re, p.out)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// stop cancels the command and returns its result.
func (p *proc) stop(t *testing.T) error {
	t.Helper()
	p.once.Do(func() {
		p.cancel()
		select {
		case p.err = <-p.done:
		case <-time.After(10 * time.Second):
			t.Error("command did not stop after its context was canceled")
		}
	})
	return p.err
}

func TestUsageErrors(t *testing.T) {
	id := newTestHost(t, nil).ID().String()
	run := func(name string, args ...string) func() error {
		return func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			switch name {
			case "id":
				return runID(args, io.Discard)
			case "share":
				return runShare(ctx, args, io.Discard)
			case "mount":
				return runMount(ctx, args, io.Discard)
			default:
				return runRelay(ctx, args, io.Discard)
			}
		}
	}
	for _, tc := range []struct {
		name string
		run  func() error
		want error
	}{
		{"share without dir", run("share", "-allow", id), errUsage},
		{"share with two dirs", run("share", "-allow", id, "a", "b"), errUsage},
		{"share unknown flag", run("share", "-bogus", "a"), errUsage},
		{"share help", run("share", "-h"), flag.ErrHelp},
		{"mount without ticket", run("mount"), errUsage},
		{"mount with two tickets", run("mount", "a", "b"), errUsage},
		{"mount help", run("mount", "-h"), flag.ErrHelp},
		{"relay with stray argument", run("relay", "-allow", id, "extra"), errUsage},
		{"relay help", run("relay", "-h"), flag.ErrHelp},
		{"id with stray argument", run("id", "extra"), errUsage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(); !errors.Is(err, tc.want) {
				t.Errorf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestRunShareErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	writeFile(t, file, "x")
	corrupt := filepath.Join(dir, "corrupt.key")
	writeFile(t, corrupt, "not a key")
	id := newTestHost(t, nil).ID().String()
	key := filepath.Join(t.TempDir(), "identity.key")

	for _, tc := range []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"no allow", []string{"-identity", key, dir}, "-allow"},
		{"bad peer ID", []string{"-identity", key, "-allow", "nope", dir}, "peer ID"},
		{"bad relay", []string{"-identity", key, "-allow", id, "-relay", "/ip4/1.2.3.4/tcp/1", dir}, "relay"},
		{"bad announce", []string{"-identity", key, "-allow", id, "-announce", "nope", dir}, "announce"},
		{"corrupt identity", []string{"-identity", corrupt, "-allow", id, dir}, ""},
		{"bad listen", []string{"-identity", key, "-allow", id, "-listen", "nope", dir}, ""},
		{"missing dir", []string{"-identity", key, "-allow", id, "-listen", loopback[0], filepath.Join(dir, "missing")}, ""},
		{"dir is a file", []string{"-identity", key, "-allow", id, "-listen", loopback[0], file}, "not a directory"},
		{"unreachable relay", []string{"-identity", key, "-allow", id, "-listen", loopback[0],
			"-relay", "/ip4/127.0.0.1/tcp/1/p2p/" + id, dir}, "relay"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := runShare(ctx, tc.args, io.Discard)
			if err == nil || errors.Is(err, errUsage) {
				t.Fatalf("error = %v, want a failure", err)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not mention %q", err, tc.wantErr)
			}
		})
	}
}

func TestRunRelayErrors(t *testing.T) {
	dir := t.TempDir()
	corrupt := filepath.Join(dir, "corrupt.key")
	writeFile(t, corrupt, "not a key")
	id := newTestHost(t, nil).ID().String()
	key := filepath.Join(dir, "identity.key")

	for _, tc := range []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"no allow", []string{"-identity", key}, "-allow"},
		{"bad peer ID", []string{"-identity", key, "-allow", "nope"}, "peer ID"},
		{"corrupt identity", []string{"-identity", corrupt, "-allow", id}, ""},
		{"bad listen", []string{"-identity", key, "-allow", id, "-listen", "nope"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := runRelay(ctx, tc.args, io.Discard)
			if err == nil || errors.Is(err, errUsage) {
				t.Fatalf("error = %v, want a failure", err)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not mention %q", err, tc.wantErr)
			}
		})
	}
}

func TestRunMountErrors(t *testing.T) {
	sharer := newTestHost(t, nil)
	live, err := encodeTicket(peer.AddrInfo{ID: sharer.ID(), Addrs: sharer.Addrs()})
	if err != nil {
		t.Fatal(err)
	}
	deadID := newTestHost(t, nil).ID()
	dead, err := encodeTicket(peer.AddrInfo{ID: deadID, Addrs: sharer.Addrs()[:0]})
	if err != nil {
		t.Fatal(err)
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { busy.Close() })
	key := filepath.Join(t.TempDir(), "identity.key")

	for _, tc := range []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"bad ticket", []string{"-identity", key, "not-a-ticket"}, "invalid ticket"},
		{"bad relay", []string{"-identity", key, "-relay", "/ip4/1.2.3.4/tcp/1", live}, "relay"},
		{"unreachable sharer", []string{"-identity", key, "-addr", "127.0.0.1:0", dead}, "connect to " + deadID.String()},
		{"local address in use", []string{"-identity", key, "-addr", busy.Addr().String(), live}, "address already in use"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := runMount(ctx, tc.args, io.Discard)
			if err == nil || errors.Is(err, errUsage) {
				t.Fatalf("error = %v, want a failure", err)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not mention %q", err, tc.wantErr)
			}
		})
	}
}

// TestCLIShareAndMount runs share and mount the way a user would, then talks
// WebDAV to the printed local URL.
func TestCLIShareAndMount(t *testing.T) {
	for _, rw := range []bool{false, true} {
		name := "read-only"
		if rw {
			name = "read-write"
		}
		t.Run(name, func(t *testing.T) {
			dir := shareDir(t)
			shareKey := filepath.Join(t.TempDir(), "share.key")
			mountKey := filepath.Join(t.TempDir(), "mount.key")
			mountID, err := loadPeerID(mountKey)
			if err != nil {
				t.Fatal(err)
			}
			shareID, err := loadPeerID(shareKey)
			if err != nil {
				t.Fatal(err)
			}

			shareArgs := []string{"-identity", shareKey, "-allow", mountID.String(), "-listen", loopback[0],
				"-announce", "/dns4/share.example.com/tcp/443/wss"}
			if rw {
				shareArgs = append(shareArgs, "-rw")
			}
			share := startProc(t, func(ctx context.Context, out io.Writer) error {
				return runShare(ctx, append(shareArgs, dir), out)
			})
			m := share.wait(t, `peershare mount (\S+)`)
			wantMode := map[bool]string{false: "read-only", true: "read-write"}[rw]
			if out := share.out.String(); !strings.Contains(out, "("+wantMode+")") || !strings.Contains(out, shareID.String()) {
				t.Errorf("share output does not report %s mode and peer ID:\n%s", wantMode, out)
			}
			ticket, err := decodeTicket(m[1])
			if err != nil {
				t.Fatal(err)
			}
			if ticket.ID != shareID {
				t.Errorf("ticket peer = %s, want %s", ticket.ID, shareID)
			}
			if !strings.Contains(joinAddrs(ticket), "/dns4/share.example.com/tcp/443/wss") {
				t.Errorf("ticket lacks the -announce address: %v", ticket.Addrs)
			}

			mount := startProc(t, func(ctx context.Context, out io.Writer) error {
				return runMount(ctx, []string{"-identity", mountKey, "-addr", "127.0.0.1:0", m[1]}, out)
			})
			url := mount.wait(t, `Mount (http://\S+)`)[1]
			if !strings.Contains(mount.out.String(), "Connected to "+shareID.String()) {
				t.Errorf("mount output = %q", mount.out)
			}

			if code, body := do(t, http.MethodGet, url+"/hello.txt"); code != 200 || body != "hi" {
				t.Errorf("GET = %d %q, want 200 \"hi\"", code, body)
			}
			wantPut := http.StatusForbidden
			if rw {
				wantPut = http.StatusCreated
			}
			if code, _ := do(t, http.MethodPut, url+"/new.txt"); code != wantPut {
				t.Errorf("PUT = %d, want %d", code, wantPut)
			}

			if err := mount.stop(t); err != nil {
				t.Errorf("mount returned %v after cancel, want nil", err)
			}
			if err := share.stop(t); err != nil {
				t.Errorf("share returned %v after cancel, want nil", err)
			}
		})
	}
}

func TestCLIMountRefusedForUnlistedPeer(t *testing.T) {
	shareKey := filepath.Join(t.TempDir(), "share.key")
	friend := newTestHost(t, nil).ID()
	share := startProc(t, func(ctx context.Context, out io.Writer) error {
		return runShare(ctx, []string{"-identity", shareKey, "-allow", friend.String(), "-listen", loopback[0], shareDir(t)}, out)
	})
	ticket := share.wait(t, `peershare mount (\S+)`)[1]

	// This mount's key is not on the allowlist.
	mount := startProc(t, func(ctx context.Context, out io.Writer) error {
		return runMount(ctx, []string{"-identity", filepath.Join(t.TempDir(), "other.key"), "-addr", "127.0.0.1:0", ticket}, out)
	})
	url := mount.wait(t, `Mount (http://\S+)`)[1]
	if code, body := do(t, http.MethodGet, url+"/hello.txt"); code == 200 || strings.Contains(body, "hi") {
		t.Errorf("unlisted peer read the share: %d %q", code, body)
	}
}

func TestCLIRelay(t *testing.T) {
	sharer := newTestHost(t, nil).ID()
	key := filepath.Join(t.TempDir(), "relay.key")
	relayID, err := loadPeerID(key)
	if err != nil {
		t.Fatal(err)
	}
	r := startProc(t, func(ctx context.Context, out io.Writer) error {
		return runRelay(ctx, []string{"-identity", key, "-allow", sharer.String(), "-listen", loopback[0]}, out)
	})
	m := r.wait(t, `(?m)^\s+(/ip4/127\.0\.0\.1/tcp/\d+/p2p/\S+)$`)
	ai, err := peer.AddrInfoFromString(m[1])
	if err != nil {
		t.Fatalf("relay printed an unusable address %q: %v", m[1], err)
	}
	if ai.ID != relayID {
		t.Errorf("relay printed peer %s, want %s", ai.ID, relayID)
	}

	// The printed address works as a -relay value.
	if _, err := parseRelays([]string{m[1]}); err != nil {
		t.Error(err)
	}
	client := newTestHost(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Connect(ctx, *ai); err != nil {
		t.Errorf("cannot connect to the relay at the address it printed: %v", err)
	}

	if err := r.stop(t); err != nil {
		t.Errorf("relay returned %v after cancel, want nil", err)
	}
}

func joinAddrs(ai peer.AddrInfo) string {
	var parts []string
	for _, a := range ai.Addrs {
		parts = append(parts, a.String())
	}
	return strings.Join(parts, "\n")
}
