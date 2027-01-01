// Command zspr sends Zoho Sprints API requests from the terminal.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/AMI2080/zspr/internal/cli"
)

// version is replaced at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	// Restore the default after the first Ctrl+C, so a second one always exits.
	context.AfterFunc(ctx, stop)
	os.Exit(cli.Execute(ctx, version, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}
