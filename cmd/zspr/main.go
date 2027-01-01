// Command zspr sends Zoho Sprints API requests from the terminal.
package main

import (
	"os"

	"github.com/AMI2080/zspr/internal/cli"
)

// version is replaced at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(cli.Execute(version, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}
