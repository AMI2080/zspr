// Package cli defines the zspr commands and maps their results to exit codes.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/AMI2080/zspr/internal/client"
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

// settings holds what commands need from outside, so tests can replace it.
type settings struct {
	version string
	getenv  func(string) string
	timeout time.Duration // For each HTTP request.
}

// Execute runs zspr with args and returns the process exit code. Cancelling ctx
// stops a request in progress. Environment variables are read through getenv.
func Execute(ctx context.Context, version string, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	return execute(ctx, settings{version, getenv, client.DefaultTimeout}, args, stdout, stderr)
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
		Version:       s.version,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE:          showHelp,
	}
	root.AddCommand(newAPICommand(s), newAuthCommand())
	return root
}

func newAuthCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "auth",
		Short: "Manage sign-in (not implemented yet)",
		Args:  cobra.NoArgs,
		RunE:  showHelp,
	}
}

func showHelp(cmd *cobra.Command, _ []string) error {
	return cmd.Help()
}
