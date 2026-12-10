package main

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestListFlag(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []string
		want []string
	}{
		{"single", []string{"a"}, []string{"a"}},
		{"repeated", []string{"a", "b"}, []string{"a", "b"}},
		{"comma separated", []string{"a,b,c"}, []string{"a", "b", "c"}},
		{"mixed", []string{"a, b", "c"}, []string{"a", "b", "c"}},
		{"blanks dropped", []string{",a,, ,b,"}, []string{"a", "b"}},
		{"empty", []string{""}, nil},
		{"none", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var l listFlag
			for _, v := range tc.in {
				if err := l.Set(v); err != nil {
					t.Fatal(err)
				}
			}
			if !reflect.DeepEqual([]string(l), tc.want) {
				t.Errorf("got %q, want %q", []string(l), tc.want)
			}
		})
	}
}

func TestListFlagWithFlagSet(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var l listFlag
	fs.Var(&l, "allow", "")
	if err := fs.Parse([]string{"-allow", "a,b", "-allow", "c", "dir"}); err != nil {
		t.Fatal(err)
	}
	if got := l.String(); got != "a,b,c" {
		t.Errorf("String() = %q, want a,b,c", got)
	}
	if fs.NArg() != 1 || fs.Arg(0) != "dir" {
		t.Errorf("remaining args = %q", fs.Args())
	}
}

func TestRunID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.key")

	run := func() string {
		t.Helper()
		old := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = w
		err = runID([]string{"-identity", path})
		os.Stdout = old
		w.Close()
		out, _ := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}

	first := run()
	want, err := loadPeerID(path)
	if err != nil {
		t.Fatal(err)
	}
	if first != want.String() {
		t.Errorf("runID printed %q, want %q", first, want)
	}
	if second := run(); second != first {
		t.Errorf("runID not stable: %q then %q", first, second)
	}
}
