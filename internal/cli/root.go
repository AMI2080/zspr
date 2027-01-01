// Package cli defines the zspr commands and maps their results to exit codes.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/AMI2080/zspr/internal/auth"
	"github.com/AMI2080/zspr/internal/client"
	"github.com/AMI2080/zspr/internal/credstore"
	"github.com/AMI2080/zspr/internal/request"
)

const (
	exitOK        = 0
	exitRuntime   = 1
	exitUsage     = 2
	exitAPI       = 3
	exitAuth      = 4
	exitCancelled = 130
)

// exitError carries the exit code for a failure inside a command. Errors
// without one come from Cobra's own argument and flag checks, so Execute
// reports them as usage errors.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

// trustedAPIURL is the only API that receives stored or refreshed tokens.
const trustedAPIURL = "https://sprintsapi.zoho.sa"

// settings holds what commands need from outside, so tests can replace it. The
// trusted API must not become configurable for users, because an environment
// variable could then redirect stored tokens.
type settings struct {
	build         Build
	getenv        func(string) string
	http          *client.Client
	trustedAPIURL string
	storeDir      func() (string, error)
	now           func() time.Time
	openBrowser   func(url string) error
	sleep         func(context.Context, time.Duration) error
}

func (s settings) userAgent() string { return "zspr/" + s.build.Version }

func (s settings) authConfig(cmd *cobra.Command) auth.Config {
	return auth.Config{
		Getenv:    s.getenv,
		HTTP:      s.http,
		UserAgent: s.userAgent(),
		StoreDir:  s.storeDir,
		Now:       s.now,
		Warn:      func(message string) { fmt.Fprintln(cmd.ErrOrStderr(), "Warning:", message) },

		BuiltInClient: s.build.client(),
	}
}

// Build holds the values that the linker sets in releases.
type Build struct {
	Version      string
	ClientID     string
	ClientSecret string
}

// client returns an empty client unless both of its values can be used.
func (b Build) client() credstore.Client {
	if request.CheckToken(b.ClientID) != nil || request.CheckToken(b.ClientSecret) != nil {
		return credstore.Client{}
	}
	return credstore.Client{ID: b.ClientID, Secret: b.ClientSecret, BuiltIn: true}
}

// Execute runs zspr with args and returns the process exit code. Cancelling ctx
// stops a request in progress. Environment variables are read through getenv.
func Execute(ctx context.Context, build Build, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	return execute(ctx, settings{
		build:         build,
		getenv:        getenv,
		http:          client.New(client.DefaultTimeout),
		trustedAPIURL: trustedAPIURL,
		storeDir:      credstore.DefaultDir,
		now:           time.Now,
		openBrowser:   openBrowser,
		sleep:         sleep,
	}, args, stdout, stderr)
}

func execute(ctx context.Context, s settings, args []string, stdout, stderr io.Writer) int {
	root := newRootCommand(s)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	err := root.ExecuteContext(ctx)
	if err == nil {
		return exitOK
	}
	fmt.Fprintln(stderr, "Error:", err)

	var coded *exitError
	if errors.As(err, &coded) {
		return coded.code
	}
	return exitUsage
}

func newRootCommand(s settings) *cobra.Command {
	root := &cobra.Command{
		Use:           "zspr",
		Short:         "Send Zoho Sprints API requests from the terminal",
		Version:       s.build.Version,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE:          showHelp,
	}
	root.AddCommand(newAPICommand(s), newAuthCommand(s))
	return root
}

func showHelp(cmd *cobra.Command, _ []string) error {
	return cmd.Help()
}
