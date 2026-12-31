// Package cli defines the zspr commands and maps their results to exit codes.
package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

const (
	exitOK      = 0
	exitRuntime = 1
	exitUsage   = 2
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

// Execute runs zspr with args and returns the process exit code.
func Execute(version string, args []string, stdout, stderr io.Writer) int {
	root := newRootCommand(version)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	err := root.Execute()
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

func newRootCommand(version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "zspr",
		Short:         "Send Zoho Sprints API requests from the terminal",
		Version:       version,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE:          showHelp,
	}
	root.AddCommand(newAPICommand(), newAuthCommand())
	return root
}

func newAPICommand() *cobra.Command {
	return &cobra.Command{
		Use:   "api <endpoint> [key=value ...]",
		Short: "Send an API request (not implemented yet)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(*cobra.Command, []string) error {
			return &exitError{exitRuntime, errors.New("zspr api is not implemented yet")}
		},
	}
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
