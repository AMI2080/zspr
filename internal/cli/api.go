package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/AMI2080/zspr/internal/client"
	"github.com/AMI2080/zspr/internal/request"
)

const defaultBaseURL = "https://sprintsapi.zoho.sa"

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
		Long: "Send an API request and print the response body. Set the access token in the\n" +
			"ZSPR_ACCESS_TOKEN environment variable.\n\n" +
			"key=value arguments are query parameters for every method. Leave out the\n" +
			"endpoint's leading slash, because Git Bash can rewrite it as a file path.",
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
				spec.BaseURL = defaultBaseURL
			}
			req, err := request.Build(spec)
			if err != nil {
				return err
			}
			token, err := authorize(req, s.getenv)
			if err != nil {
				return err
			}

			if dryRun {
				if err := req.Preview(cmd.OutOrStdout()); err != nil {
					return &exitError{exitRuntime, fmt.Errorf("write preview: %w", err)}
				}
				return nil
			}
			if token == "" && !req.IsLoopback() {
				return &exitError{exitAuth, errors.New("no access token: set ZSPR_ACCESS_TOKEN")}
			}
			return send(cmd.Context(), client.New(s.timeout), req, token, cmd.OutOrStdout())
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

// authorize attaches the access token to req and returns it, or returns "" when
// none is set.
func authorize(req *request.Request, getenv func(string) string) (string, error) {
	token := strings.TrimSpace(getenv("ZSPR_ACCESS_TOKEN"))
	if token == "" {
		return "", nil
	}
	if err := req.SetToken(token); err != nil {
		return "", fmt.Errorf("ZSPR_ACCESS_TOKEN: %w", err)
	}
	return token, nil
}

// send sends req once and writes a successful response body to stdout.
func send(ctx context.Context, c *client.Client, req *request.Request, token string, stdout io.Writer) error {
	httpReq, err := req.HTTPRequest(ctx)
	if err != nil {
		return &exitError{exitRuntime, err}
	}
	resp, err := c.Send(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return &exitError{exitCancelled, errors.New("cancelled")}
		}
		return &exitError{exitRuntime, err}
	}

	// Only the HTTP status decides success. Whether a 2xx body can report a
	// failure in its "status" key is still to be verified against the live API.
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return apiError(resp, token)
	}
	if _, err := stdout.Write(resp.Body); err != nil {
		return &exitError{exitRuntime, fmt.Errorf("write response: %w", err)}
	}
	return nil
}

// rateLimitCode finds Sprints error 7421 as a whole number. The shape of error
// bodies is undocumented, so it can appear anywhere.
var rateLimitCode = regexp.MustCompile(`\b7421\b`)

// apiError describes a response that is not 2xx, without the token.
func apiError(resp *client.Response, token string) error {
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
		lines = append(lines, "Hint: the access token is missing, expired, or invalid. Set a new one in ZSPR_ACCESS_TOKEN.")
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
