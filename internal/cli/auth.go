package cli

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/AMI2080/zspr/internal/auth"
)

func newAuthCommand(s settings) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Manage sign-in",
		Args:  cobra.NoArgs,
		RunE:  showHelp,
	}
	cmd.AddCommand(newLoginCommand(s))
	return cmd
}

func newLoginCommand(s settings) *cobra.Command {
	var (
		opts       auth.LoginOptions
		clientFile string
		noBrowser  bool
	)
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in to Zoho from the browser",
		Long: "Sign in to Zoho from the browser and store the credentials for later commands.\n\n" +
			"The first sign-in needs the client file from your administrator. Its contents\n" +
			"are stored too, so you can then delete the file.",
		Example: `  # Sign in for the first time
  zspr auth login --client-file ./zspr-client.json

  # Sign in again
  zspr auth login

  # Choose the scopes, replacing the default ones
  zspr auth login --scope ZohoSprints.teams.READ --scope ZohoSprints.release.DELETE`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("client-file") {
				opts.ClientFile = &clientFile
			}
			if !noBrowser {
				opts.OpenBrowser = s.openBrowser
			}
			opts.Prompt = cmd.ErrOrStderr()
			opts.Sleep = s.sleep
			login, err := auth.NewLogin(s.authConfig(cmd), opts)
			if err != nil {
				return err
			}
			location, err := login.Run(cmd.Context())
			if err != nil {
				return runtimeError(cmd.Context(), err)
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Signed in. The credentials are stored in %s.\n", location)
			return nil
		},
	}

	flags := cmd.Flags()
	flags.SortFlags = false
	flags.StringVar(&clientFile, "client-file", "", "import the Zoho client from the JSON file at `path`; needed for the first sign-in")
	flags.StringArrayVar(&opts.Scopes, "scope", nil, "request this `scope` instead of the default ones; repeatable")
	flags.BoolVar(&noBrowser, "no-browser", false, "print the link and code without opening a browser")
	flags.BoolVar(&opts.InsecureStorage, "insecure-storage", false, "store the credentials in an unencrypted file")
	return cmd
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// openBrowser opens url without a shell, which could interpret parts of it.
func openBrowser(url string) error {
	command := browserCommand(runtime.GOOS, url)
	cmd := exec.Command(command[0], command[1:]...)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		// Some launchers run for as long as the browser does.
		return nil
	}
}

func browserCommand(goos, url string) []string {
	switch goos {
	case "windows":
		return []string{"rundll32", "url.dll,FileProtocolHandler", url}
	case "darwin":
		return []string{"open", url}
	default:
		return []string{"xdg-open", url}
	}
}

// runtimeError gives err the exit code for a failure after validation.
func runtimeError(ctx context.Context, err error) error {
	var signIn *auth.SignInError
	var usage *auth.UsageError
	switch {
	case ctx.Err() != nil:
		return &exitError{exitCancelled, errors.New("cancelled")}
	case errors.As(err, &signIn):
		return &exitError{exitAuth, err}
	case errors.As(err, &usage):
		return &exitError{exitUsage, err}
	default:
		return &exitError{exitRuntime, err}
	}
}
