package test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/smetroid/peershare/internal/cli"
	"github.com/smetroid/peershare/internal/identity"
	"github.com/smetroid/peershare/internal/p2p"
	"github.com/smetroid/peershare/internal/testutil"
)

// run runs a command to completion and returns its exit code and output.
func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	code = cli.Run(ctx, args, "test-version", &out, &errOut)
	return code, out.String(), errOut.String()
}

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
	out, err *syncBuffer
	cancel   context.CancelFunc
	done     chan int
	once     sync.Once
	code     int
}

func start(t *testing.T, args ...string) *proc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	p := &proc{out: new(syncBuffer), err: new(syncBuffer), cancel: cancel, done: make(chan int, 1)}
	go func() { p.done <- cli.Run(ctx, args, "test-version", p.out, p.err) }()
	t.Cleanup(func() { p.stop(t) })
	return p
}

// wait returns the submatches of re once stdout matches it.
func (p *proc) wait(t *testing.T, re string) []string {
	t.Helper()
	rx := regexp.MustCompile(re)
	deadline := time.After(15 * time.Second)
	for {
		if m := rx.FindStringSubmatch(p.out.String()); m != nil {
			return m
		}
		select {
		case code := <-p.done:
			t.Fatalf("command exited early with %d before printing %q; stderr:\n%s", code, re, p.err)
		case <-deadline:
			t.Fatalf("timed out waiting for %q; output:\n%s", re, p.out)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// stop cancels the command and returns its exit code.
func (p *proc) stop(t *testing.T) int {
	t.Helper()
	p.once.Do(func() {
		p.cancel()
		select {
		case p.code = <-p.done:
		case <-time.After(10 * time.Second):
			t.Error("command did not stop after its context was canceled")
		}
	})
	return p.code
}

func TestUsage(t *testing.T) {
	id := testutil.NewHost(t, nil).ID().String()
	for _, tc := range []struct {
		name string
		args []string
		want int
	}{
		{"no command", nil, 2},
		{"unknown command", []string{"bogus"}, 2},
		{"share without dir", []string{"share", "-allow", id}, 2},
		{"share with two dirs", []string{"share", "-allow", id, "a", "b"}, 2},
		{"share unknown flag", []string{"share", "-bogus", "a"}, 2},
		{"share help", []string{"share", "-h"}, 0},
		{"mount without ticket", []string{"mount"}, 2},
		{"mount with two tickets", []string{"mount", "a", "b"}, 2},
		{"mount help", []string{"mount", "-h"}, 0},
		{"relay with stray argument", []string{"relay", "-allow", id, "extra"}, 2},
		{"relay help", []string{"relay", "-h"}, 0},
		{"id with stray argument", []string{"id", "extra"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := run(t, tc.args...)
			if code != tc.want {
				t.Errorf("exit code = %d, want %d", code, tc.want)
			}
			if !strings.Contains(stderr, "sage") {
				t.Errorf("no usage printed to stderr: %q", stderr)
			}
		})
	}
}

func TestVersion(t *testing.T) {
	for _, arg := range []string{"version", "-version", "--version"} {
		if code, out, _ := run(t, arg); code != 0 || strings.TrimSpace(out) != "test-version" {
			t.Errorf("%s = %d %q, want 0 test-version", arg, code, out)
		}
	}
}

func TestID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.key")
	code, first, _ := run(t, "id", "-identity", path)
	if code != 0 {
		t.Fatalf("id exit code = %d", code)
	}
	want, err := identity.LoadPeerID(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(first) != want.String() {
		t.Errorf("id printed %q, want %s", first, want)
	}
	if _, second, _ := run(t, "id", "-identity", path); second != first {
		t.Errorf("id not stable: %q then %q", first, second)
	}
}

// checkFailures runs each case and requires exit code 1 with wantErr in
// the "peershare: ..." message.
func checkFailures(t *testing.T, cases []failCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := run(t, tc.args...)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1; stderr: %s", code, stderr)
			}
			if !strings.HasPrefix(stderr, "peershare: ") || !strings.Contains(stderr, tc.wantErr) {
				t.Errorf("stderr %q does not report %q", stderr, tc.wantErr)
			}
		})
	}
}

type failCase struct {
	name    string
	args    []string
	wantErr string
}

func TestShareErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	testutil.WriteFile(t, file, "x")
	corrupt := filepath.Join(dir, "corrupt.key")
	testutil.WriteFile(t, corrupt, "not a key")
	id := testutil.NewHost(t, nil).ID().String()
	key := filepath.Join(t.TempDir(), "identity.key")
	lo := testutil.Loopback[0]

	checkFailures(t, []failCase{
		{"no allow", []string{"share", "-identity", key, dir}, "-allow"},
		{"bad peer ID", []string{"share", "-identity", key, "-allow", "nope", dir}, "peer ID"},
		{"bad relay", []string{"share", "-identity", key, "-allow", id, "-relay", "/ip4/1.2.3.4/tcp/1", dir}, "relay"},
		{"bad announce", []string{"share", "-identity", key, "-allow", id, "-announce", "nope", dir}, "announce"},
		{"corrupt identity", []string{"share", "-identity", corrupt, "-allow", id, dir}, ""},
		{"bad listen", []string{"share", "-identity", key, "-allow", id, "-listen", "nope", dir}, ""},
		{"missing dir", []string{"share", "-identity", key, "-allow", id, "-listen", lo, filepath.Join(dir, "missing")}, ""},
		{"dir is a file", []string{"share", "-identity", key, "-allow", id, "-listen", lo, file}, "not a directory"},
		{"unreachable relay", []string{"share", "-identity", key, "-allow", id, "-listen", lo,
			"-relay", "/ip4/127.0.0.1/tcp/1/p2p/" + id, dir}, "relay"},
	})
}

func TestRelayErrors(t *testing.T) {
	dir := t.TempDir()
	corrupt := filepath.Join(dir, "corrupt.key")
	testutil.WriteFile(t, corrupt, "not a key")
	id := testutil.NewHost(t, nil).ID().String()
	key := filepath.Join(dir, "identity.key")

	checkFailures(t, []failCase{
		{"no allow", []string{"relay", "-identity", key}, "-allow"},
		{"bad peer ID", []string{"relay", "-identity", key, "-allow", "nope"}, "peer ID"},
		{"corrupt identity", []string{"relay", "-identity", corrupt, "-allow", id}, ""},
		{"bad listen", []string{"relay", "-identity", key, "-allow", id, "-listen", "nope"}, ""},
	})
}

func TestMountErrors(t *testing.T) {
	sharer := testutil.NewHost(t, nil)
	live, err := p2p.EncodeTicket(peer.AddrInfo{ID: sharer.ID(), Addrs: sharer.Addrs()})
	if err != nil {
		t.Fatal(err)
	}
	deadID := testutil.NewHost(t, nil).ID()
	dead, err := p2p.EncodeTicket(peer.AddrInfo{ID: deadID})
	if err != nil {
		t.Fatal(err)
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { busy.Close() })
	key := filepath.Join(t.TempDir(), "identity.key")

	checkFailures(t, []failCase{
		{"bad ticket", []string{"mount", "-identity", key, "not-a-ticket"}, "invalid ticket"},
		{"bad relay", []string{"mount", "-identity", key, "-relay", "/ip4/1.2.3.4/tcp/1", live}, "relay"},
		{"unreachable sharer", []string{"mount", "-identity", key, "-addr", "127.0.0.1:0", dead}, "connect to " + deadID.String()},
		// The error text differs by OS, but always names the address.
		{"local address in use", []string{"mount", "-identity", key, "-addr", busy.Addr().String(), live}, busy.Addr().String()},
	})
}

// TestShareAndMount runs share and mount the way a user would, then talks
// WebDAV to the printed local URL.
func TestShareAndMount(t *testing.T) {
	for _, rw := range []bool{false, true} {
		mode := map[bool]string{false: "read-only", true: "read-write"}[rw]
		t.Run(mode, func(t *testing.T) {
			dir := testutil.ShareDir(t)
			shareKey := filepath.Join(t.TempDir(), "share.key")
			mountKey := filepath.Join(t.TempDir(), "mount.key")
			mountID, err := identity.LoadPeerID(mountKey)
			if err != nil {
				t.Fatal(err)
			}
			shareID, err := identity.LoadPeerID(shareKey)
			if err != nil {
				t.Fatal(err)
			}

			args := []string{"share", "-identity", shareKey, "-allow", mountID.String(), "-listen", testutil.Loopback[0],
				"-announce", "/dns4/share.example.com/tcp/443/wss"}
			if rw {
				args = append(args, "-rw")
			}
			sharing := start(t, append(args, dir)...)
			m := sharing.wait(t, `peershare mount (\S+)`)
			if out := sharing.out.String(); !strings.Contains(out, "("+mode+")") || !strings.Contains(out, shareID.String()) {
				t.Errorf("share output does not report %s mode and peer ID:\n%s", mode, out)
			}
			ticket, err := p2p.DecodeTicket(m[1])
			if err != nil {
				t.Fatal(err)
			}
			if ticket.ID != shareID {
				t.Errorf("ticket peer = %s, want %s", ticket.ID, shareID)
			}
			if !strings.Contains(joinAddrs(ticket), "/dns4/share.example.com/tcp/443/wss") {
				t.Errorf("ticket lacks the -announce address: %v", ticket.Addrs)
			}

			mounted := start(t, "mount", "-identity", mountKey, "-addr", "127.0.0.1:0", m[1])
			url := mounted.wait(t, `Mount (http://\S+)`)[1]
			if !strings.Contains(mounted.out.String(), "Connected to "+shareID.String()) {
				t.Errorf("mount output = %q", mounted.out)
			}

			if code, body := testutil.Do(t, http.MethodGet, url+"/hello.txt"); code != 200 || body != "hi" {
				t.Errorf("GET = %d %q, want 200 \"hi\"", code, body)
			}
			wantPut := http.StatusForbidden
			if rw {
				wantPut = http.StatusCreated
			}
			if code, _ := testutil.Do(t, http.MethodPut, url+"/new.txt"); code != wantPut {
				t.Errorf("PUT = %d, want %d", code, wantPut)
			}

			if code := mounted.stop(t); code != 0 {
				t.Errorf("mount exited %d after cancel, want 0", code)
			}
			if code := sharing.stop(t); code != 0 {
				t.Errorf("share exited %d after cancel, want 0", code)
			}
		})
	}
}

func TestMountRefusedForUnlistedPeer(t *testing.T) {
	friend := testutil.NewHost(t, nil).ID()
	sharing := start(t, "share", "-identity", filepath.Join(t.TempDir(), "share.key"),
		"-allow", friend.String(), "-listen", testutil.Loopback[0], testutil.ShareDir(t))
	ticket := sharing.wait(t, `peershare mount (\S+)`)[1]

	// This mount's key is not on the allowlist.
	mounted := start(t, "mount", "-identity", filepath.Join(t.TempDir(), "other.key"), "-addr", "127.0.0.1:0", ticket)
	url := mounted.wait(t, `Mount (http://\S+)`)[1]
	if code, body := testutil.Do(t, http.MethodGet, url+"/hello.txt"); code == 200 || strings.Contains(body, "hi") {
		t.Errorf("unlisted peer read the share: %d %q", code, body)
	}
}

func TestRelay(t *testing.T) {
	sharer := testutil.NewHost(t, nil).ID()
	key := filepath.Join(t.TempDir(), "relay.key")
	relayID, err := identity.LoadPeerID(key)
	if err != nil {
		t.Fatal(err)
	}
	r := start(t, "relay", "-identity", key, "-allow", sharer.String(), "-listen", testutil.Loopback[0])
	m := r.wait(t, `(?m)^\s+(/ip4/127\.0\.0\.1/tcp/\d+/p2p/\S+)$`)
	ai, err := peer.AddrInfoFromString(m[1])
	if err != nil {
		t.Fatalf("relay printed an unusable address %q: %v", m[1], err)
	}
	if ai.ID != relayID {
		t.Errorf("relay printed peer %s, want %s", ai.ID, relayID)
	}

	// The printed address works as a -relay value.
	if _, err := p2p.ParseRelays([]string{m[1]}); err != nil {
		t.Error(err)
	}
	client := testutil.NewHost(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Connect(ctx, *ai); err != nil {
		t.Errorf("cannot connect to the relay at the address it printed: %v", err)
	}

	if code := r.stop(t); code != 0 {
		t.Errorf("relay exited %d after cancel, want 0", code)
	}
}

func joinAddrs(ai peer.AddrInfo) string {
	var parts []string
	for _, a := range ai.Addrs {
		parts = append(parts, a.String())
	}
	return strings.Join(parts, "\n")
}
