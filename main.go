// Command peershare shares a directory with specific peers, identified by
// public key, over an encrypted libp2p connection served as WebDAV.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/smetroid/peershare/internal/cli"
)

// version is set at release build time.
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Run(ctx, os.Args[1:], version, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
