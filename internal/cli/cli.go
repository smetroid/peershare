// Package cli implements the peershare commands.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/smetroid/peershare/internal/identity"
)

const usage = `peershare - share a directory with peers you name by public key

Usage:
  peershare id                                   print your peer ID
  peershare share [flags] <dir>                  share dir, print a ticket
  peershare mount [flags] <ticket>               serve a share on localhost as WebDAV
  peershare relay [flags]                        run a relay for peers behind NAT
  peershare version                              print the version

Run "peershare <command> -h" for flags.
`

// streams are the output destinations of a command.
type streams struct{ out, err io.Writer }

// Run runs the peershare command named by args[0] and returns the process
// exit code: 0 on success or help, 2 for a bad command line, 1 for any other
// failure. Long-running commands return nil once ctx is canceled.
func Run(ctx context.Context, args []string, version string, stdout, stderr io.Writer) int {
	std := streams{out: stdout, err: stderr}
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}

	var err error
	switch cmd, rest := args[0], args[1:]; cmd {
	case "id":
		err = runID(rest, std)
	case "share":
		err = runShare(ctx, rest, std)
	case "mount":
		err = runMount(ctx, rest, std)
	case "relay":
		err = runRelay(ctx, rest, std)
	case "version", "-version", "--version":
		fmt.Fprintln(stdout, version)
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}

	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errUsage):
		return 2
	default:
		fmt.Fprintln(stderr, "peershare:", err)
		return 1
	}
}

// errUsage means the command line was wrong and the usage has already been
// printed.
var errUsage = errors.New("usage")

func newFlagSet(name string, std streams) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(std.err)
	return flags
}

// parseFlags parses args and requires exactly wantArgs positional arguments.
// It returns flag.ErrHelp for -h and errUsage after printing usage.
func parseFlags(flags *flag.FlagSet, args []string, wantArgs int) error {
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return errUsage
	}
	if flags.NArg() != wantArgs {
		flags.Usage()
		return errUsage
	}
	return nil
}

func runID(args []string, std streams) error {
	flags := newFlagSet("id", std)
	keyFile := flags.String("identity", identity.DefaultPath(), "private key file (created if missing)")
	if err := parseFlags(flags, args, 0); err != nil {
		return err
	}

	id, err := identity.LoadPeerID(*keyFile)
	if err != nil {
		return err
	}
	fmt.Fprintln(std.out, id)
	return nil
}

// listFlag collects a repeatable or comma-separated string flag.
type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }

func (l *listFlag) Set(v string) error {
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			*l = append(*l, s)
		}
	}
	return nil
}
