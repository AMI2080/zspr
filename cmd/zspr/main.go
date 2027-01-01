// Command zspr sends Zoho Sprints API requests from the terminal.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/AMI2080/zspr/internal/cli"
)

// Releases replace these at build time with -ldflags "-X main.version=...".
var (
	version = "dev"

	// The Zoho client for sign-in. It can be extracted from a release, so it is
	// not a secret, but it must not be in the source code.
	clientID     string
	clientSecret string
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	// Restore the default after the first Ctrl+C, so a second one always exits.
	context.AfterFunc(ctx, stop)
	build := cli.Build{Version: version, ClientID: clientID, ClientSecret: clientSecret}
	os.Exit(cli.Execute(ctx, build, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}
