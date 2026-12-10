// Command peershare shares a directory with specific peers, identified by
// public key, over an encrypted libp2p connection served as WebDAV.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

// version is set at release build time.
var version = "dev"

const usage = `peershare - share a directory with peers you name by public key

Usage:
  peershare id                                   print your peer ID
  peershare share [flags] <dir>                  share dir, print a ticket
  peershare mount [flags] <ticket>               serve a share on localhost as WebDAV
  peershare relay [flags]                        run a relay for peers behind NAT
  peershare version                              print the version

Run "peershare <command> -h" for flags.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "id":
		err = runID(args, os.Stdout)
	case "share":
		err = runShare(ctx, args, os.Stdout)
	case "mount":
		err = runMount(ctx, args, os.Stdout)
	case "relay":
		err = runRelay(ctx, args, os.Stdout)
	case "version", "-version", "--version":
		fmt.Println(version)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
	case errors.Is(err, errUsage):
		os.Exit(2)
	default:
		fmt.Fprintln(os.Stderr, "peershare:", err)
		os.Exit(1)
	}
}

// errUsage means the command line was wrong and the usage has already been
// printed.
var errUsage = errors.New("usage")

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

func runID(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("id", flag.ContinueOnError)
	identity := flags.String("identity", defaultIdentityPath(), "private key file (created if missing)")
	if err := parseFlags(flags, args, 0); err != nil {
		return err
	}

	id, err := loadPeerID(*identity)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, id)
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
