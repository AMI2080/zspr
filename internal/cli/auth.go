package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/AMI2080/zspr/internal/auth"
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
			"Zoho keeps each account in one data center. The command asks for yours, unless you\n" +
			"set --data-center, or -dc for short.\n\n" +
			"Releases of zspr include a Zoho client. To use your own, import it once from a\n" +
			"client file. It is stored for later sign-ins, so you can then delete the file.",
		Example: `  # Sign in
  zspr auth login

  # Sign in with an account on zoho.com, without the question
  zspr auth login -dc us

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
			// Report mistakes in the options before asking anything.
			if _, err := auth.NewLogin(s.authConfig(cmd), opts); err != nil {
				return err
			}
			if !cmd.Flags().Changed("data-center") && s.stdin != nil {
				var err error
				if opts.DataCenter, err = askDataCenter(cmd.Context(), s.dataCenters, s.stdin, cmd.ErrOrStderr()); err != nil {
					return runtimeError(cmd.Context(), err)
				}
			}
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
	flags.SetNormalizeFunc(func(_ *pflag.FlagSet, name string) pflag.NormalizedName {
		if name == "dc" {
			name = "data-center"
		}
		return pflag.NormalizedName(name)
	})
	flags.StringVar(&clientFile, "client-file", "", "use your own Zoho client, from the JSON file at `path`")
	flags.BoolVar(&opts.BuiltInClient, "built-in-client", false, "use the client in this release again, instead of your own")
	flags.StringVar(&opts.DataCenter, "data-center", "", "the data center of your account, as a `code`; short form: -dc. Use us, eu, in, au, jp, ca, sa, uk, ae, or sg")
	flags.StringArrayVar(&opts.Scopes, "scope", nil, "request this `scope` instead of the default ones; repeatable")
	flags.BoolVar(&noBrowser, "no-browser", false, "print the link and code without opening a browser")
	flags.BoolVar(&opts.InsecureStorage, "insecure-storage", false, "store the credentials in an unencrypted file")
	cmd.MarkFlagsMutuallyExclusive("client-file", "built-in-client")
	return cmd
}

// expandShortDataCenter turns -dc of zspr auth login into --dc. Cobra would read
// it as the option -d with the value "c".
func expandShortDataCenter(args []string) []string {
	if len(args) < 2 || args[0] != "auth" || args[1] != "login" {
		return args
	}
	args = slices.Clone(args)
	for i, arg := range args {
		if arg == "-dc" || strings.HasPrefix(arg, "-dc=") {
			args[i] = "-" + arg
		}
	}
	return args
}

// askDataCenter returns the code that the user chooses, or "" if there is no
// answer to read.
func askDataCenter(ctx context.Context, list auth.DataCenters, in io.Reader, out io.Writer) (string, error) {
	fmt.Fprint(out, "Which address do you see in the browser when you use Zoho?\n\n")
	for i, dc := range list {
		fmt.Fprintf(out, "  %2d. %-14s %s\n", i+1, dc.Domain(), dc.Name)
	}
	fmt.Fprintln(out)

	type line struct {
		text string
		err  error
	}
	lines := make(chan line) // Reading cannot be cancelled, so it must not block this function.
	go func() {
		for reader := bufio.NewReader(in); ; {
			text, err := reader.ReadString('\n')
			select {
			case lines <- line{text, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		fmt.Fprintf(out, "Enter a number from 1 to %d: ", len(list))
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case answer := <-lines:
			if code := matchDataCenter(list, answer.text); code != "" {
				fmt.Fprintln(out)
				return code, nil
			}
			if answer.err != nil {
				fmt.Fprintln(out)
				// On Windows, Ctrl+C also ends the input, just before it cancels ctx.
				return "", sleep(ctx, 200*time.Millisecond)
			}
		}
	}
}

// matchDataCenter accepts a number in the list, a code, or a domain.
func matchDataCenter(list auth.DataCenters, answer string) string {
	answer = strings.ToLower(strings.TrimSpace(answer))
	for i, dc := range list {
		if answer == strconv.Itoa(i+1) || answer == dc.Code || answer == dc.Domain() {
			return dc.Code
		}
	}
	return ""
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
