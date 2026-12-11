package identity

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/libp2p/go-libp2p/core/peer"
)

func TestLoadIdentityCreatesAndPersists(t *testing.T) {
	// The parent directory does not exist yet.
	path := filepath.Join(t.TempDir(), "nested", "peershare", "identity.key")
	sk1, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sk2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sk1.Equals(sk2) {
		t.Error("reloading the identity returned a different key")
	}

	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Errorf("key file mode = %o, want 600", perm)
		}
		di, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		if perm := di.Mode().Perm(); perm != 0o700 {
			t.Errorf("key dir mode = %o, want 700", perm)
		}
	}
}

func TestLoadIdentityDistinctKeys(t *testing.T) {
	a, err := Load(filepath.Join(t.TempDir(), "a.key"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Load(filepath.Join(t.TempDir(), "b.key"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Equals(b) {
		t.Error("two new identities are equal")
	}
}

func TestLoadIdentityErrors(t *testing.T) {
	dir := t.TempDir()

	corrupt := filepath.Join(dir, "corrupt.key")
	if err := os.WriteFile(corrupt, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(corrupt); err == nil {
		t.Error("corrupt key file loaded without error")
	}
	// A corrupt key must not be replaced with a fresh one.
	if b, _ := os.ReadFile(corrupt); string(b) != "not a key" {
		t.Errorf("corrupt key file was overwritten: %q", b)
	}

	empty := filepath.Join(dir, "empty.key")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(empty); err == nil {
		t.Error("empty key file loaded without error")
	}

	// The path is a directory: reading fails with something other than not-exist.
	if _, err := Load(dir); err == nil {
		t.Error("directory as key path loaded without error")
	}

	// The parent is a regular file, so the directory can't be created.
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(filepath.Join(file, "identity.key")); err == nil {
		t.Error("key under a regular file created without error")
	}
}

func TestLoadPeerID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.key")
	id, err := LoadPeerID(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := id.Validate(); err != nil {
		t.Errorf("invalid peer ID %q: %v", id, err)
	}
	sk, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := peer.IDFromPrivateKey(sk)
	if id != want {
		t.Errorf("LoadPeerID = %s, want %s", id, want)
	}
	if _, err := LoadPeerID(t.TempDir()); err == nil {
		t.Error("LoadPeerID on a directory succeeded")
	}
}

func TestDefaultPath(t *testing.T) {
	p := DefaultPath()
	if filepath.Base(p) != "identity.key" || filepath.Base(filepath.Dir(p)) != "peershare" {
		t.Errorf("DefaultPath = %q, want .../peershare/identity.key", p)
	}
}
