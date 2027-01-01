package cli

import (
	"context"
	"encoding/json"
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

  # Update a test case
  zspr api zsapi/team/123/projects/456/testcases/789/ --method PATCH --json-file changes.json

  # Preview a delete
  zspr api zsapi/team/123/tag/456/ --method DELETE --dry-run`

func newAPICommand(s settings) *cobra.Command {
	var (
		spec     request.Spec
		jsonFile string
		ifMatch  string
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
			"  3. the sign-in stored by zspr auth login\n" +
			"With a custom ZSPR_BASE_URL, only ZSPR_ACCESS_TOKEN is used.\n\n" +
			"The request goes to the data center of the stored sign-in. For the variables above,\n" +
			"set ZSPR_DATA_CENTER to us, eu, in, au, jp, ca, sa, uk, ae, or sg. The default is sa.",
		Example: apiExamples,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec.Endpoint, spec.Query = args[0], args[1:]
			// An explicitly empty path is a mistake, not a request without a body.
			if cmd.Flags().Changed("json-file") {
				spec.Body.JSONFile = &jsonFile
			}
			if cmd.Flags().Changed("if-match") {
				spec.IfMatch = &ifMatch
			}
			req, creds, err := prepare(cmd, s, spec)
			if err != nil {
				return err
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
	flags.StringVarP(&spec.Method, "method", "X", http.MethodGet, "`method`: GET, POST, PUT, PATCH, or DELETE")
	// StringArray, unlike StringSlice, keeps commas in values.
	flags.StringArrayVar(&spec.Body.Form, "form", nil, "add a URL-encoded form field, as `key=value`; repeatable")
	flags.StringArrayVar(&spec.Body.Multipart, "multipart", nil, "add a multipart text field, as `key=value`; repeatable")
	flags.StringVar(&jsonFile, "json-file", "", "read a JSON request body from the file at `path`")
	flags.StringVar(&ifMatch, "if-match", "", "change the data only if its current version is still `etag`")
	flags.BoolVar(&spec.Raw, "raw", false, "request Zoho's native response format")
	flags.BoolVar(&dryRun, "dry-run", false, "preview the request without sending it")
	return cmd
}

// prepare builds the request and chooses its credentials, without using the
// network. It reads the credential store only for the data center of the stored
// sign-in. Its errors are usage or configuration errors.
func prepare(cmd *cobra.Command, s settings, spec request.Spec) (*request.Request, *auth.Credentials, error) {
	spec.UserAgent = s.userAgent()
	spec.BaseURL = s.getenv("ZSPR_BASE_URL")
	chosenURL := spec.BaseURL != ""
	if !chosenURL {
		dc, err := s.dataCenters.Find("") // Replaced below if it is another one.
		if err != nil {
			return nil, nil, err
		}
		spec.BaseURL = dc.API
	}
	req, err := request.Build(spec)
	if err != nil {
		return nil, nil, err
	}
	creds, err := auth.Choose(s.authConfig(cmd), s.dataCenters.HasAPI(req.Origin()))
	if err != nil {
		return nil, nil, err
	}
	if !chosenURL {
		// A problem with the stored sign-in is reported when its token is needed,
		// so a preview works without one.
		if dc, err := creds.DataCenter(); err == nil {
			if err := req.SetOrigin(dc.API); err != nil {
				return nil, nil, err
			}
		}
	}
	if creds.Source == auth.AccessTokenEnv {
		// Report a bad token as a configuration error, also in a preview.
		if _, err := attachToken(cmd.Context(), req, creds); err != nil {
			return nil, nil, fmt.Errorf("ZSPR_ACCESS_TOKEN: %w", err)
		}
	}
	return req, creds, nil
}

// attachToken gets the access token, adds it to req, and returns it.
func attachToken(ctx context.Context, req *request.Request, creds *auth.Credentials) (string, error) {
	token, err := creds.Token(ctx)
	if err != nil {
		return "", err
	}
	return token, req.SetToken(token)
}

var errNoTokenForCustomURL = errors.New("no access token: with a custom ZSPR_BASE_URL, set ZSPR_ACCESS_TOKEN")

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
		return &exitError{exitAuth, errNoTokenForCustomURL}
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
		if rejectionOf(resp) == tokenRejected {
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

// rejection says what the API did not accept about the access token.
type rejection int

const (
	notRejected   rejection = iota
	tokenRejected           // The token itself. A new one can help.
	scopeRejected           // Only its scopes. The token stays valid for other requests.
)

// rejectionOf classifies a response that is not 2xx. The live API answers:
//
//	HTTP 400, 7601 "Invalid oauthToken"     for an invalid token
//	HTTP 400, 7700 "Given ticket is invalid" for a missing token
//	HTTP 401, 7601 "Invalid oauthscope"     for a missing scope
//
// So neither the status nor the code is enough to tell the first and last apart.
func rejectionOf(resp *client.Response) rejection {
	var body struct {
		Code    json.Number `json:"code"`
		Message string      `json:"message"`
	}
	// A body in another shape leaves only the status to go by.
	_ = json.Unmarshal(resp.Body, &body)
	refused := resp.StatusCode == http.StatusUnauthorized || body.Code == "7601" || body.Code == "7700"
	switch {
	case !refused:
		return notRejected
	case strings.Contains(strings.ToLower(body.Message), "scope"):
		return scopeRejected
	default:
		return tokenRejected
	}
}

// tokenHints says how to replace a rejected token from each source.
var tokenHints = map[auth.Source]string{
	auth.NoSource:        "set ZSPR_ACCESS_TOKEN.",
	auth.AccessTokenEnv:  "the access token is expired or invalid. Set a new one in ZSPR_ACCESS_TOKEN.",
	auth.RefreshTokenEnv: "the API rejected a new access token. Check that ZSPR_REFRESH_TOKEN belongs to the right account.",
	auth.StoredSignIn:    "the stored access token was rejected. Run the command again to get a new one. If that fails too, run zspr auth login.",
}

// scopeHints says how to get a missing scope for each source.
var scopeHints = map[auth.Source]string{
	auth.NoSource:        "the request needs a scope.",
	auth.AccessTokenEnv:  "the access token lacks a scope that this request needs. Set one that has it in ZSPR_ACCESS_TOKEN.",
	auth.RefreshTokenEnv: "ZSPR_REFRESH_TOKEN lacks a scope that this request needs. Replace it with one that has it.",
	auth.StoredSignIn: "your sign-in lacks a scope that this request needs. Find the scope in the Zoho Sprints API\n" +
		"documentation. Then run zspr auth login and choose more permissions, or use --scope for it and\n" +
		"for every other scope you need.\n" +
		"zspr auth status lists the scopes you have now.",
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
	switch rejected := rejectionOf(resp); {
	case rejected == tokenRejected:
		code = exitAuth
		lines = append(lines, "Hint: "+tokenHints[source])
	case rejected == scopeRejected:
		code = exitAuth
		lines = append(lines, "Hint: "+scopeHints[source])
	case resp.StatusCode == http.StatusForbidden:
		lines = append(lines, "Hint: the token may lack a scope, or your Zoho account may lack permission.")
	}
	if resp.StatusCode == http.StatusPreconditionFailed {
		if etag := resp.Header.Get("ETag"); etag != "" {
			lines = append(lines, "ETag: "+etag)
		}
		lines = append(lines, "Hint: the data is not at the version in --if-match. Read it again, then use its current ETag.")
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
