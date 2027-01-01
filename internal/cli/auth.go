package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/AMI2080/zspr/internal/auth"
	"github.com/AMI2080/zspr/internal/request"
)

func newAuthCommand(s settings) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Manage sign-in",
		Args:  cobra.NoArgs,
		RunE:  showHelp,
	}
	cmd.AddCommand(newLoginCommand(s), newStatusCommand(s), newLogoutCommand(s))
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
			"Releases of zspr include a Zoho client. To use your own, import it once from a\n" +
			"client file. It is stored for later sign-ins, so you can then delete the file.",
		Example: `  # Sign in
  zspr auth login

  # Sign in with your own Zoho client
  zspr auth login --client-file ./zspr-client.json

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
	flags.StringVar(&clientFile, "client-file", "", "use your own Zoho client, from the JSON file at `path`")
	flags.BoolVar(&opts.BuiltInClient, "built-in-client", false, "use the client in this release again, instead of your own")
	flags.StringArrayVar(&opts.Scopes, "scope", nil, "request this `scope` instead of the default ones; repeatable")
	flags.BoolVar(&noBrowser, "no-browser", false, "print the link and code without opening a browser")
	flags.BoolVar(&opts.InsecureStorage, "insecure-storage", false, "store the credentials in an unencrypted file")
	cmd.MarkFlagsMutuallyExclusive("client-file", "built-in-client")
	return cmd
}

func newStatusCommand(s settings) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the credentials that zspr api uses",
		Long: "Show where zspr api gets its credentials, their scopes, and when the access\n" +
			"token expires. This uses no network and never shows secrets.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			creds, err := auth.Choose(s.authConfig(cmd), true)
			if err != nil {
				return err
			}
			if base := s.getenv("ZSPR_BASE_URL"); base != "" && strings.TrimSuffix(base, "/") != s.trustedAPIURL {
				fmt.Fprintln(cmd.ErrOrStderr(), "Warning: this status is for the default API address. "+
					"While ZSPR_BASE_URL is set, zspr api uses only ZSPR_ACCESS_TOKEN.")
			}

			var text string
			switch creds.Source {
			case auth.AccessTokenEnv:
				text = "Source:        ZSPR_ACCESS_TOKEN\n" +
					"Scopes:        unknown\n" +
					"Access token:  expiry unknown\n"
			case auth.RefreshTokenEnv:
				text = "Source:        ZSPR_CLIENT_ID, ZSPR_CLIENT_SECRET, and ZSPR_REFRESH_TOKEN\n" +
					"Scopes:        unknown\n" +
					"Access token:  expiry unknown; each command gets a new one\n"
			default:
				status, err := creds.StoredStatus()
				if err != nil {
					return runtimeError(cmd.Context(), err)
				}
				text = describeSignIn(status)
			}
			if _, err := io.WriteString(cmd.OutOrStdout(), text); err != nil {
				return &exitError{exitRuntime, fmt.Errorf("write status: %w", err)}
			}
			return nil
		},
	}
}

func describeSignIn(status auth.Status) string {
	scopes := make([]string, len(status.Scopes))
	for i, scope := range status.Scopes {
		scopes[i] = scope
		if request.CheckToken(scope) != nil {
			scopes[i] = fmt.Sprintf("%q", scope) // It came from a server, so keep it off the terminal as it is.
		}
	}
	if len(scopes) == 0 {
		scopes = []string{"unknown"}
	}

	expiry := status.Expiry.Local().Format("2006-01-02 15:04:05 -07:00")
	token := "valid until " + expiry
	switch {
	case status.Expiry.IsZero():
		token = "none; the next command gets one"
	case !status.Fresh:
		token = "expires " + expiry + "; the next command refreshes it"
	}
	return "Source:        stored sign-in\n" +
		"Stored in:     " + status.Location + "\n" +
		"Scopes:        " + strings.Join(scopes, "\n               ") + "\n" +
		"Access token:  " + token + "\n"
}

func newLogoutCommand(s settings) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Sign out and delete the stored tokens",
		Long: "Revoke the stored sign-in at Zoho and delete its tokens from this computer. The\n" +
			"client stays stored, so you can sign in again without the client file.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			logout, err := auth.NewLogout(s.authConfig(cmd))
			if err != nil {
				return err
			}
			signedOut, err := logout.Run(cmd.Context())
			switch {
			case errors.Is(err, context.Canceled) && signedOut:
				return &exitError{exitCancelled, errors.New("cancelled: the tokens were deleted from this computer, but may not be revoked at Zoho")}
			case errors.Is(err, context.Canceled):
				return &exitError{exitCancelled, errors.New("cancelled: nothing was changed")}
			case err != nil:
				return &exitError{exitRuntime, err}
			case signedOut:
				fmt.Fprintln(cmd.ErrOrStderr(), "Signed out.")
			default:
				fmt.Fprintln(cmd.ErrOrStderr(), "There is no stored sign-in, so nothing was changed.")
			}
			return nil
		},
	}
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
