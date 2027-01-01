package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/AMI2080/zspr/internal/auth"
	"github.com/AMI2080/zspr/internal/client"
	"github.com/AMI2080/zspr/internal/request"
)

const apiExamples = `  # List workspaces
  zspr api zsapi/teams/

  # GET with query arguments
  zspr api zsapi/team/123/projects/ action=data index=1 range=25

  # GET with a query already in the endpoint
  zspr api 'zsapi/team/123/projects/?action=data&index=1&range=25'

  # Create a project
  zspr api zsapi/team/123/projects/ --method POST --form 'name=Customer Portal' --form owner=456 --form projgroup=789

  # Preview a delete
  zspr api zsapi/team/123/tag/456/ --method DELETE --dry-run`

func newAPICommand(s settings) *cobra.Command {
	var (
		spec     request.Spec
		jsonFile string
		dryRun   bool
	)
	cmd := &cobra.Command{
		Use:   "api <endpoint> [key=value ...]",
		Short: "Send an API request",
		Long: "Send an API request and print the response body.\n\n" +
			"key=value arguments are query parameters for every method. Leave out the\n" +
			"endpoint's leading slash, because Git Bash can rewrite it as a file path.\n\n" +
			"The access token comes from the first of these that is set:\n" +
			"  1. ZSPR_ACCESS_TOKEN\n" +
			"  2. ZSPR_CLIENT_ID, ZSPR_CLIENT_SECRET, and ZSPR_REFRESH_TOKEN together\n" +
			"  3. the stored sign-in\n" +
			"With a custom ZSPR_BASE_URL, only ZSPR_ACCESS_TOKEN is used.",
		Example: apiExamples,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec.Endpoint, spec.Query = args[0], args[1:]
			// An explicitly empty path is a mistake, not a request without a body.
			if cmd.Flags().Changed("json-file") {
				spec.Body.JSONFile = &jsonFile
			}
			spec.UserAgent = "zspr/" + s.version
			spec.BaseURL = s.getenv("ZSPR_BASE_URL")
			if spec.BaseURL == "" {
				spec.BaseURL = s.trustedAPIURL
			}
			req, err := request.Build(spec)
			if err != nil {
				return err
			}
			creds, err := auth.Choose(auth.Config{
				Getenv:    s.getenv,
				HTTP:      s.http,
				UserAgent: spec.UserAgent,
				StoreDir:  s.storeDir,
				Now:       s.now,
				Warn:      func(message string) { fmt.Fprintln(cmd.ErrOrStderr(), "Warning:", message) },
			}, req.Origin() == s.trustedAPIURL)
			if err != nil {
				return err
			}
			if creds.Source == auth.AccessTokenEnv {
				// Report a bad token as a configuration error, also in a preview.
				if _, err := attachToken(cmd.Context(), req, creds); err != nil {
					return fmt.Errorf("ZSPR_ACCESS_TOKEN: %w", err)
				}
			}

			if dryRun {
				if err := req.Preview(cmd.OutOrStdout(), creds.Source != auth.NoSource); err != nil {
					return &exitError{exitRuntime, fmt.Errorf("write preview: %w", err)}
				}
				return nil
			}
			return send(cmd, s.http, req, creds)
		},
	}

	flags := cmd.Flags()
	flags.SortFlags = false
	flags.StringVarP(&spec.Method, "method", "X", http.MethodGet, "`method`: GET, POST, or DELETE")
	// StringArray, unlike StringSlice, keeps commas in values.
	flags.StringArrayVar(&spec.Body.Form, "form", nil, "add a URL-encoded form field, as `key=value`; repeatable")
	flags.StringArrayVar(&spec.Body.Multipart, "multipart", nil, "add a multipart text field, as `key=value`; repeatable")
	flags.StringVar(&jsonFile, "json-file", "", "read a JSON request body from the file at `path`")
	flags.BoolVar(&spec.Raw, "raw", false, "request Zoho's native response format")
	flags.BoolVar(&dryRun, "dry-run", false, "preview the request without sending it")
	return cmd
}

// attachToken gets the access token, adds it to req, and returns it.
func attachToken(ctx context.Context, req *request.Request, creds *auth.Credentials) (string, error) {
	token, err := creds.Token(ctx)
	if err != nil {
		return "", err
	}
	return token, req.SetToken(token)
}

// send sends req once and writes a successful response body to stdout.
func send(cmd *cobra.Command, c *client.Client, req *request.Request, creds *auth.Credentials) error {
	ctx := cmd.Context()
	var token string
	if creds.Source != auth.NoSource {
		var err error
		if token, err = attachToken(ctx, req, creds); err != nil {
			return runtimeError(ctx, err)
		}
	} else if !req.IsLoopback() {
		return &exitError{exitAuth, errors.New("no access token: with a custom ZSPR_BASE_URL, set ZSPR_ACCESS_TOKEN")}
	}

	httpReq, err := req.HTTPRequest(ctx)
	if err != nil {
		return runtimeError(ctx, err)
	}
	resp, err := c.Send(httpReq)
	if err != nil {
		return runtimeError(ctx, err)
	}

	// Only the HTTP status decides success. Whether a 2xx body can report a
	// failure in its "status" key is still to be verified against the live API.
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		if resp.StatusCode == http.StatusUnauthorized {
			if err := creds.DiscardToken(ctx, token); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "Warning: the rejected access token is still stored:", err)
			}
		}
		return apiError(resp, token, creds.Source)
	}
	if _, err := cmd.OutOrStdout().Write(resp.Body); err != nil {
		return &exitError{exitRuntime, fmt.Errorf("write response: %w", err)}
	}
	return nil
}

// runtimeError gives err the exit code for a failure after validation.
func runtimeError(ctx context.Context, err error) error {
	var signIn *auth.SignInError
	switch {
	case ctx.Err() != nil:
		return &exitError{exitCancelled, errors.New("cancelled")}
	case errors.As(err, &signIn):
		return &exitError{exitAuth, err}
	default:
		return &exitError{exitRuntime, err}
	}
}

// unauthorizedHints says how to replace a rejected token from each source.
var unauthorizedHints = map[auth.Source]string{
	auth.NoSource:        "set ZSPR_ACCESS_TOKEN.",
	auth.AccessTokenEnv:  "the access token is expired or invalid. Set a new one in ZSPR_ACCESS_TOKEN.",
	auth.RefreshTokenEnv: "the API rejected a new access token. Check that ZSPR_REFRESH_TOKEN belongs to the right account.",
	auth.StoredSignIn:    "the stored access token was rejected. Run the command again to get a new one. If that fails too, run zspr auth login.",
}

// rateLimitCode finds Sprints error 7421 as a whole number. The shape of error
// bodies is undocumented, so it can appear anywhere.
var rateLimitCode = regexp.MustCompile(`\b7421\b`)

// apiError describes a response that is not 2xx, without the token.
func apiError(resp *client.Response, token string, source auth.Source) error {
	lines := []string{"the API returned " + resp.Status}
	if location := resp.Header.Get("Location"); location != "" {
		lines = append(lines, "Location: "+location)
	}
	if body := strings.TrimSpace(string(resp.Body)); body != "" {
		lines = append(lines, body)
	}

	code := exitAPI
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		code = exitAuth
		lines = append(lines, "Hint: "+unauthorizedHints[source])
	case http.StatusForbidden:
		lines = append(lines, "Hint: the token may lack a scope, or your Zoho account may lack permission.")
	}
	if resp.StatusCode == http.StatusTooManyRequests || rateLimitCode.Match(resp.Body) {
		lines = append(lines, "Hint: you may have reached the API rate limit. Wait a minute, then try again.")
	}

	message := strings.Join(lines, "\n")
	if token != "" {
		message = strings.ReplaceAll(message, token, "<redacted>")
	}
	return &exitError{code, errors.New(message)}
}
